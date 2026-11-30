//! Un lector cancelable para documentos y fotos. Nunca inicializa Rune.
use crate::{
    host::{CloseReason, Shared},
    options::Source,
    recording_notice,
    scene::Scene,
};
use std::{
    path::PathBuf,
    sync::Arc,
    thread::JoinHandle,
    time::{Duration, Instant},
};
use vantare_domain::motion_policy::MotionPolicy;
use vantare_ipc::{
    Photo,
    layout::{Document, Presentation},
    source::DemandHandle,
};
const DOCUMENT_INTERVAL: Duration = Duration::from_millis(500);
const RECEIVE_INTERVAL: Duration = Duration::from_millis(50);

struct Watched {
    document: Document,
    presentation: Presentation,
    appearance_path: Option<PathBuf>,
    appearance: MotionPolicy,
    /// Layout file the calendar agenda lives next to.
    layout: PathBuf,
}
impl Watched {
    fn poll(&mut self, scene: &mut Scene, now: Instant, wall: u64) -> bool {
        if let Err(error) = self.document.poll() {
            eprintln!("overlays-rune: diseño protegido: {error}");
        }
        if let Some(path) = &self.appearance_path {
            match vantare_ipc::motion_policy::load(path) {
                Ok(policy) => self.appearance = policy,
                Err(error) => eprintln!("overlays-rune: apariencia protegida: {error}"),
            }
        }
        let mut changed = scene.set_layout(self.document.layout().clone(), self.appearance, now);
        match self.presentation.poll() {
            Ok(Some(shown)) => changed |= scene.set_shown(shown, now),
            Ok(None) => {}
            Err(error) => eprintln!("overlays-rune: presentación protegida: {error}"),
        }
        // Only a design with Avisos de sesión touches the agenda file.
        if crate::calendar::wanted(self.document.layout()) {
            changed |= scene.set_calendar(crate::calendar::read(&self.layout, wall));
        }
        changed
    }
}

pub struct DataFeed {
    shared: Arc<Shared>,
    worker: Option<JoinHandle<()>>,
}
impl DataFeed {
    pub fn start(
        source: Source,
        path: PathBuf,
        appearance_path: Option<PathBuf>,
        hidden: bool,
        shared: Arc<Shared>,
    ) -> Result<Self, Box<dyn std::error::Error>> {
        let document = Document::open(path.clone())?;
        let presentation = Presentation::watch(&path)?;
        let appearance = appearance_path
            .as_ref()
            .map_or(MotionPolicy(false), |path| {
                vantare_ipc::motion_policy::load(path).unwrap_or_else(|error| {
                    eprintln!("overlays-rune: apariencia protegida: {error}");
                    MotionPolicy(false)
                })
            });
        let mut scene = Scene::new(
            document.layout().clone(),
            shared.access(),
            !hidden,
            appearance,
        );
        scene.refresh(Instant::now());
        let watched = Watched {
            layout: path.clone(),
            document,
            presentation,
            appearance_path,
            appearance,
        };
        let demand = DemandHandle::new(scene.requested());
        // Publicar antes del setup también respeta inicio oculto y EOF temprano.
        shared.publish_frames(Arc::new(scene.frames.clone()));
        match source {
            Source::Local => {
                let receiver = vantare_ipc::source::local_feed();
                Self::launch(
                    shared,
                    scene,
                    watched,
                    demand,
                    move |timeout| match receiver.recv_timeout(timeout) {
                        Ok(snapshot) => Ok(Some(Photo::full(snapshot))),
                        Err(_) if receiver.is_disconnected() => Err(()),
                        Err(_) => Ok(None),
                    },
                )
            }
            Source::Pipe(name) => {
                let name = name.map_or_else(vantare_ipc::default_pipe_name, Ok)?;
                let receiver = vantare_ipc::source::layout_feed(&name, demand.clone())?;
                Self::launch(
                    shared,
                    scene,
                    watched,
                    demand,
                    move |timeout| match receiver.recv_timeout(timeout) {
                        Ok(photo) => Ok(Some(photo)),
                        Err(_) if receiver.is_disconnected() => Err(()),
                        Err(_) => Ok(None),
                    },
                )
            }
        }
    }
    fn launch(
        shared: Arc<Shared>,
        mut scene: Scene,
        mut watched: Watched,
        demand: DemandHandle,
        mut next: impl FnMut(Duration) -> Result<Option<Photo>, ()> + Send + 'static,
    ) -> Result<Self, Box<dyn std::error::Error>> {
        let bus = shared.clone();
        let worker = std::thread::Builder::new()
            .name("rune-data".into())
            .spawn(move || {
                let mut observed = Instant::now();
                let mut requested = scene.requested();
                while bus.close_reason().is_none() {
                    let photo = match next(RECEIVE_INTERVAL) {
                        Ok(photo) => photo,
                        Err(()) => {
                            bus.close(CloseReason::SourceError);
                            break;
                        }
                    };
                    let now = Instant::now();
                    let mut changed = scene.set_access(bus.access(), now);
                    if now.saturating_duration_since(observed) >= DOCUMENT_INTERVAL {
                        observed = now;
                        changed |= watched.poll(
                            &mut scene,
                            now,
                            vantare_ipc::control::wall_ms().unwrap_or(0),
                        );
                    }
                    let wanted = scene.requested();
                    if wanted != requested {
                        demand.set(wanted.clone());
                        requested = wanted;
                    }
                    if let Some(photo) = photo {
                        changed |= receive(&mut scene, photo, now);
                    }
                    changed |= scene.publish_recording(now);
                    if changed {
                        bus.publish_frames(Arc::new(scene.frames.clone()));
                    }
                }
                // El receptor se destruye aquí: el transporte IPC cancela su propia E/S.
            })?;
        Ok(Self {
            shared,
            worker: Some(worker),
        })
    }
}
/// Una foto recibida. El aviso de grabación se lee ANTES del filtro de demanda
/// de `Scene::ingest`: una foto que no sirve a los widgets sigue avisando.
fn receive(scene: &mut Scene, photo: Photo, now: Instant) -> bool {
    let event = recording_notice::event_of(&photo);
    let noticed = scene.observe_recording(event, &photo.snapshot, now);
    scene.ingest(photo, now) | noticed
}

impl Drop for DataFeed {
    fn drop(&mut self) {
        self.shared.close(CloseReason::Window);
        if let Some(worker) = self.worker.take()
            && worker.join().is_err()
        {
            eprintln!("overlays-rune: lector de datos terminó con panic");
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::{
        fs,
        sync::atomic::{AtomicU64, Ordering},
    };
    fn directory() -> PathBuf {
        static NEXT: AtomicU64 = AtomicU64::new(0);
        let dir = std::env::temp_dir().join(format!(
            "rune-watch-{}-{}",
            std::process::id(),
            NEXT.fetch_add(1, Ordering::Relaxed)
        ));
        fs::create_dir(&dir).expect("own directory");
        dir
    }
    fn set_stamp(path: &std::path::Path, seconds: u64) {
        fs::File::options()
            .write(true)
            .open(path)
            .expect("fixture file")
            .set_modified(std::time::SystemTime::UNIX_EPOCH + Duration::from_secs(seconds))
            .expect("explicit stamp");
    }
    #[test]
    fn watching_preserves_bytes_and_explicit_empty_layout_and_recovers_after_invalid_edits() {
        let dir = directory();
        let path = dir.join("layout.json");
        let bytes = br#"{ "version": 1, "instances": [] }"#;
        fs::write(&path, bytes).expect("fixture");
        set_stamp(&path, 1);
        Presentation::show(&path).expect("old request");
        let document = Document::open(path.clone()).expect("document");
        let mut watched = Watched {
            document,
            presentation: Presentation::watch(&path).expect("presentation"),
            appearance_path: None,
            appearance: MotionPolicy(false),
            layout: path.clone(),
        };
        let now = Instant::now();
        let mut scene = Scene::new(
            watched.document.layout().clone(),
            crate::host::Access::LocalPreview,
            false,
            MotionPolicy(false),
        );
        assert!(!watched.poll(&mut scene, now, 0));
        assert!(!scene.frames.shown, "do not replay an old show request");
        assert_eq!(fs::read(&path).expect("unchanged"), bytes);
        Presentation::show(&path).expect("new request");
        assert!(watched.poll(&mut scene, now, 0));
        assert!(scene.frames.shown);
        fs::write(&path, b"{").expect("partial edit");
        set_stamp(&path, 2);
        assert!(!watched.poll(&mut scene, now, 0));
        assert!(scene.frames.layout.instances.is_empty());
        let complete = br#"{"version":1,"instances":[{"id":"relative","x":10,"y":20,"settings":{"kind":"relative"}}]}"#;
        fs::write(&path, complete).expect("completed edit");
        set_stamp(&path, 2);
        // Documento reintenta tras error aunque el FS conserve la misma marca.
        assert!(watched.poll(&mut scene, now, 0));
        assert_eq!(scene.frames.layout.instances.len(), 1);
        assert_eq!(fs::read(&path).expect("preserved"), complete);
        Presentation::hide(&path).expect("hide");
        assert!(watched.poll(&mut scene, now, 0));
        assert!(!scene.frames.shown);
        fs::remove_dir_all(dir).expect("cleanup own fixture");
    }
    fn relative_scene() -> Scene {
        let layout = vantare_ipc::layout::Layout::from_json(
            br#"{"version":1,"instances":[{"id":"relative","x":10,"y":20,"settings":{"kind":"relative"}}]}"#,
        )
        .expect("layout");
        Scene::new(
            layout,
            crate::host::Access::LocalPreview,
            true,
            MotionPolicy(false),
        )
    }
    /// Foto sintética de `ipc` con el aviso tal como lo entrega el suscriptor.
    fn photo(
        session: u64,
        sequence: u64,
        notice: Option<(u64, vantare_ipc::RecordingEventState)>,
    ) -> Photo {
        let mut snapshot = vantare_ipc::source::fixed();
        snapshot.sequence = sequence;
        snapshot.state.session.id = vantare_domain::SessionId(session);
        let mut photo = Photo::full(Arc::new(snapshot));
        photo.recording = notice.map(|(started_at_ms, state)| vantare_ipc::RecordingEvent {
            started_at_ms,
            state,
        });
        photo
    }
    fn shown(scene: &Scene) -> Option<recording_notice::Kind> {
        scene.frames.recording.map(|shown| shown.kind)
    }
    #[test]
    fn a_recording_notice_counts_even_in_a_photo_the_demand_filter_discards() {
        use vantare_ipc::RecordingEventState::Stopped;
        let now = Instant::now();
        let mut scene = relative_scene();
        let mut stopped = photo(1, 1, Some((5, Stopped)));
        stopped.demand = vantare_ipc::Demand::default();
        assert!(receive(&mut scene, stopped, now));
        assert!(
            scene.frames.photos.is_empty(),
            "la foto no cubre la demanda"
        );
        assert_eq!(shown(&scene), Some(recording_notice::Kind::Stopped));
        // Sin aviso una foto descartada no cambia nada.
        let mut plain = photo(1, 2, None);
        plain.demand = vantare_ipc::Demand::default();
        assert!(!receive(&mut scene, plain, now));
    }
    #[test]
    fn synthetic_ipc_photos_drive_the_notice_through_the_reader_step() {
        use recording_notice::Kind;
        use vantare_ipc::RecordingEventState::{Degraded, Stopped};
        let start = Instant::now();
        let at = |ms: u64| start + Duration::from_millis(ms);
        let mut scene = relative_scene();
        // Overlay que arranca tarde: la primera foto ya trae A y lo enseña.
        receive(&mut scene, photo(1, 1, Some((5, Degraded))), at(0));
        let first = scene.frames.recording.expect("A en la primera foto");
        assert_eq!(first.kind, Kind::Degraded);
        // Repetido en cada foto (100 fotos, 40 ms): no se alarga ni se reinicia.
        for sequence in 2..102 {
            receive(
                &mut scene,
                photo(1, sequence, Some((5, Degraded))),
                at(sequence * 40),
            );
            assert_eq!(scene.frames.recording.map(|s| s.since), Some(first.since));
        }
        // Caduca a los 6 s sin otra foto y no vuelve aunque siga llegando.
        assert!(scene.publish_recording(at(6000)));
        assert_eq!(shown(&scene), None);
        receive(&mut scene, photo(1, 200, Some((5, Degraded))), at(7000));
        assert_eq!(shown(&scene), None);
        // Desaparece del cable: la ausencia no hace nada.
        receive(&mut scene, photo(1, 201, None), at(8000));
        assert_eq!(shown(&scene), None);
        // B tras A: sale enseguida, 10 s.
        receive(&mut scene, photo(1, 202, Some((5, Stopped))), at(9000));
        assert_eq!(scene.frames.recording.map(|s| s.until), Some(at(19_000)));
        receive(&mut scene, photo(1, 203, Some((5, Stopped))), at(15_000));
        assert_eq!(scene.frames.recording.map(|s| s.since), Some(at(9000)));
        assert!(scene.publish_recording(at(19_000)));
        // Misma sesión: nada. Sesión nueva del juego: recordatorio de B.
        receive(&mut scene, photo(1, 204, Some((5, Stopped))), at(30_000));
        assert_eq!(shown(&scene), None);
        receive(&mut scene, photo(2, 205, Some((5, Stopped))), at(40_000));
        assert_eq!(shown(&scene), Some(Kind::Stopped));
        // Una sesión nueva sin aviso no recuerda nada.
        assert!(scene.publish_recording(at(50_000)));
        receive(&mut scene, photo(3, 206, None), at(60_000));
        assert_eq!(shown(&scene), None);
    }
    #[test]
    fn dropping_the_reader_joins_it_with_a_live_source_and_without_a_window() {
        let dir = directory();
        let path = dir.join("layout.json");
        let shared = Shared::new(true);
        let feed = DataFeed::start(Source::Local, path, None, true, shared.clone()).expect("feed");
        drop(feed);
        assert_eq!(shared.close_reason(), Some(CloseReason::Window));
        fs::remove_dir_all(dir).expect("cleanup own fixture");
    }
    #[test]
    fn invalid_appearance_at_start_uses_default_motion_without_aborting() {
        for bytes in [
            br#"{"reducedMotion":"invalid"}"#.to_vec(),
            br#"{"reducedMotion":true"#.to_vec(),
            format!(
                r#"{{"reducedMotion":true,"padding":"{}"}}"#,
                " ".repeat(16 * 1024)
            )
            .into_bytes(),
        ] {
            let dir = directory();
            let appearance = dir.join("appearance.json");
            fs::write(&appearance, bytes).expect("invalid appearance fixture");
            let bus = Shared::new(true);
            let feed = DataFeed::start(
                Source::Local,
                dir.join("layout.json"),
                Some(appearance),
                false,
                bus.clone(),
            )
            .expect("invalid appearance must not abort startup");
            let state = crate::host::State::new(bus.clone());
            let frames = state.frames.as_ref().expect("initial frames");
            assert!(!frames.reduced_motion);
            assert_eq!(bus.close_reason(), None);
            drop(feed);
            fs::remove_dir_all(dir).expect("cleanup own fixture");
        }
    }
    #[test]
    fn requested_pipe_photos_reach_the_retained_runtime_without_a_window() {
        let dir = directory();
        let path = dir.join("layout.json");
        fs::write(&path, br#"{"version":1,"instances":[{"id":"relative","x":10,"y":20,"settings":{"kind":"relative"}}]}"#).expect("layout");
        let name = format!("rune-data-test-{}", std::process::id());
        let mut publisher = vantare_ipc::Publisher::new(&name, |_| true).expect("test publisher");
        let bus = Shared::new(true);
        let (sent, wakes) = std::sync::mpsc::channel();
        bus.install_waker(Arc::new(move || {
            let _ = sent.send(());
        }));
        let feed = DataFeed::start(Source::Pipe(Some(name)), path, None, false, bus.clone())
            .expect("data feed");
        let deadline = Instant::now() + Duration::from_secs(3);
        while publisher.demand_source().mask() == 0 {
            assert!(Instant::now() < deadline, "requested handshake");
            // DemandSource no ofrece evento de cambio; sondeo del handshake a 5 ms en este test.
            std::thread::sleep(Duration::from_millis(5));
        }
        publisher
            .publish(Arc::new(vantare_ipc::source::fixed()))
            .expect("test photo");
        let mut runtime = rune::Runtime::new(
            crate::host::State::new(bus),
            crate::host::view,
            (1280.0, 720.0),
            rune::Env::new(true, 1.0),
        );
        runtime.poll = Some(crate::host::poll);
        loop {
            runtime.frame(0.0);
            if let Some(photo) = runtime
                .state
                .frames
                .as_ref()
                .and_then(|f| f.photos.get("relative"))
                .filter(|p| {
                    p.snapshot.state.source_state == vantare_domain::SourceState::Live
                        && !p.snapshot.state.cars.is_empty()
                })
            {
                assert_eq!(
                    photo.snapshot.state.source_state,
                    vantare_domain::SourceState::Live
                );
                assert!(photo.demand.contains(vantare_ipc::Signal::Cars));
                assert!(!photo.snapshot.state.cars.is_empty());
                break;
            }
            wakes
                .recv_timeout(deadline.saturating_duration_since(Instant::now()))
                .expect("explicit data wake");
        }
        drop(feed);
        drop(publisher);
        fs::remove_dir_all(dir).expect("cleanup own fixture");
    }
    #[test]
    fn the_pipe_notice_reaches_the_host_without_any_widget_through_the_minimum_demand() {
        let dir = directory();
        let path = dir.join("layout.json");
        fs::write(&path, br#"{"version":1,"instances":[]}"#).expect("diseño vacío");
        let name = format!("rune-recording-test-{}", std::process::id());
        let mut publisher = vantare_ipc::Publisher::new(&name, |_| true).expect("test publisher");
        let bus = Shared::new(true);
        let (sent, wakes) = std::sync::mpsc::channel();
        bus.install_waker(Arc::new(move || {
            let _ = sent.send(());
        }));
        let feed = DataFeed::start(Source::Pipe(Some(name)), path, None, false, bus.clone())
            .expect("data feed");
        let deadline = Instant::now() + Duration::from_secs(3);
        // Sin widgets solo la demanda mínima abre el canal.
        while publisher.demand_source().mask() == 0 {
            assert!(Instant::now() < deadline, "demanda mínima");
            // DemandSource no ofrece evento de cambio; sondeo del handshake a 5 ms en este test.
            std::thread::sleep(Duration::from_millis(5));
        }
        publisher.set_recording_event(Some(vantare_ipc::RecordingEvent {
            started_at_ms: 1_700_000_000_000,
            state: vantare_ipc::RecordingEventState::Stopped,
        }));
        publisher
            .publish(Arc::new(vantare_ipc::source::fixed()))
            .expect("test photo");
        let mut runtime = rune::Runtime::new(
            crate::host::State::new(bus),
            crate::host::view,
            (1280.0, 720.0),
            rune::Env::new(true, 1.0),
        );
        runtime.poll = Some(crate::host::poll);
        loop {
            runtime.frame(0.0);
            if let Some(shown) = runtime
                .state
                .frames
                .as_ref()
                .and_then(|frames| frames.recording)
            {
                assert_eq!(shown.kind, recording_notice::Kind::Stopped);
                break;
            }
            wakes
                .recv_timeout(deadline.saturating_duration_since(Instant::now()))
                .expect("explicit data wake");
        }
        drop(feed);
        drop(publisher);
        fs::remove_dir_all(dir).expect("cleanup own fixture");
    }
    #[test]
    fn the_agenda_appears_and_disappears_through_the_host_poll() {
        let dir = directory();
        let layout_path = dir.join("layout.json");
        fs::write(
            &layout_path,
            br#"{ "version": 2, "instances": [{"id":"avisos","x":0,"y":0,"settings":{"kind":"session-alerts"}}] }"#,
        )
        .expect("diseño");
        set_stamp(&layout_path, 1);
        let document = Document::open(layout_path.clone()).expect("document");
        let mut watched = Watched {
            document,
            presentation: Presentation::watch(&layout_path).expect("presentation"),
            appearance_path: None,
            appearance: MotionPolicy(false),
            layout: layout_path.clone(),
        };
        let now = Instant::now();
        let mut scene = Scene::new(
            watched.document.layout().clone(),
            crate::host::Access::LocalPreview,
            true,
            MotionPolicy(false),
        );
        let wall = 1_000_u64;
        // Sin agenda no hay eventos.
        assert!(!watched.poll(&mut scene, now, wall));
        assert!(scene.frames.calendar.is_empty());
        // Aparece la agenda con una carrera dentro de un minuto.
        let agenda = dir.join("session-alerts-feed.json");
        fs::write(
            &agenda,
            format!(
                r#"{{"version":1,"updatedAtMs":{wall},"events":[{{"id":"race","label":"Spa","startsAtMs":{}}}]}}"#,
                wall + 60_000
            ),
        )
        .expect("agenda");
        assert!(watched.poll(&mut scene, now, wall));
        assert_eq!(scene.frames.calendar.len(), 1);
        assert_eq!(scene.frames.calendar[0].label, "Spa");
        // Y desaparece: la lista vuelve a quedar vacía.
        fs::remove_file(&agenda).expect("borrar");
        assert!(watched.poll(&mut scene, now, wall));
        assert!(scene.frames.calendar.is_empty());
    }
}
