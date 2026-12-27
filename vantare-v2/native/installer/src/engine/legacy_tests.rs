//! Absorber lo antiguo (apartado 6 del diseño) y volver a escribirlo (#3049).
use super::*;
use crate::engine::ledger::{Event, step};

fn id(number: u8) -> Id {
    format!("{number:032x}")
}
fn sha(number: u8) -> String {
    format!("{number:064x}")
}
fn version(patch: u16) -> Version {
    Version([1, 0, patch])
}
fn found(number: u8, patch: u16) -> Found {
    Found {
        id: id(number),
        sha: Some(sha(number)),
        version: Some(version(patch)),
        usable: Some(true),
    }
}
/// El marcador que pone a prueba `number` sobre `previous`.
fn marker(number: u8, patch: u16, previous: u8) -> Marker {
    Marker::Read {
        version: version(patch),
        previous: id(previous),
        bound: Some((id(number), sha(number))),
    }
}
fn view(active: Found, previous: Option<Found>, marker: Marker) -> View {
    View {
        channel: Some("beta".into()),
        installed: Some((active, previous)),
        marker,
        ..View::default()
    }
}
fn read(doc: Option<&Doc>, view: &View) -> Doc {
    let next = absorb(doc, view).expect("installed");
    assert_eq!(next.check(), Ok(()), "{view:?}");
    if let Some(doc) = doc {
        assert_eq!(doc.check_change(&next), Ok(()), "{view:?}");
    }
    assert_eq!(
        absorb(Some(&next), view).as_ref(),
        Some(&next),
        "repeatable"
    );
    next
}

#[test]
fn a_marker_that_names_the_active_puts_it_on_trial() {
    let trial = read(None, &view(found(2, 2), Some(found(1, 1)), marker(2, 2, 1)));
    assert_eq!(trial.status(&id(2)), Some(Status::Trial));
    assert_eq!(
        (&trial.fallback, &trial.launcher),
        (&Some(id(1)), &Some(id(1)))
    );
    assert_eq!(trial.floor, Some(version(1)));
    // Un marcador antiguo no nombra su generación: vale su versión.
    let old = Marker::Read {
        version: version(2),
        previous: id(1),
        bound: None,
    };
    let trial = read(None, &view(found(2, 2), Some(found(1, 1)), old));
    assert_eq!(trial.trial(), Some(&id(2)));
    // Uno que habla de otra, o ninguno: confirmada.
    for other in [marker(3, 2, 1), marker(2, 2, 3), Marker::None] {
        let doc = read(None, &view(found(2, 2), Some(found(1, 1)), other));
        assert_eq!(doc.status(&id(2)), Some(Status::Confirmed));
        assert_eq!(doc.floor, Some(version(2)));
        assert_eq!(doc.launcher, Some(id(2)));
    }
}

#[test]
fn a_newer_or_rejected_previous_failed_and_is_never_reserve() {
    let newer = read(None, &view(found(1, 1), Some(found(2, 2)), Marker::None));
    assert_eq!(newer.status(&id(2)), Some(Status::Failed));
    assert_eq!(newer.fallback, None);
    // Reparación de la misma versión deshecha: lo dice el rechazo.
    let mut same = view(found(1, 1), Some(found(2, 1)), Marker::None);
    same.rolled_back = Some(version(1));
    assert_eq!(read(None, &same).status(&id(2)), Some(Status::Failed));
    // Sin ningún aviso, la que estaba a prueba y ahora es la anterior.
    let trial = read(None, &view(found(2, 1), Some(found(1, 1)), marker(2, 1, 1)));
    same.rolled_back = None;
    assert_eq!(
        read(Some(&trial), &same).status(&id(2)),
        Some(Status::Failed)
    );
}

#[test]
fn what_is_known_of_a_generation_stays() {
    let trial = view(found(2, 2), Some(found(1, 1)), marker(2, 2, 1));
    let doc = read(None, &trial);
    // Un Rust publicado confirma quitando el marcador.
    let confirmed = read(
        Some(&doc),
        &view(found(2, 2), Some(found(1, 1)), Marker::None),
    );
    assert_eq!(confirmed.status(&id(2)), Some(Status::Confirmed));
    assert_eq!(confirmed.floor, Some(version(2)));
    // Una confirmada no vuelve a estar a prueba.
    assert_eq!(read(Some(&confirmed), &trial).trial(), None);
    // Vuelve atrás: la que falló no revive aunque otro Setup la deje de anterior.
    let mut back = view(found(1, 1), Some(found(2, 2)), Marker::None);
    back.rolled_back = Some(version(2));
    let failed = read(Some(&doc), &back);
    assert_eq!(failed.status(&id(2)), Some(Status::Failed));
    let later = read(
        Some(&failed),
        &view(found(3, 3), Some(found(2, 2)), Marker::None),
    );
    assert_eq!(later.status(&id(2)), Some(Status::Failed));
    assert_eq!(later.fallback, None);
    // Una fallida que un programa antiguo deja activa no puede serlo aquí.
    let revived = read(
        Some(&failed),
        &view(found(2, 2), Some(found(1, 1)), Marker::None),
    );
    assert_eq!(
        (revived.active, revived.data),
        (None, Some(data_of(&id(2))))
    );
}

#[test]
fn a_damaged_previous_is_not_reserve_and_a_busy_one_stays() {
    let mut damaged = found(1, 1);
    damaged.usable = Some(false);
    let fresh = read(
        None,
        &view(found(2, 2), Some(damaged.clone()), Marker::None),
    );
    assert_eq!((fresh.fallback, fresh.generations.len()), (None, 1));
    let known = read(None, &view(found(2, 2), Some(found(1, 1)), Marker::None));
    let after = read(
        Some(&known),
        &view(found(2, 2), Some(damaged.clone()), Marker::None),
    );
    assert_eq!(after.fallback, None);
    assert_eq!(after.status(&id(1)), Some(Status::Confirmed));
    damaged.usable = None;
    let busy = read(
        Some(&known),
        &view(found(2, 2), Some(damaged), Marker::None),
    );
    assert_eq!(busy.fallback, Some(id(1)));
}

#[test]
fn an_active_without_version_takes_its_floor_from_any_document() {
    let mut unknown = found(2, 2);
    unknown.version = None;
    let mut view = view(unknown, None, Marker::None);
    assert_eq!(read(None, &view).floor, None);
    view.noted = Some(version(5));
    assert_eq!(read(None, &view).floor, Some(version(5)));
}

#[test]
fn without_state_the_data_stays_where_it_is() {
    assert_eq!(absorb(None, &View::default()), None);
    let retained = View {
        channel: Some("beta".into()),
        retained: Some((id(2), version(2))),
        ..View::default()
    };
    let gone = read(None, &retained);
    assert_eq!(
        (gone.active.clone(), gone.data.clone()),
        (None, Some(data_of(&id(2))))
    );
    assert_eq!(gone.floor, Some(version(2)));
    let copies = View {
        channel: Some("beta".into()),
        copies: vec![found(1, 1), found(3, 3)],
        ..View::default()
    };
    assert_eq!(read(None, &copies).data, Some(data_of(&id(3))));
    // `state.json` ilegible sobre un documento: sin activa, mismos datos.
    let known = read(None, &view(found(2, 2), Some(found(1, 1)), Marker::None));
    let lost = read(
        Some(&known),
        &View {
            channel: None,
            ..View::default()
        },
    );
    assert_eq!((lost.active, lost.data), (None, Some(data_of(&id(2)))));
}

#[test]
fn the_copies_have_the_exact_form_of_today() {
    let doc = read(None, &view(found(2, 2), Some(found(1, 1)), marker(2, 2, 1)));
    assert_eq!(
        serde_json::to_string(&state_copy(&doc)).expect("JSON"),
        format!(
            r#"{{"schema":1,"product":"vantare-native","channel":"beta","active":{{"generation":"{}","manifest_sha256":"{}"}},"previous":{{"generation":"{}","manifest_sha256":"{}"}}}}"#,
            id(2),
            sha(2),
            id(1),
            sha(1)
        )
    );
    assert_eq!(
        marker_copy(&doc),
        Some(
            json!({"schema":1,"previous":id(1),"version":"1.0.2","stagedGeneration":id(2),"manifestSha256":sha(2)})
        )
    );
    assert_eq!(retained_copy(&doc), None);
    let alone = read(None, &view(found(1, 1), None, Marker::None));
    let text = serde_json::to_string(&state_copy(&alone)).expect("JSON");
    assert!(text.ends_with(r#""previous":null}"#), "{text}");
    // Desinstalada: beta no declara canal y los demás sí.
    for (channel, declared) in [("beta", None), ("nightly", Some("nightly"))] {
        let mut view = view(found(1, 1), None, Marker::None);
        view.channel = Some(channel.into());
        let gone = step(Some(&read(None, &view)), &Event::Uninstall).expect("uninstall");
        let saved = retained_copy(&gone).expect("retained");
        assert_eq!(saved["generation"], id(1));
        assert_eq!(saved["version"], "1.0.1");
        assert_eq!(saved["channel"].as_str(), declared);
        assert_eq!(state_copy(&gone).map(|_| ()), None);
    }
}
