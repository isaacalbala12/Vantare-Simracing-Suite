#![allow(clippy::unwrap_used)]
use super::*;

fn request(session: &mut Session, request: &Request) -> HostToUi {
    let mut pipe = Pipe::new(Vec::new());
    session.request(&mut pipe, 9, request).unwrap();
    let mut reader = frame::Reader::default();
    let mut pipe = Pipe::new(pipe.into_inner());
    loop {
        if let Some(message) = reader.next(&mut pipe).unwrap() {
            return message;
        }
    }
}
#[test]
fn strategy_requires_verified_access_and_the_strategy_right_but_not_live() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let data = fixture.0.join("hub");
    std::fs::create_dir_all(&data).unwrap();
    let source = data.join("strategy-v2.json");
    std::fs::write(&source, b"{invalid").unwrap();
    let denied = HostToUi::Failure {
        id: 9,
        error: HostError::Denied,
    };
    assert_eq!(request(&mut session, &Request::StrategyOpen {}), denied);
    assert!(!data.join("strategy-v2.json.invalid").exists());
    session.current.access.verified = true;
    session.current.access.strategy = true;
    session.current.access.blocked = true;
    assert_eq!(request(&mut session, &Request::StrategyOpen {}), denied);
    session.current.access.blocked = false;
    session.current.live = true;
    session.current.account_generation = Some("a".repeat(64));
    assert!(matches!(request(&mut session, &Request::StrategyOpen {}),
        HostToUi::Response { result: Reply::StrategyOpen { value }, .. } if value.state == crate::strategy::StrategyState::Recovered));
    assert_eq!(session.core.requests, 0);
}

#[test]
fn a_late_selection_for_a_previous_account_cannot_write_or_reply_with_cached_data() {
    use vantare_strategy::document::{Document, new_event};
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let data = fixture.0.join("hub");
    std::fs::create_dir_all(&data).unwrap();
    let path = data.join("strategy-v2.json");
    let mut doc = Document::empty("2026-11-18T00:00:00Z").unwrap();
    doc.append_event(&new_event("event-1", "Practice", 90, 90.0, 18.0))
        .unwrap();
    std::fs::write(&path, doc.bytes()).unwrap();
    session.current.access.verified = true;
    session.current.access.strategy = true;
    session.current.account_generation = Some("a".repeat(64));
    let HostToUi::Response {
        result: Reply::StrategyOpen { value },
        ..
    } = request(&mut session, &Request::StrategyOpen {})
    else {
        panic!("opened");
    };
    let late = Request::StrategySelect {
        event_id: "event-1".into(),
        strategy_id: "variant-1".into(),
        revision: value.revision,
    };
    session.current.account_generation = Some("b".repeat(64));
    assert_eq!(
        request(&mut session, &late),
        HostToUi::Failure {
            id: 9,
            error: HostError::Denied
        }
    );
    assert_eq!(std::fs::read(&path).unwrap(), doc.bytes());
    assert_eq!(
        request(&mut session, &Request::StrategyView {}),
        HostToUi::Failure {
            id: 9,
            error: HostError::Denied
        }
    );
    assert_eq!(session.core.requests, 0);
}

fn large_strategy_document(event_count: usize, variant_count: usize) -> Vec<u8> {
    use crate::strategy::{ID_LIMIT, TEXT_LIMIT};
    use vantare_strategy::document::new_event;

    let id = |index: usize| {
        let suffix = index.to_string();
        format!("{}{suffix}", "\"".repeat(ID_LIMIT - suffix.len()))
    };
    let name = "\"".repeat(TEXT_LIMIT);
    let events: Vec<_> = (0..event_count)
        .map(|index| {
            let mut event = new_event(&id(index), &name, 90, 90.0, 18.0);
            event["cls"]["value"] = name.clone().into();
            event["track"]["value"] = name.clone().into();
            let variants: Vec<_> = (0..variant_count)
                .map(|index| {
                    let mut variant = event["strategies"][0].clone();
                    variant["id"] = id(index).into();
                    variant["name"]["value"] = name.clone().into();
                    variant
                })
                .collect();
            event["strategies"] = variants.into();
            event["activeStrategyId"] = id(0).into();
            event
        })
        .collect();
    serde_json::to_vec(&serde_json::json!({
        "contractVersion": "strategy.v2",
        "schemaVersion": "2.1.0",
        "generatedAt": "2026-11-18T00:00:00Z",
        "events": events,
        "activeEventId": id(0),
    }))
    .unwrap()
}

#[test]
fn strategy_bounds_event_and_variant_projections_before_opening() {
    use crate::strategy::StrategyState;
    use vantare_strategy::document::Document;

    let fixture = Fixture::new();
    let mut session = fixture.session();
    let data = fixture.0.join("hub");
    std::fs::create_dir_all(&data).unwrap();
    let path = data.join("strategy-v2.json");
    session.current.access.verified = true;
    session.current.access.strategy = true;
    let maximum = large_strategy_document(32, 16);
    std::fs::write(&path, &maximum).unwrap();
    let response = request(&mut session, &Request::StrategyOpen {});
    assert!(serde_json::to_vec(&response).unwrap().len() < frame::LIMIT - 64 * 1024);
    assert!(matches!(
        response,
        HostToUi::Response { result: Reply::StrategyOpen { value }, .. }
            if value.state == StrategyState::Ready
                && value.events.len() == 32
                && value.events.iter().all(|event| {
                    use crate::strategy::{ID_LIMIT, TEXT_LIMIT};
                    event.id.len() == ID_LIMIT
                        && event.name.len() == TEXT_LIMIT
                        && event.class.len() == TEXT_LIMIT
                        && event.track.len() == TEXT_LIMIT
                        && event.strategies.len() == 16
                        && event.strategies.iter().all(|variant| {
                            variant.id.len() == ID_LIMIT && variant.name.len() == TEXT_LIMIT
                        })
                })
    ));

    for (events, variants) in [(33, 1), (1, 17)] {
        let oversized = large_strategy_document(events, variants);
        Document::parse(&oversized).unwrap();
        std::fs::write(&path, &oversized).unwrap();
        assert_eq!(
            request(&mut session, &Request::StrategyOpen {}),
            HostToUi::Failure {
                id: 9,
                error: HostError::Protected
            },
        );
        assert!(matches!(
            request(&mut session, &Request::StrategyView {}),
            HostToUi::Response { result: Reply::StrategyView { value }, .. }
                if value.state == StrategyState::Protected && value.events.is_empty()
        ));
        assert_eq!(std::fs::read(&path).unwrap(), oversized);
        assert!(!data.join("strategy-v2.json.invalid").exists());
    }
}

#[test]
fn strategy_form_at_its_limits_still_fits_the_frame_with_the_largest_collection() {
    use crate::strategy::TEXT_LIMIT;
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let data = fixture.0.join("hub");
    std::fs::create_dir_all(&data).unwrap();
    let path = data.join("strategy-v2.json");
    session.current.access.verified = true;
    session.current.access.strategy = true;
    // every text of the form at the limit, made of the characters JSON escapes
    let name = "\"".repeat(TEXT_LIMIT);
    let mut value: serde_json::Value =
        serde_json::from_slice(&large_strategy_document(32, 16)).unwrap();
    let event = &mut value["events"][0];
    event["team"] = vantare_strategy::document::manual(name.clone().into());
    event["strategies"][0]["note"] = vantare_strategy::document::manual(name.clone().into());
    event["drivers"][0]["name"] = vantare_strategy::document::manual(name.clone().into());
    event["drivers"][0]["ini"] = vantare_strategy::document::manual(name.clone().into());
    std::fs::write(&path, serde_json::to_vec(&value).unwrap()).unwrap();
    let response = request(&mut session, &Request::StrategyOpen {});
    assert!(serde_json::to_vec(&response).unwrap().len() < frame::LIMIT - 64 * 1024);
    let HostToUi::Response {
        result: Reply::StrategyOpen { value },
        ..
    } = response
    else {
        panic!("open the largest collection");
    };
    let form = value.form.expect("a form at the limit of each text");
    for text in [
        &form.fields.name,
        &form.fields.class,
        &form.fields.track,
        &form.fields.team,
        &form.fields.variant_note,
        &form.fields.driver_name,
        &form.fields.driver_initials,
    ] {
        assert_eq!(text.len(), TEXT_LIMIT);
    }
    // a conflict carries the view once more and still fits
    let stale = Request::StrategySelect {
        event_id: "x".into(),
        strategy_id: "y".into(),
        revision: "0".repeat(64),
    };
    let conflict = request(&mut session, &stale);
    assert!(matches!(
        conflict,
        HostToUi::Failure {
            error: HostError::StrategyConflict { .. },
            ..
        }
    ));
    assert!(serde_json::to_vec(&conflict).unwrap().len() < frame::LIMIT);
}

#[test]
#[allow(clippy::too_many_lines)] // One view built field by field.
fn the_largest_view_possible_fits_the_frame_with_a_stated_margin() {
    use crate::strategy::{
        StrategyCalculationView, StrategyCertificate, StrategyComputeForm, StrategyEditStop,
        StrategyEditView, StrategyFields, StrategyMetrics, StrategyPit, StrategyPitService,
        StrategyPlanState, StrategyPlanView, StrategyServiceSteps, StrategySolverFields,
        StrategyStint, StrategyTimeline, TEXT_LIMIT,
    };
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let data = fixture.0.join("hub");
    std::fs::create_dir_all(&data).unwrap();
    session.current.access.verified = true;
    session.current.access.strategy = true;
    std::fs::write(
        data.join("strategy-v2.json"),
        large_strategy_document(32, 16),
    )
    .unwrap();
    let HostToUi::Response {
        result: Reply::StrategyOpen { value },
        ..
    } = request(&mut session, &Request::StrategyOpen {})
    else {
        panic!("open the largest collection");
    };
    // all 28 texts of the form at the limit, made of what JSON escapes
    let quotes = "\"".repeat(TEXT_LIMIT);
    let all = |keys: serde_json::Value| -> serde_json::Value {
        keys.as_object()
            .unwrap()
            .keys()
            .map(|key| (key.clone(), quotes.clone().into()))
            .collect::<serde_json::Map<_, _>>()
            .into()
    };
    let form = StrategyComputeForm {
        fields: serde_json::from_value::<StrategyFields>(all(serde_json::to_value(
            StrategyFields::default(),
        )
        .unwrap()))
        .unwrap(),
        inputs: serde_json::from_value::<StrategySolverFields>(all(serde_json::to_value(
            solver_fields(),
        )
        .unwrap()))
        .unwrap(),
    };
    // a plan with 17 stints and 16 stops, being edited, with the pilot at the limit
    let number = |value: f64| serde_json::Number::from_f64(value).unwrap();
    let stints: Vec<_> = (0..17_u32)
        .map(|index| StrategyStint {
            from_lap: index * 10 + 1,
            to_lap: index * 10 + 10,
        })
        .collect();
    // every stop with both amounts fixed and the longest limits there are
    let widest = || crate::strategy::StrategyAmountLimits::Used {
        arrival: Some(crate::strategy::StrategyAmountRange {
            min: number(123_456.789),
            max: number(123_456.789),
        }),
        range: Some(crate::strategy::StrategyAmountRange {
            min: number(123_456.789),
            max: number(123_456.789),
        }),
        issue: Some(crate::strategy::StrategyAmountIssue::BelowMin),
        fail_lap: Some(u32::MAX),
    };
    let stops: Vec<_> = (0..16_u32)
        .map(|index| StrategyEditStop {
            lap: index * 10 + 10,
            min_lap: index * 10 + 1,
            max_lap: index * 10 + 19,
            fuel_liters: number(123_456.789),
            ve_percent: number(99.5),
            fixed: crate::strategy::StrategyStopFixed {
                fuel_liters: Some(number(123_456.789)),
                ve_percent: Some(number(99.999_999)),
                change_tyres: Some(false),
            },
            pit_seconds: number(123_456.789),
            limits: crate::strategy::StrategyStopLimits::Exact {
                fuel: widest(),
                ve: widest(),
            },
            tyres: widest_tyres(),
        })
        .collect();
    let plan = StrategyPlanView {
        state: StrategyPlanState::Edited,
        compute_id: Some(u32::MAX),
        result: Some(Box::new(StrategyCalculationView {
            certificate: Some(StrategyCertificate::Proven),
            steps: StrategyServiceSteps {
                fuel_liters: Some(number(1.0)),
                ve_percent: Some(number(1.0)),
            },
            degraded: false,
            reason: None,
            metrics: Some(StrategyMetrics {
                total_seconds: number(123_456.789),
                laps: 170,
                pit_count: 16,
                fuel_reserve_real_laps: Some(number(1.5)),
                fuel_reserve_required_laps: number(1.5),
            }),
            timeline: Some(StrategyTimeline {
                pilot: quotes.clone(),
                base_pace_seconds: number(123.456),
                fuel_start_liters: number(123_456.789),
                fuel_finish_liters: number(123_456.789),
                ve_start_percent: number(100.0),
                ve_finish_percent: number(100.0),
                stints: stints.clone(),
                pits: (0..16_u32)
                    .map(|index| StrategyPit {
                        lap: index * 10 + 10,
                        fuel_liters: number(123_456.789),
                        ve_percent: number(99.5),
                        change_tyres: true,
                        service: StrategyPitService::Sequential,
                        pit_seconds: number(123_456.789),
                        pinned: crate::strategy::StrategyPitPinned {
                            fuel_liters: true,
                            ve_percent: true,
                            change_tyres: true,
                        },
                    })
                    .collect(),
            }),
        })),
        edit: Some(StrategyEditView {
            stints,
            stops,
            can_reset: true,
            error: None,
            cause: Some(crate::strategy::StrategyEditCause::FixedAmountUnreachable {
                stop: u32::MAX,
            }),
            automatic: Some(crate::strategy::StrategyAutomaticPlan {
                total_seconds: number(123_456.789),
                fuel_finish_liters: number(123_456.789),
                ve_finish_percent: number(99.999_999),
            }),
        }),
        ..StrategyPlanView::default()
    };
    let mut view = value;
    view.form = Some(Box::new(form));
    // next to the proposal, the accepted plan: the same full plan, the 25 entries
    // that can make it stale each changed (texts of the limit made of what JSON
    // escapes), a cause and a comparison
    let kept = plan.result.clone().unwrap();
    let changes = crate::strategy::StrategyField::ALL
        .iter()
        .filter(|field| {
            !matches!(
                field,
                crate::strategy::StrategyField::Name
                    | crate::strategy::StrategyField::VariantName
                    | crate::strategy::StrategyField::VariantNote
            )
        })
        .map(|&field| crate::strategy::StrategyChange {
            field,
            before: Some("\"".repeat(crate::strategy::STRATEGY_CHANGE_TEXT_LIMIT)),
            after: Some("\"".repeat(crate::strategy::STRATEGY_CHANGE_TEXT_LIMIT)),
        })
        .collect::<Vec<_>>();
    assert_eq!(changes.len(), crate::strategy::StrategyField::ALL.len() - 3);
    view.plan = StrategyPlanView {
        accepted: Some(Box::new(crate::strategy::StrategyAcceptedView {
            state: crate::strategy::StrategyAcceptedState::StaleUnreachable,
            accepted_at: "2026-11-19T18:42:00.123456789+00:00".into(),
            saved: true,
            result: *kept,
            changes,
            unreachable: Some(crate::strategy::StrategyUnreachable {
                cause: crate::strategy::StrategyUnreachableCause::ScheduleMismatch,
                fail_lap: Some(u32::MAX),
            }),
            compare: Some(crate::strategy::StrategyCompare {
                same: false,
                delta_seconds: serde_json::Number::from_f64(f64::MAX).unwrap(),
            }),
        })),
        ..plan
    };
    for event in &mut view.events {
        event.accepted_plan = crate::strategy::StrategyAcceptedMark::Stale;
    }
    let response = HostToUi::Response {
        id: u32::MAX,
        result: Reply::StrategyOpen {
            value: view.clone(),
        },
    };
    let conflict = HostToUi::Failure {
        id: u32::MAX,
        error: HostError::StrategyConflict {
            current: Box::new(view),
        },
    };
    // the margin stays for the envelope and for growth: 24 KiB at least
    for (case, message) in [("response", response), ("conflict", conflict)] {
        let size = serde_json::to_vec(&message).unwrap().len() + 1;
        assert!(
            size + 24 * 1024 <= frame::LIMIT,
            "{case}: {size} B of {} B",
            frame::LIMIT
        );
    }
}

fn open_strategy(session: &mut Session) -> crate::strategy::StrategyView {
    session.current.access.verified = true;
    session.current.access.strategy = true;
    let HostToUi::Response {
        result: Reply::StrategyOpen { value },
        ..
    } = request(session, &Request::StrategyOpen {})
    else {
        panic!("open Strategy");
    };
    value
}

fn create_strategy(
    session: &mut Session,
    revision: &str,
    name: &str,
) -> crate::strategy::StrategyView {
    let HostToUi::Response {
        result: Reply::StrategyCreate { value },
        ..
    } = request(
        session,
        &Request::StrategyCreate {
            revision: revision.into(),
            fields: Box::new(crate::strategy::StrategyFields {
                name: name.into(),
                duration_minutes: "90".into(),
                fuel_capacity_liters: "82".into(),
                pit_transit_seconds: "25".into(),
                ..Default::default()
            }),
            base_pace_seconds: None,
            fuel_per_lap_liters: None,
            inputs: None,
        },
    )
    else {
        panic!("create Strategy draft");
    };
    assert!(value.dirty);
    value
}

#[test]
fn strategy_host_restart_loads_only_the_saved_document_as_clean() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let empty = open_strategy(&mut session);
    let first = create_strategy(&mut session, &empty.revision, "Saved");
    let HostToUi::Response {
        result: Reply::StrategySave { value: saved },
        ..
    } = request(
        &mut session,
        &Request::StrategySave {
            revision: first.revision,
        },
    )
    else {
        panic!("save first Strategy draft");
    };
    assert!(!saved.dirty);
    assert_eq!(saved.events.len(), 1);
    assert_eq!(saved.events[0].name, "Saved");

    let temporary = create_strategy(&mut session, &saved.revision, "Unsaved");
    assert_eq!(temporary.events.len(), 2);
    assert_eq!(temporary.events[1].name, "Unsaved");
    drop(session);

    let reopened = open_strategy(&mut fixture.session());
    assert_eq!(reopened, saved);
    assert!(!reopened.dirty);
}

#[test]
fn strategy_save_creates_the_primary_only_under_the_host_data_dir() {
    use serde_json::json;

    let fixture = Fixture::new();
    let mut session = fixture.session();
    let empty = open_strategy(&mut session);
    let draft = create_strategy(&mut session, &empty.revision, "Saved");
    let data_dir = fixture.0.join("hub");
    let primary = data_dir.join("strategy-v2.json");
    let outside = fixture.0.join("strategy-v2.json");
    assert!(!primary.exists());

    let save = json!({
        "kind": "request",
        "id": 9,
        "request": { "method": "strategy.save", "revision": draft.revision },
    });
    for field in ["path", "dataDir", "destination"] {
        let mut invalid = save.clone();
        invalid["request"][field] = json!(outside.to_string_lossy());
        assert!(
            serde_json::from_value::<UiToHost>(invalid).is_err(),
            "{field}"
        );
    }
    assert!(!primary.exists());
    assert!(!outside.exists());

    let UiToHost::Request { request: save, .. } = serde_json::from_value(save).unwrap() else {
        panic!("save request decoded");
    };
    assert!(matches!(
        request(&mut session, &save),
        HostToUi::Response { result: Reply::StrategySave { value }, .. } if !value.dirty
    ));
    let written = std::fs::read(&primary).unwrap();
    let doc = vantare_strategy::document::Document::parse(&written).unwrap();
    assert_eq!(doc.value()["events"][0]["name"]["value"], "Saved");
    assert!(!outside.exists());
}

#[test]
fn switching_account_generation_clears_a_dirty_strategy_at_dispatch() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    session.current.account_generation = Some("a".repeat(64));
    let empty = open_strategy(&mut session);
    let draft = create_strategy(&mut session, &empty.revision, "Account A only");

    session.current.account_generation = Some("b".repeat(64));
    let denied = HostToUi::Failure {
        id: 9,
        error: HostError::Denied,
    };
    assert_eq!(request(&mut session, &Request::StrategyView {}), denied);
    assert_eq!(
        request(
            &mut session,
            &Request::StrategySave {
                revision: draft.revision
            }
        ),
        denied
    );
    assert_eq!(open_strategy(&mut session), empty);
    assert!(!fixture.0.join("hub/strategy-v2.json").exists());
}

#[test]
fn calculation_is_nonblocking_and_close_retires_its_result() {
    use crate::strategy::StrategyPlanState;
    use std::sync::{atomic::Ordering, mpsc};
    use vantare_strategy::document::Document;

    let fixture = Fixture::new();
    let mut session = fixture.session();
    let empty = open_strategy(&mut session);
    let draft = create_strategy(&mut session, &empty.revision, "Original");
    let (ready, started) = mpsc::sync_channel(1);
    let (release, wait) = mpsc::sync_channel(1);
    let (cancelled, observed) = mpsc::sync_channel(1);
    session.strategy.test_start_calculation(move |cancel| {
        ready.send(()).unwrap();
        wait.recv().unwrap();
        cancelled.send(cancel.load(Ordering::Relaxed)).unwrap();
        Document::empty("2026-11-18T00:00:00Z").unwrap()
    });
    started.recv().unwrap();
    assert!(matches!(
        request(&mut session, &Request::StrategyView {}),
        HostToUi::Response { result: Reply::StrategyView { value }, .. }
            if value.plan.state == StrategyPlanState::Calculating && value.events == draft.events
    ));

    let mut pipe = Pipe::new(Vec::new());
    session
        .request_close_at(&mut pipe, CloseReason::ControlEof, Instant::now())
        .unwrap();
    release.send(()).unwrap();
    assert!(observed.recv().unwrap());
    session.strategy.test_join_calculation();
    assert!(matches!(
        request(&mut session, &Request::StrategyView {}),
        HostToUi::Failure {
            error: HostError::Denied,
            ..
        }
    ));
    assert!(!fixture.0.join("hub/strategy-v2.json").exists());
}

#[test]
fn invalid_compute_input_does_not_modify_the_draft_or_disk() {
    use crate::strategy::StrategyPlanError;
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let empty = open_strategy(&mut session);
    let draft = create_strategy(&mut session, &empty.revision, "Original");
    let request_json = serde_json::json!({
        "kind": "request",
        "id": 9,
        "request": {
            "method": "strategy.compute",
            "revision": draft.revision,
            "eventId": draft.active_event_id,
            "strategyId": draft.active_strategy_id,
            "form": {
                "fields": {
                    "name": "Changed", "durationMinutes": "90", "fuelCapacityLiters": "82",
                    "pitTransitSeconds": "25", "track": "", "class": "", "variantName": "Base",
                    "variantNote": "", "variantMode": "dry", "startAt": "", "team": "",
                    "driverName": "Pilot", "driverInitials": "PI"
                },
                "inputs": {
                    "basePaceSeconds": "0", "fuelPerLapLiters": "1.83", "raceLaps": "3",
                    "veCapacityPercent": "", "vePerLapPercent": "", "tyreLifeLaps": "",
                    "degradationSeconds": "", "refuelRate": "", "veRate": "",
                    "tyreServiceSeconds": "", "formationSeconds": "", "fuelStep": "",
                    "veStep": "", "reserveLaps": "", "serviceMode": "parallel"
                }
            }
        }
    });
    let UiToHost::Request {
        request: compute, ..
    } = serde_json::from_value(request_json).unwrap()
    else {
        panic!("compute request decoded");
    };
    assert!(matches!(
        request(&mut session, &compute),
        HostToUi::Response {
            result: Reply::StrategyCompute { .. },
            ..
        }
    ));
    session.strategy.test_join_calculation();
    assert!(matches!(
        request(&mut session, &Request::StrategyView {}),
        HostToUi::Response { result: Reply::StrategyView { value }, .. }
            if value.plan.error == Some(StrategyPlanError::InvalidInput)
                && value.revision == draft.revision && value.events == draft.events
    ));
    assert!(!fixture.0.join("hub/strategy-v2.json").exists());
}

#[test]
#[allow(clippy::too_many_lines)] // One view built field by field.
fn bounded_strategy_timeline_and_edit_fit_even_with_a_full_document_view() {
    use crate::strategy::{
        STRATEGY_PIT_LIMIT, StrategyCalculationView, StrategyCertificate, StrategyMetrics,
        StrategyPit, StrategyPitService, StrategyPlanState, StrategyPlanView, StrategyServiceSteps,
        StrategyStint, StrategyTimeline, TEXT_LIMIT,
    };
    use serde_json::Number;

    let fixture = Fixture::new();
    let data = fixture.0.join("hub");
    std::fs::create_dir_all(&data).unwrap();
    std::fs::write(
        data.join("strategy-v2.json"),
        large_strategy_document(32, 16),
    )
    .unwrap();
    let mut value = open_strategy(&mut fixture.session());
    let amount = Number::from_f64(f64::MAX).unwrap();
    value.plan = StrategyPlanView {
        state: StrategyPlanState::Calculated,
        compute_id: Some(u32::MAX),
        result: Some(Box::new(StrategyCalculationView {
            certificate: Some(StrategyCertificate::Proven),
            steps: StrategyServiceSteps {
                fuel_liters: Some(amount.clone()),
                ve_percent: Some(amount.clone()),
            },
            degraded: true,
            reason: None,
            metrics: Some(StrategyMetrics {
                total_seconds: amount.clone(),
                laps: u32::MAX,
                pit_count: u32::try_from(STRATEGY_PIT_LIMIT).unwrap(),
                fuel_reserve_real_laps: Some(amount.clone()),
                fuel_reserve_required_laps: amount.clone(),
            }),
            timeline: Some(StrategyTimeline {
                pilot: "\"".repeat(TEXT_LIMIT),
                base_pace_seconds: amount.clone(),
                fuel_start_liters: amount.clone(),
                fuel_finish_liters: amount.clone(),
                ve_start_percent: amount.clone(),
                ve_finish_percent: amount.clone(),
                stints: vec![
                    StrategyStint {
                        from_lap: u32::MAX,
                        to_lap: u32::MAX
                    };
                    STRATEGY_PIT_LIMIT + 1
                ],
                pits: vec![
                    StrategyPit {
                        lap: u32::MAX,
                        fuel_liters: amount.clone(),
                        ve_percent: amount,
                        change_tyres: true,
                        service: StrategyPitService::Sequential,
                        pit_seconds: Number::from_f64(f64::MAX).unwrap(),
                        pinned: crate::strategy::StrategyPitPinned::default(),
                    };
                    STRATEGY_PIT_LIMIT
                ],
            }),
        })),
        error: None,
        error_field: None,
        accepted: None,
        edit: Some(crate::strategy::StrategyEditView {
            stints: vec![
                StrategyStint {
                    from_lap: u32::MAX,
                    to_lap: u32::MAX
                };
                STRATEGY_PIT_LIMIT + 1
            ],
            stops: vec![
                crate::strategy::StrategyEditStop {
                    lap: u32::MAX,
                    min_lap: u32::MAX,
                    max_lap: u32::MAX,
                    fuel_liters: Number::from_f64(f64::MAX).unwrap(),
                    ve_percent: Number::from_f64(f64::MAX).unwrap(),
                    fixed: crate::strategy::StrategyStopFixed {
                        fuel_liters: Number::from_f64(f64::MAX),
                        ve_percent: Number::from_f64(f64::MAX),
                        change_tyres: Some(false),
                    },
                    pit_seconds: Number::from_f64(f64::MAX).unwrap(),
                    limits: crate::strategy::StrategyStopLimits::Exact {
                        fuel: widest_limits(),
                        ve: widest_limits(),
                    },
                    tyres: widest_tyres(),
                };
                STRATEGY_PIT_LIMIT
            ],
            can_reset: true,
            error: Some(StrategyEditError::ScheduleNotPreserved),
            cause: Some(crate::strategy::StrategyEditCause::FixedAmountUnreachable {
                stop: u32::MAX,
            }),
            automatic: Some(crate::strategy::StrategyAutomaticPlan {
                total_seconds: Number::from_f64(f64::MAX).unwrap(),
                fuel_finish_liters: Number::from_f64(f64::MAX).unwrap(),
                ve_finish_percent: Number::from_f64(f64::MAX).unwrap(),
            }),
        }),
    };
    let mut pipe = Pipe::new(Vec::new());
    let message = HostToUi::Response {
        id: 9,
        result: Reply::StrategyView { value },
    };
    frame::write(&mut pipe, &message).unwrap();
    assert!(pipe.into_inner().len() <= frame::LIMIT);
}

/// The limits of an amount with every number as long as a number can be.
fn widest_limits() -> crate::strategy::StrategyAmountLimits {
    let range = || {
        Some(crate::strategy::StrategyAmountRange {
            min: serde_json::Number::from_f64(f64::MAX).unwrap(),
            max: serde_json::Number::from_f64(f64::MAX).unwrap(),
        })
    };
    crate::strategy::StrategyAmountLimits::Used {
        arrival: range(),
        range: range(),
        issue: Some(crate::strategy::StrategyAmountIssue::BelowMin),
        fail_lap: Some(u32::MAX),
    }
}

fn confirm_fields(name: &str) -> crate::strategy::StrategyFields {
    crate::strategy::StrategyFields {
        name: name.into(),
        duration_minutes: "90".into(),
        fuel_capacity_liters: "82".into(),
        pit_transit_seconds: "25".into(),
        track: "Fuji".into(),
        class: "GT3".into(),
        variant_name: "Base".into(),
        variant_mode: "dry".into(),
        ..Default::default()
    }
}

/// A short, fuel-only race: the solver proves it within milliseconds.
fn solver_fields() -> crate::strategy::StrategySolverFields {
    crate::strategy::StrategySolverFields {
        base_pace_seconds: "90.5".into(),
        fuel_per_lap_liters: "1.83".into(),
        race_laps: "10".into(),
        ve_capacity_percent: "0".into(),
        ve_per_lap_percent: "0".into(),
        tyre_life_laps: "30".into(),
        degradation_seconds: "0".into(),
        refuel_rate: "4".into(),
        ve_rate: "2.5".into(),
        tyre_service_seconds: "30".into(),
        formation_seconds: "0".into(),
        fuel_step: "1".into(),
        ve_step: "1".into(),
        reserve_laps: "0".into(),
        service_mode: "parallel".into(),
    }
}

fn compute_with(
    draft: &crate::strategy::StrategyView,
    inputs: crate::strategy::StrategySolverFields,
) -> Request {
    Request::StrategyCompute {
        event_id: draft.active_event_id.clone().unwrap(),
        strategy_id: draft.active_strategy_id.clone().unwrap(),
        revision: draft.revision.clone(),
        form: Box::new(crate::strategy::StrategyComputeForm {
            fields: confirm_fields("Original"),
            inputs,
        }),
    }
}

fn saved_strategy(session: &mut Session) -> crate::strategy::StrategyView {
    let empty = open_strategy(session);
    let draft = create_strategy(session, &empty.revision, "Original");
    let HostToUi::Response {
        result: Reply::StrategySave { value },
        ..
    } = request(
        session,
        &Request::StrategySave {
            revision: draft.revision,
        },
    )
    else {
        panic!("save Strategy draft");
    };
    assert!(!value.dirty);
    value
}

fn view_strategy(session: &mut Session) -> crate::strategy::StrategyView {
    let HostToUi::Response {
        result: Reply::StrategyView { value },
        ..
    } = request(session, &Request::StrategyView {})
    else {
        panic!("view Strategy");
    };
    value
}

fn compute_strategy(
    session: &mut Session,
    saved: &crate::strategy::StrategyView,
) -> crate::strategy::StrategyView {
    let HostToUi::Response {
        result: Reply::StrategyCompute { value },
        ..
    } = request(session, &compute_with(saved, solver_fields()))
    else {
        panic!("compute Strategy");
    };
    value
}

fn cancel(session: &mut Session, compute_id: u32) -> crate::strategy::StrategyView {
    let HostToUi::Response {
        result: Reply::StrategyCancel { value },
        ..
    } = request(session, &Request::StrategyCancel { compute_id })
    else {
        panic!("cancel Strategy calculation");
    };
    value
}

/// A worker that blocks until released; the receiver reports its cancel flag.
struct Held {
    release: std::sync::mpsc::SyncSender<()>,
    observed: std::sync::mpsc::Receiver<bool>,
}

fn hold(session: &mut Session) -> Held {
    use std::sync::{atomic::Ordering, mpsc};
    use vantare_strategy::document::Document;
    let (ready, started) = mpsc::sync_channel(1);
    let (release, wait) = mpsc::sync_channel(1);
    let (cancelled, observed) = mpsc::sync_channel(1);
    session.strategy.test_start_calculation(move |cancel| {
        ready.send(()).unwrap();
        wait.recv().unwrap();
        cancelled.send(cancel.load(Ordering::Relaxed)).unwrap();
        Document::empty("2026-11-18T00:00:00Z").unwrap()
    });
    started.recv().unwrap();
    Held { release, observed }
}

#[test]
fn a_real_calculation_returns_its_id_applies_its_draft_and_only_save_writes_the_file() {
    use crate::strategy::StrategyPlanState;
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let saved = saved_strategy(&mut session);
    let path = fixture.0.join("hub/strategy-v2.json");
    let before = std::fs::read(&path).unwrap();

    let started = compute_strategy(&mut session, &saved);
    assert_eq!(started.plan.state, StrategyPlanState::Calculating);
    let id = started
        .plan
        .compute_id
        .expect("the compute reply carries the id");
    assert!(!started.dirty);
    session.strategy.test_join_calculation();
    assert_eq!(
        std::fs::read(&path).unwrap(),
        before,
        "compute never writes"
    );

    let calculated = view_strategy(&mut session);
    assert_eq!(calculated.plan.state, StrategyPlanState::Calculated);
    assert_eq!(calculated.plan.compute_id, Some(id));
    assert!(calculated.dirty);
    assert_ne!(calculated.revision, saved.revision);
    let result = calculated.plan.result.as_ref().unwrap();
    assert!(!result.degraded);
    assert_eq!(result.metrics.as_ref().unwrap().laps, 10);
    assert!(result.timeline.is_some());

    let HostToUi::Response {
        result: Reply::StrategySave { value },
        ..
    } = request(
        &mut session,
        &Request::StrategySave {
            revision: calculated.revision.clone(),
        },
    )
    else {
        panic!("save calculated draft");
    };
    assert!(!value.dirty);
    let written = std::fs::read(&path).unwrap();
    assert_ne!(written, before);
    assert!(
        String::from_utf8(written)
            .unwrap()
            .contains("nativeScalarInput")
    );
}

#[test]
fn compute_is_busy_while_a_calculation_runs_and_cancel_retires_it() {
    use crate::strategy::StrategyPlanState;
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let saved = saved_strategy(&mut session);
    let held = hold(&mut session);
    let running = view_strategy(&mut session);
    let id = running.plan.compute_id.unwrap();
    assert_eq!(
        request(&mut session, &compute_with(&saved, solver_fields())),
        HostToUi::Failure {
            id: 9,
            error: HostError::Busy
        }
    );
    let cancelled = cancel(&mut session, id);
    assert_eq!(cancelled.plan.state, StrategyPlanState::Uncalculated);
    assert_eq!(cancelled.plan.compute_id, None);
    held.release.send(()).unwrap();
    assert!(held.observed.recv().unwrap());
    session.strategy.test_join_calculation();
    let after = view_strategy(&mut session);
    assert_eq!(after.revision, saved.revision, "late result is discarded");
    assert_eq!(after.plan.state, StrategyPlanState::Uncalculated);
}

#[test]
fn a_late_cancel_of_calculation_a_does_not_stop_the_newer_calculation_b() {
    use crate::strategy::StrategyPlanState;
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let saved = saved_strategy(&mut session);
    let held = hold(&mut session);
    let a = view_strategy(&mut session).plan.compute_id.unwrap();
    assert_eq!(
        cancel(&mut session, a).plan.state,
        StrategyPlanState::Uncalculated
    );
    held.release.send(()).unwrap();
    assert!(held.observed.recv().unwrap());
    session.strategy.test_join_calculation();

    let b = compute_strategy(&mut session, &saved)
        .plan
        .compute_id
        .unwrap();
    assert_ne!(a, b, "every calculation has its own id");
    let late = cancel(&mut session, a);
    assert_eq!(late.plan.compute_id, Some(b));
    assert_ne!(late.plan.state, StrategyPlanState::Uncalculated);
    session.strategy.test_join_calculation();
    let done = view_strategy(&mut session);
    assert_eq!(done.plan.state, StrategyPlanState::Calculated);
    assert_eq!(done.plan.compute_id, Some(b));
    assert!(done.dirty, "B finished and its draft was applied");
    // Cancelling a finished calculation, or the reserved id 0, never changes it.
    assert_eq!(cancel(&mut session, b), done);
    assert_eq!(
        request(&mut session, &Request::StrategyCancel { compute_id: 0 }),
        HostToUi::Failure {
            id: 9,
            error: HostError::Rejected
        }
    );
}

#[test]
fn confirming_during_a_calculation_discards_its_late_document() {
    use crate::strategy::StrategyPlanState;
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let saved = saved_strategy(&mut session);
    let held = hold(&mut session);
    let HostToUi::Response {
        result: Reply::StrategyConfirm { value: confirmed },
        ..
    } = request(
        &mut session,
        &Request::StrategyConfirm {
            event_id: saved.active_event_id.clone().unwrap(),
            strategy_id: saved.active_strategy_id.clone().unwrap(),
            revision: saved.revision.clone(),
            fields: Box::new(confirm_fields("Changed")),
            inputs: None,
        },
    )
    else {
        panic!("confirm during calculation");
    };
    assert!(confirmed.dirty);
    assert_ne!(confirmed.revision, saved.revision);
    held.release.send(()).unwrap();
    session.strategy.test_join_calculation();
    let after = view_strategy(&mut session);
    assert_eq!(after.revision, confirmed.revision);
    assert_eq!(after.events, confirmed.events);
    assert_ne!(after.plan.state, StrategyPlanState::Calculated);
}

#[test]
fn a_licence_refresh_on_the_same_account_keeps_the_dirty_draft_and_the_calculation() {
    use crate::strategy::StrategyPlanState;
    let fixture = Fixture::new();
    let mut session = fixture.session();
    session.current.account_generation = Some("a".repeat(64));
    let saved = saved_strategy(&mut session);
    let draft = {
        let HostToUi::Response {
            result: Reply::StrategyConfirm { value },
            ..
        } = request(
            &mut session,
            &Request::StrategyConfirm {
                event_id: saved.active_event_id.clone().unwrap(),
                strategy_id: saved.active_strategy_id.clone().unwrap(),
                revision: saved.revision.clone(),
                fields: Box::new(confirm_fields("Dirty")),
                inputs: None,
            },
        )
        else {
            panic!("dirty draft");
        };
        assert!(value.dirty);
        value
    };
    let held = hold(&mut session);
    let running = view_strategy(&mut session);
    let id = running.plan.compute_id.unwrap();

    // The refresh re-reads access and identity: each intermediate value denies
    // requests but must not throw the work away.
    let denied = HostToUi::Failure {
        id: 9,
        error: HostError::Denied,
    };
    session.current.access.blocked = true;
    assert_eq!(request(&mut session, &Request::StrategyView {}), denied);
    session.current.access.blocked = false;
    session.current.account_generation = None;
    assert_eq!(request(&mut session, &Request::StrategyView {}), denied);
    session.current.access.verified = false;
    assert_eq!(request(&mut session, &Request::StrategyView {}), denied);
    session.current.access.verified = true;
    session.current.access.strategy = true;
    session.current.account_generation = Some("a".repeat(64));

    let back = view_strategy(&mut session);
    assert_eq!(back.revision, draft.revision);
    assert!(back.dirty);
    assert_eq!(back.plan.state, StrategyPlanState::Calculating);
    assert_eq!(back.plan.compute_id, Some(id));
    held.release.send(()).unwrap();
    assert!(
        !held.observed.recv().unwrap(),
        "the calculation was never cancelled"
    );

    // A different account does discard both.
    session.current.account_generation = Some("b".repeat(64));
    assert_eq!(request(&mut session, &Request::StrategyView {}), denied);
    session.current.account_generation = Some("a".repeat(64));
    assert_eq!(request(&mut session, &Request::StrategyView {}), denied);
}

#[test]
fn invalid_input_names_the_field_to_blame_for_a_text_or_a_limit() {
    use crate::strategy::{StrategyField, StrategyPlanError, StrategyPlanState};
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let saved = saved_strategy(&mut session);
    let mut bad_number = solver_fields();
    bad_number.race_laps = "diez".into();
    let mut semantic = solver_fields();
    semantic.base_pace_seconds = "0".into();
    for (inputs, field) in [
        (bad_number, Some(StrategyField::RaceLaps)),
        (semantic, Some(StrategyField::BasePaceSeconds)),
    ] {
        assert!(matches!(
            request(&mut session, &compute_with(&saved, inputs)),
            HostToUi::Response {
                result: Reply::StrategyCompute { .. },
                ..
            }
        ));
        session.strategy.test_join_calculation();
        let view = view_strategy(&mut session);
        assert_eq!(view.plan.state, StrategyPlanState::Error);
        assert_eq!(view.plan.error, Some(StrategyPlanError::InvalidInput));
        assert_eq!(view.plan.error_field, field);
        assert!(view.plan.compute_id.is_some());
        assert_eq!(view.revision, saved.revision);
    }
}

// ---- Plan editing (E3) ----

use crate::strategy::{StrategyEditError, StrategyPlanState, StrategyView};

/// A race with a six-lap tank, so that its plan has several stops within milliseconds.
fn edit_compute(draft: &StrategyView) -> Request {
    let mut request = compute_with(
        draft,
        crate::strategy::StrategySolverFields {
            race_laps: "22".into(),
            ..solver_fields()
        },
    );
    if let Request::StrategyCompute { form, .. } = &mut request {
        form.fields.fuel_capacity_liters = "12".into();
    }
    request
}

fn compute_ok(session: &mut Session, view: &StrategyView) -> StrategyView {
    let HostToUi::Response {
        result: Reply::StrategyCompute { value },
        ..
    } = request(session, &edit_compute(view))
    else {
        panic!("compute Strategy");
    };
    value
}

/// A clean, saved strategy whose calculation (22 laps) is the current plan.
fn planned_strategy(session: &mut Session) -> StrategyView {
    let saved = saved_strategy(session);
    compute_ok(session, &saved);
    session.strategy.test_join_calculation();
    let calculated = view_strategy(session);
    assert_eq!(calculated.plan.state, StrategyPlanState::Calculated);
    let HostToUi::Response {
        result: Reply::StrategySave { value },
        ..
    } = request(
        session,
        &Request::StrategySave {
            revision: calculated.revision,
        },
    )
    else {
        panic!("save the calculated draft");
    };
    assert!(!value.dirty);
    assert!(value.plan.edit.is_some(), "the plan is editable");
    value
}

fn boundary(view: &StrategyView, index: u32, lap: u32) -> Request {
    Request::StrategyMoveBoundary {
        revision: view.revision.clone(),
        compute_id: view.plan.compute_id.unwrap(),
        index,
        lap,
    }
}

fn stop(view: &StrategyView, index: u32, delta: i8) -> Request {
    Request::StrategyMoveStop {
        revision: view.revision.clone(),
        compute_id: view.plan.compute_id.unwrap(),
        index,
        delta,
    }
}

fn recalculate(view: &StrategyView) -> Request {
    Request::StrategyRecalculate {
        revision: view.revision.clone(),
        compute_id: view.plan.compute_id.unwrap(),
    }
}

fn reset_edit(view: &StrategyView) -> Request {
    Request::StrategyResetEdit {
        revision: view.revision.clone(),
        compute_id: view.plan.compute_id.unwrap(),
    }
}

fn edited(session: &mut Session, sent: &Request) -> StrategyView {
    match request(session, sent) {
        HostToUi::Response {
            result:
                Reply::StrategyMoveBoundary { value }
                | Reply::StrategyMoveStop { value }
                | Reply::StrategyRecalculate { value }
                | Reply::StrategyResetEdit { value },
            ..
        } => value,
        other => panic!("edit reply: {other:?}"),
    }
}

fn failure(session: &mut Session, sent: &Request) -> HostError {
    match request(session, sent) {
        HostToUi::Failure { error, .. } => error,
        other => panic!("expected a failure: {other:?}"),
    }
}

fn stop_laps(view: &StrategyView) -> Vec<u32> {
    view.plan
        .edit
        .as_ref()
        .unwrap()
        .stops
        .iter()
        .map(|stop| stop.lap)
        .collect()
}

/// The plan with stop 1 moved one lap (later if it can, else earlier).
fn moved_plan(session: &mut Session) -> (StrategyView, StrategyView) {
    let view = planned_strategy(session);
    let mut moved = edited(session, &stop(&view, 1, 1));
    if moved.plan.state != StrategyPlanState::Edited {
        moved = edited(session, &stop(&moved, 1, -1));
    }
    assert_eq!(moved.plan.state, StrategyPlanState::Edited);
    (view, moved)
}

/// A boundary move after which every stint still fits the six laps of a tank.
fn a_move_the_tank_allows(view: &StrategyView) -> (u32, u32) {
    let stops = stop_laps(view);
    for (index, &lap) in stops.iter().enumerate() {
        for target in [lap.wrapping_sub(1), lap + 1] {
            let mut bounds = vec![0];
            bounds.extend(&stops);
            bounds.push(22);
            bounds[index + 1] = target;
            if bounds
                .windows(2)
                .all(|pair| (1..=6).contains(&pair[1].wrapping_sub(pair[0])))
            {
                return (u32::try_from(index).unwrap(), target);
            }
        }
    }
    panic!("no move keeps the plan feasible: {stops:?}");
}

/// A recalculation that blocks until released, then fails with a recognisable error.
fn hold_recalculation(session: &mut Session) -> Held {
    use std::sync::{atomic::Ordering, mpsc};
    let (ready, started) = mpsc::sync_channel(1);
    let (release, wait) = mpsc::sync_channel(1);
    let (cancelled, observed) = mpsc::sync_channel(1);
    session.strategy.test_start_recalculation(move |cancel| {
        ready.send(()).unwrap();
        wait.recv().unwrap();
        cancelled.send(cancel.load(Ordering::Relaxed)).unwrap();
        Err(StrategyEditError::EventRulesConflict)
    });
    started.recv().unwrap();
    Held { release, observed }
}

#[test]
fn a_feasible_plan_exposes_its_editable_schedule_with_the_solvers_amounts() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let view = planned_strategy(&mut session);
    let timeline = view
        .plan
        .result
        .as_ref()
        .unwrap()
        .timeline
        .as_ref()
        .unwrap();
    let edit = view.plan.edit.as_ref().unwrap();
    assert_eq!(edit.stints, timeline.stints);
    assert_eq!(edit.stops.len(), timeline.pits.len());
    assert!(edit.stops.len() >= 2);
    for (stop, pit) in edit.stops.iter().zip(&timeline.pits) {
        assert_eq!(stop.lap, pit.lap);
        assert_eq!(stop.fuel_liters, pit.fuel_liters);
        assert_eq!(stop.ve_percent, pit.ve_percent);
        assert!((stop.min_lap..=stop.max_lap).contains(&stop.lap));
    }
    assert!(!edit.can_reset);
    assert_eq!(edit.error, None);
    assert_eq!(view.plan.state, StrategyPlanState::Calculated);
}

#[test]
fn a_plan_that_is_not_feasible_or_not_calculated_has_no_edit() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let saved = saved_strategy(&mut session);
    assert_eq!(saved.plan.edit, None);
    let started = compute_ok(&mut session, &saved);
    assert_eq!(started.plan.edit, None, "while it calculates");
    session.strategy.test_join_calculation();
    let mut impossible = edit_compute(&view_strategy(&mut session));
    if let Request::StrategyCompute { form, .. } = &mut impossible {
        form.fields.fuel_capacity_liters = "1".into(); // less than one lap of fuel
    }
    let HostToUi::Response { .. } = request(&mut session, &impossible) else {
        panic!("compute impossible race");
    };
    session.strategy.test_join_calculation();
    assert_eq!(
        view_strategy(&mut session).plan.edit,
        None,
        "no plan, no edit"
    );
}

#[test]
fn moving_a_boundary_or_a_stop_edits_only_the_plan_in_memory() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let view = planned_strategy(&mut session);
    let path = fixture.0.join("hub/strategy-v2.json");
    let bytes = std::fs::read(&path).unwrap();
    let stop_1 = view.plan.edit.as_ref().unwrap().stops[1].clone();
    let lap = if stop_1.lap < stop_1.max_lap {
        stop_1.lap + 1
    } else {
        stop_1.lap - 1
    };

    let moved = edited(&mut session, &boundary(&view, 1, lap));
    assert_eq!(moved.plan.state, StrategyPlanState::Edited);
    assert_eq!(
        moved.plan.compute_id, view.plan.compute_id,
        "same plan, same id"
    );
    assert_eq!(
        moved.plan.result, view.plan.result,
        "the result is still the base plan"
    );
    assert_eq!(stop_laps(&moved)[1], lap);
    assert!(moved.plan.edit.as_ref().unwrap().can_reset);
    // Decision 6 of the design: the file is not "unsaved" because of a move.
    assert!(!moved.dirty);
    assert_eq!(moved.revision, view.revision);
    assert_eq!(std::fs::read(&path).unwrap(), bytes);

    let stopped = edited(&mut session, &stop(&moved, 0, -1));
    assert!(!stopped.dirty);
    assert_eq!(stopped.revision, view.revision);
    let HostToUi::Response {
        result: Reply::StrategySave { value: saved },
        ..
    } = request(
        &mut session,
        &Request::StrategySave {
            revision: stopped.revision.clone(),
        },
    )
    else {
        panic!("save with a pending edit");
    };
    assert_eq!(
        std::fs::read(&path).unwrap(),
        bytes,
        "the edit is not saved"
    );
    assert_eq!(
        saved.plan.state,
        StrategyPlanState::Edited,
        "it stays pending"
    );
}

#[test]
fn an_obsolete_compute_id_or_revision_is_a_conflict_with_the_current_view() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let view = planned_strategy(&mut session);
    let id = view.plan.compute_id.unwrap();
    let lap = view.plan.edit.as_ref().unwrap().stops[0].lap;
    for sent in [
        Request::StrategyMoveBoundary {
            revision: view.revision.clone(),
            compute_id: id + 1,
            index: 0,
            lap,
        },
        Request::StrategyMoveStop {
            revision: view.revision.clone(),
            compute_id: id + 1,
            index: 0,
            delta: 1,
        },
        Request::StrategyRecalculate {
            revision: view.revision.clone(),
            compute_id: id + 1,
        },
        Request::StrategyResetEdit {
            revision: view.revision.clone(),
            compute_id: id + 1,
        },
        Request::StrategyMoveStop {
            revision: "f".repeat(64),
            compute_id: id,
            index: 0,
            delta: 1,
        },
    ] {
        assert_eq!(
            failure(&mut session, &sent),
            HostError::StrategyConflict {
                current: Box::new(view.clone())
            },
            "{sent:?}"
        );
    }
    assert_eq!(view_strategy(&mut session), view, "nothing changed");
}

#[test]
fn moves_outside_the_range_or_with_a_bad_delta_are_rejected_and_change_nothing() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let view = planned_strategy(&mut session);
    let edit = view.plan.edit.as_ref().unwrap();
    let count = u32::try_from(edit.stops.len()).unwrap();
    let first = &edit.stops[0];
    for sent in [
        boundary(&view, 0, first.min_lap - 1),
        boundary(&view, 0, first.max_lap + 1),
        boundary(&view, 0, 0),
        boundary(&view, 0, 22),
        boundary(&view, count, 1),
        stop(&view, count, 1),
        stop(&view, 0, 0),
        stop(&view, 0, 2),
        stop(&view, 0, i8::MIN),
    ] {
        assert_eq!(
            failure(&mut session, &sent),
            HostError::Rejected,
            "{sent:?}"
        );
    }
    assert_eq!(view_strategy(&mut session), view);
}

#[test]
fn a_new_calculation_is_refused_while_the_edit_is_pending_and_accepted_after_reset() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let (view, moved) = moved_plan(&mut session);
    assert_eq!(
        failure(&mut session, &edit_compute(&moved)),
        HostError::StrategyEditPending
    );
    assert_eq!(
        view_strategy(&mut session),
        moved,
        "the edit survives the refusal"
    );
    let reset = edited(&mut session, &reset_edit(&moved));
    assert_eq!(reset.plan, view.plan, "back to the calculated plan");
    let started = compute_ok(&mut session, &reset);
    assert_eq!(started.plan.state, StrategyPlanState::Calculating);
    assert_eq!(
        started.plan.edit, None,
        "an accepted calculation drops the edit"
    );
    session.strategy.test_join_calculation();
}

#[test]
fn recalculating_runs_in_the_worker_with_a_new_id_and_keeps_the_edited_schedule() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let view = planned_strategy(&mut session);
    let path = fixture.0.join("hub/strategy-v2.json");
    let bytes = std::fs::read(&path).unwrap();
    let (index, target) = a_move_the_tank_allows(&view);
    let moved = edited(&mut session, &boundary(&view, index, target));
    let wanted = moved.plan.edit.as_ref().unwrap().clone();

    let started = edited(&mut session, &recalculate(&moved));
    assert_eq!(started.plan.state, StrategyPlanState::Calculating);
    let id = started.plan.compute_id.unwrap();
    assert_ne!(
        Some(id),
        view.plan.compute_id,
        "a recalculation has its own id"
    );
    assert_eq!(
        started.plan.result, view.plan.result,
        "the base plan stays in view"
    );
    assert_eq!(started.plan.edit.as_ref().unwrap().stints, wanted.stints);

    session.strategy.test_join_calculation();
    let done = view_strategy(&mut session);
    assert!(matches!(
        done.plan.state,
        StrategyPlanState::Calculated | StrategyPlanState::Partial
    ));
    assert_eq!(done.plan.compute_id, Some(id));
    let timeline = done
        .plan
        .result
        .as_ref()
        .unwrap()
        .timeline
        .as_ref()
        .unwrap();
    assert_eq!(
        timeline.stints, wanted.stints,
        "the schedule is kept exactly"
    );
    assert_eq!(
        timeline.pits.iter().map(|pit| pit.lap).collect::<Vec<_>>(),
        wanted.stops.iter().map(|stop| stop.lap).collect::<Vec<_>>()
    );
    let edit = done.plan.edit.as_ref().unwrap();
    assert_eq!(edit.stints, wanted.stints);
    assert_eq!(edit.error, None);
    assert!(!edit.can_reset, "the recalculated plan is the new base");
    // The recalculation never touches the document: the file is not "unsaved".
    assert!(!done.dirty);
    assert_eq!(done.revision, view.revision);
    assert_eq!(std::fs::read(&path).unwrap(), bytes);
    // The old id is stale now.
    assert!(matches!(
        failure(&mut session, &stop(&moved, 0, 1)),
        HostError::StrategyConflict { .. }
    ));
}

#[test]
fn a_running_recalculation_is_busy_for_another_one_an_edit_and_a_new_calculation() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    moved_plan(&mut session);
    // The worker cannot end before the release, however fast the machine is.
    let held = hold_recalculation(&mut session);
    let running = view_strategy(&mut session);
    assert_eq!(running.plan.state, StrategyPlanState::Calculating);
    assert_eq!(
        failure(&mut session, &recalculate(&running)),
        HostError::Busy
    );
    assert_eq!(
        failure(&mut session, &stop(&running, 0, 1)),
        HostError::Busy,
        "the schedule is frozen while it recalculates"
    );
    assert_eq!(
        failure(&mut session, &edit_compute(&running)),
        HostError::Busy
    );
    assert_eq!(
        view_strategy(&mut session),
        running,
        "a refusal changes nothing"
    );
    held.release.send(()).unwrap();
    assert!(
        !held.observed.recv().unwrap(),
        "a refusal never cancels the worker"
    );
    session.strategy.test_join_calculation();
}

#[test]
fn cancelling_a_recalculation_keeps_the_edit_pending_and_discards_its_late_result() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let (_, moved) = moved_plan(&mut session);
    let held = hold_recalculation(&mut session);
    let running = view_strategy(&mut session);
    assert_eq!(running.plan.state, StrategyPlanState::Calculating);
    let cancelled = cancel(&mut session, running.plan.compute_id.unwrap());
    assert_eq!(cancelled.plan.state, StrategyPlanState::Edited);
    assert_eq!(
        cancelled.plan.edit.as_ref().unwrap().stints,
        moved.plan.edit.as_ref().unwrap().stints
    );
    assert_eq!(cancelled.plan.result, moved.plan.result);
    held.release.send(()).unwrap();
    assert!(held.observed.recv().unwrap(), "the worker saw its own flag");
    session.strategy.test_join_calculation();
    let after = view_strategy(&mut session);
    assert_eq!(after, cancelled, "the late failure is discarded");
    // The schedule can be recalculated again.
    let again = edited(&mut session, &recalculate(&after));
    assert_eq!(again.plan.state, StrategyPlanState::Calculating);
    session.strategy.test_join_calculation();
}

#[test]
fn a_failed_recalculation_names_its_error_and_leaves_the_edit_pending() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let (_, moved) = moved_plan(&mut session);
    let held = hold_recalculation(&mut session);
    held.release.send(()).unwrap();
    session.strategy.test_join_calculation();
    let failed = view_strategy(&mut session);
    assert_eq!(failed.plan.state, StrategyPlanState::Edited);
    let edit = failed.plan.edit.as_ref().unwrap();
    assert_eq!(edit.error, Some(StrategyEditError::EventRulesConflict));
    assert_eq!(edit.stints, moved.plan.edit.as_ref().unwrap().stints);
    assert_eq!(failed.plan.result, moved.plan.result);
    let again = edited(&mut session, &stop(&failed, 1, -1));
    assert_eq!(
        again.plan.edit.as_ref().unwrap().error,
        None,
        "a move clears it"
    );
}

#[test]
fn reset_returns_exactly_to_the_calculated_plan_and_does_not_touch_dirty() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let (view, moved) = moved_plan(&mut session);
    assert!(!moved.dirty);
    assert_eq!(edited(&mut session, &reset_edit(&moved)), view);
}

#[test]
fn resetting_during_a_recalculation_cancels_it_and_discards_its_late_result() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let (view, moved) = moved_plan(&mut session);
    let held = hold_recalculation(&mut session);
    let running = view_strategy(&mut session);
    let reset = edited(&mut session, &reset_edit(&running));
    assert_eq!(reset.plan.state, StrategyPlanState::Calculated);
    assert_eq!(reset.plan.result, view.plan.result);
    assert_eq!(stop_laps(&reset), stop_laps(&view));
    assert_ne!(stop_laps(&reset), stop_laps(&moved));
    held.release.send(()).unwrap();
    assert!(held.observed.recv().unwrap());
    session.strategy.test_join_calculation();
    assert_eq!(
        view_strategy(&mut session),
        reset,
        "the late result is discarded"
    );
}

#[test]
fn the_edit_is_dropped_when_the_data_the_account_or_the_document_change() {
    // Confirming different data invalidates the plan and with it the edit.
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let (view, _) = moved_plan(&mut session);
    let HostToUi::Response {
        result: Reply::StrategyConfirm { value },
        ..
    } = request(
        &mut session,
        &Request::StrategyConfirm {
            event_id: view.active_event_id.clone().unwrap(),
            strategy_id: view.active_strategy_id.clone().unwrap(),
            revision: view.revision.clone(),
            fields: Box::new(confirm_fields("Changed")),
            inputs: None,
        },
    )
    else {
        panic!("confirm");
    };
    assert_eq!(value.plan.state, StrategyPlanState::PendingChanges);
    assert_eq!(value.plan.edit, None);

    // A different account.
    let fixture = Fixture::new();
    let mut session = fixture.session();
    moved_plan(&mut session);
    session.current.account_generation = Some("b".repeat(64));
    assert_eq!(
        failure(&mut session, &Request::StrategyView {}),
        HostError::Denied
    );
    let reopened = open_strategy(&mut session);
    assert_eq!(reopened.plan.edit, None);
    assert_eq!(reopened.plan.state, StrategyPlanState::Uncalculated);

    // Discard, then a calculation that is cancelled.
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let (_, moved) = moved_plan(&mut session);
    let HostToUi::Response {
        result: Reply::StrategyDiscard { value },
        ..
    } = request(
        &mut session,
        &Request::StrategyDiscard {
            revision: moved.revision,
        },
    )
    else {
        panic!("discard");
    };
    assert_eq!(value.plan.edit, None);
    assert_eq!(value.plan.state, StrategyPlanState::Uncalculated);
    let held = hold(&mut session);
    let running = view_strategy(&mut session);
    let cancelled = cancel(&mut session, running.plan.compute_id.unwrap());
    assert_eq!(cancelled.plan.compute_id, None);
    assert_eq!(cancelled.plan.edit, None);
    held.release.send(()).unwrap();
    assert!(
        held.observed.recv().unwrap(),
        "the cancel reached the running worker"
    );
    session.strategy.test_join_calculation();
}

#[test]
fn retiring_the_session_with_a_recalculation_running_cancels_it_and_leaves_no_edit() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    moved_plan(&mut session);
    let held = hold_recalculation(&mut session);
    session.strategy.retire();
    held.release.send(()).unwrap();
    assert!(held.observed.recv().unwrap(), "closing cancels the worker");
    session.strategy.test_join_calculation();
    let after = session.strategy.view();
    assert_eq!(after.plan.edit, None);
    assert_eq!(after.plan.state, StrategyPlanState::Uncalculated);
}

// ---- Review of E3: obsolete revisions, no-change recalculation, replaced plans ----

#[test]
fn recalculating_without_a_pending_edit_is_rejected_and_starts_nothing() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let view = planned_strategy(&mut session);
    assert_eq!(
        failure(&mut session, &recalculate(&view)),
        HostError::Rejected
    );
    assert_eq!(view_strategy(&mut session), view, "no worker, no new id");
    // Moving to the same lap changes nothing either, so there is still nothing to do.
    let lap = view.plan.edit.as_ref().unwrap().stops[0].lap;
    let same = edited(&mut session, &boundary(&view, 0, lap));
    assert_eq!(same.plan.state, StrategyPlanState::Calculated);
    assert_eq!(
        failure(&mut session, &recalculate(&same)),
        HostError::Rejected
    );
}

#[test]
fn every_edit_with_an_obsolete_revision_is_a_conflict_with_the_current_view() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let (_, moved) = moved_plan(&mut session);
    let id = moved.plan.compute_id.unwrap();
    let stale = "f".repeat(64);
    for sent in [
        Request::StrategyMoveBoundary {
            revision: stale.clone(),
            compute_id: id,
            index: 0,
            lap: 1,
        },
        Request::StrategyMoveStop {
            revision: stale.clone(),
            compute_id: id,
            index: 0,
            delta: 1,
        },
        Request::StrategyRecalculate {
            revision: stale.clone(),
            compute_id: id,
        },
        Request::StrategyResetEdit {
            revision: stale.clone(),
            compute_id: id,
        },
    ] {
        assert_eq!(
            failure(&mut session, &sent),
            HostError::StrategyConflict {
                current: Box::new(moved.clone())
            },
            "{sent:?}"
        );
    }
    assert_eq!(view_strategy(&mut session), moved, "nothing ran or changed");
}

#[test]
fn a_new_calculation_replaces_the_editable_plan_and_cancel_does_not_revive_it() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let view = planned_strategy(&mut session);
    assert!(view.plan.edit.is_some());
    let held = hold(&mut session);
    let started = view_strategy(&mut session);
    assert_eq!(started.plan.state, StrategyPlanState::Calculating);
    assert_eq!(started.plan.edit, None, "the old schedule is gone at once");
    let cancelled = cancel(&mut session, started.plan.compute_id.unwrap());
    assert_eq!(cancelled.plan.state, StrategyPlanState::Uncalculated);
    assert_eq!(cancelled.plan.edit, None, "cancel does not bring it back");
    assert_eq!(cancelled.plan.result, None);
    held.release.send(()).unwrap();
    assert!(
        held.observed.recv().unwrap(),
        "the cancel reached the running worker"
    );
    session.strategy.test_join_calculation();
    let after = view_strategy(&mut session);
    assert_eq!(after.plan.edit, None);
    // The old id means nothing now.
    assert!(matches!(
        failure(&mut session, &stop(&view, 0, 1)),
        HostError::StrategyConflict { .. }
    ));
}

// ---- E4a: the main-process picker channel

fn read_one(pipe: Pipe) -> HostToUi {
    let mut reader = frame::Reader::default();
    let mut pipe = Pipe::new(pipe.into_inner());
    loop {
        if let Some(message) = reader.next(&mut pipe).unwrap() {
            return message;
        }
    }
}
fn pick_request(
    session: &mut Session,
    id: u32,
    mode: crate::strategy::StrategyFileMode,
) -> HostToUi {
    let revision = session.strategy.view().revision;
    let mut pipe = Pipe::new(Vec::new());
    session
        .request(&mut pipe, id, &Request::StrategyPickFile { mode, revision })
        .unwrap();
    read_one(pipe)
}
fn picked(session: &mut Session, id: u32, path: Option<&std::path::Path>) -> HostToUi {
    let mut pipe = Pipe::new(Vec::new());
    // what `Session::receive` does with `UiToHost::PickedStrategyFile`
    super::strategy::picked(
        session,
        &mut pipe,
        &crate::strategy::StrategyFileSelection {
            id,
            path: path.map(|path| path.to_str().unwrap().to_owned()),
        },
    )
    .unwrap();
    read_one(pipe)
}
const INTERNAL: u32 = 0x8000_0000;

fn strategy_session(fixture: &Fixture) -> (Session, std::path::PathBuf) {
    use vantare_strategy::document::{Document, new_event};
    let mut session = fixture.session();
    let data = fixture.0.join("hub");
    std::fs::create_dir_all(&data).unwrap();
    let mut doc = Document::empty("2026-11-18T00:00:00Z").unwrap();
    doc.append_event(&new_event("event-1", "Practice", 90, 90.0, 18.0))
        .unwrap();
    std::fs::write(data.join("strategy-v2.json"), doc.bytes()).unwrap();
    let mut other = Document::empty("2026-11-18T00:00:00Z").unwrap();
    other
        .append_event(&new_event("event-9", "Sprint", 30, 90.0, 18.0))
        .unwrap();
    std::fs::write(data.join("carreras-2026.json"), other.bytes()).unwrap();
    session.current.access.verified = true;
    session.current.access.strategy = true;
    session.current.account_generation = Some("a".repeat(64));
    assert!(matches!(
        request(&mut session, &Request::StrategyOpen {}),
        HostToUi::Response { .. }
    ));
    (session, data)
}

#[test]
fn the_picker_acknowledges_the_request_and_the_trusted_answer_opens_the_file() {
    use crate::strategy::StrategyFileMode;
    let fixture = Fixture::new();
    let (mut session, data) = strategy_session(&fixture);
    let current = session.strategy.view();
    // the host recognises the request before the main process opens anything
    assert_eq!(
        pick_request(&mut session, INTERNAL, StrategyFileMode::Open),
        HostToUi::Response {
            id: INTERNAL,
            result: Reply::StrategyPickFile {
                value: current.clone()
            }
        }
    );
    assert_eq!(session.strategy.view(), current, "nothing happened yet");
    // the final answer carries the request's own id
    let answer = picked(
        &mut session,
        INTERNAL,
        Some(&data.join("carreras-2026.json")),
    );
    let HostToUi::Response {
        id,
        result: Reply::StrategyPickFile { value },
    } = &answer
    else {
        panic!("the file opened: {answer:?}");
    };
    assert_eq!(*id, INTERNAL);
    assert_eq!(value.events[0].id, "event-9");
    assert_eq!(value.file.as_ref().unwrap().name, "carreras-2026.json");
    // no path anywhere on the wire
    let wire = serde_json::to_string(&answer).unwrap();
    assert!(!wire.contains("hub"), "{wire}");
    assert!(!wire.contains(fixture.0.to_str().unwrap()), "{wire}");
}

#[test]
fn an_answer_nobody_asked_for_is_denied_and_touches_nothing() {
    let fixture = Fixture::new();
    let (mut session, data) = strategy_session(&fixture);
    let before = session.strategy.view();
    for id in [INTERNAL, 9] {
        assert_eq!(
            picked(&mut session, id, Some(&data.join("carreras-2026.json"))),
            HostToUi::Failure {
                id,
                error: HostError::Denied
            }
        );
    }
    assert_eq!(session.strategy.view(), before);
    // a saveAs target is never created either
    let target = data.join("planted.json");
    assert_eq!(
        picked(&mut session, INTERNAL, Some(&target)),
        HostToUi::Failure {
            id: INTERNAL,
            error: HostError::Denied
        }
    );
    assert!(!target.exists());
}

#[test]
fn the_renderer_cannot_choose_the_file_through_a_normal_request() {
    // `strategy.pickFile` carries a mode and a revision, nothing else: a path in
    // the request does not even parse.
    let revision = "a".repeat(64);
    for sent in [
        format!(
            r#"{{"method":"strategy.pickFile","mode":"open","revision":"{revision}","path":"C:/x.json"}}"#
        ),
        format!(
            r#"{{"method":"strategy.pickFile","mode":"open","revision":"{revision}","file":"x.json"}}"#
        ),
        format!(r#"{{"method":"strategy.pickFile","mode":"delete","revision":"{revision}"}}"#),
    ] {
        assert!(serde_json::from_str::<Request>(&sent).is_err(), "{sent}");
    }
    assert!(
        serde_json::from_str::<Request>(&format!(
            r#"{{"method":"strategy.pickFile","mode":"saveAs","revision":"{revision}"}}"#
        ))
        .is_ok()
    );
}

#[test]
fn a_late_answer_for_a_previous_account_is_denied() {
    use crate::strategy::StrategyFileMode;
    let fixture = Fixture::new();
    let (mut session, data) = strategy_session(&fixture);
    pick_request(&mut session, INTERNAL, StrategyFileMode::Open);
    session.current.account_generation = Some("b".repeat(64));
    let denied = HostToUi::Failure {
        id: INTERNAL,
        error: HostError::Denied,
    };
    assert_eq!(
        picked(
            &mut session,
            INTERNAL,
            Some(&data.join("carreras-2026.json"))
        ),
        denied
    );
    // the ticket died with the account: the same account again finds none
    session.current.account_generation = Some("a".repeat(64));
    assert_eq!(
        picked(
            &mut session,
            INTERNAL,
            Some(&data.join("carreras-2026.json"))
        ),
        denied
    );
}

#[test]
fn the_pick_request_needs_the_same_access_as_every_strategy_request() {
    use crate::strategy::StrategyFileMode;
    let fixture = Fixture::new();
    let (mut session, data) = strategy_session(&fixture);
    let denied = HostToUi::Failure {
        id: INTERNAL,
        error: HostError::Denied,
    };
    session.current.access.blocked = true;
    assert_eq!(
        pick_request(&mut session, INTERNAL, StrategyFileMode::Open),
        denied
    );
    session.current.access.blocked = false;
    // a blocked session answers a late file with Denied, and the file stays closed
    pick_request(&mut session, INTERNAL, StrategyFileMode::Open);
    session.current.access.blocked = true;
    assert_eq!(
        picked(
            &mut session,
            INTERNAL,
            Some(&data.join("carreras-2026.json"))
        ),
        denied
    );
    session.current.access.blocked = false;
    assert_eq!(
        session.strategy.view().file.unwrap().name,
        "strategy-v2.json"
    );
}

#[test]
fn a_cancelled_dialog_answers_with_the_unchanged_view() {
    use crate::strategy::StrategyFileMode;
    let fixture = Fixture::new();
    let (mut session, _) = strategy_session(&fixture);
    let before = session.strategy.view();
    pick_request(&mut session, INTERNAL, StrategyFileMode::SaveAs);
    assert_eq!(
        picked(&mut session, INTERNAL, None),
        HostToUi::Response {
            id: INTERNAL,
            result: Reply::StrategyPickFile { value: before }
        }
    );
}

#[test]
fn a_save_as_over_a_file_the_host_did_not_observe_is_a_typed_failure() {
    use crate::strategy::StrategyFileMode;
    let fixture = Fixture::new();
    let (mut session, data) = strategy_session(&fixture);
    let theirs = std::fs::read(data.join("carreras-2026.json")).unwrap();
    pick_request(&mut session, INTERNAL, StrategyFileMode::SaveAs);
    assert_eq!(
        picked(
            &mut session,
            INTERNAL,
            Some(&data.join("carreras-2026.json"))
        ),
        HostToUi::Failure {
            id: INTERNAL,
            error: HostError::StrategyTargetExists
        }
    );
    assert_eq!(
        std::fs::read(data.join("carreras-2026.json")).unwrap(),
        theirs
    );
}

#[test]
fn the_renderer_range_of_ids_cannot_hold_a_ticket() {
    use crate::strategy::StrategyFileMode;
    let fixture = Fixture::new();
    let (mut session, data) = strategy_session(&fixture);
    let before = session.strategy.view();
    for id in [9, 0x7fff_ffff, u32::MAX] {
        assert_eq!(
            pick_request(&mut session, id, StrategyFileMode::Open),
            HostToUi::Failure {
                id,
                error: HostError::Denied
            }
        );
        assert_eq!(
            picked(&mut session, id, Some(&data.join("carreras-2026.json"))),
            HostToUi::Failure {
                id,
                error: HostError::Denied
            }
        );
    }
    assert_eq!(session.strategy.view(), before);
}

#[test]
fn losing_verification_consumes_the_ticket() {
    use crate::strategy::StrategyFileMode;
    let fixture = Fixture::new();
    let (mut session, data) = strategy_session(&fixture);
    let denied = HostToUi::Failure {
        id: INTERNAL,
        error: HostError::Denied,
    };
    pick_request(&mut session, INTERNAL, StrategyFileMode::Open);
    session.current.access.verified = false;
    assert_eq!(
        picked(
            &mut session,
            INTERNAL,
            Some(&data.join("carreras-2026.json"))
        ),
        denied
    );
    session.current.access.verified = true;
    session.current.access.strategy = true;
    assert_eq!(
        picked(
            &mut session,
            INTERNAL,
            Some(&data.join("carreras-2026.json"))
        ),
        denied,
        "the ticket did not survive the interruption"
    );
}

// ---- confirm with inputs (#2662) ----

fn solver_inputs() -> crate::strategy::StrategySolverFields {
    crate::strategy::StrategySolverFields {
        base_pace_seconds: "91.25".into(),
        fuel_per_lap_liters: "2.5".into(),
        race_laps: "12".into(),
        ve_capacity_percent: "80".into(),
        ve_per_lap_percent: "4".into(),
        tyre_life_laps: "25".into(),
        degradation_seconds: "0.05".into(),
        refuel_rate: "3.5".into(),
        ve_rate: "2.25".into(),
        tyre_service_seconds: "28".into(),
        formation_seconds: "7".into(),
        fuel_step: "2".into(),
        ve_step: "5".into(),
        reserve_laps: "1.5".into(),
        service_mode: "sequential".into(),
    }
}

#[test]
fn confirm_with_inputs_answers_the_view_with_them_and_a_failure_keeps_the_draft() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let saved = saved_strategy(&mut session);
    let confirm = |session: &mut Session, solver: crate::strategy::StrategySolverFields| {
        request(
            session,
            &Request::StrategyConfirm {
                event_id: saved.active_event_id.clone().unwrap(),
                strategy_id: saved.active_strategy_id.clone().unwrap(),
                revision: saved.revision.clone(),
                fields: Box::new(confirm_fields("Changed")),
                inputs: Some(Box::new(solver)),
            },
        )
    };
    let mut zero = solver_inputs();
    zero.race_laps = "0".into();
    assert_eq!(
        confirm(&mut session, zero),
        HostToUi::Failure {
            id: 9,
            error: HostError::StrategyInvalidInput {
                field: Some(crate::strategy::StrategyField::RaceLaps)
            }
        }
    );
    assert_eq!(view_strategy(&mut session), saved);

    let HostToUi::Response {
        result: Reply::StrategyConfirm { value },
        ..
    } = confirm(&mut session, solver_inputs())
    else {
        panic!("confirm with inputs");
    };
    assert!(value.dirty);
    assert!(value.events[0].has_inputs);
    assert_eq!(value.form.as_ref().unwrap().inputs, solver_inputs());
    assert_eq!(view_strategy(&mut session), value);
}

#[test]
fn confirm_reads_a_missing_inputs_key_as_null_and_the_largest_request_fits_the_frame() {
    // Rust accepts the key missing, as `create` does; the TS validator requires it
    let missing = serde_json::json!({
        "method": "strategy.confirm",
        "eventId": "event-1",
        "strategyId": "variant-1",
        "revision": "a".repeat(64),
        "fields": confirm_fields("A"),
    });
    let Request::StrategyConfirm { inputs, .. } = serde_json::from_value(missing).unwrap() else {
        panic!("confirm");
    };
    assert_eq!(inputs, None);

    // 28 texts of 512 quotes, which JSON writes with two bytes each
    let long = "\"".repeat(crate::strategy::TEXT_LIMIT);
    let fields = serde_json::to_value(confirm_fields("A"))
        .unwrap()
        .as_object()
        .unwrap()
        .keys()
        .map(|key| (key.clone(), serde_json::Value::from(long.clone())))
        .collect::<serde_json::Map<_, _>>();
    let solver = serde_json::to_value(solver_inputs())
        .unwrap()
        .as_object()
        .unwrap()
        .keys()
        .map(|key| (key.clone(), serde_json::Value::from(long.clone())))
        .collect::<serde_json::Map<_, _>>();
    let message = serde_json::json!({
        "kind": "request",
        "id": 9,
        "request": {
            "method": "strategy.confirm",
            "eventId": "e".repeat(crate::strategy::ID_LIMIT),
            "strategyId": "v".repeat(crate::strategy::ID_LIMIT),
            "revision": "a".repeat(64),
            "fields": fields,
            "inputs": solver,
        },
    });
    let bytes = serde_json::to_vec(&message).unwrap();
    assert!(bytes.len() >= 28 * 2 * crate::strategy::TEXT_LIMIT);
    assert!(
        bytes.len() + 24 * 1024 <= frame::LIMIT,
        "{} bytes of {}",
        bytes.len(),
        frame::LIMIT
    );
    // and it is still a request the host reads
    assert!(serde_json::from_slice::<UiToHost>(&bytes).is_ok());
}

// ---- E5c: exporting the plan

fn export_target(view: &StrategyView) -> crate::strategy::StrategyExportTarget {
    crate::strategy::StrategyExportTarget::Proposal {
        compute_id: view.plan.compute_id.unwrap(),
    }
}
fn export_file_request(session: &mut Session, id: u32, view: &StrategyView) -> HostToUi {
    let mut pipe = Pipe::new(Vec::new());
    session
        .request(
            &mut pipe,
            id,
            &Request::StrategyExportFile {
                revision: view.revision.clone(),
                target: export_target(view),
            },
        )
        .unwrap();
    read_one(pipe)
}

#[test]
fn the_plan_is_exported_as_text_and_as_a_csv_through_the_ticket_of_the_main_process() {
    use crate::strategy::StrategyExportFileValue;
    let fixture = Fixture::new();
    let (mut session, data) = strategy_session(&fixture);
    let view = planned_strategy(&mut session);
    // the text answers the renderer's own request
    let HostToUi::Response {
        result: Reply::StrategyExport { value },
        ..
    } = request(
        &mut session,
        &Request::StrategyExport {
            revision: view.revision.clone(),
            target: export_target(&view),
        },
    )
    else {
        panic!("the text of the plan");
    };
    assert!(value.text.starts_with("PROPUESTA SIN ACEPTAR\n"));
    // the dialog: the ticket is acknowledged with a name and nothing else happens
    let before = session.strategy.view();
    let HostToUi::Response {
        id,
        result:
            Reply::StrategyExportFile {
                value: StrategyExportFileValue::Ticket { suggested_name },
            },
    } = export_file_request(&mut session, INTERNAL, &view)
    else {
        panic!("a ticket");
    };
    assert_eq!(id, INTERNAL);
    assert_eq!(suggested_name.rsplit('.').next(), Some("csv"));
    assert_eq!(session.strategy.view(), before);
    let target = data.join("plan.csv");
    assert!(!target.exists());
    // the trusted answer writes the file and tells only its name
    let answer = picked(&mut session, INTERNAL, Some(&target));
    assert_eq!(
        answer,
        HostToUi::Response {
            id: INTERNAL,
            result: Reply::StrategyExportFile {
                value: StrategyExportFileValue::Saved {
                    file: crate::strategy::StrategyFile {
                        name: "plan.csv".into()
                    }
                }
            }
        }
    );
    assert!(
        std::fs::read(&target)
            .unwrap()
            .starts_with(&[0xEF, 0xBB, 0xBF])
    );
    let wire = serde_json::to_string(&answer).unwrap();
    assert!(!wire.contains(fixture.0.to_str().unwrap()), "{wire}");
    // nothing of the document moved
    assert_eq!(session.strategy.view(), before);
    // a second ticket, cancelled: nothing is written and the answer says so
    assert!(matches!(
        export_file_request(&mut session, INTERNAL, &before),
        HostToUi::Response { .. }
    ));
    assert_eq!(
        picked(&mut session, INTERNAL, None),
        HostToUi::Response {
            id: INTERNAL,
            result: Reply::StrategyExportFile {
                value: StrategyExportFileValue::Cancelled
            }
        }
    );
}

#[test]
fn the_renderer_cannot_hold_an_export_ticket_and_every_failure_is_typed() {
    let fixture = Fixture::new();
    let (mut session, data) = strategy_session(&fixture);
    // no plan on screen: nothing to export
    let view = session.strategy.view();
    let accepted = Request::StrategyExport {
        revision: view.revision.clone(),
        target: crate::strategy::StrategyExportTarget::Accepted {},
    };
    assert!(matches!(
        request(&mut session, &accepted),
        HostToUi::Failure {
            error: HostError::StrategyNothingToExport,
            ..
        }
    ));
    // an id of the renderer never holds a ticket, plan or no plan
    let planned = planned_strategy(&mut session);
    for id in [0, 1, 0x7fff_ffff] {
        assert_eq!(
            export_file_request(&mut session, id, &planned),
            HostToUi::Failure {
                id,
                error: HostError::Denied
            }
        );
    }
    // an answer with a path that is not a CSV is a typed failure and writes nothing
    assert!(matches!(
        export_file_request(&mut session, INTERNAL, &planned),
        HostToUi::Response { .. }
    ));
    let not_csv = data.join("plan.json");
    assert_eq!(
        picked(&mut session, INTERNAL, Some(&not_csv)),
        HostToUi::Failure {
            id: INTERNAL,
            error: HostError::StrategyExportNotCsv
        }
    );
    assert!(!not_csv.exists());
    // the ticket is consumed by the failure
    assert_eq!(
        picked(&mut session, INTERNAL, Some(&data.join("plan.csv"))),
        HostToUi::Failure {
            id: INTERNAL,
            error: HostError::Denied
        }
    );
    assert!(!data.join("plan.csv").exists());
}

#[test]
fn an_export_needs_the_access_of_every_strategy_request_and_dies_with_the_account() {
    let fixture = Fixture::new();
    let (mut session, data) = strategy_session(&fixture);
    let planned = planned_strategy(&mut session);
    export_file_request(&mut session, INTERNAL, &planned);
    session.current.account_generation = Some("b".repeat(64));
    let denied = HostToUi::Failure {
        id: INTERNAL,
        error: HostError::Denied,
    };
    assert_eq!(
        picked(&mut session, INTERNAL, Some(&data.join("plan.csv"))),
        denied
    );
    session.current.account_generation = Some("a".repeat(64));
    assert_eq!(
        picked(&mut session, INTERNAL, Some(&data.join("plan.csv"))),
        denied
    );
    assert!(!data.join("plan.csv").exists());
    // a blocked session is not served the text either
    session.current.access.blocked = true;
    assert!(matches!(
        request(
            &mut session,
            &Request::StrategyExport {
                revision: planned.revision.clone(),
                target: crate::strategy::StrategyExportTarget::Accepted {},
            }
        ),
        HostToUi::Failure {
            error: HostError::Denied,
            ..
        }
    ));
}

#[test]
fn the_export_requests_carry_a_target_and_nothing_else() {
    let revision = "a".repeat(64);
    for method in ["strategy.export", "strategy.exportFile"] {
        for sent in [
            format!(r#"{{"method":"{method}","revision":"{revision}"}}"#),
            format!(
                r#"{{"method":"{method}","revision":"{revision}","target":{{"kind":"accepted"}},"path":"C:/x.csv"}}"#
            ),
            format!(
                r#"{{"method":"{method}","revision":"{revision}","target":{{"kind":"accepted","path":"C:/x.csv"}}}}"#
            ),
            format!(
                r#"{{"method":"{method}","revision":"{revision}","target":{{"kind":"file","name":"x.csv"}}}}"#
            ),
        ] {
            assert!(serde_json::from_str::<Request>(&sent).is_err(), "{sent}");
        }
        for target in [
            r#"{"kind":"accepted"}"#,
            r#"{"kind":"proposal","computeId":3}"#,
        ] {
            assert!(
                serde_json::from_str::<Request>(&format!(
                    r#"{{"method":"{method}","revision":"{revision}","target":{target}}}"#
                ))
                .is_ok()
            );
        }
    }
}

// ---------------------------------------------------------------------------
// Fuel and energy fixed by hand (E5f, #2709), through the dispatcher.
// ---------------------------------------------------------------------------

fn fix_stop(view: &StrategyView, index: u32, fuel: Option<f64>, ve: Option<f64>) -> Request {
    Request::StrategySetStopService {
        revision: view.revision.clone(),
        compute_id: view.plan.compute_id.unwrap(),
        index,
        fuel_liters: fuel.and_then(serde_json::Number::from_f64),
        ve_percent: ve.and_then(serde_json::Number::from_f64),
        change_tyres: None,
    }
}

/// The tyres of a stop of the largest views: the longest numbers and a mark.
fn widest_tyres() -> crate::strategy::StrategyStopTyres {
    crate::strategy::StrategyStopTyres {
        life_laps: Some(u32::MAX),
        arrival_laps: u32::MAX,
        kept_laps: u32::MAX,
        issue: Some(crate::strategy::StrategyTyreIssue::BeyondLife),
    }
}

// Tyres kept by hand (E5h, #2743), through the dispatcher: the answer is the
// view and only the session changes.
#[test]
fn keeping_the_tyres_reaches_the_session_and_answers_with_the_view() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let view = planned_strategy(&mut session);
    let keep = Request::StrategySetStopService {
        revision: view.revision.clone(),
        compute_id: view.plan.compute_id.unwrap(),
        index: 0,
        fuel_liters: None,
        ve_percent: None,
        change_tyres: Some(false),
    };
    let HostToUi::Response {
        result: Reply::StrategySetStopService { value: kept },
        ..
    } = request(&mut session, &keep)
    else {
        panic!("keep the tyres of the first stop");
    };
    assert_eq!(kept.plan.state, StrategyPlanState::Edited);
    let stop = &kept.plan.edit.as_ref().unwrap().stops[0];
    assert_eq!(stop.fixed.change_tyres, Some(false));
    assert_eq!(stop.tyres.issue, None, "30 laps of life for a race of 10");
    assert_eq!(
        (kept.revision.as_str(), kept.dirty),
        (view.revision.as_str(), false)
    );
    assert_eq!(view_strategy(&mut session), kept);
    // «Volver todo a automático» takes the tyres back too
    let HostToUi::Response {
        result: Reply::StrategyClearStopServices { value: cleared },
        ..
    } = request(&mut session, &clear_stops(&kept))
    else {
        panic!("clear what is fixed");
    };
    let stops = &cleared.plan.edit.as_ref().unwrap().stops;
    assert!(stops.iter().all(|stop| stop.fixed.change_tyres.is_none()));
}

fn clear_stops(view: &StrategyView) -> Request {
    Request::StrategyClearStopServices {
        revision: view.revision.clone(),
        compute_id: view.plan.compute_id.unwrap(),
    }
}

fn fixed_amounts(view: &StrategyView) -> Vec<Option<f64>> {
    view.plan
        .edit
        .as_ref()
        .unwrap()
        .stops
        .iter()
        .map(|stop| {
            stop.fixed
                .fuel_liters
                .as_ref()
                .and_then(serde_json::Number::as_f64)
        })
        .collect()
}

#[test]
fn fixing_and_clearing_amounts_answer_with_the_view_and_edit_only_the_session() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let view = planned_strategy(&mut session);
    let stops = view.plan.edit.as_ref().unwrap().stops.len();
    let planned = view.plan.edit.as_ref().unwrap().stops[0]
        .fuel_liters
        .as_f64()
        .unwrap();
    let HostToUi::Response {
        result: Reply::StrategySetStopService { value: fixed },
        ..
    } = request(&mut session, &fix_stop(&view, 0, Some(planned), None))
    else {
        panic!("fix the first stop");
    };
    assert_eq!(fixed.plan.state, StrategyPlanState::Edited);
    let mut expected = vec![None; stops];
    expected[0] = Some(planned);
    assert_eq!(fixed_amounts(&fixed), expected);
    assert_eq!(
        (fixed.revision.as_str(), fixed.dirty),
        (view.revision.as_str(), false)
    );
    // the view the renderer asks for later is the same one
    assert_eq!(view_strategy(&mut session), fixed);
    // a new calculation is refused while what is fixed is not recalculated
    assert_eq!(
        failure(&mut session, &edit_compute(&fixed)),
        HostError::StrategyEditPending
    );
    let HostToUi::Response {
        result: Reply::StrategyClearStopServices { value: cleared },
        ..
    } = request(&mut session, &clear_stops(&fixed))
    else {
        panic!("clear what is fixed");
    };
    assert_eq!(fixed_amounts(&cleared), vec![None; stops]);
    assert_eq!(cleared.plan.state, StrategyPlanState::Edited);
    assert!(!cleared.dirty);
}

#[test]
fn an_amount_off_the_grid_is_a_typed_failure_on_the_wire() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let view = planned_strategy(&mut session);
    let error = failure(&mut session, &fix_stop(&view, 0, Some(7.5), None));
    assert_eq!(
        serde_json::to_value(&error).unwrap(),
        serde_json::json!({
            "kind": "strategyInvalidStopService",
            "amount": "fuelLiters",
            "reason": "offGrid",
            "below": 7.0,
            "above": 8.0
        })
    );
    assert_eq!(view_strategy(&mut session), view, "nothing was fixed");
    assert_eq!(
        failure(&mut session, &fix_stop(&view, 99, Some(7.0), None)),
        HostError::Rejected
    );
}

#[test]
fn fixing_amounts_needs_the_same_access_as_every_strategy_request() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let view = planned_strategy(&mut session);
    session.current.access.verified = false;
    for sent in [fix_stop(&view, 0, Some(7.0), None), clear_stops(&view)] {
        assert_eq!(failure(&mut session, &sent), HostError::Denied);
    }
    session.current.access.verified = true;
    session.current.access.strategy = true;
    session.current.access.blocked = true;
    assert_eq!(
        failure(&mut session, &fix_stop(&view, 0, Some(7.0), None)),
        HostError::Denied
    );
}

#[test]
fn fixing_during_a_recalculation_is_busy_and_recalculating_carries_what_was_fixed() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    let view = planned_strategy(&mut session);
    let planned = view.plan.edit.as_ref().unwrap().stops[0]
        .fuel_liters
        .as_f64()
        .unwrap();
    let HostToUi::Response {
        result: Reply::StrategySetStopService { value: fixed },
        ..
    } = request(&mut session, &fix_stop(&view, 0, Some(planned), None))
    else {
        panic!("fix the first stop");
    };
    // the amount the plan already loads, now fixed: the recalculation keeps it
    // and the plan says it is fixed by hand
    let running = edited(&mut session, &recalculate(&fixed));
    assert_eq!(running.plan.state, StrategyPlanState::Calculating);
    session.strategy.test_join_calculation();
    let done = view_strategy(&mut session);
    assert_eq!(done.plan.state, StrategyPlanState::Calculated);
    let pits = &done
        .plan
        .result
        .as_ref()
        .unwrap()
        .timeline
        .as_ref()
        .unwrap()
        .pits;
    assert_eq!(pits[0].fuel_liters.as_f64(), Some(planned));
    assert!(pits[0].pinned.fuel_liters);
    assert!(pits[1..].iter().all(|pit| !pit.pinned.fuel_liters));
    assert_eq!(fixed_amounts(&done)[0], Some(planned));
    assert!(!done.dirty, "nothing reached the document");
    // while a recalculation runs the edit is busy
    let cleared = match request(&mut session, &clear_stops(&done)) {
        HostToUi::Response {
            result: Reply::StrategyClearStopServices { value },
            ..
        } => value,
        other => panic!("clear: {other:?}"),
    };
    let held = hold_recalculation(&mut session);
    let busy = view_strategy(&mut session);
    assert_eq!(
        failure(&mut session, &fix_stop(&busy, 0, Some(planned), None)),
        HostError::Busy
    );
    assert_eq!(failure(&mut session, &clear_stops(&busy)), HostError::Busy);
    assert!(matches!(
        failure(&mut session, &fix_stop(&cleared, 0, Some(planned), None)),
        HostError::StrategyConflict { .. }
    ));
    held.release.send(()).unwrap();
    session.strategy.test_join_calculation();
}

// ---- The signed `access.strategy` right (B4b) ----

/// One request of each Strategy method, built from a planned view. The test
/// below checks the list against `wire.rs`, so a new method cannot be missed.
fn every_strategy_request(view: &StrategyView) -> Vec<Request> {
    use crate::strategy::{StrategyExportTarget, StrategyFileMode};
    let (event_id, strategy_id) = (
        view.active_event_id.clone().unwrap(),
        view.active_strategy_id.clone().unwrap(),
    );
    let (revision, compute_id) = (view.revision.clone(), view.plan.compute_id.unwrap());
    let target = StrategyExportTarget::Proposal { compute_id };
    vec![
        Request::StrategyOpen {},
        Request::StrategyView {},
        Request::StrategySelect {
            event_id: event_id.clone(),
            strategy_id: strategy_id.clone(),
            revision: revision.clone(),
        },
        Request::StrategyCreate {
            revision: revision.clone(),
            fields: Box::new(confirm_fields("Otra")),
            base_pace_seconds: None,
            fuel_per_lap_liters: None,
            inputs: None,
        },
        Request::StrategyConfirm {
            event_id,
            strategy_id,
            revision: revision.clone(),
            fields: Box::new(confirm_fields("Otra")),
            inputs: None,
        },
        Request::StrategySave {
            revision: revision.clone(),
        },
        Request::StrategyDiscard {
            revision: revision.clone(),
        },
        edit_compute(view),
        Request::StrategyCancel { compute_id },
        boundary(view, 0, 3),
        stop(view, 0, 1),
        Request::StrategySetStopService {
            revision: revision.clone(),
            compute_id,
            index: 0,
            fuel_liters: None,
            ve_percent: None,
            change_tyres: Some(true),
        },
        Request::StrategyClearStopServices {
            revision: revision.clone(),
            compute_id,
        },
        recalculate(view),
        reset_edit(view),
        Request::StrategyPickFile {
            mode: StrategyFileMode::SaveAs,
            revision: revision.clone(),
        },
        Request::StrategyCompare {
            revision: revision.clone(),
            compute_id: 7,
        },
        Request::StrategyUseComparison {
            revision: revision.clone(),
            compute_id: 7,
            stops: 1,
        },
        Request::StrategyAccept {
            revision: revision.clone(),
            compute_id,
        },
        Request::StrategyUnaccept {
            revision: revision.clone(),
        },
        Request::StrategyShowAccepted {
            revision: revision.clone(),
        },
        Request::StrategyExport {
            revision: revision.clone(),
            target: target.clone(),
        },
        Request::StrategyExportFile { revision, target },
    ]
}

/// The `strategy.*` methods `wire.rs` declares for `Request`.
fn declared_strategy_methods() -> Vec<String> {
    let wire = include_str!("wire.rs");
    let start = wire.find("pub enum Request {").unwrap();
    let end = wire[start..].find("pub enum Reply {").unwrap() + start;
    wire[start..end]
        .lines()
        .filter_map(|line| line.trim().strip_prefix("#[serde(rename = \""))
        .filter_map(|rest| rest.strip_suffix("\")]"))
        .filter(|method| method.starts_with("strategy."))
        .map(str::to_owned)
        .collect()
}

#[test]
fn without_the_strategy_right_every_request_is_denied_even_for_a_tester_with_analysis() {
    let fixture = Fixture::new();
    let mut session = fixture.session();
    // What the host projects for a tester: the operational right grants the modules.
    session.current.access.tester = true;
    session.current.access.analysis = true;
    let planned = planned_strategy(&mut session);
    let requests = every_strategy_request(&planned);
    let mut sent: Vec<String> = requests
        .iter()
        .map(|request| {
            serde_json::to_value(request).unwrap()["method"]
                .as_str()
                .unwrap()
                .to_owned()
        })
        .collect();
    let mut declared = declared_strategy_methods();
    sent.sort();
    declared.sort();
    assert_eq!(sent, declared, "one request per Strategy method");
    assert_eq!(declared.len(), 23);

    let path = fixture.0.join("hub").join("strategy-v2.json");
    let saved = std::fs::read(&path).unwrap();
    session.current.access.strategy = false;
    let denied = HostToUi::Failure {
        id: 9,
        error: HostError::Denied,
    };
    for request_without_right in &requests {
        assert_eq!(
            request(&mut session, request_without_right),
            denied,
            "{request_without_right:?}"
        );
    }
    assert_eq!(std::fs::read(&path).unwrap(), saved, "nothing written");
    assert_eq!(session.core.requests, 0);
    // The same account gets its right back: the work was only paused.
    session.current.access.strategy = true;
    assert_eq!(view_strategy(&mut session), planned);
}

#[test]
fn a_tick_without_the_strategy_right_drops_the_dialog_ticket_and_writes_nothing() {
    use crate::strategy::StrategyFileMode;
    let fixture = Fixture::new();
    let (mut session, data) = strategy_session(&fixture);
    session.current.access.tester = true;
    let args = Args {
        controlled: false,
        pipe: String::new(),
        data: data.clone(),
        layout: fixture.0.join("layout.json"),
        launcher: fixture.0.join("launcher.json"),
        engineer: fixture.0.join("engineer.json"),
        recordings: None,
    };
    assert!(matches!(
        pick_request(&mut session, INTERNAL, StrategyFileMode::SaveAs),
        HostToUi::Response { .. }
    ));
    let mut pipe = Pipe::new(Vec::new());
    session.core.status = session.current.clone();
    session.core.status.access.strategy = false;
    assert!(
        session
            .tick(&args, &mut pipe, Instant::now(), || false)
            .unwrap()
    );
    session.core.status.access.strategy = true;
    assert!(
        session
            .tick(&args, &mut pipe, Instant::now(), || false)
            .unwrap()
    );
    let target = data.join("copia.json");
    assert_eq!(
        picked(&mut session, INTERNAL, Some(&target)),
        HostToUi::Failure {
            id: INTERNAL,
            error: HostError::Denied
        }
    );
    assert!(!target.exists());
}
