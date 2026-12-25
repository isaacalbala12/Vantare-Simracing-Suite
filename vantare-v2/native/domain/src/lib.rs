//! Modelo común, proyecciones y formateador. Puro: sin simuladores, GPUI ni I/O.
//!
//! Unidades SI en todo el modelo; el sufijo del campo la declara: `_s` segundos,
//! `_m` metros, `_mps` m/s, `_rad` radianes, `_rad_s` rad/s, `_k` kelvin,
//! `_pa` pascales. Sin sufijo, una
//! fracción 0–1. La conversión a km/h, mph o rpm ocurre solo en [`format`].

#![forbid(unsafe_code)]

pub mod widget_settings;
pub(crate) use widget_settings::look;

mod adapter;
mod banner;
pub mod broadcast_tower;
mod capability;
pub mod car_damage_numbers;
pub mod car_damage_visual;
pub mod delta;
pub mod delta_trace;
pub mod energy;
pub mod fastest_lap;
mod flag;
pub mod format;
pub mod freshness;
pub mod fuel_strategy;
pub mod head_to_head;
pub mod input_telemetry;
mod lifecycle;
pub mod live_strategy;
mod model;
pub mod multiclass_relative;
pub mod pedals;
pub mod pedals_telemetry;
mod quality;
pub mod racing_flags;
pub mod radar;
pub mod relative;
mod scope;
mod session_timing;
pub mod standings;
pub mod track_map;
pub mod track_weather;

pub use adapter::{Adapter, AdapterError, Observation};
pub use capability::{Capabilities, Capability};
pub use flag::{Flag, FlagKind, FlagScope, PenaltyKind};
pub use lifecycle::is_live;
pub use model::{
    Car, CarId, Class, ClassId, Damage, Driver, DriverId, DriverRating, DrivingSituation, Fuel,
    Gap, Origin, PitService, Player, Pose, Session, SessionId, SessionKind, SessionState, Snapshot,
    Source, SourceKind, SourceState, State, Stint, Telemetry, TyreCompound, UNKNOWN_SIMULATOR,
    VehicleFile, Weather, degrade,
};
pub use quality::Quality;
pub use scope::Scope;
pub use session_timing::{SessionTiming, StartPhase};
pub mod text;

pub mod session_alerts;

pub mod geometry;
pub mod motion_policy;
pub mod performance;
pub mod widget_session;
