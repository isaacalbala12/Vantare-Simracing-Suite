//! Propietario de una grabación por arranque, fuera del camino de adquisición.
use crate::core::Core;
use crate::flows::{
    CloseLimits, Closed, SeriesClose, SeriesStorageState, SeriesWorker, SessionTracker,
};
use std::path::Path;
use std::sync::Mutex;
use std::sync::atomic::AtomicBool;
use vantare_domain::Adapter;
use vantare_ipc::{RecordingEvent, RecordingEventState};
mod prune;
mod status;
use status::{PendingStatus, Status, WRITER_DOWN};
#[cfg(all(test, windows))]
#[path = "series/measurement_tests.rs"]
mod measurement_tests;
#[cfg(all(test, windows))]
#[path = "series/recording_tests.rs"]
mod recording_tests;

const SERIES_QUEUE: usize = 32;
/// #2871: se espera a storage mientras avance (10 s sin progreso, 15 s en
/// total, dentro de los 16 s que el supervisor da al Core, #2873). Apagar o
/// cerrar la sesión de Windows puede terminar antes al Core: lo confirmado
/// sigue en la base y el anfitrión muestra esa grabación como parada sin
/// causa, nunca como error.
const SERIES_CLOSE_LIMITS: CloseLimits = CloseLimits::PRODUCT;
#[cfg(test)]
#[path = "series/session_capture_tests.rs"]
mod session_capture_tests;

/// La causa que había antes de la primera pérdida registrada.
struct BeforeLoss(Option<&'static str>);

pub struct SeriesRecording {
    worker: Option<SeriesWorker>,
    tracker: SessionTracker,
    failed: bool,
    status: Option<Status>,
    pending_status: Option<PendingStatus>,
    /// `Some` desde que se publica la primera pérdida hasta el cierre.
    before_loss: Option<BeforeLoss>,
    /// Época de la grabación pedida (hay carpeta), llegue o no a arrancar.
    requested: Option<u64>,
    /// Storage ha confirmado al menos un bloque (#2953).
    stored: bool,
    /// Se fija cuando la suscripción de esta grabación registra un descarte.
    has_losses: bool,
}

impl SeriesRecording {
    /// Todo fallo de arranque degrada solo la grabación, nunca el núcleo.
    pub fn start(
        core: &mut Core,
        directory: Option<&Path>,
        epoch: u64,
        helper: impl FnOnce() -> std::io::Result<std::path::PathBuf>,
    ) -> Self {
        let mut recording = Self {
            worker: None,
            tracker: SessionTracker::default(),
            failed: false,
            status: None,
            pending_status: None,
            before_loss: None,
            requested: None,
            stored: false,
            has_losses: false,
        };
        if let Some(directory) = directory {
            recording.requested = Some(epoch);
            // ADR 0111 T2b: el supervisor reinicia el núcleo con los mismos
            // argumentos, así que el propio núcleo nunca usa una carpeta que sea
            // un enlace, una unión o un archivo: ni escribe, ni poda, ni lee.
            if std::fs::symlink_metadata(directory).is_ok_and(|found| !prune::folder(&found)) {
                eprintln!("grabación de series desactivada: la carpeta no es una carpeta normal");
                recording.failed = true;
                return recording;
            }
            let previous = Status::read_previous(directory);
            let mut status = Status::new(directory, epoch, prune::PruneReport::default());
            let mut cause = "directorio inválido";
            let result = (|| {
                std::fs::create_dir_all(directory)?;
                status::clean_temporary(directory);
                match prune::prune(
                    directory,
                    std::time::SystemTime::now(),
                    prune::MAX_RECORDINGS,
                    prune::MAX_BYTES,
                ) {
                    Ok(report) => {
                        let quota_unmet = report.quota_unmet;
                        status = Status::new(directory, epoch, report);
                        if quota_unmet {
                            status.state = "degraded";
                            status.cause = Some("cuota no alcanzada");
                        }
                    }
                    Err(error) => {
                        eprintln!("poda de grabaciones: {error}; el arranque continúa");
                        status.state = "degraded";
                        status.cause = Some("poda incompleta");
                    }
                }
                cause = "helper ausente";
                let helper = helper()?;
                cause = "volumen sin enlaces duros (NTFS/ReFS)";
                status::validate_volume(directory)?;
                cause = "directorio inválido";
                let mut path =
                    directory.join(format!("series-{epoch}-{}.duckdb", std::process::id()));
                while path.try_exists()? || prune::wal(&path).try_exists()? {
                    let suffix = std::time::SystemTime::now()
                        .duration_since(std::time::UNIX_EPOCH)
                        .map_err(std::io::Error::other)?
                        .as_nanos();
                    path = directory.join(format!("series-{suffix}-{}.duckdb", std::process::id()));
                }
                cause = WRITER_DOWN;
                let writer = PendingStatus::spawn()?;
                let receiver = core.series_mut().subscribe(SERIES_QUEUE)?;
                let losses = core.series().losses();
                cause = "helper ausente";
                let worker = SeriesWorker::start_new_attributed(&helper, &path, receiver, losses)?;
                status.file = path
                    .file_name()
                    .map(|name| name.to_string_lossy().into_owned());
                Ok::<_, std::io::Error>((worker, writer))
            })();
            match result {
                Ok((worker, writer)) => {
                    recording.worker = Some(worker);
                    recording.pending_status = Some(writer);
                }
                Err(error) => {
                    eprintln!("grabación de series desactivada: {error}");
                    recording.failed = true;
                    status.state = "degraded";
                    status.cause = Some(cause);
                }
            }
            status.previous = previous;
            status.write();
            recording.status = Some(status);
        }
        recording
    }

    fn check(&mut self, core: &Core) {
        self.check_storage(core);
        if !self.failed
            && let Some(worker) = &self.worker
            && worker.session_events_enabled()
        {
            for event in self.tracker.observe(&core.snapshot(), wall_ms()) {
                worker.try_session_event(event);
            }
        }
    }
    /// Corre en cada vuelta del bucle, también sin juego, cuando no hay fotos
    /// nuevas (#2916). Solo mira banderas; escribir es cosa del hilo de estado.
    fn check_storage(&mut self, core: &Core) {
        if self.failed {
            return;
        }
        let publication = core.series().publication_status();
        self.has_losses |= publication.is_some_and(|status| status.dropped > 0);
        let Some(worker) = &self.worker else {
            return;
        };
        let failed = worker.failed() || publication.is_some_and(|status| status.disconnected);
        // Se lee después del fallo: si el worker ya ha fallado, el número es definitivo.
        self.stored |= worker.watermark() > 0;
        if !failed && (!self.has_losses || self.before_loss.is_some()) {
            return;
        }
        let file = worker.database.load_full();
        self.update_storage_status(failed, self.has_losses, &file);
    }

    /// La primera pérdida deja la grabación `degraded` sin causa hasta el
    /// cierre, salvo que se agoten los intentos de recuperar storage (#2916).
    fn update_storage_status(&mut self, failed: bool, lost: bool, file: &Path) {
        if failed {
            eprintln!("grabación de series terminada: writer desconectado");
            self.failed = true;
        }
        let Some(status) = self.status.as_mut() else {
            return;
        };
        (status.state, status.cause) = if failed {
            ("degraded", Some(WRITER_DOWN))
        } else if lost && self.before_loss.is_none() {
            self.before_loss = Some(BeforeLoss(status.cause));
            ("degraded", None)
        } else {
            return;
        };
        status.file = file
            .file_name()
            .map(|name| name.to_string_lossy().into_owned());
        if let Some(pending) = &self.pending_status {
            pending.replace(status.clone());
        }
    }

    /// Aviso para los overlays (#2932, #2953) que viaja con cada foto.
    pub fn recording_event(&self) -> Option<RecordingEvent> {
        recording_notice(self.requested, self.failed, self.stored, self.has_losses)
    }

    fn finish(self, core: &mut Core) {
        self.finish_with(core, |worker, attempted, publish| {
            worker.close(attempted, SERIES_CLOSE_LIMITS, publish)
        });
    }

    /// `close` cierra el worker y llama a `publish` en cuanto `finished` está
    /// confirmado. Los tests lo envuelven para ver qué estado encontraría el
    /// anfitrión en ese momento (revisión de #2876).
    fn finish_with(
        mut self,
        core: &mut Core,
        close: impl FnOnce(SeriesWorker, u64, &mut dyn FnMut(&SeriesStorageState)) -> SeriesClose,
    ) {
        // El bucle ya no llama al adaptador. Core conserva el sender hasta terminar finish.
        self.check_storage(core);
        if !self.failed
            && let Some(worker) = &self.worker
            && worker.session_events_enabled()
        {
            for event in self.tracker.finish(wall_ms()) {
                worker.try_session_event(event);
            }
        }
        core.series_mut().flush();
        // El aviso de pérdida es de la grabación en curso: el estado final
        // recupera la causa que había. Solo un fallo del cierre la cambia.
        if !self.failed
            && let Some(BeforeLoss(previous)) = self.before_loss.take()
            && let Some(status) = self.status.as_mut()
        {
            status.cause = previous;
        }
        let gate = self.pending_status.take().map(PendingStatus::finish);
        let mut written = false;
        if let Some(worker) = self.worker.take() {
            let database = worker.database.clone();
            let file = || {
                database
                    .load_full()
                    .file_name()
                    .map(|name| name.to_string_lossy().into_owned())
            };
            let attempted = core
                .series()
                .publication_status()
                .map_or(0, |status| status.attempted);
            if let Some(status) = self.status.as_mut() {
                status.attempted = Some(attempted.to_string());
                status.durable_watermark = Some(worker.watermark().to_string());
            }
            if self.failed {
                drop(worker);
            } else {
                written = close_and_publish(&mut self.status, gate.as_deref(), file, |publish| {
                    close(worker, attempted, publish)
                });
            }
            if let Some(status) = self.status.as_mut() {
                status.file = file();
            }
        }
        if !written && let Some(status) = self.status.as_mut() {
            status.state = "stopped";
            status.write_with_gate(gate.as_deref());
        }
    }
}

/// `requested` es la época de la grabación pedida; sin ella nunca hay aviso.
/// `degraded` desde la primera pérdida registrada. Un fallo definitivo es
/// `stopped` si hay algo guardado y `notStarted` si no (#2953). Cuota y poda no
/// son fallos: se graba. Solo empeora mientras dure la grabación.
fn recording_notice(
    requested: Option<u64>,
    failed: bool,
    stored: bool,
    lost: bool,
) -> Option<RecordingEvent> {
    let started_at_ms = requested?;
    let state = match (failed, stored) {
        (true, false) => RecordingEventState::NotStarted,
        (true, true) => RecordingEventState::Stopped,
        (false, _) if lost => RecordingEventState::Degraded,
        (false, _) => return None,
    };
    Some(RecordingEvent {
        started_at_ms,
        state,
    })
}

/// Cierra con `close`, que llama a lo que recibe en cuanto `finished` está en
/// disco. `true`: el estado de la grabación terminada ya está escrito. Con
/// `false`, `finish_with` lo escribe (o lo vuelve a intentar) tras el cierre.
fn close_and_publish(
    status: &mut Option<Status>,
    gate: Option<&Mutex<bool>>,
    file: impl Fn() -> Option<String>,
    close: impl FnOnce(&mut dyn FnMut(&SeriesStorageState)) -> SeriesClose,
) -> bool {
    let mut written = false;
    let close = close(&mut |state: &SeriesStorageState| {
        // `finished` ya está en disco: se publica antes de esperar el cierre
        // de la base, por si el cierre de la app mata al Core.
        if let Some(status) = status.as_mut() {
            confirmed(status, state);
            status.file = file();
            status.state = "stopped";
            written = status.write_with_gate(gate);
        }
    });
    match &close.closed {
        Closed::Clean(_) => {}
        Closed::ConfirmedUnclosed(_, error) => {
            eprintln!("cierre de grabación de series: datos confirmados; {error}");
        }
        Closed::Unconfirmed(error) => {
            eprintln!("cierre de grabación de series: {error}");
        }
    }
    if let Some(status) = status.as_mut() {
        settle(status, &close);
    }
    written
}

/// Lo que storage confirmó al terminar: el prefijo final y los intentos.
fn confirmed(status: &mut Status, state: &SeriesStorageState) {
    status.durable_watermark = Some(state.watermark.to_string());
    status.attempted = Some(state.attempted.to_string());
}

/// Tras el cierre (#2871). Lo confirmado ya se publicó y nunca pasa a error.
/// Sin confirmar, el estado dice el último bloque con ACK (lo que de verdad
/// está en la base) y por qué: límite agotado o storage caído.
fn settle(status: &mut Status, close: &SeriesClose) {
    if let Closed::Unconfirmed(error) = &close.closed {
        status.durable_watermark = Some(close.analysis.watermark.to_string());
        status.cause = Some(if error.kind() == std::io::ErrorKind::TimedOut {
            "finish vencido"
        } else {
            WRITER_DOWN
        });
    }
}

fn wall_ms() -> u64 {
    std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .ok()
        .and_then(|time| u64::try_from(time.as_millis()).ok())
        .unwrap_or(0)
}

/// Mismo bucle y resultado; el cierre se ejecuta también tras error de publicación.
/// `publish` recibe con cada foto el aviso de grabación vigente (#2932): hay que
/// entregarlo con todas, porque el suscriptor solo conserva la última.
#[allow(clippy::too_many_arguments)]
pub fn drive_core_recorded(
    core: &mut Core,
    adapter: &mut dyn Adapter,
    speed: f64,
    stop: &AtomicBool,
    demand: Option<&vantare_ipc::DemandSource>,
    mut recording: SeriesRecording,
    mut publish: impl FnMut(&Core, Option<RecordingEvent>) -> Result<(), vantare_ipc::Error>,
) -> Result<(), vantare_ipc::Error> {
    let result = super::drive_cycles(core, adapter, speed, stop, demand, |core, fresh| {
        if fresh {
            recording.check(core);
            publish(core, recording.recording_event())
        } else {
            // Sin juego no hay fotos nuevas y la caída de storage se publica igual.
            recording.check_storage(core);
            Ok(())
        }
    });
    recording.finish(core);
    result
}

#[cfg(test)]
mod tests {
    use super::*;

    #[cfg(windows)]
    struct LinkGuard(std::path::PathBuf);

    #[cfg(windows)]
    impl Drop for LinkGuard {
        // Quita el enlace sin seguirlo, también si el test falla antes de su limpieza.
        fn drop(&mut self) {
            let _ = std::fs::remove_dir(&self.0).or_else(|_| std::fs::remove_file(&self.0));
        }
    }

    #[cfg(windows)]
    #[test]
    fn a_recordings_folder_that_is_not_one_is_never_used() {
        let name = format!("series-not-a-folder-{}", std::process::id());
        let base = std::env::temp_dir().join(name);
        let (outside, recordings) = (base.join("fuera"), base.join("recordings"));
        std::fs::create_dir_all(&outside).unwrap();
        std::fs::write(outside.join("notas.txt"), b"mine").unwrap();
        let _link = LinkGuard(recordings.clone());
        for kind in ["link", "file"] {
            if kind == "link" {
                std::os::windows::fs::symlink_dir(&outside, &recordings).unwrap();
            } else {
                std::fs::write(&recordings, b"not a folder").unwrap();
            }
            let mut core = Core::new(1);
            let recording = SeriesRecording::start(&mut core, Some(&recordings), 7, || {
                panic!("{kind}: nothing is recorded there, so no helper")
            });
            assert!(
                recording.worker.is_none() && recording.status.is_none(),
                "{kind}"
            );
            assert_eq!(recording.recording_event(), Some(not_started(7)), "{kind}");
            recording.finish(&mut core);
            if kind == "link" {
                std::fs::remove_dir(&recordings).unwrap();
            }
        }
        // Nada escrito detrás del enlace ni en su lugar.
        let names: Vec<_> = std::fs::read_dir(&outside)
            .unwrap()
            .map(|entry| entry.unwrap().file_name())
            .collect();
        assert_eq!(names, ["notas.txt"]);
        assert_eq!(std::fs::read(&recordings).unwrap(), b"not a folder");
        std::fs::remove_dir_all(base).unwrap();
    }

    fn not_started(started_at_ms: u64) -> RecordingEvent {
        RecordingEvent {
            started_at_ms,
            state: RecordingEventState::NotStarted,
        }
    }

    #[test]
    fn the_recording_notice_depends_on_request_failure_stored_blocks_and_losses() {
        use RecordingEventState::{Degraded, NotStarted, Stopped};
        for (failed, stored, lost, state) in [
            (false, false, false, None),
            (false, false, true, Some(Degraded)),
            (false, true, false, None),
            (false, true, true, Some(Degraded)),
            (true, false, false, Some(NotStarted)),
            (true, false, true, Some(NotStarted)),
            (true, true, false, Some(Stopped)),
            (true, true, true, Some(Stopped)),
        ] {
            let case = format!("fallo {failed}, guardado {stored}, pérdidas {lost}");
            assert_eq!(recording_notice(None, failed, stored, lost), None, "{case}");
            assert_eq!(
                recording_notice(Some(9), failed, stored, lost),
                state.map(|state| RecordingEvent {
                    started_at_ms: 9,
                    state,
                }),
                "{case}"
            );
        }
    }

    #[test]
    fn a_recordings_folder_that_cannot_be_created_says_nothing_is_recorded() {
        let blocker = std::env::temp_dir().join(format!("series-blocked-{}", std::process::id()));
        std::fs::write(&blocker, b"not a folder").unwrap();
        let mut core = Core::new(1);
        let folder = blocker.join("recordings");
        let recording = SeriesRecording::start(&mut core, Some(&folder), 8, || {
            panic!("sin carpeta no se busca el helper")
        });
        assert!(recording.worker.is_none());
        assert_eq!(recording.recording_event(), Some(not_started(8)));
        recording.finish(&mut core);
        std::fs::remove_file(blocker).unwrap();
    }

    fn closed_status() -> Status {
        let mut status = Status::new(Path::new("."), 1, prune::PruneReport::default());
        status.attempted = Some("3".into());
        status.durable_watermark = Some("1".into());
        status
    }

    fn close(closed: Closed, acked: u64) -> SeriesClose {
        SeriesClose {
            closed,
            analysis: std::sync::Arc::new(crate::flows::RecordedSeriesSummary {
                watermark: acked,
                ..Default::default()
            }),
        }
    }

    const FINISHED: SeriesStorageState = SeriesStorageState {
        watermark: 3,
        finished: true,
        attempted: 3,
    };

    #[test]
    fn the_recorder_waits_by_progress_with_the_decided_limits() {
        // Decisión de la raíz (#2871, #2873): 10 s sin avanzar y 15 s de tope, nunca 1 s fijo.
        assert_eq!(
            SERIES_CLOSE_LIMITS,
            CloseLimits {
                stall: std::time::Duration::from_secs(10),
                cap: std::time::Duration::from_secs(15),
            }
        );
    }

    #[test]
    fn a_confirmed_finish_is_never_an_error_even_if_closing_the_database_is_cut() {
        for closed in [
            Closed::Clean(FINISHED),
            Closed::ConfirmedUnclosed(
                FINISHED,
                std::io::Error::new(std::io::ErrorKind::TimedOut, "sin progreso"),
            ),
            Closed::ConfirmedUnclosed(FINISHED, std::io::Error::other("salió con error")),
        ] {
            let mut status = closed_status();
            confirmed(&mut status, &FINISHED);
            settle(&mut status, &close(closed, 3));
            assert_eq!(status.cause, None);
            assert_eq!(status.durable_watermark.as_deref(), Some("3"));
            assert_eq!(status.attempted.as_deref(), Some("3"));
        }
    }

    #[test]
    fn an_unconfirmed_finish_reports_the_last_acknowledged_block_and_why() {
        let mut status = closed_status();
        let timed_out = std::io::Error::new(std::io::ErrorKind::TimedOut, "sin progreso");
        // El estado decía 1 al empezar el cierre; storage confirmó un bloque más.
        settle(&mut status, &close(Closed::Unconfirmed(timed_out), 2));
        assert_eq!(status.cause, Some("finish vencido"));
        assert_eq!(status.durable_watermark.as_deref(), Some("2"));
        // Lo que el Core intentó no cambia: la diferencia es la cola perdida.
        assert_eq!(status.attempted.as_deref(), Some("3"));
        let mut status = closed_status();
        let broken = std::io::Error::new(std::io::ErrorKind::BrokenPipe, "storage murió");
        settle(&mut status, &close(Closed::Unconfirmed(broken), 0));
        assert_eq!(status.cause, Some("writer caído"));
        assert_eq!(status.durable_watermark.as_deref(), Some("0"));
    }

    /// Cierra contra un storage en memoria por el mismo camino que
    /// `finish_with`. Devuelve el estado en memoria, si ya se publicó y lo que
    /// quedó en el archivo.
    fn close_with_fake_storage(
        name: &str,
        storage: crate::flows::FakeStorage,
    ) -> (Status, bool, Option<serde_json::Value>) {
        let directory =
            std::env::temp_dir().join(format!("series-stop-{name}-{}", std::process::id()));
        // Un resto de otra ejecución con el mismo PID falsearía lo publicado.
        if directory.exists() {
            std::fs::remove_dir_all(&directory).unwrap();
        }
        std::fs::create_dir_all(&directory).unwrap();
        let mut status = Status::new(&directory, 1, prune::PruneReport::default());
        // Lo anotado antes de cerrar: todavía sin ningún ACK.
        status.attempted = Some("3".into());
        status.durable_watermark = Some("0".into());
        let mut status = Some(status);
        let written = close_and_publish(
            &mut status,
            None,
            || Some("series-1.duckdb".into()),
            |publish| crate::flows::close_against(storage, publish),
        );
        let published = std::fs::read(directory.join("recording-status.json"))
            .ok()
            .map(|bytes| serde_json::from_slice(&bytes).unwrap());
        std::fs::remove_dir_all(directory).unwrap();
        (status.unwrap(), written, published)
    }

    #[test]
    fn a_valid_finished_publishes_a_finished_recording_without_cause() {
        // Cierre sano y #2884, caso B (se va antes de `stop`, salga limpio o
        // con error): `finished` ya estaba en disco.
        for (name, dies_on, exits_with_error) in [
            ("healthy", None, false),
            ("exit-ok", Some("stop"), false),
            ("exit-error", Some("stop"), true),
        ] {
            let (status, written, published) = close_with_fake_storage(
                name,
                crate::flows::FakeStorage {
                    // ACK 2 y `finished` 3: se ve de dónde sale cada número.
                    answers: concat!(r#"["ack",2]"#, "\n", r#"["finished",3,true,4]"#, "\n"),
                    dies_on,
                    exits_with_error,
                },
            );
            assert!(written, "{name}");
            let published = published.expect("estado publicado");
            assert_eq!(published["state"], "stopped", "{name}");
            assert!(published["cause"].is_null(), "{name}: {published}");
            assert_eq!(published["durableWatermark"], "3", "{name}");
            assert_eq!(published["attempted"], "4", "{name}");
            assert_eq!(published["file"], "series-1.duckdb", "{name}");
            // Tras el cierre nadie añade una causa.
            assert_eq!(status.cause, None, "{name}");
            assert_eq!(status.durable_watermark.as_deref(), Some("3"), "{name}");
        }
    }

    #[test]
    fn storage_gone_without_a_valid_finished_is_still_a_dead_writer() {
        for (name, answers, dies_on) in [
            ("on-finish", concat!(r#"["ack",2]"#, "\n"), "finish"),
            ("no-answer", concat!(r#"["ack",2]"#, "\n"), "stop"),
            (
                "not-finished",
                concat!(r#"["ack",2]"#, "\n", r#"["finished",3,false,4]"#, "\n"),
                "stop",
            ),
        ] {
            let (status, written, published) = close_with_fake_storage(
                name,
                crate::flows::FakeStorage {
                    answers,
                    dies_on: Some(dies_on),
                    exits_with_error: true,
                },
            );
            assert!(!written, "{name}");
            // Se publica al final de `finish_with`, ya con la causa.
            assert!(published.is_none(), "{name}");
            assert_eq!(status.cause, Some("writer caído"), "{name}");
            assert_eq!(status.durable_watermark.as_deref(), Some("2"), "{name}");
        }
    }

    #[test]
    fn a_finished_that_contradicts_the_close_is_a_dead_writer() {
        // #2905: aunque storage siga sano y salga bien.
        for (name, answers) in [
            (
                "behind-ack",
                concat!(r#"["ack",2]"#, "\n", r#"["finished",1,true,4]"#, "\n"),
            ),
            (
                "other-attempts",
                concat!(r#"["ack",2]"#, "\n", r#"["finished",3,true,5]"#, "\n"),
            ),
        ] {
            let (status, written, published) = close_with_fake_storage(
                name,
                crate::flows::FakeStorage {
                    answers,
                    dies_on: None,
                    exits_with_error: false,
                },
            );
            assert!(!written, "{name}");
            assert!(published.is_none(), "{name}");
            assert_eq!(status.cause, Some("writer caído"), "{name}");
            // El último ACK y lo anotado antes de cerrar; nada de `finished`.
            assert_eq!(status.durable_watermark.as_deref(), Some("2"), "{name}");
            assert_eq!(status.attempted.as_deref(), Some("3"), "{name}");
        }
    }

    /// Grabación sin proceso de storage que publica su estado en `directory`
    /// con el hilo que le dé el test.
    struct Published {
        directory: std::path::PathBuf,
        core: Core,
    }

    impl Published {
        fn new(name: &str) -> Self {
            let directory =
                std::env::temp_dir().join(format!("series-{name}-{}", std::process::id()));
            if directory.exists() {
                std::fs::remove_dir_all(&directory).unwrap();
            }
            std::fs::create_dir_all(&directory).unwrap();
            Self {
                directory,
                core: Core::new(1),
            }
        }

        fn recording(&mut self, writer: PendingStatus) -> SeriesRecording {
            let mut recording = SeriesRecording::start(&mut self.core, None, 1, || unreachable!());
            let status = Status::new(&self.directory, 1, prune::PruneReport::default());
            status.write();
            recording.status = Some(status);
            recording.pending_status = Some(writer);
            recording.requested = Some(1);
            recording
        }

        fn path(&self) -> std::path::PathBuf {
            self.directory.join("recording-status.json")
        }

        fn start_without_helper(&mut self, epoch: u64) -> SeriesRecording {
            SeriesRecording::start(&mut self.core, Some(&self.directory), epoch, || {
                Err(std::io::ErrorKind::NotFound.into())
            })
        }

        fn seed_previous(&self, value: &serde_json::Value) {
            std::fs::write(self.path(), serde_json::to_vec(value).unwrap()).unwrap();
        }

        fn json(&self) -> serde_json::Value {
            serde_json::from_slice(&std::fs::read(self.path()).unwrap()).unwrap()
        }

        fn state(&self) -> (String, Option<String>) {
            let value = self.json();
            (
                value["state"].as_str().unwrap().to_owned(),
                value["cause"].as_str().map(str::to_owned),
            )
        }
    }

    fn said(state: &str, cause: Option<&str>) -> (String, Option<String>) {
        (state.to_owned(), cause.map(str::to_owned))
    }

    #[test]
    fn storage_down_writes_only_the_latest_recording_status() {
        let mut published = Published::new("state-r1");
        let file = published.directory.join("series-1.duckdb");

        let mut recording = published.recording(PendingStatus::spawn().unwrap());
        recording.update_storage_status(false, true, &file);
        recording.pending_status.take().unwrap().join();
        assert_eq!(published.state(), said("degraded", None));
        recording.finish(&mut published.core);
        assert_eq!(published.state(), said("stopped", None));

        // Se agota con el hilo todavía retenido: solo queda lo último.
        let (writer, release) = PendingStatus::held();
        let mut recording = published.recording(writer);
        recording.update_storage_status(false, true, &file);
        recording.update_storage_status(true, true, &file);
        // Lo que se lea después solo puede haberlo escrito el hilo.
        std::fs::remove_file(published.path()).unwrap();
        drop(release);
        recording.pending_status.take().unwrap().join();
        assert_eq!(published.state(), said("degraded", Some("writer caído")));
        recording.finish(&mut published.core);
        assert_eq!(published.state(), said("stopped", Some("writer caído")));
        std::fs::remove_dir_all(published.directory).unwrap();
    }

    #[test]
    fn published_recording_status_only_degrades_after_a_loss_and_stays_degraded() {
        let mut published = Published::new("relaunched");
        let file = published.directory.join("series-1.duckdb");
        let mut recording = published.recording(PendingStatus::spawn().unwrap());
        let (relaunches, attempts, interrupted) = crate::flows::outage_then_a_good_minute(|_| {
            recording.update_storage_status(false, recording.has_losses, &file);
        });
        assert_eq!((relaunches, attempts, interrupted), (1, 0, true));
        recording.pending_status.take().unwrap().join();
        assert_eq!(published.state(), said("recording", None));

        recording.pending_status = Some(PendingStatus::spawn().unwrap());
        crate::flows::outage_filling_queue(|core| {
            recording.check_storage(core);
            recording.update_storage_status(false, recording.has_losses, &file);
        });
        recording.pending_status.take().unwrap().join();
        assert_eq!(published.state(), said("degraded", None));

        recording.pending_status = Some(PendingStatus::spawn().unwrap());
        recording.update_storage_status(false, false, &file);
        recording.pending_status.take().unwrap().join();
        assert_eq!(published.state(), said("degraded", None));
        recording.finish(&mut published.core);
        assert_eq!(published.state(), said("stopped", None));
        std::fs::remove_dir_all(published.directory).unwrap();
    }

    #[test]
    fn published_recording_status_keeps_only_the_immediately_previous_writer_failure() {
        let mut published = Published::new("previous");
        let file = published.directory.join("series-2.duckdb");
        let previous = serde_json::json!({"startedAtMs": 1, "cause": "writerDown"});
        published.seed_previous(&serde_json::json!({
            "schema": "vantare.recording-status.v1",
            "state": "stopped",
            "cause": "writer caído",
            "startedAtMs": 1,
            "previous": {"startedAtMs": 0, "cause": "writerDown"}
        }));

        let mut recording = published.start_without_helper(2);
        assert_eq!(published.json()["previous"], previous);
        // Storage falso: una pérdida y un cierre limpio en esta segunda grabación.
        recording.failed = false;
        let status = recording.status.as_mut().unwrap();
        (status.state, status.cause) = ("recording", None);
        recording.pending_status = Some(PendingStatus::spawn().unwrap());
        recording.update_storage_status(false, true, &file);
        recording.pending_status.take().unwrap().join();
        assert_eq!(published.state(), said("degraded", None));
        assert_eq!(published.json()["previous"], previous);
        recording.finish(&mut published.core);
        assert_eq!(published.state(), said("stopped", None));
        assert_eq!(published.json()["previous"], previous);

        let _third = published.start_without_helper(3);
        assert!(published.json().get("previous").is_none());
        std::fs::remove_dir_all(published.directory).unwrap();
    }

    #[test]
    fn published_recording_status_ignores_unknown_previous_states() {
        let mut published = Published::new("previous-unknown");
        for (schema, state, cause, epoch) in [
            (
                "vantare.recording-status.v1",
                "stopped",
                "finish vencido",
                1,
            ),
            ("vantare.recording-status.v1", "degraded", "writer caído", 1),
            ("vantare.recording-status.v2", "stopped", "writer caído", 1),
            (
                "vantare.recording-status.v1",
                "stopped",
                "writer caído",
                1_u64 << 53,
            ),
        ] {
            published.seed_previous(&serde_json::json!({
                "schema": schema, "state": state, "cause": cause, "startedAtMs": epoch
            }));
            let _recording = published.start_without_helper(2);
            assert!(
                published.json().get("previous").is_none(),
                "{state} {cause}"
            );
        }
        std::fs::remove_dir_all(published.directory).unwrap();
    }

    #[test]
    fn published_recording_status_starts_with_an_unreadable_previous_status() {
        let mut published = Published::new("previous-unreadable");
        for bytes in [None, Some(b"{JSON truncado".as_slice()), Some(&[0xff][..])] {
            if let Some(bytes) = bytes {
                std::fs::write(published.path(), bytes).unwrap();
            }
            let _recording = published.start_without_helper(2);
            let current = published.json();
            assert_eq!(current["startedAtMs"], 2);
            assert_eq!(current["cause"], "helper ausente");
            assert!(current.get("previous").is_none());
        }
        std::fs::remove_dir_all(published.directory).unwrap();
    }

    #[test]
    fn the_recording_notice_follows_storage_incidents_and_never_goes_back() {
        let mut published = Published::new("notice");
        let file = published.directory.join("series-1.duckdb");
        let mut recording = published.recording(PendingStatus::spawn().unwrap());
        // Con bloques ya guardados, agotar los intentos es una parada.
        recording.stored = true;
        let notice = |state| {
            Some(RecordingEvent {
                started_at_ms: 1,
                state,
            })
        };
        assert_eq!(recording.recording_event(), None);
        // Storage falso que cae, vuelve y escribe bien más de un minuto sin pérdidas.
        crate::flows::outage_then_a_good_minute(|_| {
            assert_eq!(recording.recording_event(), None);
        });

        let degraded = notice(RecordingEventState::Degraded);
        // Otra caída llena la cola durante el relanzamiento. La pérdida
        // sigue registrada al volver storage, aunque aún no se haya escrito.
        crate::flows::outage_filling_queue(|core| {
            recording.check_storage(core);
            assert_eq!(recording.recording_event(), degraded);
        });
        // Una lectura posterior sin el contador de la suscripción no borra el aviso.
        recording.check_storage(&published.core);
        assert_eq!(recording.recording_event(), degraded);
        // Intentos agotados: parada, y una lectura posterior no la rebaja.
        for failed in [true, false] {
            recording.update_storage_status(failed, true, &file);
            assert_eq!(
                recording.recording_event(),
                notice(RecordingEventState::Stopped)
            );
        }
        recording.finish(&mut published.core);
        let next = published.recording(PendingStatus::spawn().unwrap());
        assert_eq!(next.recording_event(), None);
        next.pending_status.unwrap().join();
        std::fs::remove_dir_all(published.directory).unwrap();
    }

    #[test]
    fn backpressure_without_a_storage_outage_sets_the_recording_notice() {
        let mut core = Core::new(1);
        let mut recording = SeriesRecording::start(&mut core, None, 1, || unreachable!());
        recording.requested = Some(1);
        assert_eq!(recording.recording_event(), None);
        let _receiver = crate::flows::overfill_while_writing(&mut core);
        recording.check_storage(&core);
        assert_eq!(
            recording.recording_event(),
            Some(RecordingEvent {
                started_at_ms: 1,
                state: RecordingEventState::Degraded,
            })
        );
    }

    #[test]
    fn closing_with_a_status_still_pending_keeps_the_final_one() {
        let mut published = Published::new("close-pending");
        let file = published.directory.join("series-1.duckdb");
        let (writer, release) = PendingStatus::held();
        let exited = writer.exit();
        let mut recording = published.recording(writer);
        recording.update_storage_status(true, true, &file);
        // El hilo no puede escribir: el cierre deja de esperarlo y publica.
        recording.finish(&mut published.core);
        assert_eq!(published.state(), said("stopped", Some("writer caído")));
        drop(release);
        exited();
        // La degradación atrasada no pisa el estado final.
        assert_eq!(published.state(), said("stopped", Some("writer caído")));
        std::fs::remove_dir_all(published.directory).unwrap();
    }

    #[test]
    fn closing_while_storage_is_down_keeps_the_cause_it_had_before() {
        let mut published = Published::new("close-down");
        let file = published.directory.join("series-1.duckdb");
        for cause in ["poda incompleta", "cuota no alcanzada"] {
            let mut recording = published.recording(PendingStatus::spawn().unwrap());
            let status = recording.status.as_mut().unwrap();
            (status.state, status.cause) = ("degraded", Some(cause));
            // #2932: arrancar «degradada» por poda o cuota no es una caída de
            // storage; avisar en pista mentiría en cada grabación.
            assert_eq!(recording.recording_event(), None, "{cause}");
            recording.update_storage_status(false, true, &file);
            recording.finish(&mut published.core);
            assert_eq!(published.state(), said("stopped", Some(cause)));
        }
        std::fs::remove_dir_all(published.directory).unwrap();
    }

    #[test]
    fn a_final_status_that_could_not_be_written_is_not_taken_as_published() {
        let published = Published::new("final-blocked");
        // Una carpeta en el sitio del estado: sustituirlo falla.
        std::fs::create_dir(published.path()).unwrap();
        let mut status = Some(Status::new(
            &published.directory,
            1,
            prune::PruneReport::default(),
        ));
        let written = close_and_publish(
            &mut status,
            None,
            || None,
            |publish| {
                publish(&FINISHED);
                close(Closed::Clean(FINISHED), 3)
            },
        );
        assert!(!written, "`finish_with` tiene que volver a escribirlo");
        std::fs::remove_dir_all(published.directory).unwrap();
    }

    #[test]
    fn disabled_recording_never_resolves_the_helper() {
        let mut core = Core::new(1);
        let recording = SeriesRecording::start(&mut core, None, 1, || {
            panic!("sin series-dir no se debe resolver el helper")
        });
        assert!(recording.worker.is_none());
        assert!(!recording.failed);
        // Grabación apagada o repetición del Core: nunca avisa (#2953).
        assert_eq!(recording.recording_event(), None);
        assert!(recording.status.is_none());
        assert!(recording.pending_status.is_none());
        assert!(core.series().publication_status().is_none());
    }

    #[test]
    fn helper_resolution_failure_only_disables_recording() {
        let mut core = Core::new(1);
        let directory =
            std::env::temp_dir().join(format!("series-no-helper-{}", std::process::id()));
        let recording = SeriesRecording::start(&mut core, Some(&directory), 1, || {
            Err(std::io::Error::new(
                std::io::ErrorKind::NotFound,
                "ejecutable no disponible",
            ))
        });
        assert!(recording.worker.is_none());
        assert!(recording.failed);
        // #2953: pedida y sin arrancar; el aviso no es el de una parada a mitad.
        assert_eq!(recording.recording_event(), Some(not_started(1)));
        let status: serde_json::Value = serde_json::from_slice(
            &std::fs::read(directory.join("recording-status.json")).unwrap(),
        )
        .unwrap();
        assert_eq!(status["state"], "degraded");
        assert_eq!(status["cause"], "helper ausente");
        assert!(status["file"].is_null());
        assert!(status["lastPrune"]["atMs"].as_u64().unwrap() > 0);
        core.observe(vantare_domain::Observation::default())
            .expect("Core sigue vivo");
        assert_eq!(core.snapshot().sequence, 1);
        recording.finish(&mut core);
        std::fs::remove_dir_all(directory).unwrap();
    }
}
