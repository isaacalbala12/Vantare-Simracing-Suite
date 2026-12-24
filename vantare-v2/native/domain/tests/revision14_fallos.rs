//! Revisión 14: lo que Combustible enseña con los datos que el núcleo empieza a
//! dar (vueltas restantes por tiempo y energía en GT3). Fallan hoy:
//! `cargo test -p vantare-domain --test revision14_fallos -- --ignored`
use vantare_domain::format::Preferences;
use vantare_domain::fuel_strategy::{Config, Plan, labels, project, project_with_config};
use vantare_domain::{
    Capability, Car, CarId, Fuel, Player, Quality, SessionKind, Snapshot, SourceState,
};

/// Un GT3 en marcha en una carrera por tiempo, en su vuelta 14.
fn gt3(level: f64, per_lap: f64, remaining: Quality<u32>) -> Snapshot {
    let mut s = Snapshot::default();
    s.state.source_state = SourceState::Live;
    s.state.capabilities.fuel = Capability::Fresh;
    s.state.session.kind = Quality::Reliable(SessionKind::Race);
    s.state.session.laps_remaining = remaining;
    s.state.cars = vec![Car {
        id: CarId(1),
        laps: Quality::Reliable(13),
        in_pits: Quality::Reliable(false),
        ..Car::default()
    }];
    s.state.player = Some(Player {
        car: CarId(1),
        fuel: Fuel {
            level_l: Quality::Reliable(level),
            capacity_l: Quality::Reliable(100.0),
            per_lap_l: Quality::Estimated(per_lap),
            ..Fuel::default()
        },
        ..Player::default()
    });
    s
}

/// Gasolina para 25 vueltas y energía para 4, a 20 de meta.
#[test]
#[ignore = "revisión 14: falla hoy"]
fn paradas_cuenta_tambien_la_energia() {
    let mut s = gt3(75.0, 3.0, Quality::Estimated(20));
    let fuel = &mut s.state.player.as_mut().unwrap().fuel;
    fuel.energy = Quality::Reliable(0.2);
    fuel.energy_per_lap = Quality::Estimated(0.05);
    let prefs = Preferences::default();
    let board = project_with_config(&s, prefs, Config::default());
    let shown = labels(&board, prefs);
    assert_eq!(board.plan, Plan::Stop(17), "para dentro de 4 vueltas");
    assert_ne!(
        shown.stops, "0",
        "el look Eficiencia dice {} {} y {} vueltas, y la energía se acaba en 4",
        shown.stops, shown.stops_label, shown.laps
    );
}

/// El look Vantare: a 40 vueltas, la energía pide dos paradas y se lee una.
#[test]
#[ignore = "revisión 14: falla hoy"]
fn para_terminar_cuenta_tambien_la_energia() {
    let mut s = gt3(75.0, 3.0, Quality::Estimated(40));
    let fuel = &mut s.state.player.as_mut().unwrap().fuel;
    fuel.energy = Quality::Reliable(0.2);
    fuel.energy_per_lap = Quality::Estimated(0.05);
    let finish = project(&s, Preferences::default()).finish.unwrap();
    assert_eq!(finish.stops, 2, "4 vueltas de energía, 20 por carga");
}

/// En la última vuelta, con gasolina para 1,3: al ver el líder la bandera el
/// núcleo retira las vueltas restantes.
#[test]
#[ignore = "revisión 14: falla hoy"]
fn en_la_ultima_vuelta_no_manda_a_boxes() {
    let prefs = Preferences::default();
    let before = project(&gt3(3.9, 3.0, Quality::Estimated(1)), prefs);
    assert!(matches!(before.plan, Plan::Finish(_)), "{:?}", before.plan);
    let after = project(&gt3(3.9, 3.0, Quality::Unavailable), prefs);
    assert_ne!(after.plan, Plan::Now, "de «llegas» a «entra esta vuelta»");
}
