use crate::engineer::{
    EngineerAlert, EngineerChatter, EngineerFamily, EngineerGap, EngineerKeyRejection,
    EngineerKeyState, EngineerLocale, EngineerPhrase, EngineerPrefs, EngineerPreviewResult,
    EngineerRace, EngineerRaceDetail, EngineerRaceKind, EngineerSound, EngineerView,
};
use crate::protocol::bindings::{constants, declare};
use crate::protocol::{Event, HostError, HostToUi, Reply, Request, Topic, UiToHost};
// Bindings and Rust-serialized examples owned by this screen.

pub(crate) fn typescript() -> String {
    let mut text = String::new();
    declare::<EngineerLocale>(&mut text);
    declare::<EngineerFamily>(&mut text);
    declare::<EngineerChatter>(&mut text);
    declare::<EngineerPrefs>(&mut text);
    declare::<EngineerKeyState>(&mut text);
    declare::<EngineerPhrase>(&mut text);
    declare::<EngineerView>(&mut text);
    declare::<EngineerKeyRejection>(&mut text);
    declare::<EngineerPreviewResult>(&mut text);
    declare::<EngineerRaceKind>(&mut text);
    declare::<EngineerRace>(&mut text);
    declare::<EngineerSound>(&mut text);
    declare::<EngineerAlert>(&mut text);
    declare::<EngineerGap>(&mut text);
    declare::<EngineerRaceDetail>(&mut text);
    constants!(&mut text, "engineerLocales", EngineerLocale::ALL);
    constants!(&mut text, "engineerFamilies", EngineerFamily::ALL);
    constants!(&mut text, "engineerChatters", EngineerChatter::ALL);
    constants!(
        &mut text,
        "engineerKeyStates",
        [
            EngineerKeyState::None,
            EngineerKeyState::Waiting,
            EngineerKeyState::Registered,
            EngineerKeyState::InUse,
            EngineerKeyState::Invalid,
            EngineerKeyState::Failed
        ]
    );
    constants!(
        &mut text,
        "engineerPreviewResults",
        [
            EngineerPreviewResult::Played,
            EngineerPreviewResult::NoAccess,
            EngineerPreviewResult::Disabled,
            EngineerPreviewResult::VolumeZero,
            EngineerPreviewResult::Muted,
            EngineerPreviewResult::Busy,
            EngineerPreviewResult::Old,
            EngineerPreviewResult::UnknownIntent,
            EngineerPreviewResult::Missing,
            EngineerPreviewResult::Failed,
            EngineerPreviewResult::NotRunning,
            EngineerPreviewResult::NoAnswer
        ]
    );
    constants!(
        &mut text,
        "engineerRaceKinds",
        [
            EngineerRaceKind::Practice,
            EngineerRaceKind::Qualifying,
            EngineerRaceKind::Race,
            EngineerRaceKind::Other,
            EngineerRaceKind::Unknown
        ]
    );
    constants!(
        &mut text,
        "engineerSounds",
        [
            EngineerSound::Voice,
            EngineerSound::Text,
            EngineerSound::Muted
        ]
    );
    text
}
pub(crate) fn corpus() -> serde_json::Value {
    let view: EngineerView = serde_json::from_str(include_str!(concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../../hub-web/fixtures/engineer-base.json"
    )))
    .expect("engineer fixture");
    let race = EngineerRace {
        id: "1-1".into(),
        track: "Sebring".into(),
        kind: EngineerRaceKind::Race,
        started_ms: 1_000,
        alerts: 1,
        voiced: 1,
        incomplete: false,
    };
    let detail = EngineerRaceDetail {
        race: race.clone(),
        alerts: vec![EngineerAlert {
            clock_s: Some(12),
            lap: Some(1),
            family: EngineerFamily::Spotter,
            text: "Coche a la derecha".into(),
            sound: EngineerSound::Voice,
        }],
        gaps: vec![EngineerGap {
            from_s: 560,
            to_s: 700,
        }],
    };
    let responses = [
        Reply::EngineerGet {
            value: view.clone(),
        },
        Reply::EngineerSave {
            value: view.clone(),
            rejected: Some(EngineerKeyRejection::Profile {
                name: "Carrera".into(),
            }),
        },
        Reply::EngineerRestart {
            value: view.clone(),
        },
        Reply::EngineerPreview {
            result: EngineerPreviewResult::Played,
        },
        Reply::EngineerHistoryList { races: vec![race] },
        Reply::EngineerHistoryGet { value: detail },
    ];
    let mut host: Vec<HostToUi> = responses
        .into_iter()
        .map(|result| HostToUi::Response { id: 1, result })
        .collect();
    host.push(HostToUi::Failure {
        id: 1,
        error: HostError::EngineerConflict {
            current: view.clone(),
        },
    });
    let requests = [
        Request::EngineerGet {},
        Request::EngineerSave {
            settings: view.settings.clone(),
            base_revision: view.revision.clone(),
        },
        Request::EngineerRestart {},
        Request::EngineerPreview {
            intent: "spotter.car_left".into(),
        },
        Request::EngineerHistoryList {},
        Request::EngineerHistoryGet { id: "1-1".into() },
    ];
    host.push(HostToUi::Event {
        event: Event::Engineer { value: view },
    });
    let mut ui: Vec<UiToHost> = requests
        .into_iter()
        .map(|request| UiToHost::Request { id: 1, request })
        .collect();
    ui.push(UiToHost::Subscribe {
        topic: Topic::Engineer,
    });
    ui.push(UiToHost::Unsubscribe {
        topic: Topic::Engineer,
    });

    serde_json::json!({"host":host,"ui":ui})
}
