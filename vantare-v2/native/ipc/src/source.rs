//! Fuentes de fotos para los hosts de overlays: pipe del núcleo o
//! carrera sintética local para probar los widgets sin núcleo.

use crate::{Demand, Photo};
use std::sync::{Arc, Mutex, PoisonError};
use std::thread;
use std::time::{Duration, Instant};

use vantare_domain::Quality::{Estimated, Reliable};
use vantare_domain::{
    Capabilities, Capability, Car, CarId, Class, ClassId, Driver, Flag, FlagKind, FlagScope, Gap,
    Player, Pose, Session, SessionKind, Snapshot, SourceState, State, Telemetry,
};

/// Snapshots que publica el núcleo en el pipe `<name>`. El `Subscriber` se
/// conecta y reconecta solo (el núcleo puede arrancar después o reiniciarse con
/// otra época); esto solo reenvía lo más reciente a `run`.
///
/// # Errors
/// Si el sistema no puede crear la conexión o el hilo.
#[derive(Clone)]
pub struct DemandHandle(Arc<Mutex<Demand>>, crate::ConnectionStatus);
impl DemandHandle {
    pub fn new(demand: Demand) -> Self {
        Self(
            Arc::new(Mutex::new(demand)),
            crate::ConnectionStatus::default(),
        )
    }
    pub fn connection(&self) -> crate::ConnectionStatus {
        self.1.clone()
    }
    pub fn set(&self, demand: Demand) {
        *self.0.lock().unwrap_or_else(PoisonError::into_inner) = demand;
    }
    fn current(&self) -> Demand {
        self.0
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .clone()
    }
}

/// Fuente con diagnóstico de conexión para el host de ventanas de medición.
/// `None` conserva el saludo completo legado usado al guardar una escena.
/// # Errors
/// Los mismos que el transporte IPC.
pub fn pipe_feed_observed(
    name: &str,
    handle: Option<DemandHandle>,
) -> Result<flume::Receiver<Arc<Snapshot>>, crate::Error> {
    start_feed(name, handle, |photo| photo.snapshot)
}

pub fn layout_feed(
    name: &str,
    handle: DemandHandle,
) -> Result<flume::Receiver<Photo>, crate::Error> {
    start_feed(name, Some(handle), std::convert::identity)
}

fn start_feed<T: Send + 'static>(
    name: &str,
    handle: Option<DemandHandle>,
    convert: impl Fn(Photo) -> T + Send + 'static,
) -> Result<flume::Receiver<T>, crate::Error> {
    let connection = handle
        .as_ref()
        .map_or_else(crate::ConnectionStatus::default, DemandHandle::connection);
    let mut requested = handle
        .as_ref()
        .map_or_else(Demand::all, DemandHandle::current);
    // El pipe es solo del usuario actual (ACL del núcleo).
    let mut subscriber = crate::Subscriber::connect_observed(
        name,
        handle.as_ref().map(|_| requested.clone()),
        connection.clone(),
        |_| true,
    )?;
    let (tx, rx) = flume::bounded(4);
    let oldest = rx.clone();
    thread::Builder::new()
        .name("pipe-feed".into())
        .spawn(move || {
            let mut watch = Watch::new(&subscriber);
            let mut freshness = crate::freshness::state(&Snapshot::default());
            while tx.receiver_count() > 1 {
                if let Some(handle) = &handle {
                    let next = handle.current();
                    if next != requested {
                        if let Err(error) = subscriber.set_demand(next.clone()) {
                            eprintln!("actualizar demanda: {error}");
                            thread::sleep(Duration::from_millis(50));
                            continue;
                        }
                        requested = next;
                        watch = Watch::new(&subscriber);
                    }
                }
                let incoming = {
                    #[cfg(feature = "paint-stats")]
                    let _span = crate::profiling::begin(crate::profiling::Stage::Feed);
                    subscriber.next_photo(Duration::from_millis(50))
                };
                #[cfg(feature = "paint-stats")]
                if let Some(photo) = &incoming {
                    crate::profiling::mark(
                        "received",
                        "ipc",
                        photo.snapshot.epoch,
                        photo.snapshot.sequence,
                        u64::try_from(photo.snapshot.origin.received_at.as_nanos())
                            .unwrap_or(u64::MAX),
                    );
                }
                if let Some(photo) = watch.look(&subscriber, incoming, &requested) {
                    crate::freshness::log_transition(
                        "ui",
                        freshness,
                        &photo.snapshot,
                        crate::freshness::source_reason(photo.snapshot.state.source_state),
                        None,
                    );
                    freshness = crate::freshness::state(&photo.snapshot);
                    send_latest(&tx, &oldest, convert(photo));
                }
            }
        })?;
    Ok(rx)
}

/// Mismo plazo que el timeout de E/S del pipe; reloj local, no el del simulador.
const PIPE_SILENCE_LIMIT: Duration = Duration::from_secs(5);
/// Un núcleo vivo que en marcha no manda ninguna foto en este tiempo se ha quedado
/// atascado. Manda una cada 500 ms como mucho (`freshness::STALL_LIMIT`) y la demanda
/// más lenta también es de 500 ms: entre las dos, una cada segundo en el peor caso.
/// El doble no salta por una foto tardía y es lo que duran los permisos sin núcleo.
const PHOTO_LIMIT: Duration = Duration::from_secs(2);
/// Lo más que cuenta una vuelta del lector. Si el equipo da un tirón o se suspende,
/// el núcleo tampoco ha corrido: ese tiempo no es silencio suyo.
const LONGEST_STEP: Duration = Duration::from_millis(250);

/// Lo que dicen los dos programas cuando dejan de llegar fotos. Se mira en cada
/// vuelta del lector, con foto o sin ella.
pub struct Watch {
    health: PipeHealth,
    awake: Duration,
    looked: Instant,
    activity: u64,
}

impl Watch {
    pub fn new(subscriber: &crate::Subscriber) -> Self {
        Self {
            health: PipeHealth::default(),
            awake: Duration::ZERO,
            looked: Instant::now(),
            activity: subscriber.activity(),
        }
    }

    /// La foto que hay que enseñar: la que acaba de llegar o, si falta demasiado,
    /// una sola copia de la última diciendo lo que pasa.
    pub fn look(
        &mut self,
        subscriber: &crate::Subscriber,
        incoming: Option<Photo>,
        requested: &Demand,
    ) -> Option<Photo> {
        self.awake += self.looked.elapsed().min(LONGEST_STEP);
        self.looked = Instant::now();
        let activity = subscriber.activity();
        if std::mem::replace(&mut self.activity, activity) != activity {
            self.health.heard(self.awake);
        }
        let snapshot = if subscriber.connection().incompatible() {
            self.health.incompatible()?
        } else if let Some(photo) = incoming {
            self.health
                .received(Arc::clone(&photo.snapshot), self.awake);
            return Some(photo);
        } else {
            self.health.silence(self.awake)?
        };
        Some(Photo {
            snapshot,
            demand: requested.clone(),
            recording: None,
        })
    }
}

#[derive(Default)]
struct PipeHealth {
    last: Option<Arc<Snapshot>>,
    /// Último mensaje, aunque fuera un latido, y última foto.
    received_at: Duration,
    photo_at: Duration,
    lost: bool,
    stalled: bool,
}

impl PipeHealth {
    fn heard(&mut self, now: Duration) {
        self.received_at = now;
    }

    fn received(&mut self, snapshot: Arc<Snapshot>, now: Duration) {
        self.last = Some(snapshot);
        (self.received_at, self.photo_at) = (now, now);
        (self.lost, self.stalled) = (false, false);
    }

    fn incompatible(&mut self) -> Option<Arc<Snapshot>> {
        if self.lost {
            return None;
        }
        self.lost = true;
        let last = self.last.as_deref().cloned().unwrap_or_default();
        Some(aged(last, SourceState::Lost))
    }

    fn silence(&mut self, now: Duration) -> Option<Arc<Snapshot>> {
        let last = self.last.as_deref().filter(|_| !self.lost)?;
        if now.saturating_sub(self.received_at) >= PIPE_SILENCE_LIMIT {
            self.lost = true;
            return Some(aged(last.clone(), SourceState::Lost));
        }
        // Parado, en pausa o sin sesión, el núcleo puede callar: ahí nada envejece.
        if !self.stalled
            && last.state.source_state == SourceState::Live
            && now.saturating_sub(self.photo_at) >= PHOTO_LIMIT
        {
            self.stalled = true;
            return Some(aged(last.clone(), SourceState::Stale));
        }
        None
    }
}

fn aged(mut snapshot: Snapshot, state: SourceState) -> Arc<Snapshot> {
    vantare_domain::degrade(&mut snapshot.state);
    snapshot.state.source_state = state;
    Arc::new(snapshot)
}

fn send_latest<T>(tx: &flume::Sender<T>, oldest: &flume::Receiver<T>, mut snapshot: T) {
    loop {
        match tx.try_send(snapshot) {
            Ok(()) | Err(flume::TrySendError::Disconnected(_)) => return,
            Err(flume::TrySendError::Full(value)) => {
                snapshot = value;
                // Si run acaba de vaciarlo, se reintenta el envío igualmente.
                let _ = oldest.try_recv();
            }
        }
    }
}

/// Instantáneas por segundo de la secuencia sintética.
const RATE_HZ: u64 = 30;
const CARS: u32 = 22;
const PLAYER: u32 = 9;

fn all_fresh() -> Capabilities {
    let fresh = Capability::Fresh;
    Capabilities {
        session_clock: fresh,
        positions: fresh,
        lap_times: fresh,
        gaps: fresh,
        pit_status: fresh,
        flags: fresh,
        spatial: fresh,
        driver_inputs: fresh,
        powertrain: fresh,
        fuel: fresh,
        delta: fresh,
        sectors: fresh,
        lap_progress: fresh,
        weather: fresh,
        damage: fresh,
    }
}

fn car(id: u32, name: String, position: u32) -> Car {
    Car {
        id: CarId(id),
        driver: Driver {
            name,
            ..Driver::default()
        },
        class: Some(Class {
            id: ClassId(1),
            name: "LMP2".into(),
        }),
        position: Reliable(position),
        ..Car::default()
    }
}

/// Escena `standings-44` de `parity/SPEC.md` §3: práctica, 44 coches, jugador
/// en P9, reloj 58:12, sin número, gap ni mejor vuelta. Es la que se compara
/// con `reference/standings-44.png`.
pub fn fixed() -> Snapshot {
    const TOP: [&str; 10] = [
        "DRIVER-012",
        "DRIVER-007",
        "DRIVER-019",
        "DRIVER-013",
        "DRIVER-023",
        "DRIVER-035",
        "DRIVER-016",
        "DRIVER-025",
        "PLAYER",
        "DRIVER-030",
    ];
    let cars = (1..=44)
        .map(|position| {
            let name = TOP
                .get(position as usize - 1)
                .map_or_else(|| format!("DRIVER-{position:03}"), |name| (*name).into());
            car(position, name, position)
        })
        .collect();
    Snapshot {
        epoch: 1,
        sequence: 1,
        state: State {
            driving_situation: vantare_domain::DrivingSituation::Unknown,
            source_state: vantare_domain::SourceState::Live,
            capabilities: Capabilities {
                positions: Capability::Fresh,
                session_clock: Capability::Fresh,
                ..Capabilities::default()
            },
            session: Session {
                kind: Reliable(SessionKind::Practice),
                remaining_s: Reliable(3492.4),
                track_name: Reliable("Circuit de Barcelona".into()),
                ..Session::default()
            },
            cars,
            player: Some(Player {
                car: CarId(9),
                ..Player::default()
            }),
            ..State::default()
        },
        ..Snapshot::default()
    }
}

/// Carrera de 22 coches de estrés: cambia todo en cada instantánea
/// (reordenaciones cada pocos segundos, gaps continuos, boxes frecuentes).
pub fn synthetic(tick: u64) -> Snapshot {
    race(tick, false)
}

/// Carrera de 22 coches con el ritmo de una real: la clasificación se reordena
/// cada varios segundos; los gaps, vueltas y mejores vueltas de cada coche solo
/// cambian al cruzar meta (una vez por vuelta, escalonados entre coches); el
/// reloj avanza cada segundo. Radar y pedales sí cambian continuamente, como la
/// telemetría del jugador.
pub fn realistic(tick: u64) -> Snapshot {
    race(tick, true)
}

/// Escena quieta (`fixed`) con la secuencia avanzando: ningún ViewModel cambia.
pub fn quiet(tick: u64) -> Snapshot {
    Snapshot {
        sequence: tick + 1,
        ..fixed()
    }
}

/// Carrera determinista en función del tiempo: reordenaciones, paradas en boxes,
/// mejoras de vuelta, coches alrededor del jugador y pedales.
#[allow(
    clippy::cast_precision_loss,
    clippy::cast_possible_truncation,
    clippy::cast_sign_loss
)] // Existing bounded synthetic scene arithmetic, inherited from UI before extraction.
fn race(tick: u64, realistic: bool) -> Snapshot {
    let t = tick as f64 / RATE_HZ as f64;
    // Orden por una clave que oscila: los coches se adelantan de forma suave.
    let mut order: Vec<u32> = (1..=CARS).collect();
    let key = |id: u32| {
        // La realista adelanta unas 4 veces por minuto entre los 10 primeros.
        let (speed, amplitude) = if realistic { (0.008, 2.0) } else { (0.3, 2.0) };
        f64::from(id) + amplitude * (t * speed + f64::from(id)).sin()
    };
    order.sort_by(|a, b| key(*a).total_cmp(&key(*b)));

    let mut previous_gap = 0.0;
    let cars = order
        .iter()
        .enumerate()
        .map(|(index, &id)| {
            let position = index as u32 + 1;
            let phase = f64::from(id);
            // Vuelta en curso de este coche: 90 s, escalonadas entre coches.
            let lap = ((t + 4.0 * phase) / 90.0).floor();
            let gap = 0.45 * index as f64
                + if realistic {
                    0.3 * (lap + phase).sin()
                } else {
                    0.05 * (t * 0.7 + phase).sin()
                };
            let mut car = car(id, format!("PILOTO {id:02}"), position);
            car.number = id.to_string();
            car.laps = Reliable(1 + lap as u32);
            car.best_lap_s = Reliable(
                100.0 + 0.13 * phase
                    - if realistic {
                        ((t + 7.0 * phase) / 120.0).floor()
                    } else {
                        (t / 20.0).floor()
                    } * 0.01,
            );
            car.last_lap_s = Reliable(
                101.0
                    + 0.11 * phase
                    + if realistic {
                        0.05 * (lap + phase).sin()
                    } else {
                        0.0
                    },
            );
            car.gap_leader = Reliable(Gap::Time { seconds: gap });
            car.gap_ahead = Estimated(Gap::Time {
                seconds: (gap - previous_gap).max(0.0),
            });
            car.in_pits = Reliable(if realistic {
                // Un coche distinto entra 20 s cada 5 minutos.
                t % 300.0 < 20.0 && u64::from(id) == (t / 300.0) as u64 % u64::from(CARS) + 1
            } else {
                (t / 6.0) as u64 % 11 == u64::from(id) % 11
            });
            // El jugador es el origen del radar; los demás oscilan a su alrededor.
            car.pose = Reliable(if id == PLAYER {
                Pose::default()
            } else {
                Pose {
                    x_m: 30.0 * (t * 0.4 + phase).sin(),
                    y_m: 12.0 * (t * 0.3 + 2.1 * phase).sin(),
                    yaw_rad: 0.0,
                }
            });
            previous_gap = gap;
            car
        })
        .collect();

    let wave = (t * 1.3).sin();
    Snapshot {
        epoch: 1,
        sequence: tick + 1,
        state: State {
            source_state: vantare_domain::SourceState::Live,
            capabilities: all_fresh(),
            driving_situation: vantare_domain::DrivingSituation::Unknown,
            session: Session {
                kind: Reliable(SessionKind::Race),
                remaining_s: Reliable((3600.0 - t).max(0.0)),
                track_name: Reliable("Circuit de Barcelona".into()),
                laps_remaining: Estimated(12),
                ..Session::default()
            },
            flags: Reliable(vec![Flag {
                kind: FlagKind::Green,
                scope: FlagScope::Session,
            }]),
            cars,
            player: Some(Player {
                car: CarId(PLAYER),
                telemetry: Telemetry {
                    throttle: Reliable((0.5 + 0.5 * wave).clamp(0.0, 1.0)),
                    brake: Reliable((-wave).clamp(0.0, 1.0)),
                    clutch: Reliable(0.0),
                    steering: vantare_domain::Quality::Unavailable,
                    gear: Reliable(1 + (t as i64 % 6) as i8),
                    speed_mps: Reliable(45.0 + 25.0 * wave),
                    engine_speed_rad_s: Reliable(700.0 + 200.0 * wave),
                },
                ..Player::default()
            }),
        },
        ..Snapshot::default()
    }
}

/// Canal con la secuencia sintética a 30 Hz; `VANTARE_FUENTE` elige cuál:
/// `realista` (por defecto), `estres` o `quieta`. El hilo termina cuando se
/// suelta el receptor.
pub fn local_feed() -> flume::Receiver<Arc<Snapshot>> {
    let scene: fn(u64) -> Snapshot = match std::env::var("VANTARE_FUENTE").as_deref() {
        Ok("estres") => synthetic,
        Ok("quieta") => quiet,
        _ => realistic,
    };
    let (sender, receiver) = flume::bounded(4);
    thread::spawn(move || {
        for tick in 0.. {
            if sender.send(Arc::new(scene(tick))).is_err() {
                break;
            }
            thread::sleep(Duration::from_millis(1000 / RATE_HZ));
        }
    });
    receiver
}

#[cfg(test)]
#[allow(clippy::float_cmp)] // Same exact fixture-value checks as UI.
mod tests {
    use super::*;
    use vantare_domain::{format::Preferences, pedals, radar, standings};

    #[test]
    fn incompatible_connection_degrades_once_even_before_the_first_photo() {
        let mut health = PipeHealth::default();
        let lost = health.incompatible().expect("estado sin datos");
        assert_eq!(lost.state.source_state, vantare_domain::SourceState::Lost);
        for _ in 0..10 {
            assert!(health.incompatible().is_none());
        }
        health.received(Arc::new(Snapshot::default()), Duration::ZERO);
        assert!(health.incompatible().is_some());
    }

    #[test]
    fn requested_feed_keeps_unchanged_values_alive_and_receives_source_staleness() {
        let name = format!("vantare-test-quiet-feed-{}", std::process::id());
        let mut publisher = crate::Publisher::new(&name, |_| true).expect("núcleo de prueba");
        let mut demand = Demand::default();
        for signal in [
            crate::Signal::Pedals,
            crate::Signal::Clutch,
            crate::Signal::Powertrain,
        ] {
            demand.request(signal, 5000);
        }
        let feed =
            pipe_feed_observed(&name, Some(DemandHandle::new(demand))).expect("único consumidor");
        let deadline = Instant::now() + Duration::from_secs(3);
        while publisher.demand_source().mask() == 0 {
            assert!(Instant::now() < deadline, "saludo pendiente");
            thread::yield_now();
        }
        let mut snapshot = synthetic(0);
        publisher
            .publish(Arc::new(snapshot.clone()))
            .expect("foto inicial");
        let fresh = feed
            .recv_timeout(Duration::from_secs(2))
            .expect("hidratación");
        assert_eq!(fresh.state.source_state, vantare_domain::SourceState::Live);
        let fresh_inputs = pedals::project(&fresh, Preferences::default());
        assert_eq!(fresh_inputs.status_text, None);
        // E/S real: el núcleo late pero no manda fotos. Se dice una vez, sin dar la
        // conexión por perdida, y la siguiente foto lo arregla.
        let stalled = feed
            .recv_timeout(Duration::from_secs(4))
            .expect("núcleo atascado");
        assert_eq!(
            stalled.state.source_state,
            vantare_domain::SourceState::Stale
        );
        assert!(matches!(
            feed.recv_timeout(Duration::from_secs(4)),
            Err(flume::RecvTimeoutError::Timeout)
        ));
        snapshot.sequence += 1;
        snapshot.origin.source_time = Some(Duration::from_secs(20));
        publisher
            .publish(Arc::new(snapshot.clone()))
            .expect("reloj vivo");
        let unchanged = feed
            .recv_timeout(Duration::from_secs(2))
            .expect("mismos valores");
        assert_eq!(
            unchanged.state.source_state,
            vantare_domain::SourceState::Live
        );
        assert_eq!(
            pedals::project(&unchanged, Preferences::default()),
            fresh_inputs
        );
        // Pausar y perder la fuente rehidratan lo pedido sin esperar 5 s.
        snapshot.sequence += 1;
        snapshot.state.source_state = vantare_domain::SourceState::Paused;
        publisher
            .publish(Arc::new(snapshot.clone()))
            .expect("pausa");
        let paused = feed
            .recv_timeout(Duration::from_secs(2))
            .expect("estado de pausa");
        assert_eq!(
            paused.state.source_state,
            vantare_domain::SourceState::Paused
        );
        assert_eq!(paused.state.player, unchanged.state.player);
        snapshot.sequence += 1;
        vantare_domain::degrade(&mut snapshot.state);
        snapshot.state.source_state = vantare_domain::SourceState::Stale;
        publisher
            .publish(Arc::new(snapshot))
            .expect("fuente parada");
        let stale = feed
            .recv_timeout(Duration::from_secs(2))
            .expect("estado de fuente");
        assert_eq!(stale.state.source_state, vantare_domain::SourceState::Stale);
        let stale_inputs = pedals::project(&stale, Preferences::default());
        assert_eq!(stale_inputs.status_text, Some("DATOS ANTIGUOS"));
        assert_eq!(stale_inputs.throttle, fresh_inputs.throttle);
    }

    #[test]
    fn pipe_silence_emits_one_lost_copy_without_changing_revision() {
        let mut health = PipeHealth::default();
        assert!(health.silence(Duration::from_secs(10)).is_none());
        let fresh = Arc::new(synthetic(30));
        health.received(Arc::clone(&fresh), Duration::from_secs(10));
        assert!(health.silence(Duration::from_millis(11_999)).is_none());
        let stalled = health
            .silence(Duration::from_secs(12))
            .expect("sin fotos dos segundos");
        assert_eq!(
            stalled.state.source_state,
            vantare_domain::SourceState::Stale
        );
        assert!(health.silence(Duration::from_millis(14_999)).is_none());
        let lost = health
            .silence(Duration::from_secs(15))
            .expect("foto perdida");
        assert_eq!(lost.state.source_state, vantare_domain::SourceState::Lost);
        assert_eq!((lost.epoch, lost.sequence), (fresh.epoch, fresh.sequence));
        assert_eq!(lost.origin, fresh.origin);
        assert!(matches!(
            lost.state.player.expect("jugador").telemetry.throttle,
            vantare_domain::Quality::Stale(_)
        ));
        assert!(health.silence(Duration::from_secs(20)).is_none());
        assert_eq!(fresh.state.source_state, vantare_domain::SourceState::Live);
        health.received(Arc::new(synthetic(31)), Duration::from_secs(21));
        assert!(health.silence(Duration::from_secs(22)).is_none());
        assert_eq!(
            health
                .silence(Duration::from_secs(26))
                .expect("otro silencio")
                .sequence,
            32
        );
    }

    #[test]
    fn slow_consumers_keep_the_newest_photos_and_can_stop_the_feed() {
        let (tx, rx) = flume::bounded(4);
        let oldest = rx.clone();
        for tick in 0..10 {
            send_latest(&tx, &oldest, Arc::new(synthetic(tick)));
        }
        assert_eq!(rx.len(), 4);
        let sequences: Vec<_> = rx.try_iter().map(|snapshot| snapshot.sequence).collect();
        assert_eq!(sequences, [7, 8, 9, 10]);
        assert_eq!(tx.receiver_count(), 2);
        drop(rx);
        assert_eq!(tx.receiver_count(), 1, "solo queda el receptor de desalojo");
    }

    #[test]
    fn heartbeats_without_new_photos_keep_the_pipe_alive() {
        let mut health = PipeHealth::default();
        health.received(Arc::new(fixed()), Duration::ZERO);
        for seconds in 1..=20 {
            health.heard(Duration::from_secs(seconds));
            // Conexión viva; que falten fotos se dice una sola vez.
            let said = health.silence(Duration::from_secs(seconds));
            assert_eq!(
                said.map(|s| s.state.source_state),
                (seconds == 2).then_some(SourceState::Stale)
            );
        }
        assert!(health.silence(Duration::from_secs(24)).is_none());
        assert!(health.silence(Duration::from_secs(25)).is_some());
    }

    #[test]
    fn a_silent_core_only_ages_a_running_session() {
        for state in [
            SourceState::Waiting,
            SourceState::Paused,
            SourceState::Stale,
            SourceState::Lost,
        ] {
            let mut photo = fixed();
            photo.state.source_state = state;
            let mut health = PipeHealth::default();
            health.received(Arc::new(photo), Duration::ZERO);
            assert!(
                health.silence(Duration::from_secs(4)).is_none(),
                "{state:?}"
            );
        }
    }

    /// Un tirón del equipo no es silencio del núcleo: tras diez segundos parados,
    /// la siguiente vuelta no da nada por viejo.
    #[test]
    fn a_hitch_of_the_computer_does_not_count_as_silence() {
        let subscriber =
            crate::Subscriber::connect("vantare-test-hitch", |_| true).expect("suscriptor");
        let demand = Demand::default();
        let mut watch = Watch::new(&subscriber);
        let photo = Photo::full(Arc::new(fixed()));
        assert!(watch.look(&subscriber, Some(photo), &demand).is_some());
        for _ in 0..3 {
            watch.looked -= Duration::from_secs(10);
            assert!(watch.look(&subscriber, None, &demand).is_none());
        }
        // Lo que sí cuenta: vueltas normales sin fotos.
        let mut said = 0;
        for _ in 0..12 {
            watch.looked -= Duration::from_millis(200);
            said += usize::from(watch.look(&subscriber, None, &demand).is_some());
        }
        assert_eq!(said, 1);
    }

    #[test]
    fn the_fixed_scene_matches_the_reference_description() {
        let vm = standings::project(&fixed(), Preferences::default());
        assert_eq!(vm.rows().len(), 44);
        assert_eq!(vm.rows()[8].driver, "PLAYER");
        assert!(vm.rows()[8].is_player);
        assert_eq!(
            (vm.session_label.as_str(), vm.clock.as_str()),
            ("PRÁCTICA", "58:12")
        );
        assert_eq!(vm.class_chip, "LMP");
        assert_eq!(
            vm.rows()[0].classification_gap,
            "—",
            "sin mejor vuelta no hay gap"
        );
    }

    #[test]
    fn the_synthetic_sequence_is_consistent_and_moves() {
        let (a, b) = (synthetic(0), synthetic(600));
        assert_eq!(a.state.cars.len(), CARS as usize);
        assert_eq!(b.sequence, 601);
        let mut orders: Vec<Vec<CarId>> = (0..20)
            .map(|second| {
                let snapshot = synthetic(second * RATE_HZ);
                standings::project(&snapshot, Preferences::default())
                    .rows()
                    .iter()
                    .map(|r| r.id)
                    .collect()
            })
            .collect();
        orders.dedup();
        assert!(orders.len() > 1, "los coches se reordenan");
        assert_ne!(
            radar::project(&b).cars,
            [] as [vantare_domain::radar::Car; 0]
        );
        assert_ne!(
            pedals::project(&a, Preferences::default()),
            pedals::project(&b, Preferences::default())
        );
    }
}
