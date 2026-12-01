//! Arranque y política del proceso de overlays; sin crear dispositivos gráficos.
pub mod capture;
pub mod capture_notice;
pub mod eficiencia;
pub mod host;
pub mod input_telemetry;
#[cfg(any(windows, test))]
mod monitores;
mod native_window;
pub mod options;
pub mod supervisor;
#[cfg(windows)]
mod topologia_windows;

mod calendar;
pub mod feed;
pub mod scene;

mod car_damage_numbers;
mod car_damage_visual;
mod delta;
mod delta_trace;
pub mod fastest_lap;
mod fuel;
mod head_to_head;
mod motion;
mod multiclass_relative;
pub mod pedals;
pub mod pedals_telemetry;
pub mod racing_flags;
mod radar;
pub mod recording_notice;
mod recording_notice_painter;
pub mod relative;
mod relative_eficiencia;
mod renderer;
mod session_alerts;
mod standings;
pub mod stats;
mod tower;
mod track_map;
pub mod track_weather;
pub mod vantare;
mod widget;

#[cfg(test)]
mod testdata;
