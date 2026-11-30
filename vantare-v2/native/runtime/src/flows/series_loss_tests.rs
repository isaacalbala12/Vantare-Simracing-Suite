//! #2916 · La atribución, sin storage ni reloj.
#![allow(clippy::unwrap_used)]

use super::LossCause::{CaptureBackpressure as Capture, Mixed, Unknown, WriterDown};
use super::*;
use crate::core::Core;
use crate::flows::series_feed_tests::photo;

/// Un descarte sin nada entre la lectura previa y la anotación.
fn drop_now(losses: &SeriesLosses, index: u64, disconnected: bool) {
    losses.dropped(index, losses.seen(), disconnected);
}

/// Un registro con el escritor ya al día.
fn writing() -> SeriesLosses {
    let losses = SeriesLosses::default();
    losses.caught_up();
    losses
}

#[test]
fn merging_causes_never_invents_one_and_names_round_trip() {
    for (first, second, both) in [
        (Capture, Capture, Capture),
        (WriterDown, WriterDown, WriterDown),
        (Mixed, Mixed, Mixed),
        (Capture, WriterDown, Mixed),
        (Mixed, Capture, Mixed),
        (Mixed, WriterDown, Mixed),
        (Unknown, Unknown, Unknown),
        (Unknown, Capture, Unknown),
        (Unknown, WriterDown, Unknown),
        (Unknown, Mixed, Unknown),
    ] {
        assert_eq!(first.merge(second), both, "{first:?} {second:?}");
        assert_eq!(second.merge(first), both, "{second:?} {first:?}");
    }
    for (cause, name) in [
        (Capture, "captureBackpressure"),
        (WriterDown, "writerDown"),
        (Mixed, "mixed"),
        (Unknown, "unknown"),
    ] {
        assert_eq!(cause.name(), name);
        assert_eq!(LossCause::from_name(name), Some(cause));
    }
    assert_eq!(LossCause::from_name("pcBusy"), None);
}

#[test]
fn a_full_queue_is_load_only_while_nothing_says_storage_was_failing() {
    let losses = writing();
    assert_eq!(losses.before(u64::MAX), None);
    drop_now(&losses, 3, false);
    // Un bloque anterior a la pérdida no la declara.
    assert_eq!(losses.before(3), None);
    // La orden que la declara solo se guarda si storage la confirma.
    assert_eq!(losses.before(4), Some(Capture));
    // Con la respuesta queda confirmada, aunque storage caiga después.
    losses.answered();
    losses.down();
    assert_eq!(losses.before(4), Some(Capture));

    // Sin respuesta antes de la caída no se sabe: pudo estar colgado.
    let losses = writing();
    drop_now(&losses, 3, false);
    drop_now(&losses, 4, false);
    losses.down();
    assert_eq!(losses.before(5), Some(Unknown));
    losses.resumed();
    losses.answered();
    assert_eq!(losses.before(5), Some(Unknown));
}

#[test]
fn drops_with_storage_down_are_writer_down_and_both_causes_are_mixed() {
    let losses = writing();
    losses.down();
    drop_now(&losses, 5, false);
    // Encontrar la cola vacía estando caído no lo da por recuperado.
    losses.caught_up();
    drop_now(&losses, 6, false);
    losses.answered();
    assert_eq!(losses.before(7), Some(WriterDown));

    let losses = writing();
    drop_now(&losses, 2, false);
    losses.answered();
    losses.down();
    drop_now(&losses, 5, false);
    assert_eq!(losses.before(5), Some(Capture));
    assert_eq!(losses.before(6), Some(Mixed));
}

#[test]
fn drops_while_starting_or_catching_up_are_doubt_for_good() {
    let losses = SeriesLosses::default();
    drop_now(&losses, 1, false);
    losses.answered();
    losses.caught_up();
    assert_eq!(losses.before(2), Some(Unknown));
    // Una pérdida posterior confirmada no borra la duda.
    drop_now(&losses, 9, false);
    losses.answered();
    assert_eq!(losses.before(10), Some(Unknown));

    let losses = writing();
    losses.down();
    losses.resumed();
    drop_now(&losses, 7, false);
    losses.answered();
    assert_eq!(losses.before(8), Some(Unknown));

    // Al volver a ir al día, una cola llena vuelve a ser carga.
    let losses = writing();
    losses.down();
    losses.resumed();
    losses.caught_up();
    drop_now(&losses, 3, false);
    assert_eq!(losses.before(4), Some(Capture));
}

#[test]
fn a_disconnected_writer_is_down() {
    for losses in [SeriesLosses::default(), writing()] {
        drop_now(&losses, 1, true);
        assert_eq!(losses.before(2), Some(WriterDown));
    }
}

#[test]
fn the_subscription_records_every_drop_for_its_writer() {
    assert_eq!(Core::new(1).series().losses().before(u64::MAX), None);
    let mut core = Core::new(1);
    let receiver = core.series_mut().subscribe(1).unwrap();
    let losses = core.series().losses();
    losses.caught_up();
    let mut tick = 0;
    let mut emit = |core: &mut Core| {
        tick += 1;
        core.observe(photo(tick, 0)).unwrap();
        core.series_mut().flush();
    };
    emit(&mut core);
    assert_eq!(losses.before(u64::MAX), None, "cabe en la cola");
    emit(&mut core);
    assert_eq!(losses.before(3), Some(Capture));
    drop(receiver);
    // La primera entrega sin receptor y las que ya no se intentan.
    emit(&mut core);
    emit(&mut core);
    assert_eq!(losses.before(3), Some(Capture));
    assert_eq!(losses.before(4), Some(Mixed));
    let status = core.series().publication_status().unwrap();
    assert_eq!((status.dropped, status.disconnected), (3, true));
}

/// Llena la cola con un escritor vivo y confirma el descarte por carga.
pub(crate) fn overfill_while_writing(
    core: &mut Core,
) -> std::sync::mpsc::Receiver<super::super::SeriesChunk> {
    let receiver = core.series_mut().subscribe(1).unwrap();
    let losses = core.series().losses();
    losses.caught_up();
    for tick in 1..=2 {
        core.observe(photo(tick, 0)).unwrap();
        core.series_mut().flush();
    }
    assert_eq!(receiver.try_recv().unwrap().index, 1);
    losses.answered();
    assert_eq!(losses.before(3), Some(Capture));
    let status = core.series().publication_status().unwrap();
    assert_eq!((status.dropped, status.disconnected), (1, false));
    receiver
}

/// El escritor ya relanzado, aún sin ponerse al día.
fn relaunched(losses: &SeriesLosses) {
    losses.caught_up();
    losses.down();
    losses.resumed();
}

fn relaunched_and_caught_up(losses: &SeriesLosses) {
    relaunched(losses);
    losses.caught_up();
}

/// #2958 · Con la cola de un bloque ya llena, la adquisición envía, se queda
/// parada en la puerta mientras el pump hace `pump` y solo entonces anota la
/// pérdida. Storage responde después. Devuelve el motivo que viajaría con ella.
fn dropped_while_parked(before: fn(&SeriesLosses), pump: fn(&SeriesLosses)) -> Option<LossCause> {
    let mut core = Core::new(1);
    let _receiver = core.series_mut().subscribe(1).unwrap();
    let losses = core.series().losses();
    before(&losses);
    core.observe(photo(1, 0)).unwrap();
    core.series_mut().flush();
    let (crossed, gate) = std::sync::mpsc::channel();
    let shared = losses.clone();
    core.series_mut().pause_after_next_send(move || {
        pump(&shared);
        crossed.send(()).unwrap();
    });
    core.observe(photo(2, 0)).unwrap();
    core.series_mut().flush();
    gate.try_recv().expect("el envío pasó por la puerta");
    assert_eq!(core.series().publication_status().unwrap().dropped, 1);
    losses.answered();
    losses.before(3)
}

#[test]
fn a_writer_that_changes_before_the_drop_is_noted_leaves_it_in_doubt() {
    // El caso de #2958: se descarta poniéndose al día tras un relanzamiento y,
    // antes de anotarlo, el pump vacía la cola y se da por al día.
    assert_eq!(
        dropped_while_parked(relaunched, SeriesLosses::caught_up),
        Some(Unknown)
    );
    // Storage cae entre el envío y la anotación: tampoco es seguro `writerDown`.
    assert_eq!(
        dropped_while_parked(SeriesLosses::caught_up, SeriesLosses::down),
        Some(Unknown)
    );
    // Una vuelta entera acaba en el mismo estado, pero ha habido cambios.
    assert_eq!(
        dropped_while_parked(SeriesLosses::caught_up, relaunched_and_caught_up),
        Some(Unknown)
    );
}

#[test]
fn a_parked_drop_is_still_load_when_the_writer_did_not_change() {
    // Respuestas y colas vacías de un escritor ya al día no cambian su estado.
    assert_eq!(
        dropped_while_parked(SeriesLosses::caught_up, |losses| {
            losses.answered();
            losses.caught_up();
        }),
        Some(Capture)
    );
    // Los cambios anteriores al envío no cuentan.
    assert_eq!(
        dropped_while_parked(relaunched_and_caught_up, |_| {}),
        Some(Capture)
    );
}
