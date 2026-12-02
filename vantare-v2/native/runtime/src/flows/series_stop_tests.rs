//! El final del pump contra un storage en memoria que muere donde diga el
//! guion (#2884, caso B). Sin proceso ni reloj.
use super::*;
use std::io::Cursor;

/// Guion de un storage falso.
#[derive(Clone, Copy)]
pub(crate) struct FakeStorage {
    /// Sus respuestas, una por línea; al agotarse, fin de salida.
    pub answers: &'static str,
    /// Orden al recibir la cual ya no se le puede escribir más.
    pub dies_on: Option<&'static str>,
    pub exits_with_error: bool,
}

/// Causa que da la tubería rota del falso.
const BROKEN: &str = "tubería rota por el storage falso";

/// Intentos que pide el Core al cerrar.
const REQUESTED: u64 = 4;

/// Un bloque pendiente confirmado hasta 2 y `finished` en 3: valores distintos
/// para ver de dónde sale cada número.
const FINISHED: &str = concat!(r#"["ack",2]"#, "\n", r#"["finished",3,true,4]"#, "\n");

struct Input {
    dies_on: Option<&'static str>,
    dead: bool,
    received: Vec<u8>,
}

impl Write for Input {
    fn write(&mut self, bytes: &[u8]) -> io::Result<usize> {
        self.dead |= self
            .dies_on
            .is_some_and(|name| bytes.starts_with(format!("[\"{name}\"").as_bytes()));
        if self.dead {
            return Err(io::Error::new(io::ErrorKind::BrokenPipe, BROKEN));
        }
        self.received.extend_from_slice(bytes);
        Ok(bytes.len())
    }

    fn flush(&mut self) -> io::Result<()> {
        Ok(())
    }
}

struct Pumped {
    outcome: io::Result<SeriesStorageState>,
    /// Órdenes que storage llegó a recibir.
    received: String,
    log: String,
    analysis: Arc<RecordedSeriesSummary>,
}

/// El productor deja un bloque pendiente (índice 2) y pide cerrar.
fn pump_against(storage: FakeStorage) -> Pumped {
    let mut pipe = fake_pipe(storage);
    let (chunks, receiver) = mpsc::channel();
    chunks.send(pending_chunk()).expect("bloque pendiente");
    let (finish, control) = mpsc::channel();
    finish.send(Some(REQUESTED)).expect("pedir cierre");
    let (_events, event_receiver) = mpsc::sync_channel(1);
    let mut sessions = SessionPump::new(event_receiver, Arc::default());
    let latest = ArcSwap::from_pointee(RecordedSeriesSummary::default());
    let ready = SeriesStorageState {
        watermark: 0,
        finished: false,
        attempted: 0,
    };
    let mut log = Vec::new();
    let start = Instant::now();
    let outcome =
        Pump::new(&receiver, &control, &latest, &mut sessions, start).and_then(|mut pump| {
            pump.load(&mut pipe, ready)?;
            pump.drive(&mut pipe, &mut Script::default(), &mut || start, &mut log)
        });
    Pumped {
        outcome,
        received: String::from_utf8(pipe.input.received).expect("órdenes UTF-8"),
        log: String::from_utf8(log).expect("registro UTF-8"),
        analysis: latest.load_full(),
    }
}

fn pending_chunk() -> SeriesChunk {
    SeriesChunk::from_bytes(
        concat!(
            r#"["vantare.series-chunk.v1",2,1,0,"#,
            r#"["vantare.player-lap.v1",7,0,7,0,null,false,"#,
            r#"[[1,[1,0.0],[1,0.0],[1,50.0],[1,0.75],[1,0.0]]]]]"#
        )
        .as_bytes(),
    )
    .expect("bloque de prueba")
}

/// Ya ha contestado y salido cuando se le mira.
struct Exited {
    outcome: Option<io::Result<SeriesStorageState>>,
    with_error: bool,
}

impl series_close::CloseProbe for Exited {
    fn progress(&self) -> u64 {
        0
    }

    fn confirmation(&mut self, _: Duration) -> Option<io::Result<SeriesStorageState>> {
        self.outcome.take()
    }

    fn exit(&mut self, _: Duration) -> Option<io::Result<()>> {
        Some(if self.with_error {
            Err(io::Error::other("storage terminó con error"))
        } else {
            Ok(())
        })
    }
}

/// El pump real y la espera de cierre real contra el storage falso.
pub(crate) fn close_against(
    storage: FakeStorage,
    publish: &mut dyn FnMut(&SeriesStorageState),
) -> SeriesClose {
    let pumped = pump_against(storage);
    let start = Instant::now();
    let closed = series_close::run(
        &mut Exited {
            outcome: Some(pumped.outcome),
            with_error: storage.exits_with_error,
        },
        // Instante fijo: el falso contesta a la primera.
        &mut || start,
        Deadline::new(CloseLimits::PRODUCT, start, 0),
        publish,
    );
    SeriesClose {
        closed,
        analysis: pumped.analysis,
    }
}

fn storage(answers: &'static str, dies_on: Option<&'static str>) -> FakeStorage {
    FakeStorage {
        answers,
        dies_on,
        exits_with_error: false,
    }
}

#[test]
fn a_stop_that_cannot_be_sent_after_finished_is_only_logged() {
    let pumped = pump_against(storage(FINISHED, Some("stop")));
    assert_eq!(
        pumped.outcome.expect("grabación terminada"),
        SeriesStorageState {
            watermark: 3,
            finished: true,
            attempted: 4,
        }
    );
    assert!(pumped.received.ends_with("[\"finish\",4]\n"));
    // Una sola línea, con la causa.
    assert_eq!(pumped.log.lines().count(), 1, "{}", pumped.log);
    assert!(pumped.log.contains(BROKEN), "{}", pumped.log);
}

#[test]
fn a_healthy_storage_still_receives_stop_and_nothing_is_logged() {
    let pumped = pump_against(storage(FINISHED, None));
    assert_eq!(pumped.outcome.expect("cierre sano").watermark, 3);
    assert!(
        pumped.received.ends_with("[\"finish\",4]\n[\"stop\"]\n"),
        "{}",
        pumped.received
    );
    assert!(pumped.log.is_empty(), "{}", pumped.log);
}

#[test]
fn storage_gone_before_answering_finished_is_still_an_error() {
    let only_ack = concat!(r#"["ack",2]"#, "\n");
    // No llega a recibir `finish`, o lo recibe y sale sin contestar.
    for dies_on in [Some("finish"), Some("stop"), None] {
        let pumped = pump_against(storage(only_ack, dies_on));
        let error = pumped.outcome.expect_err("sin finished");
        assert_eq!(error.kind(), io::ErrorKind::BrokenPipe, "{dies_on:?}");
        assert!(pumped.log.is_empty(), "{}", pumped.log);
        assert_eq!(pumped.analysis.watermark, 2);
    }
}

#[test]
fn an_unreadable_finished_never_becomes_complete() {
    // Cortada, otro nombre, sin forma de estado, cifras o coherencia mal.
    for answers in [
        concat!(r#"["ack",2]"#, "\n", r#"["finished",3,true,4]"#),
        concat!(r#"["ack",2]"#, "\n", r#"["status",3,true,4]"#, "\n"),
        concat!(r#"["ack",2]"#, "\n", r#"["finished",3,true]"#, "\n"),
        concat!(r#"["ack",2]"#, "\n", r#"["finished","3",true,4]"#, "\n"),
        concat!(r#"["ack",2]"#, "\n", r#"["finished",5,true,4]"#, "\n"),
        concat!(r#"["ack",2]"#, "\n", "basura\n"),
    ] {
        let pumped = pump_against(storage(answers, Some("stop")));
        let error = pumped.outcome.expect_err(answers);
        assert_eq!(error.kind(), io::ErrorKind::InvalidData, "{answers}");
        assert!(pumped.log.is_empty(), "{answers}: {}", pumped.log);
    }
}

#[test]
fn a_finished_answer_that_says_not_finished_keeps_the_stop_error() {
    let answers = concat!(r#"["ack",2]"#, "\n", r#"["finished",3,false,4]"#, "\n");
    let pumped = pump_against(storage(answers, Some("stop")));
    let error = pumped.outcome.expect_err("finished=false no confirma nada");
    assert_eq!(error.kind(), io::ErrorKind::BrokenPipe);
    assert!(pumped.log.is_empty(), "{}", pumped.log);
}

#[test]
fn a_finished_behind_the_last_ack_or_for_other_attempts_is_not_confirmed() {
    // #2905: ACK 2 y cierre pedido con 4 intentos.
    for answers in [
        // Watermark anterior al último ACK.
        concat!(r#"["ack",2]"#, "\n", r#"["finished",1,true,4]"#, "\n"),
        // Menos y más intentos de los pedidos.
        concat!(r#"["ack",2]"#, "\n", r#"["finished",3,true,3]"#, "\n"),
        concat!(r#"["ack",2]"#, "\n", r#"["finished",3,true,5]"#, "\n"),
    ] {
        // Con storage sano y con el que se va antes de `stop`.
        for dies_on in [None, Some("stop")] {
            let pumped = pump_against(storage(answers, dies_on));
            let error = pumped.outcome.expect_err(answers);
            assert_eq!(error.kind(), io::ErrorKind::InvalidData, "{answers}");
            assert!(pumped.log.is_empty(), "{answers}: {}", pumped.log);
            assert_eq!(pumped.analysis.watermark, 2, "{answers}");
        }
    }
}

#[test]
fn a_finished_exactly_at_the_last_ack_is_confirmed() {
    let answers = concat!(r#"["ack",2]"#, "\n", r#"["finished",2,true,4]"#, "\n");
    for dies_on in [None, Some("stop")] {
        let pumped = pump_against(storage(answers, dies_on));
        assert_eq!(
            pumped.outcome.expect("igual al último ACK"),
            SeriesStorageState {
                watermark: 2,
                finished: true,
                attempted: 4,
            },
            "{dies_on:?}"
        );
    }
}

#[path = "series_loss_pump_tests.rs"]
mod loss_pump;

type FakePipe = Pipe<Input, FakeOutput>;

struct FakeOutput {
    bytes: Cursor<&'static [u8]>,
    before_ready: Option<Box<dyn FnOnce() -> io::Result<()>>>,
}

impl io::Read for FakeOutput {
    fn read(&mut self, buf: &mut [u8]) -> io::Result<usize> {
        let bytes = self.fill_buf()?;
        let read = std::cmp::min(buf.len(), bytes.len());
        buf[..read].copy_from_slice(&bytes[..read]);
        self.consume(read);
        Ok(read)
    }
}

impl BufRead for FakeOutput {
    fn fill_buf(&mut self) -> io::Result<&[u8]> {
        if let Some(before_ready) = self.before_ready.take() {
            before_ready()?;
        }
        self.bytes.fill_buf()
    }

    fn consume(&mut self, amount: usize) {
        self.bytes.consume(amount);
    }
}

type BeforeReady = Box<dyn FnOnce(&AtomicU64) -> io::Result<()>>;

#[derive(Default)]
struct Script {
    replacements: std::collections::VecDeque<FakeStorage>,
    before_ready: Option<BeforeReady>,
    health: Arc<StorageHealth>,
    previous: Vec<String>,
    /// El último bloque confirmado que el pump da a cada relanzamiento.
    confirmed: Vec<u64>,
    waits: Vec<Duration>,
    finish: Option<mpsc::Sender<Option<u64>>>,
    finish_on_replace: bool,
    wait_action: WaitAction,
    idle_crash: bool,
    probes: usize,
    receives: usize,
    cancelled: AtomicBool,
    during_wait: Option<Box<dyn FnOnce()>>,
    /// Uno por cada petición de bloque, antes de contestarla.
    during_receive: std::collections::VecDeque<Box<dyn FnOnce()>>,
}

#[derive(Default)]
enum WaitAction {
    #[default]
    Timeout,
    Drop,
    CancelRace,
}

impl PumpStorage<Input, FakeOutput> for Script {
    fn replace(&mut self, pipe: &mut FakePipe, confirmed: u64) -> io::Result<()> {
        self.confirmed.push(confirmed);
        let process = Mutex::new(());
        let _guard = lock_for_relaunch(&process, &self.cancelled)?;
        let next = self
            .replacements
            .pop_front()
            .expect("relanzamiento inesperado");
        self.previous
            .push(String::from_utf8(std::mem::take(&mut pipe.input.received)).unwrap());
        let progress = Arc::clone(&pipe.progress);
        *pipe = fake_pipe(next);
        pipe.progress = Arc::clone(&progress);
        if let Some(before_ready) = self.before_ready.take() {
            pipe.output.before_ready = Some(Box::new(move || before_ready(&progress)));
        }
        if self.finish_on_replace {
            self.finish.take().unwrap().send(Some(REQUESTED)).unwrap();
        }
        Ok(())
    }

    fn probe(&mut self) -> io::Result<()> {
        self.probes += 1;
        if std::mem::take(&mut self.idle_crash) {
            return Err(io::Error::new(io::ErrorKind::BrokenPipe, BROKEN));
        }
        panic!("sonda inesperada");
    }

    fn receive(
        &mut self,
        receiver: &mpsc::Receiver<SeriesChunk>,
    ) -> Result<SeriesChunk, mpsc::RecvTimeoutError> {
        self.receives += 1;
        assert!(self.receives < 16, "el pump dejó de avanzar");
        if let Some(callback) = self.during_receive.pop_front() {
            callback();
        }
        receiver.try_recv().map_err(|error| match error {
            mpsc::TryRecvError::Empty => mpsc::RecvTimeoutError::Timeout,
            mpsc::TryRecvError::Disconnected => mpsc::RecvTimeoutError::Disconnected,
        })
    }

    fn wait(
        &mut self,
        control: &mpsc::Receiver<Option<u64>>,
        delay: Duration,
    ) -> Result<Option<u64>, mpsc::RecvTimeoutError> {
        self.waits.push(delay);
        if let Some(callback) = self.during_wait.take() {
            callback();
        }
        match self.wait_action {
            WaitAction::Drop => {
                self.finish.take().unwrap().send(None).unwrap();
                control.recv_timeout(delay)
            }
            WaitAction::CancelRace => {
                self.cancelled.store(true, Ordering::Release);
                Err(mpsc::RecvTimeoutError::Timeout)
            }
            WaitAction::Timeout => Err(mpsc::RecvTimeoutError::Timeout),
        }
    }
}

fn fake_pipe(script: FakeStorage) -> FakePipe {
    Pipe {
        input: Input {
            dies_on: script.dies_on,
            dead: false,
            received: Vec::new(),
        },
        output: FakeOutput {
            bytes: Cursor::new(script.answers.as_bytes()),
            before_ready: None,
        },
        progress: Arc::default(),
    }
}

const READY: &str = "[\"ready\",0,false,0]\n";

struct Recovered {
    result: io::Result<SeriesStorageState>,
    commands: Vec<String>,
    script: Script,
    watermark: u64,
    gap: Option<bool>,
}

fn recover_against(
    first: FakeStorage,
    mut script: Script,
    chunks: Vec<SeriesChunk>,
    events: Vec<SessionEvent>,
    already_closing: bool,
) -> Recovered {
    let (sender, receiver) = mpsc::channel();
    for chunk in chunks {
        sender.send(chunk).unwrap();
    }
    let (finish, control) = mpsc::channel();
    if already_closing {
        finish.send(Some(REQUESTED)).unwrap();
    }
    script.finish = Some(finish.clone());
    let (queue, events_rx) = mpsc::sync_channel(SESSION_QUEUE);
    for event in events {
        queue.send(event).unwrap();
    }
    let delivery = Arc::new(SessionDelivery {
        enabled: AtomicBool::new(true),
        ..SessionDelivery::default()
    });
    let mut sessions = SessionPump::new(events_rx, delivery);
    let latest = ArcSwap::from_pointee(RecordedSeriesSummary::default());
    let time = Instant::now();
    let mut elapsed = Duration::ZERO;
    let mut pipe = fake_pipe(first);
    let mut pump = Pump::new(&receiver, &control, &latest, &mut sessions, time).unwrap();
    let health = Arc::clone(&script.health);
    let result = pump.run(
        &mut pipe,
        &mut script,
        &health,
        || {
            elapsed += IDLE_PROBE;
            time + elapsed
        },
        &mut Vec::new(),
    );
    let mut commands = std::mem::take(&mut script.previous);
    commands.push(String::from_utf8(pipe.input.received).unwrap());
    Recovered {
        result,
        commands,
        script,
        watermark: latest.load().watermark,
        gap: latest.load().active.as_ref().map(|lap| lap.gap),
    }
}

/// Storage cae en el primer bloque, vuelve y escribe bien durante más de un
/// minuto de reloj inyectado. `observe` recibe lo que vería el Core en cada
/// lectura del reloj. Devuelve los relanzamientos, los intentos aún gastados y
/// lo que vería el Core al final.
pub(crate) fn outage_then_a_good_minute(mut observe: impl FnMut(bool)) -> (u64, u32, bool) {
    const STEP: Duration = Duration::from_secs(61);
    let (sender, receiver) = mpsc::channel();
    for index in 1..=3 {
        let mut chunk = pending_chunk();
        chunk.index = index;
        chunk.lost_before = 0;
        for _ in 1..index {
            chunk.offset += 1;
            chunk.block.samples[0].sequence += 1;
        }
        sender.send(chunk).unwrap();
    }
    drop(sender); // Sin más bloques el pump sale solo.
    let (_finish, control) = mpsc::channel();
    let (_events, events) = mpsc::sync_channel(SESSION_QUEUE);
    let mut sessions = SessionPump::new(events, Arc::new(SessionDelivery::default()));
    let latest = ArcSwap::from_pointee(RecordedSeriesSummary::default());
    let answers = "[\"ready\",0,false,0]\n[\"ack\",1]\n[\"ack\",2]\n[\"ack\",3]\n";
    let mut script = Script {
        replacements: [storage(answers, None)].into(),
        ..Script::default()
    };
    let mut pipe = fake_pipe(storage("", None));
    let time = Instant::now();
    let mut elapsed = Duration::ZERO;
    let mut pump = Pump::new(&receiver, &control, &latest, &mut sessions, time).unwrap();
    let health = StorageHealth::default();
    let end = pump.run(
        &mut pipe,
        &mut script,
        &health,
        || {
            observe(health.interrupted());
            elapsed += STEP;
            time + elapsed
        },
        &mut Vec::new(),
    );
    assert_eq!(end.unwrap_err().kind(), io::ErrorKind::Interrupted);
    assert_eq!(latest.load().watermark, 3, "tres bloques confirmados");
    assert!(!health.down.load(Ordering::Acquire));
    (
        health.relaunches.load(Ordering::Acquire),
        pump.policy.attempts,
        health.interrupted(),
    )
}

#[test]
fn a_committed_append_without_ack_is_replayed_once_with_no_paging() {
    let mut first = pending_chunk();
    first.index = 1;
    first.lost_before = 0;
    let mut second = pending_chunk();
    second.offset += 1;
    second.lost_before = 0;
    second.block.samples[0].sequence += 1;
    let run = recover_against(
        storage("[\"ack\",1]\n", None),
        Script {
            replacements: [storage(
                "[\"ready\",2,false,0]\n[\"ack\",2]\n[\"finished\",2,true,4]\n",
                None,
            )]
            .into(),
            finish_on_replace: true,
            ..Script::default()
        },
        vec![first, second],
        vec![],
        false,
    );
    assert!(run.result.unwrap().finished);
    // #3021: con un ACK recibido, el relanzamiento sabe que hay un bloque.
    assert_eq!(run.script.confirmed, [1]);
    assert_eq!(run.watermark, 2);
    assert_eq!(run.gap, Some(false));
    let replay: Vec<_> = run.commands[1].lines().collect();
    assert_eq!(run.commands[0].lines().last().unwrap(), replay[0]);
    assert_eq!(replay.len(), 3);
    assert!(replay[0].starts_with("[\"append\","));
    assert!(replay[1].starts_with("[\"finish\","));
    assert_eq!(run.script.waits, [Duration::from_millis(250)]);
}

#[test]
fn there_are_three_attempts_and_only_sixty_seconds_of_good_writes_resets_them() {
    let run = recover_against(
        storage("", None),
        Script {
            replacements: [storage("", None); 3].into(),
            ..Script::default()
        },
        vec![pending_chunk()],
        vec![],
        false,
    );
    assert_eq!(run.result.unwrap_err().kind(), io::ErrorKind::BrokenPipe);
    assert_eq!(run.commands.len(), 4);
    assert_eq!(run.script.confirmed, [0; 3]);
    let delays = [250, 500, 1000].map(Duration::from_millis);
    assert_eq!(run.script.waits, delays);
    let start = Instant::now();
    let mut policy = Relaunch::default();
    assert_eq!(policy.delay(), Some(delays[0]));
    policy.written(start);
    policy.written(start + Duration::from_secs(59));
    assert_eq!(policy.attempts, 1);
    policy.written(start + Duration::from_secs(60));
    assert_eq!(policy.delay(), Some(delays[0]));
}

#[test]
fn invalid_ready_is_final_even_with_restarts_available() {
    for ready in [
        "[\"ready\",1,false,0]\n[\"ack\",3]\n[\"finished\",3,true,4]\n",
        "[\"ready\",2,true,2]\n[\"ack\",3]\n[\"finished\",3,true,4]\n",
    ] {
        let first = pending_chunk();
        let mut second = pending_chunk();
        second.index += 1;
        second.offset += 1;
        second.lost_before = 0;
        second.block.samples[0].sequence += 1;
        let run = recover_against(
            storage("[\"ack\",2]\n", None),
            Script {
                replacements: [storage(ready, None)].into(),
                finish_on_replace: true,
                ..Script::default()
            },
            vec![first, second],
            vec![],
            false,
        );
        assert_eq!(run.result.unwrap_err().kind(), io::ErrorKind::InvalidData);
        assert_eq!(run.watermark, 2);
        assert_eq!(run.commands[1], "");
    }
}

#[test]
fn drop_interrupts_backoff_and_invalid_data_never_enters_it() {
    let dropped = recover_against(
        storage("", None),
        Script {
            wait_action: WaitAction::Drop,
            ..Script::default()
        },
        vec![pending_chunk()],
        vec![],
        false,
    );
    assert_eq!(
        dropped.result.unwrap_err().kind(),
        io::ErrorKind::Interrupted
    );
    assert_eq!(dropped.commands.len(), 1);
    assert_eq!(dropped.script.waits, [Duration::from_millis(250)]);

    let invalid = recover_against(
        storage("[\"wrong-ack\"]\n", None),
        Script::default(),
        vec![pending_chunk()],
        vec![],
        false,
    );
    assert_eq!(
        invalid.result.unwrap_err().kind(),
        io::ErrorKind::InvalidData
    );
    assert_eq!(invalid.script.waits, []);
}

#[test]
fn closing_restarts_once_immediately_even_when_the_replacement_also_dies() {
    let run = recover_against(
        storage("[\"ack\",1]\n", None),
        Script {
            replacements: [storage("[\"ready\",1,false,0]\n", None)].into(),
            ..Script::default()
        },
        close_chunks(),
        vec![],
        true,
    );
    assert_eq!(run.result.unwrap_err().kind(), io::ErrorKind::BrokenPipe);
    assert_eq!(run.watermark, 1);
    assert_eq!(run.commands.len(), 2);
    assert_eq!(run.script.waits, []);
}

fn close_chunks() -> Vec<SeriesChunk> {
    (1..=4)
        .map(|index| {
            let mut chunk = pending_chunk();
            chunk.index = index;
            chunk.offset += usize::try_from(index - 1).unwrap();
            chunk.lost_before = 0;
            chunk.block.samples[0].sequence += index - 1;
            chunk
        })
        .collect()
}

fn close_during_reopen(replaced_at: u64, ready_at: u64) -> Recovered {
    let second = Duration::from_secs;
    let start = Instant::now();
    let mut deadline = series_close::Deadline::new(CloseLimits::PRODUCT, start, 1);
    let health = Arc::new(StorageHealth::default());
    let observed = Arc::clone(&health);
    let before_ready = move |responses: &AtomicU64| {
        // Un ACK previo, luego la caída con el segundo bloque en vuelo.
        // Avanza el reloj al arrancar y hasta el instante anterior a `ready`.
        // Durante ese intervalo no llega ninguna respuesta.
        assert_eq!(responses.load(Ordering::Acquire), 1);
        for at in replaced_at..=ready_at {
            deadline.check(start + second(at), observed.close_progress(responses))?;
        }
        Ok(())
    };
    recover_against(
        storage("[\"ack\",1]\n", None),
        Script {
            replacements: [storage(
                concat!(
                    "[\"ready\",1,false,0]\n",
                    "[\"ack\",2]\n[\"ack\",3]\n[\"ack\",4]\n",
                    "[\"finished\",4,true,4]\n"
                ),
                None,
            )]
            .into(),
            before_ready: Some(Box::new(before_ready)),
            health,
            ..Script::default()
        },
        close_chunks(),
        vec![],
        true,
    )
}

#[test]
fn a_replacement_makes_progress_before_ready_and_closes_with_all_blocks() {
    // Arranca a los 3 s, responde a los 11: sin contar el arranque, vence a los 10.
    let run = close_during_reopen(3, 11);
    assert_eq!(
        run.result.unwrap(),
        SeriesStorageState {
            watermark: REQUESTED,
            finished: true,
            attempted: REQUESTED,
        }
    );
    assert_eq!(run.watermark, REQUESTED);
}

#[test]
fn a_replacement_stuck_before_ready_times_out_with_the_confirmed_prefix() {
    // Tras arrancar no hay más avance. Vence justo a los 12 s por inactividad.
    assert!(close_during_reopen(2, 11).result.is_ok());
    let stalled = close_during_reopen(2, 12);
    assert_eq!(stalled.result.unwrap_err().kind(), io::ErrorKind::TimedOut);
    assert_eq!(stalled.watermark, 1);
    assert_eq!(stalled.commands[1], "");
}

#[test]
fn a_replacement_cannot_extend_the_cap_even_after_late_progress() {
    // El margen renovado llegaría a los 16 s, pero el cierre se corta a los 15.
    assert!(close_during_reopen(6, 14).result.is_ok());
    let capped = close_during_reopen(6, 15);
    assert_eq!(capped.result.unwrap_err().kind(), io::ErrorKind::TimedOut);
    assert_eq!(capped.watermark, 1);
}

#[test]
fn a_replacement_that_never_starts_is_not_progress() {
    let run = recover_against(
        storage("", None),
        Script {
            cancelled: AtomicBool::new(true),
            ..Script::default()
        },
        vec![pending_chunk()],
        vec![],
        true,
    );
    assert_eq!(run.result.unwrap_err().kind(), io::ErrorKind::Interrupted);
    assert_eq!(run.script.health.close_progress(&AtomicU64::default()), 0);
    assert_eq!(run.commands.len(), 1);
}

#[test]
fn idle_child_death_is_probed_and_recovered_without_any_chunk() {
    let run = recover_against(
        storage("", None),
        Script {
            replacements: [storage(
                concat!("[\"ready\",0,false,0]\n", "[\"finished\",0,true,4]\n"),
                None,
            )]
            .into(),
            finish_on_replace: true,
            idle_crash: true,
            ..Script::default()
        },
        vec![],
        vec![],
        false,
    );
    assert!(run.result.unwrap().finished);
    assert_eq!(run.script.probes, 1);
    assert_eq!(run.commands[0], "");
}

fn session_open() -> SessionEvent {
    SessionEvent::Open {
        epoch: 1,
        session: 2,
        kind: "race",
        kind_text: String::new(),
        track_name: "Spa".into(),
        vehicle: "coche original".into(),
        class_name: "GT3".into(),
        started_at_ms: 100,
    }
}

fn session_lap() -> SessionEvent {
    SessionEvent::Lap {
        epoch: 1,
        session: 2,
        car: 4,
        lap: 1,
        official_ms: Some(100_000),
        sector_ms: None,
    }
}

#[test]
fn missing_session_is_reopened_with_original_fields_before_retrying_the_lap() {
    use crate::core::Core;
    use vantare_domain::{CarId, SessionId};

    let mut core = Core::new(1);
    let mut tracker = super::super::SessionTracker::default();
    let mut photo = super::super::series_feed_tests::photo(1, 0);
    photo.state.session.id = SessionId(2);
    photo.state.cars[0].vehicle = "coche original".into();
    core.observe(photo).unwrap();
    let events = tracker.observe(&core.snapshot(), 100);
    let [open] = events.as_slice() else {
        panic!("apertura inicial")
    };
    let mut changed = super::super::series_feed_tests::photo(2, 0);
    changed.state.session.id = SessionId(2);
    changed.state.cars[0].id = CarId(4);
    changed.state.cars[0].vehicle = "coche nuevo".into();
    changed.state.player.as_mut().unwrap().car = CarId(4);
    core.observe(changed).unwrap();
    assert!(tracker.observe(&core.snapshot(), 200).is_empty());
    let first = storage("[\"ack-session\",\"open\",1,2]\n", None);
    let resumed = storage(
        concat!(
            "[\"ready\",0,false,0]\n",
            "[\"rejected\",\"missing\"]\n",
            "[\"ack-session\",\"open\",1,2]\n",
            "[\"ack-lap\",1,2,4,1]\n",
            "[\"finished\",0,true,4]\n",
        ),
        None,
    );
    let run = recover_against(
        first,
        Script {
            replacements: [resumed].into(),
            ..Script::default()
        },
        vec![],
        vec![open.clone(), session_lap()],
        true,
    );
    assert!(run.result.unwrap().finished);
    let initial: Vec<_> = run.commands[0].lines().collect();
    let replay: Vec<_> = run.commands[1].lines().collect();
    assert_eq!(replay[0], initial[1]);
    assert_eq!(replay[1], initial[0]);
    assert!(replay[1].contains("coche original"));
    assert!(replay[1].contains("\"startedAtMs\":100"));
    assert_eq!(replay[2], initial[1]);
}

#[test]
fn an_open_without_ack_is_replayed_once_and_a_conflict_is_only_a_warning() {
    // Todo en orden; conflicto en una vuelta posterior; conflicto en la repetida.
    for response in [
        concat!(
            "[\"ready\",0,false,0]\n",
            "[\"ack-session\",\"open\",1,2]\n",
            "[\"ack-lap\",1,2,4,1]\n",
            "[\"finished\",0,true,4]\n",
        ),
        concat!(
            "[\"ready\",0,false,0]\n",
            "[\"ack-session\",\"open\",1,2]\n",
            "[\"rejected\",\"conflict\"]\n",
            "[\"finished\",0,true,4]\n",
        ),
        concat!(
            "[\"ready\",0,false,0]\n",
            "[\"rejected\",\"conflict\"]\n",
            "[\"ack-lap\",1,2,4,1]\n",
            "[\"finished\",0,true,4]\n",
        ),
    ] {
        let run = recover_against(
            storage("", None),
            Script {
                replacements: [storage(response, None)].into(),
                ..Script::default()
            },
            vec![],
            vec![session_open(), session_lap()],
            true,
        );
        assert!(run.result.expect(response).finished, "{response}");
        assert_eq!(run.commands[1].matches("[\"session-open\",").count(), 1);
        assert!(run.commands[1].contains("[\"finish\",4]"), "{response}");
        assert_eq!(
            run.commands[0].lines().next(),
            run.commands[1].lines().next()
        );
    }
}

#[test]
fn cancellation_during_the_timeout_race_is_seen_under_the_process_lock() {
    let run = recover_against(
        storage("", None),
        Script {
            wait_action: WaitAction::CancelRace,
            ..Script::default()
        },
        vec![pending_chunk()],
        vec![],
        false,
    );
    assert_eq!(run.result.unwrap_err().kind(), io::ErrorKind::Interrupted);
    assert_eq!(run.commands.len(), 1);
    assert_eq!(run.script.waits, [Duration::from_millis(250)]);
}

#[test]
fn a_full_queue_keeps_its_loss_marker_through_a_storage_recovery() {
    outage_filling_queue(|_| {});
}

pub(crate) fn outage_filling_queue(observe: impl FnOnce(&crate::core::Core)) {
    use super::super::series_feed_tests::photo;
    use crate::core::Core;
    use std::cell::RefCell;
    use std::rc::Rc;

    let core = Rc::new(RefCell::new(Core::new(1)));
    let receiver = core.borrow_mut().series_mut().subscribe(32).unwrap();
    let (finish, control) = mpsc::channel();
    let (_queue, events) = mpsc::sync_channel(SESSION_QUEUE);
    let mut sessions = SessionPump::new(events, Arc::default());
    let latest = ArcSwap::from_pointee(RecordedSeriesSummary::default());
    let start = Instant::now();
    let mut pump = Pump::new(&receiver, &control, &latest, &mut sessions, start).unwrap();
    let mut pipe = fake_pipe(storage("", None));
    let producer = Rc::clone(&core);
    let mut script = Script {
        replacements: [storage(READY, None)].into(),
        during_wait: Some(Box::new(move || {
            let mut core = producer.borrow_mut();
            for tick in 1..=33 {
                core.observe(photo(tick, 0)).unwrap();
                core.series_mut().flush();
            }
        })),
        ..Script::default()
    };
    pump.recover(
        &mut pipe,
        &mut script,
        &StorageHealth::default(),
        &mut || start,
        io::Error::new(io::ErrorKind::BrokenPipe, BROKEN),
    )
    .unwrap();
    drop(finish);
    let dropped = core.borrow().series().publication_status().unwrap().dropped;
    assert!(dropped > 0);
    observe(&core.borrow());
    assert_eq!(receiver.try_iter().count(), 32);
    let mut core = core.borrow_mut();
    core.observe(photo(34, 0)).unwrap();
    core.series_mut().flush();
    let after_loss = receiver.try_recv().unwrap();
    assert_eq!(after_loss.lost_before, dropped);
}
