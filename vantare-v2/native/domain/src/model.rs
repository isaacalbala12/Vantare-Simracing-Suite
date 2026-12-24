use std::mem;
use std::time::Duration;

use crate::{Capabilities, Capability, Flag, Quality};

/// Identidad de coche estable durante la sesión; la asigna el adaptador.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Hash)]
pub struct CarId(pub u32);

/// Identidad de piloto estable durante la sesión (un coche puede cambiar de piloto).
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Hash)]
pub struct DriverId(pub u32);

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Hash)]
pub struct ClassId(pub u32);

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Hash)]
pub struct SessionId(pub u64);

#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Driver {
    pub id: DriverId,
    pub name: String,
}

#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Class {
    pub id: ClassId,
    pub name: String,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub enum SessionKind {
    Practice,
    Qualifying,
    Race,
    /// Tipo que el modelo no conoce; conserva el valor original.
    Other(String),
}

impl SessionKind {
    /// Todo lo que no es carrera (warmup y tipos desconocidos incluidos) se
    /// mide por mejor vuelta, como en la app anterior (#1564).
    pub fn ranks_by_best_lap(&self) -> bool {
        !matches!(self, Self::Race)
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum SessionState {
    /// Antes de la salida (parrilla, formación).
    Preparing,
    Running,
    /// Detenida (bandera roja, neutralización).
    Interrupted,
    Finished,
}

#[derive(Clone, Debug, Default, PartialEq)]
pub struct Session {
    /// Cambia cuando el simulador empieza una sesión nueva.
    pub id: SessionId,
    pub kind: Quality<SessionKind>,
    pub state: Quality<SessionState>,
    pub elapsed_s: Quality<f64>,
    pub remaining_s: Quality<f64>,
    pub track_name: Quality<String>,
    /// Vueltas que quedan para el final. Normalmente `Estimated`.
    pub laps_remaining: Quality<u32>,
    /// Duración de la sesión en vueltas; `Unavailable` si es por tiempo.
    pub laps_total: Quality<u32>,
    pub track_length_m: Quality<f64>,
    pub timing: crate::SessionTiming,
    pub weather: Weather,
}

/// Clima de la sesión, en unidades SI. Cada señal puede faltar por separado.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Weather {
    pub air_temperature_k: Quality<f64>,
    pub track_temperature_k: Quality<f64>,
    pub wind_speed_mps: Quality<f64>,
    /// Dirección de procedencia: 0 = norte, π/2 = este, sentido horario.
    /// El adaptador normaliza a [0, 2π); no es el yaw del coche.
    pub wind_direction_rad: Quality<f64>,
    /// Intensidad de lluvia, fracción 0–1.
    pub rain: Quality<f64>,
    /// Humedad de la pista: 0 = seca, 1 = completamente mojada.
    pub track_wetness: Quality<f64>,
    /// Presión atmosférica en pascales.
    pub pressure_pa: Quality<f64>,
}

/// Distancia a otro coche: por tiempo, o por vueltas completas si es mayor.
#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Gap {
    Time { seconds: f64 },
    Laps { count: u32 },
}

/// Posición y orientación en el plano del suelo. Ejes derechos, en metros;
/// `yaw_rad` crece en sentido antihorario desde +x. El adaptador traduce el
/// sistema de coordenadas de su simulador a este.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Pose {
    pub x_m: f64,
    pub y_m: f64,
    pub yaw_rad: f64,
}

#[derive(Clone, Debug, Default, PartialEq)]
pub struct Car {
    pub id: CarId,
    /// Número de carrera tal como se muestra ("7", "07", "A3").
    pub number: String,
    /// Modelo del coche tal como lo nombra la fuente ("Ferrari 499P"); vacío si no lo publica.
    pub vehicle: String,
    pub driver: Driver,
    /// `None` si el simulador no informa de clases.
    pub class: Option<Class>,
    /// Posición global, desde 1.
    pub position: Quality<u32>,
    /// Posición dentro de su clase, desde 1.
    pub class_position: Quality<u32>,
    /// Vueltas completadas.
    pub laps: Quality<u32>,
    pub last_lap_s: Quality<f64>,
    pub best_lap_s: Quality<f64>,
    /// Predicción nativa de la duración de vuelta; nunca un tiempo medido.
    pub estimated_lap_s: Quality<f64>,
    /// Sectores de la última vuelta; tantos como tenga el circuito.
    pub last_sectors_s: Vec<Quality<f64>>,
    /// Distancia al líder de la clasificación general.
    pub gap_leader: Quality<Gap>,
    /// Distancia al coche de delante en la clasificación general.
    pub gap_ahead: Quality<Gap>,
    /// Distancia al líder de su clase.
    pub gap_class_leader: Quality<Gap>,
    /// Distancia al coche de delante en su clase.
    pub gap_class_ahead: Quality<Gap>,
    /// Gap temporal al jugador: positivo = rival delante en pista.
    pub relative_s: Quality<f64>,
    /// Vueltas de progreso respecto al jugador, truncadas hacia cero.
    pub relative_laps: Quality<i32>,
    /// Metros recorridos en la vuelta en curso.
    pub lap_distance_m: Quality<f64>,
    /// Tiempo transcurrido en la vuelta en curso.
    pub lap_elapsed_s: Quality<f64>,
    /// Sector en curso, desde 0.
    pub current_sector: Quality<u8>,
    pub in_pits: Quality<bool>,
    pub pose: Quality<Pose>,
    /// Velocidad nativa en el plano del mundo, m/s: [x, y], mismos ejes que `Pose`.
    /// No se deriva de posiciones ni de la velocidad escalar.
    pub velocity_mps: Quality<[f64; 2]>,
    /// Sanciones pendientes. `Reliable` es el contador nativo; `Estimated` puede
    /// ser un límite inferior si la fuente solo expone una sanción activa.
    /// La del jugador se consulta mediante `State::player_car`, sin duplicarla.
    pub pending_penalties: Quality<u32>,
    /// Posición de salida, desde 1. Las posiciones ganadas se derivan de ella.
    pub grid_position: Quality<u32>,
    /// Paradas en boxes completadas en la sesión.
    pub pit_stops: Quality<u32>,
    /// Compuesto de neumático montado.
    pub tyre_compound: Quality<TyreCompound>,
    /// Mejores sectores personales de la sesión; tantos como tenga el circuito.
    pub best_sectors_s: Vec<Quality<f64>>,
    /// Sectores ya completados de la vuelta en curso, en orden.
    pub current_sectors_s: Vec<Quality<f64>>,
    /// Nivel del piloto en el simulador (LMU: Bronce, Plata, Oro, Platino).
    pub driver_rating: Quality<DriverRating>,
    /// Safety Rating del piloto, 0–100.
    pub safety_rating: Quality<f64>,
    /// Cambio por vuelta del valor absoluto de `relative_s`: negativo = se
    /// acerca al jugador, positivo = se aleja. Normalmente `Estimated`.
    pub relative_trend_s_per_lap: Quality<f64>,
}

/// Nivel del piloto, de menor a mayor.
#[derive(Clone, Copy, Debug, PartialEq, Eq, PartialOrd, Ord)]
pub enum DriverRating {
    Bronze,
    Silver,
    Gold,
    Platinum,
}

/// Compuesto de neumático, normalizado entre simuladores.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum TyreCompound {
    Soft,
    Medium,
    Hard,
    Wet,
}

/// Telemetría del coche del jugador.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Telemetry {
    /// Fracción 0–1; 1 = pedal a fondo.
    pub throttle: Quality<f64>,
    pub brake: Quality<f64>,
    pub clutch: Quality<f64>,
    /// Volante normalizado -1..1: negativo = izquierda, positivo = derecha.
    pub steering: Quality<f64>,
    /// -1 marcha atrás, 0 punto muerto, 1.. marchas.
    pub gear: Quality<i8>,
    pub speed_mps: Quality<f64>,
    pub engine_speed_rad_s: Quality<f64>,
}

/// Combustible del coche del jugador, en litros.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Fuel {
    pub level_l: Quality<f64>,
    pub capacity_l: Quality<f64>,
    /// Consumo medio por vuelta. Lo deriva el núcleo.
    pub per_lap_l: Quality<f64>,
    /// Vueltas que da el combustible actual al consumo medio. Lo deriva el núcleo.
    pub laps_left: Quality<f64>,
    /// Últimas diez vueltas medidas (vuelta completada, litros), de antigua a
    /// reciente; plazas vacías al final. Tamaño fijo para conservar Player: Copy
    /// y no cambiar las proyecciones. El DTO publica solo las plazas ocupadas.
    /// Son medidas históricas: el silencio no cambia sus litros.
    pub history: [Option<(u32, f64)>; 10],
    /// Energía virtual restante, fracción 0–1 (Hypercar en LMU). #1497.
    pub energy: Quality<f64>,
    /// Energía virtual media por vuelta, fracción 0–1.
    pub energy_per_lap: Quality<f64>,
    /// Litros que gastará la vuelta en curso al ritmo actual (cae en FCY).
    pub lap_projection_l: Quality<f64>,
}

/// Parada en curso del jugador: repostaje y neumáticos. #1497.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct PitService {
    /// Litros que la parada va a cargar en total.
    pub refuel_target_l: Quality<f64>,
    /// Litros cargados hasta ahora en esta parada.
    pub refuel_added_l: Quality<f64>,
    /// Segundos que faltan para terminar el servicio.
    pub remaining_s: Quality<f64>,
    /// Neumáticos que se cambian (0–4).
    pub tyres: Quality<u8>,
}

/// Stint actual del jugador (desde la última salida de boxes). #1497.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Stint {
    pub laps: Quality<u32>,
    pub elapsed_s: Quality<f64>,
}

#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Damage {
    /// Integridad 0–1: 1 = intacto, 0 = totalmente dañado. Para mostrar daño,
    /// la proyección usa `1 - integridad`, nunca invierte el dato del modelo.
    pub aero: Quality<f64>,
    /// Misma convención de integridad que `aero`.
    pub body: Quality<f64>,
    /// Misma convención de integridad que `aero`.
    pub suspension: Quality<f64>,
    /// Goma restante 0–1: 1 = nuevo, 0 = totalmente gastado. Orden fijo:
    /// delantero izquierdo, delantero derecho, trasero izquierdo, trasero derecho.
    /// La proyección muestra desgaste como `1 - goma restante`.
    pub tyre_wear: [Quality<f64>; 4],
    /// Integridad de la suspensión de cada rueda (DI, DD, TI, TD): 1 = intacta.
    pub suspension_wheels: Quality<[f64; 4]>,
    /// Golpes de las ocho zonas, de 0 a 2: anillo desde el morro por la izquierda.
    pub zones: Quality<[u8; 8]>,
    /// Alguna pieza suelta (en LMU, el alerón trasero).
    pub part_detached: Quality<bool>,
    /// Ruedas sueltas (DI, DD, TI, TD).
    pub wheels_detached: Quality<[bool; 4]>,
    /// Segundos de reparación que estima el juego. 0 no quiere decir intacto.
    pub repair_s: Quality<f64>,
    /// Fichero del coche, sin extensión: identifica su dibujo.
    pub vehicle_file: Quality<VehicleFile>,
}

/// Nombre corto del fichero de un coche. De tamaño fijo para que `Player` siga
/// copiándose; solo letras, cifras, `_`, `-` y `.`, así nunca es una ruta.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
pub struct VehicleFile {
    largo: u8,
    bytes: [u8; 64],
}

impl VehicleFile {
    /// `None` si está vacío, no cabe o trae otra cosa que un nombre.
    pub fn new(nombre: &str) -> Option<Self> {
        let valido = (1..=64).contains(&nombre.len())
            && nombre
                .bytes()
                .all(|c| c.is_ascii_alphanumeric() || b"_-.".contains(&c));
        valido.then(|| {
            let mut bytes = [0; 64];
            bytes[..nombre.len()].copy_from_slice(nombre.as_bytes());
            Self {
                largo: u8::try_from(nombre.len()).unwrap_or(0),
                bytes,
            }
        })
    }

    pub fn as_str(&self) -> &str {
        std::str::from_utf8(&self.bytes[..usize::from(self.largo)]).unwrap_or_default()
    }
}

#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Player {
    pub car: CarId,
    pub telemetry: Telemetry,
    pub fuel: Fuel,
    pub damage: Damage,
    /// Diferencia con la mejor vuelta propia en este punto de la vuelta;
    /// negativo = más rápido. Nativo si el simulador lo da; si no, derivado.
    pub delta_best_s: Quality<f64>,
    /// Estado nativo del limitador. Falso es válido; ausencia no significa apagado.
    pub pit_limiter_active: Quality<bool>,
    /// Detenido en la parada según la fuente; no acredita reparación ni servicio cumplido.
    pub pit_stop_stopped: Quality<bool>,
    /// Tiempo que se pierde en una parada (entrada, servicio típico y salida),
    /// en segundos. Normalmente `Estimated`.
    pub pit_loss_s: Quality<f64>,
    pub pit_service: PitService,
    pub stint: Stint,
    /// Diferencia con la vuelta óptima (suma de los mejores sectores propios)
    /// en este punto de la vuelta; negativo = más rápido. #1497.
    pub delta_optimal_s: Quality<f64>,
    /// Diferencia con la mejor vuelta del líder de la clase. #1497.
    pub delta_leader_s: Quality<f64>,
    /// La vuelta en curso no cuenta (límites de pista). #1497.
    pub lap_invalid: Quality<bool>,
    /// Solo llega si alguien pide su señal y lo calcula el núcleo.
    pub live_strategy: Quality<crate::live_strategy::LiveStrategy>,
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub enum SourceKind {
    #[default]
    Live,
    Replay,
}

/// Qué simulador produce los datos. Solo identifica (diagnóstico, cabecera de
/// grabación): nada del núcleo, las proyecciones ni los widgets ramifica por él.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Source {
    /// Nombre corto y estable, uno de [`SIMULATORS`] al cruzar un cable.
    pub simulator: &'static str,
    pub kind: SourceKind,
}

/// Simuladores conocidos. Añadir uno es añadir su nombre aquí y su adaptador.
const SIMULATORS: &[&str] = &["lmu", "acc", UNKNOWN_SIMULATOR];

/// Nombre de cualquier simulador que no esté en [`SIMULATORS`].
pub const UNKNOWN_SIMULATOR: &str = "unknown";

impl Default for Source {
    fn default() -> Self {
        Self {
            simulator: UNKNOWN_SIMULATOR,
            kind: SourceKind::default(),
        }
    }
}

impl Source {
    /// El nombre de [`SIMULATORS`] que corresponde a `name`, o `"unknown"`. Es
    /// lo que hace un decodificador con un nombre recibido de fuera: la memoria
    /// no depende de lo que diga el par.
    pub fn known_simulator(name: &str) -> &'static str {
        SIMULATORS
            .iter()
            .find(|known| **known == name)
            .copied()
            .unwrap_or(UNKNOWN_SIMULATOR)
    }
}

/// De dónde y cuándo viene un instante.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Origin {
    pub source: Source,
    /// Instante de la muestra en el reloj del simulador, si lo expone. Solo
    /// sirve para restar entre muestras: no es comparable con `received_at`.
    pub source_time: Option<Duration>,
    /// Instante de recepción en el reloj monotónico del núcleo.
    pub received_at: Duration,
}

/// Estado del enlace. Paused conserva la última foto viva; Lost solo lo marca
/// el consumidor cuando el pipe deja de entregar fotos (sin renumerarlas).
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub enum SourceState {
    #[default]
    Waiting,
    Live,
    Paused,
    Stale,
    Lost,
}

/// Situación de conducción confirmada por el núcleo. Unknown nunca oculta.
/// `SourceKind::Replay` identifica una grabación, no el modo replay del juego.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub enum DrivingSituation {
    #[default]
    Unknown,
    OnTrack,
    /// Señal explícita de garaje/stall; una parada o cola en pits no basta.
    Garage,
    Paused,
    Replay,
}

impl DrivingSituation {
    pub fn off_track(self) -> bool {
        matches!(self, Self::Garage | Self::Paused | Self::Replay)
    }
}

/// Contenido neutral de un instante. Lo produce el adaptador (en una
/// `Observation`) y lo publica el núcleo tras fusionarlo y derivar (en un
/// `Snapshot`); añadir una señal es añadir un campo aquí y en ningún otro sitio.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct State {
    pub source_state: SourceState,
    pub driving_situation: DrivingSituation,
    pub capabilities: Capabilities,
    pub session: Session,
    /// Banderas activas en cualquier ámbito.
    pub flags: Quality<Vec<Flag>>,
    pub cars: Vec<Car>,
    pub player: Option<Player>,
}

impl State {
    pub fn player_car(&self) -> Option<&Car> {
        let player = self.player.as_ref()?;
        self.cars.iter().find(|car| car.id == player.car)
    }
}

/// Estado publicado por el núcleo. Inmutable por convención: se comparte como
/// `Arc<Snapshot>` y nadie lo modifica; el siguiente es otro valor. `sequence`
/// crece dentro de una `epoch`; una época nueva significa que el productor se
/// reinició y los consumidores deben reconstruir su estado.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Snapshot {
    pub epoch: u64,
    pub sequence: u64,
    pub origin: Origin,
    pub state: State,
}

/// Lo actual pasa a obsoleto: los valores siguen ahí, ya no son "actuales".
///
/// Desestructura cada tipo sin `..`: una señal nueva en `domain` no compila
/// hasta que se decide aquí cómo se vuelve obsoleta.
pub fn degrade(state: &mut State) {
    let State {
        source_state: _,
        driving_situation,
        capabilities,
        session,
        flags,
        cars,
        player,
    } = state;
    *driving_situation = DrivingSituation::Unknown;
    let Capabilities {
        session_clock,
        positions,
        lap_times,
        gaps,
        pit_status,
        flags: flags_capability,
        spatial,
        driver_inputs,
        powertrain,
        fuel,
        delta,
        sectors,
        lap_progress,
        weather,
        damage,
    } = capabilities;
    for capability in [
        session_clock,
        positions,
        lap_times,
        gaps,
        pit_status,
        flags_capability,
        spatial,
        driver_inputs,
        powertrain,
        fuel,
        delta,
        sectors,
        lap_progress,
        weather,
        damage,
    ] {
        if *capability == Capability::Fresh {
            *capability = Capability::WithData;
        }
    }
    let Session {
        id: _,
        kind,
        state,
        elapsed_s,
        remaining_s,
        track_name,
        laps_remaining,
        laps_total,
        track_length_m,
        timing,
        weather,
    } = session;
    make_stale(kind);
    make_stale(state);
    make_stale(elapsed_s);
    make_stale(remaining_s);
    make_stale(track_name);
    make_stale(laps_remaining);
    make_stale(laps_total);
    make_stale(track_length_m);
    let crate::SessionTiming {
        started_at_s,
        finished_at_s,
        scheduled_end_s,
        start_phase,
        distance_to_start_line_m,
        next_kind,
        next_starts_at_s,
    } = timing;
    make_stale(started_at_s);
    make_stale(finished_at_s);
    make_stale(scheduled_end_s);
    make_stale(start_phase);
    make_stale(distance_to_start_line_m);
    make_stale(next_kind);
    make_stale(next_starts_at_s);
    degrade_weather(weather);
    make_stale(flags);
    cars.iter_mut().for_each(degrade_car);
    if let Some(player) = player {
        degrade_player(player);
    }
}

fn degrade_car(car: &mut Car) {
    let Car {
        id: _,
        number: _,
        vehicle: _,
        driver: _,
        class: _,
        position,
        class_position,
        laps,
        last_lap_s,
        best_lap_s,
        estimated_lap_s,
        last_sectors_s,
        gap_leader,
        gap_ahead,
        gap_class_leader,
        gap_class_ahead,
        relative_s,
        relative_laps,
        lap_distance_m,
        lap_elapsed_s,
        current_sector,
        in_pits,
        pose,
        velocity_mps,
        pending_penalties,
        grid_position,
        pit_stops,
        tyre_compound,
        best_sectors_s,
        current_sectors_s,
        driver_rating,
        safety_rating,
        relative_trend_s_per_lap,
    } = car;
    make_stale(position);
    make_stale(class_position);
    make_stale(laps);
    make_stale(last_lap_s);
    make_stale(best_lap_s);
    make_stale(estimated_lap_s);
    last_sectors_s.iter_mut().for_each(make_stale);
    make_stale(gap_leader);
    make_stale(gap_ahead);
    make_stale(gap_class_leader);
    make_stale(gap_class_ahead);
    make_stale(relative_s);
    make_stale(relative_laps);
    make_stale(lap_distance_m);
    make_stale(lap_elapsed_s);
    make_stale(current_sector);
    make_stale(in_pits);
    make_stale(pose);
    make_stale(velocity_mps);
    make_stale(pending_penalties);
    make_stale(grid_position);
    make_stale(pit_stops);
    make_stale(tyre_compound);
    best_sectors_s.iter_mut().for_each(make_stale);
    current_sectors_s.iter_mut().for_each(make_stale);
    make_stale(driver_rating);
    make_stale(safety_rating);
    make_stale(relative_trend_s_per_lap);
}

fn degrade_player(player: &mut Player) {
    let Player {
        car: _,
        telemetry,
        fuel,
        damage,
        delta_best_s,
        pit_limiter_active,
        pit_stop_stopped,
        pit_loss_s,
        pit_service,
        stint,
        delta_optimal_s,
        delta_leader_s,
        lap_invalid,
        live_strategy,
    } = player;
    make_stale(live_strategy);
    make_stale(delta_optimal_s);
    make_stale(delta_leader_s);
    make_stale(lap_invalid);
    let Telemetry {
        throttle,
        brake,
        clutch,
        steering,
        gear,
        speed_mps,
        engine_speed_rad_s,
    } = telemetry;
    make_stale(throttle);
    make_stale(brake);
    make_stale(clutch);
    make_stale(steering);
    make_stale(gear);
    make_stale(speed_mps);
    make_stale(engine_speed_rad_s);
    let Fuel {
        level_l,
        capacity_l,
        per_lap_l,
        laps_left,
        history: _,
        energy,
        energy_per_lap,
        lap_projection_l,
    } = fuel;
    make_stale(energy);
    make_stale(energy_per_lap);
    make_stale(lap_projection_l);
    let PitService {
        refuel_target_l,
        refuel_added_l,
        remaining_s,
        tyres,
    } = pit_service;
    make_stale(refuel_target_l);
    make_stale(refuel_added_l);
    make_stale(remaining_s);
    make_stale(tyres);
    let Stint { laps, elapsed_s } = stint;
    make_stale(laps);
    make_stale(elapsed_s);
    make_stale(level_l);
    make_stale(capacity_l);
    make_stale(per_lap_l);
    make_stale(laps_left);
    make_stale(delta_best_s);
    make_stale(pit_limiter_active);
    make_stale(pit_stop_stopped);
    make_stale(pit_loss_s);
    let Damage {
        aero,
        body,
        suspension,
        tyre_wear,
        suspension_wheels,
        zones,
        part_detached,
        wheels_detached,
        repair_s,
        vehicle_file,
    } = damage;
    make_stale(suspension_wheels);
    make_stale(zones);
    make_stale(part_detached);
    make_stale(wheels_detached);
    make_stale(repair_s);
    make_stale(vehicle_file);
    make_stale(aero);
    make_stale(body);
    make_stale(suspension);
    tyre_wear.iter_mut().for_each(make_stale);
}

fn degrade_weather(weather: &mut Weather) {
    let Weather {
        air_temperature_k,
        track_temperature_k,
        wind_speed_mps,
        wind_direction_rad,
        rain,
        track_wetness,
        pressure_pa,
    } = weather;
    make_stale(air_temperature_k);
    make_stale(track_temperature_k);
    make_stale(wind_speed_mps);
    make_stale(wind_direction_rad);
    make_stale(rain);
    make_stale(track_wetness);
    make_stale(pressure_pa);
}

fn make_stale<T>(quality: &mut Quality<T>) {
    *quality = match mem::take(quality) {
        Quality::Reliable(value) | Quality::Estimated(value) => Quality::Stale(value),
        other => other,
    };
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_simulator_name_from_outside_maps_into_the_fixed_table() {
        assert_eq!(Source::known_simulator("lmu"), "lmu");
        assert_eq!(Source::known_simulator("ac"), UNKNOWN_SIMULATOR);
        assert_eq!(Source::known_simulator(""), UNKNOWN_SIMULATOR);
        assert!(SIMULATORS.contains(&UNKNOWN_SIMULATOR));
    }
}
