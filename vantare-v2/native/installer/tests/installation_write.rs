#![cfg(windows)]
#![allow(clippy::case_sensitive_file_extension_comparisons)] // Nombres que escribe el motor.
use serde_json::json;
use sha2::{Digest, Sha256};
use std::os::windows::{fs::OpenOptionsExt, process::CommandExt};
use std::{
    collections::BTreeMap,
    fs,
    io::{BufRead, BufReader, Write},
    path::{Path, PathBuf},
    process::{Command, Stdio},
    sync::atomic::{AtomicBool, Ordering},
};
use vantare_installer::{
    args::Args,
    engine::{
        self, Installation,
        context::{Context, qa_path},
        operations::Control,
        write_fs as disk,
    },
    model::Mode,
};

/// Lo que decían las órdenes de antes (confirmar, volver atrás, retirar un
/// marcador), dicho con las del lanzador (#3049). El resto es el motor.
mod operations {
    use super::Path;
    pub use vantare_installer::engine::operations::*;
    use vantare_installer::engine::{self, State, boot, store, write_fs as disk};

    #[derive(Debug, PartialEq, Eq)]
    pub enum BootRecovery {
        Restored,
        RepairRequired,
    }

    fn active(root: &Path) -> disk::Result<String> {
        Ok(State::read(root)?
            .ok_or_else(|| engine::WriteError::new(1, "Falta instalación activa"))?
            .active
            .generation)
    }
    fn refused(message: &str) -> engine::WriteError {
        engine::WriteError::new(1, message)
    }

    pub fn confirm(root: &Path) -> disk::Result<()> {
        confirm_reporting(root, &mut |note| eprintln!("{note}"))
    }
    pub fn confirm_reporting(root: &Path, note: &mut dyn FnMut(&str)) -> disk::Result<()> {
        confirm_within(root, GATHER_BUDGET, note)
    }
    /// `opened`, pero solo de una que estaba por confirmar.
    pub fn confirm_within(
        root: &Path,
        budget: std::time::Duration,
        note: &mut dyn FnMut(&str),
    ) -> disk::Result<()> {
        let id = active(root)?;
        if !root.join("boot-pending.json").try_exists()? {
            return Err(refused("No hay nada que confirmar"));
        }
        boot::opened_within(root, &id, budget, note)
    }
    /// Tres arranques sin abrir y preguntar qué arrancar.
    pub fn rollback(root: &Path) -> disk::Result<BootRecovery> {
        let id = active(root)?;
        for _ in 0..3 {
            boot::started(root, &id)?;
        }
        boot::boot(root)?;
        let engine::store::Stored::Ours(doc) = store::read(root)? else {
            return Err(refused("Sin install.json"));
        };
        if doc.status(&id) != Some(engine::ledger::Status::Failed) {
            return Err(refused("No había una versión a prueba"));
        }
        Ok(if doc.active.is_some() {
            BootRecovery::Restored
        } else {
            BootRecovery::RepairRequired
        })
    }
    /// Toda versión que falla queda rechazada: ya no hay reintento sin rechazo.
    pub fn rollback_retryable(root: &Path) -> disk::Result<BootRecovery> {
        rollback(root)
    }
    /// El lanzador pregunta: lo que sobre se retira al asentar. Dice si ha
    /// desaparecido el marcador.
    pub fn discard_stale_boot_marker(root: &Path) -> disk::Result<bool> {
        let marker = root.join("boot-pending.json");
        let existed = marker.try_exists()?;
        boot::boot(root)?;
        Ok(existed && !marker.try_exists()?)
    }
    pub fn recover_launcher(root: &Path, _: &State) -> disk::Result<()> {
        boot::boot(root).map(|_| ())
    }
}

struct LinkGuard(PathBuf);
impl Drop for LinkGuard {
    // Quita el enlace sin seguirlo (nunca `remove_dir_all`), también si el test falla.
    fn drop(&mut self) {
        let _ = fs::remove_dir(&self.0).or_else(|_| fs::remove_file(&self.0));
    }
}
struct Fixture {
    path: PathBuf,
    root: PathBuf,
}
struct Package {
    path: PathBuf,
    sha: String,
    version: String,
    channel: &'static str,
}
struct OwnedChild(std::process::Child);
impl Drop for OwnedChild {
    fn drop(&mut self) {
        if self.0.try_wait().ok().flatten().is_none() {
            let _ = self.0.kill();
        }
        let _ = self.0.wait();
    }
}
impl Drop for Fixture {
    // A passing test leaves nothing in the shared QA root; a failed one keeps its tree.
    fn drop(&mut self) {
        if !std::thread::panicking() {
            let _ = fs::remove_dir_all(&self.path);
        }
    }
}
impl Package {
    fn borrowed(&self) -> operations::Package<'_> {
        operations::Package {
            archive: &self.path,
            sha256: &self.sha,
            version: &self.version,
            channel: self.channel,
        }
    }
}
impl Fixture {
    fn new() -> Self {
        let parent = if std::env::var("CI").as_deref() == Ok("true") {
            PathBuf::from(std::env::var_os("RUNNER_TEMP").expect("CI isolated root"))
        } else {
            PathBuf::from("D:/VantareServer/qa/isa-1840")
        };
        let path = parent
            .join("p4-rust-tests")
            .join(disk::id().expect("unique ID"));
        qa_path(&path).expect("QA guard");
        fs::create_dir_all(&path).expect("fixture root");
        Self {
            root: path.join("instalación con espacios"),
            path,
        }
    }
    fn package(&self, version: &str) -> Package {
        self.package_with_resource(version, None)
    }
    fn package_with_resource(&self, version: &str, extra: Option<(&str, &[u8])>) -> Package {
        self.package_with_engine(version, extra, 2)
    }
    fn package_with_engine(
        &self,
        version: &str,
        extra: Option<(&str, &[u8])>,
        engine: u32,
    ) -> Package {
        self.build("package", version, test_members(), extra, engine)
    }
    /// The same package declared for another channel (#2812).
    fn package_for(&self, channel: &'static str, version: &str) -> Package {
        self.build_for(
            channel,
            &format!("package-{channel}"),
            version,
            test_members(),
            None,
            2,
        )
    }
    /// Electron generation: the Rust host keeps `bin/vantare-hub.exe` and the
    /// sealed `hub-ui` tree travels beside `bin`, as `build-candidate.ps1` emits it.
    fn electron(&self, version: &str) -> Package {
        self.build("electron", version, electron_members(), None, 2)
    }
    fn build(
        &self,
        tag: &str,
        version: &str,
        members: Vec<String>,
        extra: Option<(&str, &[u8])>,
        engine: u32,
    ) -> Package {
        self.build_for("beta", tag, version, members, extra, engine)
    }
    fn build_for(
        &self,
        channel: &'static str,
        tag: &str,
        version: &str,
        members: Vec<String>,
        extra: Option<(&str, &[u8])>,
        engine: u32,
    ) -> Package {
        let mut executable = inert_pe();
        // A trailing overlay keeps the PE valid and tells one package's launcher from another's.
        executable.extend_from_slice(format!("{tag}-{version}").as_bytes());
        let executable_hash = format!("{:x}", Sha256::digest(&executable));
        let mut entries = Vec::new();
        for name in members {
            let bytes = if Path::new(&name)
                .extension()
                .is_some_and(|extension| extension.eq_ignore_ascii_case("exe"))
            {
                executable.clone()
            } else if let Some(exe) = name.strip_suffix(".sha256") {
                format!(
                    "{executable_hash}  {}\n",
                    Path::new(exe)
                        .file_name()
                        .expect("PE basename")
                        .to_string_lossy()
                )
                .into_bytes()
            } else {
                b"fixture".to_vec()
            };
            entries.push((name.clone(), bytes));
        }
        if let Some((name, bytes)) = extra {
            entries.push((name.to_owned(), bytes.to_vec()));
        }
        let files: Vec<_> = entries.iter().map(|(name, bytes)| json!({"path":name,"size":bytes.len(),"sha256":format!("{:x}",Sha256::digest(bytes))})).collect();
        let manifest = json!({"schema":1,"product":"vantare-native","candidate":true,"architecture":"windows-x64","data_schema":"opaque-v1","source_sha":"0".repeat(40),"source_dirty":false,"build_profile":"Debug","version":version,"channel":channel,"engine":engine,"files":files});
        entries.push((
            "manifest.json".into(),
            serde_json::to_vec(&manifest).expect("manifest"),
        ));
        let path = self.path.join(format!("{tag}-{version}.zip"));
        let mut writer = zip::ZipWriter::new(fs::File::create(&path).expect("archive"));
        for (name, bytes) in entries {
            writer
                .start_file(
                    name,
                    zip::write::SimpleFileOptions::default()
                        .compression_method(zip::CompressionMethod::Stored),
                )
                .expect("ZIP member");
            writer.write_all(&bytes).expect("ZIP bytes");
        }
        writer.finish().expect("ZIP finish");
        let sha = format!(
            "{:x}",
            Sha256::digest(fs::read(&path).expect("archive bytes"))
        );
        Package {
            path,
            sha,
            version: version.into(),
            channel,
        }
    }
    fn install(
        &self,
        package: &Package,
        mode: Mode,
        fail_finalize: bool,
        cancel_at_copy: bool,
    ) -> disk::Result<()> {
        let cancel = AtomicBool::new(false);
        let can_cancel = std::cell::Cell::new(true);
        let mut progress = |event: vantare_installer::model::Progress| {
            can_cancel.set(event.can_cancel);
            if cancel_at_copy && event.step == "copy" {
                cancel.store(true, Ordering::Release);
            }
        };
        let mut checkpoint = |_: &str| {
            assert!(
                !can_cancel.get(),
                "transaction must disable UI cancellation"
            );
            Ok(())
        };
        let mut warning = |message: &str| eprintln!("{message}");
        let mut control = Control {
            cancel: &cancel,
            progress: &mut progress,
            checkpoint: &mut checkpoint,
            warning: &mut warning,
        };
        let mut restored = false;
        let result = operations::install(
            &self.root,
            &package.borrowed(),
            mode,
            &mut control,
            |_, restoring, _| {
                restored |= restoring;
                if fail_finalize && !restoring {
                    Err(engine::WriteError::new(1, "injected finalizer failure"))
                } else {
                    Ok(())
                }
            },
            || Ok(()),
        );
        if fail_finalize {
            assert!(
                restored,
                "Failed projection must be called again after restoring state"
            );
        }
        result
    }
    fn active(&self) -> PathBuf {
        let state = verified(&self.root)
            .expect("verified installation")
            .state
            .expect("state");
        self.root.join("generations").join(state.active.generation)
    }
    fn data(&self) -> PathBuf {
        self.active().join("data")
    }
    fn write_data(&self) {
        let data = self.data();
        fs::create_dir_all(data.join("empty/child")).expect("empty user folders");
        fs::write(data.join("opaque.bin"), b"opaque\0user\xffbytes").expect("user bytes");
    }
}

#[test]
fn first_motor_two_failure_requires_repair_and_keeps_motor_one_data() {
    let fixture = Fixture::new();
    fixture
        .install(
            &fixture.package_with_engine("1.0.0", None, 1),
            Mode::Auto,
            false,
            false,
        )
        .unwrap();
    fixture.write_data();
    let old = fixture.active();
    let before = disk::data_index(&old.join("data")).unwrap();
    fixture
        .install(&fixture.package("1.0.1"), Mode::Auto, false, false)
        .unwrap();
    let new = fixture.active();
    assert_ne!(old, new);
    assert_eq!(
        operations::rollback(&fixture.root).unwrap(),
        operations::BootRecovery::RepairRequired
    );
    assert_eq!(fixture.active(), new);
    assert_eq!(disk::data_index(&old.join("data")).unwrap(), before);
    assert!(!fixture.root.join("boot-pending.json").exists());
    let status = disk::read_json(&fixture.root.join("update-status.json"), None).unwrap();
    assert_eq!(status["state"], "repair");
}

#[test]
fn motor_two_boot_confirmation_and_rollback_are_bound_to_the_active_version() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .unwrap();
    let old = fixture.active();
    fixture
        .install(&fixture.package("1.0.1"), Mode::Auto, false, false)
        .unwrap();
    let marker = fixture.root.join("boot-pending.json");
    let mut changed = disk::read_json(&marker, None).unwrap();
    changed["version"] = "9.9.9".into();
    fs::write(&marker, changed.to_string()).unwrap();
    changed["version"] = "1.0.1".into();
    fs::write(&marker, changed.to_string()).unwrap();
    fs::write(fixture.root.join("Vantare.exe"), b"bad launcher").unwrap();
    assert_eq!(
        operations::rollback(&fixture.root).unwrap(),
        operations::BootRecovery::Restored
    );
    assert_eq!(fixture.active(), old);
    assert_eq!(
        fs::read(fixture.root.join("Vantare.exe")).unwrap(),
        fs::read(old.join("bin/vantare.exe")).unwrap()
    );
    let status = disk::read_json(&fixture.root.join("update-status.json"), None).unwrap();
    assert_eq!(status["version"], "1.0.1");
    assert_eq!(status["rejectedVersion"], "1.0.1");
    operations::status(&fixture.root, "current", "retry query", "1.0.0").unwrap();
    let status = disk::read_json(&fixture.root.join("update-status.json"), None).unwrap();
    assert_eq!(status["rejectedVersion"], "1.0.1");
    assert!(!marker.exists());
    fixture
        .install(&fixture.package("1.0.2"), Mode::Auto, false, false)
        .unwrap();
    operations::confirm(&fixture.root).unwrap();
    assert!(!marker.exists());
    assert!(operations::confirm(&fixture.root).is_err());
}

#[test]
fn stale_boot_marker_after_committed_rollback_is_removed_without_a_second_rollback() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .unwrap();
    fixture
        .install(&fixture.package("1.0.1"), Mode::Auto, false, false)
        .unwrap();
    let marker = fixture.root.join("boot-pending.json");
    let bytes = fs::read(&marker).unwrap();
    assert!(!operations::discard_stale_boot_marker(&fixture.root).unwrap());
    assert!(marker.exists());
    assert_eq!(
        operations::rollback(&fixture.root).unwrap(),
        operations::BootRecovery::Restored
    );
    let restored = fixture.active();
    fs::write(&marker, &bytes).unwrap();
    assert!(operations::discard_stale_boot_marker(&fixture.root).unwrap());
    assert!(!marker.exists());
    assert_eq!(fixture.active(), restored);
    assert!(!operations::discard_stale_boot_marker(&fixture.root).unwrap());
    // La que falló no queda de anterior.
    assert_eq!(previous_of(&fixture.root), None);
    let failed = fs::read_dir(fixture.root.join("generations"))
        .unwrap()
        .map(|entry| entry.unwrap().path())
        .find(|path| *path != restored)
        .expect("failed generation");
    fs::write(failed.join("manifest.json"), b"corrupt").unwrap();
    fs::write(&marker, &bytes).unwrap();
    assert!(operations::discard_stale_boot_marker(&fixture.root).unwrap());
    assert!(!marker.exists());
}

#[test]
fn interrupted_rollback_recovers_rejected_version_after_state_commit() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .unwrap();
    let restored = fixture.active();
    fixture
        .install(&fixture.package("1.0.1"), Mode::Auto, false, false)
        .unwrap();
    let marker_path = fixture.root.join("boot-pending.json");
    let mut marker = disk::read_json(&marker_path, None).unwrap();
    marker["rejectOnRollback"] = true.into();
    disk::publish_json(&marker_path, &marker).unwrap();
    let state_path = fixture.root.join("state.json");
    let mut state = disk::read_json(&state_path, None).unwrap();
    let failed = state["active"].clone();
    state["active"] = state["previous"].clone();
    state["previous"] = failed;
    disk::publish_json(&state_path, &state).unwrap();
    fs::remove_file(fixture.root.join("update-status.json")).unwrap();

    assert!(operations::discard_stale_boot_marker(&fixture.root).unwrap());
    assert_eq!(fixture.active(), restored);
    let status = disk::read_json(&fixture.root.join("update-status.json"), None).unwrap();
    assert_eq!(status["rejectedVersion"], "1.0.1");
    assert!(!marker_path.exists());
}

#[test]
fn rollback_restores_state_and_keeps_the_marker_when_status_cannot_be_published() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .unwrap();
    let previous = fixture.active();
    fixture
        .install(&fixture.package("1.0.1"), Mode::Auto, false, false)
        .unwrap();
    let status = fixture.root.join("update-status.json");
    fs::remove_file(&status).unwrap();
    fs::create_dir(&status).unwrap();
    // El estado vuelve atrás y el marcador se queda hasta escribir el rechazo.
    operations::rollback(&fixture.root).expect_err("rejection not published");
    assert_eq!(fixture.active(), previous);
    assert!(fixture.root.join("boot-pending.json").exists());
    fs::remove_dir(&status).unwrap();
    assert!(operations::discard_stale_boot_marker(&fixture.root).unwrap());
    assert!(!fixture.root.join("boot-pending.json").exists());
    let published = disk::read_json(&status, None).unwrap();
    assert_eq!(published["rejectedVersion"], "1.0.1");
}

#[test]
fn update_copies_exact_opaque_data_and_preserves_both_old_generations() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect("install");
    fixture.write_data();
    let original = fixture.active();
    let before = disk::data_index(&original.join("data")).expect("source data");
    fixture
        .install(&fixture.package("1.0.1"), Mode::Auto, false, false)
        .expect("update");
    let view = verified(&fixture.root).expect("verified update");
    assert_eq!(view.installed_version(), Some("1.0.1"));
    assert_eq!(disk::data_index(&fixture.data()).expect("new data"), before);
    assert_eq!(
        disk::data_index(&original.join("data")).expect("old data"),
        before
    );
    assert_eq!(
        fs::metadata(fixture.data().join("opaque.bin"))
            .expect("new metadata")
            .modified()
            .expect("new mtime"),
        fs::metadata(original.join("data/opaque.bin"))
            .expect("old metadata")
            .modified()
            .expect("old mtime")
    );
    assert_eq!(
        view.state
            .expect("state")
            .previous
            .expect("previous")
            .generation,
        original.file_name().expect("generation").to_string_lossy()
    );
    assert!(fixture.root.join("boot-pending.json").is_file());
}

#[test]
fn failed_shell_finalization_restores_the_logical_state_and_data() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect("install");
    fixture.write_data();
    let state = fs::read(fixture.root.join("state.json")).expect("state bytes");
    let data = disk::data_index(&fixture.data()).expect("data before");
    let result = fixture.install(&fixture.package("1.0.1"), Mode::Auto, true, false);
    assert!(result.is_err());
    assert_eq!(
        fs::read(fixture.root.join("state.json")).expect("restored bytes"),
        state
    );
    assert_eq!(
        disk::data_index(&fixture.data()).expect("restored data"),
        data
    );
    assert_eq!(
        fs::read_dir(fixture.root.join("generations"))
            .expect("generations")
            .count(),
        1
    );
    assert!(!fixture.root.join("boot-pending.json").exists());
    assert!(!fixture.root.join("update-status.json").exists());
}

#[test]
fn setup_over_a_pending_upgrade_preserves_the_previous_reference() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect("install");
    fixture
        .install(&fixture.package("1.0.1"), Mode::Auto, false, false)
        .expect("upgrade");
    let path = fixture.root.join("state.json");
    let before: serde_json::Value =
        serde_json::from_slice(&fs::read(&path).expect("state")).expect("JSON");
    assert!(before["previous"].is_object());
    fixture
        .install(&fixture.package("1.0.2"), Mode::Auto, false, false)
        .expect("setup over the pending one");
    let after: serde_json::Value =
        serde_json::from_slice(&fs::read(path).expect("state")).expect("JSON");
    assert_eq!(after["previous"], before["previous"]);
}

#[test]
fn corrupt_update_metadata_is_set_aside_and_setup_still_installs() {
    for (name, kept) in [
        ("boot-pending.json", "boot-pending.invalid.json"),
        ("update-status.json", "update-status.invalid.json"),
    ] {
        let fixture = Fixture::new();
        fixture
            .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
            .expect("install");
        fs::write(fixture.root.join(name), b"{ corrupt metadata").expect("corrupt fixture");
        fixture
            .install(&fixture.package("1.0.1"), Mode::Auto, false, false)
            .expect(name);
        assert_eq!(
            fs::read(fixture.root.join(kept)).expect("preserved metadata"),
            b"{ corrupt metadata"
        );
    }
}

#[test]
fn corrupt_retained_data_is_rejected_without_erasing_it() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect("install");
    let state = fs::read(fixture.root.join("state.json")).expect("state");
    let path = fixture.root.join("retained-data.json");
    fs::write(&path, b"{ corrupt metadata").expect("corrupt fixture");
    assert!(
        fixture
            .install(&fixture.package("1.0.1"), Mode::Auto, false, false)
            .is_err()
    );
    assert_eq!(
        fs::read(&path).expect("preserved metadata"),
        b"{ corrupt metadata"
    );
    assert_eq!(
        fs::read(fixture.root.join("state.json")).expect("preserved state"),
        state
    );
}

#[test]
fn cancel_at_the_last_copy_checkpoint_never_activates_a_generation() {
    let fixture = Fixture::new();
    let result = fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, true)
        .expect_err("cancelled");
    assert_eq!(result.code, 5);
    assert!(!fixture.root.join("state.json").exists());
    assert!(!fixture.root.join("generations").exists());
}

#[test]
fn failed_atomic_replacements_remove_owned_temporaries_and_preserve_targets() {
    let fixture = Fixture::new();
    fs::create_dir(&fixture.root).expect("owned root");
    for name in ["state.json", "update-status.json"] {
        let target = fixture.root.join(name);
        fs::write(&target, b"original bytes").expect("original target");
        let handle = fs::OpenOptions::new()
            .read(true)
            .share_mode(0)
            .open(&target)
            .expect("deny replace");
        if name == "state.json" {
            assert!(disk::commit_raw(&fixture.root, b"replacement", &mut |_| Ok(())).is_err());
        } else {
            let temporary = fixture.root.join("beta-owned.tmp");
            disk::write_new(&temporary, b"replacement").expect("owned temporary");
            assert!(disk::replace_temporary(&temporary, &target).is_err());
        }
        drop(handle);
        assert_eq!(
            fs::read(&target).expect("preserved target"),
            b"original bytes"
        );
        assert!(
            fs::read_dir(&fixture.root)
                .expect("root files")
                .all(|entry| {
                    entry
                        .expect("entry")
                        .path()
                        .extension()
                        .is_none_or(|extension| extension != "tmp")
                })
        );
    }
}

#[test]
fn external_hash_failure_cannot_change_existing_state_or_data() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect("install");
    fixture.write_data();
    let before = fs::read(fixture.root.join("state.json")).expect("old state");
    let mut incoming = fixture.package("1.0.1");
    incoming.sha = "0".repeat(64);
    assert!(
        fixture
            .install(&incoming, Mode::Auto, false, false)
            .is_err()
    );
    assert_eq!(
        fs::read(fixture.root.join("state.json")).expect("state unchanged"),
        before
    );
    assert_eq!(
        fs::read(fixture.data().join("opaque.bin")).expect("data unchanged"),
        b"opaque\0user\xffbytes"
    );
}

#[test]
fn uninstall_probe_uses_manifest_or_a_neutral_absence_never_a_retained_version() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect("install");
    let context = engine::context::Context::isolated(
        fixture.path.join("LocalAppData"),
        format!(
            "Software\\VantareInstallerMatrix\\{}",
            disk::id().expect("hive ID")
        ),
        fixture.path.join("shell"),
    )
    .and_then(|context| context.for_channel("beta"))
    .expect("isolated context");
    let request = engine::Request::new(
        &vantare_installer::args::Args {
            root: Some(fixture.root.clone()),
            uninstall: true,
            ..Default::default()
        },
        vantare_installer::engine::Operation::Probe,
    );
    assert_eq!(
        context
            .probe(&request)
            .expect("complete uninstall probe")
            .installed_version
            .as_deref(),
        Some("1.0.0")
    );
    let manifest_path = fixture.active().join("manifest.json");
    let bound = fs::read(&manifest_path).unwrap();
    let mut unbound = bound.clone();
    unbound.push(b' ');
    fs::write(&manifest_path, unbound).unwrap();
    assert_eq!(context.probe(&request).unwrap().installed_version, None);
    fs::write(&manifest_path, bound).unwrap();
    fs::remove_file(manifest_path).expect("simulate already removed manifest");
    fs::write(
        fixture.root.join("retained-data.json"),
        serde_json::to_vec(&json!({"schema":1,"generation":"a".repeat(32),"version":"9.9.9"}))
            .expect("retained JSON"),
    )
    .expect("untrusted display fixture");
    assert_eq!(
        context
            .probe(&request)
            .expect("partial uninstall stays usable")
            .installed_version,
        None
    );
}

#[test]
fn qa_context_cannot_fall_back_to_product_registry_or_escape_its_folders() {
    for empty in ["", " ", "\t"] {
        assert!(disk::path(Path::new(empty)).is_err());
    }
    let fixture = Fixture::new();
    for bad in [
        "C:/Users/matrix/Programs/Vantare",
        "D:/VantareServer/qa/../installed",
        "D:/VantareServer/qa-other/install",
    ] {
        assert!(qa_path(Path::new(bad)).is_err());
    }
    assert!(disk::path(&fixture.path.join(".env-never-read/file")).is_err());
    assert!(
        engine::context::Context::isolated(
            fixture.path.join("LocalAppData"),
            "Software\\Microsoft\\Windows\\CurrentVersion".into(),
            fixture.path.join("shell")
        )
        .is_err()
    );
    assert!(
        engine::context::Context::isolated(
            fixture.path.join("LocalAppData"),
            format!(
                "Software\\VantareInstallerMatrix\\{}",
                disk::id().expect("hive ID")
            ),
            PathBuf::from("C:/Users/matrix/Desktop")
        )
        .is_err()
    );
    let key = format!(
        "Software\\VantareInstallerMatrix\\{}",
        disk::id().expect("hive ID")
    );
    assert!(
        engine::context::Context::isolated(
            fixture.path.join("LocalAppData"),
            key.clone(),
            fixture.path.join("LocalAppData/child"),
        )
        .is_err()
    );
    let context = engine::context::Context::isolated(
        fixture.path.join("LocalAppData"),
        key,
        fixture.path.join("shell"),
    )
    .unwrap();
    assert!(
        context
            .validate_root(&fixture.path.join("LocalAppData/installation"))
            .is_err()
    );
    assert!(context.validate_root(&fixture.root).is_ok());
}

#[test]
fn repair_replaces_corrupt_active_without_referencing_it_for_rollback() {
    let fixture = Fixture::new();
    let package = fixture.package("1.0.0");
    fixture
        .install(&package, Mode::Auto, false, false)
        .expect("install");
    fixture.write_data();
    let old = fixture.active();
    fs::write(old.join("bin/vantare.exe"), b"corrupt PE").expect("damage only QA binary");
    assert!(verified(&fixture.root).is_err());
    fixture
        .install(&package, Mode::Repair, false, false)
        .expect("repair");
    let view = verified(&fixture.root).expect("repaired");
    assert_eq!(view.installed_version(), Some("1.0.0"));
    assert!(view.state.expect("state").previous.is_none());
    assert_eq!(
        fs::read(fixture.data().join("opaque.bin")).expect("new data"),
        fs::read(old.join("data/opaque.bin")).expect("old data")
    );
    assert!(
        !fixture.root.join("boot-pending.json").exists(),
        "ya abría: no se pone a prueba"
    );
}

#[test]
fn repair_and_update_renew_stale_root_launcher() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .unwrap();
    let launcher = fixture.root.join("Vantare.exe");
    fs::write(&launcher, b"stale root image").unwrap();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Repair, false, false)
        .unwrap();
    assert_eq!(
        fs::read(&launcher).unwrap(),
        fs::read(fixture.active().join("bin/vantare.exe")).unwrap()
    );

    fs::write(&launcher, b"stale after repair").unwrap();
    let package = fixture.package("1.0.1");
    let cancel = AtomicBool::new(false);
    let mut control = Control {
        cancel: &cancel,
        progress: &mut |_| {},
        checkpoint: &mut |_| Ok(()),
        warning: &mut |_| {},
    };
    operations::update(&fixture.root, &package.borrowed(), &mut control).unwrap();
    // Se renueva al confirmar, no al activar.
    operations::confirm(&fixture.root).unwrap();
    assert_eq!(
        fs::read(&launcher).unwrap(),
        fs::read(fixture.active().join("bin/vantare.exe")).unwrap()
    );
}

#[test]
fn user_junction_is_readable_for_start_but_blocks_data_copy() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .unwrap();
    let target = fixture.path.join("junction-target");
    fs::create_dir_all(&target).unwrap();
    let link = fixture.data().join("user-junction");
    std::os::windows::fs::symlink_dir(&target, &link).unwrap();
    let _link = LinkGuard(link.clone());
    assert_eq!(
        Installation::read(&fixture.root)
            .unwrap()
            .installed_version(),
        Some("1.0.0")
    );
    let package = fixture.package("1.0.1");
    let cancel = AtomicBool::new(false);
    let mut control = Control {
        cancel: &cancel,
        progress: &mut |_| {},
        checkpoint: &mut |_| Ok(()),
        warning: &mut |_| {},
    };
    assert!(operations::update(&fixture.root, &package.borrowed(), &mut control).is_err());
    assert_eq!(
        Installation::read(&fixture.root)
            .unwrap()
            .installed_version(),
        Some("1.0.0")
    );
    fs::remove_dir(&link).unwrap();
}

#[test]
fn retirement_uses_the_shared_reader_and_rejects_invalid_references_before_deleting() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect("install");
    fixture.write_data();
    let data = fixture.data();
    let before_data = disk::data_index(&data).expect("data index");
    let path = fixture.root.join("state.json");
    let before = disk::read_json(&path, None).expect("original state");
    for fault in [
        "schema",
        "active-reference",
        "active-hash",
        "previous-missing",
        "previous-hash",
        "channel",
    ] {
        let mut value = before.clone();
        match fault {
            "previous-missing" => {
                value.as_object_mut().unwrap().remove("previous");
            }
            "previous-hash" => {
                value["previous"] = value["active"].clone();
                value["previous"]["manifest_sha256"] = json!("invalid");
            }
            "schema" => value["schema"] = json!(2),
            "active-reference" => value["active"]["generation"] = json!("../outside"),
            "active-hash" => value["active"]["manifest_sha256"] = json!("invalid"),
            "channel" => value["channel"] = json!("nightly"),
            _ => unreachable!(),
        }
        let bytes = serde_json::to_vec(&value).expect("invalid fixture");
        fs::write(&path, &bytes).expect("isolated state fault");
        if fault == "previous-hash" {
            assert_eq!(
                Installation::read(&fixture.root).unwrap().previous_warning,
                Some("previous-corrupt")
            );
        } else {
            assert!(Installation::read(&fixture.root).is_err(), "{fault}");
        }
        let cancel = AtomicBool::new(false);
        let mut control = Control {
            cancel: &cancel,
            progress: &mut |_| {},
            checkpoint: &mut |_| Ok(()),
            warning: &mut |_| {},
        };
        let error = operations::uninstall(&fixture.root, "beta", &mut control, |_| {
            panic!("invalid state cannot reach finalization")
        })
        .expect_err("invalid retirement state");
        assert_eq!(error.code, 1, "{fault}");
        assert_eq!(fs::read(&path).expect("state retained"), bytes, "{fault}");
        assert_eq!(
            disk::data_index(&data).expect("data retained"),
            before_data,
            "{fault}"
        );
        assert!(!fixture.root.join("retained-data.json").exists(), "{fault}");
    }
}

#[test]
fn a_downgrade_leaves_the_current_state_and_data_intact() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.1"), Mode::Auto, false, false)
        .expect("install");
    fixture.write_data();
    let state = fs::read(fixture.root.join("state.json")).expect("state");
    assert_eq!(
        fixture
            .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
            .expect_err("downgrade")
            .code,
        3
    );
    assert_eq!(
        fs::read(fixture.root.join("state.json")).expect("state unchanged"),
        state
    );
    assert_eq!(
        fs::read(fixture.data().join("opaque.bin")).expect("data intact"),
        b"opaque\0user\xffbytes"
    );
}

#[test]
fn interrupted_uninstall_resumes_and_preserves_data_empty_folders_and_foreign_files() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect("install");
    fixture.write_data();
    let active = fixture.active();
    let data = disk::data_index(&active.join("data")).expect("data before");
    fs::write(active.join("bin/foreign.dll"), b"foreign bytes").expect("foreign file");
    let cancel = AtomicBool::new(false);
    let mut count = 0;
    let mut checkpoint = |point: &str| {
        if point == "uninstall-member" {
            count += 1;
        }
        if count == 3 {
            Err(engine::WriteError::new(1, "injected interruption"))
        } else {
            Ok(())
        }
    };
    let mut control = Control {
        cancel: &cancel,
        progress: &mut |_| {},
        checkpoint: &mut checkpoint,
        warning: &mut |_| {},
    };
    assert!(operations::uninstall(&fixture.root, "beta", &mut control, |_| Ok(())).is_err());
    assert!(fixture.root.join("state.json").is_file());
    // A marker that already names the active generation is not rewritten (#2893):
    // the compact copy would not survive a second serialisation.
    let marker = fixture.root.join("retained-data.json");
    let compact = serde_json::to_vec(&disk::read_json(&marker, None).expect("marker")).unwrap();
    fs::write(&marker, &compact).expect("compact marker");
    let mut control = Control {
        cancel: &cancel,
        progress: &mut |_| {},
        checkpoint: &mut |_| Ok(()),
        warning: &mut |_| {},
    };
    operations::uninstall(&fixture.root, "beta", &mut control, |_| Ok(())).expect("resume");
    assert!(!fixture.root.join("state.json").exists());
    assert_eq!(
        disk::data_index(&active.join("data")).expect("retained data"),
        data
    );
    assert_eq!(
        fs::read(active.join("bin/foreign.dll")).expect("foreign preserved"),
        b"foreign bytes"
    );
    assert!(active.join("data/empty/child").is_dir());
    assert_eq!(fs::read(&marker).expect("marker kept"), compact);
    assert_eq!(
        disk::read_json(&fixture.root.join("retained-data.json"), None).expect("retained marker")["version"],
        "1.0.0"
    );
}

#[test]
fn session_lock_and_running_image_block_mutation_without_killing_the_process() {
    let fixture = Fixture::new();
    let package = fixture.package("1.0.0");
    fixture
        .install(&package, Mode::Auto, false, false)
        .expect("install");
    let lock = disk::lock(&fixture.root, "beta-session.lock").expect("held session");
    assert_eq!(
        fixture
            .install(&package, Mode::Auto, false, false)
            .expect_err("locked")
            .code,
        2
    );
    drop(lock);
    let mut owned = OwnedChild(
        Command::new(fixture.active().join("bin/vantare.exe"))
            .args(["/D", "/Q", "/C", "echo READY&set /p value="])
            .creation_flags(0x0800_0000)
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .spawn()
            .expect("owned inert QA child"),
    );
    let child = &mut owned.0;
    let mut ready = String::new();
    BufReader::new(child.stdout.take().expect("child stdout"))
        .read_line(&mut ready)
        .expect("explicit ready handshake");
    let result = fixture.install(&package, Mode::Auto, false, false);
    let alive = child.try_wait().expect("owned child status").is_none();
    child
        .stdin
        .as_mut()
        .expect("owned stdin")
        .write_all(b"continue\r\n")
        .expect("release child");
    drop(child.stdin.take());
    let status = child.wait().expect("reap owned child");
    assert_eq!(ready.trim(), "READY");
    assert!(alive, "writer must never kill the application");
    assert!(status.success());
    assert_eq!(result.expect_err("running image guard").code, 2);
}

#[test]
fn retained_data_adoption_requires_one_copy_or_byte_identical_copies() {
    for identical in [true, false] {
        let fixture = Fixture::new();
        disk::open_root(&fixture.root, true).expect("recognized retained root");
        for (id, bytes) in [
            ("a".repeat(32), b"first".as_slice()),
            ("b".repeat(32), if identical { b"first" } else { b"other" }),
        ] {
            let data = fixture.root.join("generations").join(id).join("data");
            fs::create_dir_all(data.join("empty")).expect("retained folders");
            fs::write(data.join("user.bin"), bytes).expect("retained bytes");
        }
        let result = fixture.install(&fixture.package("1.0.0"), Mode::Auto, false, false);
        assert_eq!(result.is_ok(), identical);
        if identical {
            assert_eq!(
                fs::read(fixture.data().join("user.bin")).expect("adopted data"),
                b"first"
            );
        } else {
            assert!(!fixture.root.join("state.json").exists());
        }
        assert_eq!(
            fs::read(
                fixture
                    .root
                    .join("generations")
                    .join("b".repeat(32))
                    .join("data/user.bin")
            )
            .expect("old data preserved"),
            if identical { b"first" } else { b"other" }
        );
    }
}

#[test]
fn zip_links_duplicates_traversal_and_uncompressed_limits_are_rejected_before_activation() {
    for fault in [
        "windows-link",
        "unix-link",
        "traversal",
        "duplicate",
        "member-limit",
        "total-limit",
    ] {
        let fixture = Fixture::new();
        let mut package = fixture.package("1.0.0");
        let mut bytes = fs::read(&package.path).expect("ZIP bytes");
        let eocd = bytes
            .windows(4)
            .rposition(|v| v == b"PK\x05\x06")
            .expect("end of directory");
        let directory = usize::try_from(u32::from_le_bytes(
            bytes[eocd + 16..eocd + 20].try_into().expect("offset"),
        ))
        .expect("directory offset");
        match fault {
            "windows-link" => {
                bytes[directory + 38..directory + 42].copy_from_slice(&0x400_u32.to_le_bytes());
            }
            "unix-link" => bytes[directory + 38..directory + 42]
                .copy_from_slice(&0xa000_0000_u32.to_le_bytes()),
            "traversal" => bytes[directory + 46..directory + 49].copy_from_slice(b"../"),
            "member-limit" => bytes[directory + 24..directory + 28].copy_from_slice(
                &u32::try_from(engine::package::MEMBER_LIMIT + 1)
                    .expect("limit without ZIP64")
                    .to_le_bytes(),
            ),
            "total-limit" => {
                let mut offset = directory;
                for _ in 0..4 {
                    bytes[offset + 24..offset + 28]
                        .copy_from_slice(&(250_u32 * 1024 * 1024).to_le_bytes());
                    let length: usize = [28, 30, 32]
                        .into_iter()
                        .map(|i| {
                            usize::from(u16::from_le_bytes([
                                bytes[offset + i],
                                bytes[offset + i + 1],
                            ]))
                        })
                        .sum();
                    offset += 46 + length;
                }
            }
            "duplicate" => {
                let length: usize = [28, 30, 32]
                    .into_iter()
                    .map(|i| {
                        usize::from(u16::from_le_bytes([
                            bytes[directory + i],
                            bytes[directory + i + 1],
                        ]))
                    })
                    .sum();
                let record = bytes[directory..directory + 46 + length].to_vec();
                let size = u32::from_le_bytes(
                    bytes[eocd + 12..eocd + 16]
                        .try_into()
                        .expect("directory size"),
                );
                let count =
                    u16::from_le_bytes(bytes[eocd + 10..eocd + 12].try_into().expect("count")) + 1;
                bytes[eocd + 8..eocd + 10].copy_from_slice(&count.to_le_bytes());
                bytes[eocd + 10..eocd + 12].copy_from_slice(&count.to_le_bytes());
                bytes[eocd + 12..eocd + 16].copy_from_slice(
                    &(size + u32::try_from(record.len()).expect("record size")).to_le_bytes(),
                );
                drop(bytes.splice(eocd..eocd, record));
            }
            _ => unreachable!(),
        }
        fs::write(&package.path, &bytes).expect("isolated invalid ZIP");
        package.sha = format!("{:x}", Sha256::digest(&bytes));
        let sentinel = fixture.path.join("sentinel");
        fs::write(&sentinel, b"outside install").expect("sentinel");
        assert!(
            fixture.install(&package, Mode::Auto, false, false).is_err(),
            "{fault}"
        );
        assert!(!fixture.root.join("state.json").exists(), "{fault}");
        assert_eq!(
            fs::read(sentinel).expect("untouched sentinel"),
            b"outside install"
        );
    }
}

const MIB: u64 = 1024 * 1024;

/// How `forge_first_member` rewrites the first member of a fixture package.
struct Forge<'a> {
    tag: &'a str,
    /// Size written to the local and central headers.
    declared: u64,
    /// The signed manifest also lists `declared`; otherwise it keeps the real size.
    signed: bool,
    /// A real Deflate stream copied verbatim instead of the fixture bytes.
    stream: Option<&'a Path>,
    /// Carry the size in a ZIP64 extra field, as sizes above u32 require.
    zip64: bool,
}

/// Repacks `package` with Deflate and forges the declared size of its first
/// member. The external SHA is recomputed, so `expand` reaches the size checks;
/// no payload of the declared size is ever created.
fn forge_first_member(fixture: &Fixture, package: &Package, forge: &Forge) -> (PathBuf, String) {
    let mut source = zip::ZipArchive::new(fs::File::open(&package.path).expect("source ZIP"))
        .expect("source directory");
    let first = source
        .by_index_raw(0)
        .expect("first member")
        .name()
        .to_owned();
    let mut stream = forge.stream.map(|path| {
        zip::ZipArchive::new(fs::File::open(path).expect("stream ZIP")).expect("stream directory")
    });
    let path = fixture.path.join(format!("{}.zip", forge.tag));
    let mut writer = zip::ZipWriter::new(fs::File::create(&path).expect("deflated ZIP"));
    let deflated = zip::write::SimpleFileOptions::default()
        .compression_method(zip::CompressionMethod::Deflated);
    for index in 0..source.len() {
        let name = source
            .by_index_raw(index)
            .expect("source member")
            .name()
            .to_owned();
        if index == 0
            && let Some(stream) = stream.as_mut()
        {
            writer
                .raw_copy_file_rename(stream.by_index_raw(0).expect("stream member"), name)
                .expect("raw stream");
            continue;
        }
        writer
            .start_file(name.clone(), deflated.large_file(forge.zip64 && index == 0))
            .expect("deflated member");
        let mut member = source.by_index(index).expect("source member");
        if name == "manifest.json" && forge.signed {
            let mut manifest: serde_json::Value =
                serde_json::from_reader(&mut member).expect("manifest");
            for file in manifest["files"].as_array_mut().expect("manifest files") {
                if file["path"] == first.as_str() {
                    file["size"] = json!(forge.declared);
                }
            }
            writer
                .write_all(&serde_json::to_vec(&manifest).expect("manifest bytes"))
                .expect("signed manifest");
        } else {
            std::io::copy(&mut member, &mut writer).expect("repack fixture");
        }
    }
    writer.finish().expect("ZIP finish");
    let mut bytes = fs::read(&path).expect("deflated bytes");
    let eocd = bytes
        .windows(4)
        .rposition(|value| value == b"PK\x05\x06")
        .expect("EOCD");
    let directory = usize::try_from(u32::from_le_bytes(
        bytes[eocd + 16..eocd + 20]
            .try_into()
            .expect("directory offset"),
    ))
    .expect("directory position");
    assert_eq!(&bytes[..4], b"PK\x03\x04");
    if forge.zip64 {
        // large_file: both headers say 0xFFFFFFFF and carry the same ZIP64 block,
        // [tag 0x0001, length 16, uncompressed u64, compressed u64].
        for extra in [30 + first.len(), directory + 46 + first.len()] {
            assert_eq!(&bytes[extra..extra + 4], &[1, 0, 16, 0], "ZIP64 block");
            bytes[extra + 4..extra + 12].copy_from_slice(&forge.declared.to_le_bytes());
        }
    } else {
        let declared = u32::try_from(forge.declared).expect("declared without ZIP64");
        bytes[22..26].copy_from_slice(&declared.to_le_bytes());
        bytes[directory + 24..directory + 28].copy_from_slice(&declared.to_le_bytes());
    }
    fs::write(&path, &bytes).expect("isolated malformed ZIP");
    let sha = format!("{:x}", Sha256::digest(&bytes));
    (path, sha)
}

/// A real Deflate bomb: `size` zero bytes in a stream of a few hundred KiB.
fn zero_stream(fixture: &Fixture, size: u64) -> PathBuf {
    let path = fixture.path.join("zero-stream.zip");
    let mut writer = zip::ZipWriter::new(fs::File::create(&path).expect("stream ZIP"));
    writer
        .start_file(
            "zeros",
            zip::write::SimpleFileOptions::default()
                .compression_method(zip::CompressionMethod::Deflated)
                .compression_level(Some(6)),
        )
        .expect("stream member");
    let block = vec![0_u8; 1024 * 1024];
    let mut left = size;
    while left > 0 {
        let chunk = usize::try_from(left.min(MIB)).expect("chunk");
        writer.write_all(&block[..chunk]).expect("zeros");
        left -= MIB.min(left);
    }
    writer.finish().expect("stream finish");
    path
}

fn first_member_size(package: &Package) -> u64 {
    zip::ZipArchive::new(fs::File::open(&package.path).expect("source ZIP"))
        .expect("source directory")
        .by_index_raw(0)
        .expect("first member")
        .size()
}

fn rejected_before_any_write(path: &Path, sha: &str, destination: &Path) {
    assert!(engine::package::expand(path, sha, destination, "beta").is_err());
    assert!(
        !destination.exists(),
        "a rejected member reached extraction"
    );
}

#[test]
fn zip_uncompressed_size_is_a_streaming_limit_even_if_the_directory_lies() {
    let fixture = Fixture::new();
    let package = fixture.package("1.0.0");
    // Directory and signed manifest agree on one byte; the real Deflate stream
    // contains an inert PE fixture. This tests the extraction bound itself.
    let forge = Forge {
        tag: "understated-deflate",
        declared: 1,
        signed: true,
        stream: None,
        zip64: false,
    };
    let (path, sha) = forge_first_member(&fixture, &package, &forge);
    let destination = fixture.path.join("partial");
    assert!(engine::package::expand(&path, &sha, &destination, "beta").is_err());
    let written = fs::metadata(destination.join(&test_members()[0])).expect("streaming started");
    assert!(
        written.len() <= 2,
        "declared one byte, wrote {} bytes",
        written.len()
    );
    // It stops at the forged member: nothing after it reaches the disk.
    assert!(!destination.join(&test_members()[1]).exists());
}

#[test]
fn a_directory_size_that_differs_from_the_signed_manifest_is_rejected_before_any_write() {
    let fixture = Fixture::new();
    let package = fixture.package("1.0.0");
    let real = first_member_size(&package);
    for (tag, declared) in [("directory-short", 1), ("directory-long", real + 1)] {
        let forge = Forge {
            tag,
            declared,
            signed: false,
            stream: None,
            zip64: false,
        };
        let (path, sha) = forge_first_member(&fixture, &package, &forge);
        let capacity = engine::package::Capacity::read(&path).expect("declared sizes");
        assert!(capacity.check().is_ok(), "{tag} is within every limit");
        rejected_before_any_write(&path, &sha, &fixture.path.join(tag));
    }
}

#[test]
fn member_limit_is_inclusive_on_the_declared_size_and_a_lying_size_still_fails() {
    let fixture = Fixture::new();
    let package = fixture.package("1.0.0");
    let limit = engine::package::MEMBER_LIMIT;
    let first = &test_members()[0];
    // Exactly at the limit, signed too: accepted before extraction, so the
    // member starts streaming and only the overstated size (a forged
    // ZIP-bomb header) fails.
    let at = Forge {
        tag: "member-at-limit",
        declared: limit,
        signed: true,
        stream: None,
        zip64: false,
    };
    let (path, sha) = forge_first_member(&fixture, &package, &at);
    let capacity = engine::package::Capacity::read(&path).expect("declared sizes");
    assert_eq!(capacity.largest, limit);
    assert!(capacity.check().is_ok());
    let destination = fixture.path.join("at-limit");
    assert!(engine::package::expand(&path, &sha, &destination, "beta").is_err());
    let written = fs::metadata(destination.join(first))
        .expect("the declared limit admitted extraction")
        .len();
    assert!(written < limit, "declared {limit}, wrote {written} bytes");
    // One byte more: rejected from the declared size alone, before any write.
    let over = Forge {
        tag: "member-over-limit",
        declared: limit + 1,
        ..at
    };
    let (path, sha) = forge_first_member(&fixture, &package, &over);
    let capacity = engine::package::Capacity::read(&path).expect("declared sizes");
    assert_eq!(capacity.largest, limit + 1);
    assert!(capacity.check().is_err());
    rejected_before_any_write(&path, &sha, &fixture.path.join("over-limit"));
}

#[test]
fn a_zip64_member_above_u32_is_rejected_before_any_write() {
    let fixture = Fixture::new();
    let package = fixture.package("1.0.0");
    let declared = 5 * 1024 * MIB;
    let forge = Forge {
        tag: "zip64-member",
        declared,
        signed: true,
        stream: None,
        zip64: true,
    };
    let (path, sha) = forge_first_member(&fixture, &package, &forge);
    let capacity = engine::package::Capacity::read(&path).expect("ZIP64 sizes");
    assert_eq!(capacity.largest, declared);
    assert!(capacity.check().is_err());
    rejected_before_any_write(&path, &sha, &fixture.path.join("zip64"));
}

#[test]
fn a_real_deflate_bomb_is_bounded_whether_its_size_is_signed_or_forged() {
    let fixture = Fixture::new();
    let package = fixture.package("1.0.0");
    let real = engine::package::MEMBER_LIMIT + 16 * MIB;
    let stream = zero_stream(&fixture, real);
    let compressed = fs::metadata(&stream).expect("stream size").len();
    assert!(real / compressed > 500, "ratio {}", real / compressed);
    eprintln!(
        "bomba: {real} B en {compressed} B (ratio {})",
        real / compressed
    );
    // Honest sizes, signed: the member limit rejects it from the directory alone.
    let honest = Forge {
        tag: "honest-bomb",
        declared: real,
        signed: true,
        stream: Some(&stream),
        zip64: false,
    };
    let (path, sha) = forge_first_member(&fixture, &package, &honest);
    rejected_before_any_write(&path, &sha, &fixture.path.join("honest"));
    // A small forged size, signed as well: extraction stops one byte past it.
    let forged = Forge {
        tag: "forged-bomb",
        declared: 4096,
        ..honest
    };
    let (path, sha) = forge_first_member(&fixture, &package, &forged);
    let destination = fixture.path.join("forged");
    assert!(engine::package::expand(&path, &sha, &destination, "beta").is_err());
    let written = fs::metadata(destination.join(&test_members()[0]))
        .expect("streaming started")
        .len();
    assert!(written <= 4097, "declared 4096, wrote {written} bytes");
    assert!(!destination.join(&test_members()[1]).exists());
}

/// The feed update of `package` in an owned child that exits abruptly at
/// `point`, as a power cut or a killed session would leave it.
fn cut_update_at(fixture: &Fixture, package: &Package, point: &str) {
    cut_at(fixture, package, point, false);
}
fn cut_at(fixture: &Fixture, package: &Package, point: &str, setup: bool) {
    let temp = fixture.path.join(format!("temp-{point}"));
    fs::create_dir(&temp).expect("isolated temp");
    let input = fixture.path.join(format!("request-{point}.json"));
    fs::write(&input,serde_json::to_vec(&json!({"root":fixture.root,"archive":package.path,"sha256":package.sha,"version":package.version,"stopAt":point,"setup":setup})).expect("guarded request")).expect("request file");
    let output = Command::new(std::env::current_exe().expect("owned libtest child"))
        .args([
            "--exact",
            "checkpoint_process_worker",
            "--ignored",
            "--nocapture",
        ])
        .env("VANTARE_P4_CRASH_REQUEST", input)
        .env("TEMP", &temp)
        .env("TMP", &temp)
        .env("LOCALAPPDATA", fixture.path.join("LocalAppData"))
        .creation_flags(0x0800_0000)
        .output()
        .expect("owned crash fixture child");
    assert_eq!(
        output.status.code(),
        Some(90),
        "{point}: {}",
        String::from_utf8_lossy(&output.stderr)
    );
}

#[test]
fn abrupt_process_exit_at_staged_and_commit_never_leaves_torn_state() {
    for point in ["staged", "before-commit", "after-commit"] {
        let fixture = Fixture::new();
        fixture
            .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
            .expect("initial install");
        fixture.write_data();
        let old = fs::read(fixture.root.join("state.json")).expect("old state bytes");
        let package = fixture.package("1.0.1");
        cut_update_at(&fixture, &package, point);
        let view = verified(&fixture.root).expect("fully valid state after abrupt exit");
        assert_eq!(
            view.installed_version(),
            Some(if point == "after-commit" {
                "1.0.1"
            } else {
                "1.0.0"
            })
        );
        if point != "after-commit" {
            assert_eq!(
                fs::read(fixture.root.join("state.json")).expect("old bytes untouched"),
                old
            );
        }
        assert_eq!(
            fs::read(fixture.data().join("opaque.bin")).expect("data ready before activation"),
            b"opaque\0user\xffbytes"
        );
        if point != "after-commit" {
            // Nada nombra todavía la preparada: no hay marcador.
            assert!(!fixture.root.join("boot-pending.json").exists());
            let active = fixture.active();
            let orphan = fs::read_dir(fixture.root.join("generations"))
                .expect("generations")
                .map(|entry| entry.expect("entry").path())
                .find(|path| *path != active)
                .expect("staged generation reached disk");
            let locked = if point == "before-commit" {
                Some(
                    fs::OpenOptions::new()
                        .read(true)
                        .share_mode(0)
                        .open(orphan.join(&test_members()[0]))
                        .expect("lock one orphan member"),
                )
            } else {
                None
            };
            operations::discard_stale_boot_marker(&fixture.root).expect("next start");
            assert_eq!(
                orphan.exists(),
                locked.is_some(),
                "failed cleanup is best effort"
            );
            drop(locked);
            let cancel = AtomicBool::new(false);
            let mut control = Control {
                cancel: &cancel,
                progress: &mut |_| {},
                checkpoint: &mut |_| Ok(()),
                warning: &mut |_| {},
            };
            operations::update(&fixture.root, &package.borrowed(), &mut control)
                .expect("next update succeeds");
            assert_eq!(
                verified(&fixture.root).unwrap().installed_version(),
                Some("1.0.1")
            );
        }
    }
}

// Deliberately not a standalone gate: the parent test runs this helper three times
// with an owned process and asserts its abrupt exit and committed disk bytes.
#[test]
#[ignore = "subprocess fixture for abrupt_process_exit_at_staged_and_commit"]
fn checkpoint_process_worker() {
    let input = PathBuf::from(
        std::env::var_os("VANTARE_P4_CRASH_REQUEST").expect("explicit child request"),
    );
    qa_path(&input).expect("guarded child input");
    let value = disk::read_json(&input, Some(65536)).expect("finite QA request");
    let root = PathBuf::from(value["root"].as_str().expect("root"));
    let archive = PathBuf::from(value["archive"].as_str().expect("archive"));
    qa_path(&root).expect("guarded root");
    qa_path(&archive).expect("guarded archive");
    let point = value["stopAt"].as_str().expect("checkpoint");
    assert!(["staged", "before-commit", "after-commit"].contains(&point));
    let cancel = AtomicBool::new(false);
    let mut checkpoint = |actual: &str| {
        if actual == point {
            std::process::exit(90);
        }
        Ok(())
    };
    let mut control = Control {
        cancel: &cancel,
        progress: &mut |_| {},
        checkpoint: &mut checkpoint,
        warning: &mut |_| {},
    };
    let package = operations::Package {
        archive: &archive,
        sha256: value["sha256"].as_str().expect("sha"),
        version: value["version"].as_str().expect("version"),
        channel: "beta",
    };
    if value["setup"] == true {
        operations::install(
            &root,
            &package,
            Mode::Auto,
            &mut control,
            |_, _, _| Ok(()),
            || Ok(()),
        )
        .expect("setup reaches checkpoint");
    } else {
        operations::update(&root, &package, &mut control).expect("update reaches checkpoint");
    }
    panic!("requested checkpoint was not reached");
}

// Captured package metadata remains a fixture, never a production allowlist.
fn test_members() -> Vec<String> {
    let manifest: serde_json::Value =
        serde_json::from_slice(include_bytes!("../fixtures/manifest-full.json"))
            .expect("full QA manifest");
    manifest["files"]
        .as_array()
        .expect("manifest files")
        .iter()
        .map(|file| file["path"].as_str().expect("manifest path").to_owned())
        .filter(|name| name != "candidate.ps1")
        .collect()
}

#[test]
fn authenticated_package_accepts_a_resource_unknown_to_the_installed_engine() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .unwrap();
    let grown = fixture.package_with_resource(
        "1.0.1",
        Some(("assets/future-resource.bin", b"future resource")),
    );
    fixture.install(&grown, Mode::Auto, false, false).unwrap();
    assert_eq!(
        fs::read(fixture.active().join("assets/future-resource.bin")).unwrap(),
        b"future resource"
    );
}

#[test]
fn uninstall_keeps_unreferenced_binaries_with_their_path_and_reason_in_the_log() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .unwrap();
    fixture.write_data();
    let active = fixture.active();
    let before = disk::data_index(&active.join("data")).unwrap();
    let orphan = disk::path(&fixture.root.join("generations").join("d".repeat(32))).unwrap();
    fs::create_dir_all(orphan.join("bin")).unwrap();
    fs::create_dir_all(orphan.join("data/empty")).unwrap();
    let executable = orphan.join("bin/orphan.exe");
    fs::write(&executable, b"unreferenced own bytes").unwrap();
    fs::write(
        orphan.join("manifest.json"),
        include_bytes!("../fixtures/manifest-rc.json"),
    )
    .unwrap();
    fs::write(active.join("bin/foreign.dll"), b"foreign bytes").unwrap();
    let cancel = AtomicBool::new(false);
    let mut diagnostics = Vec::new();
    let mut warning = |message: &str| diagnostics.push(message.to_owned());
    let mut control = Control {
        cancel: &cancel,
        progress: &mut |_| {},
        checkpoint: &mut |_| Ok(()),
        warning: &mut warning,
    };
    operations::uninstall(&fixture.root, "beta", &mut control, |_| Ok(())).unwrap();
    assert!(!fixture.root.join("state.json").exists());
    assert_eq!(fs::read(&executable).unwrap(), b"unreferenced own bytes");
    assert!(orphan.join("manifest.json").is_file());
    assert!(orphan.join("data/empty").is_dir());
    assert_eq!(
        fs::read(active.join("bin/foreign.dll")).unwrap(),
        b"foreign bytes"
    );
    assert_eq!(disk::data_index(&active.join("data")).unwrap(), before);
    // Its manifest does not list that binary, so nothing proves it is ours.
    assert!(noted(
        &diagnostics,
        &executable,
        "no figura en el manifiesto"
    ));
}

#[test]
fn activation_passes_cached_metadata_without_reopening_the_old_manifest() {
    use std::os::windows::fs::OpenOptionsExt;
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .unwrap();
    let old_manifest = fixture.active().join("manifest.json");
    let incoming = fixture.package("1.0.1");
    let mut held = None;
    let mut checkpoint = |point: &str| {
        if point == "staged" {
            held = Some(
                fs::OpenOptions::new()
                    .read(true)
                    .share_mode(0)
                    .open(&old_manifest)?,
            );
        }
        Ok(())
    };
    let cancel = AtomicBool::new(false);
    let mut control = Control {
        cancel: &cancel,
        progress: &mut |_| {},
        checkpoint: &mut checkpoint,
        warning: &mut |_| {},
    };
    operations::install(
        &fixture.root,
        &incoming.borrowed(),
        Mode::Auto,
        &mut control,
        |_, restoring, projection| {
            assert!(!restoring);
            assert_eq!(projection.unwrap().1, "1.0.1");
            Ok(())
        },
        || Ok(()),
    )
    .unwrap();
    assert!(held.is_some());
    drop(held);
    assert_eq!(
        verified(&fixture.root).unwrap().installed_version(),
        Some("1.0.1")
    );
}

fn verified(root: &Path) -> Result<Installation, engine::ReadError> {
    let mut view = Installation::read(root)?;
    view.verify(root)?;
    Ok(view)
}

#[test]
fn denied_state_restoration_preserves_committed_state_and_does_not_project_an_old_snapshot() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .unwrap();
    let incoming = fixture.package("1.0.1");
    let mut state_lock = None;
    let mut projected_old = false;
    let cancel = AtomicBool::new(false);
    let mut warnings = Vec::new();
    let mut warning = |message: &str| warnings.push(message.to_owned());
    let mut control = Control {
        cancel: &cancel,
        progress: &mut |_| {},
        checkpoint: &mut |_| Ok(()),
        warning: &mut warning,
    };
    let result = operations::install(
        &fixture.root,
        &incoming.borrowed(),
        Mode::Auto,
        &mut control,
        |_, restoring, _| {
            projected_old |= restoring;
            if !restoring {
                state_lock = Some(
                    fs::OpenOptions::new()
                        .read(true)
                        .share_mode(1)
                        .open(fixture.root.join("state.json"))?,
                );
            }
            Err(engine::WriteError::new(1, "injected projection failure"))
        },
        || Ok(()),
    );
    assert!(result.is_err());
    assert!(!projected_old);
    drop(state_lock);
    assert_eq!(
        verified(&fixture.root).unwrap().installed_version(),
        Some("1.0.1")
    );
    assert!(fixture.root.join("boot-pending.json").is_file());
    assert_ne!(warnings, [] as [std::string::String; 0]);
}

#[test]
fn integrity_checks_reject_a_sidecar_reparse_before_attempting_to_read_it() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .unwrap();
    let mut view = Installation::read(&fixture.root).unwrap();
    let sidecar = fixture.active().join("bin/vantare.exe.sha256");
    let canary = fixture.path.join("unread-canary.bin");
    fs::write(&canary, b"must not be opened").unwrap();
    let _held = fs::OpenOptions::new()
        .read(true)
        .share_mode(0)
        .open(&canary)
        .unwrap();
    fs::remove_file(&sidecar).unwrap();
    std::os::windows::fs::symlink_file(&canary, &sidecar).unwrap();
    let _sidecar = LinkGuard(sidecar.clone());
    assert!(matches!(
        view.verify(&fixture.root),
        Err(engine::ReadError::Invalid(_))
    ));
}

#[test]
fn repair_without_active_state_rejects_before_touching_a_pending_cleanup() {
    let fixture = Fixture::new();
    let package = fixture.package("1.0.0");
    fixture.install(&package, Mode::Auto, false, false).unwrap();
    fixture.write_data();
    let data = fixture.data();
    let before = disk::data_index(&data).unwrap();
    let cancel = AtomicBool::new(false);
    let mut control = Control {
        cancel: &cancel,
        progress: &mut |_| {},
        checkpoint: &mut |_| Ok(()),
        warning: &mut |_| {},
    };
    operations::uninstall(&fixture.root, "beta", &mut control, |_| Ok(())).unwrap();
    let marker = fixture.root.join("installer-cleanup.json");
    fs::write(&marker, b"pending cleanup sentinel").unwrap();
    let error = operations::install(
        &fixture.root,
        &package.borrowed(),
        Mode::Repair,
        &mut control,
        |_, _, _| panic!("invalid repair cannot finalize"),
        || panic!("invalid repair cannot prepare or mutate pending cleanup"),
    )
    .expect_err("repair needs active state before pending-cleanup handling");
    assert_eq!(error.code, 3);
    assert_eq!(fs::read(&marker).unwrap(), b"pending cleanup sentinel");
    assert_eq!(disk::data_index(&data).unwrap(), before);
    assert!(!fixture.root.join("state.json").exists());
}

// Electron generation (ISA-2737, P4 of #1995). Paths of the sealed Electron
// 45.2.3 tree in the P3 candidate receipt; only names travel here and the bytes
// are inert fixtures: no Electron, host or window is ever started.
const HUB_UI: [&str; 21] = [
    "LICENSE",
    "LICENSES.chromium.html",
    "chrome_100_percent.pak",
    "chrome_200_percent.pak",
    "d3dcompiler_47.dll",
    "dxcompiler.dll",
    "electron_wer.dll",
    "ffmpeg.dll",
    "icudtl.dat",
    "locales/en-US.pak",
    "locales/es.pak",
    "resources.pak",
    "resources/app.asar",
    "snapshot_blob.bin",
    "v8_context_snapshot.bin",
    "vantare-hub-ui.exe",
    "vantare-hub-ui.exe.sha256",
    "version",
    "vk_swiftshader.dll",
    "vk_swiftshader_icd.json",
    "vulkan-1.dll",
];
const ELECTRON: &str = "hub-ui/vantare-hub-ui.exe";
const ASAR: &str = "hub-ui/resources/app.asar";
type Index = BTreeMap<PathBuf, Option<(u64, String)>>;

fn inert_pe() -> Vec<u8> {
    let system = PathBuf::from(std::env::var_os("WINDIR").expect("Windows root"));
    fs::read(system.join("System32/cmd.exe")).expect("inert PE fixture")
}
fn electron_members() -> Vec<String> {
    let added = [
        "bin/vantare-overlays-rune.exe",
        "bin/vantare-overlays-rune.exe.sha256",
        "licenses/hub-web-notices.txt",
    ];
    test_members()
        .into_iter()
        .chain(added.map(String::from))
        .chain(HUB_UI.iter().map(|name| format!("hub-ui/{name}")))
        .collect()
}
fn index(path: &Path) -> Index {
    disk::data_index(path).expect("content index")
}
fn children(path: &Path) -> usize {
    fs::read_dir(path).expect("directory").count()
}
fn utf16(text: &str) -> Vec<u8> {
    text.encode_utf16().flat_map(u16::to_le_bytes).collect()
}
fn contains(bytes: &[u8], needle: &[u8]) -> bool {
    bytes.windows(needle.len()).any(|window| window == needle)
}
/// Another program keeps the file open for reading, as a mapped image or a scanner does.
fn hold(path: &Path) -> fs::File {
    fs::OpenOptions::new()
        .read(true)
        .share_mode(1)
        .open(path)
        .expect("held file")
}
struct Sink(
    fn(vantare_installer::model::Progress),
    fn(&str) -> disk::Result<()>,
    fn(&str),
);
impl Sink {
    fn new() -> Self {
        Self(|_| {}, |_| Ok(()), |message| eprintln!("{message}"))
    }
    fn control<'a>(&'a mut self, cancel: &'a AtomicBool) -> Control<'a> {
        Control {
            cancel,
            progress: &mut self.0,
            checkpoint: &mut self.1,
            warning: &mut self.2,
        }
    }
}

/// Injected Windows projection: a QA HKCU prefix and shell folders, never the real ones.
struct Shell {
    context: Context,
    payload: PathBuf,
    registry: String,
    folders: PathBuf,
}
impl Drop for Shell {
    fn drop(&mut self) {
        let _ = windows_registry::CURRENT_USER.remove_tree(&self.registry);
    }
}
/// Real `ACCESS_DENIED` when reading one QA file; the ACE is always removed.
/// A file on purpose: a session holding the backup and restore privileges
/// renames and creates directories regardless of a deny ACE on the folder.
struct Denied(PathBuf);
impl Denied {
    fn new(path: &Path) -> Self {
        Self::icacls(path, "/deny", "*S-1-1-0:(RD)");
        Self(path.to_path_buf())
    }
    fn icacls(path: &Path, action: &str, entry: &str) {
        qa_path(path).expect("QA guard");
        let system = PathBuf::from(std::env::var_os("WINDIR").expect("Windows root"));
        let status = Command::new(system.join("System32/icacls.exe"))
            .arg(path)
            .args([action, entry])
            .creation_flags(0x0800_0000)
            .stdout(Stdio::null())
            .status()
            .expect("icacls");
        assert!(status.success(), "icacls {action}");
    }
}
impl Drop for Denied {
    fn drop(&mut self) {
        Self::icacls(&self.0, "/remove:d", "*S-1-1-0");
    }
}

impl Fixture {
    fn shell(&self) -> Shell {
        self.shell_in(self.path.join("shell"))
    }
    fn shell_in(&self, folders: PathBuf) -> Shell {
        let registry = format!(
            "Software\\VantareInstallerMatrix\\{}",
            disk::id().expect("hive ID")
        );
        self.shell_with("beta", folders, registry)
    }
    /// A product context over the given injected HKCU subkey and shell folders,
    /// so two products can share the same simulated user (#2812).
    fn shell_with(&self, channel: &str, folders: PathBuf, registry: String) -> Shell {
        let payload = self.path.join("payload");
        fs::create_dir_all(&payload).expect("payload");
        fs::write(payload.join("Uninstall.exe"), inert_pe()).expect("inert uninstaller");
        fs::write(payload.join("installer-notices.txt"), b"notices").expect("notices");
        Shell {
            context: Context::isolated(
                self.path.join("LocalAppData"),
                registry.clone(),
                folders.clone(),
            )
            .and_then(|context| context.for_channel(channel))
            .expect("isolated context"),
            payload,
            registry,
            folders,
        }
    }
    /// Same composition as the product `Session`: Probe carries the stored
    /// options, then one engine transaction ends in the real `shell::sync`.
    fn setup(
        &self,
        shell: &Shell,
        package: &Package,
        mode: Mode,
        autostart: Option<bool>,
    ) -> disk::Result<()> {
        let root = disk::path(&self.root)?;
        let arguments = Args {
            root: Some(root.clone()),
            ..Args::default()
        };
        let mut request = engine::Request::new(&arguments, engine::Operation::Install);
        let found = shell.context.probe(&request)?;
        (request.mode, request.desktop) = (mode, found.desktop);
        request.autostart = autostart.unwrap_or(found.autostart);
        let previous = engine::context::options(&root, false)?;
        let (cancel, mut sink) = (AtomicBool::new(false), Sink::new());
        operations::install(
            &root,
            &package.borrowed(),
            mode,
            &mut sink.control(&cancel),
            |control, restoring, projection| {
                let options = engine::shell::Options {
                    request: &request,
                    previous: previous.as_ref(),
                    payload: &shell.payload,
                    restoring,
                };
                engine::shell::sync(
                    &root,
                    &shell.context,
                    projection,
                    &options,
                    control.progress,
                    control.warning,
                )
            },
            || engine::prepare_orphan(&shell.context, &root),
        )
    }
    fn remove(&self, shell: &Shell) -> disk::Result<()> {
        let root = disk::path(&self.root)?;
        let arguments = Args {
            root: Some(root.clone()),
            uninstall: true,
            ..Args::default()
        };
        let request = engine::Request::new(&arguments, engine::Operation::Uninstall);
        let previous = engine::context::options(&root, true)?;
        let (cancel, mut sink) = (AtomicBool::new(false), Sink::new());
        let channel = shell.context.product()?.channel;
        operations::uninstall(&root, channel, &mut sink.control(&cancel), |control| {
            let options = engine::shell::Options {
                request: &request,
                previous: previous.as_ref(),
                payload: &shell.payload,
                restoring: false,
            };
            engine::shell::sync(
                &root,
                &shell.context,
                None,
                &options,
                control.progress,
                control.warning,
            )
        })
    }
    /// Opaque user tree as the Electron Hub leaves it: a damaged ("protected")
    /// document, unknown and read-only files, Chromium-like names, empty folders.
    fn write_documents(&self) {
        let data = self.data();
        let documents: [(&str, &[u8]); 6] = [
            ("hub/hub-settings.json", b"{protected-after-start"),
            ("hub/hub-ui/Local State", b"{\"profile\":1}"),
            ("hub/hub-ui/Local Storage/leveldb/3.log", b"\0leveldb\xff"),
            ("Vantare/native/layout.json", b"{\"revision\":7}"),
            ("Vantare/native/rights.bin", b"read-only"),
            ("desconocido sin extensión", b""),
        ];
        for (name, bytes) in documents {
            let path = data.join(name);
            fs::create_dir_all(path.parent().expect("parent")).expect("user folders");
            fs::write(path, bytes).expect("user document");
        }
        fs::create_dir_all(data.join("hub/hub-ui/Cache/vacía")).expect("empty folder");
        let path = data.join("Vantare/native/rights.bin");
        let mut permissions = fs::metadata(&path).expect("metadata").permissions();
        permissions.set_readonly(true);
        fs::set_permissions(path, permissions).expect("read-only document");
    }
}

/// Start menu and Startup run the root launcher of this root, never the host or Electron.
fn assert_launcher_links(fixture: &Fixture, shell: &Shell, startup: bool) {
    let root = disk::path(&fixture.root).expect("root");
    let launch = format!("--root -Root \"{}\"", root.display());
    let mut links = vec![(
        "Programs/Vantare/Vantare Simracing Suite.lnk",
        launch.clone(),
    )];
    if startup {
        links.push(("Startup/Vantare.lnk", format!("{launch} --background")));
    }
    for (name, arguments) in links {
        let bytes = fs::read(shell.folders.join(name)).expect("own link");
        assert!(contains(&bytes, &utf16(&arguments)), "{name}");
        for foreign in ["vantare-hub", "hub-ui"] {
            assert!(
                !contains(&bytes, &utf16(foreign)) && !contains(&bytes, foreign.as_bytes()),
                "{name}: {foreign}"
            );
        }
    }
}

#[test]
fn fresh_setup_installs_the_electron_tree_behind_the_root_launcher() {
    let fixture = Fixture::new();
    let shell = fixture.shell();
    fixture
        .setup(&shell, &fixture.electron("1.0.0"), Mode::Auto, Some(true))
        .unwrap();
    let view = verified(&fixture.root).unwrap();
    assert_eq!(view.installed_version(), Some("1.0.0"));
    assert_eq!(view.manifest.as_ref().unwrap().engine(), 2);
    let active = fixture.active();
    for name in HUB_UI {
        assert!(active.join("hub-ui").join(name).is_file(), "{name}");
    }
    assert_eq!(children(&active.join("data")), 0);
    assert!(!fixture.root.join("boot-pending.json").exists());
    assert_eq!(
        fs::read(fixture.root.join("Vantare.exe")).unwrap(),
        fs::read(active.join("bin/vantare.exe")).unwrap()
    );
    assert_launcher_links(&fixture, &shell, true);
    assert_eq!(
        shell.context.install_location().unwrap(),
        Some(disk::path(&fixture.root).unwrap().display().to_string())
    );
}

#[test]
fn relay_from_a_gpui_motor_two_generation_copies_data_and_keeps_options_and_links() {
    let fixture = Fixture::new();
    let shell = fixture.shell();
    fixture
        .setup(&shell, &fixture.package("1.0.0"), Mode::Auto, Some(true))
        .unwrap();
    fixture.write_documents();
    let old = fixture.active();
    let before = index(&old.join("data"));
    let options = fs::read(fixture.root.join("installer-ui.json")).unwrap();
    fixture
        .setup(&shell, &fixture.electron("1.0.1"), Mode::Auto, None)
        .unwrap();
    let view = verified(&fixture.root).unwrap();
    assert_eq!(view.installed_version(), Some("1.0.1"));
    let new = fixture.active();
    assert!(new.join(ELECTRON).is_file() && !old.join("hub-ui").exists());
    assert_eq!(index(&new.join("data")), before);
    assert_eq!(index(&old.join("data")), before);
    let copied = fs::metadata(new.join("data/Vantare/native/rights.bin")).unwrap();
    assert!(copied.permissions().readonly());
    assert_eq!(
        view.state.unwrap().previous.unwrap().generation,
        old.file_name().unwrap().to_string_lossy()
    );
    assert_eq!(
        fs::read(fixture.root.join("installer-ui.json")).unwrap(),
        options
    );
    let launcher = fs::read(fixture.root.join("Vantare.exe")).unwrap();
    // Mientras está a prueba, la supervisa el lanzador ya confirmado.
    assert_eq!(launcher, fs::read(old.join("bin/vantare.exe")).unwrap());
    assert_ne!(launcher, fs::read(new.join("bin/vantare.exe")).unwrap());
    assert_launcher_links(&fixture, &shell, true);
    let marker = disk::read_json(&fixture.root.join("boot-pending.json"), None).unwrap();
    assert_eq!(marker["version"], "1.0.1");
}

#[test]
fn rollback_after_the_relay_returns_to_gpui_and_keeps_both_data_snapshots_apart() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .unwrap();
    fixture.write_documents();
    let old = fixture.active();
    let before = index(&old.join("data"));
    fixture
        .install(&fixture.electron("1.0.1"), Mode::Auto, false, false)
        .unwrap();
    let new = fixture.active();
    // B wrote its own documents before failing to confirm its boot.
    fs::write(new.join("data/hub/hub-settings.json"), b"{\"by\":\"B\"}").unwrap();
    fs::write(new.join("data/hub/hub-ui/Preferences"), b"{}").unwrap();
    let diverged = index(&new.join("data"));
    assert_ne!(diverged, before);
    assert_eq!(
        operations::rollback(&fixture.root).unwrap(),
        operations::BootRecovery::Restored
    );
    assert_eq!(fixture.active(), old);
    assert_eq!(index(&old.join("data")), before);
    assert_eq!(index(&new.join("data")), diverged);
    let launcher = fs::read(fixture.root.join("Vantare.exe")).unwrap();
    assert_eq!(launcher, fs::read(old.join("bin/vantare.exe")).unwrap());
    assert_ne!(launcher, fs::read(new.join("bin/vantare.exe")).unwrap());
    let status = disk::read_json(&fixture.root.join("update-status.json"), None).unwrap();
    assert_eq!(status["state"], "rollback");
    assert_eq!(status["rejectedVersion"], "1.0.1");
}

#[test]
fn repair_restores_a_damaged_electron_tree_and_keeps_the_data() {
    let fixture = Fixture::new();
    let package = fixture.electron("1.0.0");
    fixture.install(&package, Mode::Auto, false, false).unwrap();
    fixture.write_documents();
    let old = fixture.active();
    let before = index(&old.join("data"));
    fs::write(old.join(ASAR), b"tampered").unwrap();
    fs::remove_file(old.join("hub-ui/locales/es.pak")).unwrap();
    assert!(verified(&fixture.root).is_err());
    let other = fixture.electron("1.0.1");
    assert_eq!(
        fixture
            .install(&other, Mode::Repair, false, false)
            .unwrap_err()
            .code,
        3
    );
    fixture
        .install(&package, Mode::Repair, false, false)
        .unwrap();
    let view = verified(&fixture.root).unwrap();
    assert_eq!(view.installed_version(), Some("1.0.0"));
    assert!(view.state.unwrap().previous.is_none());
    let new = fixture.active();
    assert_ne!(new, old);
    assert_eq!(fs::read(new.join(ASAR)).unwrap(), b"fixture");
    assert_eq!(index(&new.join("data")), before);
    assert_eq!(index(&old.join("data")), before);
}

#[test]
fn older_setup_is_rejected_over_electron_without_touching_the_generation() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.electron("1.0.1"), Mode::Auto, false, false)
        .unwrap();
    fixture.write_documents();
    let tree = index(&fixture.root.join("generations"));
    let state = fs::read(fixture.root.join("state.json")).unwrap();
    for older in [fixture.package("1.0.0"), fixture.electron("1.0.0")] {
        assert_eq!(
            fixture
                .install(&older, Mode::Auto, false, false)
                .unwrap_err()
                .code,
            3
        );
    }
    assert_eq!(fs::read(fixture.root.join("state.json")).unwrap(), state);
    assert_eq!(index(&fixture.root.join("generations")), tree);
    assert_eq!(children(&fixture.root.join("staging")), 0);
}

/// One fault while Setup relays GPUI to Electron: the GPUI generation stays
/// active, nothing of the failed attempt remains and a retry succeeds.
fn relay_fault(fault: &str) {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect("GPUI generation");
    fixture.write_documents();
    let old = fixture.active();
    let before = index(&old.join("data"));
    let state = fs::read(fixture.root.join("state.json")).expect("state");
    let electron = fixture.electron("1.0.1");
    // Either document fault stops the data copy once the new generation is
    // already in place, so the rollback has a half-built generation to retire.
    let document = old.join("data/hub/hub-settings.json");
    let denied = (fault == "access-denied").then(|| Denied::new(&document));
    let busy = (fault == "busy-document").then(|| {
        fs::OpenOptions::new()
            .read(true)
            .share_mode(0)
            .open(&document)
            .expect("exclusive document")
    });
    let cancel = AtomicBool::new(false);
    // ERROR_DISK_FULL once the data copy has finished. A volume that is
    // really full is not reproduced on the server or in CI.
    let mut checkpoint = |point: &str| {
        if fault == "disk-full" && point == "staged" {
            return Err(engine::WriteError::from(std::io::Error::from_raw_os_error(
                112,
            )));
        }
        Ok(())
    };
    let mut control = Control {
        cancel: &cancel,
        progress: &mut |_| {},
        checkpoint: &mut checkpoint,
        warning: &mut |message| eprintln!("{message}"),
    };
    let error = operations::install(
        &fixture.root,
        &electron.borrowed(),
        Mode::Auto,
        &mut control,
        |_, _, _| panic!("a failed relay cannot reach the Windows projection"),
        || Ok(()),
    )
    .expect_err(fault);
    drop((denied, busy));
    // Ocupado tiene su propio código; no es un fallo de la instalación.
    let code = if fault == "busy-document" { 2 } else { 1 };
    assert_eq!(error.code, code, "{fault}");
    let after = fs::read(fixture.root.join("state.json")).expect("state");
    assert_eq!(after, state, "{fault}");
    assert_eq!(fixture.active(), old, "{fault}");
    assert_eq!(index(&old.join("data")), before, "{fault}");
    assert_eq!(children(&fixture.root.join("generations")), 1, "{fault}");
    assert_eq!(children(&fixture.root.join("staging")), 0, "{fault}");
    assert!(!fixture.root.join("boot-pending.json").exists(), "{fault}");
    fixture
        .install(&electron, Mode::Auto, false, false)
        .expect(fault);
    assert_eq!(index(&fixture.data()), before, "{fault}");
}

#[test]
fn injected_disk_full_during_the_relay_keeps_gpui_active_and_can_be_retried() {
    relay_fault("disk-full");
}

#[test]
fn denied_document_during_the_relay_keeps_gpui_active_and_can_be_retried() {
    relay_fault("access-denied");
}

#[test]
fn busy_document_during_the_relay_keeps_gpui_active_and_can_be_retried() {
    relay_fault("busy-document");
}

#[test]
fn open_electron_image_blocks_setup_repair_and_uninstall_before_any_change() {
    let fixture = Fixture::new();
    let package = fixture.electron("1.0.0");
    fixture.install(&package, Mode::Auto, false, false).unwrap();
    fixture.write_documents();
    let tree = index(&fixture.root.join("generations"));
    let state = fs::read(fixture.root.join("state.json")).unwrap();
    let image = hold(&fixture.active().join(ELECTRON));
    for (incoming, mode) in [
        (fixture.electron("1.0.1"), Mode::Auto),
        (package, Mode::Repair),
    ] {
        assert_eq!(
            fixture
                .install(&incoming, mode, false, false)
                .unwrap_err()
                .code,
            2
        );
    }
    let (cancel, mut sink) = (AtomicBool::new(false), Sink::new());
    let error = operations::uninstall(&fixture.root, "beta", &mut sink.control(&cancel), |_| {
        panic!("a blocked uninstall cannot reach the Windows projection")
    })
    .unwrap_err();
    assert_eq!(error.code, 2);
    drop(image);
    assert_eq!(fs::read(fixture.root.join("state.json")).unwrap(), state);
    assert_eq!(index(&fixture.root.join("generations")), tree);
    assert!(!fixture.root.join("retained-data.json").exists());
}

#[test]
fn startup_and_foreign_links_survive_the_relay_and_uninstall() {
    let fixture = Fixture::new();
    let shell = fixture.shell();
    // Another installation of the same user owns its accesses in the same folders.
    let other = Fixture::new();
    let other_shell = other.shell_in(shell.folders.clone());
    other
        .setup(
            &other_shell,
            &other.electron("1.0.0"),
            Mode::Auto,
            Some(true),
        )
        .unwrap();
    let mut foreign: Vec<_> = [
        "Programs/Vantare/Vantare Simracing Suite.lnk",
        "Programs/Vantare/Desinstalar.lnk",
        "DesktopDirectory/Vantare Simracing Suite.lnk",
        "Startup/Vantare.lnk",
    ]
    .into_iter()
    .map(|name| shell.folders.join(name))
    .map(|path| (fs::read(&path).unwrap(), path))
    .collect();
    let intact = |foreign: &[(Vec<u8>, PathBuf)]| {
        for (bytes, path) in foreign {
            assert_eq!(&fs::read(path).unwrap(), bytes, "{}", path.display());
        }
    };
    // Its mandatory accesses stop this Setup before anything is activated.
    assert!(
        fixture
            .setup(&shell, &fixture.electron("1.0.0"), Mode::Auto, Some(true))
            .is_err()
    );
    assert!(!fixture.root.join("state.json").exists());
    intact(&foreign);
    // Only its desktop and Startup accesses remain from here on.
    for (_, path) in foreign.drain(..2) {
        fs::remove_file(path).unwrap();
    }
    fixture
        .setup(&shell, &fixture.package("1.0.0"), Mode::Auto, Some(false))
        .unwrap();
    fixture
        .setup(&shell, &fixture.electron("1.0.1"), Mode::Auto, None)
        .unwrap();
    assert_launcher_links(&fixture, &shell, false);
    intact(&foreign);
    // Asking for autostart cannot take the foreign access over: Setup fails and restores.
    operations::confirm(&fixture.root).unwrap();
    assert!(
        fixture
            .setup(&shell, &fixture.electron("1.0.2"), Mode::Auto, Some(true))
            .is_err()
    );
    assert_eq!(
        verified(&fixture.root).unwrap().installed_version(),
        Some("1.0.1")
    );
    intact(&foreign);
    fixture.remove(&shell).unwrap();
    intact(&foreign);
    assert!(!shell.folders.join("Programs/Vantare").exists());
    assert_eq!(
        verified(&other.root).unwrap().installed_version(),
        Some("1.0.0")
    );
}

#[test]
fn uninstall_retires_every_own_electron_member_and_keeps_data_and_foreign_files() {
    let fixture = Fixture::new();
    let shell = fixture.shell();
    fixture
        .setup(&shell, &fixture.package("1.0.0"), Mode::Auto, Some(true))
        .unwrap();
    fixture.write_documents();
    let old = fixture.active();
    fixture
        .setup(&shell, &fixture.electron("1.0.1"), Mode::Auto, None)
        .unwrap();
    let new = fixture.active();
    fs::write(new.join("data/hub/hub-settings.json"), b"{\"by\":\"B\"}").unwrap();
    let data = [&old, &new].map(|generation| index(&generation.join("data")));
    assert_ne!(data[0], data[1]);
    let foreign = [
        "hub-ui/debug.log",
        "hub-ui/resources/ajeno.bin",
        "bin/foreign.dll",
    ];
    for name in foreign {
        fs::write(new.join(name), name).unwrap();
    }
    // The shared reader of Setup and Repair refuses a generation with unlisted
    // files; uninstalling and installing again (below) keeps the data.
    assert!(matches!(
        Installation::read(&fixture.root),
        Err(engine::ReadError::Invalid(_))
    ));
    // A member kept open by another program stops the retirement; it can be resumed.
    let asar = hold(&new.join(ASAR));
    assert!(fixture.remove(&shell).is_err());
    assert!(fixture.root.join("state.json").is_file());
    assert!(shell.context.has_registration().unwrap());
    drop(asar);
    fixture.remove(&shell).unwrap();
    for (generation, members) in [(&old, test_members()), (&new, electron_members())] {
        for member in members.iter().map(String::as_str).chain(["manifest.json"]) {
            assert!(!generation.join(member).exists(), "{member}");
        }
    }
    assert!(!old.join("bin").exists() && !new.join("hub-ui/locales").exists());
    for name in foreign {
        assert_eq!(fs::read(new.join(name)).unwrap(), name.as_bytes(), "{name}");
    }
    assert_eq!(
        [&old, &new].map(|generation| index(&generation.join("data"))),
        data
    );
    let retained = disk::read_json(&fixture.root.join("retained-data.json"), None).unwrap();
    assert_eq!(retained["version"], "1.0.1");
    assert_eq!(
        retained["generation"],
        *new.file_name().unwrap().to_string_lossy()
    );
    assert!(!fixture.root.join("state.json").exists());
    assert!(!fixture.root.join("Vantare.exe").exists());
    assert!(!shell.context.has_registration().unwrap());
    assert!(!shell.folders.join("Programs/Vantare").exists());
    assert!(!shell.folders.join("Startup/Vantare.lnk").exists());
    // Installing again adopts the newest retained copy; an older Setup is refused.
    assert_eq!(
        fixture
            .install(&fixture.electron("1.0.0"), Mode::Auto, false, false)
            .unwrap_err()
            .code,
        3
    );
    fixture
        .install(&fixture.electron("1.0.1"), Mode::Auto, false, false)
        .unwrap();
    assert_eq!(index(&fixture.data()), data[1]);
    assert_eq!(index(&old.join("data")), data[0]);
}

#[test]
fn motor_one_relay_never_returns_to_the_old_launcher_and_repair_keeps_the_data() {
    let fixture = Fixture::new();
    let shell = fixture.shell();
    fixture
        .install(
            &fixture.package_with_engine("1.0.0", None, 1),
            Mode::Auto,
            false,
            false,
        )
        .unwrap();
    fixture.write_documents();
    let old = fixture.active();
    let before = index(&old.join("data"));
    assert!(!fixture.root.join("Vantare.exe").exists());
    let electron = fixture.electron("1.0.1");
    fixture
        .setup(&shell, &electron, Mode::Auto, Some(false))
        .unwrap();
    let new = fixture.active();
    assert_eq!(index(&new.join("data")), before);
    // The Electron generation never confirms its boot.
    assert_eq!(
        operations::rollback(&fixture.root).unwrap(),
        operations::BootRecovery::RepairRequired
    );
    assert_eq!(fixture.active(), new);
    let launcher = fs::read(fixture.root.join("Vantare.exe")).unwrap();
    assert_eq!(launcher, fs::read(new.join("bin/vantare.exe")).unwrap());
    assert_ne!(launcher, fs::read(old.join("bin/vantare.exe")).unwrap());
    assert_launcher_links(&fixture, &shell, false);
    let status = disk::read_json(&fixture.root.join("update-status.json"), None).unwrap();
    assert_eq!(status["state"], "repair");
    assert_eq!(index(&old.join("data")), before);
    fixture
        .setup(&shell, &electron, Mode::Repair, None)
        .unwrap();
    let repaired = fixture.active();
    assert_ne!(repaired, new);
    assert_eq!(
        verified(&fixture.root).unwrap().installed_version(),
        Some("1.0.1")
    );
    assert_eq!(index(&repaired.join("data")), before);
    assert_eq!(index(&old.join("data")), before);
}

// Generations left without a reference (#2740, PR 1 of 2). Confirm and
// Uninstall retire their binaries, by content, and never their `data`.
impl Fixture {
    fn confirm(&self) -> Vec<String> {
        let mut notes = Vec::new();
        operations::confirm_reporting(&self.root, &mut |note| notes.push(note.to_owned()))
            .expect("confirmed boot");
        notes
    }
    fn upgrade(&self, version: &str, mode: Mode) -> PathBuf {
        self.install(&self.electron(version), mode, false, false)
            .expect(version);
        self.active()
    }
    /// A (1.0.0) is `previous` and B (1.0.1) is active with its boot confirmed;
    /// each keeps its own snapshot of the documents. One more update leaves A
    /// without a reference.
    fn two_generations(&self) -> [PathBuf; 2] {
        let a = self.upgrade("1.0.0", Mode::Auto);
        self.write_documents();
        let b = self.upgrade("1.0.1", Mode::Auto);
        assert_eq!(self.confirm(), [] as [String; 0]);
        fs::write(a.join("data/solo en A.bin"), b"only in A").expect("unique document");
        [a, b]
    }
}
fn names(directory: &Path) -> Vec<String> {
    let mut names: Vec<_> = fs::read_dir(directory)
        .expect("directory")
        .map(|entry| {
            entry
                .expect("entry")
                .file_name()
                .into_string()
                .expect("name")
        })
        .collect();
    names.sort();
    names
}
/// The ways a note may name a path: the notes of Confirm, Uninstall and the
/// adoption name it from the root of its installation (`<raíz>`).
fn shown(path: &Path) -> [String; 2] {
    let path = disk::path(path).expect("path");
    let text = path.display().to_string();
    let root = path
        .ancestors()
        .find(|ancestor| ancestor.join(".vantare-native").is_file());
    let relative = root.map_or_else(|| text.clone(), |root| disk::relative(root, &text));
    [text, relative]
}
fn noted(notes: &[String], path: &Path, reason: &str) -> bool {
    notes.iter().any(|note| {
        shown(path).iter().any(|path| note.contains(path.as_str())) && note.contains(reason)
    })
}

#[test]
fn confirm_retires_the_binaries_of_the_generation_without_reference_and_keeps_its_data() {
    let fixture = Fixture::new();
    let [a, b] = fixture.two_generations();
    let (whole_a, data_a) = (index(&a), index(&a.join("data")));
    let c = fixture.upgrade("1.0.2", Mode::Auto);
    assert_eq!(index(&a), whole_a, "applying an update retires nothing");
    let whole_b = index(&b);
    let notes = fixture.confirm();
    assert_eq!(names(&a), ["data"]);
    assert_eq!(index(&a.join("data")), data_a);
    assert_eq!(index(&b), whole_b, "previous keeps the way back");
    let view = verified(&fixture.root).unwrap();
    assert_eq!(fixture.active(), c);
    assert!(view.usable_previous().is_some());
    assert!(noted(&notes, &a, "retirados") && notes.len() == 1);
    // Updating a healthy C keeps it as `previous`: B is the next one retired,
    // and nothing is said again about A, which only holds data.
    let whole_c = index(&c);
    let next = fixture.upgrade("1.0.3", Mode::Auto);
    assert_eq!(index(&b), whole_b);
    let notes = fixture.confirm();
    assert_eq!([names(&a), names(&b)], [["data"], ["data"]]);
    assert_eq!(index(&a.join("data")), data_a);
    assert_eq!(index(&c), whole_c);
    assert_eq!(fixture.active(), next);
    assert!(noted(&notes, &b, "retirados") && notes.len() == 1);
}

#[test]
fn confirm_after_repair_retires_the_damaged_generation_except_what_no_longer_matches() {
    let fixture = Fixture::new();
    let damaged = fixture.upgrade("1.0.0", Mode::Auto);
    fixture.write_documents();
    fs::write(damaged.join(ASAR), b"tampered").unwrap();
    fs::remove_file(damaged.join("hub-ui/locales/es.pak")).unwrap();
    let (whole, data) = (index(&damaged), index(&damaged.join("data")));
    let repaired = fixture.upgrade("1.0.0", Mode::Repair);
    assert_eq!(index(&damaged), whole, "repairing retires nothing");
    // Reparar no se estrena: recoge la primera que se confirma después.
    fixture.upgrade("1.0.1", Mode::Auto);
    let notes = fixture.confirm();
    assert_eq!(names(&damaged), ["data", "hub-ui", "manifest.json"]);
    assert_eq!(
        index(&damaged.join("hub-ui"))
            .into_keys()
            .collect::<Vec<_>>(),
        [
            PathBuf::from("resources"),
            PathBuf::from("resources/app.asar")
        ]
    );
    assert_eq!(fs::read(damaged.join(ASAR)).unwrap(), b"tampered");
    assert!(noted(&notes, &damaged.join(ASAR), "SHA-256"));
    assert_eq!(index(&damaged.join("data")), data);
    let view = verified(&fixture.root).unwrap();
    assert_eq!(
        view.state.unwrap().previous.unwrap().generation,
        generation_name(&repaired)
    );
}

#[test]
fn a_failed_generation_survives_the_rollback_and_is_retired_at_the_next_confirm() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .unwrap();
    fixture.write_documents();
    let a = fixture.active();
    let b = fixture.upgrade("1.0.1", Mode::Auto);
    // B wrote its own documents before failing to confirm its boot.
    fs::write(b.join("data/hub/hub-settings.json"), b"{\"by\":\"B\"}").unwrap();
    let (whole_b, data_b) = (index(&b), index(&b.join("data")));
    assert_eq!(
        operations::rollback(&fixture.root).unwrap(),
        operations::BootRecovery::Restored
    );
    assert_eq!(fixture.active(), a);
    assert_eq!(index(&b), whole_b, "the rollback retires nothing");
    let c = fixture.upgrade("1.0.2", Mode::Auto);
    assert_eq!(index(&b), whole_b, "nor does the next update");
    let whole_a = index(&a);
    let notes = fixture.confirm();
    assert_eq!(names(&b), ["data"]);
    assert_eq!(index(&b.join("data")), data_b, "what B wrote is kept");
    assert_eq!(index(&a), whole_a);
    assert_eq!(fixture.active(), c);
    assert!(verified(&fixture.root).is_ok() && noted(&notes, &b, "retirados"));
}

#[test]
fn a_rejected_confirmation_a_rollback_or_an_unreadable_reference_retire_nothing() {
    let fixture = Fixture::new();
    let [a, b] = fixture.two_generations();
    let c = fixture.upgrade("1.0.2", Mode::Auto);
    let whole = [&a, &b, &c].map(|generation| index(generation));
    let unchanged = |step: &str| {
        assert_eq!(
            [&a, &b, &c].map(|generation| index(generation)),
            whole,
            "{step}"
        );
    };
    // C never confirms: going back to B leaves A, already without a reference, alone.
    assert_eq!(
        operations::rollback(&fixture.root).unwrap(),
        operations::BootRecovery::Restored
    );
    unchanged("rollback");
    // `previous` can no longer be decoded: nobody knows which folder it meant.
    fixture.upgrade("1.0.3", Mode::Auto);
    let path = fixture.root.join("state.json");
    let mut state = disk::read_json(&path, None).unwrap();
    state["previous"]["manifest_sha256"] = json!(5);
    fs::write(&path, state.to_string()).unwrap();
    let notes = fixture.confirm();
    unchanged("unreadable previous reference");
    assert!(noted(
        &notes,
        &fixture.root.join("generations"),
        "state.json"
    ));
    assert!(!fixture.root.join("boot-pending.json").exists());
}

#[test]
fn foreign_folders_inside_generations_are_left_alone_and_logged() {
    let fixture = Fixture::new();
    let [a, _] = fixture.two_generations();
    let generations = fixture.root.join("generations");
    let foreign = [
        ("copia de seguridad", "nombre"),
        ("ABCDEFABCDEFABCDEFABCDEFABCDEFAB", "nombre"),
        ("ffffffffffffffffffffffffffffffff", "manifiesto"),
    ]
    .map(|(name, reason)| (generations.join(name), reason));
    // Two are whole copies of A, manifest included, under a name that is not
    // a generation's; the third has the right name and no manifest.
    for (folder, _) in &foreign[..2] {
        disk::copy_data(&a, folder).unwrap();
    }
    let unknown = &foreign[2].0;
    fs::create_dir_all(unknown.join("bin")).unwrap();
    fs::create_dir_all(unknown.join("data")).unwrap();
    fs::write(unknown.join("bin/tool.exe"), inert_pe()).unwrap();
    fs::write(unknown.join("data/user.bin"), b"user bytes").unwrap();
    fs::write(generations.join("nota.txt"), b"loose file").unwrap();
    let before: Vec<_> = foreign.iter().map(|(folder, _)| index(folder)).collect();
    fixture.upgrade("1.0.2", Mode::Auto);
    let notes = fixture.confirm();
    for ((folder, reason), before) in foreign.iter().zip(before) {
        assert_eq!(index(folder), before, "{}", folder.display());
        assert!(noted(&notes, folder, reason), "{reason}: {notes:?}");
    }
    assert_eq!(
        fs::read(generations.join("nota.txt")).unwrap(),
        b"loose file"
    );
    assert_eq!(names(&a), ["data"], "the real orphan is still retired");
}

#[test]
fn an_orphan_without_a_trustworthy_manifest_is_kept_whole_and_logged() {
    for fault in ["corrupt", "other-channel", "missing"] {
        let fixture = Fixture::new();
        let [a, _] = fixture.two_generations();
        fixture.upgrade("1.0.2", Mode::Auto);
        let manifest = a.join("manifest.json");
        match fault {
            "corrupt" => fs::write(&manifest, b"{ not a manifest").unwrap(),
            "missing" => fs::remove_file(&manifest).unwrap(),
            _ => {
                let mut other = disk::read_json(&manifest, None).unwrap();
                other["channel"] = "nightly".into();
                fs::write(&manifest, other.to_string()).unwrap();
            }
        }
        let whole = index(&a);
        let notes = fixture.confirm();
        assert_eq!(index(&a), whole, "{fault}");
        assert!(noted(&notes, &a, "manifiesto"), "{fault}: {notes:?}");
    }
}

#[test]
fn altered_and_unlisted_files_of_an_orphan_are_kept_and_logged() {
    let fixture = Fixture::new();
    let [a, _] = fixture.two_generations();
    fixture.upgrade("1.0.2", Mode::Auto);
    let data = index(&a.join("data"));
    // Same size as the declared member: the size alone proves nothing.
    let kept = [
        ("hub-ui/version", b"FIXTURE".as_slice(), "SHA-256"),
        (ASAR, b"edited by someone", "SHA-256"),
        (
            "hub-ui/debug.log",
            b"unlisted",
            "no figura en el manifiesto",
        ),
    ];
    for (name, bytes, _) in kept {
        fs::write(a.join(name), bytes).unwrap();
    }
    let notes = fixture.confirm();
    for (name, bytes, reason) in kept {
        assert_eq!(fs::read(a.join(name)).unwrap(), bytes, "{name}");
        assert!(noted(&notes, &a.join(name), reason), "{name}: {notes:?}");
    }
    assert_eq!(names(&a), ["data", "hub-ui", "manifest.json"]);
    assert_eq!(index(&a.join("hub-ui")).len(), 4, "three files, one folder");
    assert_eq!(index(&a.join("data")), data);
}

/// One member of the orphan cannot be retired now. The sweep keeps and logs
/// it without failing the confirmation, and the next sweep finishes the job.
fn orphan_fault(fault: &str) {
    let fixture = Fixture::new();
    let [a, _] = fixture.two_generations();
    fixture.upgrade("1.0.2", Mode::Auto);
    let (whole, data) = (index(&a), index(&a.join("data")));
    let member = a.join(if fault == "open-image" {
        ELECTRON
    } else {
        ASAR
    });
    let denied = (fault == "access-denied").then(|| Denied::new(&member));
    let busy = (fault != "access-denied").then(|| hold(&member));
    let notes = fixture.confirm();
    drop((denied, busy));
    assert!(noted(&notes, &member, "motivo"), "{fault}: {notes:?}");
    if fault == "open-image" {
        assert_eq!(index(&a), whole, "a live image keeps the whole generation");
    } else {
        assert_eq!(names(&a), ["data", "hub-ui", "manifest.json"], "{fault}");
        assert_eq!(fs::read(&member).expect("member"), b"fixture", "{fault}");
    }
    assert_eq!(index(&a.join("data")), data, "{fault}");
    fixture.upgrade("1.0.3", Mode::Auto);
    fixture.confirm();
    assert_eq!(names(&a), ["data"], "{fault}");
    assert_eq!(index(&a.join("data")), data, "{fault}");
}

#[test]
fn busy_member_of_an_orphan_is_kept_until_the_next_sweep() {
    orphan_fault("busy-member");
}

#[test]
fn denied_member_of_an_orphan_is_kept_until_the_next_sweep() {
    orphan_fault("access-denied");
}

#[test]
fn open_image_keeps_the_whole_orphan_until_the_next_sweep() {
    orphan_fault("open-image");
}

#[test]
fn a_sweep_cut_short_is_finished_by_the_next_one() {
    // What an interruption leaves on disk: some members already gone, or all
    // of them and their folders; the manifest is always the last to go.
    for cut in ["half", "all-but-manifest"] {
        let fixture = Fixture::new();
        let [a, _] = fixture.two_generations();
        fixture.upgrade("1.0.2", Mode::Auto);
        let data = index(&a.join("data"));
        let step = if cut == "half" { 2 } else { 1 };
        for member in electron_members().iter().step_by(step) {
            fs::remove_file(a.join(member)).unwrap();
        }
        if cut == "all-but-manifest" {
            for folder in names(&a) {
                if a.join(&folder).is_dir() && folder != "data" {
                    fs::remove_dir_all(a.join(folder)).unwrap();
                }
            }
            assert_eq!(names(&a), ["data", "manifest.json"]);
        }
        assert_eq!(fixture.confirm().len(), usize::from(cut == "half"), "{cut}");
        assert_eq!(names(&a), ["data"], "{cut}");
        assert_eq!(index(&a.join("data")), data, "{cut}");
    }
}

#[test]
fn uninstall_retires_orphan_binaries_and_never_touches_a_data_folder() {
    let fixture = Fixture::new();
    let [a, b] = fixture.two_generations();
    let c = fixture.upgrade("1.0.2", Mode::Auto);
    fs::write(a.join("bin/ajeno.dll"), b"foreign bytes").unwrap();
    let data = [&a, &b, &c].map(|generation| index(&generation.join("data")));
    let cancel = AtomicBool::new(false);
    let (mut count, mut notes) = (0, Vec::new());
    // The first attempt is interrupted while it retires the referenced members.
    let mut checkpoint = |_: &str| {
        count += 1;
        if count == 3 {
            return Err(engine::WriteError::new(1, "injected interruption"));
        }
        Ok(())
    };
    let mut warning = |note: &str| notes.push(note.to_owned());
    let mut control = Control {
        cancel: &cancel,
        progress: &mut |_| {},
        checkpoint: &mut checkpoint,
        warning: &mut warning,
    };
    assert!(operations::uninstall(&fixture.root, "beta", &mut control, |_| Ok(())).is_err());
    operations::uninstall(&fixture.root, "beta", &mut control, |_| Ok(())).expect("resumed");
    assert!(!fixture.root.join("state.json").exists());
    assert_eq!(names(&a), ["bin", "data", "manifest.json"]);
    assert_eq!(names(&a.join("bin")), ["ajeno.dll"]);
    assert_eq!(fs::read(a.join("bin/ajeno.dll")).unwrap(), b"foreign bytes");
    assert_eq!([names(&b), names(&c)], [["data"], ["data"]]);
    assert_eq!(
        [&a, &b, &c].map(|generation| index(&generation.join("data"))),
        data
    );
    assert!(noted(
        &notes,
        &a.join("bin/ajeno.dll"),
        "no figura en el manifiesto"
    ));
    assert!(noted(&notes, &a, "retirados"));
}

// Installation log (#2752, point 1). The launcher has no console, so the notes
// of the engine are also written inside the installation: capped, with paths
// relative to the root, and never able to fail Confirm or Uninstall.
const LOG: &str = "installer-log.txt";
const OLD_LOG: &str = "installer-log.old.txt";
/// The notes of the log, once each line proves its `YYYY-MM-DD hh:mm:ssZ` stamp.
fn logged(root: &Path) -> Vec<String> {
    let text = fs::read_to_string(root.join(LOG)).expect("installation log");
    let note = |line: &str| {
        let (stamp, note) = line.split_at(21);
        let shape = stamp.replace(|digit: char| digit.is_ascii_digit(), "0");
        assert_eq!(shape, "0000-00-00 00:00:00Z ", "{line}");
        note.to_owned()
    };
    text.lines().map(note).collect()
}

#[test]
fn a_note_names_the_root_however_its_path_is_written() {
    let note = r"se conserva \\?\C:\Users\Ana\Vantare\a; c:\users\ana\VANTARE\b";
    for root in [r"\\?\C:\Users\Ana\Vantare", r"C:\Users\Ana\Vantare"] {
        let shown = disk::relative(Path::new(root), note);
        assert_eq!(shown, r"se conserva <raíz>\a; <raíz>\b", "{root}");
    }
}

#[test]
fn confirm_and_uninstall_write_their_notes_to_the_installation_log() {
    let fixture = Fixture::new();
    let [a, _] = fixture.two_generations();
    assert!(!fixture.root.join(LOG).exists(), "nothing to say, no log");
    fixture.upgrade("1.0.2", Mode::Auto);
    fs::write(a.join("hub-ui/debug.log"), b"unlisted").unwrap();
    // The entry point of the launcher: nobody receives the notes.
    operations::confirm(&fixture.root).expect("confirmed boot");
    let notes = logged(&fixture.root);
    assert_eq!(notes.len(), 2, "{notes:?}");
    assert!(notes[0].contains("debug.log") && notes[0].contains("no figura en el manifiesto"));
    assert!(notes[1].contains("retirados"));
    // Nothing of the machine outside the installation reaches the log.
    let outside = disk::path(&fixture.path).unwrap().display().to_string();
    for note in &notes {
        assert!(
            note.contains("<raíz>") && !note.contains(&outside),
            "{note}"
        );
    }
    // Uninstall keeps writing to the same log, which stays with the user data.
    let (cancel, mut sink) = (AtomicBool::new(false), Sink::new());
    operations::uninstall(
        &fixture.root,
        "beta",
        &mut sink.control(&cancel),
        |_| Ok(()),
    )
    .unwrap();
    let notes = logged(&fixture.root);
    assert_eq!(notes.len(), 3, "{notes:?}");
    assert!(notes[2].contains("debug.log"));
    assert!(!fixture.root.join("state.json").exists());
    fixture
        .install(&fixture.electron("1.0.2"), Mode::Auto, false, false)
        .expect("a new installation accepts the log it finds");
    assert_eq!(logged(&fixture.root).len(), 3);
}

#[test]
fn a_log_that_cannot_be_written_never_fails_confirm_or_uninstall() {
    let fixture = Fixture::new();
    let [a, b] = fixture.two_generations();
    fixture.upgrade("1.0.2", Mode::Auto);
    let log = fixture.root.join(LOG);
    fs::create_dir(&log).unwrap();
    let notes = fixture.confirm();
    assert!(noted(&notes, &a, "retirados"), "{notes:?}");
    assert_eq!(names(&a), ["data"]);
    fixture.upgrade("1.0.3", Mode::Auto);
    let (cancel, mut sink) = (AtomicBool::new(false), Sink::new());
    operations::uninstall(
        &fixture.root,
        "beta",
        &mut sink.control(&cancel),
        |_| Ok(()),
    )
    .unwrap();
    assert_eq!(names(&b), ["data"]);
    assert!(log.is_dir() && children(&log) == 0);
}

#[test]
fn the_installation_log_is_capped_at_two_files_and_keeps_one_note_per_line() {
    let fixture = Fixture::new();
    let root = disk::path(&fixture.root).unwrap();
    fs::create_dir_all(&root).unwrap();
    let (log, old) = (root.join(LOG), root.join(OLD_LOG));
    disk::log(
        &root,
        &format!("uno\r\ndos\ttres {}", root.join("a b").display()),
    );
    assert_eq!(logged(&root), [r"uno  dos tres <raíz>\a b"]);
    // A full log becomes the old one, replacing the previous old one.
    let limit = usize::try_from(disk::LOG_LIMIT).unwrap();
    for fill in *b"xy" {
        fs::write(&log, vec![fill; limit]).unwrap();
        disk::log(&root, "nota nueva");
        assert_eq!(fs::read(&old).unwrap(), vec![fill; limit]);
        assert_eq!(logged(&root), ["nota nueva"]);
    }
    // A note is never longer than a line that fits many times in the log.
    disk::log(&root, &"ñ".repeat(limit));
    let notes = logged(&root);
    assert!(notes[1].len() < limit / 16 && notes[1].starts_with('ñ'));
    // Whatever blocks the log or its rotation is left alone: nothing is written.
    let held = fs::OpenOptions::new()
        .read(true)
        .share_mode(0)
        .open(&log)
        .unwrap();
    disk::log(&root, "ocupado");
    drop(held);
    assert_eq!(logged(&root).len(), 2);
    fs::remove_file(&old).unwrap();
    fs::create_dir(&old).unwrap();
    fs::write(old.join("ajeno"), b"foreign").unwrap();
    fs::write(&log, vec![b'z'; limit]).unwrap();
    disk::log(&root, "sin rotar no se crece");
    assert_eq!(fs::read(&log).unwrap(), vec![b'z'; limit]);
    assert_eq!(fs::read(old.join("ajeno")).unwrap(), b"foreign");
    // Nor is a link in its place ever followed.
    fs::remove_file(&log).unwrap();
    let target = fixture.path.join("outside.txt");
    fs::write(&target, b"outside").unwrap();
    std::os::windows::fs::symlink_file(&target, &log).unwrap();
    let _log = LinkGuard(log.clone());
    disk::log(&root, "enlace");
    assert_eq!(fs::read(&target).unwrap(), b"outside");
    fs::remove_file(&log).unwrap();
}

// Adopting recordings (ADR 0111 §4; T1 of §12). The operation is not wired to
// the session, Confirm or Uninstall yet: these tests call the engine directly.
use operations::{Adoption, Duplicates};
const STATUS: &str = "recording-status.json";
fn recordings(generation: &Path) -> PathBuf {
    generation.join("data/hub/recordings")
}
/// Files with the names the recorder, or anybody else, left in a folder.
fn record(directory: &Path, files: &[(&str, &[u8])]) {
    fs::create_dir_all(directory).expect("recordings folder");
    for (name, bytes) in files {
        fs::write(directory.join(name), bytes).expect("recording");
    }
}
/// Another handle on the file, with the sharing a scanner or a writer asks for.
fn opened(path: &Path, write: bool, share: u32) -> fs::File {
    fs::OpenOptions::new()
        .read(true)
        .write(write)
        .share_mode(share)
        .open(path)
        .expect("held file")
}
/// The note that keeps exactly this path, with its reason.
fn keeps(notes: &[String], path: &Path, reason: &str) -> bool {
    shown(path).iter().any(|path| {
        let start = format!("se conserva {path}; motivo: ");
        notes
            .iter()
            .any(|note| note.contains(&start) && note.contains(reason))
    })
}
/// The single note of the session for all it keeps of a folder for one reason.
fn summarized(notes: &[String], source: &Path, names: &[&str], reason: &str) -> bool {
    shown(source).iter().any(|source| {
        let start = format!(
            "Grabaciones de {source}: se conservan {} ({}",
            names.len(),
            names[..names.len().min(5)].join(", ")
        );
        notes
            .iter()
            .any(|note| note.starts_with(&start) && note.contains(reason))
    })
}
fn adopted(moved: usize, duplicates: usize, kept: usize) -> Adoption {
    Adoption {
        moved,
        duplicates,
        kept,
    }
}
impl Fixture {
    /// One installation whose only generation is the active one.
    fn installed(&self) -> (PathBuf, PathBuf, PathBuf) {
        self.install(&self.package("1.0.0"), Mode::Auto, false, false)
            .expect("installation");
        let active = self.active();
        (recordings(&active), self.root.join("recordings"), active)
    }
    fn adopt(&self, generation: &Path, duplicates: Duplicates) -> (Adoption, Vec<String>) {
        let (result, notes) = self.adopt_until(generation, duplicates, &mut |_| Ok(()));
        (result.expect("adoption"), notes)
    }
    fn adopt_until(
        &self,
        generation: &Path,
        duplicates: Duplicates,
        checkpoint: &mut dyn FnMut(&str) -> disk::Result<()>,
    ) -> (disk::Result<Adoption>, Vec<String>) {
        let mut notes = Vec::new();
        let id = generation.file_name().expect("generation");
        let result = operations::adopt_recordings(
            &self.root,
            &id.to_string_lossy(),
            duplicates,
            checkpoint,
            &mut |note| notes.push(note.to_owned()),
        );
        (result, notes)
    }
    /// The whole installation except the two folders an adoption may touch
    /// and the log where it writes its notes.
    fn elsewhere(&self, source: &Path) -> Index {
        let root = disk::path(&self.root).expect("root");
        let own = [
            disk::path(source).expect("source"),
            root.join("recordings"),
            root.join(LOG),
        ];
        let mut rest = index(&root);
        rest.retain(|path, _| !own.iter().any(|folder| root.join(path).starts_with(folder)));
        rest
    }
}

#[test]
fn adoption_moves_the_recordings_of_an_orphan_keeps_their_dates_and_can_be_repeated() {
    use std::os::windows::fs::FileTimesExt;
    let fixture = Fixture::new();
    let [a, _] = fixture.two_generations();
    fixture.upgrade("1.0.2", Mode::Auto);
    fixture.confirm();
    assert_eq!(names(&a), ["data"], "an orphan already without binaries");
    let (source, single) = (recordings(&a), fixture.root.join("recordings"));
    let files: [(&str, &[u8]); 2] = [
        ("series-1700000000000-4242.duckdb", b"first recording"),
        ("series-1700000360000-77.duckdb", b"second\0recording\xff"),
    ];
    record(&source, &files);
    record(&source, &[(STATUS, b"{}")]);
    let old = std::time::UNIX_EPOCH + std::time::Duration::from_secs(1_700_000_000);
    for (name, _) in files {
        let times = fs::FileTimes::new().set_modified(old).set_created(old);
        opened(&source.join(name), true, 0)
            .set_times(times)
            .unwrap();
    }
    let elsewhere = fixture.elsewhere(&source);
    assert!(!single.exists());
    let (adoption, notes) = fixture.adopt(&a, Duplicates::RemoveIdentical);
    assert_eq!(adoption, adopted(2, 0, 0));
    assert_eq!(names(&source), [STATUS], "the state of the recorder stays");
    assert_eq!(names(&single), files.map(|(name, _)| name));
    for (name, bytes) in files {
        let moved = fs::metadata(single.join(name)).unwrap();
        assert_eq!(fs::read(single.join(name)).unwrap(), bytes, "{name}");
        assert_eq!(moved.modified().unwrap(), old, "the pruning order");
        assert_eq!(moved.created().unwrap(), old, "the date shown before #2749");
    }
    assert_eq!(fixture.elsewhere(&source), elsewhere);
    assert!(noted(&notes, &source, "adoptadas 2") && notes.len() == 1);
    let log = logged(&fixture.root);
    assert!(log.last().unwrap().contains("adoptadas 2"), "{log:?}");
    // Twice in a row: nothing left to do and nothing to say.
    let whole = index(&fixture.root);
    assert_eq!(
        fixture.adopt(&a, Duplicates::RemoveIdentical),
        (Adoption::default(), Vec::new())
    );
    assert_eq!(index(&fixture.root), whole);
}

#[test]
fn a_repeated_name_loses_its_copy_only_when_size_and_hash_are_identical() {
    let fixture = Fixture::new();
    let (source, single, active) = fixture.installed();
    let copies: [(&str, &[u8], &[u8]); 3] = [
        ("series-1-1.duckdb", b"same bytes", b"same bytes"),
        ("series-2-2.duckdb", b"same size A", b"same size B"),
        ("series-3-3.duckdb", b"short", b"longer than its copy"),
    ];
    for (name, copy, twin) in copies {
        record(&source, &[(name, copy)]);
        record(&single, &[(name, twin)]);
    }
    let (before, twins) = (index(&source), index(&single));
    let elsewhere = fixture.elsewhere(&source);
    // The session only moves: it neither compares nor removes.
    let (adoption, notes) = fixture.adopt(&active, Duplicates::Keep);
    assert_eq!(adoption, adopted(0, 0, 3));
    assert_eq!(
        [index(&source), index(&single)],
        [&before, &twins].map(Clone::clone)
    );
    let repeated = copies.map(|(name, ..)| name);
    assert!(
        summarized(&notes, &source, &repeated, "ya existe") && notes.len() == 1,
        "{notes:?}"
    );
    let (adoption, notes) = fixture.adopt(&active, Duplicates::RemoveIdentical);
    assert_eq!(adoption, adopted(0, 1, 2));
    assert_eq!(index(&single), twins, "never overwritten");
    assert_eq!(names(&source), ["series-2-2.duckdb", "series-3-3.duckdb"]);
    for (name, copy, _) in &copies[1..] {
        assert_eq!(fs::read(source.join(name)).unwrap(), *copy, "{name}");
        assert!(keeps(&notes, &source.join(name), "distinto"), "{notes:?}");
    }
    assert!(noted(&notes, &source, "retiradas 1") && notes.len() == 3);
    assert_eq!(fixture.elsewhere(&source), elsewhere);
}

#[test]
fn recordings_in_use_stay_where_they_are_until_released() {
    let fixture = Fixture::new();
    let (source, single, active) = fixture.installed();
    let files = [
        "series-1-1.duckdb",
        "series-2-2.duckdb",
        "series-3-3.duckdb",
        "series-4-4.duckdb",
    ];
    for name in files {
        record(&source, &[(name, name.as_bytes())]);
    }
    for name in &files[2..] {
        record(&single, &[(name, name.as_bytes())]);
    }
    let (before, twins) = (index(&source), index(&single));
    // Held exclusively; by a reader that would even let it be renamed; a copy
    // being read; and a recording of the single folder that is being written.
    let held = [
        opened(&source.join(files[0]), false, 0),
        opened(&source.join(files[1]), false, 7),
        opened(&source.join(files[2]), false, 7),
        opened(&single.join(files[3]), true, 7),
    ];
    let (adoption, notes) = fixture.adopt(&active, Duplicates::RemoveIdentical);
    drop(held);
    assert_eq!(adoption, adopted(0, 0, 4));
    assert_eq!([index(&source), index(&single)], [before, twins]);
    for name in files {
        assert!(keeps(&notes, &source.join(name), "en uso"), "{notes:?}");
    }
    let (adoption, notes) = fixture.adopt(&active, Duplicates::RemoveIdentical);
    assert_eq!(adoption, adopted(2, 2, 0));
    assert!(names(&source).is_empty() && names(&single) == files && notes.len() == 1);
}

#[test]
fn recordings_without_read_permission_stay_until_they_can_be_read() {
    let fixture = Fixture::new();
    let (source, single, active) = fixture.installed();
    let files = [
        "series-1-1.duckdb",
        "series-2-2.duckdb",
        "series-3-3.duckdb",
    ];
    for name in files {
        record(&source, &[(name, name.as_bytes())]);
    }
    for name in &files[1..] {
        record(&single, &[(name, name.as_bytes())]);
    }
    let (before, twins) = (index(&source), index(&single));
    // A new recording, a copy, and the recording a copy would be compared with.
    let denied = [
        Denied::new(&source.join(files[0])),
        Denied::new(&source.join(files[1])),
        Denied::new(&single.join(files[2])),
    ];
    let (adoption, notes) = fixture.adopt(&active, Duplicates::RemoveIdentical);
    drop(denied);
    assert_eq!(adoption, adopted(0, 0, 3));
    assert_eq!([index(&source), index(&single)], [before, twins]);
    for name in files {
        let unreadable = keeps(&notes, &source.join(name), "no se puede leer");
        assert!(unreadable, "{notes:?}");
    }
    let (adoption, _) = fixture.adopt(&active, Duplicates::RemoveIdentical);
    assert_eq!(adoption, adopted(1, 2, 0));
    assert!(names(&source).is_empty() && names(&single) == files);
}

#[test]
fn unfinished_recordings_and_foreign_names_are_never_adopted() {
    let fixture = Fixture::new();
    let (source, single, active) = fixture.installed();
    let finished = "series-11-11.duckdb";
    let kept: [(&str, &str); 11] = [
        ("series-1-1.duckdb", "en curso"),
        ("series-1-1.duckdb.wal", "nombre"),
        ("series-2-2.duckdb.wal", "nombre"),
        ("series-3-3.duckdb", "en curso"),
        ("series-4-4.duckdb", "carpeta única"),
        ("series-5.duckdb", "nombre"),
        ("series-a-6.duckdb", "nombre"),
        ("series-7-7.duckdb.bak", "nombre"),
        ("Series-8-8.duckdb", "nombre"),
        ("copia de series-9-9.duckdb", "nombre"),
        ("notas.txt", "nombre"),
    ];
    for (name, _) in kept {
        record(&source, &[(name, name.as_bytes())]);
    }
    record(&source, &[(finished, b"finished"), (STATUS, b"{}")]);
    // The temporary of a publication that was cut, and a folder named as a recording.
    let folders = ["series-3-3.duckdb.creating-99-0", "series-12-12.duckdb"];
    for folder in folders {
        record(&source.join(folder), &[("recording.duckdb", b"inside")]);
    }
    record(
        &single,
        &[
            ("series-4-4.duckdb.wal", b"wal of somebody else"),
            ("series-99-99.duckdb", b"already here"),
            ("mis notas.txt", b"foreign"),
        ],
    );
    record(&single.join("carpeta"), &[("dentro.bin", b"foreign")]);
    let (mut before, mut twins) = (index(&source), index(&single));
    let elsewhere = fixture.elsewhere(&source);
    let (adoption, notes) = fixture.adopt(&active, Duplicates::RemoveIdentical);
    assert_eq!(adoption, adopted(1, 0, 13));
    let moved = before.remove(Path::new(finished)).expect("finished");
    twins.insert(finished.into(), moved);
    assert_eq!([index(&source), index(&single)], [before, twins]);
    for (name, reason) in kept {
        assert!(
            keeps(&notes, &source.join(name), reason),
            "{name}: {notes:?}"
        );
    }
    for folder in folders {
        assert!(keeps(&notes, &source.join(folder), "archivo"), "{notes:?}");
    }
    assert!(notes.len() == 14 && !notes.iter().any(|note| note.contains(STATUS)));
    assert_eq!(fixture.elsewhere(&source), elsewhere);
}

#[test]
fn links_in_the_source_or_in_the_single_folder_are_never_followed() {
    use std::os::windows::fs::{symlink_dir, symlink_file};
    let fixture = Fixture::new();
    let (source, single, active) = fixture.installed();
    let name = "series-1-1.duckdb";
    let outside = fixture.path.join("fuera");
    // Same bytes inside and outside: a followed link would pass any comparison.
    record(&outside, &[(name, b"recording")]);
    let before = index(&outside);
    for place in ["source", "single", "entry", "twin"] {
        let link = match place {
            "source" => source.clone(),
            "single" => single.clone(),
            "entry" => source.join("series-2-2.duckdb"),
            _ => single.join(name),
        };
        if place == "source" {
            fs::create_dir_all(source.parent().unwrap()).unwrap();
        } else {
            record(&source, &[(name, b"recording")]);
        }
        if place == "twin" {
            record(&single, &[]);
        }
        let folder = matches!(place, "source" | "single");
        let _link = LinkGuard(link.clone());
        if folder {
            symlink_dir(&outside, &link).unwrap();
        } else {
            symlink_file(outside.join(name), &link).unwrap();
            assert!(disk::open_recording(&link, false).is_err(), "{place}");
            assert!(disk::open_recording(&link, true).is_err(), "{place}");
        }
        let (result, notes) =
            fixture.adopt_until(&active, Duplicates::RemoveIdentical, &mut |_| Ok(()));
        if place == "twin" {
            // Nothing inside the single folder stops the engine: the link is
            // not read and the copy that bears its name stays where it is.
            assert_eq!(result.expect("adoption"), adopted(0, 0, 1), "{notes:?}");
            assert!(keeps(&notes, &source.join(name), "no se puede leer"));
        } else {
            assert!(result.is_err() && notes.is_empty(), "{place}: {notes:?}");
        }
        assert_eq!(index(&outside), before, "{place}");
        if folder {
            fs::remove_dir(&link).unwrap();
        } else {
            fs::remove_file(&link).unwrap();
            assert_eq!(fs::read(source.join(name)).unwrap(), b"recording");
        }
        assert!(!single.exists() || children(&single) == 0, "{place}");
    }
    assert!(disk::open_recording(&source, false).is_err(), "a folder");
    assert!(disk::open_recording(&source.join(name), true).is_ok());
}

#[test]
fn adoption_refuses_the_previous_generation_a_foreign_folder_and_a_doubtful_state() {
    let fixture = Fixture::new();
    let [a, b] = fixture.two_generations();
    let foreign = fixture.root.join("generations/copia de seguridad");
    for generation in [&a, &b, &foreign] {
        record(
            &recordings(generation),
            &[("series-1-1.duckdb", b"recorded")],
        );
    }
    let generations = fixture.root.join("generations");
    let whole = index(&generations);
    let refused = |id: &str, step: &str| {
        let result = operations::adopt_recordings(
            &fixture.root,
            id,
            Duplicates::RemoveIdentical,
            &mut |_| Ok(()),
            &mut |note| panic!("{step}: {note}"),
        );
        assert!(result.is_err(), "{step}");
        assert_eq!(index(&generations), whole, "{step}");
        assert!(!fixture.root.join("recordings").exists(), "{step}");
    };
    let id = |generation: &Path| {
        generation
            .file_name()
            .unwrap()
            .to_string_lossy()
            .into_owned()
    };
    // `previous` is the copy a failed version goes back to.
    refused(&id(&a), "previous");
    refused(&id(&a).to_uppercase(), "previous in capitals");
    for name in [
        "copia de seguridad".to_owned(),
        String::new(),
        "..".to_owned(),
        format!("../generations/{}", id(&b)),
        format!("{}/data", id(&b)),
        disk::path(&b).unwrap().display().to_string(),
    ] {
        refused(&name, &name);
    }
    // Nobody knows which generation is the previous one.
    let path = fixture.root.join("state.json");
    let state = disk::read_json(&path, None).unwrap();
    let mut doubtful = [state.clone(), state.clone(), state.clone()];
    doubtful[0].as_object_mut().unwrap().remove("previous");
    doubtful[1]["previous"]["manifest_sha256"] = json!(5);
    doubtful[2]["product"] = "otro-producto".into();
    let steps = [
        "without previous",
        "undecodable previous",
        "foreign product",
    ];
    for (document, step) in doubtful.iter().zip(steps) {
        fs::write(&path, document.to_string()).unwrap();
        refused(&id(&b), step);
    }
    fs::write(&path, b"{ not a state").unwrap();
    refused(&id(&b), "unreadable state");
    fs::remove_file(&path).unwrap();
    refused(&id(&b), "no state");
    // With its state back, the active generation is adopted and `previous` is not.
    fs::write(&path, state.to_string()).unwrap();
    let (adoption, _) = fixture.adopt(&b, Duplicates::RemoveIdentical);
    assert_eq!(adoption, adopted(1, 0, 0));
    assert_eq!(names(&recordings(&a)), ["series-1-1.duckdb"]);
    assert_eq!(names(&recordings(&foreign)), ["series-1-1.duckdb"]);
}

#[test]
fn an_empty_or_missing_source_changes_nothing_and_a_file_as_single_folder_stops_it() {
    let fixture = Fixture::new();
    let (source, single, active) = fixture.installed();
    let whole = index(&fixture.root);
    let nothing = (Adoption::default(), Vec::new());
    assert_eq!(fixture.adopt(&active, Duplicates::RemoveIdentical), nothing);
    let unknown = fixture.root.join("generations").join("f".repeat(32));
    assert_eq!(
        fixture.adopt(&unknown, Duplicates::RemoveIdentical),
        nothing
    );
    assert_eq!(index(&fixture.root), whole, "a missing source");
    for files in [&[][..], &[(STATUS, b"{}".as_slice())][..]] {
        record(&source, files);
        assert_eq!(fixture.adopt(&active, Duplicates::RemoveIdentical), nothing);
        assert!(
            !single.exists(),
            "the single folder is only made to receive"
        );
    }
    record(&source, &[("series-1-1.duckdb", b"recording")]);
    fs::write(&single, b"not a folder").unwrap();
    let (result, notes) =
        fixture.adopt_until(&active, Duplicates::RemoveIdentical, &mut |_| Ok(()));
    assert!(result.is_err() && notes.is_empty());
    assert_eq!(names(&source), [STATUS, "series-1-1.duckdb"]);
    assert_eq!(fs::read(&single).unwrap(), b"not a folder");
}

#[test]
fn more_than_256_recordings_are_adopted_without_losing_any() {
    let fixture = Fixture::new();
    let (source, single, active) = fixture.installed();
    for number in 0..300_u64 {
        let name = format!("series-{}-{number}.duckdb", 1_700_000_000_000 + number);
        record(&source, &[(&name, name.as_bytes())]);
    }
    let before = index(&source);
    let (adoption, notes) = fixture.adopt(&active, Duplicates::RemoveIdentical);
    assert_eq!(adoption, adopted(300, 0, 0));
    assert_eq!(index(&single), before);
    assert!(names(&source).is_empty() && notes.len() == 1);
}

#[test]
fn an_adoption_cut_short_loses_nothing_and_the_next_one_finishes() {
    // A cut, or a full disk (injected: a volume really full is not reproduced),
    // before the third move or before the third removal of a repeated copy.
    for (fault, point) in [
        ("cut", "adopt-move"),
        ("disk-full", "adopt-move"),
        ("cut", "adopt-remove"),
    ] {
        let fixture = Fixture::new();
        let (source, single, active) = fixture.installed();
        for number in 0..6 {
            let name = format!("series-1-{number}.duckdb");
            record(&source, &[(&name, name.as_bytes())]);
        }
        for number in 0..4 {
            let name = format!("series-2-{number}.duckdb");
            record(&source, &[(&name, name.as_bytes())]);
            record(&single, &[(&name, name.as_bytes())]);
        }
        let every = index(&source);
        let mut reached = 0;
        let mut checkpoint = |at: &str| {
            reached += usize::from(at == point);
            if at == point && reached == 3 {
                return Err(if fault == "cut" {
                    engine::WriteError::new(1, "injected cut")
                } else {
                    engine::WriteError::from(std::io::Error::from_raw_os_error(112))
                });
            }
            Ok(())
        };
        let (result, _) =
            fixture.adopt_until(&active, Duplicates::RemoveIdentical, &mut checkpoint);
        assert!(result.is_err(), "{fault} at {point}");
        // Whole in the source or whole in the single folder; a new one, never in both.
        let (left, arrived) = (index(&source), index(&single));
        for (name, recording) in &every {
            let places = [&left, &arrived].map(|folder| folder.get(name));
            assert!(places.iter().flatten().all(|found| *found == recording));
            let expected = if name.to_string_lossy().starts_with("series-1-") {
                1
            } else {
                1 + usize::from(left.contains_key(name))
            };
            assert_eq!(places.iter().flatten().count(), expected, "{name:?}");
        }
        assert!(
            !left.is_empty(),
            "{fault} at {point}: the cut left work to do"
        );
        let (adoption, _) = fixture.adopt(&active, Duplicates::RemoveIdentical);
        assert_eq!(adoption.moved + adoption.duplicates, left.len());
        assert_eq!(index(&single), every, "{fault} at {point}");
        assert!(names(&source).is_empty(), "{fault} at {point}");
    }
}

// The gap between checking a recording and moving it (P1-1 of the data review
// of T1, #2746). DuckDB opens its files letting others rename or delete them.
fn written(path: &Path) -> std::io::Result<fs::File> {
    let mut options = fs::OpenOptions::new();
    options.read(true).write(true).share_mode(7).open(path)
}

#[test]
fn a_writer_cannot_slip_in_between_the_check_and_the_move() {
    let fixture = Fixture::new();
    let (source, single, active) = fixture.installed();
    let name = "series-1-1.duckdb";
    record(&source, &[(name, b"recording")]);
    // The writer arrives once the adoption has checked that nobody has it open.
    let mut writer = None;
    let (result, notes) = fixture.adopt_until(&active, Duplicates::RemoveIdentical, &mut |_| {
        let opening = written(&source.join(name));
        if opening.is_ok() {
            record(&source, &[("series-1-1.duckdb.wal", b"pending")]);
        }
        writer = Some(opening);
        Ok(())
    });
    let refused = writer.expect("reached the move").err();
    let sharing_violation = refused.and_then(|error| error.raw_os_error());
    assert_eq!(
        sharing_violation,
        Some(32),
        "held from the check to the move"
    );
    assert_eq!(result.expect("adoption"), adopted(1, 0, 0));
    assert!(names(&source).is_empty() && names(&single) == [name]);
    assert!(notes.len() == 1, "{notes:?}");
}

#[test]
fn what_appears_after_the_list_was_taken_keeps_the_recording_in_place() {
    let fixture = Fixture::new();
    let (source, single, active) = fixture.installed();
    let files = [1, 2, 3, 4, 5].map(|number| format!("series-{number}-{number}.duckdb"));
    for name in &files {
        record(&source, &[(name, name.as_bytes())]);
    }
    let before = index(&source);
    // While the first one is held: a `.wal` beside it, a writer on the second,
    // a `.wal` beside the third, one in the single folder with the name of the
    // fourth, and a recording with the name of the fifth already there.
    let mut writer = None;
    let mut appear = |_: &str| {
        if writer.is_none() {
            writer = Some(written(&source.join(&files[1])).expect("writer"));
            for name in [&files[0], &files[2]] {
                record(&source, &[(&format!("{name}.wal"), b"pending")]);
            }
            record(&single, &[(&format!("{}.wal", files[3]), b"foreign")]);
            record(&single, &[(&files[4], b"another recording")]);
        }
        Ok(())
    };
    let (result, notes) = fixture.adopt_until(&active, Duplicates::RemoveIdentical, &mut appear);
    assert_eq!(result.expect("adoption"), adopted(0, 0, 5));
    for (name, recording) in &before {
        assert_eq!(index(&source).get(name), Some(recording), "{name:?}");
    }
    assert_eq!(
        fs::read(single.join(&files[4])).unwrap(),
        b"another recording"
    );
    assert_eq!(children(&single), 2, "nothing arrived");
    let reasons = ["en curso", "en uso", "en curso", "carpeta única", "mover"];
    for (name, reason) in files.iter().zip(reasons) {
        assert!(
            keeps(&notes, &source.join(name), reason),
            "{name}: {notes:?}"
        );
    }
    // Once the writer and the leftovers are gone, the next adoption brings them.
    drop(writer);
    for name in [&files[0], &files[2]] {
        fs::remove_file(source.join(format!("{name}.wal"))).unwrap();
    }
    fs::remove_file(single.join(format!("{}.wal", files[3]))).unwrap();
    let (adoption, _) = fixture.adopt(&active, Duplicates::RemoveIdentical);
    assert_eq!(adoption, adopted(4, 0, 1));
    assert_eq!(names(&source), [files[4].as_str()], "a different one stays");
}

#[test]
fn the_session_tells_what_stays_once_per_reason_and_does_not_repeat_it() {
    let fixture = Fixture::new();
    let (source, single, active) = fixture.installed();
    let loose =
        [1, 2, 3, 4, 5, 6, 7, 8].map(|number| format!("series-{number}-{number}.duckdb.wal"));
    let loose = loose.each_ref().map(String::as_str);
    for name in loose {
        record(&source, &[(name, b"pending")]);
    }
    let repeated = "series-9-9.duckdb";
    record(&source, &[(repeated, b"copy")]);
    record(&single, &[(repeated, b"another recording")]);
    let (adoption, notes) = fixture.adopt(&active, Duplicates::Keep);
    assert_eq!(adoption, adopted(0, 0, 9));
    assert!(notes.len() == 2, "one note per reason: {notes:?}");
    assert!(summarized(&notes, &source, &loose, "nombre"), "{notes:?}");
    assert!(
        summarized(&notes, &source, &[repeated], "ya existe"),
        "{notes:?}"
    );
    assert!(
        notes[0].contains("y 3 más") && !notes[0].contains(loose[5]),
        "{notes:?}"
    );
    assert_eq!(logged(&fixture.root).len(), 2);
    // At every start the caller hears it again; the log does not grow.
    for _ in 0..3 {
        assert_eq!(fixture.adopt(&active, Duplicates::Keep).1, notes);
    }
    assert_eq!(logged(&fixture.root).len(), 2);
    // Only what changes is written.
    record(&source, &[("notas.txt", b"foreign")]);
    let (adoption, _) = fixture.adopt(&active, Duplicates::Keep);
    assert_eq!(adoption, adopted(0, 0, 10));
    let log = logged(&fixture.root);
    assert!(
        log.len() == 3 && log[2].contains("se conservan 9 ("),
        "{log:?}"
    );
    // Confirm and Uninstall keep one note per file, as many times as they run.
    for lines in [13, 23] {
        let (_, notes) = fixture.adopt(&active, Duplicates::RemoveIdentical);
        assert!(notes.len() == 10 && keeps(&notes, &source.join("notas.txt"), "nombre"));
        assert_eq!(logged(&fixture.root).len(), lines);
    }
}

#[test]
fn two_adoptions_at_once_never_work_on_the_same_installation() {
    use std::sync::mpsc;
    let fixture = Fixture::new();
    let (source, single, active) = fixture.installed();
    let files = ["series-1-1.duckdb", "series-2-2.duckdb"];
    for name in files {
        record(&source, &[(name, name.as_bytes())]);
    }
    let (reached, waiting) = mpsc::channel();
    let (resume, paused) = mpsc::channel::<()>();
    let (installation, generation) = (&fixture, &active);
    let (second, first, between) = std::thread::scope(|scope| {
        // The first one stops in the middle of its first move, holding the lock.
        let first = scope.spawn(move || {
            let mut pause = |_: &str| {
                let _ = reached.send(());
                let _ = paused.recv();
                Ok(())
            };
            installation.adopt_until(generation, Duplicates::Keep, &mut pause)
        });
        waiting.recv().expect("the first adoption reached its move");
        let second =
            installation.adopt_until(generation, Duplicates::RemoveIdentical, &mut |_| Ok(()));
        let between = (names(&source), single.exists());
        drop(resume);
        (second, first.join().expect("first adoption"), between)
    });
    // Busy, code 2: the session can tell it from a refusal and wait for its turn.
    assert_eq!(second.0.map_err(|error| error.code), Err(2));
    assert!(second.1.is_empty(), "{:?}", second.1);
    assert_eq!(between, (files.map(str::to_owned).to_vec(), false));
    assert_eq!(first.0.expect("first adoption"), adopted(2, 0, 0));
    assert!(names(&source).is_empty() && names(&single) == files);
    // Only a lock that somebody holds is busy: one that cannot be opened for any
    // other reason is a refusal, which nobody waits for.
    let lock = fixture.root.join(".operation.lock");
    fs::remove_file(&lock).unwrap();
    fs::create_dir(&lock).unwrap();
    let (unusable, _) = fixture.adopt_until(&active, Duplicates::Keep, &mut |_| Ok(()));
    assert_eq!(unusable.map_err(|error| error.code), Err(1));
}

#[test]
fn a_repeated_copy_beside_a_wal_is_never_compared_or_removed() {
    let fixture = Fixture::new();
    let (source, single, active) = fixture.installed();
    // Identical to the one in the single folder, but one of the two has
    // changes that never reached the file: nothing proves they are the same.
    let [unclosed, twin] = ["series-1-1.duckdb", "series-2-2.duckdb"];
    record(&source, &[(unclosed, b"same"), (twin, b"same")]);
    record(&source, &[("series-1-1.duckdb.wal", b"pending")]);
    record(&single, &[(unclosed, b"same"), (twin, b"same")]);
    record(&single, &[("series-2-2.duckdb.wal", b"pending")]);
    let (before, twins) = (index(&source), index(&single));
    let (adoption, notes) = fixture.adopt(&active, Duplicates::RemoveIdentical);
    assert_eq!(adoption, adopted(0, 0, 3));
    assert_eq!([index(&source), index(&single)], [before, twins]);
    assert!(
        keeps(&notes, &source.join(unclosed), "en curso"),
        "{notes:?}"
    );
    assert!(
        keeps(&notes, &source.join(twin), "carpeta única"),
        "{notes:?}"
    );
}

// `<root>\recordings` is the user's (ADR 0111, T2b, #2777): a link, a junction
// or a file in its place never stops the engine, and the engine never enters
// it, follows it or removes anything through it.
fn junction(link: &Path, target: &Path) {
    let made = Command::new(std::env::var_os("COMSPEC").expect("Windows shell"))
        .args(["/D", "/C", "mklink", "/J"])
        .args([link, target])
        .creation_flags(0x0800_0000)
        .output()
        .expect("mklink");
    assert!(made.status.success(), "{made:?}");
}
fn recordings_that_are_not_a_folder(kind: &str) {
    use std::os::windows::fs::symlink_file;
    let fixture = Fixture::new();
    let shell = fixture.shell();
    let setup = |version: &str, mode| fixture.setup(&shell, &fixture.electron(version), mode, None);
    let outside = fixture.path.join("otro disco");
    let files: [(&str, &[u8]); 2] = [("series-1-1.duckdb", b"recorded"), ("notas.txt", b"mine")];
    record(&outside, &files);
    setup("1.0.0", Mode::Auto).expect("first installation");
    let single = fixture.root.join("recordings");
    let _single = LinkGuard(single.clone());
    match kind {
        "junction" => junction(&single, &outside),
        "broken junction" => {
            let gone = fixture.path.join("ya no está");
            fs::create_dir(&gone).expect("fixture");
            junction(&single, &gone);
            fs::remove_dir(&gone).expect("fixture");
        }
        "file link" => symlink_file(outside.join(files[0].0), &single).expect("file link"),
        _ => fs::write(&single, b"not a folder").expect("file"),
    }
    let (behind, points) = (index(&outside), fs::read_link(&single).ok());
    let intact = |step: &str| {
        assert_eq!(index(&outside), behind, "{kind}, {step}: what is behind it");
        assert_eq!(fs::read_link(&single).ok(), points, "{kind}, {step}");
        assert!(fs::symlink_metadata(&single).is_ok(), "{kind}, {step}");
    };
    let root = disk::open_root(&fixture.root, false).expect("the installation opens");
    setup("1.0.1", Mode::Auto).expect("update");
    intact("update");
    fixture.confirm();
    intact("confirm");
    setup("1.0.1", Mode::Repair).expect("repair");
    intact("repair");
    setup("1.0.2", Mode::Auto).expect("one that never opens");
    let restored = operations::rollback(&root).expect("rollback");
    assert_eq!(restored, operations::BootRecovery::Restored);
    intact("rollback");
    setup("1.0.3", Mode::Auto).expect("another update");
    assert!(!operations::discard_stale_boot_marker(&root).expect("marker"));
    let retired = fixture.confirm();
    assert!(
        retired.iter().any(|note| note.contains("retirados")),
        "{retired:?}"
    );
    intact("generations without reference");
    engine::shell::sync_running_with_context(&root, &shell.context, None).expect("registration");
    intact("registration");
    // The adoption is the only operation that writes there: it brings nothing.
    let source = recordings(&fixture.active());
    record(
        &source,
        &[("series-9-9.duckdb", b"stays in its generation")],
    );
    let (adoption, notes) =
        fixture.adopt_until(&fixture.active(), Duplicates::Keep, &mut |_| Ok(()));
    assert!(adoption.is_err() && notes.is_empty(), "{kind}: {notes:?}");
    assert_eq!(names(&source), ["series-9-9.duckdb"], "{kind}");
    intact("adoption");
    fixture.remove(&shell).expect("uninstall");
    intact("uninstall");
    setup("1.0.3", Mode::Auto).expect("installation over the kept data");
    intact("install");
}
#[test]
fn a_junction_as_recordings_never_stops_the_engine_and_is_never_followed() {
    recordings_that_are_not_a_folder("junction");
}
#[test]
fn a_broken_junction_as_recordings_never_stops_the_engine() {
    recordings_that_are_not_a_folder("broken junction");
}
#[test]
fn a_file_link_as_recordings_never_stops_the_engine_and_is_never_followed() {
    recordings_that_are_not_a_folder("file link");
}
#[test]
fn a_file_as_recordings_never_stops_the_engine() {
    recordings_that_are_not_a_folder("file");
}

#[test]
fn only_the_entry_named_recordings_at_the_root_is_left_alone() {
    use std::os::windows::fs::{symlink_dir, symlink_file};
    let fixture = Fixture::new();
    let (_, single, active) = fixture.installed();
    let outside = fixture.path.join("fuera");
    record(&outside, &[("series-1-1.duckdb", b"recorded")]);
    let opens = || disk::open_root(&fixture.root, false).is_ok();
    // Any other name, and the same name anywhere else, is refused as before.
    for place in [
        fixture.root.join("grabaciones"),
        fixture.root.join("recordings 2"),
        fixture.root.join("generations/recordings"),
        active.join("recordings"),
        active.join("data/recordings"),
        active.join("data/hub/recordings"),
    ] {
        fs::create_dir_all(place.parent().expect("a parent")).unwrap();
        symlink_dir(&outside, &place).unwrap();
        let _place = LinkGuard(place.clone());
        assert!(!opens(), "{place:?}");
        fs::remove_dir(&place).unwrap();
    }
    // The name as Windows compares it; and nothing inside it is looked at.
    symlink_dir(&outside, fixture.root.join("RECORDINGS")).unwrap();
    let _capitals = LinkGuard(fixture.root.join("RECORDINGS"));
    assert!(opens(), "in capitals");
    fs::remove_dir(&single).unwrap();
    record(&single.join("carpeta"), &[]);
    symlink_dir(&outside, single.join("carpeta/enlace")).unwrap();
    let _folder_link = LinkGuard(single.join("carpeta/enlace"));
    symlink_file(
        outside.join("series-1-1.duckdb"),
        single.join("series-1-1.duckdb"),
    )
    .unwrap();
    let _file_link = LinkGuard(single.join("series-1-1.duckdb"));
    assert!(opens(), "a normal folder with links inside");
}

// ---------------------------------------------------------------------------
// #2812: cada canal instalable es un producto separado. Nightly tiene registro,
// carpetas y accesos propios y nunca lee, actualiza ni borra lo de beta.

const BETA_KEY: &str = "Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\VantareNativeBeta";
const NIGHTLY_KEY: &str =
    "Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\VantareNativeNightly";
const REGISTRATION: [&str; 5] = [
    "InstallLocation",
    "DisplayName",
    "DisplayVersion",
    "DisplayIcon",
    "UninstallString",
];
const BETA_LINKS: [&str; 4] = [
    "Programs/Vantare/Vantare Simracing Suite.lnk",
    "Programs/Vantare/Desinstalar.lnk",
    "DesktopDirectory/Vantare Simracing Suite.lnk",
    "Startup/Vantare.lnk",
];
const NIGHTLY_LINKS: [&str; 4] = [
    "Programs/Vantare Nightly/Vantare Nightly.lnk",
    "Programs/Vantare Nightly/Desinstalar.lnk",
    "DesktopDirectory/Vantare Nightly.lnk",
    "Startup/Vantare Nightly.lnk",
];

fn registered(shell: &Shell, key: &str, name: &str) -> Option<String> {
    windows_registry::CURRENT_USER
        .open(format!("{}\\{key}", shell.registry))
        .and_then(|key| key.get_string(name))
        .ok()
}
fn files_below(directory: &Path, prefix: &str, into: &mut BTreeMap<String, Vec<u8>>) {
    let Ok(entries) = fs::read_dir(directory) else {
        return;
    };
    for entry in entries {
        let entry = entry.expect("entry");
        let name = format!("{prefix}/{}", entry.file_name().to_string_lossy());
        if entry.file_type().expect("type").is_dir() {
            into.insert(format!("{name}/"), Vec::new());
            files_below(&entry.path(), &name, into);
        } else {
            into.insert(name, fs::read(entry.path()).expect("bytes"));
        }
    }
}
/// What the other product may own in the shared shell folders.
const BETA_PATHS: [&str; 4] = [
    "Programs/Vantare/",
    "Programs/Vantare Native Beta",
    "DesktopDirectory/Vantare Simracing Suite.lnk",
    "Startup/Vantare.lnk",
];
const NIGHTLY_PATHS: [&str; 3] = [
    "Programs/Vantare Nightly",
    "DesktopDirectory/Vantare Nightly.lnk",
    "Startup/Vantare Nightly.lnk",
];
const RUN: &str = "Software\\Microsoft\\Windows\\CurrentVersion\\Run";
/// Everything in the shared simulated user except what the other product owns:
/// this product's whole root (data included), every file and folder in the
/// shell folders (foreign ones too), its registry values and the Run values,
/// byte for byte.
fn product_snapshot(
    fixture: &Fixture,
    shell: &Shell,
    key: &str,
    other: &[&str],
) -> BTreeMap<String, Vec<u8>> {
    let mut snapshot = BTreeMap::new();
    files_below(&fixture.root, "root", &mut snapshot);
    let mut folders = BTreeMap::new();
    files_below(&shell.folders, "link", &mut folders);
    snapshot.extend(folders.into_iter().filter(|(name, _)| {
        !other
            .iter()
            .any(|path| name.starts_with(&format!("link/{path}")))
    }));
    for name in REGISTRATION {
        if let Some(value) = registered(shell, key, name) {
            snapshot.insert(format!("registry/{name}"), value.into_bytes());
        }
    }
    let hive = windows_registry::CURRENT_USER.open(format!("{}\\{key}", shell.registry));
    for name in ["NoModify", "NoRepair"] {
        if let Some(value) = hive.as_ref().ok().and_then(|key| key.get_u32(name).ok()) {
            snapshot.insert(format!("registry/{name}"), value.to_le_bytes().to_vec());
        }
    }
    for name in ["VantareNative.Hub", "Ajeno"] {
        if let Some(value) = registered(shell, RUN, name) {
            snapshot.insert(format!("run/{name}"), value.into_bytes());
        }
    }
    snapshot
}
fn channel_of(fixture: &Fixture) -> String {
    verified(&fixture.root)
        .expect("verified installation")
        .state
        .expect("state")
        .channel
}
fn hive() -> String {
    format!(
        "Software\\VantareInstallerMatrix\\{}",
        disk::id().expect("hive ID")
    )
}

#[test]
fn nightly_installs_repairs_updates_and_uninstalls_with_its_own_names() {
    let fixture = Fixture::new();
    let shell = fixture.shell_with("nightly", fixture.path.join("shell"), hive());
    fixture
        .setup(
            &shell,
            &fixture.package_for("nightly", "1.0.0"),
            Mode::Auto,
            Some(true),
        )
        .unwrap();
    assert_eq!(channel_of(&fixture), "nightly");
    let root = disk::path(&fixture.root).unwrap().display().to_string();
    assert_eq!(
        registered(&shell, NIGHTLY_KEY, "InstallLocation"),
        Some(root)
    );
    assert_eq!(
        registered(&shell, NIGHTLY_KEY, "DisplayName").as_deref(),
        Some("Vantare Simracing Suite (Nightly)")
    );
    assert_eq!(registered(&shell, BETA_KEY, "InstallLocation"), None);
    for link in NIGHTLY_LINKS {
        assert!(shell.folders.join(link).is_file(), "{link}");
    }
    for link in BETA_LINKS {
        assert!(!shell.folders.join(link).exists(), "{link}");
    }
    assert!(!shell.folders.join("Programs/Vantare").exists());
    let menu = fs::read(shell.folders.join(NIGHTLY_LINKS[0])).unwrap();
    assert!(contains(&menu, &utf16("Vantare.SimracingSuite.Nightly")));

    fixture.write_data();
    fixture
        .setup(
            &shell,
            &fixture.package_for("nightly", "1.0.0"),
            Mode::Repair,
            None,
        )
        .unwrap();
    assert_eq!(
        fs::read(fixture.data().join("opaque.bin")).unwrap(),
        b"opaque\0user\xffbytes"
    );
    fixture
        .setup(
            &shell,
            &fixture.package_for("nightly", "1.0.1"),
            Mode::Auto,
            None,
        )
        .unwrap();
    operations::confirm(&fixture.root).unwrap();
    assert_eq!(
        verified(&fixture.root).unwrap().installed_version(),
        Some("1.0.1")
    );
    assert_eq!(
        registered(&shell, NIGHTLY_KEY, "DisplayVersion").as_deref(),
        Some("1.0.1")
    );

    fixture.remove(&shell).unwrap();
    assert_eq!(registered(&shell, NIGHTLY_KEY, "InstallLocation"), None);
    for link in NIGHTLY_LINKS {
        assert!(!shell.folders.join(link).exists(), "{link}");
    }
    assert!(!fixture.root.join("state.json").exists());
    let retained = fixture
        .root
        .join("generations")
        .read_dir()
        .unwrap()
        .filter_map(|entry| fs::read(entry.unwrap().path().join("data/opaque.bin")).ok())
        .collect::<Vec<_>>();
    assert!(!retained.is_empty(), "user data is kept");
    assert!(
        retained
            .iter()
            .all(|bytes| bytes.as_slice() == b"opaque\0user\xffbytes")
    );
}

#[test]
fn beta_and_nightly_share_one_user_and_never_touch_each_other() {
    let (beta_fixture, nightly_fixture) = (Fixture::new(), Fixture::new());
    let folders = beta_fixture.path.join("shell");
    let registry = hive();
    let beta = beta_fixture.shell_with("beta", folders.clone(), registry.clone());
    let nightly = nightly_fixture.shell_with("nightly", folders, registry);
    let beta_state = || product_snapshot(&beta_fixture, &beta, BETA_KEY, &NIGHTLY_PATHS);
    let nightly_state = || product_snapshot(&nightly_fixture, &nightly, NIGHTLY_KEY, &BETA_PATHS);

    beta_fixture
        .setup(
            &beta,
            &beta_fixture.package("1.0.0"),
            Mode::Auto,
            Some(true),
        )
        .unwrap();
    beta_fixture.write_data();
    // Foreign files beside the links and a foreign Run value must survive too.
    for name in ["Programs/Vantare/ajeno.txt", "DesktopDirectory/ajeno.txt"] {
        fs::write(beta.folders.join(name), b"ajeno").unwrap();
    }
    windows_registry::CURRENT_USER
        .create(format!("{}\\{RUN}", beta.registry))
        .and_then(|key| key.set_string("Ajeno", "C:\\Ajeno\\ajeno.exe"))
        .unwrap();
    let before = beta_state();
    for key in [
        "registry/InstallLocation",
        "registry/NoModify",
        "registry/NoRepair",
        "run/Ajeno",
        "link/Startup/Vantare.lnk",
        "link/Programs/Vantare/ajeno.txt",
        "link/DesktopDirectory/ajeno.txt",
    ] {
        assert!(before.contains_key(key), "{key}");
    }

    let package = |version| nightly_fixture.package_for("nightly", version);
    nightly_fixture
        .setup(&nightly, &package("1.0.0"), Mode::Auto, Some(true))
        .unwrap();
    assert_eq!(beta_state(), before, "nightly install");
    nightly_fixture.write_data();
    nightly_fixture
        .setup(&nightly, &package("1.0.0"), Mode::Repair, None)
        .unwrap();
    assert_eq!(beta_state(), before, "nightly repair");
    nightly_fixture
        .setup(&nightly, &package("1.0.1"), Mode::Auto, None)
        .unwrap();
    operations::confirm(&nightly_fixture.root).unwrap();
    assert_eq!(beta_state(), before, "nightly update");

    // Each product finds its own installation, never the other one.
    let probe = |shell: &Shell| {
        let mut request = engine::Request::new(&Args::default(), engine::Operation::Probe);
        request.qa = false; // Discovery through the registry, as the product Setup does.
        shell.context.probe(&request).unwrap().root
    };
    assert_eq!(probe(&nightly), disk::path(&nightly_fixture.root).unwrap());
    assert_eq!(probe(&beta), disk::path(&beta_fixture.root).unwrap());

    nightly_fixture.remove(&nightly).unwrap();
    assert_eq!(beta_state(), before, "nightly uninstall");
    assert_eq!(registered(&nightly, NIGHTLY_KEY, "InstallLocation"), None);

    // And the other way round: beta leaves nightly untouched.
    nightly_fixture
        .setup(&nightly, &package("1.0.1"), Mode::Auto, Some(true))
        .unwrap();
    let nightly_before = nightly_state();
    beta_fixture
        .setup(&beta, &beta_fixture.package("1.0.0"), Mode::Repair, None)
        .unwrap();
    assert_eq!(
        nightly_state(),
        nightly_before,
        "beta repair and confirmation"
    );
    beta_fixture.remove(&beta).unwrap();
    assert_eq!(nightly_state(), nightly_before, "beta repair and uninstall");
    assert_eq!(registered(&beta, BETA_KEY, "InstallLocation"), None);
}

#[test]
fn another_channel_is_rejected_before_anything_changes() {
    let fixture = Fixture::new();
    let registry = hive();
    let nightly = fixture.shell_with("nightly", fixture.path.join("shell"), registry.clone());

    // A nightly Setup whose embedded ZIP declares beta fails at authentication.
    let mut forged = fixture.package("1.0.0");
    forged.channel = "nightly";
    // The authenticated manifest is the arbiter, even with no Windows projection
    // behind it to catch the mismatch later.
    let stage = fixture.path.join("forged-stage");
    assert!(engine::package::expand(&forged.path, &forged.sha, &stage, "nightly").is_err());
    assert!(!stage.join("manifest.json").exists());
    assert!(fixture.install(&forged, Mode::Auto, false, false).is_err());
    assert!(!fixture.root.join("state.json").exists());
    assert!(
        fixture
            .setup(&nightly, &forged, Mode::Auto, Some(true))
            .is_err()
    );
    // A beta package projected with nightly names is restored, never registered.
    assert!(
        fixture
            .setup(&nightly, &fixture.package("1.0.0"), Mode::Auto, Some(true))
            .is_err()
    );
    assert!(!fixture.root.join("state.json").exists());
    for key in [NIGHTLY_KEY, BETA_KEY] {
        assert_eq!(registered(&nightly, key, "InstallLocation"), None, "{key}");
    }
    for link in NIGHTLY_LINKS.iter().chain(&BETA_LINKS) {
        assert!(!nightly.folders.join(link).exists(), "{link}");
    }

    // An existing beta installation is never adopted, updated or removed by nightly.
    let beta = fixture.shell_with("beta", fixture.path.join("shell"), registry);
    fixture
        .setup(&beta, &fixture.package("1.0.0"), Mode::Auto, Some(true))
        .unwrap();
    fixture.write_data();
    let before = product_snapshot(&fixture, &beta, BETA_KEY, &NIGHTLY_PATHS);
    // The nightly Setup probe already refuses the beta installation.
    let mut probe = engine::Request::new(
        &Args {
            root: Some(disk::path(&fixture.root).unwrap()),
            ..Args::default()
        },
        engine::Operation::Probe,
    );
    probe.qa = false;
    assert!(nightly.context.probe(&probe).is_err());
    assert!(beta.context.probe(&probe).is_ok());
    for mode in [Mode::Auto, Mode::Repair] {
        assert!(
            fixture
                .setup(
                    &nightly,
                    &fixture.package_for("nightly", "1.0.0"),
                    mode,
                    None
                )
                .is_err()
        );
    }
    // Without the Setup probe in front, the engine itself refuses the other channel.
    for mode in [Mode::Auto, Mode::Repair] {
        let package = fixture.package_for("nightly", "1.0.0");
        assert!(fixture.install(&package, mode, false, false).is_err());
    }
    let (cancel, mut sink) = (AtomicBool::new(false), Sink::new());
    let update = fixture.package_for("nightly", "1.0.1");
    assert!(
        operations::update(
            &fixture.root,
            &update.borrowed(),
            &mut sink.control(&cancel)
        )
        .is_err()
    );
    let mut beta_update = fixture.package("1.0.1");
    beta_update.channel = "nightly";
    assert!(
        operations::update(
            &fixture.root,
            &beta_update.borrowed(),
            &mut sink.control(&cancel)
        )
        .is_err()
    );
    let error = operations::uninstall(&fixture.root, "nightly", &mut sink.control(&cancel), |_| {
        panic!("another channel's uninstall must not reach Windows")
    })
    .unwrap_err();
    assert!(error.to_string().contains("canal"), "{error}");
    assert!(nightly.context.install_location().unwrap().is_none());
    assert_eq!(
        product_snapshot(&fixture, &beta, BETA_KEY, &NIGHTLY_PATHS),
        before
    );
}

/// The folder, then each registration value of both products.
type Everything = (BTreeMap<String, Vec<u8>>, Vec<Option<Vec<u8>>>);
/// #2817 (D): un producto instalado y su carpeta vaciada a mano, y el otro
/// producto en el mismo usuario simulado.
struct Claimed {
    fixture: Fixture,
    owner: Shell,
    intruder: Shell,
    channels: [&'static str; 2],
    keys: [&'static str; 2],
    location: String,
}
impl Claimed {
    fn new(owner: &'static str, intruder: &'static str) -> Self {
        let key = |channel| {
            if channel == "beta" {
                BETA_KEY
            } else {
                NIGHTLY_KEY
            }
        };
        let fixture = Fixture::new();
        let (folders, registry) = (fixture.path.join("shell"), hive());
        let owner_shell = fixture.shell_with(owner, folders.clone(), registry.clone());
        let intruder_shell = fixture.shell_with(intruder, folders, registry);
        fixture
            .setup(
                &owner_shell,
                &fixture.package_for(owner, "1.0.0"),
                Mode::Auto,
                None,
            )
            .expect("owner installs");
        let location = registered(&owner_shell, key(owner), "InstallLocation").expect("registered");
        fs::remove_dir_all(&fixture.root).expect("emptied by hand");
        fs::create_dir(&fixture.root).expect("empty folder");
        Self {
            fixture,
            owner: owner_shell,
            intruder: intruder_shell,
            channels: [owner, intruder],
            keys: [key(owner), key(intruder)],
            location,
        }
    }
    fn hive(&self) -> windows_registry::Key {
        windows_registry::CURRENT_USER
            .create(format!("{}\\{}", self.owner.registry, self.keys[0]))
            .expect("owner key")
    }
    fn set(&self, value: &str) {
        self.hive()
            .set_string("InstallLocation", value)
            .expect("InstallLocation");
    }
    /// The folder and both products' registrations, byte for byte.
    fn everything(&self) -> Everything {
        let values = [&self.owner, &self.intruder]
            .into_iter()
            .zip(self.keys)
            .flat_map(|(shell, key)| {
                REGISTRATION.map(|name| {
                    windows_registry::CURRENT_USER
                        .open(format!("{}\\{key}", shell.registry))
                        .and_then(|hive| hive.get_value(name))
                        .ok()
                        .map(|value| value.to_vec())
                })
            })
            .collect();
        (root_tree(&self.fixture), values)
    }
    /// The other product's Setup stops with `message` and nothing changes.
    fn refused(&self, why: &str, message: &str) {
        let before = self.everything();
        let package = self.fixture.package_for(self.channels[1], "1.0.0");
        let error = self
            .fixture
            .setup(&self.intruder, &package, Mode::Auto, None)
            .expect_err("the other product is refused");
        let intruder = self.channels[1];
        assert_eq!(error.code, 1, "{intruder} over {why}: {error}");
        assert!(
            error.to_string().contains(message),
            "{intruder} over {why}: {error}"
        );
        assert_eq!(self.everything(), before, "{intruder} over {why}");
    }
    fn request(&self, operation: engine::Operation) -> engine::Request {
        let arguments = Args {
            root: Some(disk::path(&self.fixture.root).expect("root")),
            uninstall: operation == engine::Operation::Uninstall,
            ..Args::default()
        };
        engine::Request::new(&arguments, operation)
    }
}
const CLAIMED: &str = "Esta carpeta es de otra instalación de Vantare";

/// #2817 (D): la carpeta registrada por otro producto no se usa, ni vaciada a
/// mano ni borrada, ni una carpeta dentro de ella o que la contenga, se escriba
/// como se escriba en su registro. Tampoco la usan su desinstalador ni la
/// limpieza. No cambia nada: ni la carpeta ni el registro de nadie.
#[test]
fn a_root_registered_by_another_product_is_refused_even_when_empty() {
    for (owner, intruder) in [("beta", "nightly"), ("nightly", "beta")] {
        let claimed = Claimed::new(owner, intruder);
        let (root, location) = (&claimed.fixture.root, &claimed.location);
        // `mklink` toma una ruta con `/` por una opción: rutas normalizadas.
        let link = disk::path(&claimed.fixture.path.join("enlace")).unwrap();
        junction(&link, &disk::path(root).unwrap());
        let name = root.file_name().unwrap().to_string_lossy();
        let parent = Path::new(location).parent().unwrap().to_string_lossy();
        let spellings = [
            location.clone(),
            location.to_uppercase(),
            location.replace('\\', "/"),
            format!("{location}\\"),
            format!("{location}."),
            format!("{location} "),
            format!("\\\\?\\{location}"),
            format!("{parent}\\.\\{name}"),
            format!("{location}\\..\\{name}"),
            // La del otro dentro de esta, y esta dentro de la del otro.
            format!("{location}\\dentro"),
            parent.clone().into_owned(),
            link.to_string_lossy().into_owned(),
        ];
        for removed in [false, true] {
            if removed {
                fs::remove_dir(root).unwrap();
            }
            // Un enlace a una carpeta que ya no existe no lleva a ninguna parte.
            for spelling in spellings
                .iter()
                .take(spellings.len() - usize::from(removed))
            {
                claimed.set(spelling);
                claimed.refused(spelling, CLAIMED);
                assert_eq!(root.exists(), !removed, "{spelling}");
            }
        }
        claimed.set(location);
        for operation in [engine::Operation::Uninstall, engine::Operation::Cleanup] {
            let error = claimed
                .intruder
                .context
                .resolve_root(&claimed.request(operation))
                .unwrap_err();
            assert!(
                error.to_string().contains(CLAIMED),
                "{operation:?}: {error}"
            );
        }
    }
}

/// #2817 (D): un registro del otro producto que no se puede leer (otro tipo de
/// valor o `REG_EXPAND_SZ`) falla cerrado y lo nombra. Una ruta que no es esta
/// carpeta (un enlace a otra, vacía, de red) no la bloquea. El propio producto
/// vuelve a instalar en la carpeta que registró.
#[test]
fn another_product_registry_fails_closed_only_when_it_cannot_be_read() {
    for (owner, intruder) in [("beta", "nightly"), ("nightly", "beta")] {
        let claimed = Claimed::new(owner, intruder);
        let display = engine::product::for_channel(owner).unwrap().display_name;
        let unreadable = format!(
            "No se puede leer la carpeta registrada de otra instalación de Vantare ({display})"
        );
        let hive = claimed.hive();
        hive.set_u32("InstallLocation", 7).unwrap();
        claimed.refused("REG_DWORD", &unreadable);
        hive.set_bytes("InstallLocation", windows_registry::Type::Bytes, b"D:\\x")
            .unwrap();
        claimed.refused("REG_BINARY", &unreadable);
        hive.set_multi_string("InstallLocation", &[claimed.location.as_str()])
            .unwrap();
        claimed.refused("REG_MULTI_SZ", &unreadable);
        hive.set_expand_string("InstallLocation", &claimed.location)
            .unwrap();
        claimed.refused("REG_EXPAND_SZ", &unreadable);
        let elsewhere = disk::path(&claimed.fixture.path.join("otra")).unwrap();
        fs::create_dir(&elsewhere).unwrap();
        let other_link = disk::path(&claimed.fixture.path.join("enlace-otra")).unwrap();
        junction(&other_link, &elsewhere);
        let root = disk::path(&claimed.fixture.root).unwrap();
        for unrelated in [
            other_link.to_string_lossy().into_owned(),
            String::new(),
            r"\\servidor\recurso\Vantare".to_owned(),
        ] {
            claimed.set(&unrelated);
            let request = claimed.request(engine::Operation::Install);
            assert_eq!(
                claimed.intruder.context.resolve_root(&request).unwrap(),
                root,
                "{unrelated}"
            );
        }
        claimed.set(&claimed.location);
        claimed
            .fixture
            .setup(
                &claimed.owner,
                &claimed.fixture.package_for(owner, "1.0.0"),
                Mode::Auto,
                None,
            )
            .unwrap();
        assert_eq!(channel_of(&claimed.fixture), owner);
    }
}

/// #2817 (D): antes de #2817 nightly podía instalarse en la carpeta vaciada de
/// beta, y las dos claves apuntan ahí. Esa carpeta tiene el `state.json` de
/// nightly: es suya, así que nightly repara y desinstala como siempre. Beta
/// sigue fuera y nada suyo cambia.
#[test]
fn a_root_with_this_product_state_stays_its_own_whatever_the_other_registry_says() {
    let fixture = Fixture::new();
    let (folders, registry) = (fixture.path.join("shell"), hive());
    let beta = fixture.shell_with("beta", folders.clone(), registry.clone());
    let nightly = fixture.shell_with("nightly", folders, registry);
    let package = fixture.package_for("nightly", "1.0.0");
    fixture.setup(&nightly, &package, Mode::Auto, None).unwrap();
    fixture.write_data();
    let location = registered(&nightly, NIGHTLY_KEY, "InstallLocation").unwrap();
    windows_registry::CURRENT_USER
        .create(format!("{}\\{BETA_KEY}", beta.registry))
        .and_then(|key| key.set_string("InstallLocation", &location))
        .unwrap();
    let beta_values = || REGISTRATION.map(|name| registered(&beta, BETA_KEY, name));
    let beta_before = beta_values();
    fixture
        .setup(&nightly, &package, Mode::Repair, None)
        .unwrap();
    let before = root_tree(&fixture);
    let error = fixture
        .setup(&beta, &fixture.package("1.0.0"), Mode::Auto, None)
        .unwrap_err();
    assert!(error.to_string().contains(CLAIMED), "{error}");
    let arguments = Args {
        root: Some(disk::path(&fixture.root).unwrap()),
        uninstall: true,
        ..Args::default()
    };
    let uninstall = engine::Request::new(&arguments, engine::Operation::Uninstall);
    let error = beta.context.resolve_root(&uninstall).unwrap_err();
    assert!(error.to_string().contains(CLAIMED), "{error}");
    assert_eq!(root_tree(&fixture), before);
    assert_eq!(
        nightly.context.resolve_root(&uninstall).unwrap(),
        disk::path(&fixture.root).unwrap()
    );
    fixture.remove(&nightly).unwrap();
    assert_eq!(registered(&nightly, NIGHTLY_KEY, "InstallLocation"), None);
    assert!(fixture.root.join("retained-data.json").is_file());
    assert_eq!(beta_values(), beta_before);
    // Sin estado, sus datos conservados dicen que es de nightly: la limpieza
    // del desinstalador (`schedule_cleanup`) vuelve a elegir esta raíz.
    let cleanup = engine::Request::new(&arguments, engine::Operation::Cleanup);
    assert_eq!(
        nightly.context.resolve_root(&cleanup).unwrap(),
        disk::path(&fixture.root).unwrap()
    );
    // Los datos conservados de nightly no hacen suya la carpeta para beta.
    windows_registry::CURRENT_USER
        .create(format!("{}\\{NIGHTLY_KEY}", nightly.registry))
        .and_then(|key| key.set_string("InstallLocation", &location))
        .unwrap();
    let error = beta.context.resolve_root(&cleanup).unwrap_err();
    assert!(error.to_string().contains(CLAIMED), "{error}");
    assert_eq!(beta_values(), beta_before);
}

/// #2817 (D): una carpeta solo es «tuya» frente al registro del otro producto
/// si es la MISMA carpeta y lo prueba un `state.json` legible de tu canal o,
/// sin estado, un `retained-data.json` legible de tu canal (sin canal es de
/// beta). Uno roto, el de otro canal, o una carpeta dentro de la del otro o que
/// la contiene, nunca valen.
#[test]
fn only_the_same_folder_with_readable_proof_of_this_channel_is_its_own() {
    let fixture = Fixture::new();
    let (folders, registry) = (fixture.path.join("shell"), hive());
    let beta = fixture.shell_with("beta", folders.clone(), registry.clone());
    let nightly = fixture.shell_with("nightly", folders, registry);
    fixture
        .setup(&beta, &fixture.package("1.0.0"), Mode::Auto, None)
        .unwrap();
    let root = disk::path(&fixture.root).unwrap();
    let register = |shell: &Shell, key: &str, value: &Path| {
        windows_registry::CURRENT_USER
            .create(format!("{}\\{key}", shell.registry))
            .and_then(|hive| hive.set_string("InstallLocation", value.to_string_lossy()))
            .unwrap();
    };
    let resolve = |shell: &Shell, folder: &Path| {
        let arguments = Args {
            root: Some(folder.to_path_buf()),
            ..Args::default()
        };
        shell.context.resolve_root(&engine::Request::new(
            &arguments,
            engine::Operation::Install,
        ))
    };
    let refused = |shell: &Shell, folder: &Path, why: &str| {
        let error = resolve(shell, folder).expect_err(why);
        assert!(error.to_string().contains(CLAIMED), "{why}: {error}");
    };
    let retained = |folder: &Path, channel: Option<&str>| {
        let mut saved = json!({
            "schema": 1,
            "generation": "0123456789abcdef0123456789abcdef",
            "version": "1.0.0"
        });
        if let Some(channel) = channel {
            saved["channel"] = channel.into();
        }
        fs::create_dir_all(folder).unwrap();
        fs::write(folder.join("retained-data.json"), saved.to_string()).unwrap();
    };
    // (d) Datos conservados de nightly junto al `state.json` de beta.
    retained(&root, Some("nightly"));
    refused(&nightly, &root, "nightly retained beside the beta state");
    // (e) Con prueba propia, pero dentro de la carpeta de beta…
    let inside = root.join("nightly");
    retained(&inside, Some("nightly"));
    refused(&nightly, &inside, "own retained inside the beta root");
    // …o conteniéndola.
    fs::remove_file(root.join("state.json")).unwrap();
    register(&beta, BETA_KEY, &root.join("beta-dentro"));
    refused(&nightly, &root, "own retained around the beta root");
    // La misma carpeta con sus datos conservados sí es de nightly (N1).
    register(&beta, BETA_KEY, &root);
    assert_eq!(resolve(&nightly, &root).unwrap(), root);
    // (b) Datos conservados ilegibles no prueban nada.
    fs::write(root.join("retained-data.json"), b"{roto").unwrap();
    refused(&nightly, &root, "unreadable retained");
    // (a) Ni un `state.json` ilegible, aunque los datos conservados sean de nightly.
    retained(&root, Some("nightly"));
    fs::write(root.join("state.json"), b"{roto").unwrap();
    refused(&nightly, &root, "unreadable state");
    fs::remove_file(root.join("state.json")).unwrap();
    // (c) Sin canal, los datos conservados son de beta, no de nightly.
    retained(&root, None);
    refused(&nightly, &root, "undeclared retained");
    // Con solo la clave vieja de nightly nombrándola, beta sí la usa.
    windows_registry::CURRENT_USER
        .create(format!("{}\\{BETA_KEY}", beta.registry))
        .and_then(|hive| hive.remove_value("InstallLocation"))
        .unwrap();
    register(&nightly, NIGHTLY_KEY, &root);
    assert_eq!(resolve(&beta, &root).unwrap(), root);
}

#[test]
fn testers_and_master_have_no_installer_yet() {
    for channel in ["testers", "master"] {
        let fixture = Fixture::new();
        let package = fixture.package_for(channel, "1.0.0");
        assert!(
            fixture
                .install(&package, Mode::Auto, false, false)
                .unwrap_err()
                .to_string()
                .contains("Canal sin producto")
        );
        assert!(!fixture.root.exists(), "{channel}: nothing is created");
        assert!(
            Context::isolated(
                fixture.path.join("LocalAppData"),
                hive(),
                fixture.path.join("shell"),
            )
            .unwrap()
            .for_channel(channel)
            .is_err()
        );
    }
}

#[test]
fn a_context_without_product_never_falls_back_to_beta_names() {
    let fixture = Fixture::new();
    let registry = hive();
    let unbound = Context::isolated(
        fixture.path.join("LocalAppData"),
        registry.clone(),
        fixture.path.join("shell"),
    )
    .unwrap();
    assert!(unbound.install_location().is_err());
    assert!(unbound.has_registration().is_err());
    assert!(engine::Session::with_context(unbound.clone()).is_err());
    assert!(
        unbound
            .clone()
            .for_channel("beta")
            .unwrap()
            .for_channel("nightly")
            .is_err()
    );

    // The running Hub and launcher take the names of the installation itself.
    let nightly = fixture.shell_with("nightly", fixture.path.join("shell"), registry);
    fixture
        .setup(
            &nightly,
            &fixture.package_for("nightly", "1.0.0"),
            Mode::Auto,
            Some(false),
        )
        .unwrap();
    let root = disk::path(&fixture.root).unwrap();
    engine::shell::sync_running_with_context(&root, &unbound, Some(true)).unwrap();
    assert!(nightly.folders.join(NIGHTLY_LINKS[3]).is_file());
    assert!(!nightly.folders.join(BETA_LINKS[3]).exists());
    let beta = unbound.for_channel("beta").unwrap();
    assert!(engine::shell::sync_running_with_context(&root, &beta, Some(false)).is_err());
    assert!(nightly.folders.join(NIGHTLY_LINKS[3]).is_file());
    assert_eq!(registered(&nightly, BETA_KEY, "InstallLocation"), None);
}

#[test]
fn a_build_without_channel_has_no_product_and_never_installs_as_beta() {
    if !vantare_installer::CHANNEL.is_empty() {
        eprintln!("omitido: build con canal {}", vantare_installer::CHANNEL);
        return;
    }
    assert_eq!(vantare_installer::channel_label(), "sin canal");
    let error = engine::Session::new()
        .err()
        .expect("a build without channel has no product");
    #[cfg(not(feature = "test-installer"))]
    assert!(error.contains("Canal sin producto"), "{error}");
    let _ = error;
}

/// Installs, writes data and uninstalls one product, leaving its retained data.
fn retained_residue(fixture: &Fixture, channel: &'static str) -> Shell {
    retained_residue_of(fixture, channel, "1.0.0")
}
fn retained_residue_of(fixture: &Fixture, channel: &'static str, version: &str) -> Shell {
    let shell = fixture.shell_with(channel, fixture.path.join("shell"), hive());
    fixture
        .setup(
            &shell,
            &fixture.package_for(channel, version),
            Mode::Auto,
            None,
        )
        .expect("install");
    fixture.write_data();
    fixture.remove(&shell).expect("uninstall");
    assert!(fixture.root.join("retained-data.json").is_file());
    shell
}
fn root_tree(fixture: &Fixture) -> BTreeMap<String, Vec<u8>> {
    let mut tree = BTreeMap::new();
    files_below(&fixture.root, "root", &mut tree);
    tree
}

#[test]
fn retained_data_name_their_channel_and_beta_keeps_its_published_format() {
    let beta = Fixture::new();
    retained_residue(&beta, "beta");
    let saved = disk::read_json(&beta.root.join("retained-data.json"), None).unwrap();
    assert!(
        saved.get("channel").is_none(),
        "beta format unchanged: {saved}"
    );
    let nightly = Fixture::new();
    retained_residue(&nightly, "nightly");
    let saved = disk::read_json(&nightly.root.join("retained-data.json"), None).unwrap();
    assert_eq!(saved["channel"], "nightly");
    // Each product adopts its own data again.
    for (fixture, channel) in [(&beta, "beta"), (&nightly, "nightly")] {
        let shell = fixture.shell_with(channel, fixture.path.join("shell"), hive());
        fixture
            .setup(
                &shell,
                &fixture.package_for(channel, "1.0.0"),
                Mode::Auto,
                None,
            )
            .unwrap();
        assert_eq!(
            fs::read(fixture.data().join("opaque.bin")).unwrap(),
            b"opaque\0user\xffbytes"
        );
        assert!(!fixture.root.join("retained-data.json").exists());
    }
}

/// La limpieza diferida no terminó (#2829): con el desinstalador todavía en la
/// carpeta o ya retirado, el Setup siguiente reinstala sin esperar para siempre
/// y adopta los datos del usuario.
#[test]
fn setup_reinstalls_after_a_cleanup_that_never_finished_and_adopts_the_data() {
    for uninstaller_left in [true, false] {
        let fixture = Fixture::new();
        let shell = retained_residue(&fixture, "beta");
        let marker = fixture.root.join("installer-cleanup.json");
        assert!(marker.is_file(), "the uninstall left its cleanup marker");
        if !uninstaller_left {
            fs::remove_file(fixture.root.join("Uninstall.exe")).unwrap();
        }
        fixture
            .setup(
                &shell,
                &fixture.package_for("beta", "1.0.0"),
                Mode::Auto,
                None,
            )
            .unwrap_or_else(|error| panic!("left={uninstaller_left}: {error}"));
        assert!(!marker.exists(), "left={uninstaller_left}");
        assert!(fixture.root.join("state.json").is_file());
        assert!(
            fixture.root.join("Uninstall.exe").is_file(),
            "new uninstaller"
        );
        assert_eq!(
            fs::read(fixture.data().join("opaque.bin")).unwrap(),
            b"opaque\0user\xffbytes",
            "left={uninstaller_left}"
        );
    }
}

#[test]
fn retained_data_of_another_channel_are_never_adopted_moved_or_removed() {
    for (owner, intruder) in [("beta", "nightly"), ("nightly", "beta")] {
        let fixture = Fixture::new();
        let _owner = retained_residue(&fixture, owner);
        let before = root_tree(&fixture);
        let shell = fixture.shell_with(intruder, fixture.path.join("other-shell"), hive());
        for mode in [Mode::Auto, Mode::Repair] {
            assert!(
                fixture
                    .setup(&shell, &fixture.package_for(intruder, "1.0.0"), mode, None)
                    .is_err(),
                "{intruder} over {owner}"
            );
            let package = fixture.package_for(intruder, "1.0.0");
            assert!(fixture.install(&package, mode, false, false).is_err());
        }
        // The residue of an interrupted uninstall belongs to its own channel too.
        let (cancel, mut sink) = (AtomicBool::new(false), Sink::new());
        let error =
            operations::uninstall(&fixture.root, intruder, &mut sink.control(&cancel), |_| {
                panic!("another channel's residue must not reach Windows")
            })
            .unwrap_err();
        assert!(error.to_string().contains("otro canal"), "{error}");
        assert!(operations::residue_owned(&fixture.root, intruder).is_err());
        operations::residue_owned(&fixture.root, owner).unwrap();
        assert_eq!(root_tree(&fixture), before, "{intruder} over {owner}");
        assert_eq!(registered(&shell, NIGHTLY_KEY, "InstallLocation"), None);
        assert_eq!(registered(&shell, BETA_KEY, "InstallLocation"), None);
    }
}

/// Una copia sin `state.json` ni `retained-data.json` cuya generación conserva
/// un manifiesto beta (#2817): solo beta la adopta.
#[test]
fn a_copy_whose_generation_declares_beta_is_only_adopted_by_beta() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .unwrap();
    fixture.write_data();
    cut_before_state(&fixture.root);
    let before = root_tree(&fixture);
    let package = fixture.package_for("nightly", "1.0.0");
    let error = fixture
        .install(&package, Mode::Auto, false, false)
        .unwrap_err();
    assert!(error.to_string().contains("otra instalación"), "{error}");
    assert_eq!(root_tree(&fixture), before);
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .unwrap();
    assert_eq!(
        fs::read(fixture.data().join("opaque.bin")).unwrap(),
        b"opaque\0user\xffbytes"
    );
}

#[test]
fn update_never_turns_a_nightly_root_into_beta() {
    let fixture = Fixture::new();
    let shell = fixture.shell_with("nightly", fixture.path.join("shell"), hive());
    fixture
        .setup(
            &shell,
            &fixture.package_for("nightly", "1.0.0"),
            Mode::Auto,
            None,
        )
        .unwrap();
    fixture.write_data();
    let before = product_snapshot(&fixture, &shell, NIGHTLY_KEY, &BETA_PATHS);
    // A beta ZIP announced as nightly: only the authenticated manifest stops it,
    // because update copies the incoming channel into state.json.
    let mut forged = fixture.package("1.0.1");
    forged.channel = "nightly";
    // A beta package announced as beta: the state of the root stops it.
    let beta = fixture.package("1.0.1");
    for package in [&forged, &beta] {
        let (cancel, mut sink) = (AtomicBool::new(false), Sink::new());
        assert!(
            operations::update(
                &fixture.root,
                &package.borrowed(),
                &mut sink.control(&cancel)
            )
            .is_err()
        );
        assert_eq!(channel_of(&fixture), "nightly");
        assert_eq!(
            product_snapshot(&fixture, &shell, NIGHTLY_KEY, &BETA_PATHS),
            before
        );
    }
    // The running Hub still projects nightly names only.
    let root = disk::path(&fixture.root).unwrap();
    engine::shell::sync_running_with_context(&root, &shell.context, None).unwrap();
    assert_eq!(registered(&shell, BETA_KEY, "InstallLocation"), None);
    assert!(registered(&shell, NIGHTLY_KEY, "InstallLocation").is_some());
}

#[test]
fn foreign_data_are_refused_before_the_orphan_marker_or_any_staging() {
    for (owner, intruder) in [("beta", "nightly"), ("nightly", "beta")] {
        let fixture = Fixture::new();
        let _owner = retained_residue(&fixture, owner);
        // Cleanup already removed Uninstall.exe and left its marker: an orphan
        // that the owner's next Setup would retire.
        fs::remove_file(fixture.root.join("Uninstall.exe")).unwrap();
        assert!(fixture.root.join("installer-cleanup.json").is_file());
        let before = root_tree(&fixture);
        let package = fixture.package_for(intruder, "1.0.0");
        let prepared = std::cell::Cell::new(false);
        let (cancel, mut sink) = (AtomicBool::new(false), Sink::new());
        let error = operations::install(
            &fixture.root,
            &package.borrowed(),
            Mode::Auto,
            &mut sink.control(&cancel),
            |_, _, _| panic!("another channel's data must not reach Windows"),
            || {
                prepared.set(true);
                Ok(())
            },
        )
        .unwrap_err();
        assert!(error.to_string().contains("otro canal"), "{error}");
        assert!(!prepared.get(), "{intruder} over {owner}: orphan untouched");
        assert_eq!(root_tree(&fixture), before, "{intruder} over {owner}");
    }
}

/// #2817 (E): un `retained-data.json` ilegible no dice de quién son los datos.
/// El Setup y el desinstalador de cualquier producto se detienen sin tocar
/// nada (fallo cerrado) y lo explican: no se ha borrado nada.
#[test]
fn an_unreadable_retained_data_stops_every_product_and_keeps_everything() {
    for owner in ["beta", "nightly"] {
        let fixture = Fixture::new();
        let _owner = retained_residue(&fixture, owner);
        fs::write(fixture.root.join("retained-data.json"), b"{roto").unwrap();
        let before = root_tree(&fixture);
        let says_why = |error: &disk::WriteError, step: &str| {
            assert_eq!(error.code, 1, "{owner}/{step}: {error}");
            assert!(
                error
                    .to_string()
                    .contains("No se puede leer retained-data.json"),
                "{owner}/{step}: {error}"
            );
        };
        for channel in ["beta", "nightly"] {
            let folders = fixture.path.join(format!("shell-{channel}"));
            let shell = fixture.shell_with(channel, folders, hive());
            let package = fixture.package_for(channel, "1.0.0");
            for mode in [Mode::Auto, Mode::Repair] {
                let error = fixture.setup(&shell, &package, mode, None).unwrap_err();
                says_why(&error, channel);
            }
            let (cancel, mut sink) = (AtomicBool::new(false), Sink::new());
            let error =
                operations::uninstall(&fixture.root, channel, &mut sink.control(&cancel), |_| {
                    panic!("an unreadable residue must not reach Windows")
                })
                .unwrap_err();
            says_why(&error, channel);
            says_why(
                &operations::residue_owned(&fixture.root, channel).unwrap_err(),
                channel,
            );
            assert_eq!(root_tree(&fixture), before, "{owner}/{channel}");
            for key in [BETA_KEY, NIGHTLY_KEY] {
                assert_eq!(registered(&shell, key, "InstallLocation"), None, "{key}");
            }
        }
    }
}

/// #2817 (F): una copia de datos sin `retained-data.json` es del canal que
/// declara el manifiesto que aún conserva su generación (una instalación cortada
/// antes de escribir `state.json`). Beta ya no adopta las de nightly y nightly
/// recupera las suyas. Con copias de dos dueños nadie adopta nada, y todo se
/// queda como estaba.
#[test]
fn unreferenced_data_belong_to_the_channel_their_generation_declares() {
    let fixture = Fixture::new();
    fixture
        .install(
            &fixture.package_for("nightly", "1.0.0"),
            Mode::Auto,
            false,
            false,
        )
        .unwrap();
    fixture.write_data();
    cut_before_state(&fixture.root);
    install_refused(&fixture, "beta", "nightly manifest", "otra instalación");
    // A second copy whose generation keeps no manifest is beta's: two owners.
    let other = fixture
        .root
        .join("generations/0123456789abcdef0123456789abcdef/data");
    fs::create_dir_all(&other).unwrap();
    fs::write(other.join("opaque.bin"), b"opaque\0user\xffbytes").unwrap();
    for channel in ["beta", "nightly"] {
        install_refused(&fixture, channel, "two owners", "otra instalación");
    }
    fs::remove_dir_all(other.parent().unwrap()).unwrap();
    fixture
        .install(
            &fixture.package_for("nightly", "1.0.0"),
            Mode::Auto,
            false,
            false,
        )
        .unwrap();
    assert_eq!(channel_of(&fixture), "nightly");
    assert_eq!(
        fs::read(fixture.data().join("opaque.bin")).unwrap(),
        b"opaque\0user\xffbytes"
    );
}
/// Ni beta ni nightly instalan; el árbol de la carpeta queda igual byte a byte.
fn install_refused(fixture: &Fixture, channel: &'static str, why: &str, message: &str) {
    let error = refused_untouched(fixture, &fixture.package_for(channel, "1.0.0"));
    assert_eq!(error.code, 1, "{channel}, {why}: {error}");
    assert!(
        error.to_string().contains(message),
        "{channel}, {why}: {error}"
    );
}
/// El Setup se niega antes de `prepare()` (restos de una limpieza) y de Windows,
/// y la carpeta queda igual byte a byte, sin temporal.
fn refused_untouched(fixture: &Fixture, package: &Package) -> disk::WriteError {
    let before = tree_without_staging(fixture);
    let (cancel, mut sink) = (AtomicBool::new(false), Sink::new());
    let error = operations::install(
        &fixture.root,
        &package.borrowed(),
        Mode::Auto,
        &mut sink.control(&cancel),
        |_, _, _| panic!("a refused install must not reach Windows"),
        || panic!("a refused install must not touch cleanup leftovers"),
    )
    .expect_err("the install is refused");
    assert_eq!(root_tree(fixture), before, "{}: {error}", package.version);
    error
}
/// Sin la carpeta vacía de temporales que deja una instalación anterior, así se
/// nota quien vuelva a escribir en ella.
fn tree_without_staging(fixture: &Fixture) -> BTreeMap<String, Vec<u8>> {
    let staging = fixture.root.join("staging");
    if staging.exists() {
        fs::remove_dir(&staging).expect("empty staging");
    }
    root_tree(fixture)
}

/// #2817 (F): sin manifiesto (lo que deja una desinstalación anterior a #2812)
/// la copia es de beta: beta la adopta byte a byte y nightly la rechaza. Sin él
/// tampoco hay versión que comparar (#2882, límite conocido): la adopta incluso
/// un Setup anterior al que la escribió.
#[test]
fn a_copy_without_manifest_is_adopted_byte_for_byte_by_beta_only() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("2.0.0"), Mode::Auto, false, false)
        .unwrap();
    fixture.write_data();
    let generation = fixture.active();
    fs::remove_file(fixture.root.join("state.json")).unwrap();
    // Solo queda `data/` en la generación.
    for entry in fs::read_dir(&generation).unwrap() {
        let path = entry.unwrap().path();
        if path.file_name().unwrap() == "data" {
            continue;
        }
        if path.is_dir() {
            fs::remove_dir_all(&path).unwrap();
        } else {
            fs::remove_file(&path).unwrap();
        }
    }
    let mut copy = BTreeMap::new();
    files_below(&generation.join("data"), "data", &mut copy);
    install_refused(&fixture, "nightly", "no manifest", "otra instalación");
    // El documento recuerda que hubo una 2.0.0: una menor ya no entra.
    let refused = fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect_err("older than the floor");
    assert_eq!(refused.code, 3, "{refused}");
    fixture
        .install(&fixture.package("2.0.0"), Mode::Auto, false, false)
        .unwrap();
    assert_eq!(channel_of(&fixture), "beta");
    let mut adopted = BTreeMap::new();
    files_below(&fixture.data(), "data", &mut adopted);
    assert_eq!(adopted, copy);
}

/// #2817 (F): el manifiesto se lee con el lector cerrado del motor (tope de
/// 64 KiB, campos y canales cerrados). Uno que no se puede leer no dice de quién
/// es la copia: nadie la adopta y el mensaje lo dice sin culpar a otra
/// instalación. Un canal válido sin instalador (testers) es de otro producto.
#[test]
fn a_doubtful_manifest_keeps_the_copy_from_everyone() {
    let fixture = Fixture::new();
    fixture
        .install(
            &fixture.package_for("nightly", "1.0.0"),
            Mode::Auto,
            false,
            false,
        )
        .unwrap();
    fixture.write_data();
    let manifest = fixture.active().join("manifest.json");
    cut_before_state(&fixture.root);
    let declared = fs::read(&manifest).unwrap();
    let text = String::from_utf8(declared.clone()).unwrap();
    let edited = |field: &str, to: serde_json::Value| {
        let mut value: serde_json::Value = serde_json::from_slice(&declared).unwrap();
        value[field] = to;
        if value[field].is_null() {
            value.as_object_mut().unwrap().remove(field);
        }
        serde_json::to_vec(&value).unwrap()
    };
    let with = |channel: serde_json::Value| edited("channel", channel);
    let unreadable = "No se puede leer manifest.json de una copia de tus datos";
    let mut oversized = declared.clone();
    oversized.extend(std::iter::repeat_n(b' ', 65536));
    let cases: [(&str, Vec<u8>, &str); 9] = [
        ("broken JSON", b"{roto".to_vec(), unreadable),
        (
            "two-part version",
            edited("version", json!("2.0")),
            unreadable,
        ),
        ("unknown field", edited("extra", json!(true)), unreadable),
        ("Nightly", with(json!("Nightly")), unreadable),
        ("no channel", with(serde_json::Value::Null), unreadable),
        ("numeric channel", with(json!(1)), unreadable),
        (
            "duplicated channel",
            text.replacen('{', "{\"channel\":\"beta\",", 1).into_bytes(),
            unreadable,
        ),
        ("over 64 KiB", oversized, unreadable),
        ("testers", with(json!("testers")), "otra instalación"),
    ];
    for (why, bytes, message) in cases {
        fs::write(&manifest, bytes).unwrap();
        for channel in ["beta", "nightly"] {
            install_refused(&fixture, channel, why, message);
        }
    }
}

// ---------------------------------------------------------------------------
// #2882: ninguna copia de datos se adopta con un Setup anterior a ella.

const NEWER_DATA: &str = "Tus datos pertenecen a una versión más reciente";
const SEVERAL_COPIES: &str =
    "Hay varias copias antiguas diferentes de tus datos; se conservan todas";

/// Copia sin referencia en `generations/<id…>`: los bytes dados (`None`, una
/// instalación limpia cortada) y, con versión, el manifiesto beta que la declara.
fn loose_copy(fixture: &Fixture, id: &str, version: Option<&str>, bytes: Option<&[u8]>) {
    let generation = fixture.root.join("generations").join(id.repeat(32));
    fs::create_dir_all(generation.join("data")).expect("copy");
    if let Some(bytes) = bytes {
        fs::write(generation.join("data/opaque.bin"), bytes).expect("copy bytes");
    }
    if let Some(version) = version {
        fs::write(generation.join("manifest.json"), declared(version)).expect("manifest");
    }
}
fn declared(version: &str) -> Vec<u8> {
    serde_json::to_vec(&json!({"schema":1,"product":"vantare-native","candidate":true,"architecture":"windows-x64","data_schema":"opaque-v1","source_sha":"0".repeat(40),"source_dirty":false,"build_profile":"Debug","version":version,"channel":"beta","engine":2,"files":[{"path":"bin/vantare.exe","size":1,"sha256":"0".repeat(64)}]})).expect("manifest")
}
/// Una instalación de un programa anterior a `install.json`, cortada antes de
/// escribir `state.json`. Con el documento, la copia se rehace y no hay corte.
fn cut_before_state(root: &Path) {
    for name in ["state.json", "install.json"] {
        fs::remove_file(root.join(name)).expect(name);
    }
}
/// Una raíz reconocida sin estado, con los candados que ya tiene una real.
fn stateless_root() -> Fixture {
    let fixture = Fixture::new();
    disk::open_root(&fixture.root, true).expect("recognized root");
    for name in ["beta-session.lock", ".operation.lock"] {
        drop(disk::lock(&fixture.root, name).expect("lock file"));
    }
    fixture
}
fn refused_as_newer(fixture: &Fixture, package: &Package, why: &str) {
    let error = refused_untouched(fixture, package);
    assert_eq!(error.code, 3, "{why}: {error}");
    assert_eq!(error.to_string(), NEWER_DATA, "{why}");
}

/// Instalación cortada antes de escribir `state.json`: la copia conserva su
/// manifiesto. Un Setup anterior la deja igual; el mismo o uno posterior la
/// adopta byte a byte. Las versiones se comparan como números.
#[test]
fn a_newer_unreferenced_copy_is_refused_and_the_same_or_a_later_setup_adopts_it() {
    for (channel, copy, older, adopts) in [
        ("beta", "2.0.0", "1.0.0", "2.0.0"),
        ("beta", "2.0.0", "1.9.9", "2.0.1"),
        ("nightly", "2.0.0", "1.0.0", "2.0.0"),
        ("nightly", "1.10.0", "1.9.0", "1.11.0"),
    ] {
        let why = format!("{channel} {copy}: {older}, {adopts}");
        let fixture = Fixture::new();
        fixture
            .install(
                &fixture.package_for(channel, copy),
                Mode::Auto,
                false,
                false,
            )
            .unwrap();
        fixture.write_data();
        let data = fixture.data();
        let written = index(&data);
        cut_before_state(&fixture.root);
        refused_as_newer(&fixture, &fixture.package_for(channel, older), &why);
        fixture
            .install(
                &fixture.package_for(channel, adopts),
                Mode::Auto,
                false,
                false,
            )
            .unwrap_or_else(|error| panic!("{why}: {error}"));
        assert_ne!(fixture.data(), data, "{why}: adopting copies");
        assert_eq!(index(&fixture.data()), written, "{why}");
        assert_eq!(index(&data), written, "{why}: the copy stays");
    }
}

/// El canal decide antes que la versión: los datos de otro producto no se
/// anuncian como «más recientes».
#[test]
fn another_channel_wins_over_a_newer_version() {
    for (owner, intruder) in [("beta", "nightly"), ("nightly", "beta")] {
        let fixture = Fixture::new();
        fixture
            .install(
                &fixture.package_for(owner, "2.0.0"),
                Mode::Auto,
                false,
                false,
            )
            .unwrap();
        fixture.write_data();
        cut_before_state(&fixture.root);
        install_refused(&fixture, intruder, owner, "otra instalación");
    }
}

/// Varias copias: manda la versión mayor, esté en la primera o en la última, y
/// aunque otra no tenga manifiesto. Idénticas, da igual cuál se copie;
/// diferentes, sin ninguna posterior se conservan todas como antes.
#[test]
fn the_highest_version_of_several_copies_decides_before_they_are_compared() {
    let (same, other): (&[u8], &[u8]) = (b"first", b"other");
    for (versions, second) in [
        ([Some("1.0.0"), Some("2.0.0")], same),
        ([Some("2.0.0"), Some("1.0.0")], same),
        ([None, Some("2.0.0")], same),
        ([Some("2.0.0"), None], same),
        ([Some("1.0.0"), Some("2.0.0")], other),
        ([Some("2.0.0"), Some("1.0.0")], other),
    ] {
        let why = format!("{versions:?}, identical: {}", second == same);
        let fixture = stateless_root();
        loose_copy(&fixture, "a", versions[0], Some(same));
        loose_copy(&fixture, "b", versions[1], Some(second));
        refused_as_newer(&fixture, &fixture.package("1.0.0"), &why);
        let package = fixture.package("2.0.0");
        if second == same {
            fixture
                .install(&package, Mode::Auto, false, false)
                .unwrap_or_else(|error| panic!("{why}: {error}"));
            assert_eq!(read(&fixture.data().join("opaque.bin")), same, "{why}");
        } else {
            let error = refused_untouched(&fixture, &package);
            assert_eq!(error.code, 1, "{why}: {error}");
            assert_eq!(error.to_string(), SEVERAL_COPIES, "{why}");
        }
    }
}

/// Una instalación limpia cortada deja el manifiesto y `data` vacía: cuenta igual.
#[test]
fn a_cut_clean_install_with_empty_data_still_names_its_version() {
    let fixture = stateless_root();
    loose_copy(&fixture, "a", Some("2.0.0"), None);
    refused_as_newer(&fixture, &fixture.package("1.0.0"), "empty data");
    fixture
        .install(&fixture.package("2.0.0"), Mode::Auto, false, false)
        .unwrap();
    assert_eq!(children(&fixture.data()), 0);
}

/// Una generación sin `data/` no es una copia de datos: su manifiesto, aunque
/// sea posterior, no bloquea ni se toca.
#[test]
fn a_newer_manifest_without_data_is_not_a_copy_and_blocks_nothing() {
    for older_copy in [false, true] {
        let fixture = stateless_root();
        let bare = fixture.root.join("generations").join("a".repeat(32));
        fs::create_dir_all(&bare).expect("generation without data");
        fs::write(bare.join("manifest.json"), declared("2.0.0")).expect("manifest");
        if older_copy {
            loose_copy(&fixture, "b", Some("1.0.0"), Some(b"older"));
        }
        fixture
            .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
            .unwrap_or_else(|error| panic!("copy={older_copy}: {error}"));
        if older_copy {
            assert_eq!(read(&fixture.data().join("opaque.bin")), b"older");
        } else {
            assert_eq!(children(&fixture.data()), 0);
        }
        assert_eq!(read(&bare.join("manifest.json")), declared("2.0.0"));
        assert!(!bare.join("data").exists());
    }
}

/// Sin estado, la versión anunciada se lee antes de tocar nada; y anunciar una
/// mayor que la del ZIP autenticado tampoco adopta.
#[test]
fn an_unreadable_or_forged_announced_version_adopts_nothing() {
    let fixture = stateless_root();
    loose_copy(&fixture, "a", Some("2.0.0"), Some(b"first"));
    let mut package = fixture.package("1.0.0");
    package.version = "3.0".into();
    let error = refused_untouched(&fixture, &package);
    assert_eq!(error.code, 1, "{error}");
    assert_eq!(error.to_string(), "Versión del paquete incompatible");
    package.version = "3.0.0".into();
    let error = fixture
        .install(&package, Mode::Auto, false, false)
        .unwrap_err();
    assert_eq!(error.to_string(), "Versión del paquete incompatible");
    assert!(!fixture.root.join("state.json").exists());
    assert_eq!(children(&fixture.root.join("generations")), 1);
}

/// Con una limpieza sin terminar (#2829), un Setup anterior a los datos de
/// `retained-data.json` se niega sin retirar `Uninstall.exe` ni el marcador, que
/// quedan para el Setup adecuado.
#[test]
fn an_older_setup_over_a_pending_cleanup_keeps_the_uninstaller_and_its_marker() {
    for channel in ["beta", "nightly"] {
        for uninstaller_left in [true, false] {
            let why = format!("{channel}, left={uninstaller_left}");
            let fixture = Fixture::new();
            let shell = retained_residue_of(&fixture, channel, "2.0.0");
            let uninstaller = fixture.root.join("Uninstall.exe");
            let marker = fixture.root.join("installer-cleanup.json");
            if !uninstaller_left {
                fs::remove_file(&uninstaller).unwrap();
            }
            assert!(marker.is_file(), "{why}");
            let before = tree_without_staging(&fixture);
            let mut folders = BTreeMap::new();
            files_below(&shell.folders, "link", &mut folders);
            let error = fixture
                .setup(
                    &shell,
                    &fixture.package_for(channel, "1.0.0"),
                    Mode::Auto,
                    None,
                )
                .unwrap_err();
            assert_eq!(root_tree(&fixture), before, "{why}: {error}");
            assert_eq!(error.code, 3, "{why}: {error}");
            assert_eq!(error.to_string(), NEWER_DATA, "{why}");
            assert_eq!(uninstaller.is_file(), uninstaller_left, "{why}");
            let mut after = BTreeMap::new();
            files_below(&shell.folders, "link", &mut after);
            assert_eq!(after, folders, "{why}");
            for key in [BETA_KEY, NIGHTLY_KEY] {
                assert_eq!(registered(&shell, key, "InstallLocation"), None, "{why}");
            }
            fixture
                .setup(
                    &shell,
                    &fixture.package_for(channel, "2.0.0"),
                    Mode::Auto,
                    None,
                )
                .unwrap_or_else(|error| panic!("{why}: {error}"));
            assert!(!marker.exists(), "{why}");
            assert_eq!(
                read(&fixture.data().join("opaque.bin")),
                b"opaque\0user\xffbytes",
                "{why}"
            );
        }
    }
}

/// Con la limpieza ya terminada (sin desinstalador ni marcador), un Setup
/// anterior a los datos de `retained-data.json` también se niega antes de
/// `prepare()` y deja la carpeta igual.
#[test]
fn an_older_setup_over_newer_retained_data_changes_nothing_without_a_pending_cleanup() {
    for channel in ["beta", "nightly"] {
        let fixture = Fixture::new();
        let shell = retained_residue_of(&fixture, channel, "2.0.0");
        for name in ["Uninstall.exe", "installer-cleanup.json"] {
            fs::remove_file(fixture.root.join(name)).expect("finished cleanup");
        }
        refused_as_newer(&fixture, &fixture.package_for(channel, "1.0.0"), channel);
        fixture
            .setup(
                &shell,
                &fixture.package_for(channel, "2.0.0"),
                Mode::Auto,
                None,
            )
            .unwrap_or_else(|error| panic!("{channel}: {error}"));
        assert_eq!(
            read(&fixture.data().join("opaque.bin")),
            b"opaque\0user\xffbytes",
            "{channel}"
        );
    }
}

/// Con `retained-data.json` (también si una adopción se cortó) manda ese archivo:
/// los manifiestos de otras generaciones no se miran.
#[test]
fn retained_data_decide_whatever_other_generations_declare() {
    let fixture = Fixture::new();
    let shell = retained_residue(&fixture, "beta");
    loose_copy(&fixture, "a", Some("2.0.0"), Some(b"newer"));
    fixture
        .setup(&shell, &fixture.package("1.0.0"), Mode::Auto, None)
        .unwrap();
    assert_eq!(
        read(&fixture.data().join("opaque.bin")),
        b"opaque\0user\xffbytes"
    );
    let other = fixture
        .root
        .join("generations")
        .join("a".repeat(32))
        .join("data/opaque.bin");
    assert_eq!(read(&other), b"newer");
}

// ADR 0111 T3: Confirm and Uninstall gather the recordings of every generation:
// the active one first, then the orphans from the newest, never `previous` nor
// the generation an unconfirmed update staged; a recording moves only if whole.
/// `DuckDB` checksum of what follows the first 8 bytes of a block: 5381, and
/// each further 8-byte word multiplied by a constant and xored in.
fn seal(block: &mut [u8]) {
    let sum = block[8..]
        .as_chunks::<8>()
        .0
        .iter()
        .fold(5381_u64, |sum, word| {
            sum ^ u64::from_le_bytes(*word).wrapping_mul(0xbf58_476d_1ce4_e5b9)
        });
    block[..8].copy_from_slice(&sum.to_le_bytes());
}
/// A recording as `DuckDB` 1.5.5 leaves it: its mark and storage version, two
/// database headers (the newest, at 8 192, counts `blocks` of 4 096 bytes; the
/// older one, more than the file has; neither has free blocks) and those
/// blocks, filled with `fill`; every one sealed with its checksum.
fn duck(blocks: u64, fill: u8) -> Vec<u8> {
    duck_at([4096, 8192], blocks, fill)
}
/// `duck`, with the older and the newest database header at `[older, newest]`.
fn duck_at(places: [usize; 2], blocks: u64, fill: u8) -> Vec<u8> {
    let mut bytes = vec![0_u8; 3 * 4096];
    bytes[8..12].copy_from_slice(b"DUCK");
    bytes[12..20].copy_from_slice(&64_u64.to_le_bytes());
    for (at, iteration, count) in [(places[0], 1_u64, blocks + 7), (places[1], 2, blocks)] {
        for (offset, value) in [(8, iteration), (24, u64::MAX), (32, count), (40, 4096)] {
            bytes[at + offset..at + offset + 8].copy_from_slice(&value.to_le_bytes());
        }
    }
    for header in bytes.as_chunks_mut::<4096>().0 {
        seal(header);
    }
    for _ in 0..blocks {
        let mut block = vec![fill; 4096];
        seal(&mut block);
        bytes.extend(block);
    }
    bytes
}
/// A real recording of the `DuckDB` in use: five blocks of 16 384 bytes.
/// A copy of `hub-host/src/analysis/fixtures/session-v1.duckdb` (same SHA-256).
const SESSION: &[u8] = include_bytes!("fixtures/session-v1.duckdb");
fn born(path: &Path, seconds: u64) -> std::time::SystemTime {
    use std::os::windows::fs::FileTimesExt;
    let at = std::time::UNIX_EPOCH + std::time::Duration::from_secs(seconds);
    // FILE_WRITE_ATTRIBUTES, and FILE_FLAG_BACKUP_SEMANTICS for a folder.
    fs::OpenOptions::new()
        .access_mode(0x100)
        .custom_flags(0x0200_0000)
        .open(path)
        .expect("dates")
        .set_times(fs::FileTimes::new().set_created(at).set_modified(at))
        .expect("dates");
    at
}
impl Fixture {
    /// A (1.0.0) without a reference, B (1.0.1) `previous` and C (1.0.2)
    /// active, with its boot still to confirm.
    fn three_generations(&self) -> [PathBuf; 3] {
        let [a, b] = self.two_generations();
        [a, b, self.upgrade("1.0.2", Mode::Auto)]
    }
    fn uninstall_cut(
        &self,
        cut: &mut dyn FnMut(&str) -> disk::Result<()>,
    ) -> (disk::Result<()>, Vec<String>) {
        self.uninstall_as("beta", cut)
    }
    fn uninstall_as(
        &self,
        channel: &str,
        cut: &mut dyn FnMut(&str) -> disk::Result<()>,
    ) -> (disk::Result<()>, Vec<String>) {
        let cancel = AtomicBool::new(false);
        let mut notes = Vec::new();
        let mut warning = |note: &str| notes.push(note.to_owned());
        let mut control = Control {
            cancel: &cancel,
            progress: &mut |_| {},
            checkpoint: cut,
            warning: &mut warning,
        };
        let result = operations::uninstall(&self.root, channel, &mut control, |_| Ok(()));
        (result, notes)
    }
}
fn read(path: &Path) -> Vec<u8> {
    fs::read(path).unwrap_or_else(|error| panic!("{}: {error}", path.display()))
}
fn read_only(path: &Path, value: bool) {
    let mut permissions = fs::metadata(path).expect("file").permissions();
    permissions.set_readonly(value);
    fs::set_permissions(path, permissions).expect("attribute");
}
fn root_text(fixture: &Fixture) -> String {
    disk::path(&fixture.root)
        .expect("root")
        .display()
        .to_string()
}

#[test]
fn confirm_moves_what_is_missing_keeps_its_dates_and_never_takes_from_previous() {
    let fixture = Fixture::new();
    let [a, b, c] = fixture.three_generations();
    let single = fixture.root.join("recordings");
    let (from_c, from_a, in_b) = (
        ("series-3-3.duckdb", duck(2, 3)),
        ("series-1-1.duckdb", SESSION.to_vec()),
        ("series-2-2.duckdb", duck(1, 2)),
    );
    record(&recordings(&c), &[(from_c.0, &from_c.1)]);
    record(&recordings(&a), &[(from_a.0, &from_a.1), (STATUS, b"{}")]);
    record(&recordings(&b), &[(in_b.0, &in_b.1), (from_a.0, &from_a.1)]);
    let dates = [
        born(&recordings(&c).join(from_c.0), 1_700_000_000),
        born(&recordings(&a).join(from_a.0), 1_700_000_100),
    ];
    let previous = index(&b);
    let notes = fixture.confirm();
    assert_eq!(names(&single), [from_a.0, from_c.0]);
    assert_eq!(read(&single.join(from_c.0)), from_c.1);
    assert_eq!(
        read(&single.join(from_a.0)),
        from_a.1,
        "a real recording is whole"
    );
    for (name, at) in [from_c.0, from_a.0].into_iter().zip(dates) {
        let moved = fs::metadata(single.join(name)).unwrap();
        let got = (moved.created().unwrap(), moved.modified().unwrap());
        assert_eq!(got, (at, at), "moved, never copied: {name}");
    }
    assert_eq!(names(&recordings(&c)), [] as [String; 0]);
    assert_eq!(names(&recordings(&a)), [STATUS]);
    assert_eq!(
        index(&b),
        previous,
        "previous keeps its copy for the way back"
    );
    assert!(noted(&notes, &recordings(&a), "adoptadas 1"), "{notes:?}");
    let log = logged(&fixture.root);
    assert!(
        log.iter().any(|line| line.contains("adoptadas 1")),
        "{log:?}"
    );
    assert!(log.iter().all(|line| !line.contains(&root_text(&fixture))));
}

#[test]
fn confirm_removes_a_copy_only_when_its_hash_matches_the_single_folder() {
    let fixture = Fixture::new();
    let [a, _, _] = fixture.three_generations();
    let (source, single) = (recordings(&a), fixture.root.join("recordings"));
    let same = ("series-1-1.duckdb", duck(1, 1));
    let other = ("series-2-2.duckdb", duck(1, 2)); // the same size, other bytes
    let longer = ("series-3-3.duckdb", duck(2, 3));
    let linked = ("series-4-4.duckdb", duck(1, 4));
    let busy = ("series-5-5.duckdb", duck(1, 5));
    record(
        &single,
        &[
            (same.0, &same.1),
            (other.0, &duck(1, 0x20)),
            (longer.0, &duck(1, 3)),
            (linked.0, &linked.1),
            (busy.0, &busy.1),
        ],
    );
    record(
        &source,
        &[
            (same.0, &same.1),
            (other.0, &other.1),
            (longer.0, &longer.1),
            (busy.0, &busy.1),
        ],
    );
    // Two names of one file: it cannot be held alone, so it stays.
    fs::hard_link(single.join(linked.0), source.join(linked.0)).unwrap();
    let twins = index(&single);
    let writer = opened(&single.join(busy.0), true, 1);
    let notes = fixture.confirm();
    drop(writer);
    assert_eq!(index(&single), twins, "the single folder is never written");
    assert_eq!(names(&source), [other.0, longer.0, linked.0, busy.0]);
    for (name, bytes) in [&other, &longer, &linked, &busy] {
        assert_eq!(&read(&source.join(name)), bytes, "{name}");
    }
    let differs = "su contenido es distinto";
    assert!(
        summarized(&notes, &source, &[other.0, longer.0], differs),
        "{notes:?}"
    );
    assert!(summarized(
        &notes,
        &source,
        &[linked.0],
        "la copia está en uso"
    ));
    let unread = "la de la carpeta única está en uso";
    assert!(summarized(&notes, &source, &[busy.0], unread), "{notes:?}");
}

#[test]
fn a_reverted_orphan_gives_its_whole_recordings_and_keeps_the_broken_ones() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .unwrap();
    fixture.write_documents();
    let a = fixture.active();
    let b = fixture.upgrade("1.0.1", Mode::Auto);
    // B recorded before its boot failed to confirm; a power cut left pieces.
    let whole = duck(3, 0xB);
    // What a cut `CopyFileW` leaves on NTFS: the final size, with zeros after
    // the part that was written.
    let zeros_after_header = [&SESSION[..3 * 4096], &vec![0_u8; 5 * 16_384][..]].concat();
    let last_block_zeros = [&SESSION[..SESSION.len() - 16_384], &[0_u8; 16_384][..]].concat();
    let mut flipped = whole.clone();
    flipped[3 * 4096 + 4096 + 100] ^= 1;
    let mut older_header_flipped = whole.clone();
    older_header_flipped[4096 + 200] ^= 1;
    let files: [(&str, Vec<u8>); 10] = [
        ("series-1-1.duckdb", whole.clone()),
        ("series-2-2.duckdb", SESSION.to_vec()),
        ("series-3-3.duckdb", whole[..whole.len() - 1].to_vec()),
        (
            "series-4-4.duckdb",
            SESSION[..SESSION.len() - 16_384].to_vec(),
        ),
        ("series-5-5.duckdb", vec![0; whole.len()]),
        ("series-6-6.duckdb", whole[..3 * 4096 - 1].to_vec()),
        ("series-7-8.duckdb", zeros_after_header),
        ("series-7-9.duckdb", last_block_zeros),
        ("series-8-8.duckdb", flipped),
        ("series-8-9.duckdb", older_header_flipped),
    ];
    let listed = files
        .each_ref()
        .map(|(name, bytes)| (*name, bytes.as_slice()));
    record(&recordings(&b), &listed);
    let restored = operations::rollback(&fixture.root).unwrap();
    assert_eq!(restored, operations::BootRecovery::Restored);
    assert_eq!(fixture.active(), a);
    let c = fixture.upgrade("1.0.2", Mode::Auto);
    // The active copy of one name is the broken one; the orphan has it whole.
    let half = &whole[..whole.len() / 2];
    record(&recordings(&c), &[("series-7-7.duckdb", half)]);
    record(&recordings(&b), &[("series-7-7.duckdb", &whole)]);
    let notes = fixture.confirm();
    let single = fixture.root.join("recordings");
    let moved = [
        "series-1-1.duckdb",
        "series-2-2.duckdb",
        "series-7-7.duckdb",
    ];
    assert_eq!(names(&single), moved);
    assert_eq!(read(&single.join(moved[0])), whole);
    assert_eq!(read(&single.join(moved[1])), SESSION);
    assert_eq!(read(&single.join(moved[2])), whole);
    let broken: Vec<&str> = files[2..].iter().map(|(name, _)| *name).collect();
    assert_eq!(names(&recordings(&b)), broken);
    for (name, bytes) in &files[2..] {
        assert_eq!(&read(&recordings(&b).join(name)), bytes, "{name}");
    }
    assert_eq!(read(&recordings(&c).join(moved[2])), half);
    // One note per reason, each saying what failed (#2815).
    for (names, detail) in [
        (&broken[..1], IN_USE),
        // Its free list lives in the block that was cut off.
        (
            &broken[1..2],
            "la lista de bloques libres apunta fuera de lo comprobado",
        ),
        (&broken[2..3], "no lleva la marca DUCK"),
        (&broken[3..4], "la cabecera está cortada"),
        (&broken[4..7], "falla la suma de control de un bloque"),
        (&broken[7..], "falla la suma de control de una cabecera"),
    ] {
        let reason = format!("no es una grabación completa ({detail})");
        assert!(
            summarized(&notes, &recordings(&b), names, &reason),
            "{detail}: {notes:?}"
        );
    }
    let half = format!("no es una grabación completa ({IN_USE})");
    assert!(summarized(&notes, &recordings(&c), &[moved[2]], &half));
}

const IN_USE: &str = "falta un bloque en uso";
const BLOCK: usize = 256 * 1024;
fn word(bytes: &[u8], at: usize) -> u64 {
    u64::from_le_bytes(bytes[at..at + 8].try_into().expect("eight bytes"))
}
/// Two recordings of the real recorder (`DuckDB` 1.5.5, blocks of 256 KiB),
/// made by `fixtures/grabaciones-reales.py`: `recortada` counts 15 blocks and
/// has 9, because its last checkpoint cut the six free ones at the end off the
/// file; `completa` has its 15, with free ones inside.
fn real_recordings() -> [Vec<u8>; 2] {
    let zip = include_bytes!("fixtures/grabaciones-reales.zip");
    let mut archive = zip::ZipArchive::new(std::io::Cursor::new(&zip[..])).expect("fixture");
    ["recortada.duckdb", "completa.duckdb"].map(|name| {
        let mut bytes = Vec::new();
        let mut entry = archive.by_name(name).expect(name);
        std::io::Read::read_to_end(&mut entry, &mut bytes).expect(name);
        bytes
    })
}

#[test]
fn confirm_moves_real_recordings_even_when_duckdb_cut_their_free_blocks_off_the_end() {
    let fixture = Fixture::new();
    let [_, _, c] = fixture.three_generations();
    let [trimmed, full] = real_recordings();
    assert_eq!(
        trimmed.len(),
        3 * 4096 + 9 * BLOCK,
        "six free blocks cut off"
    );
    assert_eq!(full.len(), 3 * 4096 + 15 * BLOCK);
    let newest = |bytes: &[u8]| {
        let at = if word(bytes, 8192 + 8) > word(bytes, 4096 + 8) {
            8192
        } else {
            4096
        };
        (at, word(bytes, at + 32), word(bytes, at + 40))
    };
    let counted = [newest(&trimmed), newest(&full)];
    assert_eq!(counted, [(8192, 15, 256 * 1024), (4096, 15, 256 * 1024)]);
    // Both database headers of the same iteration: `DuckDB` takes the one at
    // 8 192, here the newest; the one at 4 096 lists other free blocks.
    let mut tie = trimmed.clone();
    tie[4096 + 8..4096 + 16].copy_from_slice(&word(&trimmed, 8192 + 8).to_le_bytes());
    seal(&mut tie[4096..8192]);
    let files = [
        ("series-1-1.duckdb", &trimmed),
        ("series-2-2.duckdb", &full),
        ("series-3-3.duckdb", &tie),
    ];
    record(
        &recordings(&c),
        &files.map(|(name, bytes)| (name, bytes.as_slice())),
    );
    let notes = fixture.confirm();
    let single = fixture.root.join("recordings");
    assert_eq!(names(&single), files.map(|(name, _)| name), "{notes:?}");
    for (name, bytes) in files {
        assert_eq!(&read(&single.join(name)), bytes, "{name}");
    }
}

#[test]
fn a_cut_or_altered_real_recording_stays_and_the_log_says_why() {
    let fixture = Fixture::new();
    let [_, _, c] = fixture.three_generations();
    let [trimmed, full] = real_recordings();
    let used = 3 * 4096 + 8 * BLOCK; // Block 8 is in use; 9 to 14 are free.
    let mut header = full.clone();
    header[4096 + 100] ^= 1; // The newest database header of `completa`.
    let mut version = full.clone();
    version[12] = 65;
    seal(&mut version[..4096]);
    let files: [(&str, Vec<u8>); 5] = [
        ("series-1-1.duckdb", trimmed[..used].to_vec()),
        ("series-1-2.duckdb", trimmed[..used + BLOCK / 2].to_vec()),
        ("series-2-1.duckdb", full[..full.len() - BLOCK].to_vec()),
        ("series-3-1.duckdb", header),
        ("series-4-1.duckdb", version),
    ];
    let listed = files
        .each_ref()
        .map(|(name, bytes)| (*name, bytes.as_slice()));
    record(&recordings(&c), &listed);
    let notes = fixture.confirm();
    let names_of = files.each_ref().map(|(name, _)| *name);
    assert_eq!(names(&recordings(&c)), names_of);
    for (name, bytes) in &files {
        assert_eq!(&read(&recordings(&c).join(name)), bytes, "{name}");
    }
    assert!(!fixture.root.join("recordings").exists());
    let log = logged(&fixture.root);
    let version = "versión de almacenamiento 65; solo se lee la 64 de DuckDB 1.5.5";
    for (names, detail) in [
        (&names_of[..3], IN_USE),
        (&names_of[3..4], "falla la suma de control de una cabecera"),
        (&names_of[4..], version),
    ] {
        let reason = format!("no es una grabación completa ({detail})");
        assert!(
            summarized(&notes, &recordings(&c), names, &reason),
            "{notes:?}"
        );
        let written = |line: &String| line.contains(&reason) && line.contains(names[0]);
        assert!(log.iter().any(written), "{detail}: {log:?}");
    }
}

/// A recording of 4 096-byte blocks whose newest header counts `2 + missing`
/// while the file has two: block 0 keeps the free list in its metadata parts of
/// 56 bytes (each the pointer to the next and up to six 8-byte words).
fn trimmed(missing: u64, parts: &[(u64, &[u64])]) -> Vec<u8> {
    let mut bytes = duck(2, 0xA);
    for (offset, value) in [(24, 0), (32, 2 + missing)] {
        bytes[8192 + offset..8192 + offset + 8].copy_from_slice(&value.to_le_bytes());
    }
    seal(&mut bytes[8192..3 * 4096]);
    let block = &mut bytes[3 * 4096..4 * 4096];
    block.fill(0);
    for (index, (next, words)) in parts.iter().enumerate() {
        for (at, value) in std::iter::once(next).chain(*words).enumerate() {
            let at = 8 + index * 56 + at * 8;
            block[at..at + 8].copy_from_slice(&value.to_le_bytes());
        }
    }
    seal(block);
    bytes
}

#[test]
fn the_free_list_is_read_bounded_and_anything_unexpected_keeps_the_recording() {
    let fixture = Fixture::new();
    let [_, _, c] = fixture.three_generations();
    let (next, none) = (1_u64 << 56, u64::MAX); // Part 1 of block 0; the end.
    let six: &[u64] = &[7, 2, 3, 4, 5, 6];
    let files: [(&str, Vec<u8>); 10] = [
        // Seven ids over two parts: 2 to 8 are free, the file stops at 2.
        (
            "series-1-1.duckdb",
            trimmed(7, &[(next, six), (none, &[7, 8])]),
        ),
        // The newest header at 4 096, the older one counting more blocks.
        ("series-1-2.duckdb", duck_at([8192, 4096], 2, 0xC)),
        ("series-2-1.duckdb", trimmed(7, &[(0, six)])),
        // A block past the file, and a part past the 64 of a block.
        ("series-3-1.duckdb", trimmed(7, &[(9, six)])),
        ("series-3-2.duckdb", trimmed(7, &[(64 << 56, six)])),
        ("series-4-1.duckdb", trimmed(1, &[(none, &[4, 2])])),
        ("series-5-1.duckdb", trimmed(2, &[(none, &[1, 3])])),
        ("series-5-2.duckdb", trimmed(2, &[(none, &[1, 2])])),
        // Enough ids, but one of them twice.
        ("series-5-3.duckdb", trimmed(2, &[(none, &[2, 3, 3])])),
        // A header that counts 2^60 blocks: stops before reading or allocating.
        ("series-6-1.duckdb", trimmed(1 << 60, &[(none, &[1, 2])])),
    ];
    let listed = files
        .each_ref()
        .map(|(name, bytes)| (*name, bytes.as_slice()));
    record(&recordings(&c), &listed);
    let notes = fixture.confirm();
    let single = fixture.root.join("recordings");
    assert_eq!(names(&single), [files[0].0, files[1].0], "{notes:?}");
    for (name, bytes) in &files[..2] {
        assert_eq!(&read(&single.join(name)), bytes, "{name}");
    }
    let names_of = files.each_ref().map(|(name, _)| *name);
    for (names, detail) in [
        (
            &names_of[2..3],
            "la lista de bloques libres vuelve a una parte ya leída",
        ),
        (
            &names_of[3..5],
            "la lista de bloques libres apunta fuera de lo comprobado",
        ),
        (&names_of[5..6], "la lista de bloques libres supera su tope"),
        (&names_of[6..], IN_USE),
    ] {
        let reason = format!("no es una grabación completa ({detail})");
        assert!(
            summarized(&notes, &recordings(&c), names, &reason),
            "{notes:?}"
        );
    }
}

#[test]
fn the_recording_reader_is_checked_against_the_pinned_duckdb() {
    let lock = include_str!("../../Cargo.lock").replace("\r\n", "\n");
    for package in ["duckdb", "libduckdb-sys"] {
        let pinned = format!("name = \"{package}\"\nversion = \"1.10505.0\"\n");
        assert!(
            lock.contains(&pinned),
            "{package} ya no es DuckDB 1.5.5: el lector de integridad de grabaciones \
             (`intact` en installer/src/engine/operations.rs) solo está validado con \
             ella. Revalida la versión de almacenamiento del byte 12 (64), la lista \
             de bloques libres y el recorte del final; regenera los fixtures reales \
             con tests/fixtures/grabaciones-reales.py y actualiza este test"
        );
    }
}

#[test]
fn confirm_takes_the_active_first_then_the_newest_orphan() {
    use std::os::windows::fs::FileTimesExt;
    let fixture = Fixture::new();
    fixture.two_generations();
    for version in ["1.0.2", "1.0.3"] {
        fixture.upgrade(version, Mode::Auto);
        fixture.confirm();
    }
    let active = fixture.upgrade("1.0.4", Mode::Auto);
    let view = verified(&fixture.root).unwrap().state.unwrap();
    let referenced = [view.active.generation, view.previous.unwrap().generation];
    let generations = fixture.root.join("generations");
    let mut orphans: Vec<_> = names(&generations)
        .into_iter()
        .filter(|id| !referenced.contains(id))
        .collect();
    assert_eq!(orphans.len(), 3);
    // Neither the name nor the date of modification says which one is newer:
    // only the date the folder was created does.
    let at = |seconds: u64| std::time::UNIX_EPOCH + std::time::Duration::from_secs(seconds);
    let [newest, middle, oldest] =
        [("8", 3_u8, 2), ("0", 2, 3), ("f", 1, 1)].map(|(id, born_at, touched)| {
            let path = generations.join(id.repeat(32));
            fs::rename(generations.join(orphans.pop().unwrap()), &path).unwrap();
            record(
                &recordings(&path),
                &[("series-1-1.duckdb", &duck(1, born_at))],
            );
            let times = fs::FileTimes::new()
                .set_created(at(1_600_000_000 + u64::from(born_at)))
                .set_modified(at(1_700_000_000 + touched));
            fs::OpenOptions::new()
                .access_mode(0x100)
                .custom_flags(0x0200_0000)
                .open(&path)
                .unwrap()
                .set_times(times)
                .unwrap();
            path
        });
    let all = "series-2-2.duckdb";
    record(&recordings(&newest), &[(all, &duck(1, 0xB))]);
    record(&recordings(&active), &[(all, &duck(1, 0xC))]);
    fixture.confirm();
    let single = fixture.root.join("recordings");
    assert_eq!(
        read(&single.join(all)),
        duck(1, 0xC),
        "the active one first"
    );
    let first = read(&single.join("series-1-1.duckdb"));
    assert_eq!(first, duck(1, 3), "then the newest orphan");
    assert_eq!(names(&recordings(&newest)), [all]);
    for older in [&middle, &oldest] {
        assert_eq!(names(&recordings(older)), ["series-1-1.duckdb"]);
    }
    assert_eq!(names(&recordings(&active)), [] as [String; 0]);
}

#[test]
fn confirm_keeps_recordings_with_a_wal_together_where_they_are() {
    let fixture = Fixture::new();
    let [a, _, _] = fixture.three_generations();
    let (source, single) = (recordings(&a), fixture.root.join("recordings"));
    let (pair, beside) = ("series-1-1.duckdb", "series-3-3.duckdb");
    let (pair_wal, beside_wal) = (format!("{pair}.wal"), format!("{beside}.wal"));
    record(
        &source,
        &[
            (pair, &duck(1, 1)),
            (&pair_wal, b"last changes"),
            ("series-2-2.duckdb.wal", b"a wal without its recording"),
            (beside, &duck(1, 3)),
        ],
    );
    record(&single, &[(&beside_wal, b"written by the core")]);
    let (before, twins) = (index(&source), index(&single));
    let notes = fixture.confirm();
    assert_eq!(index(&source), before, "nothing leaves the generation");
    assert_eq!(index(&single), twins);
    assert!(
        summarized(&notes, &source, &[pair], "tiene al lado un .wal"),
        "{notes:?}"
    );
    let wal_there = "en la carpeta única hay un .wal";
    assert!(
        summarized(&notes, &source, &[beside], wal_there),
        "{notes:?}"
    );
}

#[test]
fn uninstall_never_gathers_from_a_staged_generation_nor_with_a_doubtful_marker() {
    let gathered = |marker: &dyn Fn(&Path, &str)| {
        let fixture = Fixture::new();
        let [a, _, c] = fixture.three_generations();
        record(&recordings(&a), &[("series-1-1.duckdb", &duck(1, 1))]);
        record(&recordings(&c), &[("series-3-3.duckdb", &duck(1, 3))]);
        let id = a.file_name().unwrap().to_string_lossy().into_owned();
        marker(&fixture.root.join("boot-pending.json"), &id);
        let (result, notes) = fixture.uninstall_cut(&mut |_| Ok(()));
        result.expect("uninstalled");
        let single = fixture.root.join("recordings");
        let moved = if single.exists() {
            names(&single)
        } else {
            Vec::new()
        };
        (moved, notes)
    };
    // The update to C was never confirmed: C is the staged generation.
    let (moved, _) = gathered(&|_, _| {});
    assert_eq!(moved, ["series-1-1.duckdb"]);
    // A marker that stages another generation keeps that one instead.
    let (moved, _) = gathered(&|path, id| {
        let mut marker = disk::read_json(path, None).unwrap();
        marker["stagedGeneration"] = id.into();
        fs::write(path, marker.to_string()).unwrap();
    });
    assert_eq!(moved, ["series-3-3.duckdb"]);
    // A marker nobody can read, or one without its generation: nothing at all.
    for broken in [
        b"{roto".as_slice(),
        b"{\"schema\":1}".as_slice(),
        b"{\"schema\":1,\"stagedGeneration\":\"no es hexadecimal\"}".as_slice(),
    ] {
        let (moved, notes) = gathered(&|path, _| fs::write(path, broken).unwrap());
        assert!(moved.is_empty(), "{moved:?}");
        let said = notes.iter().any(|note| note.contains("boot-pending.json"));
        assert!(said, "{notes:?}");
    }
}

#[test]
fn a_gathering_cut_short_loses_nothing_and_the_next_one_finishes() {
    let fixture = Fixture::new();
    let [a, _, _] = fixture.three_generations();
    let (source, single) = (recordings(&a), fixture.root.join("recordings"));
    let files = [
        ("series-1-1.duckdb", duck(1, 1)),
        ("series-2-2.duckdb", duck(1, 2)),
        ("series-3-3.duckdb", duck(1, 3)),
        ("series-4-4.duckdb", duck(1, 4)),
    ];
    let listed = files
        .each_ref()
        .map(|(name, bytes)| (*name, bytes.as_slice()));
    record(&source, &listed);
    record(&single, &[listed[3]]);
    let before = index(&source);
    // No time left: Confirm still confirms, and touches nothing.
    let mut notes = Vec::new();
    let mut note = |text: &str| notes.push(text.to_owned());
    operations::confirm_within(&fixture.root, std::time::Duration::ZERO, &mut note)
        .expect("confirmed");
    assert!(!fixture.root.join("boot-pending.json").exists());
    assert_eq!(index(&source), before);
    assert_eq!(names(&single), [files[3].0]);
    let later = notes
        .iter()
        .any(|note| note.contains("se sigue en la siguiente"));
    assert!(later, "{notes:?}");
    // Uninstall is cut before its second move, and then resumed.
    let mut moves = 0;
    let (result, _) = fixture.uninstall_cut(&mut |point| {
        moves += usize::from(point == "adopt-move");
        disk::ensure(moves < 2, "corte inyectado")
    });
    assert!(result.is_err());
    assert!(
        fixture.root.join("state.json").exists(),
        "nothing else was done"
    );
    assert_eq!(names(&single), [files[0].0, files[3].0]);
    assert_eq!(names(&source), [files[1].0, files[2].0, files[3].0]);
    let (result, _) = fixture.uninstall_cut(&mut |_| Ok(()));
    result.expect("resumed");
    assert_eq!(names(&source), [] as [String; 0]);
    assert_eq!(names(&single), files.each_ref().map(|(name, _)| *name));
    for (name, bytes) in &files {
        assert_eq!(&read(&single.join(name)), bytes, "{name}");
    }
}

#[test]
fn confirm_notes_what_stays_once_per_reason_and_never_fails_for_it() {
    let fixture = Fixture::new();
    let [a, _, _] = fixture.three_generations();
    let source = recordings(&a);
    let broken: Vec<String> = (1..=7).map(|n| format!("series-{n}-{n}.duckdb")).collect();
    for name in &broken {
        record(&source, &[(name, b"no es DuckDB")]);
    }
    let (short, denied) = ("SERIES~1.DUC", "series-9-9.duckdb");
    record(&source, &[(short, &duck(1, 8)), (denied, &duck(1, 9))]);
    let guard = Denied::new(&source.join(denied));
    let notes = fixture.confirm();
    drop(guard);
    let shown: Vec<&str> = broken.iter().map(String::as_str).collect();
    let reason = "no es una grabación completa";
    assert!(summarized(&notes, &source, &shown, reason), "{notes:?}");
    assert!(notes.iter().any(|note| note.contains(" y 2 más")));
    let foreign = "el nombre no es de una grabación";
    assert!(summarized(&notes, &source, &[short], foreign), "{notes:?}");
    assert!(summarized(&notes, &source, &[denied], "no se puede leer"));
    let kept = notes
        .iter()
        .filter(|note| note.starts_with("Grabaciones de") && note.contains("se conservan"))
        .count();
    assert_eq!(kept, 3, "one note per reason: {notes:?}");
    let log = logged(&fixture.root);
    assert!(
        log.iter().any(|line| line.contains("se conservan 7")),
        "{log:?}"
    );
    assert!(log.iter().all(|line| !line.contains(&root_text(&fixture))));
    // A file where the single folder should be: said once, and Confirm confirms.
    fixture.upgrade("1.0.3", Mode::Auto);
    let single = fixture.root.join("recordings");
    fs::write(&single, b"not a folder").unwrap();
    let before = index(&source);
    let notes = fixture.confirm();
    assert_eq!(index(&source), before);
    assert_eq!(read(&single), b"not a folder");
    let said = notes
        .iter()
        .filter(|note| note.contains("no es una carpeta"));
    assert_eq!(said.count(), 1, "{notes:?}");
}

#[test]
fn an_update_flushes_its_copy_of_the_data_and_keeps_read_only_files_read_only() {
    let fixture = Fixture::new();
    let first = fixture.upgrade("1.0.0", Mode::Auto);
    let file = first.join("data/solo lectura.bin");
    fs::write(&file, b"kept read-only").unwrap();
    read_only(&file, true);
    let second = fixture.upgrade("1.0.1", Mode::Auto);
    let copy = second.join("data/solo lectura.bin");
    assert_eq!(read(&copy), b"kept read-only");
    let locked = |path: &Path| fs::metadata(path).unwrap().permissions().readonly();
    assert!(locked(&copy) && locked(&file));
    read_only(&file, false);
    read_only(&copy, false);
    // The flush writes through its own handle: a copy nobody may write fails.
    let held = opened(&copy, false, 1);
    assert!(disk::flush(&copy).is_err());
    drop(held);
    disk::flush(&copy).expect("flushed");
}

#[test]
fn the_gathering_stays_inside_the_product_of_its_root() {
    // Beta, as before: an uninstall in the name of nightly is refused before it
    // brings or removes anything.
    let beta = Fixture::new();
    let [a, b, c] = beta.three_generations();
    record(&recordings(&a), &[("series-1-1.duckdb", &duck(1, 1))]);
    record(&recordings(&c), &[("series-3-3.duckdb", &duck(1, 3))]);
    let before = index(&beta.root);
    let (result, notes) = beta.uninstall_as("nightly", &mut |_| Ok(()));
    assert!(result.is_err(), "{notes:?}");
    assert_eq!(index(&beta.root), before, "nothing of beta was touched");
    // As beta it gathers as before: the orphan's recording comes; the active
    // one is still the generation an unconfirmed update staged, so it stays.
    let (result, _) = beta.uninstall_cut(&mut |_| Ok(()));
    result.expect("uninstalled as beta");
    assert_eq!(names(&beta.root.join("recordings")), ["series-1-1.duckdb"]);
    assert_eq!(names(&recordings(&c)), ["series-3-3.duckdb"]);
    assert!(fs::read_dir(recordings(&b)).is_err(), "previous had none");
    // Nightly, with its own root: the same rules, bound to its own state.
    let nightly = Fixture::new();
    let install = |version: &str| {
        nightly
            .install(
                &nightly.package_for("nightly", version),
                Mode::Auto,
                false,
                false,
            )
            .expect(version);
        nightly.active()
    };
    let orphan = install("1.0.0");
    install("1.0.1");
    nightly.confirm();
    let active = install("1.0.2");
    assert_eq!(channel_of(&nightly), "nightly");
    let previous = nightly.root.join("generations").join(
        verified(&nightly.root)
            .unwrap()
            .state
            .unwrap()
            .previous
            .unwrap()
            .generation,
    );
    record(&recordings(&orphan), &[("series-1-1.duckdb", &duck(1, 1))]);
    record(
        &recordings(&previous),
        &[("series-2-2.duckdb", &duck(1, 2))],
    );
    record(&recordings(&active), &[("series-3-3.duckdb", &duck(1, 3))]);
    nightly.confirm();
    let single = nightly.root.join("recordings");
    assert_eq!(names(&single), ["series-1-1.duckdb", "series-3-3.duckdb"]);
    assert_eq!(names(&recordings(&previous)), ["series-2-2.duckdb"]);
    // And a beta uninstall never reaches the recordings of nightly.
    let before = index(&nightly.root);
    let (result, _) = nightly.uninstall_as("beta", &mut |_| Ok(()));
    assert!(result.is_err());
    assert_eq!(index(&nightly.root), before);
}

/// Cost of what T3 adds, measured by hand: `--run-ignored only`.
#[test]
#[ignore = "medición: coste de comprobar una grabación y de forzar copias a disco"]
fn measure_the_cost_of_checking_a_recording_and_of_the_flush() {
    let fixture = Fixture::new();
    let [a, _, _] = fixture.three_generations();
    // 64 MiB: about three hours of track.
    let big = duck(16_384, 0x5A);
    record(&recordings(&a), &[("series-1-1.duckdb", &big)]);
    let started = std::time::Instant::now();
    fixture.confirm();
    let checked = started.elapsed();
    assert_eq!(
        names(&fixture.root.join("recordings")),
        ["series-1-1.duckdb"]
    );
    let folder = fixture.path.join("flush");
    fs::create_dir_all(&folder).unwrap();
    let small: Vec<_> = (0..500)
        .map(|n| {
            let path = folder.join(format!("{n}.bin"));
            fs::write(&path, [7_u8; 4096]).unwrap();
            path
        })
        .collect();
    let started = std::time::Instant::now();
    for path in &small {
        disk::flush(path).unwrap();
    }
    let flushed_small = started.elapsed();
    let large = folder.join("grande.bin");
    fs::write(&large, &big).unwrap();
    let started = std::time::Instant::now();
    disk::flush(&large).unwrap();
    let flushed_large = started.elapsed();
    println!(
        "MEDIDA: Confirm con una grabación de 64 MiB comprobada y movida: {checked:?}; \
         flush de 500 archivos de 4 KiB: {flushed_small:?}; \
         flush de 64 MiB recién escritos: {flushed_large:?}"
    );
}

// ---------------------------------------------------------------------------
// P7-1 (#2822): A→B→C de paquetes Electron por el camino del feed
// (`operations::update`, el mismo que usa `vantare.exe` al aplicar), con un
// Confirm o un rollback en cada salto. Cada generación escribe lo suyo.

const IN_A: &str = "series-1700000000000-1.duckdb";
const IN_B: &str = "series-1700000360000-2.duckdb";
const IN_C: &str = "series-1700000720000-3.duckdb";

impl Fixture {
    /// The feed applies an authenticated package after every child exited.
    fn feed(&self, package: &Package) -> disk::Result<()> {
        let (cancel, mut sink) = (AtomicBool::new(false), Sink::new());
        operations::update(&self.root, &package.borrowed(), &mut sink.control(&cancel))
    }
    fn feed_to(&self, version: &str) -> PathBuf {
        self.feed(&self.electron(version)).expect(version);
        self.active()
    }
    fn status(&self) -> serde_json::Value {
        disk::read_json(&self.root.join("update-status.json"), None).expect("update status")
    }
    /// A, installed by Setup with a recording, and B, applied by the feed and
    /// confirmed, which then writes documents and a recording of its own.
    fn chain_to_b(&self, shell: &Shell) -> [PathBuf; 2] {
        self.setup(shell, &self.electron("1.0.0"), Mode::Auto, Some(true))
            .expect("A");
        self.write_documents();
        let a = self.active();
        record(&recordings(&a), &[(IN_A, &duck(1, 0xA1))]);
        let b = self.feed_to("1.0.1");
        self.confirm();
        fs::write(b.join("data/hub/hub-settings.json"), b"{\"by\":\"B\"}").expect("B settings");
        fs::write(b.join("data/hub/hub-ui/Preferences"), b"{}").expect("B profile");
        record(&recordings(&b), &[(IN_B, &duck(1, 0xB2))]);
        [a, b]
    }
}
/// The index of a data folder without its recordings, which Confirm gathers.
fn without_recordings(mut index: Index) -> Index {
    index.retain(|path, _| !path.starts_with("hub/recordings"));
    index
}

#[test]
fn the_feed_takes_a_to_b_to_c_copying_each_from_the_confirmed_generation() {
    let fixture = Fixture::new();
    let shell = fixture.shell();
    let [a, b] = fixture.chain_to_b(&shell);
    let single = fixture.root.join("recordings");
    // B's Confirm brought the copy of A's recording; `previous` keeps its own.
    assert_eq!(names(&single), [IN_A]);
    assert_eq!(names(&recordings(&a)), [IN_A]);
    // A stale write in A after B took over must never reach C.
    fs::write(a.join("data/escrito en A tras B.bin"), b"stale").unwrap();
    let (data_a, data_b, whole_b) = (index(&a.join("data")), index(&b.join("data")), index(&b));
    let location = shell.context.install_location().unwrap();

    let c = fixture.feed_to("1.0.2");
    assert_eq!(
        index(&c.join("data")),
        data_b,
        "C starts from B, not from A"
    );
    assert_eq!(index(&a.join("data")), data_a);
    assert_eq!(index(&b), whole_b);
    let view = verified(&fixture.root).unwrap();
    assert_eq!(view.installed_version(), Some("1.0.2"));
    assert_eq!(
        view.state.unwrap().previous.unwrap().generation,
        b.file_name().unwrap().to_string_lossy()
    );
    assert_eq!(
        fs::read(fixture.root.join("Vantare.exe")).unwrap(),
        fs::read(b.join("bin/vantare.exe")).unwrap()
    );
    assert_launcher_links(&fixture, &shell, true);
    assert_eq!(shell.context.install_location().unwrap(), location);

    let notes = fixture.confirm();
    assert!(!fixture.root.join("boot-pending.json").exists());
    // A, without a reference, loses its binaries; its documents stay and its
    // copy of a recording already in the single folder goes as identical.
    assert_eq!(names(&a), ["data"]);
    assert!(noted(&notes, &a, "retirados"), "{notes:?}");
    assert_eq!(
        without_recordings(index(&a.join("data"))),
        without_recordings(data_a)
    );
    assert_eq!(names(&recordings(&a)), [] as [String; 0]);
    assert_eq!(index(&b), whole_b, "previous keeps the way back");
    assert_eq!(names(&single), [IN_A, IN_B]);
    assert_eq!(names(&recordings(&c)), [] as [String; 0]);
    assert_eq!(
        without_recordings(index(&c.join("data"))),
        without_recordings(data_b)
    );
}

#[test]
fn a_failed_c_goes_back_to_b_untouched_and_c_keeps_what_it_wrote() {
    let fixture = Fixture::new();
    let shell = fixture.shell();
    let [a, b] = fixture.chain_to_b(&shell);
    let (whole_b, data_b) = (index(&b), index(&b.join("data")));
    let c = fixture.feed_to("1.0.2");
    // C wrote before its window failed to confirm the boot (P6).
    fs::write(c.join("data/hub/hub-settings.json"), b"{\"by\":\"C\"}").unwrap();
    fs::write(c.join("data/solo en C.bin"), b"only in C").unwrap();
    record(&recordings(&c), &[(IN_C, &duck(1, 0xC3))]);
    let data_c = index(&c.join("data"));

    assert_eq!(
        operations::rollback(&fixture.root).unwrap(),
        operations::BootRecovery::Restored
    );
    assert_eq!(fixture.active(), b);
    assert_eq!(index(&b), whole_b, "B and its data, as before C");
    assert_eq!(index(&c.join("data")), data_c, "what C wrote stays in C");
    assert_eq!(
        fs::read(fixture.root.join("Vantare.exe")).unwrap(),
        fs::read(b.join("bin/vantare.exe")).unwrap()
    );
    assert_launcher_links(&fixture, &shell, true);
    let status = fixture.status();
    assert_eq!(status["state"], "rollback");
    assert_eq!(status["rejectedVersion"], "1.0.2");
    assert!(!fixture.root.join("boot-pending.json").exists());

    // The next version starts again from B; the feed and Confirm keep C rejected.
    let d = fixture.feed_to("1.0.3");
    assert_eq!(index(&d.join("data")), data_b);
    assert_eq!(fixture.status()["rejectedVersion"], "1.0.2");
    fixture.confirm();
    assert_eq!(fixture.status()["rejectedVersion"], "1.0.2");
    assert_eq!([names(&a), names(&c)], [["data"], ["data"]]);
    // C's recording is not lost: it reaches the single folder, and its other
    // documents stay in C for an explicit recovery.
    assert_eq!(names(&fixture.root.join("recordings")), [IN_A, IN_B, IN_C]);
    assert_eq!(
        without_recordings(index(&c.join("data"))),
        without_recordings(data_c)
    );
    assert!(!d.join("data/solo en C.bin").exists());
}

#[test]
fn a_cut_at_every_point_of_the_b_to_c_hop_leaves_b_or_a_c_to_confirm() {
    for point in ["staged", "before-commit", "after-commit"] {
        let fixture = Fixture::new();
        let shell = fixture.shell();
        let [_, b] = fixture.chain_to_b(&shell);
        let state = fs::read(fixture.root.join("state.json")).unwrap();
        let (whole_b, data_b) = (index(&b), index(&b.join("data")));
        let package = fixture.electron("1.0.2");
        cut_update_at(&fixture, &package, point);
        let view = verified(&fixture.root).expect("valid state after the cut");
        assert_eq!(index(&b), whole_b, "{point}: B untouched");
        if point == "after-commit" {
            // C is active and its boot still to confirm: the next start tries it.
            assert_eq!(view.installed_version(), Some("1.0.2"));
            assert!(!operations::discard_stale_boot_marker(&fixture.root).unwrap());
            let c = fixture.active();
            assert_eq!(index(&c.join("data")), data_b);
            let marker = fs::read(fixture.root.join("boot-pending.json")).unwrap();
            fixture.confirm();
            // Confirm cut before its marker went away: the next start confirms
            // again, with no rollback and nothing more retired.
            fs::write(fixture.root.join("boot-pending.json"), &marker).unwrap();
            let whole = index(&fixture.root.join("generations"));
            // Ya estaba confirmada: el marcador que reaparece sobra.
            assert!(operations::discard_stale_boot_marker(&fixture.root).unwrap());
            assert_eq!(fixture.active(), c);
            assert_eq!(index(&fixture.root.join("generations")), whole);
            assert!(!fixture.root.join("boot-pending.json").exists());
        } else {
            assert_eq!(view.installed_version(), Some("1.0.1"), "{point}");
            assert_eq!(fs::read(fixture.root.join("state.json")).unwrap(), state);
            // Antes de decidir no hay marcador; la preparada se retira.
            assert!(!fixture.root.join("boot-pending.json").exists(), "{point}");
            operations::discard_stale_boot_marker(&fixture.root).unwrap();
            assert_eq!(fixture.active(), b);
            assert_eq!(index(&b), whole_b);
            // And the retry starts from B again.
            fixture.feed(&package).expect("retry");
            assert_eq!(index(&fixture.data()), data_b, "{point}");
            fixture.confirm();
        }
        assert_eq!(
            verified(&fixture.root).unwrap().installed_version(),
            Some("1.0.2")
        );
    }
}

#[test]
fn once_c_is_confirmed_neither_setup_nor_feed_nor_rollback_goes_back_to_b() {
    let fixture = Fixture::new();
    let shell = fixture.shell();
    fixture.chain_to_b(&shell);
    fixture.feed_to("1.0.2");
    fixture.confirm();
    let seen = || {
        let json = |name: &str| disk::read_json(&fixture.root.join(name), None).unwrap();
        (
            json("state.json"),
            json("update-status.json"),
            fs::read(fixture.root.join("Vantare.exe")).unwrap(),
            index(&fixture.root.join("generations")),
        )
    };
    let before = seen();
    let older = fixture.electron("1.0.1");
    for mode in [Mode::Auto, Mode::Repair] {
        assert_eq!(
            fixture.setup(&shell, &older, mode, None).unwrap_err().code,
            3
        );
    }
    assert!(fixture.feed(&older).is_err(), "the feed only goes up");
    assert!(
        fixture.feed(&fixture.electron("1.0.2")).is_err(),
        "nor sideways"
    );
    assert!(
        operations::rollback(&fixture.root).is_err(),
        "no manual way back"
    );
    assert!(seen() == before, "a refused way back changes nothing");
    assert_eq!(children(&fixture.root.join("staging")), 0);
}

/// #2825 (caso 5 de P7): un Setup sobre la instalación conserva la versión
/// rechazada, como Confirm y el feed. `installed::stage` la lee para no volver
/// a ofrecerla, así que tras Reparar B el feed no ofrece C otra vez.
#[test]
fn a_setup_repair_keeps_the_rejected_version() {
    let fixture = Fixture::new();
    let shell = fixture.shell();
    let [_, b] = fixture.chain_to_b(&shell);
    fixture.feed_to("1.0.2");
    assert_eq!(
        operations::rollback(&fixture.root).unwrap(),
        operations::BootRecovery::Restored
    );
    assert_eq!(fixture.status()["rejectedVersion"], "1.0.2");
    let data_b = index(&b.join("data"));
    fixture
        .setup(&shell, &fixture.electron("1.0.1"), Mode::Repair, None)
        .unwrap();
    assert_eq!(index(&fixture.data()), data_b, "the repair keeps B's data");
    let status = fixture.status();
    assert_eq!(status["state"], "current");
    assert_eq!(status["version"], "1.0.1");
    assert_eq!(status["rejectedVersion"], "1.0.2", "kept by Setup");
}

/// Updating with Setup to a version below the rejected one keeps it rejected.
#[test]
fn a_setup_update_below_the_rejected_version_keeps_it_rejected() {
    let fixture = Fixture::new();
    let shell = fixture.shell();
    fixture.chain_to_b(&shell);
    fixture.feed_to("1.0.3");
    assert_eq!(
        operations::rollback(&fixture.root).unwrap(),
        operations::BootRecovery::Restored
    );
    fixture
        .setup(&shell, &fixture.electron("1.0.2"), Mode::Auto, None)
        .unwrap();
    assert_eq!(fixture.status()["version"], "1.0.2");
    assert_eq!(fixture.status()["rejectedVersion"], "1.0.3");
    fixture.confirm();
    assert_eq!(
        verified(&fixture.root).unwrap().installed_version(),
        Some("1.0.2")
    );
    assert_eq!(fixture.status()["rejectedVersion"], "1.0.3");
}

/// Each product keeps its own rejected version: a Setup of one never writes,
/// keeps or clears the other's.
#[test]
fn beta_and_nightly_keep_each_their_own_rejected_version() {
    let (beta_fixture, nightly_fixture) = (Fixture::new(), Fixture::new());
    let folders = beta_fixture.path.join("shell");
    let registry = hive();
    let beta = beta_fixture.shell_with("beta", folders.clone(), registry.clone());
    let nightly = nightly_fixture.shell_with("nightly", folders, registry);
    let nightly_package = |version| {
        nightly_fixture.build_for(
            "nightly",
            "electron-nightly",
            version,
            electron_members(),
            None,
            2,
        )
    };
    // Beta: C (1.0.2) failed and is rejected.
    beta_fixture.chain_to_b(&beta);
    beta_fixture.feed_to("1.0.2");
    assert_eq!(
        operations::rollback(&beta_fixture.root).unwrap(),
        operations::BootRecovery::Restored
    );
    let beta_state = || product_snapshot(&beta_fixture, &beta, BETA_KEY, &NIGHTLY_PATHS);
    let beta_before = beta_state();

    // Nightly: its Setup took 1.0.1, which failed, and then repairs 1.0.0.
    for version in ["1.0.0", "1.0.1"] {
        nightly_fixture
            .setup(&nightly, &nightly_package(version), Mode::Auto, Some(true))
            .unwrap();
    }
    assert_eq!(
        operations::rollback(&nightly_fixture.root).unwrap(),
        operations::BootRecovery::Restored
    );
    nightly_fixture
        .setup(&nightly, &nightly_package("1.0.0"), Mode::Repair, None)
        .unwrap();
    assert_eq!(nightly_fixture.status()["rejectedVersion"], "1.0.1");
    assert_eq!(beta_state(), beta_before, "nightly never touches beta");

    // And beta's repair keeps beta's rejected version, not nightly's.
    let nightly_state = || product_snapshot(&nightly_fixture, &nightly, NIGHTLY_KEY, &BETA_PATHS);
    let nightly_before = nightly_state();
    beta_fixture
        .setup(&beta, &beta_fixture.electron("1.0.1"), Mode::Repair, None)
        .unwrap();
    assert_eq!(beta_fixture.status()["rejectedVersion"], "1.0.2");
    assert_eq!(
        nightly_state(),
        nightly_before,
        "beta never touches nightly"
    );
}

#[test]
fn the_beta_feed_chain_and_the_nightly_setup_chain_never_touch_each_other() {
    let (beta_fixture, nightly_fixture) = (Fixture::new(), Fixture::new());
    let folders = beta_fixture.path.join("shell");
    let registry = hive();
    let beta = beta_fixture.shell_with("beta", folders.clone(), registry.clone());
    let nightly = nightly_fixture.shell_with("nightly", folders, registry);
    let nightly_package = |version| {
        nightly_fixture.build_for(
            "nightly",
            "electron-nightly",
            version,
            electron_members(),
            None,
            2,
        )
    };
    nightly_fixture
        .setup(&nightly, &nightly_package("1.0.0"), Mode::Auto, Some(true))
        .unwrap();
    nightly_fixture.write_documents();
    let nightly_state = || product_snapshot(&nightly_fixture, &nightly, NIGHTLY_KEY, &BETA_PATHS);
    let nightly_before = nightly_state();

    // Beta: A by Setup, B and C by the feed, C fails and goes back to B.
    beta_fixture.chain_to_b(&beta);
    beta_fixture.feed_to("1.0.2");
    assert_eq!(
        operations::rollback(&beta_fixture.root).unwrap(),
        operations::BootRecovery::Restored
    );
    assert_eq!(nightly_state(), nightly_before, "beta chain");
    // A beta package never enters the nightly root through the feed.
    assert!(
        nightly_fixture
            .feed(&nightly_fixture.electron("1.0.1"))
            .is_err()
    );
    assert_eq!(nightly_state(), nightly_before, "refused feed");

    // Nightly has no feed: its Setup takes it 1.0.0 → 1.0.1 → 1.0.2.
    let beta_state = || product_snapshot(&beta_fixture, &beta, BETA_KEY, &NIGHTLY_PATHS);
    let beta_before = beta_state();
    let mut data = index(&nightly_fixture.data());
    for version in ["1.0.1", "1.0.2"] {
        nightly_fixture
            .setup(&nightly, &nightly_package(version), Mode::Auto, None)
            .unwrap();
        assert_eq!(index(&nightly_fixture.data()), data, "{version}");
        operations::confirm(&nightly_fixture.root).unwrap();
        fs::write(
            nightly_fixture.data().join(format!("{version}.bin")),
            version,
        )
        .unwrap();
        data = index(&nightly_fixture.data());
    }
    assert_eq!(beta_state(), beta_before, "nightly chain");
    assert_eq!(channel_of(&nightly_fixture), "nightly");
    assert_eq!(channel_of(&beta_fixture), "beta");
}

// #2893: `retained-data.json` atrasado. Una desinstalación cortada lo deja
// apuntando a la generación de entonces; la actualización por el feed no lo toca.
fn uninstall_cut_before_retiring(fixture: &Fixture) {
    let cancel = AtomicBool::new(false);
    let mut checkpoint = |point: &str| {
        if point == "adopt-move" {
            Err(engine::WriteError::new(1, "injected interruption"))
        } else {
            Ok(())
        }
    };
    let mut control = Control {
        cancel: &cancel,
        progress: &mut |_| {},
        checkpoint: &mut checkpoint,
        warning: &mut |_| {},
    };
    assert!(operations::uninstall(&fixture.root, "beta", &mut control, |_| Ok(())).is_err());
    assert!(fixture.root.join("state.json").is_file());
}

#[test]
fn an_uninstall_after_a_cut_one_and_a_feed_update_never_leaves_stale_retained_data() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect("A");
    fixture.write_data();
    let a = fixture.active();
    record(&recordings(&a), &[(IN_A, &duck(1, 0xA1))]);
    uninstall_cut_before_retiring(&fixture);
    let marker = fixture.root.join("retained-data.json");
    let generation = |marker: &Path| {
        disk::read_json(marker, None).expect("retained marker")["generation"]
            .as_str()
            .expect("generation")
            .to_owned()
    };
    assert_eq!(
        generation(&marker),
        a.file_name().unwrap().to_string_lossy()
    );

    fixture.feed(&fixture.package("1.0.1")).expect("B by feed");
    fixture.confirm();
    let b = fixture.active();
    fs::write(b.join("data/solo en B.bin"), b"newer").expect("newer data");
    let before_a = without_recordings(index(&a.join("data")));
    let before_b = without_recordings(index(&b.join("data")));
    let cancel = AtomicBool::new(false);
    let mut control = Control {
        cancel: &cancel,
        progress: &mut |_| {},
        checkpoint: &mut |_| Ok(()),
        warning: &mut |_| {},
    };
    operations::uninstall(&fixture.root, "beta", &mut control, |_| Ok(())).expect("uninstall B");
    let saved = disk::read_json(&marker, None).expect("retained marker");
    assert_eq!(without_recordings(index(&a.join("data"))), before_a);
    assert_eq!(without_recordings(index(&b.join("data"))), before_b);

    fixture
        .install(&fixture.package("1.0.1"), Mode::Auto, false, false)
        .expect("Setup again");
    assert_eq!(
        fs::read(fixture.data().join("solo en B.bin")).expect("newer data adopted"),
        b"newer"
    );
    assert_eq!(
        saved["generation"],
        &*b.file_name().unwrap().to_string_lossy()
    );
    assert_eq!(saved["version"], "1.0.1");
}

/// #3007: no poder leer la nota (un antivirus la tiene abierta) no es lo mismo
/// que una nota ilegible: se aborta sin retirar nada y repetir lo arregla.
#[test]
fn uninstall_stops_before_retiring_anything_when_retained_data_cannot_be_read() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect("A");
    fixture.write_data();
    record(&recordings(&fixture.active()), &[(IN_A, &duck(1, 0xA1))]);
    uninstall_cut_before_retiring(&fixture);
    fixture.feed(&fixture.package("1.0.1")).expect("B by feed");
    fixture.confirm();
    let b = fixture.active();
    let marker = fixture.root.join("retained-data.json");
    let marker_before = fs::read(&marker).expect("stale marker");
    let state = fs::read(fixture.root.join("state.json")).expect("state");
    let installed = index(&b);
    let cancel = AtomicBool::new(false);
    let mut control = Control {
        cancel: &cancel,
        progress: &mut |_| {},
        checkpoint: &mut |_| Ok(()),
        warning: &mut |_| {},
    };

    let held = fs::OpenOptions::new()
        .read(true)
        .share_mode(0)
        .open(&marker)
        .expect("deny read");
    let refused = operations::uninstall(&fixture.root, "beta", &mut control, |_| Ok(()));
    drop(held);
    assert!(refused.is_err(), "uninstalled without reading the marker");
    assert_eq!(
        fs::read(fixture.root.join("state.json")).expect("state"),
        state
    );
    assert_eq!(fs::read(&marker).expect("marker"), marker_before);
    assert_eq!(index(&b), installed);

    operations::uninstall(&fixture.root, "beta", &mut control, |_| Ok(())).expect("retry");
    assert_eq!(
        disk::read_json(&marker, None).expect("retained marker")["generation"],
        &*b.file_name().unwrap().to_string_lossy()
    );
}

/// Ilegible o de otro canal: no es este caso (#2891) y se conserva tal cual.
#[test]
fn uninstall_keeps_a_retained_data_it_cannot_prove_stale() {
    let foreign = format!(
        r#"{{"schema":1,"generation":"{}","version":"1.0.0","channel":"nightly"}}"#,
        "a".repeat(32)
    );
    for content in ["{damaged", foreign.as_str()] {
        let fixture = Fixture::new();
        fixture
            .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
            .expect("install");
        let marker = fixture.root.join("retained-data.json");
        fs::write(&marker, content).expect("existing marker");
        let cancel = AtomicBool::new(false);
        let mut control = Control {
            cancel: &cancel,
            progress: &mut |_| {},
            checkpoint: &mut |_| Ok(()),
            warning: &mut |_| {},
        };
        operations::uninstall(&fixture.root, "beta", &mut control, |_| Ok(())).expect("uninstall");
        assert_eq!(fs::read_to_string(&marker).expect("kept"), content);
    }
}

// Un archivo ocupado un instante (un antivirus) no es un archivo dañado.

/// Lo abre sin compartir y lo suelta a los `held`; `None`, al soltar el manejador.
fn busy(path: &Path) -> fs::File {
    fs::OpenOptions::new()
        .read(true)
        .share_mode(0)
        .open(path)
        .expect("exclusive handle")
}
fn release_after(path: &Path, held: std::time::Duration) -> std::thread::JoinHandle<()> {
    let handle = busy(path);
    std::thread::spawn(move || {
        std::thread::sleep(held);
        drop(handle);
    })
}
/// 1.0.0 instalada y 1.0.1 por confirmar: la carpeta de la anterior.
fn pending_update(fixture: &Fixture) -> PathBuf {
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect("install");
    let old = fixture.active();
    fixture
        .install(&fixture.package("1.0.1"), Mode::Auto, false, false)
        .expect("update");
    old
}
fn documents(root: &Path) -> Vec<Vec<u8>> {
    ["state.json", "boot-pending.json", "update-status.json"]
        .map(|name| fs::read(root.join(name)).expect(name))
        .into()
}
const MOMENT: std::time::Duration = std::time::Duration::from_millis(300);

#[test]
fn a_rollback_waits_for_a_file_of_the_previous_version_held_for_a_moment() {
    for file in ["manifest.json", "bin/vantare.exe"] {
        let fixture = Fixture::new();
        let old = pending_update(&fixture);
        let release = release_after(&old.join(file), MOMENT);
        assert_eq!(
            operations::rollback(&fixture.root).expect(file),
            operations::BootRecovery::Restored,
            "{file}"
        );
        release.join().unwrap();
        assert_eq!(fixture.active(), old);
    }
}

#[test]
fn a_rollback_over_a_file_that_stays_busy_changes_nothing_and_can_be_retried() {
    for file in ["manifest.json", "bin/vantare.exe"] {
        let fixture = Fixture::new();
        let old = pending_update(&fixture);
        let before = documents(&fixture.root);
        let held = busy(&old.join(file));
        let error = operations::rollback(&fixture.root).expect_err(file);
        assert!(error.message.contains("ocupada"), "{error}");
        assert_eq!(documents(&fixture.root), before, "{file}");
        let log = fs::read_to_string(fixture.root.join("installer-log.txt")).expect("log");
        assert!(log.contains("ocupada"), "{log}");
        drop(held);
        assert_eq!(
            operations::rollback(&fixture.root).expect(file),
            operations::BootRecovery::Restored
        );
        assert_eq!(fixture.active(), old);
    }
}

/// Lo que falta o se niega para siempre sigue siendo «reparar», con su motivo
/// escrito: con el marcador puesto el Setup no dejaría reparar.
#[test]
fn a_missing_or_permanently_denied_previous_file_asks_for_repair_and_says_why() {
    for (file, replaced_by_folder) in [("bin/vantare.exe", false), ("manifest.json", true)] {
        let fixture = Fixture::new();
        let old = pending_update(&fixture);
        fs::remove_file(old.join(file)).expect("damage");
        if replaced_by_folder {
            // Abrir una carpeta como archivo: acceso denegado (os error 5).
            fs::create_dir(old.join(file)).expect("denied");
        }
        assert_eq!(
            operations::rollback(&fixture.root).expect(file),
            operations::BootRecovery::RepairRequired,
            "{file}"
        );
        assert!(!fixture.root.join("boot-pending.json").exists());
        let log = fs::read_to_string(fixture.root.join("installer-log.txt")).expect("log");
        assert!(
            log.contains("motivo") && log.replace('\\', "/").contains(file),
            "{log}"
        );
    }
}

#[test]
fn a_repair_does_not_drop_a_previous_version_that_is_only_busy() {
    let fixture = Fixture::new();
    let old = pending_update(&fixture);
    operations::confirm(&fixture.root).expect("confirm");
    fs::write(fixture.active().join("bin/vantare.exe"), b"damaged").expect("damage");
    let state = fs::read(fixture.root.join("state.json")).expect("state");
    let held = busy(&old.join("manifest.json"));
    fixture
        .install(&fixture.package("1.0.1"), Mode::Repair, false, false)
        .expect_err("repair over a busy previous version");
    assert_eq!(fs::read(fixture.root.join("state.json")).unwrap(), state);
    drop(held);
    fixture
        .install(&fixture.package("1.0.1"), Mode::Repair, false, false)
        .expect("repair");
}

/// Si Confirm falla, el lanzador deshace una versión que sí ha abierto.
#[test]
fn a_confirmation_waits_for_its_documents_held_for_a_moment() {
    for file in ["boot-pending.json", "update-status.json"] {
        let fixture = Fixture::new();
        pending_update(&fixture);
        let release = release_after(&fixture.root.join(file), MOMENT);
        operations::confirm(&fixture.root).expect(file);
        release.join().unwrap();
        assert!(!fixture.root.join("boot-pending.json").exists());
    }
}

// La versión nueva dañada es cuando más falta hace volver atrás.

const DAMAGE: [&str; 4] = [
    "manifest alterado",
    "manifest ausente",
    "sin data",
    "denegado",
];

fn damage(generation: &Path, kind: &str) {
    let manifest = generation.join("manifest.json");
    match kind {
        "manifest alterado" => fs::write(manifest, b"{}").expect("alter"),
        "manifest ausente" => fs::remove_file(manifest).expect("remove"),
        "sin data" => fs::remove_dir_all(generation.join("data")).expect("data"),
        "denegado" => {
            fs::remove_file(&manifest).expect("remove");
            fs::create_dir(&manifest).expect("denied");
        }
        other => panic!("{other}"),
    }
}
/// Con la versión 1.0.1 por confirmar, ambas carpetas: anterior y nueva.
fn pending_pair(fixture: &Fixture) -> (PathBuf, PathBuf) {
    let old = pending_update(fixture);
    fixture.write_data();
    (old, fixture.active())
}
fn recover(fixture: &Fixture) {
    let view = Installation::read(&fixture.root).expect("readable installation");
    operations::recover_launcher(&fixture.root, view.state.as_ref().expect("state"))
        .expect("launcher");
    assert!(!operations::discard_stale_boot_marker(&fixture.root).expect("marker"));
}

#[test]
fn a_damaged_new_version_still_rolls_back_and_nothing_gets_stuck() {
    for kind in DAMAGE {
        let fixture = Fixture::new();
        let (old, new) = pending_pair(&fixture);
        damage(&new, kind);
        assert_eq!(
            operations::rollback(&fixture.root).expect(kind),
            operations::BootRecovery::Restored,
            "{kind}"
        );
        assert_eq!(fixture.active(), old, "{kind}");
        recover(&fixture);
        // La siguiente actualización y su barrido no se atascan ni borran datos.
        fixture
            .install(&fixture.package("1.0.2"), Mode::Auto, false, false)
            .expect(kind);
        operations::confirm(&fixture.root).expect(kind);
        if kind != "sin data" {
            assert!(new.join("data/opaque.bin").is_file(), "{kind}");
        }
    }
}

#[test]
fn a_damaged_new_version_only_rolls_back_with_its_own_marker() {
    for field in ["stagedGeneration", "manifestSha256", "version"] {
        let fixture = Fixture::new();
        let (old, new) = pending_pair(&fixture);
        damage(&new, "manifest ausente");
        let marker = fixture.root.join("boot-pending.json");
        let mut changed = disk::read_json(&marker, None).unwrap();
        changed[field] = "otra cosa".into();
        fs::write(&marker, changed.to_string()).unwrap();
        // El marcador es una copia: manda el documento, que sabe cuál probaba.
        operations::rollback(&fixture.root).expect(field);
        assert_eq!(fixture.active(), old, "{field}");
    }
}

#[test]
fn a_new_version_that_is_only_busy_defers_the_rollback() {
    let fixture = Fixture::new();
    let (old, new) = pending_pair(&fixture);
    let before = documents(&fixture.root);
    let held = busy(&new.join("manifest.json"));
    let error = operations::rollback(&fixture.root).expect_err("busy");
    assert!(error.message.contains("ocupada"), "{error}");
    assert_eq!(documents(&fixture.root), before);
    drop(held);
    operations::rollback(&fixture.root).expect("retry");
    assert_eq!(fixture.active(), old);
}

#[test]
fn a_committed_rollback_loses_its_marker_even_if_the_restored_version_is_damaged() {
    let fixture = Fixture::new();
    let (old, _) = pending_pair(&fixture);
    let status = fixture.root.join("update-status.json");
    fs::remove_file(&status).unwrap();
    fs::create_dir(&status).unwrap();
    operations::rollback(&fixture.root).expect_err("cut after the state commit");
    fs::remove_dir(&status).unwrap();
    damage(&old, "manifest alterado");
    assert!(operations::discard_stale_boot_marker(&fixture.root).expect("discard"));
    assert!(!fixture.root.join("boot-pending.json").exists());
    assert_eq!(
        disk::read_json(&status, None).unwrap()["rejectedVersion"],
        "1.0.1"
    );
}

#[test]
fn a_damaged_launcher_of_the_active_version_never_replaces_the_root_one() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect("install");
    let launcher = fixture.root.join("Vantare.exe");
    let sound = fs::read(&launcher).unwrap();
    fs::write(fixture.active().join("bin/vantare.exe"), b"damaged").unwrap();
    let view = Installation::read(&fixture.root).unwrap();
    operations::recover_launcher(&fixture.root, view.state.as_ref().expect("state"))
        .expect("a damaged source is only noted");
    assert_eq!(fs::read(&launcher).unwrap(), sound);
}

#[test]
fn uninstall_is_not_blocked_by_a_damaged_rejected_version() {
    let fixture = Fixture::new();
    let (_, new) = pending_pair(&fixture);
    damage(&new, "manifest alterado");
    operations::rollback(&fixture.root).expect("rollback");
    let cancel = AtomicBool::new(false);
    let mut control = Control {
        cancel: &cancel,
        progress: &mut |_| {},
        checkpoint: &mut |_| Ok(()),
        warning: &mut |_| {},
    };
    operations::uninstall(&fixture.root, "beta", &mut control, |_| Ok(())).expect("uninstall");
    assert!(new.join("data/opaque.bin").is_file());
    assert!(new.join("bin/vantare.exe").is_file(), "unproven files stay");
}

/// Ninguna de las dos arranca: el Setup, del mismo paquete o más nuevo, tiene
/// que poder dejarla bien, se haya podido ejecutar la vuelta atrás o no.
#[test]
fn with_both_versions_damaged_setup_repairs_and_keeps_the_data() {
    for kind in DAMAGE {
        for (rolled_back, setup) in [(true, "1.0.1"), (false, "1.0.1"), (false, "1.0.2")] {
            let case = format!("{kind} {rolled_back} {setup}");
            let fixture = Fixture::new();
            let (old, new) = pending_pair(&fixture);
            let data = disk::data_index(&new.join("data")).unwrap();
            damage(&new, kind);
            fs::write(old.join("bin/vantare.exe"), b"damaged").unwrap();
            if rolled_back {
                assert_eq!(
                    operations::rollback(&fixture.root).expect(&case),
                    operations::BootRecovery::RepairRequired
                );
                assert!(!fixture.root.join("boot-pending.json").exists());
            }
            let mode = if setup == "1.0.1" {
                Mode::Repair
            } else {
                Mode::Auto
            };
            fixture
                .install(&fixture.package(setup), mode, false, false)
                .expect(&case);
            operations::confirm(&fixture.root).expect(&case);
            assert_ne!(fixture.active(), new, "{case}");
            if kind != "sin data" {
                assert_eq!(disk::data_index(&fixture.data()).unwrap(), data, "{case}");
                assert!(new.join("data/opaque.bin").is_file(), "{case}");
            }
        }
    }
}

#[test]
fn a_damaged_installation_still_refuses_an_older_setup() {
    let fixture = Fixture::new();
    let (_, new) = pending_pair(&fixture);
    operations::confirm(&fixture.root).expect("confirm");
    damage(&new, "manifest ausente");
    let state = fs::read(fixture.root.join("state.json")).unwrap();
    // La anterior es la 1.0.0: sin la versión escrita de la activa entraría.
    let refused = fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect_err("older than what is installed");
    assert_eq!(refused.code, 3, "{refused}");
    assert_eq!(fs::read(fixture.root.join("state.json")).unwrap(), state);
}

#[test]
fn setup_probes_an_installation_whose_active_manifest_is_damaged() {
    let fixture = Fixture::new();
    let (_, new) = pending_pair(&fixture);
    damage(&new, "manifest ausente");
    let context = engine::context::Context::isolated(
        fixture.path.join("LocalAppData"),
        format!(
            "Software\\VantareInstallerMatrix\\{}",
            disk::id().expect("hive ID")
        ),
        fixture.path.join("shell"),
    )
    .and_then(|context| context.for_channel("beta"))
    .expect("isolated context");
    let request = engine::Request::new(
        &vantare_installer::args::Args {
            root: Some(fixture.root.clone()),
            ..Default::default()
        },
        vantare_installer::engine::Operation::Probe,
    );
    let info = context.probe(&request).expect("probe");
    assert_eq!(info.installed_version.as_deref(), Some("1.0.1"));
}

// Un Setup igual o más nuevo siempre saca del atasco.

fn generation_name(path: &Path) -> String {
    path.file_name()
        .expect("name")
        .to_string_lossy()
        .into_owned()
}
fn previous_of(root: &Path) -> Option<String> {
    let state = disk::read_json(&root.join("state.json"), None).expect("state");
    state["previous"]["generation"].as_str().map(str::to_owned)
}
fn roll_back_to(fixture: &Fixture, generation: &Path) {
    assert_eq!(
        operations::rollback(&fixture.root).expect("way back"),
        operations::BootRecovery::Restored
    );
    assert_eq!(fixture.active(), generation);
}

#[test]
fn setup_installs_over_a_pending_boot_and_keeps_the_confirmed_version_behind() {
    for setup in ["1.0.1", "1.0.2"] {
        let fixture = Fixture::new();
        let (old, pending) = pending_pair(&fixture);
        let data = disk::data_index(&pending.join("data")).unwrap();
        fixture
            .install(&fixture.package(setup), Mode::Auto, false, false)
            .expect(setup);
        let new = fixture.active();
        assert_ne!(new, pending, "{setup}");
        assert_eq!(previous_of(&fixture.root), Some(generation_name(&old)));
        assert_eq!(disk::data_index(&new.join("data")).unwrap(), data);
        // Si tampoco arranca, se vuelve a la confirmada.
        roll_back_to(&fixture, &old);
        fixture
            .install(&fixture.package("1.0.3"), Mode::Auto, false, false)
            .expect(setup);
        operations::confirm(&fixture.root).expect(setup);
        assert_eq!(disk::data_index(&pending.join("data")).unwrap(), data);
    }
}

#[test]
fn setup_waits_for_vantare_to_close_and_refuses_an_older_package() {
    let fixture = Fixture::new();
    pending_pair(&fixture);
    let before = documents(&fixture.root);
    for lock in [".bootstrap.lock", "beta-session.lock"] {
        let held = disk::lock(&fixture.root, lock).expect("a running Vantare");
        let refused = fixture
            .install(&fixture.package("1.0.2"), Mode::Auto, false, false)
            .expect_err(lock);
        assert_eq!(refused.code, 2, "{lock}: {refused}");
        drop(held);
    }
    let refused = fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect_err("older than the pending one");
    assert_eq!(refused.code, 3, "{refused}");
    assert_eq!(documents(&fixture.root), before);
}

#[test]
fn setup_never_brings_the_rejected_version_back_as_the_way_back() {
    for published in [true, false] {
        let fixture = Fixture::new();
        let (old, rejected) = pending_pair(&fixture);
        let status = fixture.root.join("update-status.json");
        if published {
            roll_back_to(&fixture, &old);
        } else {
            // Cortada tras el commit: queda el marcador y no el rechazo.
            fs::remove_file(&status).unwrap();
            fs::create_dir(&status).unwrap();
            operations::rollback(&fixture.root).expect_err("cut");
            fs::remove_dir(&status).unwrap();
        }
        damage(&old, "manifest alterado");
        fixture
            .install(&fixture.package("1.0.2"), Mode::Auto, false, false)
            .expect("setup");
        assert_ne!(
            previous_of(&fixture.root),
            Some(generation_name(&rejected)),
            "{published}"
        );
    }
}

#[test]
fn a_cut_setup_over_a_pending_boot_leaves_it_as_it_was() {
    for point in ["staged", "before-commit", "after-commit"] {
        let fixture = Fixture::new();
        let (old, pending) = pending_pair(&fixture);
        let marker = disk::read_json(&fixture.root.join("boot-pending.json"), None).unwrap();
        let package = fixture.package("1.0.2");
        cut_at(&fixture, &package, point, true);
        operations::discard_stale_boot_marker(&fixture.root).expect(point);
        if point != "after-commit" {
            assert_eq!(fixture.active(), pending, "{point}");
            assert_eq!(
                disk::read_json(&fixture.root.join("boot-pending.json"), None).unwrap(),
                marker,
                "{point}"
            );
        }
        // Tras cada corte hay vuelta a la confirmada, y el Setup sigue entrando.
        roll_back_to(&fixture, &old);
        fixture
            .install(&package, Mode::Auto, false, false)
            .expect(point);
        assert_eq!(previous_of(&fixture.root), Some(generation_name(&old)));
    }
}

const BROKEN_MARKERS: [&str; 4] = ["", "{", "{\"schema\":2,\"trial\":true}", "[]"];

fn break_marker(root: &Path, content: &str) -> PathBuf {
    fs::write(root.join("boot-pending.json"), content).expect("broken marker");
    root.join("boot-pending.invalid.json")
}

#[test]
fn a_broken_marker_is_set_aside_and_the_update_is_still_on_trial() {
    for content in BROKEN_MARKERS {
        for damaged in [false, true] {
            let fixture = Fixture::new();
            let (old, new) = pending_pair(&fixture);
            if damaged {
                damage(&new, "manifest alterado");
            }
            let aside = break_marker(&fixture.root, content);
            // Una a prueba que no se puede leer vuelve atrás sin ejecutarse.
            let discarded = operations::discard_stale_boot_marker(&fixture.root).expect(content);
            assert_eq!(discarded, damaged);
            assert_eq!(fs::read_to_string(&aside).expect("kept"), content);
            let log = fs::read_to_string(fixture.root.join("installer-log.txt")).expect("log");
            assert!(log.contains("boot-pending.json"), "{log}");
            if !damaged {
                operations::confirm(&fixture.root).expect("trial confirmed");
                continue;
            }
            assert_eq!(fixture.active(), old);
        }
    }
}

#[test]
fn a_broken_marker_with_nothing_to_go_back_to_is_only_set_aside() {
    // Primera instalación, y vuelta atrás ya hecha: en ambas la activa es la buena.
    for rolled_back in [false, true] {
        let fixture = Fixture::new();
        if rolled_back {
            let (old, _) = pending_pair(&fixture);
            roll_back_to(&fixture, &old);
        } else {
            fixture
                .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
                .expect("install");
        }
        let aside = break_marker(&fixture.root, "{");
        assert!(operations::discard_stale_boot_marker(&fixture.root).expect("discard"));
        assert!(!fixture.root.join("boot-pending.json").exists());
        assert_eq!(fs::read_to_string(&aside).expect("kept"), "{");
    }
}

#[test]
fn setup_is_not_blocked_by_a_broken_marker_nor_a_broken_status() {
    for content in BROKEN_MARKERS {
        let fixture = Fixture::new();
        let (old, _) = pending_pair(&fixture);
        let aside = break_marker(&fixture.root, content);
        fs::write(fixture.root.join("update-status.json"), content).unwrap();
        fixture
            .install(&fixture.package("1.0.2"), Mode::Auto, false, false)
            .expect(content);
        assert_eq!(previous_of(&fixture.root), Some(generation_name(&old)));
        assert_eq!(fs::read_to_string(&aside).expect("kept"), content);
    }
}

// Revisión independiente (#3049): cada prueba dice lo que debería pasar y falla
// mientras el fallo exista.

/// 1.0.0 → 1.0.1 confirmada y usada: lo hecho después solo está en la 1.0.1.
fn used_for_weeks(fixture: &Fixture) -> (PathBuf, PathBuf) {
    let old = pending_update(fixture);
    operations::confirm(&fixture.root).expect("confirm");
    let active = fixture.active();
    fs::write(active.join("data/semanas.bin"), b"trabajo de semanas").expect("user data");
    (old, active)
}

#[test]
fn revision_un_setup_cortado_no_convierte_la_version_confirmada_en_una_a_prueba() {
    let fixture = Fixture::new();
    let (old, active) = used_for_weeks(&fixture);
    fs::write(active.join("bin/vantare.exe"), b"damaged").expect("damage");
    // Se repara con el Setup de la misma versión y se va la luz copiando.
    cut_at(&fixture, &fixture.package("1.0.1"), "staged", true);
    operations::discard_stale_boot_marker(&fixture.root).expect("next start");
    // Lo que hace el lanzador con marcador y una activa que no arranca.
    let recovery = operations::rollback(&fixture.root);
    // Sin verificar los archivos: esta prueba ha dañado la activa.
    let reverted = state_active(&fixture.root) == generation_name(&old);
    let rejected =
        disk::read_json(&fixture.root.join("update-status.json"), None).unwrap()["rejectedVersion"]
            .clone();
    // Y el Setup siguiente parte ya de los datos viejos.
    fixture
        .install(&fixture.package("1.0.2"), Mode::Auto, false, false)
        .expect("setup");
    operations::confirm(&fixture.root).expect("confirm");
    let followed = fixture.data().join("semanas.bin").exists();
    let on_disk = active.join("data/semanas.bin").exists();
    assert!(
        !reverted && followed,
        "revertida={reverted} ({recovery:?}), rechazada={rejected}, la 1.0.2 tiene los datos={followed}, siguen en la carpeta antigua={on_disk}"
    );
}

#[test]
fn revision_un_setup_mas_nuevo_cortado_no_impide_abrir_la_que_funcionaba() {
    let fixture = Fixture::new();
    used_for_weeks(&fixture);
    let manifest: serde_json::Value =
        serde_json::from_slice(&fs::read(fixture.active().join("manifest.json")).unwrap()).unwrap();
    // Un archivo cualquiera, no ejecutable ni sidecar: la versión sigue abriendo.
    let member = manifest["files"]
        .as_array()
        .unwrap()
        .iter()
        .filter_map(|file| file["path"].as_str())
        .find(|path| {
            !Path::new(path)
                .extension()
                .is_some_and(|e| e == "exe" || e == "sha256")
        })
        .expect("asset")
        .to_owned();
    fs::write(fixture.active().join(&member), b"otro contenido").unwrap();
    Installation::read(&fixture.root).expect("abre antes del Setup");
    cut_at(&fixture, &fixture.package("1.0.2"), "staged", true);
    operations::discard_stale_boot_marker(&fixture.root).expect("next start");
    if fixture.root.join("boot-pending.json").exists() {
        let confirmed = operations::confirm(&fixture.root).map_err(|error| error.message);
        let back = operations::rollback_retryable(&fixture.root).map_err(|error| error.message);
        panic!(
            "{member}: el lanzador la abre, no la confirma ({confirmed:?}) y la mata ({back:?})"
        );
    }
}

#[test]
fn revision_un_setup_mas_antiguo_no_entra_sobre_una_activa_sin_manifiesto() {
    let mut entered = Vec::new();
    for status in [None, Some("ready")] {
        let fixture = Fixture::new();
        fixture
            .install(&fixture.package("1.0.1"), Mode::Auto, false, false)
            .expect("first install");
        if let Some(state) = status {
            // Lo que deja el feed con una actualización descargada.
            operations::status(&fixture.root, state, "Actualización lista", "1.0.2").unwrap();
        }
        damage(&fixture.active(), "manifest ausente");
        let result = fixture.install(&fixture.package("1.0.0"), Mode::Auto, false, false);
        if result.is_ok() {
            entered.push(status);
        }
    }
    assert!(
        entered.is_empty(),
        "la 1.0.0 entra sobre la 1.0.1 con status {entered:?}"
    );
}

#[test]
fn revision_un_setup_igual_repara_la_version_restaurada() {
    let fixture = Fixture::new();
    let (old, _) = pending_pair(&fixture);
    roll_back_to(&fixture, &old);
    damage(&old, "manifest ausente");
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect("la activa es la 1.0.0 y el Setup es el de la 1.0.0");
}

#[test]
fn revision_una_que_fallo_no_vuelve_como_anterior() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect("install");
    let good = fixture.active();
    fixture
        .install(&fixture.package("1.0.1"), Mode::Auto, false, false)
        .expect("setup");
    let failed = fixture.active();
    roll_back_to(&fixture, &good);
    fs::write(good.join("bin/vantare.exe"), b"damaged").unwrap();
    fixture
        .install(&fixture.package("1.0.1"), Mode::Auto, false, false)
        .expect("setup");
    assert_ne!(previous_of(&fixture.root), Some(generation_name(&failed)));
}

/// La primera prueba de la revisión, mirando `state.json` en vez de verificar
/// una activa que está dañada a propósito.
#[test]
fn a_cut_repair_never_puts_the_confirmed_version_on_trial() {
    let fixture = Fixture::new();
    let (old, active) = used_for_weeks(&fixture);
    fs::write(active.join("bin/vantare.exe"), b"damaged").expect("damage");
    cut_at(&fixture, &fixture.package("1.0.1"), "staged", true);
    operations::discard_stale_boot_marker(&fixture.root).expect("next start");
    assert!(operations::rollback(&fixture.root).is_err());
    assert_eq!(state_active(&fixture.root), generation_name(&active));
    assert_eq!(previous_of(&fixture.root), Some(generation_name(&old)));
    fixture
        .install(&fixture.package("1.0.2"), Mode::Auto, false, false)
        .expect("setup");
    operations::confirm(&fixture.root).expect("confirm");
    assert!(fixture.data().join("semanas.bin").exists());
}

/// Un Rust publicado no entiende más que `boot-pending.json`: antes de activar
/// no se toca el que ya hay, ni se deja uno que no describa su instalación.
#[test]
fn a_setup_cut_before_activating_leaves_what_an_old_launcher_reads() {
    for pending in [true, false] {
        let fixture = Fixture::new();
        let (_, active) = pending_pair(&fixture);
        if !pending {
            operations::confirm(&fixture.root).expect("confirm");
            fs::write(active.join("bin/vantare.exe"), b"damaged").unwrap();
        }
        let marker = fixture.root.join("boot-pending.json");
        let before = fs::read(&marker).ok();
        cut_at(&fixture, &fixture.package("1.0.2"), "before-commit", true);
        assert_eq!(fs::read(&marker).ok(), before, "{pending}");
    }
}

#[test]
fn uninstall_waits_for_the_launcher_between_apply_and_start() {
    let fixture = Fixture::new();
    pending_pair(&fixture);
    let launcher = disk::lock(&fixture.root, ".bootstrap.lock").expect("launcher");
    let cancel = AtomicBool::new(false);
    let mut control = Control {
        cancel: &cancel,
        progress: &mut |_| {},
        checkpoint: &mut |_| Ok(()),
        warning: &mut |_| {},
    };
    let refused = operations::uninstall(&fixture.root, "beta", &mut control, |_| Ok(()))
        .expect_err("launcher running");
    assert_eq!(refused.code, 2, "{refused}");
    assert!(fixture.root.join("state.json").is_file());
    drop(launcher);
    operations::uninstall(&fixture.root, "beta", &mut control, |_| Ok(())).expect("uninstall");
}

/// Un Rust publicado con el manifiesto dañado, del que no consta la versión: el
/// Setup es la salida y el usuario conserva lo suyo, con el original intacto. Un
/// aviso de actualización ofrecida no cuenta como versión instalada.
#[test]
fn a_setup_over_an_unknown_version_copies_its_data_and_keeps_the_original() {
    for offered in [false, true] {
        let fixture = Fixture::new();
        fixture
            .install(&fixture.package("1.0.1"), Mode::Auto, false, false)
            .expect("install");
        fixture.write_data();
        let old = fixture.active();
        fs::remove_file(fixture.root.join("install.json")).expect("document");
        fs::write(old.join("bin/vantare.exe"), b"no version resource").expect("launcher");
        damage(&old, "manifest ausente");
        if offered {
            operations::status(&fixture.root, "ready", "Actualización lista", "1.0.2")
                .expect("offer");
        }
        let before = index(&old.join("data"));
        fixture
            .install(&fixture.package("1.0.1"), Mode::Auto, false, false)
            .expect("the way out");
        assert_ne!(fixture.active(), old);
        assert_eq!(index(&fixture.data()), before, "nothing is missing");
        operations::confirm(&fixture.root).expect("confirm");
        assert_eq!(index(&old.join("data")), before, "the original stays");
    }
}

#[test]
fn an_unknown_installed_version_is_read_from_its_own_launcher() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect("install");
    let active = fixture.active();
    // Como la deja un Rust publicado: sin registro; el recurso de versión del
    // ejecutable de Windows hace de `FILEVERSION`.
    fs::remove_file(fixture.root.join("install.json")).expect("document");
    let system = PathBuf::from(std::env::var_os("WINDIR").expect("windows")).join("System32");
    fs::copy(system.join("cmd.exe"), active.join("bin/vantare.exe")).expect("launcher");
    damage(&active, "manifest ausente");
    let view = Installation::read_tolerant(&fixture.root).expect("read");
    let version = view.installed_version().expect("from the resource");
    assert!(version.starts_with("10."), "{version}");
    let refused = fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect_err("older than the installed launcher");
    assert_eq!(refused.code, 3, "{refused}");
}

// Todos los estados: solo invariantes. Los datos no se pierden, nunca queda
// activa la que no arrancó y siempre hay salida.

fn state_active(root: &Path) -> String {
    disk::read_json(&root.join("state.json"), None).expect("state")["active"]["generation"]
        .as_str()
        .expect("active")
        .to_owned()
}
fn copy_tree(from: &Path, to: &Path) {
    fs::create_dir_all(to).expect("folder");
    for entry in fs::read_dir(from).expect("read") {
        let entry = entry.expect("entry");
        let target = to.join(entry.file_name());
        if entry.file_type().expect("type").is_dir() {
            copy_tree(&entry.path(), &target);
        } else {
            fs::copy(entry.path(), target).expect("copy");
        }
    }
}
const MARKERS: [&str; 6] = [
    "ausente",
    "de la activa",
    "huérfana",
    "huérfana con superseded",
    "antiguo",
    "corrupto",
];
const LATEST: &[u8] = b"lo ultimo que hizo el usuario";

struct Case {
    fixture: Fixture,
    /// La generación que no llegó a arrancar, si la hay.
    failed: Option<String>,
    /// La generación que tenía lo último del usuario.
    holder: String,
    version: &'static str,
}
fn case(base: &Fixture, previous: &str, active: &str, marker: &str) -> Case {
    let fixture = Fixture::new();
    copy_tree(&base.root, &fixture.root);
    let state = disk::read_json(&fixture.root.join("state.json"), None).expect("state");
    let generations = fixture.root.join("generations");
    let holder = state_active(&fixture.root);
    let behind = state["previous"]["generation"].as_str().unwrap_or("");
    fs::write(generations.join(&holder).join("data/latest.bin"), LATEST).expect("latest");
    let version = if previous == "rechazada" || previous == "ausente" {
        "1.0.0"
    } else {
        "1.0.1"
    };
    let of_active = json!({"schema":1,"version":version,"previous":behind,
        "stagedGeneration":holder,"manifestSha256":state["active"]["manifest_sha256"]});
    let mut orphan = json!({"schema":1,"version":"9.0.0","previous":behind,
        "stagedGeneration":"c".repeat(32),"manifestSha256":"d".repeat(64)});
    let content = match marker {
        "ausente" => None,
        "de la activa" => Some(of_active.to_string()),
        "huérfana" => Some(orphan.to_string()),
        "huérfana con superseded" => {
            orphan["superseded"] = of_active;
            Some(orphan.to_string())
        }
        "antiguo" => Some(json!({"schema":1,"version":version,"previous":behind}).to_string()),
        _ => Some("{".into()),
    };
    if let Some(content) = content {
        fs::write(fixture.root.join("boot-pending.json"), content).expect("marker");
    }
    if previous == "dañada" {
        fs::write(generations.join(behind).join("bin/vantare.exe"), b"damaged").expect("previous");
    }
    match active {
        "dañada" => {
            fs::write(
                generations.join(&holder).join("bin/vantare.exe"),
                b"damaged",
            )
            .expect("active");
        }
        "sin manifiesto" => damage(&generations.join(&holder), "manifest ausente"),
        _ => {}
    }
    Case {
        failed: (previous == "rechazada").then(|| behind.to_owned()),
        fixture,
        holder,
        version,
    }
}
/// Lo último del usuario sigue en la activa o en una generación referenciada; y
/// en la suya nunca se borra. La que no arrancó no vuelve a estar activa.
fn invariants(case: &Case, referenced: bool, why: &str) {
    let root = &case.fixture.root;
    let active = state_active(root);
    let generations = root.join("generations");
    let has = |id: &str| {
        fs::read(generations.join(id).join("data/latest.bin")).is_ok_and(|data| data == LATEST)
    };
    assert!(has(&case.holder), "{why}: datos borrados");
    if referenced {
        assert!(
            has(&active) || previous_of(root).is_some_and(|previous| has(&previous)),
            "{why}: datos sin referencia"
        );
    }
    assert_ne!(
        Some(&active),
        case.failed.as_ref(),
        "{why}: activa la que falló"
    );
}
/// Un Setup igual o más nuevo entra siempre y deja la activa entera.
fn exit_with(case: &Case, setup: &str, why: &str) {
    let fixture = &case.fixture;
    let had_latest = fs::read(
        fixture
            .root
            .join("generations")
            .join(state_active(&fixture.root))
            .join("data/latest.bin"),
    )
    .is_ok();
    fixture
        .install(&fixture.package(setup), Mode::Auto, false, false)
        .unwrap_or_else(|error| panic!("{why}: sin salida: {error}"));
    if fixture.root.join("boot-pending.json").exists() {
        operations::confirm(&fixture.root).unwrap_or_else(|error| panic!("{why}: {error}"));
    }
    invariants(case, false, why);
    let active = fixture.active();
    if had_latest {
        assert_eq!(
            read(&active.join("data/latest.bin")),
            LATEST,
            "{why}: datos"
        );
    }
}
/// Cada prueba recorre los marcadores y la vuelta atrás para una activa y una
/// anterior; partida así, cabe en el plazo (`.config/nextest.toml` corre dos).
fn every_state(active: &str, previous: &str) {
    let base = Fixture::new();
    base.install(&base.package("1.0.0"), Mode::Auto, false, false)
        .expect("base");
    if previous != "ausente" {
        base.install(&base.package("1.0.1"), Mode::Auto, false, false)
            .expect("base update");
        if previous == "rechazada" {
            operations::rollback(&base.root).expect("base rollback");
        } else {
            operations::confirm(&base.root).expect("base confirm");
        }
    }
    for marker in MARKERS {
        for rolled_back in [false, true] {
            let why = format!(
                "activa {active}, anterior {previous}, marcador {marker}, vuelta {rolled_back}"
            );
            let mut case = case(&base, previous, active, marker);
            let root = case.fixture.root.clone();
            let manifest = root
                .join("generations")
                .join(&case.holder)
                .join("manifest.json");
            let held = (active == "ocupada").then(|| busy(&manifest));
            let mut restored = false;
            let started = operations::discard_stale_boot_marker(&root);
            if rolled_back && started.is_ok() {
                let before = state_active(&root);
                if operations::rollback(&root)
                    .is_ok_and(|recovery| recovery == operations::BootRecovery::Restored)
                {
                    case.failed = Some(before);
                    restored = true;
                }
            } else if let Ok(view) = Installation::read(&root)
                && let Some(state) = &view.state
            {
                let _ = operations::recover_launcher(&root, state);
            }
            if held.is_some() {
                // Ocupada no autoriza nada.
                assert_eq!(state_active(&root), case.holder, "{why}");
            }
            drop(held);
            invariants(&case, true, &why);
            // Con el mismo Setup cuando la activa sigue siendo la de antes.
            let setup = if rolled_back && !restored {
                case.version
            } else {
                "2.0.0"
            };
            exit_with(&case, setup, &why);
        }
    }
}
#[test]
fn every_state_sound_active_absent_previous() {
    every_state("sana", "ausente");
}
#[test]
fn every_state_sound_active_sound_previous() {
    every_state("sana", "sana");
}
#[test]
fn every_state_sound_active_damaged_previous() {
    every_state("sana", "dañada");
}
#[test]
fn every_state_sound_active_rejected_previous() {
    every_state("sana", "rechazada");
}
#[test]
fn every_state_damaged_active_absent_previous() {
    every_state("dañada", "ausente");
}
#[test]
fn every_state_damaged_active_sound_previous() {
    every_state("dañada", "sana");
}
#[test]
fn every_state_damaged_active_damaged_previous() {
    every_state("dañada", "dañada");
}
#[test]
fn every_state_damaged_active_rejected_previous() {
    every_state("dañada", "rechazada");
}
#[test]
fn every_state_unlisted_active_absent_previous() {
    every_state("sin manifiesto", "ausente");
}
#[test]
fn every_state_unlisted_active_sound_previous() {
    every_state("sin manifiesto", "sana");
}
#[test]
fn every_state_unlisted_active_damaged_previous() {
    every_state("sin manifiesto", "dañada");
}
#[test]
fn every_state_unlisted_active_rejected_previous() {
    every_state("sin manifiesto", "rechazada");
}
#[test]
fn every_state_busy_active_absent_previous() {
    every_state("ocupada", "ausente");
}
#[test]
fn every_state_busy_active_sound_previous() {
    every_state("ocupada", "sana");
}
#[test]
fn every_state_busy_active_damaged_previous() {
    every_state("ocupada", "dañada");
}
#[test]
fn every_state_busy_active_rejected_previous() {
    every_state("ocupada", "rechazada");
}

fn ledger(root: &Path) -> engine::ledger::Doc {
    match engine::store::read(root).expect("install.json") {
        engine::store::Stored::Ours(doc) => *doc,
        other => panic!("install.json: {other:?}"),
    }
}
/// Las copias que dejó el código de siempre, byte a byte, y las que escribe el
/// documento al asentarse.
fn assert_copies_identical(root: &Path, names: &[&str]) {
    let read = || -> Vec<Option<Vec<u8>>> {
        ["state.json", "boot-pending.json", "retained-data.json"]
            .iter()
            .map(|name| fs::read(root.join(name)).ok())
            .collect()
    };
    let before = read();
    assert_eq!(
        ["state.json", "boot-pending.json", "retained-data.json"]
            .iter()
            .zip(&before)
            .filter_map(|(name, bytes)| bytes.as_ref().map(|_| *name))
            .collect::<Vec<_>>(),
        names
    );
    engine::store::settle(root, &ledger(root), &mut |_| Ok(())).expect("settle");
    assert_eq!(read(), before, "same bytes as today");
}

#[test]
fn install_json_follows_the_orders_and_writes_the_same_copies() {
    use engine::ledger::Status;
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect("install");
    fixture.write_data();
    let first = ledger(&fixture.root);
    let original = first.active.clone().expect("active");
    assert_eq!(first.status(&original), Some(Status::Confirmed));
    assert_copies_identical(&fixture.root, &["state.json"]);
    let cancel = AtomicBool::new(false);
    let mut control = Control {
        cancel: &cancel,
        progress: &mut |_| {},
        checkpoint: &mut |_| Ok(()),
        warning: &mut |_| {},
    };
    let update = fixture.package("1.0.1");
    operations::update(&fixture.root, &update.borrowed(), &mut control).expect("update");
    let trial = ledger(&fixture.root);
    assert_eq!(trial.trial(), trial.active.as_ref());
    assert_eq!(trial.fallback.as_ref(), Some(&original));
    assert_copies_identical(&fixture.root, &["state.json", "boot-pending.json"]);
    operations::rollback(&fixture.root).expect("rollback");
    let back = ledger(&fixture.root);
    assert_eq!(back.active.as_ref(), Some(&original));
    let failed = trial.active.expect("trial");
    assert_eq!(back.status(&failed), Some(Status::Failed));
    assert_eq!(back.fallback, None, "the failed one is never a reserve");
    let next = fixture.package("1.0.2");
    operations::update(&fixture.root, &next.borrowed(), &mut control).expect("update");
    operations::confirm(&fixture.root).expect("confirm");
    let confirmed = ledger(&fixture.root);
    assert_eq!(confirmed.floor, Some(engine::ledger::Version([1, 0, 2])));
    assert_eq!(confirmed.status(&failed), Some(Status::Failed));
    assert_copies_identical(&fixture.root, &["state.json"]);
    let signals = ["hub-ready", "session-ready"].map(|name| fixture.root.join(name));
    for signal in &signals {
        fs::write(signal, "token").expect("signal");
    }
    operations::uninstall(&fixture.root, "beta", &mut control, |_| Ok(())).expect("uninstall");
    assert!(signals.iter().all(|signal| !signal.exists()));
    let gone = ledger(&fixture.root);
    assert_eq!(gone.active, None);
    assert_eq!(gone.floor, confirmed.floor);
    assert_copies_identical(&fixture.root, &["retained-data.json"]);
}

#[test]
fn an_install_json_of_a_newer_program_is_never_overwritten() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect("install");
    let document = fixture.root.join("install.json");
    let id = "a".repeat(32);
    let newer = [
        json!({"schema":2,"anything":true}),
        json!({"schema":1,"product":"vantare-native","channel":"beta","generations":{id:{"status":"archived"}}}),
    ];
    for (patch, foreign) in newer.iter().enumerate() {
        let bytes = serde_json::to_vec(foreign).expect("JSON");
        fs::write(&document, &bytes).expect("newer document");
        let package = fixture.package(&format!("1.0.{}", patch + 1));
        let before = index(&fixture.root);
        let refused = fixture
            .install(&package, Mode::Auto, false, false)
            .expect_err("un Setup más antiguo se niega");
        assert_eq!(refused.code, 3, "{refused}");
        assert!(boot::boot(&fixture.root).is_err());
        assert_eq!(index(&fixture.root), before, "no se toca nada");
        assert_eq!(fs::read(&document).expect("kept"), bytes);
    }
    fs::write(&document, b"{\"schema\":1,").expect("torn document");
    fixture
        .install(&fixture.package("1.0.5"), Mode::Auto, false, false)
        .expect("setup");
    assert!(ledger(&fixture.root).active.is_some(), "rebuilt");
    assert_eq!(
        fs::read(fixture.root.join("install.invalid.json")).expect("copy"),
        b"{\"schema\":1,"
    );
}

use engine::boot::{self, Boot};
use engine::ledger::{ATTEMPTS, Doc, Event, Status, step};

/// 1.0.0 confirmada y la 1.0.1 a prueba, como la deja el feed. Los ids.
fn on_trial(fixture: &Fixture) -> (String, String) {
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect("install");
    let first = state_active(&fixture.root);
    fixture.feed(&fixture.package("1.0.1")).expect("update");
    (first, state_active(&fixture.root))
}
fn spend_attempts(root: &Path, id: &str) {
    for _ in 0..ATTEMPTS {
        boot::started(root, id).expect("started");
    }
}
fn launcher_of(root: &Path, id: &str) -> bool {
    let own = root.join("generations").join(id).join("bin/vantare.exe");
    fs::read(root.join("Vantare.exe")).expect("root") == fs::read(own).expect("own")
}

#[test]
fn boot_starts_counts_and_confirms_with_the_token_of_that_generation() {
    let fixture = Fixture::new();
    let (first, next) = on_trial(&fixture);
    let start = boot::boot(&fixture.root).expect("boot");
    assert_eq!(
        start,
        Boot::Start {
            generation: next.clone(),
            trial: true
        }
    );
    // El testigo: media generación y media del arranque, 32 cifras.
    let token = |id: &str| format!("{}0000000000000000", &id[..16]);
    assert!(
        launcher_of(&fixture.root, &first),
        "the confirmed launcher supervises"
    );
    boot::started(&fixture.root, &next).expect("started");
    assert_eq!(ledger(&fixture.root).generations[&next].attempts, 1);
    // Con la sesión viva se pide el Hub y no cambia nada.
    let session = busy(&fixture.root.join("beta-session.lock"));
    let before = ledger(&fixture.root);
    assert_eq!(boot::boot(&fixture.root).expect("alive"), Boot::Open);
    assert_eq!(ledger(&fixture.root), before);
    // Un testigo de otra generación no confirma; el suyo sí.
    fs::write(fixture.root.join("session-ready"), token(&first)).unwrap();
    assert_eq!(boot::boot(&fixture.root).expect("old token"), Boot::Open);
    assert_eq!(ledger(&fixture.root), before);
    fs::write(fixture.root.join("session-ready"), token(&next)).unwrap();
    assert_eq!(boot::boot(&fixture.root).expect("its token"), Boot::Open);
    drop(session);
    let confirmed = ledger(&fixture.root);
    assert_eq!(confirmed.status(&next), Some(Status::Confirmed));
    assert!(launcher_of(&fixture.root, &next));
    assert!(!fixture.root.join("boot-pending.json").exists());
    assert_eq!(confirmed.copies.before, None);
}

#[test]
fn three_starts_without_opening_go_back_and_a_busy_reserve_decides_nothing() {
    let fixture = Fixture::new();
    let (first, next) = on_trial(&fixture);
    spend_attempts(&fixture.root, &next);
    let manifest = fixture
        .root
        .join("generations")
        .join(&first)
        .join("manifest.json");
    let before = ledger(&fixture.root);
    let held = busy(&manifest);
    let error = boot::boot(&fixture.root).expect_err("busy reserve");
    drop(held);
    assert_eq!(error.code, 2, "{error}");
    assert_eq!(ledger(&fixture.root), before);
    let start = boot::boot(&fixture.root).expect("rollback");
    assert!(matches!(start, Boot::Start { generation, trial: false, .. } if generation == first));
    assert_eq!(state_active(&fixture.root), first);
    assert_eq!(ledger(&fixture.root).status(&next), Some(Status::Failed));
    let status = disk::read_json(&fixture.root.join("update-status.json"), None).unwrap();
    assert_eq!(status["state"], "rollback");
    assert_eq!(status["rejectedVersion"], "1.0.1");
}

/// El documento sin lo que solo dice si Asentar terminó.
fn decided(mut doc: Doc) -> Doc {
    doc.copies.before = None;
    doc
}
fn copies_of(root: &Path) -> Vec<Option<Vec<u8>>> {
    ["state.json", "boot-pending.json", "retained-data.json"]
        .iter()
        .map(|name| fs::read(root.join(name)).ok())
        .collect()
}
/// Un corte tras cada escritura de Asentar, en cada suceso: la orden siguiente
/// no toma nuestra copia anterior por la de otro y termina el trabajo.
#[test]
fn a_cut_between_any_two_writes_keeps_the_decision_and_settle_finishes_it() {
    let points = [
        "",
        "state.json",
        "boot-pending.json",
        "retained-data.json",
        "launcher",
    ];
    let mut cuts = 0;
    for event in ["activate", "opened", "failed", "uninstall"] {
        for point in points {
            let fixture = Fixture::new();
            let root = fixture.root.clone();
            let (_, next) = on_trial(&fixture);
            let trial = ledger(&root);
            let wanted = match event {
                // Desde la confirmada hasta la prueba.
                "activate" => {
                    let back = step(
                        Some(&{
                            let mut spent = trial.clone();
                            spent.generations.get_mut(&next).unwrap().attempts = ATTEMPTS;
                            spent
                        }),
                        &Event::Boot {
                            session_alive: false,
                            ready: false,
                            reserve_usable: true,
                        },
                    )
                    .unwrap();
                    let confirmed = engine::store::commit(&root, back).expect("base");
                    engine::store::settle(&root, &confirmed, &mut |_| Ok(())).expect("base");
                    let mut again = trial.clone();
                    let entry = again.generations.remove(&next).unwrap();
                    again.generations = ledger(&root).generations;
                    again.generations.remove(&next);
                    again.generations.insert("e".repeat(32), entry);
                    copy_tree(
                        &root.join("generations").join(&next),
                        &root.join("generations").join("e".repeat(32)),
                    );
                    again.active = Some("e".repeat(32));
                    again.data = Some(engine::ledger::data_of(&"e".repeat(32)));
                    again
                }
                "opened" => step(Some(&trial), &Event::Opened { id: next.clone() }).unwrap(),
                "failed" => {
                    let mut spent = trial.clone();
                    spent.generations.get_mut(&next).unwrap().attempts = ATTEMPTS;
                    step(
                        Some(&spent),
                        &Event::Boot {
                            session_alive: false,
                            ready: false,
                            reserve_usable: true,
                        },
                    )
                    .unwrap()
                }
                _ => step(Some(&trial), &Event::Uninstall).unwrap(),
            };
            let committed = engine::store::commit(&root, wanted).expect(event);
            let mut reached = point.is_empty();
            let cut = engine::store::settle(&root, &committed, &mut |at| {
                if at == point {
                    reached = true;
                    return Err(engine::WriteError::new(1, "cut"));
                }
                Ok(())
            });
            if point.is_empty() {
                // Cortado antes de la primera escritura: solo está el documento.
                fs::write(
                    root.join("install.json"),
                    serde_json::to_vec(&committed).unwrap(),
                )
                .unwrap();
            } else if !reached {
                cut.expect("this event does not write that file");
                continue;
            }
            cuts += 1;
            let read = engine::store::current(&root).expect(event).expect(event);
            assert_eq!(
                decided(read.clone()),
                decided(committed.clone()),
                "{event} {point}"
            );
            let done = engine::store::settle(&root, &read, &mut |_| Ok(())).expect(event);
            assert_eq!(done.copies.before, None);
            let finished = copies_of(&root);
            assert_eq!(
                engine::store::current(&root).unwrap().unwrap(),
                done,
                "{event} {point}"
            );
            engine::store::settle(&root, &done, &mut |_| Ok(())).expect("repeatable");
            assert_eq!(copies_of(&root), finished, "{event} {point}");
        }
    }
    assert!(cuts >= 12, "{cuts}");
}

/// El lanzador Rust publicado, en medio: `VANTARE_PUBLISHED_ENGINE` es un
/// binario compilado del motor de `origin/nightly` (orden y raíz). Sin él, la
/// prueba no comprueba nada y lo dice.
#[test]
fn the_document_follows_a_published_launcher() {
    let Some(published) = std::env::var_os("VANTARE_PUBLISHED_ENGINE") else {
        eprintln!("omitido: falta VANTARE_PUBLISHED_ENGINE");
        return;
    };
    let run = |order: &str, root: &Path| {
        let status = Command::new(&published)
            .arg(order)
            .arg(root)
            .creation_flags(0x0800_0000)
            .status()
            .expect("published engine");
        assert!(status.success(), "{order}");
    };
    let follow = |root: &Path| {
        engine::store::current(root)
            .expect("absorb")
            .expect("installed")
    };

    // Confirma la que puso a prueba el motor nuevo.
    let fixture = Fixture::new();
    let (first, next) = on_trial(&fixture);
    run("confirm", &fixture.root);
    let doc = follow(&fixture.root);
    assert_eq!(doc.status(&next), Some(Status::Confirmed));
    assert_eq!(doc.fallback.as_ref(), Some(&first));
    assert_eq!(doc.floor, Some(engine::ledger::Version([1, 0, 1])));
    assert!(matches!(
        boot::boot(&fixture.root).expect("boot"),
        Boot::Start { trial: false, .. }
    ));
    // Y desinstala.
    run("uninstall", &fixture.root);
    let doc = follow(&fixture.root);
    assert_eq!(doc.active, None);
    assert_eq!(doc.data, Some(engine::ledger::data_of(&next)));

    // Vuelve atrás: la que falló no revive.
    let fixture = Fixture::new();
    let (first, next) = on_trial(&fixture);
    run("rollback", &fixture.root);
    let doc = follow(&fixture.root);
    assert_eq!(doc.active.as_ref(), Some(&first));
    assert_eq!(doc.status(&next), Some(Status::Failed));
    assert_eq!(doc.fallback, None);
    let start = boot::boot(&fixture.root).expect("boot");
    assert!(matches!(start, Boot::Start { generation, trial: false } if generation == first));
    assert_eq!(follow(&fixture.root).status(&next), Some(Status::Failed));

    // Entre el documento y sus copias: un corte, y el publicado actúa.
    let fixture = Fixture::new();
    let (_, next) = on_trial(&fixture);
    let trial = ledger(&fixture.root);
    let opened = step(Some(&trial), &Event::Opened { id: next.clone() }).expect("opened");
    engine::store::commit(&fixture.root, opened).expect("cut before the copies");
    run("confirm", &fixture.root);
    assert_eq!(follow(&fixture.root).status(&next), Some(Status::Confirmed));
}

// Segunda revisión independiente (#3049): cada prueba dice lo que debería pasar
// y falla mientras el fallo exista.

/// Otro programa lee el archivo compartiendo solo la lectura (un antivirus, una
/// copia de seguridad).
fn being_read(path: &Path, share: u32) -> fs::File {
    fs::OpenOptions::new()
        .read(true)
        .share_mode(share)
        .open(path)
        .expect("reader")
}
/// Un Setup de la versión siguiente que no arrancó: (la buena, la que falló).
fn failed_repair(fixture: &Fixture) -> (PathBuf, PathBuf) {
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect("install");
    let good = fixture.active();
    fixture
        .install(&fixture.package("1.0.1"), Mode::Auto, false, false)
        .expect("setup");
    (good, fixture.active())
}

#[test]
fn revision4_un_documento_que_otro_lee_es_ocupado_y_no_un_fallo() {
    // 1: comparte lectura. 7: comparte todo, como leen Go y el Hub.
    let mut wrong = Vec::new();
    for share in [1, 7] {
        let fixture = Fixture::new();
        pending_pair(&fixture);
        let held = being_read(&fixture.root.join("update-status.json"), share);
        if let Err(error) = operations::confirm(&fixture.root)
            && error.code != 2
        {
            wrong.push(format!("confirmar, share {share}: {} {error}", error.code));
        }
        drop(held);
        let fixture = Fixture::new();
        pending_pair(&fixture);
        let held = being_read(&fixture.root.join("state.json"), share);
        if let Err(error) = operations::rollback(&fixture.root)
            && error.code != 2
        {
            wrong.push(format!("volver, share {share}: {} {error}", error.code));
        }
        drop(held);
    }
    assert!(wrong.is_empty(), "{wrong:#?}");
}

#[test]
fn revision4_la_vuelta_atras_cortada_de_una_reparacion_igual_se_termina() {
    let fixture = Fixture::new();
    let (good, _) = failed_repair(&fixture);
    // Cortada tras el commit, como en las pruebas de la 1.0.1.
    let status = fixture.root.join("update-status.json");
    fs::remove_file(&status).unwrap();
    fs::create_dir(&status).unwrap();
    operations::rollback(&fixture.root).expect_err("cut after the state commit");
    fs::remove_dir(&status).unwrap();
    assert_eq!(fixture.active(), good);
    let discarded = operations::discard_stale_boot_marker(&fixture.root).expect("next start");
    if fixture.root.join("boot-pending.json").exists() {
        let confirmed = operations::confirm(&fixture.root).map_err(|error| error.message);
        let back = operations::rollback_retryable(&fixture.root).map_err(|error| error.message);
        panic!(
            "retirado={discarded}: la buena abre en cada arranque, no se confirma ({confirmed:?}), se cierra y no hay a qué volver ({back:?})"
        );
    }
}

#[test]
fn revision4_un_marcador_roto_con_la_anterior_ocupada_es_ocupado() {
    let fixture = Fixture::new();
    let (old, _) = pending_pair(&fixture);
    fs::write(fixture.root.join("boot-pending.json"), "{").unwrap();
    let held = busy(&old.join("manifest.json"));
    let error = operations::discard_stale_boot_marker(&fixture.root).expect_err("busy");
    drop(held);
    assert_eq!(error.code, 2, "{error}");
}

#[test]
fn revision4_la_que_no_arranco_sin_vuelta_no_es_la_anterior_del_setup() {
    let fixture = Fixture::new();
    let (old, failed) = pending_pair(&fixture);
    fs::write(old.join("bin/vantare.exe"), b"damaged").unwrap();
    assert_eq!(
        operations::rollback(&fixture.root).expect("nothing to go back to"),
        operations::BootRecovery::RepairRequired
    );
    fixture
        .install(&fixture.package("1.0.2"), Mode::Auto, false, false)
        .expect("setup");
    let previous = previous_of(&fixture.root);
    // La 1.0.2 tampoco arranca.
    let recovery = operations::rollback(&fixture.root).expect("rollback");
    assert!(
        previous != Some(generation_name(&failed))
            && state_active(&fixture.root) != generation_name(&failed),
        "vuelve a la que no arrancó ({recovery:?})"
    );
}

#[test]
fn revision4_un_registro_ocupado_no_borra_cual_fallo() {
    let fixture = Fixture::new();
    let (good, failed) = failed_repair(&fixture);
    roll_back_to(&fixture, &good);
    fs::write(good.join("bin/vantare.exe"), b"damaged").unwrap();
    // El registro es ahora `install.json`: ocupado no cambia nada.
    let package = fixture.package("1.0.1");
    let held = busy(&fixture.root.join("install.json"));
    let error = fixture
        .install(&package, Mode::Auto, false, false)
        .expect_err("busy");
    drop(held);
    assert_eq!(error.code, 2, "{error}");
    assert_eq!(state_active(&fixture.root), generation_name(&good));
    fixture
        .install(&package, Mode::Auto, false, false)
        .expect("free again");
    assert_ne!(previous_of(&fixture.root), Some(generation_name(&failed)));
}

#[test]
fn revision4_el_feed_no_se_instala_sobre_una_por_confirmar_en_boot_next() {
    let fixture = Fixture::new();
    let (_, active) = used_for_weeks(&fixture);
    fs::write(active.join("bin/vantare.exe"), b"damaged").unwrap();
    cut_at(&fixture, &fixture.package("1.0.2"), "after-commit", true);
    let untried = state_active(&fixture.root);
    // El lanzador Go aplica lo pendiente antes de mirar los marcadores.
    let applied = fixture.feed(&fixture.package("1.0.3"));
    assert!(
        applied.is_err(),
        "la 1.0.2 nunca arrancó y es la anterior de la 1.0.3: {}",
        previous_of(&fixture.root) == Some(untried)
    );
}

/// Una instalación de un Rust publicado: sin registro, sin marcador, y su
/// `vantare.exe` solo lleva el icono (`build-support::embed_binary`).
#[test]
fn revision4_una_menor_no_entra_en_una_instalacion_anterior_al_registro() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.1"), Mode::Auto, false, false)
        .expect("install");
    let active = fixture.active();
    damage(&active, "manifest ausente");
    // El PE de estas pruebas es de Windows y sí lleva versión; el real, no.
    fs::write(active.join("bin/vantare.exe"), b"sin recurso de version").unwrap();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect_err("la 1.0.0 entra sobre la 1.0.1 y se queda con sus datos");
}

#[test]
fn revision4_un_state_ilegible_tiene_salida_con_el_mismo_setup() {
    let fixture = Fixture::new();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect("install");
    fs::write(fixture.root.join("state.json"), [0_u8; 300]).unwrap();
    fixture
        .install(&fixture.package("1.0.0"), Mode::Auto, false, false)
        .expect("salida");
}

/// La que no llegó a abrir era la única: desinstalar guarda sus datos, que son
/// los últimos, y un Setup posterior los recupera.
#[test]
fn uninstalling_after_a_failure_without_a_way_back_keeps_the_latest_data_for_setup() {
    let fixture = Fixture::new();
    let (old, failed) = pending_pair(&fixture);
    fs::write(old.join("bin/vantare.exe"), b"damaged").expect("no way back");
    fs::write(failed.join("data/last.bin"), LATEST).expect("latest");
    assert_eq!(
        operations::rollback(&fixture.root).expect("nothing to go back to"),
        operations::BootRecovery::RepairRequired
    );
    assert!(matches!(
        boot::boot(&fixture.root).expect("boot"),
        Boot::Repair(_)
    ));
    let status = disk::read_json(&fixture.root.join("update-status.json"), None).expect("status");
    let message = status["message"].as_str().expect("message");
    assert!(message.contains("Setup") && message.contains("tus datos están a salvo"));
    let cancel = AtomicBool::new(false);
    let mut control = Control {
        cancel: &cancel,
        progress: &mut |_| {},
        checkpoint: &mut |_| Ok(()),
        warning: &mut |_| {},
    };
    operations::uninstall(&fixture.root, "beta", &mut control, |_| Ok(())).expect("uninstall");
    let gone = ledger(&fixture.root);
    assert_eq!((gone.active, gone.fallback), (None, None));
    fixture
        .install(&fixture.package("1.0.2"), Mode::Auto, false, false)
        .expect("setup");
    assert_eq!(read(&fixture.data().join("last.bin")), LATEST);
}

/// La activa confirmada no abre: mirar no cambia nada y volver es cosa de quien
/// lo pide. Lo de ahora se queda en su sitio y se puede deshacer.
#[test]
fn going_back_by_choice_looks_first_and_keeps_both_data() {
    let fixture = Fixture::new();
    let (old, active) = used_for_weeks(&fixture);
    fs::remove_file(active.join("bin/vantare-core.exe")).expect("quarantine");
    assert!(matches!(
        boot::boot(&fixture.root).expect("boot"),
        Boot::Repair(_)
    ));
    let before = state_active(&fixture.root);
    let seen = boot::previous(&fixture.root, false).expect("look");
    let (version, date) = seen.clone().expect("there is one");
    assert_eq!(version, "1.0.0");
    assert!(date.contains(" de 20"), "{date}");
    assert_eq!(state_active(&fixture.root), before);
    assert_eq!(boot::previous(&fixture.root, true).expect("go"), seen);
    assert_eq!(state_active(&fixture.root), generation_name(&old));
    assert_eq!(previous_of(&fixture.root), Some(before));
    assert!(active.join("data/semanas.bin").exists());
    assert!(matches!(
        boot::boot(&fixture.root).expect("boot"),
        Boot::Start { trial: false, .. }
    ));
}

/// Quien vuelve sin haberlo pedido lee de cuándo son sus datos y dónde está lo
/// que hizo después.
#[test]
fn an_automatic_way_back_says_the_date_and_where_the_latest_data_are() {
    let fixture = Fixture::new();
    let (_, failed) = pending_pair(&fixture);
    operations::rollback(&fixture.root).expect("rollback");
    let status = disk::read_json(&fixture.root.join("update-status.json"), None).expect("status");
    let message = status["message"].as_str().expect("message");
    assert!(message.contains("con tus datos del "), "{message}");
    assert!(message.contains(&generation_name(&failed)), "{message}");
}

/// 1.0.0 y 1.0.1 confirmadas, cada una con lo suyo: (la 1.0.0, la 1.0.1).
fn two_used(fixture: &Fixture) -> (String, String) {
    let (first, next) = on_trial(fixture);
    let data = |id: &str| fixture.root.join("generations").join(id).join("data");
    fs::write(data(&first).join("vueltas.txt"), "de la 1.0.0").expect("data");
    boot::opened(&fixture.root, &next).expect("opened");
    fs::write(data(&next).join("vueltas.txt"), "de la 1.0.1").expect("data");
    fs::write(data(&next).join("solo-1.0.1.txt"), "semanas").expect("data");
    (first, next)
}
fn data_index_of(root: &Path, id: &str) -> Index {
    index(&root.join("generations").join(id).join("data"))
}

/// Quien vuelve y sigue usando la anterior lleva esos datos a la siguiente, y
/// ninguna de las dos carpetas pierde un byte.
#[test]
fn after_going_back_the_next_version_takes_the_data_in_use_and_both_folders_stay_whole() {
    for by_setup in [false, true] {
        let fixture = Fixture::new();
        let root = &fixture.root;
        let (first, next) = two_used(&fixture);
        let left = data_index_of(root, &next);
        boot::previous(root, true).expect("go").expect("a reserve");
        assert_eq!(state_active(root), first);
        fs::write(fixture.data().join("vueltas.txt"), "tras volver").expect("data");
        fs::write(fixture.data().join("nuevo.txt"), "de hoy").expect("data");
        let used = data_index_of(root, &first);
        let package = fixture.package("1.0.2");
        if by_setup {
            fixture.install(&package, Mode::Auto, false, false)
        } else {
            fixture.feed(&package)
        }
        .expect("1.0.2");
        let third = state_active(root);
        assert!(third != first && third != next);
        boot::opened(root, &third).expect("opened");
        assert_eq!(data_index_of(root, &third), used, "by_setup={by_setup}");
        assert_eq!(data_index_of(root, &first), used, "by_setup={by_setup}");
        assert_eq!(data_index_of(root, &next), left, "by_setup={by_setup}");
        assert_eq!(previous_of(root), Some(first));
    }
}

/// Un corte en cualquier escritura de esa vuelta: al reabrir manda una de las
/// dos, entera, y la siguiente versión sale de sus datos.
#[test]
fn going_back_cut_at_any_write_leaves_one_of_the_two_and_never_a_mix() {
    let mut cuts = 0;
    // Antes de `install.json`, justo después, y tras cada cosa que se asienta.
    for point in [
        "before",
        "",
        "state.json",
        "boot-pending.json",
        "retained-data.json",
        "launcher",
    ] {
        let fixture = Fixture::new();
        let root = &fixture.root;
        let (first, next) = two_used(&fixture);
        let (data_first, data_next) = (data_index_of(root, &first), data_index_of(root, &next));
        if point == "before" {
            // El temporal que deja un corte sin llegar a renombrar.
            fs::write(root.join(format!("install.{}.tmp", "c".repeat(32))), "{").expect("torn");
        } else {
            let event = Event::Back {
                reserve_usable: true,
            };
            let wanted = step(Some(&ledger(root)), &event).expect("back");
            let committed = engine::store::commit(root, wanted).expect("install.json");
            let mut reached = point.is_empty();
            if !reached {
                let cut = engine::store::settle(root, &committed, &mut |at| {
                    reached |= at == point;
                    disk::ensure(at != point, "cut")
                });
                assert_eq!(cut.is_err(), reached, "{point}");
            }
            if !reached {
                continue; // Esta vuelta no escribe ese archivo.
            }
        }
        cuts += 1;
        let Boot::Start { generation, trial } = boot::boot(root).expect("reopen") else {
            panic!("{point}: does not open");
        };
        let (active, other, data) = if point == "before" {
            (&next, &first, &data_next)
        } else {
            (&first, &next, &data_first)
        };
        assert_eq!((&generation, trial), (active, false), "{point}");
        let doc = ledger(root);
        assert_eq!(doc.active.as_ref(), Some(active), "{point}");
        assert_eq!(doc.fallback.as_ref(), Some(other), "{point}");
        assert_eq!(doc.data, Some(engine::ledger::data_of(active)), "{point}");
        assert_eq!(&state_active(root), active, "{point}");
        assert_eq!(previous_of(root).as_ref(), Some(other), "{point}");
        assert!(!root.join("boot-pending.json").exists(), "{point}");
        assert!(launcher_of(root, active), "{point}");
        assert_eq!(data_index_of(root, &first), data_first, "{point}");
        assert_eq!(data_index_of(root, &next), data_next, "{point}");
        fixture.feed(&fixture.package("1.0.2")).expect("1.0.2");
        assert_eq!(&data_index_of(root, &state_active(root)), data, "{point}");
    }
    assert!(cuts >= 5, "{cuts}");
}

/// La que se dejó no está rechazada y el feed la vuelve a ofrecer: entra a
/// prueba, y si tampoco abre queda fallida y se sigue con los datos de ahora.
#[test]
fn the_version_left_by_choice_can_come_again_only_on_trial() {
    let fixture = Fixture::new();
    let root = &fixture.root;
    let (first, next) = two_used(&fixture);
    let left = data_index_of(root, &next);
    boot::previous(root, true).expect("go").expect("a reserve");
    fs::write(fixture.data().join("vueltas.txt"), "tras volver").expect("data");
    let used = data_index_of(root, &first);
    let package = fixture.package("1.0.1");
    fixture.feed(&package).expect("offered again");
    let again = state_active(root);
    let doc = ledger(root);
    assert!(again != next && doc.trial() == Some(&again));
    assert_eq!(data_index_of(root, &again), used, "not the ones it left");
    spend_attempts(root, &again);
    assert_eq!(
        boot::boot(root).expect("way back"),
        Boot::Start {
            generation: first.clone(),
            trial: false
        }
    );
    assert_eq!(ledger(root).status(&again), Some(Status::Failed));
    assert_eq!(data_index_of(root, &first), used);
    assert_eq!(data_index_of(root, &next), left);
    fixture.feed(&package).expect_err("failed here: not again");
    assert_eq!(state_active(root), first);
}
