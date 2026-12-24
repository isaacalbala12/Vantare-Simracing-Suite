//! Los widgets del motor, uno por carpeta (#3048). Cómo añadir uno: `LEEME.md`.
//!
//! Un widget no sabe de ventanas, permisos, pantallas ni relevo: recibe la foto
//! y devuelve su modelo. Lo demás lo pone `crate::anfitrion`, igual para todos.
use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::session_alerts::{CalendarInput, Tone};
use vantare_domain::widget_settings::{Kind, Settings};

use crate::comun::pausa::Foto;
use crate::receta::Carga;

pub mod car_damage_visual;
pub mod delta;
pub mod delta_trace;
pub mod fastest_lap;
pub mod fuel_strategy;
pub mod input_telemetry;
pub mod pedals;
pub mod pedals_telemetry;
#[cfg(all(test, windows))]
mod pruebas;
pub mod racing_flags;
pub mod radar;
pub mod relative;
pub mod session_alerts;
pub mod standings;
pub mod track_map;
pub mod track_weather;

/// Lo que cambia de una llamada a otra sin ser del usuario ni de la foto.
#[derive(Clone, Copy, Debug)]
pub struct Momento {
    /// Segundos de un reloj que solo avanza.
    pub ahora: f64,
    /// Tamaño elegido respecto al natural, el mismo que recibe `receta`.
    pub zoom: f32,
    /// Movimiento reducido: sin destellos.
    pub reducido: bool,
}

/// Un pitido que pide un widget. Lo toca el anfitrión, y solo si el programa
/// actual no lo ha tocado ya.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Sonido {
    /// La misma para el mismo aviso en los dos programas.
    pub clave: String,
    pub tono: Tone,
    /// De 1 a 100.
    pub volumen: u8,
}

/// Un widget de una instancia de la disposición. Si entra en pánico, el
/// anfitrión lo apaga hasta que cambien sus ajustes. Para olvidar todo (se
/// pierden los permisos, la demostración vuelve a empezar) se crea otro.
pub trait Widget {
    /// Los ajustes del usuario: al nacer y cada vez que cambian. Lo que recuerde
    /// (la tabla de la pausa) sigue valiendo.
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences);
    /// Ancho y alto naturales en puntos, con el hueco del aviso de pausa.
    fn tamano(&self) -> (f32, f32);
    /// El diseño para los ajustes de ahora, ya validado.
    fn receta(&self, zoom: f32) -> Result<Carga, String>;
    /// El modelo de esta foto. El anfitrión pone después `en_garaje`.
    fn modelo(&mut self, foto: &dyn Foto, momento: Momento) -> Value;
    /// El modelo sin datos, con un texto: «Esperando al simulador», sin acceso.
    fn sin_datos(&self, texto: &str) -> Value;
    /// Algo caduca sin foto nueva (destellos, pulso): se le vuelve a pedir el
    /// modelo cuatro veces por segundo.
    fn activo(&self) -> bool {
        false
    }
    /// Las carreras del calendario, con su hora en milisegundos del reloj de
    /// `Momento::ahora`. Dice si hay que volver a pedir el modelo.
    fn agenda(&mut self, _carreras: &[CalendarInput], _ahora: f64) -> bool {
        false
    }
    /// Lo que tiene que sonar desde la última vez que se preguntó.
    fn sonidos(&mut self) -> Vec<Sonido> {
        Vec::new()
    }
}

/// La línea de registro de un widget.
pub struct Definicion {
    pub tipo: Kind,
    /// Recién creado; el anfitrión llama a `ajustar` antes que a nada.
    pub nuevo: fn() -> Box<dyn Widget>,
    /// Sus escenas en `native/ui/fixtures`, sin `.scene.json`.
    pub escenas: &'static [&'static str],
}

static TODOS: &[Definicion] = &[
    relative::DEFINICION,
    delta::DEFINICION,
    fuel_strategy::DEFINICION,
    pedals::DEFINICION,
    racing_flags::DEFINICION,
    car_damage_visual::DEFINICION,
    radar::DEFINICION,
    standings::DEFINICION,
    input_telemetry::DEFINICION,
    delta_trace::DEFINICION,
    track_map::DEFINICION,
    pedals_telemetry::DEFINICION,
    track_weather::DEFINICION,
    fastest_lap::DEFINICION,
    session_alerts::DEFINICION,
];

pub fn todos() -> &'static [Definicion] {
    TODOS
}

pub fn definicion(tipo: Kind) -> Option<&'static Definicion> {
    TODOS.iter().find(|d| d.tipo == tipo)
}
