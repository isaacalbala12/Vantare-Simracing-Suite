//! Lo que las pantallas del Ingeniero ven de él. Lo sirve el anfitrión en Go.
use serde::{Deserialize, Serialize};
#[cfg(any(test, feature = "bindings"))]
use ts_rs::TS;

/// Idiomas con voz propia; elegir voz es elegir idioma.
#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
pub enum EngineerLocale {
    #[default]
    #[serde(rename = "es")]
    Es,
    #[serde(rename = "en")]
    En,
    #[serde(rename = "it")]
    It,
    #[serde(rename = "pt-BR")]
    PtBr,
}
impl EngineerLocale {
    pub const ALL: [Self; 4] = [Self::Es, Self::En, Self::It, Self::PtBr];
}

/// Los tipos de aviso que tienen frases.
#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum EngineerFamily {
    Spotter,
    Flags,
    Fuel,
    Pitstops,
    Laps,
}
impl EngineerFamily {
    pub const ALL: [Self; 5] = [
        Self::Spotter,
        Self::Flags,
        Self::Fuel,
        Self::Pitstops,
        Self::Laps,
    ];
}

/// Cuánto habla. `High` se guarda, pero hoy deja pasar lo mismo que `Normal`.
#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum EngineerChatter {
    Low,
    Normal,
    High,
}
impl EngineerChatter {
    pub const ALL: [Self; 3] = [Self::Low, Self::Normal, Self::High];
}

/// Lo que se cambia desde la pantalla.
#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
// Un interruptor por tipo de aviso.
#[allow(clippy::struct_excessive_bools)]
pub struct EngineerPrefs {
    pub enabled: bool,
    pub locale: EngineerLocale,
    /// 0 a 100; 0 es solo escrito.
    pub volume: u8,
    /// Ruido de fondo de la radio, 0 a 100.
    pub radio_noise: u8,
    pub chatter: EngineerChatter,
    /// Vacía es sin tecla.
    pub mute_key: String,
    pub spotter: bool,
    pub flags: bool,
    pub fuel: bool,
    pub pitstops: bool,
    pub laps: bool,
}

#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum EngineerKeyState {
    None,
    Waiting,
    Registered,
    InUse,
    Invalid,
    Failed,
}

/// La frase que toca «Oír» en cada tipo, en el idioma elegido.
#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct EngineerPhrase {
    pub family: EngineerFamily,
    pub intent: String,
    pub text: String,
}

#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
// Cada uno es un hecho distinto de la pantalla.
#[allow(clippy::struct_excessive_bools)]
pub struct EngineerView {
    /// Lo que se leyó; al guardar se devuelve tal cual.
    pub revision: String,
    /// El archivo está roto: se enseñan los de fábrica y guardar lo sustituye.
    pub unreadable: bool,
    pub settings: EngineerPrefs,
    /// El Ingeniero ha dado señales hace poco.
    pub running: bool,
    /// Encendido, con derecho y aún sin señales. Encendido y ni esto ni
    /// `running`: no arranca.
    pub starting: bool,
    pub muted: bool,
    pub key_state: EngineerKeyState,
    /// Idiomas sin su voz completa en este PC.
    pub missing_voices: Vec<EngineerLocale>,
    pub phrases: Vec<EngineerPhrase>,
}

/// Por qué no se guardó la tecla elegida.
#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "reason", rename_all = "camelCase", deny_unknown_fields)]
pub enum EngineerKeyRejection {
    Invalid,
    Profile { name: String },
    Windows,
}

#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum EngineerPreviewResult {
    Played,
    NoAccess,
    Disabled,
    VolumeZero,
    Muted,
    Busy,
    Old,
    UnknownIntent,
    Missing,
    Failed,
    NotRunning,
    NoAnswer,
}

#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum EngineerRaceKind {
    Practice,
    Qualifying,
    Race,
    Other,
    Unknown,
}

/// Una sesión guardada.
#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct EngineerRace {
    pub id: String,
    /// Vacío si no se supo.
    pub track: String,
    pub kind: EngineerRaceKind,
    #[cfg_attr(any(test, feature = "bindings"), ts(type = "number"))]
    pub started_ms: u64,
    pub alerts: u32,
    pub voiced: u32,
    /// Puede faltar algún aviso: líneas rotas, perdidas o tope de tamaño.
    pub incomplete: bool,
}

/// Cómo salió un aviso. «Con voz» es que Windows aceptó empezar el sonido.
#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum EngineerSound {
    Voice,
    Text,
    Muted,
}

#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct EngineerAlert {
    /// Reloj de la sesión, en segundos.
    pub clock_s: Option<u32>,
    pub lap: Option<u32>,
    pub family: EngineerFamily,
    pub text: String,
    pub sound: EngineerSound,
}

/// Un rato sin Ingeniero: del último aviso a su reinicio.
#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct EngineerGap {
    pub from_s: u32,
    pub to_s: u32,
}

#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct EngineerRaceDetail {
    pub race: EngineerRace,
    pub alerts: Vec<EngineerAlert>,
    pub gaps: Vec<EngineerGap>,
}
