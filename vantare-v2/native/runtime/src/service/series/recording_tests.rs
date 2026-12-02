use super::*;
use crate::flows::{
    MAX_ANALYZED_LAPS, MAX_CHUNK_SAMPLES, MAX_STORAGE_PAGE_CHUNKS, SeriesReader, SeriesWorker,
};
use serde_json::Value;
use std::fs;
use std::io::{BufRead, BufReader, Write};
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::{Duration, Instant, SystemTime};
use vantare_domain::{AdapterError, Observation};

pub(super) struct Directory(pub(super) PathBuf);
impl Directory {
    pub(super) fn new() -> Self {
        let path = std::env::temp_dir().join(format!(
            "series-real-quota-{}-{}",
            std::process::id(),
            std::time::SystemTime::now()
                .duration_since(std::time::UNIX_EPOCH)
                .expect("fixture de grabación")
                .as_nanos()
        ));
        fs::create_dir_all(&path).expect("fixture de grabación");
        Self(path)
    }
    pub(super) fn state(&self) -> Value {
        serde_json::from_slice(
            &fs::read(self.0.join("recording-status.json")).expect("fixture de grabación"),
        )
        .expect("fixture de grabación")
    }
}
impl Drop for Directory {
    fn drop(&mut self) {
        fs::remove_dir_all(&self.0).expect("fixture de grabación");
    }
}
pub(super) fn helper() -> PathBuf {
    let exe = std::env::current_exe().expect("fixture de grabación");
    let path = exe
        .parent()
        .expect("fixture de grabación")
        .parent()
        .expect("fixture de grabación")
        .join("vantare-storage.exe");
    assert!(
        path.is_file(),
        "el gate debe preparar storage: {}",
        path.display()
    );
    path
}
fn ready(path: &Path) {
    // Abrir read-only confirma ready/COMMIT y el cierre del writer anterior.
    let _reader = SeriesReader::open(&helper(), path).expect("fixture de grabación");
}
pub(super) fn wait_for(condition: impl FnMut() -> bool) {
    wait_within(Duration::from_secs(10), condition);
}

fn wait_within(timeout: Duration, mut condition: impl FnMut() -> bool) {
    let deadline = Instant::now() + timeout;
    while !condition() {
        assert!(Instant::now() < deadline, "transición no observada");
        std::thread::sleep(Duration::from_millis(2)); // Solo espera una transición real del proceso.
    }
}

#[test]
fn real_read_only_and_writer_handles_are_skipped_by_prune() {
    use std::os::windows::process::CommandExt;
    let dir = Directory::new();
    let path = dir.0.join("series-90-1.duckdb");
    let mut child = Command::new(helper())
        .arg(&path)
        .arg("--create")
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .creation_flags(0x0800_0000)
        .spawn()
        .unwrap();
    let mut output = BufReader::new(child.stdout.take().unwrap());
    let mut line = String::new();
    output.read_line(&mut line).unwrap();
    assert_eq!(serde_json::from_str::<Value>(&line).unwrap()[0], "ready");
    let report = prune::prune(&dir.0, SystemTime::now(), 1, prune::MAX_BYTES).unwrap();
    assert!(path.exists());
    assert_eq!(report.items[0].result, "omitida en uso");
    child
        .stdin
        .as_mut()
        .unwrap()
        .write_all(b"[\"stop\"]\n")
        .unwrap();
    assert!(child.wait().unwrap().success());
    ready(&path);
    let reader = SeriesReader::open(&helper(), &path).unwrap();
    let report = prune::prune(&dir.0, SystemTime::now(), 1, prune::MAX_BYTES).unwrap();
    assert!(path.exists());
    assert_eq!(report.items[0].result, "omitida en uso");
    drop(reader);
    let report = prune::prune(&dir.0, SystemTime::now(), 1, prune::MAX_BYTES).unwrap();
    assert!(!path.exists());
    assert_eq!(report.items[0].result, "borrada");
}

#[test]
fn start_and_finish_persist_status_with_real_helper() {
    let dir = Directory::new();
    let mut core = Core::new(42);
    let recording = SeriesRecording::start(&mut core, Some(&dir.0), 42, || Ok(helper()));
    let state = dir.state();
    assert_eq!(state["state"], "recording");
    assert_eq!(state["counts"]["recordings"], 0);
    let name = state["file"].as_str().unwrap();
    assert!(name.starts_with("series-42-"));
    wait_for(|| dir.0.join(name).exists());
    // finish espera ready por la ruta normal del worker; no hay espera en adquisición.
    recording.finish(&mut core);
    let state = dir.state();
    assert_eq!(state["state"], "stopped");
    assert!(state["cause"].is_null());
    assert_eq!(state["durableWatermark"], "0");
    assert_eq!(state["attempted"], "0");
    ready(&dir.0.join(name));
}

#[test]
fn the_confirmed_status_is_published_before_waiting_for_storage_to_exit() {
    // Revisión de #2876: si el cierre de la app matase al Core mientras storage
    // cierra la base, el estado ya diría lo confirmado, sin causa.
    let dir = Directory::new();
    let mut core = Core::new(46);
    let recording = SeriesRecording::start(&mut core, Some(&dir.0), 46, || Ok(helper()));
    let name = dir.state()["file"].as_str().unwrap().to_owned();
    wait_for(|| dir.0.join(&name).exists());
    let seen = std::cell::RefCell::new(None);
    recording.finish_with(&mut core, |worker, attempted, publish| {
        worker.close(attempted, SERIES_CLOSE_LIMITS, |state| {
            publish(state);
            // Lo que leería el anfitrión si ahora terminaran al Core.
            *seen.borrow_mut() = Some(dir.state());
        })
    });
    let state = seen.into_inner().expect("finished confirmado");
    assert_eq!(state["state"], "stopped");
    assert!(state["cause"].is_null());
    assert_eq!(state["durableWatermark"], "0");
    assert_eq!(state["file"], name.as_str());
    ready(&dir.0.join(name));
}

#[test]
fn existing_recording_name_is_preserved_and_status_names_the_new_database() {
    let dir = Directory::new();
    let original = dir
        .0
        .join(format!("series-44-{}.duckdb", std::process::id()));
    fs::write(&original, b"grabacion anterior").unwrap();
    let mut core = Core::new(44);
    let recording = SeriesRecording::start(&mut core, Some(&dir.0), 44, || Ok(helper()));
    let path = dir.0.join(dir.state()["file"].as_str().unwrap());
    assert_ne!(path, original);
    wait_for(|| path.exists());
    recording.finish(&mut core);
    assert_eq!(dir.state()["state"], "stopped");
    assert_eq!(fs::read(original).unwrap(), b"grabacion anterior");
    ready(&path);
}

#[test]
fn a_normal_start_publishes_the_previous_writer_failure() {
    let dir = Directory::new();
    fs::write(
        dir.0.join("recording-status.json"),
        serde_json::to_vec(&serde_json::json!({
            "schema": "vantare.recording-status.v1",
            "state": "stopped",
            "cause": "writer caído",
            "startedAtMs": 41
        }))
        .unwrap(),
    )
    .unwrap();

    let mut core = Core::new(44);
    let recording = SeriesRecording::start(&mut core, Some(&dir.0), 44, || Ok(helper()));
    let state = dir.state();
    assert_eq!(state["state"], "recording");
    assert_eq!(state["startedAtMs"], 44);
    assert_eq!(
        state["previous"],
        serde_json::json!({"startedAtMs": 41, "cause": "writerDown"})
    );
    recording.finish(&mut core);
    assert_eq!(dir.state()["state"], "stopped");
    assert_eq!(dir.state()["previous"], state["previous"]);
}

#[test]
fn idle_storage_is_relaunched_and_finishes_on_the_same_database() {
    let dir = Directory::new();
    let mut core = Core::new(43);
    let mut recording = SeriesRecording::start(&mut core, Some(&dir.0), 43, || Ok(helper()));
    let path = dir.0.join(dir.state()["file"].as_str().unwrap());
    let worker = recording.worker.as_ref().unwrap();
    wait_for(|| worker.responses() >= 1);
    let started = Instant::now();
    worker.kill_for_test();
    wait_for(|| worker.relaunches() == 1 && !worker.down());
    let recovered = started.elapsed();
    assert_eq!(worker.database.load_full().as_ref(), &path);
    assert!(!worker.failed());
    assert!(worker.responses() >= 2);
    assert_eq!(worker.watermark(), 0);
    // El Core mira cuando storage ya ha vuelto sin perder ningún bloque.
    recording.check(&core);
    recording.pending_status.take().unwrap().join();
    assert_eq!(dir.state()["state"], "recording");
    assert!(dir.state()["cause"].is_null());
    let closing = Instant::now();
    recording.finish(&mut core);
    let closed = closing.elapsed();
    eprintln!("E1 storage real: relanzamiento {recovered:?}, cierre {closed:?}");
    assert!(closed < SERIES_CLOSE_LIMITS.cap);
    assert_eq!(dir.state()["state"], "stopped");
    assert!(dir.state()["cause"].is_null());
    assert!(
        SeriesReader::open(&helper(), &path)
            .unwrap()
            .state()
            .finished
    );
}

/// `blocks` × 64 fotos, en vueltas de 128. Devuelve los bloques emitidos.
fn acquire(core: &mut Core, photos: &mut u32, blocks: usize) -> u64 {
    for _ in 0..blocks * MAX_CHUNK_SAMPLES {
        *photos += 1;
        let photo = crate::flows::series_photo(*photos, *photos / 128);
        core.observe(photo).expect("foto de prueba");
    }
    let status = core.series().publication_status().expect("grabando");
    assert_eq!(status.dropped, 0, "la cola cubre cada corte");
    status.attempted
}

fn worker(recording: &SeriesRecording) -> &SeriesWorker {
    recording.worker.as_ref().expect("grabación arrancada")
}

/// La base contiene cada foto una sola vez y en orden, y está terminada.
fn assert_complete(path: &Path, blocks: u64, photos: u32) {
    let mut reader = SeriesReader::open(&helper(), path).expect("base legible");
    let stored = reader.state();
    assert!(stored.finished);
    assert_eq!((stored.watermark, stored.attempted), (blocks, blocks));
    let (mut index, mut samples) = (0, Vec::new());
    while index < stored.watermark {
        let page = reader.page(index, MAX_STORAGE_PAGE_CHUNKS).expect("página");
        assert!(!page.is_empty(), "falta el prefijo desde {index}");
        for chunk in page {
            index += 1;
            assert_eq!((chunk.index, chunk.lost_before), (index, 0));
            samples.extend(chunk.block.samples.iter().map(|sample| sample.sequence));
        }
    }
    // Ni huecos ni duplicados.
    assert_eq!(samples, (1..=u64::from(photos)).collect::<Vec<_>>());
    reader
        .analyze(MAX_ANALYZED_LAPS)
        .expect("histórico coherente");
}

/// E1b (#2916): storage real muerto tres veces con bloques sin confirmar.
#[test]
fn storage_killed_with_pending_blocks_leaves_one_complete_recording() {
    let dir = Directory::new();
    let budget = Duration::from_secs(60);
    let mut core = Core::new(49);
    let mut photos = 0;
    let mut recording = SeriesRecording::start(&mut core, Some(&dir.0), 49, || Ok(helper()));
    let path = dir.0.join(dir.state()["file"].as_str().expect("archivo"));
    let sent = acquire(&mut core, &mut photos, 4);
    wait_within(budget, || worker(&recording).watermark() == sent);

    // 1. Muere parado y le llegan bloques; 2. muere en mitad de una tanda.
    for (relaunch, before, after) in [(1, 0, 12), (2, 8, 8)] {
        acquire(&mut core, &mut photos, before);
        let confirmed = worker(&recording).watermark();
        worker(&recording).kill_for_test();
        let sent = acquire(&mut core, &mut photos, after);
        assert!(confirmed < sent, "sin pendientes");
        wait_within(budget, || {
            worker(&recording).relaunches() == relaunch && worker(&recording).watermark() == sent
        });
        recording.check(&core);
        assert!(recording.before_loss.is_none());
        assert_eq!(dir.state()["state"], "recording");
        assert!(dir.state()["cause"].is_null());
    }

    // 3. Muere con bloques pendientes y se cierra sin esperar a nada.
    let confirmed = worker(&recording).watermark();
    worker(&recording).kill_for_test();
    let pending = acquire(&mut core, &mut photos, 8);
    assert!(confirmed < pending);
    // E1b verifica el contenido en disco. El reloj inyectado comprueba los
    // límites de producto por separado, sin depender de la carga del servidor.
    recording.finish_with(&mut core, |worker, attempted, publish| {
        worker.close(attempted, CloseLimits::fixed(budget), publish)
    });

    // El cierre publica además el resto de la vuelta abierta.
    let blocks = acquire(&mut core, &mut photos, 0);
    let state = dir.state();
    assert_eq!(state["state"], "stopped");
    assert!(state["cause"].is_null(), "{state}");
    assert_eq!(state["attempted"], blocks.to_string());
    assert_eq!(state["durableWatermark"], blocks.to_string());
    assert_complete(&path, blocks, photos);
    eprintln!("E1b storage real: 3 caídas, {blocks} bloques y {photos} muestras completos");
}

/// Lo que Análisis leería: `["summaries", …, perdidos, motivo]`.
fn summaries(path: &Path) -> Value {
    use std::os::windows::process::CommandExt;
    let mut child = Command::new(helper())
        .arg(path)
        .arg("--read-only")
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .creation_flags(0x0800_0000)
        .spawn()
        .expect("lector real");
    // Una consulta y fin de entrada: se espera al helper, sin esperas a ciegas.
    writeln!(child.stdin.take().expect("stdin"), "[\"summaries\"]").expect("consulta");
    let output = child.wait_with_output().expect("salida");
    assert!(output.status.success());
    let text = String::from_utf8(output.stdout).expect("UTF-8");
    serde_json::from_str(text.lines().nth(1).expect("resúmenes")).expect("JSON")
}

/// #2916: la grabación del producto anota que lo perdido fue por storage caído,
/// y lo conserva tras relanzarlo y cerrar.
#[test]
fn blocks_lost_while_storage_is_down_are_stored_as_writer_down() {
    let dir = Directory::new();
    let mut core = Core::new(50);
    let mut photos = 0;
    let mut recording = SeriesRecording::start(&mut core, Some(&dir.0), 50, || Ok(helper()));
    let path = dir.0.join(dir.state()["file"].as_str().expect("archivo"));
    let sent = acquire(&mut core, &mut photos, 4);
    wait_for(|| worker(&recording).watermark() == sent);
    worker(&recording).kill_for_test();
    // Solo se descarta cuando el pump ya sabe que storage ha caído.
    wait_for(|| worker(&recording).down());
    // Más bloques que la cola, antes de que acabe la primera espera (250 ms).
    for _ in 0..=SERIES_QUEUE {
        photos += 1;
        core.observe(crate::flows::series_photo(photos, 0))
            .expect("foto de prueba");
        core.series_mut().flush();
    }
    assert!(
        core.series()
            .publication_status()
            .expect("grabando")
            .dropped
            > 0
    );
    recording.check(&core);
    recording.pending_status.take().unwrap().join();
    let live = dir.state();
    assert_eq!(live["state"], "degraded");
    assert!(live["cause"].is_null(), "{live}");

    recording.finish(&mut core);
    let state = dir.state();
    assert_eq!(state["state"], "stopped");
    assert!(state["cause"].is_null(), "{state}");
    assert_ne!(state["attempted"], state["durableWatermark"]);
    assert_eq!(summaries(&path)[5], "writerDown");
}

/// Copia del helper junto al real (mismas DLL) que el test puede retirar.
struct DisposableHelper(PathBuf);
impl DisposableHelper {
    fn new(tag: &str) -> Self {
        let source = helper();
        let name = format!("vantare-storage-{tag}-{}.exe", std::process::id());
        let path = source.with_file_name(name);
        fs::copy(source, &path).expect("copiar helper");
        Self(path)
    }
    fn retired(&self) -> PathBuf {
        self.0.with_extension("gone")
    }
}
impl Drop for DisposableHelper {
    fn drop(&mut self) {
        for path in [self.0.clone(), self.retired()] {
            if let Err(error) = fs::remove_file(&path)
                && error.kind() != std::io::ErrorKind::NotFound
            {
                eprintln!("limpiar copia del helper: {error}");
            }
        }
    }
}

#[test]
fn an_idle_core_publishes_a_dead_writer_without_any_new_snapshot() {
    /// Sin juego: nunca observa nada; mira lo que leería el anfitrión.
    struct NoGame<'a> {
        status: PathBuf,
        stop: &'a AtomicBool,
        deadline: Instant,
        published: bool,
    }
    impl Adapter for NoGame<'_> {
        fn poll(&mut self, _: Duration) -> Result<Option<Observation>, AdapterError> {
            self.published = fs::read(&self.status)
                .ok()
                .and_then(|bytes| serde_json::from_slice::<Value>(&bytes).ok())
                .is_some_and(|state| {
                    state["state"] == "degraded" && state["cause"] == "writer caído"
                });
            // El plazo solo corta el caso roto: nadie publica y el bucle seguiría.
            if self.published || Instant::now() >= self.deadline {
                self.stop.store(true, Ordering::Relaxed);
            }
            Ok(None)
        }
    }

    let dir = Directory::new();
    let copy = DisposableHelper::new("idle");
    let mut core = Core::new(48);
    let recording = SeriesRecording::start(&mut core, Some(&dir.0), 48, || Ok(copy.0.clone()));
    let worker = recording.worker.as_ref().expect("grabación arrancada");
    wait_for(|| worker.responses() >= 1);
    // Sin ejecutable no hay relanzamiento posible: el fallo es definitivo.
    fs::rename(&copy.0, copy.retired()).expect("retirar helper");
    worker.kill_for_test();
    let stop = AtomicBool::new(false);
    let mut no_game = NoGame {
        status: dir.0.join("recording-status.json"),
        stop: &stop,
        deadline: Instant::now() + Duration::from_secs(30),
        published: false,
    };
    let mut snapshots = 0;
    drive_core_recorded(
        &mut core,
        &mut no_game,
        1.0,
        &stop,
        None,
        recording,
        |_, _| {
            snapshots += 1;
            Ok(())
        },
    )
    .expect("bucle del núcleo");
    assert_eq!(snapshots, 0, "sin juego no hay fotos nuevas");
    assert!(no_game.published, "la caída no se publicó en reposo");
    assert_eq!(dir.state()["state"], "stopped");
    assert_eq!(dir.state()["cause"], "writer caído");
}

/// #2932/#2953: con los intentos agotados, el bucle del Core entrega el aviso
/// de la grabación real, con su época, con cada foto.
fn assert_notice_in_every_photo(
    core: &mut Core,
    mut recording: SeriesRecording,
    expected: RecordingEvent,
) {
    struct Photos;
    impl Adapter for Photos {
        fn poll(&mut self, _: Duration) -> Result<Option<Observation>, AdapterError> {
            Ok(Some(Observation::default()))
        }
    }
    wait_for(|| worker(&recording).failed());
    recording.check_storage(core);
    assert_eq!(recording.recording_event(), Some(expected));

    let stop = AtomicBool::new(false);
    let mut sent = Vec::new();
    drive_core_recorded(
        core,
        &mut Photos,
        1.0,
        &stop,
        None,
        recording,
        |_, event| {
            sent.push(event);
            if sent.len() == 3 {
                stop.store(true, Ordering::Relaxed);
            }
            Ok(())
        },
    )
    .expect("bucle del núcleo");
    assert_eq!(sent, [Some(expected); 3]);
}

/// Mata storage sin dejarle volver, con o sin un bloque ya guardado.
fn storage_lost_for_good(tag: &str, epoch: u64, save_a_block: bool, state: RecordingEventState) {
    let dir = Directory::new();
    let copy = DisposableHelper::new(tag);
    let mut core = Core::new(epoch);
    let mut recording =
        SeriesRecording::start(&mut core, Some(&dir.0), epoch, || Ok(copy.0.clone()));
    wait_for(|| worker(&recording).responses() >= 1);
    recording.check_storage(&core);
    assert_eq!(recording.recording_event(), None);
    if save_a_block {
        let sent = acquire(&mut core, &mut 0, 1);
        wait_for(|| worker(&recording).watermark() == sent);
    }

    worker(&recording).kill_for_test();
    wait_for(|| worker(&recording).relaunches() == 1 && !worker(&recording).down());
    // Se recuperó en reposo sin descartar ningún bloque.
    recording.check_storage(&core);
    assert_eq!(recording.recording_event(), None);

    // Sin ejecutable no hay relanzamiento posible: se agotan los intentos.
    fs::rename(&copy.0, copy.retired()).expect("retirar helper");
    worker(&recording).kill_for_test();
    let expected = RecordingEvent {
        started_at_ms: epoch,
        state,
    };
    assert_notice_in_every_photo(&mut core, recording, expected);
}

#[test]
fn storage_lost_before_saving_anything_says_nothing_is_recorded_in_every_photo() {
    storage_lost_for_good("notice-empty", 52, false, RecordingEventState::NotStarted);
}

#[test]
fn storage_lost_after_saving_a_block_says_the_recording_stopped_in_every_photo() {
    storage_lost_for_good("notice-saved", 53, true, RecordingEventState::Stopped);
}

/// #2953: storage se lanza y nunca llega a crear la base.
#[test]
fn storage_that_never_creates_the_database_says_nothing_is_recorded() {
    let dir = Directory::new();
    // Un programa del sistema que no entiende los argumentos y sale sin responder.
    let silent = PathBuf::from(std::env::var_os("SystemRoot").expect("Windows"))
        .join("System32")
        .join("whoami.exe");
    let mut core = Core::new(54);
    let recording = SeriesRecording::start(&mut core, Some(&dir.0), 54, || Ok(silent));
    let expected = RecordingEvent {
        started_at_ms: 54,
        state: RecordingEventState::NotStarted,
    };
    assert_notice_in_every_photo(&mut core, recording, expected);
}

/// Envoltorio del helper real: anota el modo de cada lanzamiento y ejecuta
/// `failure` en los `failures` primeros, como un bloqueo pasajero al arrancar.
struct FlakyHelper(PathBuf);
impl FlakyHelper {
    fn new(directory: &Path, failures: u32, failure: &str) -> Self {
        let script = directory.join("storage.cmd");
        let real = format!("\"{}\"", helper().display());
        let failure = failure.replace("{storage}", &real);
        let mut lines = vec!["@echo off".into(), ">>\"%~dp0modes.log\" echo %~2".into()];
        for n in 1..=failures {
            lines.push(format!("if not exist \"%~dp0failed{n}\" goto fail{n}"));
        }
        lines.push(format!("{real} %*"));
        lines.push("exit /b %errorlevel%".into());
        for n in 1..=failures {
            lines.push(format!(":fail{n}"));
            lines.push(format!("type nul >\"%~dp0failed{n}\""));
            lines.push(failure.clone());
            lines.push("exit /b 1".into());
        }
        fs::write(&script, lines.join("\r\n") + "\r\n").expect("envoltorio del helper");
        Self(script)
    }
    fn modes(&self) -> Vec<String> {
        fs::read_to_string(self.0.with_file_name("modes.log"))
            .expect("modos anotados")
            .lines()
            .map(|line| line.trim().to_owned())
            .collect()
    }
}

/// Arranca con `helper`, graba un bloque, cierra y comprueba que no hubo aviso.
fn records_despite_a_flaky_start(dir: &Directory, helper: &FlakyHelper, epoch: u64) {
    let mut core = Core::new(epoch);
    let mut recording =
        SeriesRecording::start(&mut core, Some(&dir.0), epoch, || Ok(helper.0.clone()));
    wait_for(|| worker(&recording).relaunches() == 1 || worker(&recording).failed());
    assert!(!worker(&recording).failed(), "{:?}", helper.modes());
    let sent = acquire(&mut core, &mut 0, 1);
    wait_for(|| worker(&recording).watermark() == sent);
    recording.check_storage(&core);
    assert_eq!(recording.recording_event(), None);
    recording.finish(&mut core);
    let state = dir.state();
    assert_eq!(state["state"], "stopped");
    assert!(state["cause"].is_null(), "{state}");
    assert_eq!(state["durableWatermark"], sent.to_string());
    ready(&dir.0.join(state["file"].as_str().expect("archivo")));
}

/// #3004: la creación falla dos veces antes de existir la base.
#[test]
fn a_transient_failure_to_create_the_database_is_retried_by_creating_it() {
    let dir = Directory::new();
    let helper = FlakyHelper::new(&dir.0, 2, "rem sin crear nada");
    records_despite_a_flaky_start(&dir, &helper, 55);
    assert_eq!(helper.modes(), ["--create"; 3]);
}

/// #3004: la base quedó publicada y storage murió antes de decir `ready`.
#[test]
fn a_database_published_before_the_failure_is_resumed_and_never_created_again() {
    let dir = Directory::new();
    let helper = FlakyHelper::new(&dir.0, 1, "{storage} \"%~1\" --create <nul >nul");
    records_despite_a_flaky_start(&dir, &helper, 56);
    assert_eq!(helper.modes(), ["--create", "--resume"]);
}

/// #3004: mismos tres reintentos y mismo aviso cuando el bloqueo no se va.
#[test]
fn a_lasting_failure_to_create_exhausts_the_same_attempts_and_says_nothing_is_recorded() {
    let dir = Directory::new();
    let helper = FlakyHelper::new(&dir.0, 4, "rem sin crear nada");
    let mut core = Core::new(57);
    let recording = SeriesRecording::start(&mut core, Some(&dir.0), 57, || Ok(helper.0.clone()));
    let expected = RecordingEvent {
        started_at_ms: 57,
        state: RecordingEventState::NotStarted,
    };
    assert_notice_in_every_photo(&mut core, recording, expected);
    assert_eq!(helper.modes(), ["--create"; 4]);
    assert_eq!(dir.state()["cause"], "writer caído");
}

/// #3021: la app se cierra con un bloque en cola y la base aún sin crear. El
/// relanzamiento del cierre la crea y la deja terminada, sin aviso.
#[test]
fn closing_before_the_database_exists_creates_and_finishes_it() {
    let dir = Directory::new();
    // El primer lanzamiento sigue vivo unos 2 s (`ping`): el cierre se pide
    // antes de que falle, así que lo atiende el relanzamiento del cierre.
    let helper = FlakyHelper::new(&dir.0, 1, "ping -n 3 127.0.0.1 >nul");
    let mut core = Core::new(58);
    let mut photos = 0;
    let mut recording =
        SeriesRecording::start(&mut core, Some(&dir.0), 58, || Ok(helper.0.clone()));
    let path = dir.0.join(dir.state()["file"].as_str().expect("archivo"));
    acquire(&mut core, &mut photos, 1);
    recording.check_storage(&core);
    assert_eq!(recording.recording_event(), None);
    recording.finish_with(&mut core, |worker, attempted, publish| {
        assert!(!path.exists(), "la base no debe existir todavía");
        assert_eq!((worker.relaunches(), worker.down()), (0, false));
        // El reloj inyectado comprueba aparte los límites de producto.
        worker.close(
            attempted,
            CloseLimits::fixed(Duration::from_secs(60)),
            publish,
        )
    });
    assert_eq!(helper.modes(), ["--create"; 2]);
    // El cierre publica además el resto de la vuelta abierta.
    let blocks = acquire(&mut core, &mut photos, 0);
    let state = dir.state();
    assert_eq!(state["state"], "stopped");
    assert!(state["cause"].is_null(), "{state}");
    assert_eq!(state["attempted"], blocks.to_string());
    assert_eq!(state["durableWatermark"], blocks.to_string());
    assert_complete(&path, blocks, photos);
}

#[test]
fn orphan_wal_prevents_reusing_the_base_database_name() {
    let dir = Directory::new();
    let name = format!("series-45-{}.duckdb", std::process::id());
    let wal = dir.0.join(format!("{name}.wal"));
    fs::write(&wal, b"WAL reciente").unwrap();
    let mut core = Core::new(45);
    let recording = SeriesRecording::start(&mut core, Some(&dir.0), 45, || Ok(helper()));
    assert_ne!(dir.state()["file"], name);
    let path = dir.0.join(dir.state()["file"].as_str().unwrap());
    wait_for(|| path.exists());
    recording.finish(&mut core);
    assert_eq!(fs::read(wal).unwrap(), b"WAL reciente");
    ready(&path);
}
