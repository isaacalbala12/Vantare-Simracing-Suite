//! #2916 · La atribución, sin storage ni reloj.
#![allow(clippy::unwrap_used)]

use super::LossCause::{CaptureBackpressure as Capture, Mixed, Unknown, WriterDown};
use super::*;
use crate::core::Core;
use crate::flows::series_feed_tests::photo;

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
    losses.dropped(3, false);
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
    losses.dropped(3, false);
    losses.dropped(4, false);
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
    losses.dropped(5, false);
    // Encontrar la cola vacía estando caído no lo da por recuperado.
    losses.caught_up();
    losses.dropped(6, false);
    losses.answered();
    assert_eq!(losses.before(7), Some(WriterDown));

    let losses = writing();
    losses.dropped(2, false);
    losses.answered();
    losses.down();
    losses.dropped(5, false);
    assert_eq!(losses.before(5), Some(Capture));
    assert_eq!(losses.before(6), Some(Mixed));
}

#[test]
fn drops_while_starting_or_catching_up_are_doubt_for_good() {
    let losses = SeriesLosses::default();
    losses.dropped(1, false);
    losses.answered();
    losses.caught_up();
    assert_eq!(losses.before(2), Some(Unknown));
    // Una pérdida posterior confirmada no borra la duda.
    losses.dropped(9, false);
    losses.answered();
    assert_eq!(losses.before(10), Some(Unknown));

    let losses = writing();
    losses.down();
    losses.resumed();
    losses.dropped(7, false);
    losses.answered();
    assert_eq!(losses.before(8), Some(Unknown));

    // Al volver a ir al día, una cola llena vuelve a ser carga.
    let losses = writing();
    losses.down();
    losses.resumed();
    losses.caught_up();
    losses.dropped(3, false);
    assert_eq!(losses.before(4), Some(Capture));
}

#[test]
fn a_disconnected_writer_is_down() {
    for losses in [SeriesLosses::default(), writing()] {
        losses.dropped(1, true);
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
