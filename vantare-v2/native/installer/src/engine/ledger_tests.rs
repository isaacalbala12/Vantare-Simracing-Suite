//! La tabla del diseño (apartado 3) y sus invariantes (#3049).
use super::*;

fn id(number: u64) -> Id {
    format!("{number:032x}")
}
fn version(patch: u16) -> Version {
    Version([1, 0, patch])
}
fn apply(doc: Option<&Doc>, event: &Event) -> Result<Doc, Refusal> {
    let next = step(doc, event)?;
    assert_eq!(next.check(), Ok(()), "{event:?} sobre {doc:?}");
    if let Some(doc) = doc {
        assert_eq!(doc.check_change(&next), Ok(()), "{event:?} sobre {doc:?}");
    }
    Ok(next)
}
fn prepare(number: u64, patch: u16, from: Source) -> Event {
    Event::Prepare {
        id: id(number),
        version: version(patch),
        sha: "a".repeat(64),
        channel: "beta".into(),
        from,
    }
}
fn activate(number: u64) -> Event {
    Event::Activate {
        id: id(number),
        active_usable: true,
    }
}
fn started(number: u64) -> Event {
    Event::Started { id: id(number) }
}
fn opened(number: u64) -> Event {
    Event::Opened { id: id(number) }
}
fn closed(number: u64) -> Event {
    Event::Closed { id: id(number) }
}
fn boot(session_alive: bool, ready: bool, reserve_usable: bool) -> Event {
    Event::Boot {
        session_alive,
        ready,
        reserve_usable,
    }
}
fn back(reserve_usable: bool) -> Event {
    Event::Back { reserve_usable }
}
fn run(doc: Option<Doc>, events: &[Event]) -> Doc {
    events
        .iter()
        .fold(doc, |doc, event| {
            Some(apply(doc.as_ref(), event).unwrap_or_else(|why| panic!("{event:?}: {why:?}")))
        })
        .expect("at least one event")
}
fn setup(doc: Option<Doc>, number: u64, patch: u16) -> Doc {
    run(
        doc,
        &[prepare(number, patch, Source::Setup), activate(number)],
    )
}
/// Instalada y confirmada la 1.0.1 (generación 1).
fn stable() -> Doc {
    run(Some(setup(None, 1, 1)), &[started(1), opened(1)])
}
/// Estable 1.0.1 con la 1.0.2 (generación 2) a prueba.
fn trial() -> Doc {
    setup(Some(stable()), 2, 2)
}
fn fail(mut doc: Doc, number: u64) -> Doc {
    for _ in 0..ATTEMPTS {
        doc = run(Some(doc), &[started(number)]);
    }
    doc
}
/// Un estado por cada columna de la tabla y sus variantes.
fn states() -> Vec<(&'static str, Option<Doc>)> {
    let no_reserve = setup(None, 1, 1);
    let uninstalled = run(Some(trial()), &[Event::Uninstall]);
    let dead = run(
        Some(fail(setup(None, 1, 1), 1)),
        &[boot(false, false, false)],
    );
    let prepared = run(None, &[prepare(9, 1, Source::Setup)]);
    vec![
        ("V", None),
        ("E sin reserva", Some(stable())),
        (
            "E con reserva",
            Some(run(Some(trial()), &[started(2), opened(2)])),
        ),
        ("P sin reserva", Some(no_reserve)),
        ("P con reserva", Some(trial())),
        ("P agotada", Some(fail(trial(), 2))),
        ("N desinstalada", Some(uninstalled)),
        ("N fallida", Some(dead)),
        ("N preparada", Some(prepared)),
    ]
}
fn events() -> Vec<Event> {
    let mut events = vec![Event::Uninstall];
    for flags in 0..8 {
        events.push(boot(flags & 1 != 0, flags & 2 != 0, flags & 4 != 0));
    }
    for number in [1, 2, 9, 50] {
        events.extend([
            started(number),
            opened(number),
            closed(number),
            activate(number),
        ]);
    }
    for (patch, from) in [0, 1, 2, 3]
        .into_iter()
        .flat_map(|patch| [(patch, Source::Setup), (patch, Source::Feed)])
    {
        events.push(prepare(60, patch, from));
    }
    events.extend([true, false].map(back));
    events
}

#[test]
fn every_state_takes_every_event_and_keeps_the_rules() {
    for (name, doc) in states() {
        for event in events() {
            // `apply` comprueba las cinco reglas en cada salida.
            let outcome = apply(doc.as_ref(), &event);
            if doc.is_none() {
                let creates =
                    matches!(&event, Event::Prepare { from, .. } if *from == Source::Setup);
                assert_eq!(outcome.is_ok(), creates, "{name}: {event:?}");
            }
        }
    }
}

/// Las reglas de volver por elección sobre `doc`. Dice si había a qué volver.
fn check_back(doc: &Doc, event: &Event) -> bool {
    let Event::Back { reserve_usable } = event else {
        panic!("{event:?}");
    };
    let after = apply(Some(doc), event).expect("back is never refused");
    if !reserve_usable || doc.trial().is_some() || doc.fallback.is_none() {
        assert_eq!(&after, doc, "nothing to go back to: {event:?}");
        return false;
    }
    let left = doc.active.as_deref().expect("a reserve has an active");
    assert_eq!(after.active, doc.fallback);
    assert_eq!(after.launcher, doc.fallback);
    assert_eq!(after.data, doc.fallback.as_deref().map(data_of));
    assert_eq!(after.fallback, doc.active, "the one left is the reserve");
    assert_eq!(after.status(left), Some(Status::Confirmed));
    assert_eq!(after.floor, doc.floor);
    assert_eq!(after.generations, doc.generations);
    assert_eq!(
        &run(Some(after), std::slice::from_ref(event)),
        doc,
        "back and forth"
    );
    true
}

#[test]
fn going_back_by_choice_swaps_the_two_confirmed_ones_or_does_nothing() {
    let swapped: Vec<_> = states()
        .into_iter()
        .filter_map(|(name, doc)| doc.map(|doc| (name, doc)))
        .filter(|(_, doc)| {
            assert!(!check_back(doc, &back(false)));
            check_back(doc, &back(true))
        })
        .map(|(name, _)| name)
        .collect();
    assert_eq!(swapped, ["E con reserva"]);
}

#[test]
fn booting_follows_the_table() {
    for (name, doc) in states().into_iter().skip(1) {
        let doc = doc.expect("state");
        for flags in 0..8 {
            let (alive, ready, usable) = (flags & 1 != 0, flags & 2 != 0, flags & 4 != 0);
            let next = apply(Some(&doc), &boot(alive, ready, usable)).expect(name);
            let Some(active) = doc.trial() else {
                assert_eq!(next, doc, "{name}: E and N do not change");
                continue;
            };
            if ready {
                assert_eq!(next.status(active), Some(Status::Confirmed), "{name}");
                assert_eq!(next.launcher.as_ref(), Some(active), "{name}");
            } else if alive || doc.generations[active].attempts < ATTEMPTS {
                assert_eq!(next, doc, "{name}");
            } else {
                assert_eq!(next.status(active), Some(Status::Failed), "{name}");
                assert_eq!(
                    next.active,
                    doc.fallback.clone().filter(|_| usable),
                    "{name}"
                );
                assert_eq!(next.fallback, None, "{name}");
                // Sin vuelta, los datos se quedan donde estaban.
                let data = next.active.as_deref().map(data_of).or(doc.data.clone());
                assert_eq!(next.data, data, "{name}");
            }
        }
    }
}

#[test]
fn only_a_start_of_the_active_trial_counts() {
    let doc = trial();
    let one = run(Some(doc.clone()), &[started(2)]);
    assert_eq!(one.generations[&id(2)].attempts, 1);
    for number in [1, 50] {
        assert_eq!(run(Some(doc.clone()), &[started(number)]), doc);
        assert_eq!(run(Some(doc.clone()), &[opened(number)]), doc);
    }
    let confirmed = run(Some(one), &[opened(2)]);
    assert_eq!(confirmed.floor, Some(version(2)));
    assert_eq!(confirmed.fallback, Some(id(1)));
    assert_eq!(confirmed.generations[&id(2)].attempts, 0);
    assert_eq!(run(Some(confirmed.clone()), &[started(2)]), confirmed);
}

#[test]
fn a_trial_closed_by_the_user_does_not_count() {
    let mut doc = trial();
    // Cerrar mil veces no la acerca a fallida.
    for _ in 0..5 {
        doc = run(Some(doc), &[started(2), closed(2)]);
    }
    assert_eq!(doc.generations[&id(2)].attempts, 0);
    // Nunca baja de cero, y repetirlo tras un corte no hace daño.
    assert_eq!(run(Some(doc.clone()), &[closed(2), closed(2)]), doc);
    for number in [1, 50] {
        assert_eq!(run(Some(doc.clone()), &[closed(number)]), doc);
    }
    let confirmed = run(Some(doc), &[opened(2)]);
    assert_eq!(run(Some(confirmed.clone()), &[closed(2)]), confirmed);
}

#[test]
fn a_setup_keeps_the_last_confirmed_as_reserve() {
    let e = stable();
    let p = trial();
    assert_eq!(p.fallback, Some(id(1)));
    assert_eq!(
        p.launcher,
        Some(id(1)),
        "the launcher is renewed on confirm"
    );
    assert_eq!(p.generations[&id(2)].data_from, Some(id(1)));
    // Sobre una a prueba: la misma reserva y la anterior descartada sin fallar.
    let again = setup(Some(p), 3, 2);
    assert_eq!(again.fallback, Some(id(1)));
    assert_eq!(again.status(&id(2)), None);
    assert_eq!(again.generations[&id(3)].data_from, Some(id(2)));
    // La activa que no verifica no es reserva: queda la que había.
    let damaged = run(
        Some(run(Some(trial()), &[started(2), opened(2)])),
        &[
            prepare(3, 3, Source::Setup),
            Event::Activate {
                id: id(3),
                active_usable: false,
            },
        ],
    );
    assert_eq!(damaged.fallback, Some(id(1)));
    // Menor que la instalada o que el suelo: rechazado; sin instalación entra.
    for doc in [&e, &trial(), &run(Some(e.clone()), &[Event::Uninstall])] {
        assert_eq!(
            apply(Some(doc), &prepare(7, 0, Source::Setup)),
            Err(Refusal::Older)
        );
    }
    assert!(apply(None, &prepare(7, 0, Source::Setup)).is_ok());
}

#[test]
fn the_feed_only_takes_a_newer_version_that_did_not_fail() {
    let e = stable();
    let take = |doc: &Doc, patch| apply(Some(doc), &prepare(7, patch, Source::Feed)).err();
    assert_eq!(take(&e, 2), None);
    assert_eq!(take(&e, 1), Some(Refusal::NotNewer));
    assert_eq!(take(&trial(), 3), Some(Refusal::PendingTrial));
    assert_eq!(
        take(&run(Some(e), &[Event::Uninstall]), 3),
        Some(Refusal::NotInstalled)
    );
    let rolled_back = run(Some(fail(trial(), 2)), &[boot(false, false, true)]);
    assert_eq!(take(&rolled_back, 2), Some(Refusal::FailedVersion));
    assert_eq!(take(&rolled_back, 3), None);
    // Con un Setup la misma versión sí entra: es otra generación.
    let retried = setup(Some(rolled_back), 8, 2);
    assert_eq!(retried.status(&id(2)), Some(Status::Failed));
    assert_eq!(retried.status(&id(8)), Some(Status::Trial));
}

#[test]
fn uninstalling_keeps_the_data_the_floor_and_what_failed() {
    let doc = run(Some(fail(trial(), 2)), &[boot(false, false, true)]);
    let gone = run(Some(doc.clone()), &[Event::Uninstall]);
    assert_eq!(gone.active, None);
    assert_eq!(gone.data, Some(data_of(&id(1))));
    assert_eq!(gone.floor, doc.floor);
    assert_eq!(gone.status(&id(2)), Some(Status::Failed));
    assert_eq!(run(Some(gone.clone()), &[Event::Uninstall]), gone);
    let pending = run(Some(trial()), &[Event::Uninstall]);
    assert_eq!(pending.data, Some(data_of(&id(2))));
}

#[test]
fn a_document_that_breaks_a_rule_is_refused() {
    let doc = trial();
    let broken = |change: fn(&mut Doc)| {
        let mut doc = doc.clone();
        change(&mut doc);
        doc.check().expect_err("broken rule")
    };
    broken(|doc| doc.launcher = Some(id(40)));
    broken(|doc| doc.fallback = doc.active.clone());
    broken(|doc| doc.floor = None);
    broken(|doc| doc.generations.get_mut(&id(2)).unwrap().status = Status::Failed);
    broken(|doc| doc.generations.get_mut(&id(1)).unwrap().status = Status::Trial);
    broken(|doc| doc.data = Some("../fuera".into()));
}

#[test]
fn the_document_round_trips_and_keeps_fields_it_does_not_know() {
    let doc = trial();
    let mut value = serde_json::to_value(&doc).expect("JSON");
    assert_eq!(
        value["generations"][id(2)]["manifestSha256"],
        "a".repeat(64)
    );
    assert_eq!(value["generations"][id(2)]["status"], "trial");
    assert_eq!(value["floor"], "1.0.1");
    value["future"] = 7.into();
    value["generations"][id(2)]["note"] = "x".into();
    let read: Doc = serde_json::from_value(value.clone()).expect("read");
    assert_eq!(serde_json::to_value(read).expect("JSON"), value);
}

struct Random(u64);
impl Random {
    fn below(&mut self, bound: u64) -> u64 {
        self.0 ^= self.0 << 13;
        self.0 ^= self.0 >> 7;
        self.0 ^= self.0 << 17;
        self.0 % bound
    }
}

#[test]
#[allow(clippy::too_many_lines)] // Un generador y sus comprobaciones.
fn random_sequences_never_break_the_invariants() {
    let mut random = Random(0x3049_2023_1223_0001);
    let (mut steps, mut failures, mut rollbacks, mut backs) = (0_u32, 0_u32, 0_u32, 0_u32);
    for sequence in 0..2_000 {
        // La mitad parte de cero y la mitad de una instalada, con reserva a mano.
        let (mut doc, mut next_id) = ((sequence % 2 == 0).then(stable), 1_u64);
        for _ in 0..60 {
            let active = doc
                .as_ref()
                .and_then(|doc| doc.active.clone())
                .unwrap_or_else(|| id(0));
            let target = if random.below(8) == 0 {
                id(random.below(next_id))
            } else {
                active
            };
            // Alrededor de la instalada: menor, igual o mayor.
            let around = doc
                .as_ref()
                .and_then(|doc| doc.floor.max(doc.active_version()));
            let patch = (around.unwrap_or(version(1)).0[2]
                + u16::try_from(random.below(4)).expect("small"))
            .saturating_sub(1);
            let from = [Source::Setup, Source::Feed][usize::from(random.below(2) == 0)];
            let prepared = doc.as_ref().and_then(|doc| {
                doc.generations
                    .iter()
                    .find(|(_, entry)| entry.status == Status::Prepared)
                    .map(|(id, _)| id.clone())
            });
            // Más arranques que instalaciones: si no, casi nunca se gastan tres.
            let event = match random.below(52) {
                0..=2 => {
                    next_id += 1;
                    prepare(next_id, patch, from)
                }
                // Activar lo preparado casi siempre; si no, cualquier otra.
                3..=10 => Event::Activate {
                    id: prepared.unwrap_or(target),
                    active_usable: random.below(4) != 0,
                },
                11..=29 => Event::Started { id: target },
                30..=31 => Event::Opened { id: target },
                47 | 48 => Event::Closed { id: target },
                32..=46 => boot(
                    random.below(4) == 0,
                    random.below(8) == 0,
                    random.below(4) != 0,
                ),
                50 | 51 => back(random.below(4) != 0),
                _ => Event::Uninstall,
            };
            let Ok(after) = apply(doc.as_ref(), &event) else {
                continue;
            };
            steps += 1;
            if let Some(before) = &doc {
                for (id, entry) in &before.generations {
                    if entry.status == Status::Failed {
                        assert_eq!(after.status(id), Some(Status::Failed), "failed is forever");
                    }
                    if matches!(event, Event::Closed { .. }) && entry.status == Status::Confirmed {
                        assert_eq!(after.generations.get(id), Some(entry), "closed");
                    }
                }
                assert!(after.floor >= before.floor, "the floor never drops");
                if let Some(active) = &before.active
                    && before.status(active) == Some(Status::Confirmed)
                    && after.active.as_ref() != Some(active)
                {
                    assert!(
                        matches!(
                            event,
                            Event::Activate { .. } | Event::Uninstall | Event::Back { .. }
                        ),
                        "a confirmed one only leaves by Setup, update, uninstall or by choice: {event:?}"
                    );
                }
                if matches!(event, Event::Back { .. }) && check_back(before, &event) {
                    backs += 1;
                }
                let newly_failed = |doc: &Doc| {
                    doc.generations
                        .values()
                        .filter(|entry| entry.status == Status::Failed)
                        .count()
                };
                if newly_failed(&after) > newly_failed(before) {
                    failures += 1;
                    rollbacks += u32::from(after.active.is_some());
                }
            }
            // Desde cualquier estado, un Setup del usuario llega a una que arranca.
            let least = after
                .floor
                .max(after.active_version())
                .unwrap_or(version(0));
            let way_out = run(
                Some(after.clone()),
                &[
                    prepare(1 << 40, least.0[2], Source::Setup),
                    activate(1 << 40),
                    started(1 << 40),
                    opened(1 << 40),
                ],
            );
            assert_eq!(way_out.active, Some(id(1 << 40)));
            assert_eq!(way_out.status(&id(1 << 40)), Some(Status::Confirmed));
            doc = Some(after);
        }
    }
    // El generador llega de verdad a los casos que importan.
    assert!(steps > 40_000, "{steps}");
    assert!(failures > 500 && rollbacks > 100, "{failures} {rollbacks}");
    assert!(backs > 100, "{backs}");
}

#[test]
fn the_failed_versions_are_remembered_up_to_a_limit() {
    let mut doc = stable();
    for number in 2..32 {
        doc = fail(
            setup(Some(doc), number, u16::try_from(number).expect("patch")),
            number,
        );
        doc = run(Some(doc), &[boot(false, false, true)]);
    }
    let failed: Vec<_> = doc
        .generations
        .values()
        .filter(|entry| entry.status == Status::Failed)
        .filter_map(|entry| entry.version)
        .collect();
    assert_eq!(failed.len(), 20);
    assert_eq!(failed.iter().min(), Some(&version(12)), "las últimas");
    assert_eq!(doc.active, Some(id(1)));
}
