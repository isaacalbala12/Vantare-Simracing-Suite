//! Cliente de proceso: todo I/O fuera de adquisición; `DuckDB` no se enlaza aquí.

use std::io::{self, BufRead, BufReader, Write};
use std::path::{Path, PathBuf};
use std::process::{Child, ChildStdin, ChildStdout, Command, Stdio};
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::{Arc, Mutex, mpsc};
use std::thread::{self, JoinHandle};
use std::time::{Duration, Instant};

use super::series_close::{self, CloseLimits, CloseProbe, Closed, Deadline};
use super::{
    LapSummary, LossCause, MAX_ANALYZED_LAPS, MAX_CHUNK_BYTES, SeriesAnalysis, SeriesChunk,
    SeriesLosses, SessionEvent,
};
use arc_swap::ArcSwap;
use serde_json::{Value, json};

const SESSION_QUEUE: usize = 64;

#[derive(Default)]
struct SessionDelivery {
    enabled: AtomicBool,
    dropped: AtomicU64,
}

struct SessionPump {
    receiver: mpsc::Receiver<SessionEvent>,
    delivery: Arc<SessionDelivery>,
    pending: Option<SessionEvent>,
    confirmed_open: Option<SessionEvent>,
    resumed: bool,
    rejected_warned: bool,
    loss_warned: bool,
}

impl SessionPump {
    fn new(receiver: mpsc::Receiver<SessionEvent>, delivery: Arc<SessionDelivery>) -> Self {
        Self {
            receiver,
            delivery,
            pending: None,
            confirmed_open: None,
            resumed: false,
            rejected_warned: false,
            loss_warned: false,
        }
    }

    fn warn_loss(&mut self) {
        if !self.loss_warned && self.delivery.dropped.load(Ordering::Relaxed) > 0 {
            eprintln!("grabación: eventos de sesión descartados por cola llena/desconectada");
            self.loss_warned = true;
        }
    }

    fn drain(&mut self, pipe: &mut Pipe<impl Write, impl BufRead>) -> io::Result<()> {
        self.warn_loss();
        let limit = SESSION_QUEUE + usize::from(self.pending.is_some());
        for _ in 0..limit {
            if self.pending.is_none() {
                self.pending = self.receiver.try_recv().ok();
            }
            let Some(event) = self.pending.as_ref() else {
                break;
            };
            if !self.delivery.enabled.load(Ordering::Acquire) {
                self.pending = None;
                continue;
            }
            pipe.send(&event.command())?;
            let mut response = pipe.response()?;
            // Storage confirma los metadatos tras COMMIT. Resume normalmente
            // ya tiene la apertura. Si solicita la sesión, repetir su orden
            // original (el coche y la hora del tracker pueden haber cambiado).
            if self.resumed
                && !matches!(event, SessionEvent::Open { .. })
                && response == json!(["rejected", "missing"])
                && let Some(open) = &self.confirmed_open
                && session_key(open) == session_key(event)
            {
                pipe.send(&open.command())?;
                if pipe.response()? != open.acknowledgment() {
                    return Err(invalid("reapertura de sesión rechazada"));
                }
                pipe.send(&event.command())?;
                response = pipe.response()?;
            }
            if response == event.acknowledgment() {
                match event {
                    SessionEvent::Open { .. } => self.confirmed_open = self.pending.take(),
                    SessionEvent::Close { .. }
                        if self
                            .confirmed_open
                            .as_ref()
                            .is_some_and(|open| session_key(open) == session_key(event)) =>
                    {
                        self.confirmed_open = None;
                    }
                    _ => {}
                }
                self.pending = None;
                continue;
            }
            match response.as_array().map(Vec::as_slice) {
                Some([Value::String(kind), Value::String(reason)])
                    if kind == "unsupported" && reason == "meta" =>
                {
                    self.delivery.enabled.store(false, Ordering::Release);
                }
                Some([Value::String(kind), Value::String(reason)]) if kind == "rejected" => {
                    // Aviso, también tras relanzar: repetir la orden pendiente
                    // nunca da conflicto (storage ya la tiene igual) y uno
                    // posterior no pone en duda lo guardado.
                    if !self.rejected_warned {
                        eprintln!("grabación: evento de sesión rechazado: {reason}");
                        self.rejected_warned = true;
                    }
                }
                _ => return Err(invalid("ACK de sesión desconocido")),
            }
            self.pending = None;
        }
        Ok(())
    }
}

fn session_key(event: &SessionEvent) -> (u64, u64) {
    match *event {
        SessionEvent::Open { epoch, session, .. }
        | SessionEvent::Lap { epoch, session, .. }
        | SessionEvent::Close { epoch, session, .. } => (epoch, session),
    }
}

pub const MAX_STORAGE_PAGE_CHUNKS: usize = 16;
const MAX_RESPONSE_BYTES: usize = MAX_CHUNK_BYTES * MAX_STORAGE_PAGE_CHUNKS + 128;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct SeriesStorageState {
    pub watermark: u64,
    pub finished: bool,
    /// Conocido solo tras finish. EOF/caída conserva finished=false.
    pub attempted: u64,
}

impl SeriesStorageState {
    pub fn tail_lost(&self) -> Option<u64> {
        if self.finished {
            self.attempted.checked_sub(self.watermark)
        } else {
            None
        }
    }
}

/// Resúmenes del prefijo durable, latest-wins; no bloquean al consumidor.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct RecordedSeriesSummary {
    pub watermark: u64,
    pub active: Option<LapSummary>,
    pub recent: Vec<LapSummary>,
}

fn publish_analysis(
    latest: &ArcSwap<RecordedSeriesSummary>,
    analysis: &SeriesAnalysis,
    watermark: u64,
) {
    latest.store(Arc::new(RecordedSeriesSummary {
        watermark,
        active: analysis.active().cloned(),
        recent: analysis.recent().iter().cloned().collect(),
    }));
}

/// Las tuberías con storage. Genéricas solo para probar el pump con un storage
/// en memoria; en producto son las del proceso.
struct Pipe<W = ChildStdin, R = BufReader<ChildStdout>> {
    input: W,
    output: R,
    /// Respuestas completas leídas: el progreso que mira el cierre (#2871).
    progress: Arc<AtomicU64>,
}

impl<W: Write, R: BufRead> Pipe<W, R> {
    fn send(&mut self, command: &Value) -> io::Result<()> {
        let bytes = serde_json::to_vec(command)?;
        if bytes.len() > MAX_CHUNK_BYTES + 127 {
            return Err(invalid("petición fuera de límites"));
        }
        self.input.write_all(&bytes)?;
        self.input.write_all(b"\n")?;
        self.input.flush()
    }

    fn response(&mut self) -> io::Result<Value> {
        let mut bytes = Vec::new();
        io::Read::take(&mut self.output, (MAX_RESPONSE_BYTES + 1) as u64)
            .read_until(b'\n', &mut bytes)?;
        if bytes.is_empty() {
            return Err(io::Error::new(
                io::ErrorKind::BrokenPipe,
                "storage terminó sin respuesta",
            ));
        }
        if bytes.len() > MAX_RESPONSE_BYTES || bytes.last() != Some(&b'\n') {
            return Err(invalid("respuesta truncada o fuera de límites"));
        }
        self.progress.fetch_add(1, Ordering::Release);
        Ok(serde_json::from_slice(&bytes)?)
    }

    fn state(&mut self, kind: &str) -> io::Result<SeriesStorageState> {
        let value = self.response()?;
        let fields = value.as_array().ok_or_else(|| invalid("estado inválido"))?;
        match fields.as_slice() {
            [
                Value::String(name),
                watermark,
                Value::Bool(finished),
                attempted,
            ] if name == kind => {
                let state = SeriesStorageState {
                    watermark: watermark
                        .as_u64()
                        .ok_or_else(|| invalid("watermark inválido"))?,
                    finished: *finished,
                    attempted: attempted
                        .as_u64()
                        .ok_or_else(|| invalid("intentos inválidos"))?,
                };
                if state.finished && state.attempted < state.watermark {
                    return Err(invalid("estado inconsistente"));
                }
                Ok(state)
            }
            _ => Err(invalid("protocolo de estado desconocido")),
        }
    }

    fn page(&mut self, after: u64, limit: usize, watermark: u64) -> io::Result<Vec<SeriesChunk>> {
        if !(1..=MAX_STORAGE_PAGE_CHUNKS).contains(&limit) {
            return Err(invalid("página fuera de límites"));
        }
        self.send(&json!(["page", after, limit]))?;
        let response = self.response()?;
        let fields = response
            .as_array()
            .ok_or_else(|| invalid("página inválida"))?;
        let [Value::String(kind), Value::Array(values)] = fields.as_slice() else {
            return Err(invalid("página inválida"));
        };
        if kind != "page" || values.len() > limit {
            return Err(invalid("página desconocida o excesiva"));
        }
        let mut chunks = Vec::with_capacity(values.len());
        let mut previous = after;
        for value in values {
            let chunk = SeriesChunk::from_bytes(&serde_json::to_vec(value)?)?;
            if chunk.index <= previous || chunk.index > watermark {
                return Err(invalid("página fuera del prefijo confirmado"));
            }
            previous = chunk.index;
            chunks.push(chunk);
        }
        Ok(chunks)
    }

    /// Una orden y, solo si hay pérdidas, su motivo: storage lo guarda en la
    /// misma transacción (#2916).
    fn order(&mut self, name: &str, value: Value, cause: Option<LossCause>) -> io::Result<()> {
        let mut command = vec![Value::from(name), value];
        command.extend(cause.map(|cause| Value::from(cause.name())));
        self.send(&Value::Array(command))
    }

    fn append(&mut self, chunk: &SeriesChunk, cause: Option<LossCause>) -> io::Result<u64> {
        let value: Value = serde_json::from_slice(&chunk.to_bytes()?)?;
        self.order("append", value, cause)?;
        let value = self.response()?;
        match value.as_array().map(Vec::as_slice) {
            Some([Value::String(kind), index]) if kind == "ack" => {
                let watermark = index.as_u64().ok_or_else(|| invalid("ACK inválido"))?;
                if watermark < chunk.index {
                    return Err(invalid("ACK anterior al chunk"));
                }
                Ok(watermark)
            }
            _ => Err(invalid("ACK desconocido")),
        }
    }
}

struct Process {
    child: Child,
    pipe: Option<Pipe>,
}

impl Process {
    fn spawn(executable: &Path, database: &Path, mode: Option<&str>) -> io::Result<Self> {
        let mut command = Command::new(executable);
        command
            .arg(database)
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::inherit());
        if let Some(mode) = mode {
            command.arg(mode);
        }
        #[cfg(windows)]
        {
            use std::os::windows::process::CommandExt as _;
            command.creation_flags(0x0800_0000); // CREATE_NO_WINDOW: helper bajo demanda.
        }
        let child = command.spawn()?;
        let mut process = Self { child, pipe: None };
        let input = process
            .child
            .stdin
            .take()
            .ok_or_else(|| invalid("stdin ausente"))?;
        let output = BufReader::new(
            process
                .child
                .stdout
                .take()
                .ok_or_else(|| invalid("stdout ausente"))?,
        );
        process.pipe = Some(Pipe {
            input,
            output,
            progress: Arc::default(),
        });
        Ok(process)
    }

    fn pipe(&mut self) -> io::Result<&mut Pipe> {
        self.pipe
            .as_mut()
            .ok_or_else(|| invalid("pipes pertenecen al worker"))
    }

    fn abort(&mut self) -> io::Result<()> {
        if self.child.try_wait()?.is_none() {
            self.child.kill()?;
            self.child.wait()?;
        }
        Ok(())
    }
}

impl Drop for Process {
    fn drop(&mut self) {
        if let Err(error) = self.abort() {
            eprintln!("cerrar storage: {error}");
        }
    }
}

/// Un receptor, un hilo de entrega y un proceso SQL. Start nunca espera ready.
/// El propietario debe parar adquisición y flush antes de llamar finish.
pub struct SeriesWorker {
    process: Arc<Mutex<Process>>,
    finish: mpsc::Sender<Option<u64>>,
    done: mpsc::Receiver<io::Result<SeriesStorageState>>,
    thread: Option<JoinHandle<()>>,
    analysis: Arc<ArcSwap<RecordedSeriesSummary>>,
    failed: Arc<AtomicBool>,
    cancelled: Arc<AtomicBool>,
    session_events: mpsc::SyncSender<SessionEvent>,
    session_delivery: Arc<SessionDelivery>,
    progress: Arc<AtomicU64>,
    health: Arc<StorageHealth>,
    pub(crate) database: Arc<ArcSwap<PathBuf>>,
}

/// Resultado de `close`: cómo terminó y el último prefijo confirmado por ACK.
#[derive(Debug)]
pub struct SeriesClose {
    pub closed: Closed,
    pub analysis: Arc<RecordedSeriesSummary>,
}

impl SeriesWorker {
    pub fn start(
        executable: &Path,
        database: &Path,
        receiver: mpsc::Receiver<SeriesChunk>,
    ) -> io::Result<Self> {
        Self::start_mode(
            executable,
            database,
            receiver,
            false,
            SeriesLosses::default(),
        )
    }

    /// DB nueva; como start, no espera ready ni SQL en el hilo del Core.
    pub fn start_new(
        executable: &Path,
        database: &Path,
        receiver: mpsc::Receiver<SeriesChunk>,
    ) -> io::Result<Self> {
        Self::start_mode(
            executable,
            database,
            receiver,
            true,
            SeriesLosses::default(),
        )
    }

    /// Como `start_new`, anotando con cada avance por qué se perdió lo que
    /// falte (#2916). `losses` es el de la suscripción de `receiver`; sin él
    /// las pérdidas se guardan como de motivo desconocido.
    pub fn start_new_attributed(
        executable: &Path,
        database: &Path,
        receiver: mpsc::Receiver<SeriesChunk>,
        losses: SeriesLosses,
    ) -> io::Result<Self> {
        Self::start_mode(executable, database, receiver, true, losses)
    }

    fn start_mode(
        executable: &Path,
        database: &Path,
        receiver: mpsc::Receiver<SeriesChunk>,
        create: bool,
        losses: SeriesLosses,
    ) -> io::Result<Self> {
        let mut process = Process::spawn(executable, database, create.then_some("--create"))?;
        let mut pipe = process
            .pipe
            .take()
            .ok_or_else(|| invalid("pipes ausentes"))?;
        let progress = Arc::clone(&pipe.progress);
        let process = Arc::new(Mutex::new(process));
        let child = Arc::clone(&process);
        let executable = executable.to_owned();
        let database = database.to_owned();
        let (finish, control) = mpsc::channel();
        let (result, done) = mpsc::channel();
        let (session_events, event_receiver) = mpsc::sync_channel(SESSION_QUEUE);
        let session_delivery = Arc::new(SessionDelivery {
            enabled: AtomicBool::new(true),
            dropped: AtomicU64::new(0),
        });
        let mut sessions = SessionPump::new(event_receiver, Arc::clone(&session_delivery));
        let health = Arc::new(StorageHealth::default());
        let storage_health = Arc::clone(&health);
        let analysis = Arc::new(ArcSwap::from_pointee(RecordedSeriesSummary::default()));
        let summaries = Arc::clone(&analysis);
        let failed = Arc::new(AtomicBool::new(false));
        let failure = Arc::clone(&failed);
        let cancelled = Arc::new(AtomicBool::new(false));
        let cancellation = Arc::clone(&cancelled);
        let current_database = Arc::new(ArcSwap::from_pointee(database.clone()));
        let recording_database = current_database.clone();
        let task = thread::Builder::new()
            .name("series-storage".into())
            .spawn(move || {
                let outcome = (|| {
                    let mut ready = pipe.state("ready");
                    if create {
                        ready = retry_creation(
                            &child,
                            &mut pipe,
                            &executable,
                            &database,
                            &cancellation,
                            &recording_database,
                            ready,
                        );
                    }
                    let mut pump = Pump::new(
                        &receiver,
                        &control,
                        &summaries,
                        &mut sessions,
                        Instant::now(),
                    )?;
                    pump.losses = losses;
                    let path = recording_database.load_full();
                    let mut storage = LiveStorage {
                        process: &child,
                        executable: &executable,
                        database: &path,
                        new_database: create,
                        cancelled: &cancellation,
                    };
                    let mut now = Instant::now;
                    pump.initialize(&mut pipe, &mut storage, &storage_health, ready, &mut now)?;
                    pump.run(
                        &mut pipe,
                        &mut storage,
                        &storage_health,
                        now,
                        &mut io::stderr(),
                    )
                })();
                sessions.warn_loss();
                failure.store(outcome.is_err(), Ordering::Release);
                // El propietario puede haber agotado su plazo; no hay receptor que avisar.
                if result.send(outcome).is_err() {
                    eprintln!("propietario de series ya no recibe cierre");
                }
            })?;
        Ok(Self {
            process,
            finish,
            done,
            thread: Some(task),
            analysis,
            failed,
            cancelled,
            session_events,
            session_delivery,
            progress,
            health,
            database: current_database,
        })
    }

    /// Nunca espera al helper ni a un hueco en la cola.
    pub fn try_session_event(&self, event: SessionEvent) -> bool {
        if !self.session_events_enabled() {
            return false;
        }
        if self.session_events.try_send(event).is_ok() {
            return true;
        }
        self.session_delivery
            .dropped
            .fetch_add(1, Ordering::Relaxed);
        false
    }

    pub fn session_events_dropped(&self) -> u64 {
        self.session_delivery.dropped.load(Ordering::Relaxed)
    }

    pub fn session_events_enabled(&self) -> bool {
        self.session_delivery.enabled.load(Ordering::Acquire)
    }

    /// Solo chunks cuyo ACK se recibió; la cola volátil no cuenta como durable.
    pub fn watermark(&self) -> u64 {
        self.analysis.load().watermark
    }

    pub fn analysis(&self) -> Arc<RecordedSeriesSummary> {
        self.analysis.load_full()
    }

    pub fn failed(&self) -> bool {
        self.failed.load(Ordering::Acquire)
    }

    pub fn relaunches(&self) -> u64 {
        self.health.relaunches.load(Ordering::Acquire)
    }

    pub fn down(&self) -> bool {
        self.health.down.load(Ordering::Acquire)
    }

    /// Storage se ha caído alguna vez en esta grabación, siga caído o no.
    pub fn interrupted(&self) -> bool {
        self.health.interrupted()
    }

    /// Respuestas completas de storage hasta ahora (también tras recrear el
    /// proceso al crear la base): el progreso que mira `close` (#2871).
    pub fn responses(&self) -> u64 {
        self.progress.load(Ordering::Acquire)
    }

    #[cfg(all(test, windows))]
    pub(crate) fn kill_for_test(&self) {
        self.process
            .lock()
            .expect("proceso")
            .child
            .kill()
            .expect("matar helper real");
    }

    /// Plazo fijo para todo el cierre; error si storage no sale a tiempo.
    pub fn finish(
        self,
        attempted: u64,
        timeout: Duration,
    ) -> io::Result<(SeriesStorageState, Arc<RecordedSeriesSummary>)> {
        let close = self.close(attempted, CloseLimits::fixed(timeout), |_| {});
        match close.closed {
            Closed::Clean(state) => Ok((state, close.analysis)),
            Closed::ConfirmedUnclosed(_, error) | Closed::Unconfirmed(error) => Err(error),
        }
    }

    /// Cierre por progreso (#2871): `on_confirmed` corre en cuanto `finished`
    /// está en disco. Si hay que dejar de esperar, `Drop` mata a storage: lo
    /// confirmado por ACK sigue en la base (`DuckDB` lo conserva en su WAL).
    #[must_use]
    pub fn close(
        mut self,
        attempted: u64,
        limits: CloseLimits,
        on_confirmed: impl FnOnce(&SeriesStorageState),
    ) -> SeriesClose {
        let mut probe = LiveClose(&mut self);
        // Toma la referencia antes de pedir finish: el pump puede arrancar
        // el reemplazo en cuanto se despierta para atenderlo.
        let deadline = Deadline::new(limits, Instant::now(), probe.progress());
        let closed = if limits.stall.is_zero() || limits.cap.is_zero() {
            Closed::Unconfirmed(io::Error::new(
                io::ErrorKind::TimedOut,
                "plazo de cierre agotado",
            ))
        } else if probe.0.finish.send(Some(attempted)).is_err() {
            Closed::Unconfirmed(io::Error::new(
                io::ErrorKind::BrokenPipe,
                "worker terminó antes de finish",
            ))
        } else {
            series_close::run(&mut probe, &mut Instant::now, deadline, on_confirmed)
        };
        SeriesClose {
            closed,
            analysis: self.analysis.load_full(),
        }
    }
}

/// El cierre real: el hilo del pump y el proceso de storage.
struct LiveClose<'a>(&'a mut SeriesWorker);

impl CloseProbe for LiveClose<'_> {
    fn progress(&self) -> u64 {
        self.0.health.close_progress(&self.0.progress)
    }

    fn confirmation(&mut self, wait: Duration) -> Option<io::Result<SeriesStorageState>> {
        let result = match self.0.done.recv_timeout(wait) {
            Ok(result) => result,
            Err(mpsc::RecvTimeoutError::Timeout) => return None,
            Err(mpsc::RecvTimeoutError::Disconnected) => Err(io::Error::new(
                io::ErrorKind::BrokenPipe,
                "worker de storage no confirmó cierre",
            )),
        };
        // El pump ya entregó su resultado: el hilo termina sin esperar a nadie.
        if let Some(task) = self.0.thread.take()
            && task.join().is_err()
        {
            return Some(Err(io::Error::other("worker de storage panicked")));
        }
        Some(result)
    }

    fn exit(&mut self, wait: Duration) -> Option<io::Result<()>> {
        let status = self
            .0
            .process
            .lock()
            .unwrap_or_else(std::sync::PoisonError::into_inner)
            .child
            .try_wait();
        match status {
            Ok(Some(status)) if status.success() => Some(Ok(())),
            Ok(Some(_)) => Some(Err(io::Error::other("storage terminó con error"))),
            Ok(None) => {
                thread::sleep(wait);
                None
            }
            Err(error) => Some(Err(error)),
        }
    }
}

impl Drop for SeriesWorker {
    fn drop(&mut self) {
        self.cancelled.store(true, Ordering::Release);
        // Cancelar también si el pump solo está esperando al productor.
        if self.finish.send(None).is_err() { /* El pump ya terminó. */ }
        // Cerrar pipes del hijo desbloquea read/write del pump, incluso sin ACK.
        if let Err(error) = self
            .process
            .lock()
            .unwrap_or_else(std::sync::PoisonError::into_inner)
            .abort()
        {
            eprintln!("parar worker de series: {error}");
        }
        if let Some(task) = self.thread.take()
            && task.join().is_err()
        {
            eprintln!("worker de series panicked al parar");
        }
    }
}

const IDLE_PROBE: Duration = Duration::from_secs(1);

#[derive(Default)]
struct Relaunch {
    attempts: u32,
    writing_since: Option<Instant>,
}

impl Relaunch {
    fn delay(&mut self) -> Option<Duration> {
        self.writing_since = None;
        if self.attempts >= 3 {
            return None;
        }
        // 250, 500 y 1000 ms. El tope de 2 s es parte de la política aprobada,
        // pero con tres intentos no llega a actuar.
        let delay = Duration::from_millis(250 * (1 << self.attempts)).min(Duration::from_secs(2));
        self.attempts += 1;
        Some(delay)
    }

    fn written(&mut self, now: Instant) {
        let since = *self.writing_since.get_or_insert(now);
        if now.duration_since(since) >= Duration::from_secs(60) {
            self.attempts = 0;
        }
    }
}

#[derive(Default)]
struct StorageHealth {
    replacement_starts: AtomicU64,
    relaunches: AtomicU64,
    down: AtomicBool,
}

impl StorageHealth {
    fn close_progress(&self, responses: &AtomicU64) -> u64 {
        responses.load(Ordering::Acquire) + self.replacement_starts.load(Ordering::Acquire)
    }

    /// Nunca vuelve a `false`: los relanzamientos se acumulan en la grabación
    /// (el contador de intentos de `Relaunch` es otro y sí se reinicia).
    fn interrupted(&self) -> bool {
        // `down` primero: quien lo lee ya en `false` ve el relanzamiento contado.
        self.down.load(Ordering::Acquire) || self.relaunches.load(Ordering::Acquire) > 0
    }
}

trait PumpStorage<W, R> {
    /// `confirmed` es el último bloque confirmado por storage.
    fn replace(&mut self, pipe: &mut Pipe<W, R>, confirmed: u64) -> io::Result<()>;
    fn probe(&mut self) -> io::Result<()>;

    fn receive(
        &mut self,
        receiver: &mpsc::Receiver<SeriesChunk>,
    ) -> Result<SeriesChunk, mpsc::RecvTimeoutError> {
        receiver.recv_timeout(Duration::from_millis(20))
    }

    fn wait(
        &mut self,
        control: &mpsc::Receiver<Option<u64>>,
        delay: Duration,
    ) -> Result<Option<u64>, mpsc::RecvTimeoutError> {
        control.recv_timeout(delay)
    }
}

struct LiveStorage<'a> {
    process: &'a Mutex<Process>,
    executable: &'a Path,
    database: &'a Path,
    /// La base la crea esta grabación: puede no haber llegado a existir.
    new_database: bool,
    cancelled: &'a AtomicBool,
}

/// Modo del relanzamiento (#3004). Solo se vuelve a crear una base nueva de la
/// que no hay nada confirmado y cuyo nombre sigue libre; `--create` publica la
/// base completa sin reemplazar nunca nada. En la duda se reanuda, que tampoco
/// inicializa: con algo guardado, una base ausente sigue siendo un fallo.
fn relaunch_mode(new_database: bool, confirmed: u64, database: &Path) -> &'static str {
    let absent = || {
        std::fs::symlink_metadata(database)
            .is_err_and(|error| error.kind() == io::ErrorKind::NotFound)
    };
    if new_database && confirmed == 0 && absent() {
        "--create"
    } else {
        "--resume"
    }
}

impl PumpStorage<ChildStdin, BufReader<ChildStdout>> for LiveStorage<'_> {
    fn replace(&mut self, pipe: &mut Pipe, confirmed: u64) -> io::Result<()> {
        let mut process = lock_for_relaunch(self.process, self.cancelled)?;
        // El hijo anterior aún podría tener la base abierta tras romper un pipe.
        process.abort()?;
        // El nombre se mira con el hijo anterior ya parado.
        let mode = relaunch_mode(self.new_database, confirmed, self.database);
        let mut replacement = Process::spawn(self.executable, self.database, Some(mode))?;
        let mut next = replacement
            .pipe
            .take()
            .ok_or_else(|| invalid("pipes ausentes"))?;
        next.progress = Arc::clone(&pipe.progress);
        *pipe = next;
        *process = replacement;
        Ok(())
    }

    fn probe(&mut self) -> io::Result<()> {
        let mut process = self
            .process
            .lock()
            .map_err(|_| invalid("proceso envenenado"))?;
        if process.child.try_wait()?.is_some() {
            return Err(io::Error::new(
                io::ErrorKind::BrokenPipe,
                "storage salió en reposo",
            ));
        }
        Ok(())
    }
}

fn lock_for_relaunch<'a, T>(
    process: &'a Mutex<T>,
    cancellation: &AtomicBool,
) -> io::Result<std::sync::MutexGuard<'a, T>> {
    let guard = process.lock().map_err(|_| invalid("proceso envenenado"))?;
    if cancellation.load(Ordering::Acquire) {
        return Err(cancelled());
    }
    Ok(guard)
}

fn cancelled() -> io::Error {
    io::Error::new(io::ErrorKind::Interrupted, "grabación cancelada")
}

/// Solo una tubería rota o cerrada. Un fallo propio de storage (disco lleno,
/// base incoherente, bloque distinto) también llega así, porque storage sale: se
/// reintenta hasta agotar la política. `InvalidData` es lo que detecta el Core.
fn can_relaunch(error: &io::Error) -> bool {
    matches!(
        error.kind(),
        io::ErrorKind::BrokenPipe | io::ErrorKind::UnexpectedEof
    )
}

struct Pump<'a> {
    receiver: &'a mpsc::Receiver<SeriesChunk>,
    control: &'a mpsc::Receiver<Option<u64>>,
    latest: &'a ArcSwap<RecordedSeriesSummary>,
    sessions: &'a mut SessionPump,
    analysis: SeriesAnalysis,
    watermark: u64,
    chunk: Option<SeriesChunk>,
    append_started: bool,
    closing: Option<u64>,
    close_relaunched: bool,
    policy: Relaunch,
    next_probe: Instant,
    /// Motivos de lo que descarta el productor (#2916).
    losses: SeriesLosses,
}

impl<'a> Pump<'a> {
    fn new(
        receiver: &'a mpsc::Receiver<SeriesChunk>,
        control: &'a mpsc::Receiver<Option<u64>>,
        latest: &'a ArcSwap<RecordedSeriesSummary>,
        sessions: &'a mut SessionPump,
        now: Instant,
    ) -> io::Result<Self> {
        Ok(Self {
            receiver,
            control,
            latest,
            sessions,
            analysis: SeriesAnalysis::new(MAX_ANALYZED_LAPS)?,
            watermark: 0,
            chunk: None,
            append_started: false,
            closing: None,
            close_relaunched: false,
            policy: Relaunch::default(),
            next_probe: now + IDLE_PROBE,
            losses: SeriesLosses::default(),
        })
    }

    // Solo al abrir por primera vez. Una reconexión conserva el análisis y el
    // bloque en vuelo, aun si el helper llegó al COMMIT antes de perder el ACK.
    fn load(
        &mut self,
        pipe: &mut Pipe<impl Write, impl BufRead>,
        ready: SeriesStorageState,
    ) -> io::Result<()> {
        while self.watermark < ready.watermark {
            let page = pipe.page(self.watermark, MAX_STORAGE_PAGE_CHUNKS, ready.watermark)?;
            if page.is_empty() {
                return Err(invalid("prefijo incompleto al reanudar"));
            }
            for chunk in page {
                self.analysis.consume(&chunk)?;
                self.watermark = chunk.index;
            }
        }
        publish_analysis(self.latest, &self.analysis, self.watermark);
        Ok(())
    }

    fn initialize<W: Write, R: BufRead>(
        &mut self,
        pipe: &mut Pipe<W, R>,
        storage: &mut impl PumpStorage<W, R>,
        health: &StorageHealth,
        mut ready: io::Result<SeriesStorageState>,
        now: &mut impl FnMut() -> Instant,
    ) -> io::Result<()> {
        loop {
            match ready.and_then(|state| self.load(pipe, state)) {
                Err(error) if can_relaunch(&error) => {
                    ready = Ok(self.recover(pipe, storage, health, now, error)?);
                }
                outcome => return outcome,
            }
        }
    }

    fn run<W: Write, R: BufRead>(
        &mut self,
        pipe: &mut Pipe<W, R>,
        storage: &mut impl PumpStorage<W, R>,
        health: &StorageHealth,
        mut now: impl FnMut() -> Instant,
        log: &mut impl Write,
    ) -> io::Result<SeriesStorageState> {
        loop {
            match self.drive(pipe, storage, &mut now, log) {
                Err(error) if can_relaunch(&error) => {
                    self.recover(pipe, storage, health, &mut now, error)?;
                }
                outcome => return outcome,
            }
        }
    }

    fn recover<W: Write, R: BufRead>(
        &mut self,
        pipe: &mut Pipe<W, R>,
        storage: &mut impl PumpStorage<W, R>,
        health: &StorageHealth,
        now: &mut impl FnMut() -> Instant,
        mut error: io::Error,
    ) -> io::Result<SeriesStorageState> {
        health.down.store(true, Ordering::Release);
        self.losses.down();
        loop {
            self.check_control()?;
            if self.closing.is_none() {
                let Some(delay) = self.policy.delay() else {
                    return Err(error);
                };
                match storage.wait(self.control, delay) {
                    Ok(Some(attempted)) => self.closing = Some(attempted),
                    Ok(None) | Err(mpsc::RecvTimeoutError::Disconnected) => return Err(cancelled()),
                    Err(mpsc::RecvTimeoutError::Timeout) => self.check_control()?,
                }
            }
            if self.closing.is_some() {
                if self.close_relaunched {
                    return Err(error);
                }
                self.close_relaunched = true;
            }
            match storage.replace(pipe, self.watermark).and_then(|()| {
                // El reemplazo ya arrancó. Su primera respuesta solo llega tras
                // reabrir la base. El tope absoluto del cierre sigue corriendo.
                health.replacement_starts.fetch_add(1, Ordering::Release);
                pipe.state("ready")
            }) {
                Ok(ready) => {
                    if ready.finished || ready.watermark < self.watermark {
                        return Err(invalid(
                            "ready contradice el prefijo de grabación confirmado",
                        ));
                    }
                    self.sessions.resumed = true;
                    self.next_probe = now() + IDLE_PROBE;
                    self.losses.resumed();
                    health.relaunches.fetch_add(1, Ordering::Release);
                    health.down.store(false, Ordering::Release);
                    return Ok(ready);
                }
                Err(next) if can_relaunch(&next) => error = next,
                Err(next) => return Err(next),
            }
        }
    }

    fn check_control(&mut self) -> io::Result<()> {
        match self.control.try_recv() {
            Ok(Some(attempted)) => self.closing = Some(attempted),
            Ok(None) | Err(mpsc::TryRecvError::Disconnected) => return Err(cancelled()),
            Err(mpsc::TryRecvError::Empty) => {}
        }
        Ok(())
    }

    fn append(
        &mut self,
        pipe: &mut Pipe<impl Write, impl BufRead>,
        now: &mut impl FnMut() -> Instant,
    ) -> io::Result<()> {
        if let Some(chunk) = &self.chunk {
            self.append_started = true;
            // Se calcula en cada envío, también al reenviar tras relanzar.
            let confirmed = pipe.append(chunk, self.losses.before(chunk.index))?;
            self.losses.answered();
            if chunk.index > self.watermark {
                self.analysis.consume(chunk)?;
            }
            self.watermark = confirmed;
            self.chunk = None;
            self.append_started = false;
            self.policy.written(now());
            publish_analysis(self.latest, &self.analysis, self.watermark);
        }
        Ok(())
    }

    fn drive<W: Write, R: BufRead>(
        &mut self,
        pipe: &mut Pipe<W, R>,
        storage: &mut impl PumpStorage<W, R>,
        now: &mut impl FnMut() -> Instant,
        log: &mut impl Write,
    ) -> io::Result<SeriesStorageState> {
        loop {
            self.check_control()?;
            // Las órdenes laterales en cola no adelantan al append sin ACK.
            if self.append_started {
                self.append(pipe, now)?;
            }
            self.sessions.drain(pipe)?;
            self.append(pipe, now)?;
            if let Some(attempted) = self.closing {
                // El productor se detuvo antes de pedir el cierre.
                while let Ok(chunk) = self.receiver.try_recv() {
                    self.chunk = Some(chunk);
                    self.append(pipe, now)?;
                }
                // Incluye la cola final: todo lo descartado hasta `attempted`.
                let cause = self.losses.before(attempted.saturating_add(1));
                return finish_storage(pipe, self.watermark, attempted, cause, log);
            }
            match storage.receive(self.receiver) {
                Ok(chunk) => self.chunk = Some(chunk),
                Err(mpsc::RecvTimeoutError::Timeout) => {
                    self.losses.caught_up();
                    let current = now();
                    if current >= self.next_probe {
                        storage.probe()?;
                        self.next_probe = current + IDLE_PROBE;
                    }
                }
                Err(mpsc::RecvTimeoutError::Disconnected) => {
                    return Err(io::Error::new(
                        io::ErrorKind::Interrupted,
                        "productor terminó sin finish",
                    ));
                }
            }
        }
    }
}

fn finish_storage(
    pipe: &mut Pipe<impl Write, impl BufRead>,
    watermark: u64,
    attempted: u64,
    cause: Option<LossCause>,
    log: &mut impl Write,
) -> io::Result<SeriesStorageState> {
    pipe.order("finish", attempted.into(), cause)?;
    let state = pipe.state("finished")?;
    // #2905: lo confirmado no puede quedar por detrás del último ACK
    // ni hablar de otros intentos que los pedidos.
    if state.watermark < watermark || state.attempted != attempted {
        return Err(invalid("finished contradice lo confirmado o lo pedido"));
    }
    // El fallo de stop no invalida la confirmación durable (#2884).
    match pipe.send(&json!(["stop"])) {
        Err(error) if state.finished => {
            writeln!(log, "cierre de grabación: stop no enviado: {error}").ok();
        }
        sent => sent?,
    }
    Ok(state)
}

const MAX_CREATE_RETRIES: u128 = 3;
const EXIT_STATUS_TIMEOUT: Duration = Duration::from_millis(100);

// Solo antes del primer ready, nunca tras consumir índices del productor.
fn retry_creation(
    child: &Mutex<Process>,
    pipe: &mut Pipe,
    executable: &Path,
    database: &Path,
    cancellation: &AtomicBool,
    current_database: &ArcSwap<PathBuf>,
    mut ready: io::Result<SeriesStorageState>,
) -> io::Result<SeriesStorageState> {
    for attempt in 1..=MAX_CREATE_RETRIES {
        if ready.is_ok() {
            break;
        }
        if !ready
            .as_ref()
            .is_err_and(|error| error.kind() == io::ErrorKind::BrokenPipe)
        {
            break;
        }
        let mut process = child.lock().map_err(|_| invalid("proceso envenenado"))?;
        if cancellation.load(Ordering::Acquire) {
            return Err(io::Error::new(
                io::ErrorKind::Interrupted,
                "grabación cancelada",
            ));
        }
        let deadline = Instant::now() + EXIT_STATUS_TIMEOUT;
        let status = loop {
            if let Some(status) = process.child.try_wait()? {
                break Some(status);
            }
            if Instant::now() >= deadline {
                break None;
            }
            thread::sleep(Duration::from_millis(1));
        };
        if status.is_none_or(|status| status.code() != Some(3)) {
            break;
        }
        let path = database.with_file_name(format!(
            "series-{}-{}.duckdb",
            std::time::SystemTime::now()
                .duration_since(std::time::UNIX_EPOCH)
                .map_err(io::Error::other)?
                .as_nanos()
                + attempt,
            std::process::id()
        ));
        *process = Process::spawn(executable, &path, Some("--create"))?;
        current_database.store(Arc::new(path));
        let progress = Arc::clone(&pipe.progress);
        *pipe = process
            .pipe
            .take()
            .ok_or_else(|| invalid("pipes ausentes"))?;
        // El cierre sigue leyendo el mismo contador tras recrear el proceso.
        pipe.progress = progress;
        drop(process);
        ready = pipe.state("ready");
    }
    ready
}

/// Consultas históricas read-only, fuera de adquisición. Un proceso por lector.
/// Opening/queries son síncronos; no llamarlos desde Core ni renderizado.
pub struct SeriesReader {
    process: Process,
    state: SeriesStorageState,
}

impl SeriesReader {
    pub fn open(executable: &Path, database: &Path) -> io::Result<Self> {
        let mut process = Process::spawn(executable, database, Some("--read-only"))?;
        let state = process.pipe()?.state("ready")?;
        Ok(Self { process, state })
    }

    pub fn state(&self) -> SeriesStorageState {
        self.state
    }

    pub fn page(&mut self, after: u64, limit: usize) -> io::Result<Vec<SeriesChunk>> {
        self.process
            .pipe()?
            .page(after, limit, self.state.watermark)
    }

    pub fn analyze(&mut self, retention: usize) -> io::Result<SeriesAnalysis> {
        let mut analysis = SeriesAnalysis::new(retention)?;
        let mut after = 0;
        loop {
            let page = self.page(after, MAX_STORAGE_PAGE_CHUNKS)?;
            if page.is_empty() {
                break;
            }
            for chunk in page {
                analysis.consume(&chunk)?;
                after = chunk.index;
            }
        }
        if after != self.state.watermark {
            return Err(invalid("histórico incompleto frente al watermark"));
        }
        Ok(analysis)
    }
}

fn invalid(message: &'static str) -> io::Error {
    io::Error::new(io::ErrorKind::InvalidData, message)
}

#[cfg(all(test, windows))]
mod poison_tests {
    use super::*;

    #[test]
    fn drop_reaps_child_and_unblocks_reader_even_with_poisoned_process_mutex() {
        use std::os::windows::process::CommandExt;
        let mut child = Command::new("pwsh")
            .args([
                "-NoProfile",
                "-NonInteractive",
                "-Command",
                "[Console]::In.ReadToEnd() | Out-Null",
            ])
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::null())
            .creation_flags(0x0800_0000)
            .spawn()
            .expect("hijo real esperando EOF");
        let mut pipe = Pipe {
            input: child.stdin.take().expect("stdin"),
            output: BufReader::new(child.stdout.take().expect("stdout")),
            progress: Arc::default(),
        };
        let process = Arc::new(Mutex::new(Process { child, pipe: None }));
        let (finish, _control) = mpsc::channel();
        let (_result, done) = mpsc::channel();
        // El reader conserva stdin abierto mientras espera ready: solo matar
        // al hijo puede desbloquearlo. El hijo no emite ninguna respuesta.
        let task = thread::spawn(move || {
            let _response = pipe.state("ready");
        });
        let worker = SeriesWorker {
            process: Arc::clone(&process),
            finish,
            done,
            thread: Some(task),
            analysis: Arc::new(ArcSwap::from_pointee(RecordedSeriesSummary::default())),
            failed: Arc::new(AtomicBool::new(false)),
            cancelled: Arc::new(AtomicBool::new(false)),
            session_events: mpsc::sync_channel(SESSION_QUEUE).0,
            session_delivery: Arc::new(SessionDelivery::default()),
            progress: Arc::default(),
            health: Arc::default(),
            database: Arc::new(ArcSwap::from_pointee(PathBuf::new())),
        };
        let poisoned = Arc::clone(&process);
        assert!(
            thread::spawn(move || {
                let _guard = poisoned.lock().expect("mutex aún sano");
                panic!("envenenamiento deliberado");
            })
            .join()
            .is_err()
        );
        assert!(process.is_poisoned());
        let (closed, completion) = mpsc::channel();
        let dropper = thread::spawn(move || {
            drop(worker);
            closed.send(()).expect("confirmar Drop");
        });
        let outcome = completion.recv_timeout(Duration::from_secs(5));
        if outcome.is_err() {
            // Limpiar también en la regresión: no dejar un hijo/hilo bloqueado
            // al fallar la prueba. Esta guarda no convierte el timeout en éxito.
            process
                .lock()
                .unwrap_or_else(std::sync::PoisonError::into_inner)
                .abort()
                .expect("limpieza de emergencia");
        }
        dropper.join().expect("Drop sin panic");
        assert!(outcome.is_ok(), "Drop se quedó esperando con el hijo vivo");
        assert!(
            process
                .lock()
                .unwrap_or_else(std::sync::PoisonError::into_inner)
                .child
                .try_wait()
                .expect("estado del hijo")
                .is_some()
        );
    }
}

#[cfg(test)]
mod relaunch_mode_tests {
    use super::relaunch_mode;
    use std::path::Path;

    #[test]
    fn only_a_new_database_with_nothing_confirmed_and_a_free_name_is_created_again() {
        let existing = Path::new(env!("CARGO_MANIFEST_DIR")).join("Cargo.toml");
        let absent = existing.with_file_name("no-existe.duckdb");
        assert_eq!(relaunch_mode(true, 0, &absent), "--create");
        // Publicada sin bloques, o cualquier cosa con ese nombre: no se toca.
        assert_eq!(relaunch_mode(true, 0, &existing), "--resume");
        // Con algo confirmado, aunque el archivo falte, nunca una base vacía.
        assert_eq!(relaunch_mode(true, 1, &absent), "--resume");
        assert_eq!(relaunch_mode(true, 1, &existing), "--resume");
        // Un consumidor que no pidió crear sigue como antes.
        assert_eq!(relaunch_mode(false, 0, &absent), "--resume");
    }

    /// #3021: no poder consultar el nombre no demuestra que esté libre.
    #[test]
    fn a_name_that_cannot_be_queried_is_resumed() {
        // Un byte nulo falla sin depender de permisos. Un archivo usado como
        // carpeta no sirve: Windows lo da como «no encontrado».
        let unreadable = Path::new("grabacion .duckdb");
        let error = std::fs::symlink_metadata(unreadable).expect_err("ruta imposible");
        assert_ne!(error.kind(), std::io::ErrorKind::NotFound);
        assert_eq!(relaunch_mode(true, 0, unreadable), "--resume");
    }
}

#[cfg(all(test, windows))]
#[path = "series_session_transport_tests.rs"]
mod session_transport_tests;
#[cfg(test)]
#[path = "series_stop_tests.rs"]
pub(super) mod stop_tests;
