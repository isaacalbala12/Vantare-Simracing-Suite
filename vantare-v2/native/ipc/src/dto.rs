//! DTO v11: relojes y fases para avisos #1638. v10: situación de conducción de #1562; señales v9: vehículo, parrilla, paradas, compuesto, sectores, rating, tendencia,
//! energía, servicio de boxes, stint y deltas de #1497. El cable exige v11.
//! DTO explícito del `Snapshot`: es el formato del cable, no los tipos de
//! `domain` (que no son ABI). Añadir una señal al modelo exige añadirla aquí a
//! propósito. En fotos completas o señales declaradas entregadas, un campo de
//! calidad que falta es error; la foto parcial omite únicamente lo no entregado.

use std::time::Duration;

use serde::{Deserialize, Serialize};
use vantare_domain as d;

use crate::Error;

/// Versión del DTO. Se sube al cambiar el esquema de forma incompatible.
pub const VERSION: u32 = 11;

#[derive(Clone, Debug, Serialize, Deserialize)]
pub(crate) struct SnapshotDto {
    pub version: u32,
    pub epoch: u64,
    pub sequence: u64,
    origin: OriginDto,
    state: StateDto,
}

/// Frontera de hidratación compartida por emisor y receptor. La situación
/// también invalida la caché, aunque la fuente continúe en Live.
#[derive(Debug, PartialEq, Eq)]
pub(crate) struct Boundary {
    epoch: u64,
    session: u64,
    source_state: SourceStateDto,
    driving_situation: DrivingSituationDto,
    player: Option<u32>,
    cars: Vec<u32>,
}

impl Boundary {
    pub(crate) fn of(snapshot: &d::Snapshot) -> Self {
        let mut cars: Vec<_> = snapshot.state.cars.iter().map(|car| car.id.0).collect();
        cars.sort_unstable();
        Self {
            epoch: snapshot.epoch,
            session: snapshot.state.session.id.0,
            source_state: source_state(snapshot.state.source_state),
            driving_situation: snapshot.state.driving_situation.into(),
            player: snapshot.state.player.as_ref().map(|player| player.car.0),
            cars,
        }
    }

    fn received(dto: &SnapshotDto, delivered: &crate::Demand) -> Self {
        let mut cars = if delivered.car_data() {
            dto.state.cars.iter().map(|car| car.id).collect()
        } else {
            Vec::new()
        };
        cars.sort_unstable();
        Self {
            epoch: dto.epoch,
            session: dto.state.session.id,
            source_state: dto.state.source_state.clone(),
            driving_situation: dto.state.driving_situation,
            player: delivered
                .player_data()
                .then(|| dto.state.player.as_ref().map(|player| player.car))
                .flatten(),
            cars,
        }
    }
}

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
enum QualityDto<T> {
    #[default]
    NotRequested,
    Reliable(T),
    Estimated(T),
    Stale(T),
    Unavailable,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
struct OriginDto {
    simulator: String,
    kind: SourceKindDto,
    source_time: Option<Duration>,
    received_at: Duration,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
enum SourceKindDto {
    Live,
    Replay,
}

#[derive(Clone, Copy, Debug, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
enum CapabilityDto {
    Unsupported,
    Supported,
    WithData,
    Fresh,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
struct CapabilitiesDto {
    session_clock: CapabilityDto,
    positions: CapabilityDto,
    lap_times: CapabilityDto,
    gaps: CapabilityDto,
    pit_status: CapabilityDto,
    flags: CapabilityDto,
    spatial: CapabilityDto,
    driver_inputs: CapabilityDto,
    powertrain: CapabilityDto,
    fuel: CapabilityDto,
    delta: CapabilityDto,
    sectors: CapabilityDto,
    lap_progress: CapabilityDto,
    weather: CapabilityDto,
    damage: CapabilityDto,
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
enum SourceStateDto {
    Waiting,
    Live,
    Paused,
    Stale,
    Lost,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
struct StateDto {
    source_state: SourceStateDto,
    #[serde(default)]
    driving_situation: DrivingSituationDto,
    capabilities: CapabilitiesDto,
    session: SessionDto,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    flags: QualityDto<Vec<FlagDto>>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    cars: Vec<CarDto>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    player: Option<PlayerDto>,
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
enum DrivingSituationDto {
    #[default]
    Unknown,
    OnTrack,
    Garage,
    Paused,
    Replay,
}

impl From<d::DrivingSituation> for DrivingSituationDto {
    fn from(value: d::DrivingSituation) -> Self {
        match value {
            d::DrivingSituation::Unknown => Self::Unknown,
            d::DrivingSituation::OnTrack => Self::OnTrack,
            d::DrivingSituation::Garage => Self::Garage,
            d::DrivingSituation::Paused => Self::Paused,
            d::DrivingSituation::Replay => Self::Replay,
        }
    }
}

impl From<DrivingSituationDto> for d::DrivingSituation {
    fn from(value: DrivingSituationDto) -> Self {
        match value {
            DrivingSituationDto::Unknown => Self::Unknown,
            DrivingSituationDto::OnTrack => Self::OnTrack,
            DrivingSituationDto::Garage => Self::Garage,
            DrivingSituationDto::Paused => Self::Paused,
            DrivingSituationDto::Replay => Self::Replay,
        }
    }
}

#[derive(Clone, Debug, Serialize, Deserialize)]
struct SessionDto {
    id: u64,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    kind: QualityDto<SessionKindDto>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    state: QualityDto<SessionStateDto>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    elapsed_s: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    remaining_s: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    track_name: QualityDto<String>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    laps_remaining: QualityDto<u32>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    laps_total: QualityDto<u32>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    track_length_m: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    started_at_s: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    finished_at_s: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    scheduled_end_s: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    start_phase: QualityDto<StartPhaseDto>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    distance_to_start_line_m: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    next_kind: QualityDto<SessionKindDto>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    next_starts_at_s: QualityDto<f64>,

    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    weather_air_temperature_k: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    weather_track_temperature_k: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    weather_wind_speed_mps: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    weather_wind_direction_rad: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    weather_rain: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    weather_track_wetness: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    weather_pressure_pa: QualityDto<f64>,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
enum SessionKindDto {
    Practice,
    Qualifying,
    Race,
    Other(String),
}

#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
enum SessionStateDto {
    Preparing,
    Running,
    Interrupted,
    Finished,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
struct FlagDto {
    kind: FlagKindDto,
    scope: FlagScopeDto,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
enum FlagKindDto {
    Green,
    Yellow,
    Blue,
    Red,
    White,
    Black,
    Checkered,
    Other(String),
}

#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
enum FlagScopeDto {
    Session,
    Sector(u8),
    Car(u32),
}

#[derive(Clone, Debug, Serialize, Deserialize)]
struct CarDto {
    id: u32,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    number: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    vehicle: String,
    #[serde(default, skip_serializing_if = "zero")]
    driver_id: u32,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    driver_name: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    class: Option<(u32, String)>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    position: QualityDto<u32>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    class_position: QualityDto<u32>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    laps: QualityDto<u32>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    last_lap_s: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    best_lap_s: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    estimated_lap_s: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    last_sectors_s: Vec<QualityDto<f64>>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    gap_leader: QualityDto<GapDto>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    gap_ahead: QualityDto<GapDto>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    gap_class_leader: QualityDto<GapDto>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    gap_class_ahead: QualityDto<GapDto>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    relative_s: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    relative_laps: QualityDto<i32>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    lap_distance_m: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    lap_elapsed_s: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    current_sector: QualityDto<u8>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    in_pits: QualityDto<bool>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    pose: QualityDto<PoseDto>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    velocity_mps: QualityDto<[f64; 2]>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    pending_penalties: QualityDto<u32>,
    // Señales de #1497, ausentes en fotos anteriores: si faltan valen
    // Unavailable y no se escriben mientras no haya dato (las fotos existentes
    // conservan sus bytes).
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    grid_position: QualityDto<u32>,
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    pit_stops: QualityDto<u32>,
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    tyre_compound: QualityDto<TyreCompoundDto>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    best_sectors_s: Vec<QualityDto<f64>>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    current_sectors_s: Vec<QualityDto<f64>>,
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    driver_rating: QualityDto<DriverRatingDto>,
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    safety_rating: QualityDto<f64>,
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    relative_trend_s_per_lap: QualityDto<f64>,
}

#[derive(Clone, Copy, Debug, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
enum DriverRatingDto {
    Bronze,
    Silver,
    Gold,
    Platinum,
}

#[derive(Clone, Copy, Debug, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
enum TyreCompoundDto {
    Soft,
    Medium,
    Hard,
    Wet,
}

#[derive(Clone, Copy, Debug, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
enum GapDto {
    Time { seconds: f64 },
    Laps { count: u32 },
}

#[derive(Clone, Debug, Serialize, Deserialize)]
struct PoseDto {
    x_m: f64,
    y_m: f64,
    yaw_rad: f64,
}

// Un nombre que esta versión no conoce se lee como el neutro: un motivo o un aviso
// nuevos no dejan sin fotos a un overlay de hoy.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
enum VerdictDto {
    Finish,
    Stop,
    #[default]
    #[serde(other)]
    None,
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
enum StrategyReasonDto {
    Fuel,
    Energy,
    NoWindow,
    FuelOnly,
    FewLaps,
    Neutral,
    Rain,
    Confirming,
    Leader,
    Pits,
    #[default]
    #[serde(other)]
    Other,
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
enum ConfidenceDto {
    Probable,
    Sure,
    #[default]
    #[serde(other)]
    Indicative,
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
enum AlertDto {
    Finish,
    Short,
    Soon,
    Now,
    #[default]
    #[serde(other)]
    None,
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
struct LiveStrategyDto {
    verdict: VerdictDto,
    held: bool,
    reason: StrategyReasonDto,
    confidence: ConfidenceDto,
    alert: AlertDto,
    age_s: f64,
    margin_laps: f64,
    race_laps: u32,
    first_stop_lap: u32,
    last_stop_lap: u32,
    stops: u32,
    fuel_add_l: f64,
    energy_add: f64,
    saving_per_lap: f64,
}

/// Pares de variantes en los dos sentidos.
macro_rules! same_variants {
    ($($dto:ident = $domain:ident { $($variant:ident),+ })+) => {
        $(impl From<$dto> for d::live_strategy::$domain {
            fn from(value: $dto) -> Self {
                match value { $($dto::$variant => Self::$variant),+ }
            }
        }
        impl From<d::live_strategy::$domain> for $dto {
            fn from(value: d::live_strategy::$domain) -> Self {
                match value { $(d::live_strategy::$domain::$variant => Self::$variant),+ }
            }
        })+
    };
}
same_variants! {
    VerdictDto = Verdict { Finish, Stop, None }
    StrategyReasonDto = Reason { Fuel, Energy, NoWindow, FuelOnly, FewLaps, Neutral, Rain, Confirming, Leader, Pits, Other }
    ConfidenceDto = Confidence { Probable, Sure, Indicative }
    AlertDto = Alert { Finish, Short, Soon, Now, None }
}

macro_rules! same_fields {
    ($($from:ty => $to:ty),+) => {
        $(impl From<$from> for $to {
            fn from(s: $from) -> Self {
                Self {
                    verdict: s.verdict.into(),
                    held: s.held,
                    reason: s.reason.into(),
                    confidence: s.confidence.into(),
                    alert: s.alert.into(),
                    age_s: s.age_s,
                    margin_laps: s.margin_laps,
                    race_laps: s.race_laps,
                    first_stop_lap: s.first_stop_lap,
                    last_stop_lap: s.last_stop_lap,
                    stops: s.stops,
                    fuel_add_l: s.fuel_add_l,
                    energy_add: s.energy_add,
                    saving_per_lap: s.saving_per_lap,
                }
            }
        })+
    };
}
same_fields!(
    LiveStrategyDto => d::live_strategy::LiveStrategy,
    d::live_strategy::LiveStrategy => LiveStrategyDto
);

#[derive(Clone, Debug, Serialize, Deserialize)]
struct PlayerDto {
    car: u32,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    throttle: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    brake: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    clutch: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    steering: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    gear: QualityDto<i8>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    speed_mps: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    engine_speed_rad_s: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    fuel_level_l: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    fuel_capacity_l: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    fuel_per_lap_l: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    fuel_laps_left: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    fuel_history: Vec<(u32, f64)>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    delta_best_s: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    pit_limiter_active: QualityDto<bool>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    pit_stop_stopped: QualityDto<bool>,
    // #1497: opcional, como las señales nuevas de los coches.
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    pit_loss_s: QualityDto<f64>,
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    fuel_energy: QualityDto<f64>,
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    fuel_energy_per_lap: QualityDto<f64>,
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    fuel_lap_projection_l: QualityDto<f64>,
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    pit_refuel_target_l: QualityDto<f64>,
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    pit_refuel_added_l: QualityDto<f64>,
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    pit_service_remaining_s: QualityDto<f64>,
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    pit_tyres: QualityDto<u8>,
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    stint_laps: QualityDto<u32>,
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    stint_elapsed_s: QualityDto<f64>,
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    delta_optimal_s: QualityDto<f64>,
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    delta_leader_s: QualityDto<f64>,
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    lap_invalid: QualityDto<bool>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    damage_aero: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    damage_body: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "QualityDto::not_requested")]
    damage_suspension: QualityDto<f64>,
    #[serde(default, skip_serializing_if = "unrequested_tyres")]
    damage_tyre_wear: [QualityDto<f64>; 4],
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    damage_suspension_wheels: QualityDto<[f64; 4]>,
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    damage_zones: QualityDto<[u8; 8]>,
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    damage_part_detached: QualityDto<bool>,
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    damage_wheels_detached: QualityDto<[bool; 4]>,
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    damage_repair_s: QualityDto<f64>,
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    damage_vehicle_file: QualityDto<String>,
    #[serde(
        default = "QualityDto::unavailable",
        skip_serializing_if = "QualityDto::absent"
    )]
    live_strategy: QualityDto<LiveStrategyDto>,
}

// --- dominio → DTO ---------------------------------------------------------

fn q<T, U>(quality: &d::Quality<T>, f: impl FnOnce(&T) -> U) -> QualityDto<U> {
    match quality {
        d::Quality::Reliable(v) => QualityDto::Reliable(f(v)),
        d::Quality::Estimated(v) => QualityDto::Estimated(f(v)),
        d::Quality::Stale(v) => QualityDto::Stale(f(v)),
        d::Quality::Unavailable => QualityDto::Unavailable,
    }
}

fn copied<T: Copy>(v: &T) -> T {
    *v
}

fn cap(c: d::Capability) -> CapabilityDto {
    match c {
        d::Capability::Unsupported => CapabilityDto::Unsupported,
        d::Capability::Supported => CapabilityDto::Supported,
        d::Capability::WithData => CapabilityDto::WithData,
        d::Capability::Fresh => CapabilityDto::Fresh,
    }
}

fn gap(g: &d::Gap) -> GapDto {
    match *g {
        d::Gap::Time { seconds } => GapDto::Time { seconds },
        d::Gap::Laps { count } => GapDto::Laps { count },
    }
}

fn flag(f: &d::Flag) -> FlagDto {
    let kind = match &f.kind {
        d::FlagKind::Green => FlagKindDto::Green,
        d::FlagKind::Yellow => FlagKindDto::Yellow,
        d::FlagKind::Blue => FlagKindDto::Blue,
        d::FlagKind::Red => FlagKindDto::Red,
        d::FlagKind::White => FlagKindDto::White,
        d::FlagKind::Black => FlagKindDto::Black,
        d::FlagKind::Checkered => FlagKindDto::Checkered,
        d::FlagKind::Other(name) => FlagKindDto::Other(name.clone()),
    };
    let scope = match f.scope {
        d::FlagScope::Session => FlagScopeDto::Session,
        d::FlagScope::Sector(i) => FlagScopeDto::Sector(i),
        d::FlagScope::Car(id) => FlagScopeDto::Car(id.0),
    };
    FlagDto { kind, scope }
}

#[derive(Clone, Copy, Debug, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
enum StartPhaseDto {
    Grid,
    Formation,
    Countdown,
    Racing,
}
fn start_phase(p: d::StartPhase) -> StartPhaseDto {
    match p {
        d::StartPhase::Grid => StartPhaseDto::Grid,
        d::StartPhase::Formation => StartPhaseDto::Formation,
        d::StartPhase::Countdown => StartPhaseDto::Countdown,
        d::StartPhase::Racing => StartPhaseDto::Racing,
    }
}
fn ustart_phase(p: StartPhaseDto) -> d::StartPhase {
    match p {
        StartPhaseDto::Grid => d::StartPhase::Grid,
        StartPhaseDto::Formation => d::StartPhase::Formation,
        StartPhaseDto::Countdown => d::StartPhase::Countdown,
        StartPhaseDto::Racing => d::StartPhase::Racing,
    }
}
fn session_kind(k: &d::SessionKind) -> SessionKindDto {
    match k {
        d::SessionKind::Practice => SessionKindDto::Practice,
        d::SessionKind::Qualifying => SessionKindDto::Qualifying,
        d::SessionKind::Race => SessionKindDto::Race,
        d::SessionKind::Other(n) => SessionKindDto::Other(n.clone()),
    }
}
fn usession_kind(k: SessionKindDto) -> d::SessionKind {
    match k {
        SessionKindDto::Practice => d::SessionKind::Practice,
        SessionKindDto::Qualifying => d::SessionKind::Qualifying,
        SessionKindDto::Race => d::SessionKind::Race,
        SessionKindDto::Other(n) => d::SessionKind::Other(n),
    }
}

// Único reparto señal→campos. Genera codificación selectiva, restauración
// y presencia de coches/jugador; las identidades del sobre siempre viajan.
macro_rules! signal_fields {
    ($apply:ident) => {
        $apply! { state, state_selected, restore_state, StateDto, d::State, s, delivered,
            {
                source_state: source_state(s.source_state),
                driving_situation: s.driving_situation.into(),
                capabilities: capabilities(&s.capabilities),
                session: session_selected(&s.session, delivered),
                cars: if delivered.car_data() {
                    s.cars.iter().map(|car| car_selected(car, delivered)).collect()
                } else {
                    Vec::new()
                },
                player: if delivered.player_data() {
                    s.player.as_ref().map(|p| player_selected(p, delivered))
                } else {
                    None
                },
            }, {
                Flags => {
                    flags: q(&s.flags, |fs| fs.iter().map(flag).collect()),
                },
            }
        }
        $apply! { session, session_selected, restore_session, SessionDto, d::Session, s, delivered,
            {
                id: s.id.0,
            }, {
                SessionInfo => {
                    kind: q(&s.kind, |k| match k {
                        d::SessionKind::Practice => SessionKindDto::Practice,
                        d::SessionKind::Qualifying => SessionKindDto::Qualifying,
                        d::SessionKind::Race => SessionKindDto::Race,
                        d::SessionKind::Other(name) => SessionKindDto::Other(name.clone()),
                    }),
                    state: q(&s.state, |st| match st {
                        d::SessionState::Preparing => SessionStateDto::Preparing,
                        d::SessionState::Running => SessionStateDto::Running,
                        d::SessionState::Interrupted => SessionStateDto::Interrupted,
                        d::SessionState::Finished => SessionStateDto::Finished,
                    }),
                    laps_total: q(&s.laps_total, copied),
                    started_at_s: q(&s.timing.started_at_s, copied),
                    finished_at_s: q(&s.timing.finished_at_s, copied),
                    scheduled_end_s: q(&s.timing.scheduled_end_s, copied),
                    start_phase: q(&s.timing.start_phase, |p| start_phase(*p)),
                    distance_to_start_line_m: q(&s.timing.distance_to_start_line_m, copied),
                    next_kind: q(&s.timing.next_kind, session_kind),
                    next_starts_at_s: q(&s.timing.next_starts_at_s, copied),
                },
                SessionClock => {
                    elapsed_s: q(&s.elapsed_s, copied),
                    remaining_s: q(&s.remaining_s, copied),
                },
                TrackName => {
                    track_name: q(&s.track_name, String::clone),
                },
                TrackLength => {
                    track_length_m: q(&s.track_length_m, copied),
                },
                LapsRemaining => {
                    laps_remaining: q(&s.laps_remaining, copied),
                },
                Weather => {
                    weather_air_temperature_k: q(&s.weather.air_temperature_k, copied),
                    weather_track_temperature_k: q(&s.weather.track_temperature_k, copied),
                    weather_wind_speed_mps: q(&s.weather.wind_speed_mps, copied),
                    weather_wind_direction_rad: q(&s.weather.wind_direction_rad, copied),
                    weather_rain: q(&s.weather.rain, copied),
                    weather_track_wetness: q(&s.weather.track_wetness, copied),
                    weather_pressure_pa: q(&s.weather.pressure_pa, copied),
                },
            }
        }
        $apply! { car, car_selected, restore_car, CarDto, d::Car, c, delivered,
            {
                id: c.id.0,
            }, {
                Cars => {
                    number: c.number.clone(),
                    vehicle: c.vehicle.clone(),
                    driver_id: c.driver.id.0,
                    driver_name: c.driver.name.clone(),
                    class: c.class.as_ref().map(|k| (k.id.0, k.name.clone())),
                    driver_rating: q(&c.driver_rating, |r| match r {
                        d::DriverRating::Bronze => DriverRatingDto::Bronze,
                        d::DriverRating::Silver => DriverRatingDto::Silver,
                        d::DriverRating::Gold => DriverRatingDto::Gold,
                        d::DriverRating::Platinum => DriverRatingDto::Platinum,
                    }),
                    safety_rating: q(&c.safety_rating, copied),
                },
                Positions => {
                    position: q(&c.position, copied),
                    class_position: q(&c.class_position, copied),
                    grid_position: q(&c.grid_position, copied),
                },
                LapCount => {
                    laps: q(&c.laps, copied),
                },
                LapTimes => {
                    last_lap_s: q(&c.last_lap_s, copied),
                    best_lap_s: q(&c.best_lap_s, copied),
                    estimated_lap_s: q(&c.estimated_lap_s, copied),
                },
                Sectors => {
                    last_sectors_s: c.last_sectors_s.iter().map(|s| q(s, copied)).collect(),
                    current_sector: q(&c.current_sector, copied),
                    best_sectors_s: c.best_sectors_s.iter().map(|s| q(s, copied)).collect(),
                    current_sectors_s: c.current_sectors_s.iter().map(|s| q(s, copied)).collect(),
                },
                Gaps => {
                    gap_leader: q(&c.gap_leader, gap),
                    gap_ahead: q(&c.gap_ahead, gap),
                },
                ClassGaps => {
                    gap_class_leader: q(&c.gap_class_leader, gap),
                    gap_class_ahead: q(&c.gap_class_ahead, gap),
                },
                Relative => {
                    relative_s: q(&c.relative_s, copied),
                    relative_laps: q(&c.relative_laps, copied),
                    relative_trend_s_per_lap: q(&c.relative_trend_s_per_lap, copied),
                },
                LapProgress => {
                    lap_distance_m: q(&c.lap_distance_m, copied),
                    lap_elapsed_s: q(&c.lap_elapsed_s, copied),
                },
                PitStatus => {
                    in_pits: q(&c.in_pits, copied),
                    pit_stops: q(&c.pit_stops, copied),
                    tyre_compound: q(&c.tyre_compound, |t| match t {
                        d::TyreCompound::Soft => TyreCompoundDto::Soft,
                        d::TyreCompound::Medium => TyreCompoundDto::Medium,
                        d::TyreCompound::Hard => TyreCompoundDto::Hard,
                        d::TyreCompound::Wet => TyreCompoundDto::Wet,
                    }),
                },
                Spatial => {
                    pose: q(&c.pose, |p| PoseDto {
                        x_m: p.x_m,
                        y_m: p.y_m,
                        yaw_rad: p.yaw_rad,
                    }),
                },
                Velocity => {
                    velocity_mps: q(&c.velocity_mps, copied),
                },
                Penalties => {
                    pending_penalties: q(&c.pending_penalties, copied),
                },
            }
        }
        $apply! { player, player_selected, restore_player, PlayerDto, d::Player, p, delivered,
            {
                car: p.car.0,
            }, {
                Pedals => {
                    throttle: q(&p.telemetry.throttle, copied),
                    brake: q(&p.telemetry.brake, copied),
                },
                Clutch => {
                    clutch: q(&p.telemetry.clutch, copied),
                },
                Steering => {
                    steering: q(&p.telemetry.steering, copied),
                },
                Powertrain => {
                    gear: q(&p.telemetry.gear, copied),
                    speed_mps: q(&p.telemetry.speed_mps, copied),
                    engine_speed_rad_s: q(&p.telemetry.engine_speed_rad_s, copied),
                },
                FuelLevel => {
                    fuel_level_l: q(&p.fuel.level_l, copied),
                    fuel_capacity_l: q(&p.fuel.capacity_l, copied),
                    fuel_energy: q(&p.fuel.energy, copied),
                },
                FuelEstimate => {
                    fuel_per_lap_l: q(&p.fuel.per_lap_l, copied),
                    fuel_laps_left: q(&p.fuel.laps_left, copied),
                    fuel_history: p.fuel.history.iter().flatten().copied().collect(),
                    fuel_energy_per_lap: q(&p.fuel.energy_per_lap, copied),
                    fuel_lap_projection_l: q(&p.fuel.lap_projection_l, copied),
                },
                Delta => {
                    delta_best_s: q(&p.delta_best_s, copied),
                    delta_optimal_s: q(&p.delta_optimal_s, copied),
                    delta_leader_s: q(&p.delta_leader_s, copied),
                    lap_invalid: q(&p.lap_invalid, copied),
                },
                PitStatus => {
                    pit_limiter_active: q(&p.pit_limiter_active, copied),
                    pit_stop_stopped: q(&p.pit_stop_stopped, copied),
                    pit_loss_s: q(&p.pit_loss_s, copied),
                    pit_refuel_target_l: q(&p.pit_service.refuel_target_l, copied),
                    pit_refuel_added_l: q(&p.pit_service.refuel_added_l, copied),
                    pit_service_remaining_s: q(&p.pit_service.remaining_s, copied),
                    pit_tyres: q(&p.pit_service.tyres, copied),
                    stint_laps: q(&p.stint.laps, copied),
                    stint_elapsed_s: q(&p.stint.elapsed_s, copied),
                },
                Damage => {
                    damage_aero: q(&p.damage.aero, copied),
                    damage_body: q(&p.damage.body, copied),
                    damage_suspension: q(&p.damage.suspension, copied),
                    damage_tyre_wear: p.damage.tyre_wear.map(|v| q(&v, copied)),
                    damage_suspension_wheels: q(&p.damage.suspension_wheels, copied),
                    damage_zones: q(&p.damage.zones, copied),
                    damage_part_detached: q(&p.damage.part_detached, copied),
                    damage_wheels_detached: q(&p.damage.wheels_detached, copied),
                    damage_repair_s: q(&p.damage.repair_s, copied),
                    damage_vehicle_file: q(&p.damage.vehicle_file, |f| f.as_str().to_owned()),
                },
                LiveStrategy => {
                    live_strategy: q(&p.live_strategy, |s| (*s).into()),
                },
            }
        }
    };
}

macro_rules! signal_presence {
    (car; $($signal:ident),+) => {
        impl crate::Signal {
            pub(crate) fn car_data(self) -> bool {
                matches!(self, $(Self::$signal)|+)
            }
        }
    };
    (player; $($signal:ident),+) => {
        impl crate::Signal {
            pub(crate) fn player_data(self) -> bool {
                matches!(self, $(Self::$signal)|+)
            }
        }
    };
    ($other:ident; $($signal:ident),+) => {};
}

macro_rules! define_signal_fields {
    ($kind:ident, $encode:ident, $restore:ident, $dto:ident, $domain:ty, $source:ident, $delivered:ident,
        { $($identity:ident: $identity_value:expr),* $(,)? },
        { $($signal:ident => { $($field:ident: $value:expr),+ $(,)? }),+ $(,)? }
    ) => {
        fn $encode($source: &$domain, $delivered: &crate::Demand) -> $dto {
            $dto {
                $($identity: $identity_value,)*
                $($($field: if $delivered.contains(crate::Signal::$signal) {
                    $value
                } else {
                    Default::default()
                },)+)+
            }
        }

        fn $restore(target: &mut $dto, previous: Option<&$dto>, requested: &crate::Demand,
            delivered: &crate::Demand) -> Result<(), Error> {
            let requested_mask = requested.mask();
            let delivered_mask = delivered.mask();
            $(if delivered_mask & crate::Signal::$signal.bit() != 0 {
                $(if target.$field.omitted() {
                    return Err(Error::Protocol("señal entregada marcada como no pedida"));
                })+
            } else {
                $(target.$field = if requested_mask & crate::Signal::$signal.bit() != 0 {
                    previous.map(|old| &old.$field).cloned().unwrap_or_default()
                } else {
                    Default::default()
                };)+
            })+
            Ok(())
        }
        signal_presence!($kind; $($signal),+);
    };
}

signal_fields!(define_signal_fields);

impl From<&d::Snapshot> for SnapshotDto {
    fn from(s: &d::Snapshot) -> Self {
        Self::selected(s, &crate::Demand::all()).expect("todas las señales están codificadas")
    }
}

impl SnapshotDto {
    pub(crate) fn selected(s: &d::Snapshot, delivered: &crate::Demand) -> Result<Self, Error> {
        // Codifica solo lo entregado: no clona 47 filas completas para borrarlas
        // después en `filter`. Las identidades exigidas se conservan siempre.
        let mut dto = Self::encode_selected(s, delivered);
        dto.filter(delivered)?;
        Ok(dto)
    }

    fn encode_selected(s: &d::Snapshot, delivered: &crate::Demand) -> Self {
        SnapshotDto {
            version: VERSION,
            epoch: s.epoch,
            sequence: s.sequence,
            origin: origin(s),
            state: state_selected(&s.state, delivered),
        }
    }
}

fn origin(s: &d::Snapshot) -> OriginDto {
    OriginDto {
        simulator: s.origin.source.simulator.to_owned(),
        kind: match s.origin.source.kind {
            d::SourceKind::Live => SourceKindDto::Live,
            d::SourceKind::Replay => SourceKindDto::Replay,
        },
        source_time: s.origin.source_time,
        received_at: s.origin.received_at,
    }
}

fn source_state(state: d::SourceState) -> SourceStateDto {
    match state {
        d::SourceState::Waiting => SourceStateDto::Waiting,
        d::SourceState::Live => SourceStateDto::Live,
        d::SourceState::Paused => SourceStateDto::Paused,
        d::SourceState::Stale => SourceStateDto::Stale,
        d::SourceState::Lost => SourceStateDto::Lost,
    }
}

fn capabilities(c: &d::Capabilities) -> CapabilitiesDto {
    CapabilitiesDto {
        session_clock: cap(c.session_clock),
        positions: cap(c.positions),
        lap_times: cap(c.lap_times),
        gaps: cap(c.gaps),
        pit_status: cap(c.pit_status),
        flags: cap(c.flags),
        spatial: cap(c.spatial),
        driver_inputs: cap(c.driver_inputs),
        powertrain: cap(c.powertrain),
        fuel: cap(c.fuel),
        delta: cap(c.delta),
        sectors: cap(c.sectors),
        lap_progress: cap(c.lap_progress),
        weather: cap(c.weather),
        damage: cap(c.damage),
    }
}

// --- DTO → dominio ---------------------------------------------------------

fn id<T>(v: T) -> T {
    v
}

fn ucap(c: CapabilityDto) -> d::Capability {
    match c {
        CapabilityDto::Unsupported => d::Capability::Unsupported,
        CapabilityDto::Supported => d::Capability::Supported,
        CapabilityDto::WithData => d::Capability::WithData,
        CapabilityDto::Fresh => d::Capability::Fresh,
    }
}

fn ugap(g: GapDto) -> d::Gap {
    match g {
        GapDto::Time { seconds } => d::Gap::Time { seconds },
        GapDto::Laps { count } => d::Gap::Laps { count },
    }
}

fn uq<T: Clone, U>(quality: &QualityDto<T>, f: impl FnOnce(T) -> U) -> d::Quality<U> {
    match quality {
        QualityDto::Reliable(v) => d::Quality::Reliable(f(v.clone())),
        QualityDto::Estimated(v) => d::Quality::Estimated(f(v.clone())),
        QualityDto::Stale(v) => d::Quality::Stale(f(v.clone())),
        QualityDto::Unavailable | QualityDto::NotRequested => d::Quality::Unavailable,
    }
}

/// Un nombre que no lo es llega como si no estuviera.
fn vehicle_file(q: &QualityDto<String>) -> d::Quality<d::VehicleFile> {
    match uq(q, |nombre| d::VehicleFile::new(&nombre)) {
        d::Quality::Reliable(Some(f)) => d::Quality::Reliable(f),
        d::Quality::Estimated(Some(f)) => d::Quality::Estimated(f),
        d::Quality::Stale(Some(f)) => d::Quality::Stale(f),
        _ => d::Quality::Unavailable,
    }
}

fn uflag(f: &FlagDto) -> d::Flag {
    let kind = match &f.kind {
        FlagKindDto::Green => d::FlagKind::Green,
        FlagKindDto::Yellow => d::FlagKind::Yellow,
        FlagKindDto::Blue => d::FlagKind::Blue,
        FlagKindDto::Red => d::FlagKind::Red,
        FlagKindDto::White => d::FlagKind::White,
        FlagKindDto::Black => d::FlagKind::Black,
        FlagKindDto::Checkered => d::FlagKind::Checkered,
        FlagKindDto::Other(name) => d::FlagKind::Other(name.clone()),
    };
    let scope = match &f.scope {
        FlagScopeDto::Session => d::FlagScope::Session,
        FlagScopeDto::Sector(i) => d::FlagScope::Sector(*i),
        FlagScopeDto::Car(id) => d::FlagScope::Car(d::CarId(*id)),
    };
    d::Flag { kind, scope }
}

fn usession(s: &SessionDto) -> d::Session {
    d::Session {
        id: d::SessionId(s.id),
        kind: uq(&s.kind, |k| match k {
            SessionKindDto::Practice => d::SessionKind::Practice,
            SessionKindDto::Qualifying => d::SessionKind::Qualifying,
            SessionKindDto::Race => d::SessionKind::Race,
            SessionKindDto::Other(name) => d::SessionKind::Other(name),
        }),
        state: uq(&s.state, |st| match st {
            SessionStateDto::Preparing => d::SessionState::Preparing,
            SessionStateDto::Running => d::SessionState::Running,
            SessionStateDto::Interrupted => d::SessionState::Interrupted,
            SessionStateDto::Finished => d::SessionState::Finished,
        }),
        elapsed_s: uq(&s.elapsed_s, id),
        remaining_s: uq(&s.remaining_s, id),
        track_name: uq(&s.track_name, id),
        laps_remaining: uq(&s.laps_remaining, id),
        laps_total: uq(&s.laps_total, id),
        track_length_m: uq(&s.track_length_m, id),
        timing: d::SessionTiming {
            started_at_s: uq(&s.started_at_s, id),
            finished_at_s: uq(&s.finished_at_s, id),
            scheduled_end_s: uq(&s.scheduled_end_s, id),
            start_phase: uq(&s.start_phase, ustart_phase),
            distance_to_start_line_m: uq(&s.distance_to_start_line_m, id),
            next_kind: uq(&s.next_kind, usession_kind),
            next_starts_at_s: uq(&s.next_starts_at_s, id),
        },
        weather: d::Weather {
            air_temperature_k: uq(&s.weather_air_temperature_k, id),
            track_temperature_k: uq(&s.weather_track_temperature_k, id),
            wind_speed_mps: uq(&s.weather_wind_speed_mps, id),
            wind_direction_rad: uq(&s.weather_wind_direction_rad, id),
            rain: uq(&s.weather_rain, id),
            track_wetness: uq(&s.weather_track_wetness, id),
            pressure_pa: uq(&s.weather_pressure_pa, id),
        },
    }
}

fn ucar(c: &CarDto) -> d::Car {
    d::Car {
        id: d::CarId(c.id),
        number: c.number.clone(),
        vehicle: c.vehicle.clone(),
        driver: d::Driver {
            id: d::DriverId(c.driver_id),
            name: c.driver_name.clone(),
        },
        class: c.class.as_ref().map(|(id, name)| d::Class {
            id: d::ClassId(*id),
            name: name.clone(),
        }),
        position: uq(&c.position, id),
        class_position: uq(&c.class_position, id),
        laps: uq(&c.laps, id),
        last_lap_s: uq(&c.last_lap_s, id),
        best_lap_s: uq(&c.best_lap_s, id),
        estimated_lap_s: uq(&c.estimated_lap_s, id),
        last_sectors_s: c.last_sectors_s.iter().map(|s| uq(s, id)).collect(),
        gap_leader: uq(&c.gap_leader, ugap),
        gap_ahead: uq(&c.gap_ahead, ugap),
        gap_class_leader: uq(&c.gap_class_leader, ugap),
        gap_class_ahead: uq(&c.gap_class_ahead, ugap),
        relative_s: uq(&c.relative_s, id),
        relative_laps: uq(&c.relative_laps, id),
        lap_distance_m: uq(&c.lap_distance_m, id),
        lap_elapsed_s: uq(&c.lap_elapsed_s, id),
        current_sector: uq(&c.current_sector, id),
        in_pits: uq(&c.in_pits, id),
        pose: uq(&c.pose, |p| d::Pose {
            x_m: p.x_m,
            y_m: p.y_m,
            yaw_rad: p.yaw_rad,
        }),
        velocity_mps: uq(&c.velocity_mps, id),
        pending_penalties: uq(&c.pending_penalties, id),
        grid_position: uq(&c.grid_position, id),
        pit_stops: uq(&c.pit_stops, id),
        tyre_compound: uq(&c.tyre_compound, |t| match t {
            TyreCompoundDto::Soft => d::TyreCompound::Soft,
            TyreCompoundDto::Medium => d::TyreCompound::Medium,
            TyreCompoundDto::Hard => d::TyreCompound::Hard,
            TyreCompoundDto::Wet => d::TyreCompound::Wet,
        }),
        best_sectors_s: c.best_sectors_s.iter().map(|s| uq(s, id)).collect(),
        current_sectors_s: c.current_sectors_s.iter().map(|s| uq(s, id)).collect(),
        driver_rating: uq(&c.driver_rating, |r| match r {
            DriverRatingDto::Bronze => d::DriverRating::Bronze,
            DriverRatingDto::Silver => d::DriverRating::Silver,
            DriverRatingDto::Gold => d::DriverRating::Gold,
            DriverRatingDto::Platinum => d::DriverRating::Platinum,
        }),
        safety_rating: uq(&c.safety_rating, id),
        relative_trend_s_per_lap: uq(&c.relative_trend_s_per_lap, id),
    }
}

fn uplayer(p: &PlayerDto) -> d::Player {
    let mut history = [None; 10];
    for (slot, value) in history.iter_mut().zip(p.fuel_history.iter().copied()) {
        *slot = Some(value);
    }
    d::Player {
        car: d::CarId(p.car),
        telemetry: d::Telemetry {
            throttle: uq(&p.throttle, id),
            brake: uq(&p.brake, id),
            clutch: uq(&p.clutch, id),
            steering: uq(&p.steering, id),
            gear: uq(&p.gear, id),
            speed_mps: uq(&p.speed_mps, id),
            engine_speed_rad_s: uq(&p.engine_speed_rad_s, id),
        },
        fuel: d::Fuel {
            level_l: uq(&p.fuel_level_l, id),
            capacity_l: uq(&p.fuel_capacity_l, id),
            per_lap_l: uq(&p.fuel_per_lap_l, id),
            laps_left: uq(&p.fuel_laps_left, id),
            history,
            energy: uq(&p.fuel_energy, id),
            energy_per_lap: uq(&p.fuel_energy_per_lap, id),
            lap_projection_l: uq(&p.fuel_lap_projection_l, id),
        },
        pit_service: d::PitService {
            refuel_target_l: uq(&p.pit_refuel_target_l, id),
            refuel_added_l: uq(&p.pit_refuel_added_l, id),
            remaining_s: uq(&p.pit_service_remaining_s, id),
            tyres: uq(&p.pit_tyres, id),
        },
        stint: d::Stint {
            laps: uq(&p.stint_laps, id),
            elapsed_s: uq(&p.stint_elapsed_s, id),
        },
        delta_optimal_s: uq(&p.delta_optimal_s, id),
        delta_leader_s: uq(&p.delta_leader_s, id),
        lap_invalid: uq(&p.lap_invalid, id),
        live_strategy: uq(&p.live_strategy, Into::into),
        delta_best_s: uq(&p.delta_best_s, id),
        pit_limiter_active: uq(&p.pit_limiter_active, id),
        pit_stop_stopped: uq(&p.pit_stop_stopped, id),
        pit_loss_s: uq(&p.pit_loss_s, id),
        damage: d::Damage {
            aero: uq(&p.damage_aero, id),
            body: uq(&p.damage_body, id),
            suspension: uq(&p.damage_suspension, id),
            tyre_wear: std::array::from_fn(|i| uq(&p.damage_tyre_wear[i], id)),
            suspension_wheels: uq(&p.damage_suspension_wheels, id),
            zones: uq(&p.damage_zones, id),
            part_detached: uq(&p.damage_part_detached, id),
            wheels_detached: uq(&p.damage_wheels_detached, id),
            repair_s: uq(&p.damage_repair_s, id),
            vehicle_file: vehicle_file(&p.damage_vehicle_file),
        },
    }
}

impl TryFrom<SnapshotDto> for d::Snapshot {
    type Error = Error;

    fn try_from(dto: SnapshotDto) -> Result<Self, Error> {
        Self::try_from(&dto)
    }
}

impl TryFrom<&SnapshotDto> for d::Snapshot {
    type Error = Error;

    fn try_from(dto: &SnapshotDto) -> Result<Self, Error> {
        if dto.version != VERSION {
            return Err(Error::Version { got: dto.version });
        }
        let (o, s) = (&dto.origin, &dto.state);
        if s.player.as_ref().is_some_and(|p| p.fuel_history.len() > 10) {
            return Err(Error::Protocol("más de diez vueltas de combustible"));
        }
        let c = &s.capabilities;
        Ok(d::Snapshot {
            epoch: dto.epoch,
            sequence: dto.sequence,
            origin: d::Origin {
                source: d::Source {
                    simulator: d::Source::known_simulator(&o.simulator),
                    kind: match o.kind {
                        SourceKindDto::Live => d::SourceKind::Live,
                        SourceKindDto::Replay => d::SourceKind::Replay,
                    },
                },
                source_time: o.source_time,
                received_at: o.received_at,
            },
            state: d::State {
                driving_situation: s.driving_situation.into(),
                source_state: match s.source_state {
                    SourceStateDto::Waiting => d::SourceState::Waiting,
                    SourceStateDto::Live => d::SourceState::Live,
                    SourceStateDto::Paused => d::SourceState::Paused,
                    SourceStateDto::Stale => d::SourceState::Stale,
                    SourceStateDto::Lost => d::SourceState::Lost,
                },
                capabilities: d::Capabilities {
                    session_clock: ucap(c.session_clock),
                    positions: ucap(c.positions),
                    lap_times: ucap(c.lap_times),
                    gaps: ucap(c.gaps),
                    pit_status: ucap(c.pit_status),
                    flags: ucap(c.flags),
                    spatial: ucap(c.spatial),
                    driver_inputs: ucap(c.driver_inputs),
                    powertrain: ucap(c.powertrain),
                    fuel: ucap(c.fuel),
                    delta: ucap(c.delta),
                    sectors: ucap(c.sectors),
                    lap_progress: ucap(c.lap_progress),
                    weather: ucap(c.weather),
                    damage: ucap(c.damage),
                },
                session: usession(&s.session),
                flags: uq(&s.flags, |fs| fs.iter().map(uflag).collect()),
                cars: s.cars.iter().map(ucar).collect(),
                player: s.player.as_ref().map(uplayer),
            },
        })
    }
}

impl<T> QualityDto<T> {
    fn not_requested(&self) -> bool {
        matches!(self, Self::NotRequested)
    }
    fn unavailable() -> Self {
        Self::Unavailable
    }
    fn absent(&self) -> bool {
        matches!(self, Self::NotRequested | Self::Unavailable)
    }
}
fn unrequested_tyres(values: &[QualityDto<f64>; 4]) -> bool {
    values.iter().all(QualityDto::not_requested)
}

#[allow(clippy::trivially_copy_pass_by_ref)] // Firma requerida por serde skip_serializing_if.
fn zero(value: &u32) -> bool {
    *value == 0
}

trait DeliveryField {
    fn omitted(&self) -> bool;
}
impl<T> DeliveryField for QualityDto<T> {
    fn omitted(&self) -> bool {
        self.not_requested()
    }
}
impl DeliveryField for String {
    fn omitted(&self) -> bool {
        false
    }
}
impl DeliveryField for u32 {
    fn omitted(&self) -> bool {
        false
    }
}
impl<T> DeliveryField for Option<T> {
    fn omitted(&self) -> bool {
        false
    }
}
impl<T> DeliveryField for Vec<T> {
    fn omitted(&self) -> bool {
        false
    }
}
impl<T, const N: usize> DeliveryField for [QualityDto<T>; N] {
    fn omitted(&self) -> bool {
        self.iter().any(QualityDto::not_requested)
    }
}

impl SnapshotDto {
    pub(crate) fn migrate_saved_timing(&mut self) {
        self.state.session.started_at_s = QualityDto::Unavailable;
        self.state.session.finished_at_s = QualityDto::Unavailable;
        self.state.session.scheduled_end_s = QualityDto::Unavailable;
        self.state.session.start_phase = QualityDto::Unavailable;
        self.state.session.distance_to_start_line_m = QualityDto::Unavailable;
        self.state.session.next_kind = QualityDto::Unavailable;
        self.state.session.next_starts_at_s = QualityDto::Unavailable;
    }

    pub(crate) fn same_scope(&self, old: &Self, delivered: &crate::Demand) -> bool {
        Boundary::received(self, delivered) == Boundary::received(old, delivered)
    }

    pub(crate) fn filter(&mut self, delivered: &crate::Demand) -> Result<(), Error> {
        self.restore(None, &crate::Demand::default(), delivered)?;
        if !delivered.car_data() {
            self.state.cars.clear();
        }
        if !delivered.player_data() {
            self.state.player = None;
        }
        Ok(())
    }

    /// Restaura solo lo pedido y no entregado por cadencia. La identidad de
    /// coches se busca por ID; nunca por índice tras reordenar la clasificación.
    pub(crate) fn restore(
        &mut self,
        previous: Option<&Self>,
        requested: &crate::Demand,
        delivered: &crate::Demand,
    ) -> Result<(), Error> {
        if requested.car_data() && !delivered.car_data() {
            self.state.cars = previous.map_or_else(Vec::new, |old| old.state.cars.clone());
        }
        if requested.player_data() && !delivered.player_data() {
            self.state.player = previous.and_then(|old| old.state.player.clone());
        }
        restore_state(
            &mut self.state,
            previous.map(|old| &old.state),
            requested,
            delivered,
        )?;
        restore_session(
            &mut self.state.session,
            previous.map(|old| &old.state.session),
            requested,
            delivered,
        )?;
        for car in &mut self.state.cars {
            let old = previous.and_then(|old| old.state.cars.iter().find(|old| old.id == car.id));
            restore_car(car, old, requested, delivered)?;
        }
        if let Some(player) = &mut self.state.player {
            let old = previous
                .and_then(|old| old.state.player.as_ref())
                .filter(|old| old.car == player.car);
            restore_player(player, old, requested, delivered)?;
        }
        Ok(())
    }
}

#[cfg(test)]
mod demand_tests {
    use super::*;
    use crate::{Demand, Signal};

    #[test]
    fn publisher_and_receiver_boundaries_agree_for_every_signal() {
        let mut source = crate::codec::tests::rich_snapshot(1, 1);
        for situation in [
            d::DrivingSituation::Unknown,
            d::DrivingSituation::OnTrack,
            d::DrivingSituation::Garage,
            d::DrivingSituation::Paused,
            d::DrivingSituation::Replay,
        ] {
            source.state.driving_situation = situation;
            for &signal in Signal::ALL {
                let mut delivered = Demand::default();
                delivered.request(signal, 250);
                let dto = SnapshotDto::selected(&source, &delivered).unwrap();
                let mut expected = Boundary::of(&source);
                if !delivered.player_data() {
                    expected.player = None;
                }
                if !delivered.car_data() {
                    expected.cars.clear();
                }
                assert_eq!(
                    Boundary::received(&dto, &delivered),
                    expected,
                    "{signal:?}/{situation:?}"
                );
            }
        }
    }

    #[test]
    fn situation_change_invalidates_hydration_between_slow_deliveries() {
        let mut source = crate::codec::tests::rich_snapshot(1, 1);
        let mut requested = Demand::default();
        requested.request(Signal::SessionClock, 16);
        requested.request(Signal::Weather, 250);
        let mut cadence = crate::demand::Cadence::default();
        let first = cadence.due(&requested, Duration::ZERO, true);
        let old = SnapshotDto::selected(&source, &first).unwrap();
        source.state.driving_situation = d::DrivingSituation::Garage;
        let partial = cadence.due(&requested, Duration::from_millis(16), false);
        assert!(partial.contains(Signal::SessionClock));
        assert!(!partial.contains(Signal::Weather));
        let next = SnapshotDto::selected(&source, &partial).unwrap();
        assert!(!next.same_scope(&old, &partial));
        assert!(
            !partial.covers(&requested),
            "el suscriptor rechaza esta primera entrega"
        );

        source.sequence += 1;
        let full = cadence.due(&requested, Duration::from_millis(16), true);
        assert!(full.covers(&requested));
        let mut rehydrated = SnapshotDto::selected(&source, &full).unwrap();
        rehydrated.restore(None, &requested, &full).unwrap();
        let held_weather = d::Snapshot::try_from(&rehydrated)
            .unwrap()
            .state
            .session
            .weather;

        source.sequence += 1;
        source.state.session.elapsed_s = d::Quality::Reliable(42.0);
        source.state.session.weather.rain = d::Quality::Reliable(0.12345);
        assert_ne!(source.state.session.weather, held_weather);
        let partial = cadence.due(&requested, Duration::from_millis(32), false);
        assert!(partial.contains(Signal::SessionClock));
        assert!(!partial.contains(Signal::Weather));
        let mut next = SnapshotDto::selected(&source, &partial).unwrap();
        assert!(
            next.same_scope(&rehydrated, &partial),
            "el ámbito ya está rehidratado"
        );
        next.restore(Some(&rehydrated), &requested, &partial)
            .unwrap();
        let accepted = d::Snapshot::try_from(&next).unwrap();
        assert_eq!(accepted.state.session.elapsed_s, d::Quality::Reliable(42.0));
        assert_eq!(accepted.state.session.weather, held_weather);
    }

    #[test]
    fn session_timing_round_trips_and_obeys_selective_delivery() {
        let mut source = crate::codec::tests::rich_snapshot(1, 1);
        source.state.session.timing = d::SessionTiming {
            started_at_s: d::Quality::Reliable(12.0),
            finished_at_s: d::Quality::Unavailable,
            scheduled_end_s: d::Quality::Reliable(3612.0),
            start_phase: d::Quality::Reliable(d::StartPhase::Formation),
            distance_to_start_line_m: d::Quality::Estimated(45.0),
            next_kind: d::Quality::Reliable(d::SessionKind::Race),
            next_starts_at_s: d::Quality::Stale(3700.0),
        };
        let text = crate::snapshot_to_json(&source).unwrap();
        assert_eq!(crate::snapshot_from_json(&text).unwrap(), source);
        let mut requested = Demand::default();
        requested.request(Signal::SessionInfo, 250);
        let mut selected = SnapshotDto::from(&source);
        selected.filter(&requested).unwrap();
        selected.restore(None, &requested, &requested).unwrap();
        assert_eq!(
            d::Snapshot::try_from(&selected)
                .unwrap()
                .state
                .session
                .timing,
            source.state.session.timing
        );
        let mut clock = Demand::default();
        clock.request(Signal::SessionClock, 100);
        let mut absent = SnapshotDto::from(&source);
        absent.filter(&clock).unwrap();
        absent.restore(None, &clock, &clock).unwrap();
        assert_eq!(
            d::Snapshot::try_from(&absent).unwrap().state.session.timing,
            d::SessionTiming::default()
        );
        let mut missing: serde_json::Value = serde_json::from_str(&text).unwrap();
        missing["state"]["session"]
            .as_object_mut()
            .unwrap()
            .remove("start_phase");
        assert!(crate::snapshot_from_json(&missing.to_string()).is_err());
        missing["version"] = serde_json::json!(10);
        assert_eq!(
            crate::snapshot_from_saved_json(&missing.to_string())
                .unwrap()
                .state
                .session
                .timing,
            d::SessionTiming::default()
        );
    }

    #[test]
    fn sparse_wire_distinguishes_unrequested_from_unavailable_and_restores_held_values() {
        let source = crate::codec::tests::rich_snapshot(1, 1);
        let mut requested = Demand::default();
        requested.request(Signal::Pedals, 16);
        requested.request(Signal::Weather, 500);
        let mut first = SnapshotDto::from(&source);
        first.filter(&requested).expect("selección");
        let json = serde_json::to_string(&first).expect("JSON");
        assert!(!json.contains("gap_leader"));
        assert!(!json.contains("fuel_history"));
        assert!(json.contains("weather_rain"));
        let mut next = SnapshotDto::from(&source);
        next.sequence = 2;
        let mut due = Demand::default();
        due.request(Signal::Pedals, 16);
        next.filter(&due).expect("selección");
        next.restore(Some(&first), &requested, &due)
            .expect("restauración");
        let restored = d::Snapshot::try_from(next).expect("foto parcial hidratada");
        assert_eq!(restored.state.session.weather, source.state.session.weather);
        assert_eq!(restored.state.cars, [] as [vantare_domain::Car; 0]);
        assert_eq!(
            restored.state.player.expect("jugador").telemetry.throttle,
            source.state.player.expect("jugador").telemetry.throttle
        );
        assert!(
            serde_json::to_string(&SnapshotDto::from(&source))
                .expect("JSON completo")
                .len()
                > json.len()
        );
    }

    #[test]
    fn held_values_follow_car_ids_and_are_cleared_when_a_signal_is_no_longer_requested() {
        let source = crate::codec::tests::rich_snapshot(1, 1);
        let previous = SnapshotDto::from(&source);
        let mut next = SnapshotDto::from(&source);
        next.state.cars.reverse();
        let mut requested = Demand::default();
        requested.request(Signal::Gaps, 250);
        let mut delivered = Demand::default();
        delivered.request(Signal::Cars, 250);
        next.filter(&delivered).expect("selección");
        next.restore(Some(&previous), &requested, &delivered)
            .expect("restauración");
        let decoded = d::Snapshot::try_from(next).expect("orden diferente");
        assert_eq!(
            decoded.state.cars[0].gap_leader,
            source.state.cars.last().expect("coche").gap_leader
        );
        assert_eq!(decoded.state.cars[0].best_lap_s, d::Quality::Unavailable);
        let mut changed = SnapshotDto::from(&source);
        changed.state.session.id ^= 1;
        assert!(
            !changed.same_scope(&previous, &Demand::all()),
            "sesión nueva no hereda valores"
        );
    }
    /// Heredar valores retenidos solo dentro del mismo ámbito: otra época,
    /// sesión, estado de fuente, jugador o parrilla entregada empieza de cero.
    #[test]
    fn held_values_are_inherited_only_within_the_same_scope() {
        type Change = fn(&mut SnapshotDto);
        let old = SnapshotDto::from(&crate::codec::tests::rich_snapshot(1, 1));
        let cars = Demand::from_mask(Signal::Positions.bit());
        let player = Demand::from_mask(Signal::Pedals.bit());
        let session = Demand::from_mask(Signal::Weather.bit());
        let other_player = |dto: &mut SnapshotDto| dto.state.player.as_mut().unwrap().car += 1;
        let other_car = |dto: &mut SnapshotDto| dto.state.cars[0].id += 100;
        let fewer_cars = |dto: &mut SnapshotDto| {
            dto.state.cars.pop();
        };
        let cases: [(&str, Change, &Demand, bool); 16] = [
            ("igual", |_| {}, &cars, true),
            ("época", |dto| dto.epoch += 1, &session, false),
            ("sesión", |dto| dto.state.session.id ^= 1, &session, false),
            (
                "estado",
                |dto| dto.state.source_state = SourceStateDto::Paused,
                &session,
                false,
            ),
            ("jugador con pedales", other_player, &player, false),
            ("jugador con coches", other_player, &cars, false),
            ("jugador sin entregar", other_player, &session, true),
            ("coche con coches", other_car, &cars, false),
            ("coche sin entregar", other_car, &player, true),
            ("parrilla con coches", fewer_cars, &cars, false),
            ("parrilla sin entregar", fewer_cars, &session, true),
            (
                "situación",
                |dto| dto.state.driving_situation = DrivingSituationDto::Garage,
                &session,
                false,
            ),
            ("orden", |dto| dto.state.cars.reverse(), &cars, true),
            (
                "circuito",
                |dto| dto.state.session.track_name = QualityDto::Reliable("other".into()),
                &session,
                true,
            ),
            (
                "fuente",
                |dto| dto.origin.simulator = "other".into(),
                &session,
                true,
            ),
            ("secuencia", |dto| dto.sequence += 1, &cars, true),
        ];
        for (name, change, delivered, same) in cases {
            let mut next = old.clone();
            change(&mut next);
            assert_eq!(next.same_scope(&old, delivered), same, "{name}");
        }
    }

    #[test]
    fn an_omitted_signal_cannot_be_claimed_as_delivered_unavailable() {
        let source = crate::codec::tests::rich_snapshot(1, 1);
        let mut dto = SnapshotDto::from(&source);
        dto.filter(&Demand::default()).expect("sin señales");
        let mut demand = Demand::default();
        demand.request(Signal::Weather, 500);
        assert!(matches!(
            dto.restore(None, &demand, &demand),
            Err(Error::Protocol(_))
        ));
    }

    #[test]
    #[ignore = "opt-in: mide conversión DTO del Hub, sin JSON ni descarte de Snapshot"]
    fn measure_hub_owned_snapshot_decode() {
        const SAMPLES: u32 = 128;
        let source =
            crate::snapshot_from_saved_json(include_str!("../../ui/fixtures/lmu47.snapshot.json"))
                .expect("foto real");
        let dto = SnapshotDto::from(&source);
        let mut timings = Vec::new();
        for round in 0..10 {
            let inputs: Vec<_> = (0..SAMPLES).map(|_| dto.clone()).collect();
            let mut outputs = Vec::with_capacity(inputs.len());
            let began = std::time::Instant::now();
            for input in inputs {
                outputs.push(std::hint::black_box(
                    d::Snapshot::try_from(std::hint::black_box(input))
                        .expect("conversión por valor"),
                ));
            }
            let per_photo = began.elapsed() / SAMPLES;
            assert_eq!(outputs[0], source);
            std::hint::black_box(&outputs);
            if round > 0 {
                timings.push(per_photo);
            }
        }
        timings.sort_unstable();
        eprintln!(
            "hub_owned_decode cars={} samples_per_round={} measured_rounds={} ns_per_photo_min={} ns_per_photo_median={} ns_per_photo_max={} profile=test; includes DTO release and payload clones; excludes JSON and Snapshot drop; shared server, no before/after baseline",
            source.state.cars.len(),
            SAMPLES,
            timings.len(),
            timings[0].as_nanos(),
            timings[timings.len() / 2].as_nanos(),
            timings[timings.len() - 1].as_nanos()
        );
    }

    #[test]
    fn reference_decode_preserves_all_fields_and_qualities() {
        for shift in 0..4 {
            let source = crate::codec::tests::Distinct::new(0, shift, 4).snapshot();
            let dto = SnapshotDto::from(&source);
            let by_ref = d::Snapshot::try_from(&dto).expect("decodificación por referencia");
            assert_eq!(by_ref, source, "referencia, pasada {shift}");
        }
    }

    #[test]
    fn selected_encodes_only_delivered_car_signals_and_keeps_identities() {
        let source = crate::codec::tests::rich_snapshot(1, 1);
        let mut delivered = Demand::default();
        delivered.request(Signal::Gaps, 250);
        let dto = SnapshotDto::selected(&source, &delivered).expect("selección");
        assert_eq!(dto.state.cars.len(), source.state.cars.len());
        for (car, original) in dto.state.cars.iter().zip(&source.state.cars) {
            assert_eq!((car.id, car.number.as_str(), car.vehicle.as_str()), {
                (
                    original.id.0,
                    original.number.as_str(),
                    original.vehicle.as_str(),
                )
            });
            assert!(!matches!(car.gap_leader, QualityDto::NotRequested));
            assert!(!matches!(car.gap_ahead, QualityDto::NotRequested));
            assert!(matches!(car.position, QualityDto::NotRequested));
            assert!(matches!(car.best_lap_s, QualityDto::NotRequested));
            assert!(car.last_sectors_s.is_empty());
            assert!(matches!(car.pose, QualityDto::NotRequested));
        }
        let json = serde_json::to_string(&dto).expect("JSON");
        assert!(!json.contains("best_lap_s") && !json.contains("last_sectors_s"));
        let full = serde_json::to_string(&SnapshotDto::from(&source)).expect("JSON completo");
        assert!(json.len() < full.len());
    }

    #[test]
    fn flags_with_cars_omit_penalties_and_serialize_less_than_the_previous_demand() {
        let source = crate::snapshot_from_json(include_str!(
            "../../ui/fixtures/telemetry-real/lmu47.snapshot.json"
        ))
        .expect("captura real");
        let encode = |identity| {
            let mut demand = Demand::default();
            demand.request(Signal::Flags, 33);
            demand.request(identity, 33);
            let dto = SnapshotDto::selected(&source, &demand).expect("selección");
            serde_json::to_vec(&(dto, &demand, &demand)).expect("foto y demandas")
        };
        let old = encode(Signal::Penalties);
        let lean = encode(Signal::Cars);
        assert!(lean.len() < old.len(), "menos bytes reales con Cars");
        let value: serde_json::Value = serde_json::from_slice(&lean).expect("JSON");
        assert!(value[0]["state"]["player"].is_object());
        for car in value[0]["state"]["cars"].as_array().expect("parrilla") {
            assert!(car.get("pending_penalties").is_none());
        }
        eprintln!(
            "flags identity: Penalties={} bytes, Cars={} bytes",
            old.len(),
            lean.len()
        );
    }

    #[test]
    fn every_signal_can_refresh_a_hydrated_photo_without_losing_other_qualities() {
        for shift in 0..4 {
            let source = crate::codec::tests::Distinct::new(0, shift, 4).snapshot();
            let previous = SnapshotDto::from(&source);
            for delivered in std::iter::once(Demand::default()).chain(
                Signal::ALL
                    .iter()
                    .map(|signal| Demand::from_mask(signal.bit())),
            ) {
                let mut partial = SnapshotDto::selected(&source, &delivered).expect("selección");
                partial
                    .restore(Some(&previous), &Demand::all(), &delivered)
                    .expect("rehidratación");
                assert_eq!(
                    d::Snapshot::try_from(partial).expect("foto"),
                    source,
                    "pasada {shift}, máscara {}",
                    delivered.mask()
                );
            }
        }
    }

    #[test]
    fn all_delivered_signals_preserve_every_original_quality_through_json() {
        for shift in 0..4 {
            let source = crate::codec::tests::Distinct::new(0, shift, 4).snapshot();
            let dto = SnapshotDto::selected(&source, &Demand::all()).expect("selección completa");
            let json = serde_json::to_string(&dto).expect("JSON completo");
            assert_eq!(crate::snapshot_from_json(&json).expect("foto live"), source);
        }
    }
}
