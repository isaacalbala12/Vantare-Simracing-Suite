//! Revisión 14: lo que Combustible enseña con los datos que el núcleo empieza a
//! dar (vueltas restantes por tiempo y energía en GT3).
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
fn para_terminar_cuenta_tambien_la_energia() {
    let mut s = gt3(75.0, 3.0, Quality::Estimated(40));
    let fuel = &mut s.state.player.as_mut().unwrap().fuel;
    fuel.energy = Quality::Reliable(0.2);
    fuel.energy_per_lap = Quality::Estimated(0.05);
    let finish = project(&s, Preferences::default()).finish.unwrap();
    assert_eq!(finish.stops, 2, "4 vueltas de energía, 20 por carga");
}

/// En la última vuelta, con gasolina para 1,3. Con el líder en meta queda una,
/// también si el dato no llega, y ninguna al cruzar.
#[test]
fn en_la_ultima_vuelta_no_manda_a_boxes() {
    let prefs = Preferences::default();
    let before = project(&gt3(3.9, 3.0, Quality::Estimated(1)), prefs);
    assert!(matches!(before.plan, Plan::Finish(_)), "{:?}", before.plan);
    for (remaining, left) in [
        (Quality::Estimated(1), 0.9),
        (Quality::Unavailable, 0.9),
        (Quality::Estimated(0), 3.9),
    ] {
        let mut s = gt3(3.9, 3.0, remaining);
        s.state.session.timing.finished_at_s = Quality::Reliable(3601.0);
        let after = project(&s, prefs);
        assert!(
            matches!(after.plan, Plan::Finish(spare) if (spare - left).abs() < 1e-9),
            "{:?}",
            after.plan
        );
        assert_eq!(after.finish, None);
    }
    // Sin saber cuántas quedan y con la carrera en marcha, sigue avisando.
    let racing = project(&gt3(3.9, 3.0, Quality::Unavailable), prefs);
    assert_eq!(racing.plan, Plan::Now);
}

/// Un GT3 o un Hypercar de LMU sin dato de energía: ni «0 paradas» ni «llegas».
/// Un LMP2 no la gasta, y le basta la gasolina.
#[test]
fn sin_dato_de_energia_se_dice_que_falta() {
    let prefs = Preferences::default();
    for (class, known) in [("GT3", false), ("Hyper", false), ("LMP2", true)] {
        let mut s = gt3(75.0, 3.0, Quality::Estimated(20));
        s.origin.source.simulator = "lmu";
        s.state.cars[0].class = Some(vantare_domain::Class {
            name: class.into(),
            ..vantare_domain::Class::default()
        });
        let board = project_with_config(&s, prefs, Config::default());
        let shown = labels(&board, prefs);
        assert_eq!(shown.stops, if known { "0" } else { "—" }, "{class}");
        assert_eq!(matches!(board.plan, Plan::Finish(_)), known, "{class}");
        assert_eq!(board.plan == Plan::Unknown, !known, "{class}");
        s.state.player.as_mut().unwrap().fuel.level_l = Quality::Reliable(3.0);
        assert_eq!(project(&s, prefs).plan, Plan::Now, "{class}, sin gasolina");
    }
}

/// Con gasolina para 1,3 vueltas al empezar la última, «meta» toda la vuelta: lo ya
/// recorrido no se vuelve a pedir. Con 0,9 no llega, y lo dice desde el principio.
#[test]
fn a_media_vuelta_sigue_llegando() {
    let prefs = Preferences::default();
    for (laps, arrives) in [(1.3, true), (0.9, false)] {
        for step in 0..20 {
            let done = f64::from(step) / 20.0;
            let mut s = gt3((laps - done) * 3.0, 3.0, Quality::Estimated(1));
            if laps < done {
                break;
            }
            s.state.session.track_length_m = Quality::Reliable(5000.0);
            s.state.cars[0].lap_distance_m = Quality::Reliable(5000.0 * done);
            let board = project_with_config(&s, prefs, Config::default());
            assert_eq!(
                matches!(board.plan, Plan::Finish(_)),
                arrives,
                "{laps} {done}"
            );
            assert_eq!(board.plan == Plan::Now, !arrives, "{laps} {done}");
            assert_eq!(board.finish.is_none(), arrives, "{laps} {done}");
            assert_eq!(labels(&board, prefs).stops == "0", arrives, "{laps} {done}");
        }
    }
}

/// La vuelta de parada no cambia a mitad de vuelta.
#[test]
fn la_vuelta_de_parada_no_baila() {
    for (laps, plan) in [
        (4.2, Plan::Stop(17)),
        (1.6, Plan::Stop(14)),
        (1.4, Plan::Now),
    ] {
        for step in 0..20 {
            let done = f64::from(step) / 20.0;
            let mut s = gt3((laps - done) * 3.0, 3.0, Quality::Estimated(20));
            s.state.session.track_length_m = Quality::Reliable(5000.0);
            s.state.cars[0].lap_distance_m = Quality::Reliable(5000.0 * done);
            assert_eq!(
                project(&s, Preferences::default()).plan,
                plan,
                "{laps} {done}"
            );
        }
    }
}
