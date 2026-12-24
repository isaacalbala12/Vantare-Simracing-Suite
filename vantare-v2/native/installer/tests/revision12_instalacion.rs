//! Revisión 12 (#3049): cada prueba dice lo que debería pasar y falla mientras el
//! fallo exista. Solo motor y carpetas de QA: ni registro ni accesos.
#![cfg(windows)]
use serde_json::{Value, json};
use sha2::{Digest, Sha256};
use std::{
    fs,
    io::Write,
    os::windows::fs::OpenOptionsExt,
    path::{Path, PathBuf},
    sync::atomic::{AtomicBool, Ordering},
    time::{Duration, Instant},
};
use vantare_installer::{
    engine::{
        boot::{self, Boot},
        context::qa_path,
        operations::{self, Control},
        write_fs as disk,
    },
    model::Mode,
};

struct Box12 {
    path: PathBuf,
    root: PathBuf,
}
impl Drop for Box12 {
    fn drop(&mut self) {
        if !std::thread::panicking() {
            let _ = fs::remove_dir_all(&self.path);
        }
    }
}
struct Package {
    path: PathBuf,
    sha: String,
    version: String,
}
fn sha(bytes: &[u8]) -> String {
    format!("{:x}", Sha256::digest(bytes))
}

impl Box12 {
    fn new() -> Self {
        let parent = if std::env::var("CI").as_deref() == Ok("true") {
            PathBuf::from(std::env::var_os("RUNNER_TEMP").expect("raíz de CI"))
        } else {
            PathBuf::from("D:/VantareServer/qa/isa-3049-revision12")
        };
        let path = parent.join("rust").join(disk::id().expect("id"));
        qa_path(&path).expect("guard QA");
        fs::create_dir_all(&path).expect("carpeta");
        Self {
            root: path.join("Vantare"),
            path,
        }
    }
    fn package(&self, version: &str) -> Package {
        self.package_with(version, 0)
    }
    /// `more` recursos de más, para que extraer dure algo.
    fn package_with(&self, version: &str, more: usize) -> Package {
        let system = PathBuf::from(std::env::var_os("WINDIR").expect("WINDIR"));
        let mut exe = fs::read(system.join("System32/where.exe")).expect("PE x64");
        exe.extend_from_slice(version.as_bytes());
        let mut entries: Vec<(String, Vec<u8>)> = Vec::new();
        for name in ["vantare", "vantare-core", "vantare-hub", "vantare-motor"] {
            entries.push((format!("bin/{name}.exe"), exe.clone()));
            entries.push((
                format!("bin/{name}.exe.sha256"),
                format!("{}  {name}.exe\n", sha(&exe)).into_bytes(),
            ));
        }
        for index in 0..more {
            entries.push((format!("hub-ui/recurso-{index}.bin"), vec![7; 4096]));
        }
        let files: Vec<_> = entries
            .iter()
            .map(|(name, bytes)| json!({"path":name,"size":bytes.len(),"sha256":sha(bytes)}))
            .collect();
        let manifest = json!({"schema":1,"product":"vantare-native","candidate":true,
            "architecture":"windows-x64","data_schema":"opaque-v1","source_sha":"0".repeat(40),
            "source_dirty":false,"build_profile":"Debug","version":version,"channel":"beta",
            "engine":2,"files":files});
        entries.push((
            "manifest.json".into(),
            serde_json::to_vec(&manifest).expect("manifiesto"),
        ));
        let path = self.path.join(format!("{version}.zip"));
        let mut writer = zip::ZipWriter::new(fs::File::create(&path).expect("zip"));
        let stored = zip::write::SimpleFileOptions::default()
            .compression_method(zip::CompressionMethod::Stored);
        for (name, bytes) in entries {
            writer.start_file(name, stored).expect("miembro");
            writer.write_all(&bytes).expect("bytes");
        }
        writer.finish().expect("fin del zip");
        Package {
            sha: sha(&fs::read(&path).expect("zip")),
            path,
            version: version.into(),
        }
    }
    /// El Setup, sin proyección en Windows. `cut`: se mata el proceso ahí.
    fn setup_at(&self, package: &Package, cut: Option<&str>) -> disk::Result<()> {
        let cancel = AtomicBool::new(false);
        let mut control = Control {
            cancel: &cancel,
            progress: &mut |_| {},
            checkpoint: &mut |point: &str| {
                // El pánico salta toda restauración: es lo que deja un corte.
                assert!(cut != Some(point), "corte en {point}");
                Ok(())
            },
            warning: &mut |note| eprintln!("{note}"),
        };
        operations::install(
            &self.root,
            &operations::Package {
                archive: &package.path,
                sha256: &package.sha,
                version: &package.version,
                channel: "beta",
            },
            Mode::Auto,
            &mut control,
            |_, _, _| Ok(()),
            || Ok(()),
        )
    }
    fn setup(&self, version: &str) -> disk::Result<()> {
        self.setup_at(&self.package(version), None)
    }
    fn document(&self) -> Value {
        serde_json::from_slice(&fs::read(self.root.join("install.json")).expect("install.json"))
            .expect("JSON")
    }
    fn active(&self) -> String {
        self.document()["active"]
            .as_str()
            .expect("activa")
            .to_owned()
    }
    fn generation(&self, id: &str) -> PathBuf {
        self.root.join("generations").join(id)
    }
    fn version(&self) -> String {
        let document = self.document();
        document["generations"][self.active()]["version"]
            .as_str()
            .expect("versión")
            .to_owned()
    }
    /// Lo que el usuario ve en su versión activa.
    fn laps(&self) -> String {
        fs::read_to_string(self.generation(&self.active()).join("data/vueltas.txt"))
            .unwrap_or_else(|error| format!("nada ({error})"))
    }
    fn drive(&self, laps: &str) {
        fs::write(
            self.generation(&self.active()).join("data/vueltas.txt"),
            laps,
        )
        .expect("datos");
    }
    /// 1.0.1 usada y después 1.0.2 confirmada y usada más tiempo.
    fn months_of_use(&self) {
        self.setup("1.0.1").expect("1.0.1");
        self.drive("octubre");
        self.setup("1.0.2").expect("1.0.2");
        boot::opened(&self.root, &self.active()).expect("abre");
        self.drive("octubre y diciembre");
    }
}

/// El antivirus se lleva un ejecutable de la activa, la persona pasa el Setup y a
/// la nueva le vuelve a pasar: la vuelta atrás salta a una versión que no usaba
/// desde octubre, con los datos de octubre, y nadie se lo dice.
#[test]
fn revision12_reparar_una_danada_que_no_abre_no_vuelve_a_datos_de_hace_meses() {
    let pc = Box12::new();
    pc.months_of_use();
    fs::remove_file(pc.generation(&pc.active()).join("bin/vantare-core.exe")).expect("cuarentena");
    pc.setup("1.0.2").expect("reparar");
    assert_eq!(pc.laps(), "octubre y diciembre", "la nueva los hereda");
    let id = pc.active();
    for _ in 0..3 {
        boot::started(&pc.root, &id).expect("arranque sin abrir");
    }
    boot::boot(&pc.root).expect("vuelta atrás");
    assert_eq!(
        pc.laps(),
        "octubre y diciembre",
        "vuelve a la {} con datos viejos",
        pc.version()
    );
}

/// `state.json` es una copia: con `install.json` sano, que no se lea no puede
/// dejar a nadie sin Vantare.
#[test]
fn revision12_la_copia_state_ilegible_no_impide_abrir() {
    let pc = Box12::new();
    pc.months_of_use();
    fs::write(pc.root.join("state.json"), [0_u8; 300]).expect("ceros");
    let answer = boot::boot(&pc.root).expect("boot");
    assert!(matches!(answer, Boot::Start { .. }), "{answer:?}");
}

/// Y si pide el Setup, el Setup tiene que poder: con más de una versión usada hay
/// varias copias de datos, y `install.json` dice cuál es la buena.
#[test]
fn revision12_con_state_ilegible_y_meses_de_uso_el_setup_es_una_salida() {
    let mut failures = Vec::new();
    for (case, opened_first) in [("ceros", false), ("ceros", true), ("ausente", true)] {
        let pc = Box12::new();
        pc.months_of_use();
        let state = pc.root.join("state.json");
        if case == "ceros" {
            fs::write(&state, [0_u8; 300]).expect("ceros");
        } else {
            fs::remove_file(&state).expect("ausente");
        }
        if opened_first {
            let _ = boot::boot(&pc.root);
        }
        match pc.setup("1.0.2") {
            Ok(()) if pc.laps() == "octubre y diciembre" => {}
            Ok(()) => failures.push(format!("{case}: datos «{}»", pc.laps())),
            Err(error) => failures.push(format!(
                "{case}, abierta antes {opened_first}: código {}, {error}",
                error.code
            )),
        }
    }
    assert!(failures.is_empty(), "{failures:#?}");
}

/// Corte en la primera instalación con la carpeta ya puesta: volver a pasar el
/// Setup tiene que instalar, no hablar de unos datos perdidos.
#[test]
fn revision12_una_primera_instalacion_cortada_se_repite_sin_error() {
    let mut failures = Vec::new();
    for point in ["staged", "before-commit"] {
        let pc = Box12::new();
        let package = pc.package("1.0.1");
        std::panic::catch_unwind(std::panic::AssertUnwindSafe(|| {
            let _ = pc.setup_at(&package, Some(point));
        }))
        .expect_err("cortada");
        if let Err(error) = pc.setup_at(&package, None) {
            let again = pc.setup_at(&package, None).is_ok();
            failures.push(format!("{point}: {error}; la siguiente entra: {again}"));
        }
    }
    assert!(failures.is_empty(), "{failures:#?}");
}

/// Un `install.json` de una versión futura: el Setup de hoy, más antiguo, o entra
/// y Vantare abre, o se niega. No puede decir que ha instalado y dejarlo muerto.
#[test]
fn revision12_un_setup_sobre_un_formato_futuro_no_deja_vantare_sin_abrir() {
    let pc = Box12::new();
    pc.setup("1.0.5").expect("1.0.5");
    let mut document = pc.document();
    document["schema"] = 2.into();
    fs::write(pc.root.join("install.json"), document.to_string()).expect("futuro");
    let older = pc.setup("1.0.4");
    let answer = boot::boot(&pc.root);
    assert!(
        older.is_err() || answer.is_ok(),
        "el Setup 1.0.4 entra sobre la 1.0.5 y dice que bien; abrir: {answer:?}"
    );
}

/// Un antivirus mira un archivo recién extraído durante un segundo, compartiéndolo
/// todo. El motor espera 2,5 s a cualquier otro archivo; a la carpeta, nada.
#[test]
fn revision12_un_antivirus_mirando_lo_recien_extraido_no_tumba_el_setup() {
    let pc = Box12::new();
    pc.setup("1.0.1").expect("1.0.1");
    let package = pc.package_with("1.0.2", 400);
    let staging = pc.root.join("staging");
    let stop = AtomicBool::new(false);
    let result = std::thread::scope(|scope| {
        let watcher = scope.spawn(|| scan(&staging, &stop));
        let result = pc.setup_at(&package, None);
        stop.store(true, Ordering::Release);
        assert!(watcher.join().expect("antivirus"), "no llegó a mirar nada");
        result
    });
    if let Err(error) = result {
        panic!("código {}: {error}", error.code);
    }
}
/// Abre el primer ejecutable que aparece y lo suelta un segundo después de lo último.
fn scan(staging: &Path, stop: &AtomicBool) -> bool {
    let limit = Instant::now() + Duration::from_secs(60);
    while !stop.load(Ordering::Acquire) && Instant::now() < limit {
        let folders = fs::read_dir(staging).into_iter().flatten().flatten();
        for folder in folders {
            let exe = folder.path().join("bin/vantare.exe");
            if let Ok(file) = fs::OpenOptions::new().read(true).share_mode(7).open(exe) {
                // Un segundo contado desde que está todo extraído.
                let last = folder.path().join("hub-ui/recurso-399.bin");
                while !last.exists() && Instant::now() < limit {
                    std::thread::sleep(Duration::from_millis(1));
                }
                std::thread::sleep(Duration::from_secs(1));
                drop(file);
                return true;
            }
        }
        std::thread::sleep(Duration::from_millis(1));
    }
    false
}

/// Setup nuevo sobre una beta Rust, apagado justo entre `install.json` y
/// `state.json`. El lanzador Rust sigue abriendo la de siempre; semanas después,
/// el Setup otra vez.
#[test]
fn revision12_un_corte_entre_install_y_state_no_pierde_lo_hecho_despues() {
    let pc = Box12::new();
    pc.setup("1.0.1").expect("beta");
    pc.drive("octubre");
    let state = fs::read(pc.root.join("state.json")).expect("state");
    let old = pc.active();
    pc.setup("1.0.2").expect("Setup");
    // Lo que hay en el disco tras el primer renombrado y antes del segundo.
    let mut document = pc.document();
    document["copies"]["before"] =
        json!({"stateSha256": sha(&state), "markerSha256": null, "retainedSha256": null});
    fs::write(pc.root.join("install.json"), document.to_string()).expect("install.json");
    fs::write(pc.root.join("state.json"), &state).expect("state.json");
    fs::remove_file(pc.root.join("boot-pending.json")).expect("sin marcador");
    fs::write(
        pc.generation(&old).join("data/vueltas.txt"),
        "octubre y diciembre",
    )
    .expect("semanas de uso con el lanzador Rust");
    pc.setup("1.0.2").expect("Setup otra vez");
    assert_eq!(pc.laps(), "octubre y diciembre");
}

/// La activa sin su `vantare.exe` (cuarentena) no se puede arrancar: hay que
/// decirlo. El lanzador publicado ofrecía reparar.
#[test]
fn revision12_boot_no_manda_arrancar_un_ejecutable_que_no_esta() {
    let pc = Box12::new();
    pc.months_of_use();
    fs::remove_file(pc.generation(&pc.active()).join("bin/vantare.exe")).expect("cuarentena");
    let answer = boot::boot(&pc.root).expect("boot");
    assert!(matches!(answer, Boot::Repair(_)), "{answer:?}");
}

/// Antes de instalar, el Setup con ventana lee lo que hay (`probe`). Con
/// `state.json` ilegible se para ahí: el arreglo de `install` no se alcanza.
#[test]
fn revision12_el_setup_con_ventana_llega_a_instalar_con_state_ilegible() {
    use vantare_installer::{
        args::Args, engine::Operation, engine::Request, engine::context::Context,
    };
    let pc = Box12::new();
    pc.setup("1.0.1").expect("1.0.1");
    fs::write(pc.root.join("state.json"), [0_u8; 300]).expect("ceros");
    let context = Context::isolated(
        pc.path.join("LocalAppData"),
        format!(
            "Software\\VantareInstallerMatrix\\{}",
            disk::id().expect("id")
        ),
        pc.path.join("shell"),
    )
    .and_then(|context| context.for_channel("beta"))
    .expect("contexto aislado");
    let request = Request::new(
        &Args {
            root: Some(pc.root.clone()),
            ..Args::default()
        },
        Operation::Probe,
    );
    if let Err(error) = context.probe(&request) {
        panic!("la primera pantalla del Setup es un error: {error}");
    }
}
