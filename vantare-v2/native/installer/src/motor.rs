//! `vantare-motor`: the engine operations the Go session and launcher ask for
//! (#3049), one order each. No window, no logic of its own: it validates the
//! arguments, opens the installation root and calls the engine.
//!
//! Exit code 0: the JSON result is on stdout. 2: another operation holds the
//! installation. 1: any other failure; the last line of stderr says which.
use crate::engine::{
    self, Installation, operations, package, shell, validation,
    write_fs::{self as disk, Result, WriteError, ensure},
};
use serde_json::{Value, json};
use std::{
    collections::BTreeMap,
    ffi::OsString,
    io::Write,
    path::{Path, PathBuf},
    sync::atomic::AtomicBool,
};

pub fn entry() -> u8 {
    let outcome = run(std::env::args_os().skip(1)).and_then(|value| {
        writeln!(std::io::stdout(), "{value}")?;
        Ok(())
    });
    match outcome {
        Ok(()) => 0,
        Err(error) => {
            eprintln!("{error}");
            if error.code == 2 { 2 } else { 1 }
        }
    }
}

/// `-Name value` pairs: each order takes exactly its own, once each.
struct Arguments(BTreeMap<String, OsString>);
impl Arguments {
    fn parse(mut values: impl Iterator<Item = OsString>, names: &[&str]) -> Result<Self> {
        let invalid = || WriteError::new(1, "Argumentos de la orden inválidos");
        let mut parsed = BTreeMap::new();
        while let Some(name) = values.next() {
            let name = name.into_string().map_err(|_| invalid())?;
            let value = values.next().ok_or_else(invalid)?;
            ensure(
                names.contains(&name.as_str())
                    && !value.is_empty()
                    && parsed.insert(name, value).is_none(),
                "Argumentos de la orden inválidos",
            )?;
        }
        ensure(
            parsed.len() == names.len(),
            "Argumentos de la orden inválidos",
        )?;
        Ok(Self(parsed))
    }
    fn path(&self, name: &str) -> Result<PathBuf> {
        let path = PathBuf::from(&self.0[name]);
        ensure(path.is_absolute(), "Se requiere una ruta absoluta")?;
        Ok(path)
    }
    fn text(&self, name: &str) -> Result<&str> {
        self.0[name]
            .to_str()
            .ok_or_else(|| WriteError::new(1, "Argumento no Unicode"))
    }
    fn flag(&self, name: &str) -> Result<bool> {
        match self.text(name)? {
            "true" => Ok(true),
            "false" => Ok(false),
            _ => Err(WriteError::new(1, "Se requiere true o false")),
        }
    }
    fn matching(&self, name: &str, valid: impl Fn(&str) -> bool) -> Result<&str> {
        let value = self.text(name)?;
        ensure(valid(value), "Valor de la orden inválido")?;
        Ok(value)
    }
}

fn names(order: &str) -> Option<&'static [&'static str]> {
    Some(match order {
        "open-root"
        | "active"
        | "recover-launcher"
        | "discard-stale-boot-marker"
        | "confirm"
        | "sync-registration"
        | "autostart" => &["-Root"],
        "rollback" => &["-Root", "-Reject"],
        "set-autostart" => &["-Root", "-Enabled"],
        "adopt-recordings" => &["-Root", "-Generation"],
        "log-once" => &["-Root", "-Note"],
        "expand" => &["-Root", "-Archive", "-Sha256", "-Destination", "-Channel"],
        "remove-owned-tree" => &["-Root", "-Path"],
        "update" => &["-Root", "-Archive", "-Sha256", "-Version", "-Channel"],
        _ => return None,
    })
}

fn run(mut values: impl Iterator<Item = OsString>) -> Result<Value> {
    let order = values
        .next()
        .and_then(|value| value.into_string().ok())
        .ok_or_else(|| WriteError::new(1, "Falta la orden"))?;
    let names = names(&order).ok_or_else(|| WriteError::new(1, "Orden desconocida"))?;
    let args = Arguments::parse(values, names)?;
    let requested = args.path("-Root")?;
    // Every value is validated before anything of the installation is touched.
    match order.as_str() {
        "open-root" => Ok(json!({"root": open(&requested)?})),
        "active" => active(&open(&requested)?),
        "recover-launcher" => {
            let root = open(&requested)?;
            let view = Installation::read(&root)?;
            let state = view
                .state
                .as_ref()
                .ok_or_else(|| WriteError::new(1, "Falta instalación activa"))?;
            operations::recover_launcher(&root, state)?;
            Ok(json!({}))
        }
        "discard-stale-boot-marker" => {
            let root = open(&requested)?;
            if root.join("boot-pending.json").try_exists()? {
                free(&root, ".operation.lock")?;
            }
            Ok(json!({"discarded": operations::discard_stale_boot_marker(&root)?}))
        }
        "confirm" => {
            let root = open(&requested)?;
            free(&root, ".operation.lock")?;
            operations::confirm(&root)?;
            Ok(json!({}))
        }
        "rollback" => {
            let reject = args.flag("-Reject")?;
            let root = open(&requested)?;
            free(&root, "beta-session.lock")?;
            free(&root, ".operation.lock")?;
            let recovery = if reject {
                operations::rollback(&root)?
            } else {
                operations::rollback_retryable(&root)?
            };
            Ok(json!({"restored": recovery == operations::BootRecovery::Restored}))
        }
        "sync-registration" => {
            let root = open(&requested)?;
            free(&root, ".operation.lock")?;
            shell::sync_running(&root, None)?;
            Ok(json!({}))
        }
        "autostart" => Ok(json!({"enabled": engine::context::startup(&open(&requested)?)})),
        "set-autostart" => {
            let enabled = args.flag("-Enabled")?;
            let root = open(&requested)?;
            free(&root, ".operation.lock")?;
            shell::sync_running(&root, Some(enabled))?;
            Ok(json!({}))
        }
        "adopt-recordings" => {
            let generation = args.matching("-Generation", |value| validation::hex(value, 32))?;
            operations::adopt_recordings(
                &open(&requested)?,
                generation,
                operations::Duplicates::Keep,
                &mut checkpoint,
                &mut |note| eprintln!("{note}"),
            )?;
            Ok(json!({}))
        }
        "log-once" => {
            let note = args.text("-Note")?;
            disk::log_once(&open(&requested)?, note);
            Ok(json!({}))
        }
        "expand" => expand(&args, &requested),
        "remove-owned-tree" => {
            let path = args.path("-Path")?;
            let root = open(&requested)?;
            check_folder(&root, &path)?;
            disk::remove_owned_tree(&root, &path)?;
            Ok(json!({}))
        }
        "update" => update(&args, &requested),
        _ => Err(WriteError::new(1, "Orden desconocida")),
    }
}

fn open(root: &Path) -> Result<PathBuf> {
    disk::open_root(root, false)
}

/// The engine reports a held lock as any other I/O failure; callers need to tell
/// it apart. The lock is released here and the operation takes it again.
fn free(root: &Path, name: &str) -> Result<()> {
    match disk::try_lock(root, name) {
        Ok(_) => Ok(()),
        Err(error) if error.raw_os_error() == Some(32) => Err(WriteError::new(
            2,
            "Hay otra operación de la instalación en curso",
        )),
        Err(error) => Err(error.into()),
    }
}

fn active(root: &Path) -> Result<Value> {
    let view = Installation::read(root)?;
    let Some((state, manifest)) = view.state.as_ref().zip(view.manifest.as_ref()) else {
        return Ok(json!({"generation":"","data":"","version":"","channel":"","engine":0}));
    };
    Ok(json!({
        "generation": state.active.generation,
        "data": view.data_path,
        "version": manifest.version,
        "channel": manifest.channel,
        "engine": manifest.engine(),
    }))
}

/// The only folder a package is expanded into, and the only tree that the
/// caller can ask to remove: `staging/check-<id>`.
fn check_folder(root: &Path, path: &Path) -> Result<()> {
    ensure(
        path.parent() == Some(root.join("staging").as_path())
            && path
                .file_name()
                .and_then(|name| name.to_str())
                .and_then(|name| name.strip_prefix("check-"))
                .is_some_and(|id| validation::hex(id, 32)),
        "Carpeta fuera de la comprobación de paquetes",
    )
}

/// The staged download: `staging/<sha256>.zip`.
fn staged_archive(root: &Path, archive: &Path, sha256: &str) -> Result<()> {
    ensure(
        archive == root.join("staging").join(format!("{sha256}.zip")),
        "Paquete fuera de la carpeta de descargas",
    )
}

fn expand(args: &Arguments, requested: &Path) -> Result<Value> {
    let sha256 = args.matching("-Sha256", |value| validation::hex(value, 64))?;
    let channel = args.matching("-Channel", validation::channel)?;
    let archive = args.path("-Archive")?;
    let destination = args.path("-Destination")?;
    let root = open(requested)?;
    staged_archive(&root, &archive, sha256)?;
    check_folder(&root, &destination)?;
    ensure(
        !destination.try_exists()?,
        "La carpeta de comprobación ya existe",
    )?;
    let manifest = package::expand(&archive, sha256, &destination, channel)?;
    Ok(json!({
        "version": manifest.version,
        "channel": manifest.channel,
        "engine": manifest.engine(),
        "files": manifest.files.iter().map(|file| file.size).collect::<Vec<_>>(),
    }))
}

fn update(args: &Arguments, requested: &Path) -> Result<Value> {
    let sha256 = args.matching("-Sha256", |value| validation::hex(value, 64))?;
    let version = args.matching("-Version", |value| validation::version(value).is_ok())?;
    let channel = args.matching("-Channel", validation::channel)?;
    let archive = args.path("-Archive")?;
    let root = open(requested)?;
    staged_archive(&root, &archive, sha256)?;
    free(&root, ".operation.lock")?;
    let cancel = AtomicBool::new(false);
    let mut control = operations::Control {
        cancel: &cancel,
        progress: &mut |_| {},
        checkpoint: &mut checkpoint,
        warning: &mut |note| eprintln!("{note}"),
    };
    let package = operations::Package {
        archive: &archive,
        sha256,
        version,
        channel,
    };
    // The session that asks for the update is itself an installed image.
    let parent = engine::parent_image();
    operations::update_from(&root, &package, false, &mut control, parent.as_deref())?;
    Ok(json!({}))
}

/// Production is inert. A TEST build cuts the process, or fails as a full disk
/// does, at the named boundary of the engine.
#[cfg_attr(
    not(feature = "test-installer"),
    allow(clippy::unnecessary_wraps, unused_variables)
)]
fn checkpoint(point: &str) -> Result<()> {
    #[cfg(feature = "test-installer")]
    {
        if std::env::var("VANTARE_MOTOR_QA_CUT").is_ok_and(|cut| cut == point) {
            std::process::exit(99);
        }
        if std::env::var("VANTARE_MOTOR_QA_FAIL").is_ok_and(|fail| fail == point) {
            return Err(std::io::Error::from_raw_os_error(112).into());
        }
    }
    Ok(())
}
