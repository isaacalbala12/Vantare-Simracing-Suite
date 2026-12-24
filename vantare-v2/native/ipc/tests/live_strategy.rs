//! El consejo de estrategia es opcional: la foto del núcleo Go (`core-go`,
//! `TestStrategyFixture`) se lee con él, sin él y con nombres de otra versión.
use vantare_ipc::snapshot_from_json;

const PHOTO: &str = include_str!("fixtures/live-strategy.snapshot.json");

#[test]
fn a_photo_with_the_advice_reads_like_the_same_photo_without_it() {
    let snapshot = snapshot_from_json(PHOTO).expect("foto con consejo");
    let mut value: serde_json::Value = serde_json::from_str(PHOTO).expect("JSON");
    let player = value["state"]["player"].as_object_mut().expect("jugador");
    assert!(player.remove("live_strategy").is_some());
    let without = snapshot_from_json(&value.to_string()).expect("foto sin consejo");
    assert_eq!(snapshot.state.cars, without.state.cars);
    assert_eq!(snapshot.state.session, without.state.session);
    let (with, without) = (snapshot.state.player, without.state.player);
    assert_eq!(with.map(|p| p.fuel), without.map(|p| p.fuel));
}
