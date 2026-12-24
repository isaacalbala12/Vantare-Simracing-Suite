//! Los widgets del motor, uno por carpeta (#3048). Cómo añadir uno: `LEEME.md`.
//!
//! Un widget no sabe de ventanas, permisos, pantallas ni relevo: recibe la foto
//! y devuelve su modelo. Lo demás lo pone `crate::anfitrion`, igual para todos.
use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::{Kind, Settings};

use crate::comun::pausa::Foto;
use crate::receta::Carga;

pub mod broadcast_tower;
pub mod car_damage_visual;
pub mod delta;
pub mod delta_trace;
pub mod fuel_strategy;
pub mod head_to_head;
pub mod input_telemetry;
pub mod multiclass_relative;
pub mod pedals;
pub mod pedals_telemetry;
#[cfg(all(test, windows))]
mod pruebas;
pub mod racing_flags;
pub mod radar;
pub mod relative;
pub mod standings;
pub mod track_map;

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
    /// Cambia cuando la receta de antes ya no vale para el último modelo (otras
    /// columnas con otra sesión): el anfitrión la vuelve a pedir. Que se quede
    /// quieta en marcha: rehacerla corta los movimientos.
    fn version_de_receta(&self) -> usize {
        0
    }
    /// El modelo de esta foto. El anfitrión pone después `en_garaje`.
    fn modelo(&mut self, foto: &dyn Foto, momento: Momento) -> Value;
    /// El modelo sin datos, con un texto: «Esperando al simulador», sin acceso.
    fn sin_datos(&self, texto: &str) -> Value;
    /// Algo caduca sin foto nueva (destellos, pulso): se le vuelve a pedir el
    /// modelo cuatro veces por segundo.
    fn activo(&self) -> bool {
        false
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
    broadcast_tower::DEFINICION,
    car_damage_visual::DEFINICION,
    delta::DEFINICION,
    delta_trace::DEFINICION,
    fuel_strategy::DEFINICION,
    head_to_head::DEFINICION,
    input_telemetry::DEFINICION,
    multiclass_relative::DEFINICION,
    pedals::DEFINICION,
    pedals_telemetry::DEFINICION,
    racing_flags::DEFINICION,
    radar::DEFINICION,
    relative::DEFINICION,
    standings::DEFINICION,
    track_map::DEFINICION,
];

pub fn todos() -> &'static [Definicion] {
    TODOS
}

pub fn definicion(tipo: Kind) -> Option<&'static Definicion> {
    TODOS.iter().find(|d| d.tipo == tipo)
}
