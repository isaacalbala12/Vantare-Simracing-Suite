//! #2916 · Qué hace la sesión real cuando el proceso «Hub» termina con cada
//! código. Contexto (#2934): el anfitrión del Hub web salía con 0 al aceptar un
//! cierre por carrera; con 0 la sesión entera se para y solo el 11 la conserva.
//!
//! Procesos propios mínimos (`cmd.exe`) que esperan el EOF de su stdin y las
//! mismas políticas que registra `main.rs`. Sin esperas temporizadas: cada
//! salida se recoge antes de que el supervisor la observe y el reloj de la
//! sesión se inyecta.
use super::super::{Program, session::Policy};
use super::*;
use std::path::PathBuf;

const CORE: usize = 0;
const OVERLAYS: usize = 1;
const HUB: usize = 2;
const GRACE: Duration = Duration::from_secs(30);

fn shell(name: &'static str, script: String) -> Service {
    let program = Program {
        path: PathBuf::from(std::env::var_os("COMSPEC").expect("shell de Windows")),
        args: vec!["/D".into(), "/C".into(), script],
    };
    Service::new(name, program, 2)
}

fn until_eof(name: &'static str, code: u8) -> Service {
    shell(name, format!("set /p line= & exit /b {code}"))
}

/// Núcleo, overlays y Hub con las políticas de `main.rs`: el Hub se queda con
/// la de consumidor (`stop_on_success`).
fn services(hub: Service) -> [Service; 3] {
    [
        until_eof("núcleo", 0).with_policy(Policy::core(2)),
        until_eof("overlays", 0),
        hub,
    ]
}

fn started<'a>(services: &'a mut [Service], workers: &'a mut Workers) -> Driver<'a> {
    let now = Instant::now();
    let machine = Session::new(services.iter().map(|service| service.policy), GRACE, now);
    let mut driver = Driver {
        services,
        workers,
        machine,
        primary: None,
        closed: None,
        grace: GRACE,
        hub_index: Some(HUB),
    };
    tick(&mut driver, now, false);
    assert_eq!(driver.machine.phase, Phase::Running);
    driver
}

fn tick(driver: &mut Driver<'_>, now: Instant, workers_done: bool) {
    let event = Event::Tick {
        permitted: false,
        workers_done,
    };
    let actions = driver.machine.paso(event, now);
    driver.actions(actions);
}

/// Recoge la salida de todos los hijos indicados y solo entonces deja que el
/// supervisor la observe, una vez: `observe` se lleva a cualquiera que ya haya
/// salido, así que quien salga a la vez se espera junto.
fn exits(driver: &mut Driver<'_>, indices: &[usize]) {
    for &index in indices {
        let child = driver.services[index].child.as_mut().expect("hijo propio");
        drop(child.stdin.take());
        child.wait().expect("barrera de salida");
    }
    driver.observe();
}

/// En marcha y sin que nadie le haya pedido cerrar.
fn untouched(driver: &mut Driver<'_>, index: usize) -> bool {
    driver.services[index]
        .child
        .as_mut()
        .is_some_and(|child| child.stdin.is_some() && matches!(child.try_wait(), Ok(None)))
}

#[test]
fn hub_exit_zero_stops_core_and_overlays() {
    let mut services = services(until_eof("Hub", 0));
    let mut workers = Workers::default();
    let mut driver = started(&mut services, &mut workers);

    exits(&mut driver, &[HUB]);

    assert!(matches!(
        driver.machine.phase,
        Phase::Stopping {
            reason: Reason::Finished(HUB),
            ..
        }
    ));
    // Overlays recibe su EOF en el acto; el núcleo, cuando salen los consumidores.
    assert!(driver.machine.closing(OVERLAYS));
    exits(&mut driver, &[OVERLAYS]);
    tick(&mut driver, Instant::now(), true);
    assert!(driver.machine.closing(CORE));
    exits(&mut driver, &[CORE]);
    assert_eq!(driver.machine.phase, Phase::Finished(Reason::Finished(HUB)));
}

/// El bucle completo de producción: nadie pide parar y la sesión entera termina
/// con éxito solo porque el Hub ha salido con 0.
#[test]
fn the_real_supervisor_loop_ends_the_session_when_the_hub_exits_zero() {
    let mut services = services(shell("Hub", "exit /b 0".into()));
    let name = format!(r"Local\vantare-test-2916-{}", std::process::id());
    let stop = Stop::create(&format!("{name}-stop")).expect("evento propio");
    let instance = Instance::acquire(&format!("{name}-instance"))
        .expect("mutex propio")
        .expect("sin otro dueño");

    let code = run(
        &mut services,
        &stop,
        &instance,
        None,
        GRACE,
        &mut Workers::default(),
    )
    .expect("cierre limpio, sin matar a nadie");

    assert_eq!(format!("{code:?}"), format!("{:?}", ExitCode::SUCCESS));
    assert!(services.iter().all(|service| service.child.is_none()));
}

/// El 10 llega como orden de parada, no como salida del hijo: el Hub, ya
/// recogido, sigue «cerrándose» para la sesión y el núcleo no recibe su EOF
/// hasta la reserva final.
#[test]
fn hub_exit_ten_stops_the_session_to_restart_it() {
    let mut services = services(until_eof("Hub", 10));
    let mut workers = Workers::default();
    let mut driver = started(&mut services, &mut workers);

    exits(&mut driver, &[HUB]);

    assert!(matches!(
        driver.machine.phase,
        Phase::Stopping {
            reason: Reason::Stopped,
            ..
        }
    ));
    assert!(driver.machine.closing(OVERLAYS));
    assert!(driver.machine.closing(HUB));
    exits(&mut driver, &[OVERLAYS]);
    tick(&mut driver, Instant::now(), true);
    assert!(!driver.machine.closing(CORE));
}

#[test]
fn hub_exit_eleven_leaves_core_and_overlays_running_and_the_hub_reopenable() {
    let mut services = services(until_eof("Hub", 11));
    let mut workers = Workers::default();
    let mut driver = started(&mut services, &mut workers);

    exits(&mut driver, &[HUB]);
    tick(
        &mut driver,
        Instant::now() + Duration::from_secs(3600),
        false,
    );

    assert_eq!(driver.machine.phase, Phase::Running);
    assert!(untouched(&mut driver, CORE));
    assert!(untouched(&mut driver, OVERLAYS));
    assert!(driver.services[HUB].child.is_none(), "no se relanza solo");
    let actions = driver.machine.paso(Event::OpenHub(HUB), Instant::now());
    driver.actions(actions);
    assert!(untouched(&mut driver, HUB));
}

#[test]
fn hub_failure_keeps_the_session_and_relaunches_the_hub() {
    let mut services = services(until_eof("Hub", 1));
    let mut workers = Workers::default();
    let mut driver = started(&mut services, &mut workers);

    exits(&mut driver, &[HUB]);

    assert_eq!(driver.machine.phase, Phase::Running);
    assert!(driver.services[HUB].child.is_none());
    tick(
        &mut driver,
        Instant::now() + Duration::from_secs(3600),
        false,
    );
    assert!(untouched(&mut driver, HUB));
    assert!(untouched(&mut driver, CORE));
    assert!(untouched(&mut driver, OVERLAYS));
}

/// Matiz para quien cambie los códigos: con la sesión ya parando, un 11 no da
/// al Hub por recogido y el núcleo no recibe su EOF hasta la reserva final. Con
/// 0 lo recibe en cuanto salen los consumidores.
#[test]
fn while_stopping_a_hub_exit_eleven_delays_the_core_close_until_the_deadline() {
    for (code, core_told_at_once) in [(0, true), (11, false)] {
        let mut services = services(until_eof("Hub", code));
        let mut workers = Workers::default();
        let mut driver = started(&mut services, &mut workers);
        let asked = Instant::now();
        let actions = driver.machine.paso(Event::Stop(Reason::Stopped), asked);
        driver.actions(actions);

        exits(&mut driver, &[HUB, OVERLAYS]);
        tick(&mut driver, asked, true);

        assert_eq!(driver.machine.closing(CORE), core_told_at_once, "{code}");
        if !core_told_at_once {
            tick(&mut driver, asked + GRACE, true);
            assert!(driver.machine.closing(CORE), "{code}");
        }
    }
}
