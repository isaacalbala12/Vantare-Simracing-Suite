//! El consejo de estrategia es opcional: la foto del núcleo Go (`core-go`,
//! `TestStrategyFixture`) se lee con él, sin él y con nombres de otra versión.
use vantare_domain::Quality;
use vantare_domain::live_strategy::{Alert, Confidence, LiveStrategy, Reason, Verdict};
use vantare_ipc::{snapshot_from_json, snapshot_to_json};

const PHOTO: &str = include_str!("fixtures/live-strategy.json");

#[test]
fn a_photo_with_the_advice_reads_like_the_same_photo_without_it() {
    let snapshot = snapshot_from_json(PHOTO).expect("foto con consejo");
    let mut value: serde_json::Value = serde_json::from_str(PHOTO).expect("JSON");
    let player = value["state"]["player"].as_object_mut().expect("jugador");
    assert!(player.remove("live_strategy").is_some());
    let without = snapshot_from_json(&value.to_string()).expect("foto sin consejo");
    assert_eq!(snapshot.state.cars, without.state.cars);
    assert_eq!(snapshot.state.session, without.state.session);
    let with = snapshot.state.player.expect("jugador");
    let mut without = without.state.player.expect("jugador");
    assert_eq!(without.live_strategy, Quality::Unavailable);
    without.live_strategy = with.live_strategy;
    assert_eq!(with, without);
    let expected = LiveStrategy {
        verdict: Verdict::Stop,
        held: true,
        reason: Reason::Energy,
        confidence: Confidence::Probable,
        alert: Alert::Soon,
        age_s: 2.5,
        margin_laps: -0.6,
        race_laps: 34,
        first_stop_lap: 38,
        last_stop_lap: 44,
        stops: 2,
        fuel_add_l: 41.5,
        energy_add: 0.48,
        saving_per_lap: 0.03,
    };
    assert_eq!(with.live_strategy, Quality::Estimated(expected));
}

#[test]
fn names_and_fields_of_a_later_version_do_not_lose_the_photo() {
    let later = PHOTO
        .replace(r#""reason":"energy""#, r#""reason":"tyres","future":[1]"#)
        .replace(r#""alert":"soon""#, r#""alert":"weather""#);
    assert_ne!(later, PHOTO);
    let snapshot = snapshot_from_json(&later).expect("foto de una versión posterior");
    let player = snapshot.state.player.expect("jugador");
    let advice = player.live_strategy.current().expect("consejo");
    assert_eq!((advice.reason, advice.alert), (Reason::Other, Alert::None));
    assert_eq!(advice.last_stop_lap, 44);
}

#[test]
fn what_rust_writes_it_reads_back() {
    let snapshot = snapshot_from_json(PHOTO).expect("foto");
    let text = snapshot_to_json(&snapshot).expect("DTO");
    assert_eq!(snapshot_from_json(&text).expect("ida y vuelta"), snapshot);
}
