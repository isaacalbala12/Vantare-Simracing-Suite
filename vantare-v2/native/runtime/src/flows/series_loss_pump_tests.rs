//! #2916 · El motivo que viaja a storage: adquisición real con una cola de dos
//! bloques y el pump real contra storage falso. Sin proceso ni reloj.

use super::*;
use crate::core::Core;
use crate::flows::series_feed_tests::photo;
use std::cell::{Cell, RefCell};
use std::rc::Rc;

/// Lo que pasa justo antes de que el pump pida el siguiente bloque (o, durante
/// la caída, mientras espera para relanzar).
#[derive(Clone, Copy)]
enum Step {
    /// Nada: el pump coge lo que haya y, con la cola vacía, va al día.
    Idle,
    /// El productor publica tantos bloques; con la cola llena se descartan.
    Emit(u32),
    /// El Core pide cerrar con lo intentado hasta ahora.
    Close,
    /// Publica y pide cerrar en el mismo instante.
    EmitAndClose(u32),
}

struct Producer {
    core: RefCell<Core>,
    ticks: Cell<u32>,
}

impl Producer {
    fn act(&self, step: Step, finish: &mpsc::Sender<Option<u64>>) {
        let mut core = self.core.borrow_mut();
        let (blocks, close) = match step {
            Step::Idle => (0, false),
            Step::Emit(blocks) => (blocks, false),
            Step::Close => (0, true),
            Step::EmitAndClose(blocks) => (blocks, true),
        };
        for _ in 0..blocks {
            self.ticks.set(self.ticks.get() + 1);
            core.observe(photo(self.ticks.get(), 0)).expect("foto");
            core.series_mut().flush();
        }
        if close {
            let status = core.series().publication_status().expect("grabando");
            finish.send(Some(status.attempted)).expect("pedir cierre");
        }
    }
}

/// Las órdenes que cambian la base, con el motivo que llevan si llevan alguno:
/// `append 6 captureBackpressure`, `append 1`, `finish 6 mixed`.
fn orders(commands: &[String]) -> Vec<String> {
    commands
        .iter()
        .flat_map(|pipe| pipe.lines())
        .filter_map(|line| {
            let command: Value = serde_json::from_str(line).expect("orden JSON");
            let name = command[0].as_str().expect("nombre");
            let index = match name {
                "append" => command[1][1].as_u64(),
                "finish" => command[1].as_u64(),
                _ => return None,
            }
            .expect("índice");
            let cause = command[2].as_str().map(|cause| format!(" {cause}"));
            Some(format!("{name} {index}{}", cause.unwrap_or_default()))
        })
        .collect()
}

/// Corre el pump hasta el cierre: `first` contesta hasta agotarse (cae) y, si
/// hay `outage`, otro storage lo sustituye tras lo que ocurra durante la espera.
fn recorded(
    first: &'static str,
    steps: &[Step],
    outage: Option<(Step, &'static str)>,
) -> Vec<String> {
    let producer = Rc::new(Producer {
        core: RefCell::new(Core::new(1)),
        ticks: Cell::new(0),
    });
    let receiver = producer
        .core
        .borrow_mut()
        .series_mut()
        .subscribe(2)
        .expect("suscripción");
    let (finish, control) = mpsc::channel();
    let act = |step: Step| -> Box<dyn FnOnce()> {
        let (producer, finish) = (Rc::clone(&producer), finish.clone());
        Box::new(move || producer.act(step, &finish))
    };
    let mut script = Script {
        replacements: outage
            .iter()
            .map(|&(_, answers)| storage(answers, None))
            .collect(),
        during_wait: outage.map(|(step, _)| act(step)),
        during_receive: steps.iter().map(|&step| act(step)).collect(),
        ..Script::default()
    };
    let (_events, events) = mpsc::sync_channel(SESSION_QUEUE);
    let mut sessions = SessionPump::new(events, Arc::default());
    let latest = ArcSwap::from_pointee(RecordedSeriesSummary::default());
    let start = Instant::now();
    let mut pump = Pump::new(&receiver, &control, &latest, &mut sessions, start).expect("pump");
    pump.losses = producer.core.borrow().series().losses();
    let mut pipe = fake_pipe(storage(first, None));
    let end = pump
        .run(
            &mut pipe,
            &mut script,
            &StorageHealth::default(),
            || start,
            &mut Vec::new(),
        )
        .expect("grabación terminada");
    assert!(end.finished);
    assert!(script.during_receive.is_empty(), "guion sin recorrer");
    let mut commands = script.previous;
    commands.push(String::from_utf8(pipe.input.received).expect("órdenes UTF-8"));
    orders(&commands)
}

use Step::{Close, Emit, Idle};

#[test]
fn without_losses_no_cause_travels() {
    let orders = recorded(
        "[\"ack\",1]\n[\"ack\",2]\n[\"finished\",2,true,2]\n",
        &[Idle, Emit(2), Idle, Close],
        None,
    );
    assert_eq!(orders, ["append 1", "append 2", "finish 2"]);
}

#[test]
fn a_full_queue_with_healthy_storage_travels_as_load_with_its_block_and_at_close() {
    // Con el escritor al día, cinco bloques de golpe: caben dos.
    let orders = recorded(
        "[\"ack\",1]\n[\"ack\",2]\n[\"ack\",6]\n[\"finished\",6,true,6]\n",
        &[Idle, Emit(5), Idle, Emit(1), Close],
        None,
    );
    assert_eq!(
        orders,
        [
            "append 1",
            "append 2",
            "append 6 captureBackpressure",
            "finish 6 captureBackpressure"
        ]
    );
}

#[test]
fn a_tail_lost_just_before_closing_travels_with_the_finish() {
    // Ningún bloque guardado declara la cola: solo el cierre puede anotarla.
    let orders = recorded(
        "[\"ack\",1]\n[\"ack\",2]\n[\"finished\",2,true,5]\n",
        &[Idle, Emit(5), Close],
        None,
    );
    assert_eq!(
        orders,
        ["append 1", "append 2", "finish 5 captureBackpressure"]
    );
}

#[test]
fn blocks_dropped_while_storage_is_down_travel_as_writer_down() {
    // Cae al recibir el bloque 2; durante la espera caben el 3 y el 4.
    let orders = recorded(
        "[\"ack\",1]\n",
        &[Idle, Emit(1), Emit(1), Idle, Idle, Idle, Emit(1), Close],
        Some((
            Emit(5),
            "[\"ready\",1,false,0]\n[\"ack\",2]\n[\"ack\",3]\n[\"ack\",4]\n[\"ack\",8]\n[\"finished\",8,true,8]\n",
        )),
    );
    assert_eq!(
        orders,
        [
            "append 1",
            "append 2",
            "append 2",
            "append 3",
            "append 4",
            "append 8 writerDown",
            "finish 8 writerDown"
        ]
    );
}

#[test]
fn a_tail_lost_while_closing_with_storage_down_is_writer_down() {
    // Se pide cerrar durante la caída: un relanzamiento y la cola perdida.
    let orders = recorded(
        "[\"ack\",1]\n",
        &[Idle, Emit(1), Emit(1)],
        Some((
            Step::EmitAndClose(5),
            "[\"ready\",1,false,0]\n[\"ack\",2]\n[\"ack\",3]\n[\"ack\",4]\n[\"finished\",4,true,7]\n",
        )),
    );
    assert_eq!(
        orders,
        [
            "append 1",
            "append 2",
            "append 2",
            "append 3",
            "append 4",
            "finish 7 writerDown"
        ]
    );
}

#[test]
fn both_causes_are_mixed_and_the_first_survives_the_relaunch() {
    // Primero carga (3 a 5), luego cae con el bloque 7 en vuelo (10 a 12).
    let orders = recorded(
        "[\"ack\",1]\n[\"ack\",2]\n[\"ack\",6]\n",
        &[
            Idle,
            Emit(5),
            Idle,
            Emit(1),
            Emit(1),
            Idle,
            Idle,
            Idle,
            Emit(1),
            Close,
        ],
        Some((
            Emit(5),
            "[\"ready\",6,false,0]\n[\"ack\",7]\n[\"ack\",8]\n[\"ack\",9]\n[\"ack\",13]\n[\"finished\",13,true,13]\n",
        )),
    );
    assert_eq!(
        orders,
        [
            "append 1",
            "append 2",
            "append 6 captureBackpressure",
            "append 7 captureBackpressure",
            // Reenvío al storage relanzado: el motivo acumulado sigue ahí.
            "append 7 captureBackpressure",
            "append 8 captureBackpressure",
            "append 9 captureBackpressure",
            "append 13 mixed",
            "finish 13 mixed"
        ]
    );
}

#[test]
fn a_queue_that_filled_just_before_storage_died_is_doubt() {
    // La cola se llena con storage aparentemente sano y no vuelve a contestar.
    let orders = recorded(
        "[\"ack\",1]\n",
        &[Idle, Emit(1), Emit(5), Idle, Idle, Emit(1), Close],
        Some((
            Idle,
            "[\"ready\",1,false,0]\n[\"ack\",2]\n[\"ack\",3]\n[\"ack\",7]\n[\"finished\",7,true,7]\n",
        )),
    );
    assert_eq!(
        orders,
        [
            "append 1",
            "append 2",
            "append 2",
            "append 3",
            "append 7 unknown",
            "finish 7 unknown"
        ]
    );
}

#[test]
fn drops_before_ever_catching_up_are_doubt() {
    let orders = recorded(
        "[\"ack\",1]\n[\"ack\",2]\n[\"ack\",6]\n[\"finished\",6,true,6]\n",
        &[Emit(5), Idle, Idle, Emit(1), Close],
        None,
    );
    assert_eq!(
        orders,
        [
            "append 1",
            "append 2",
            "append 6 unknown",
            "finish 6 unknown"
        ]
    );
}

#[test]
fn drops_while_catching_up_after_a_relaunch_are_doubt() {
    // La caída llena la cola sin descartar; ya de vuelta, aún llena, descarta.
    let orders = recorded(
        "[\"ack\",1]\n",
        &[Idle, Emit(1), Emit(1), Emit(3), Idle, Idle, Emit(1), Close],
        Some((
            Emit(2),
            "[\"ready\",1,false,0]\n[\"ack\",2]\n[\"ack\",3]\n[\"ack\",4]\n[\"ack\",8]\n[\"finished\",8,true,8]\n",
        )),
    );
    assert_eq!(
        orders,
        [
            "append 1",
            "append 2",
            "append 2",
            "append 3",
            "append 4",
            "append 8 unknown",
            "finish 8 unknown"
        ]
    );
}
