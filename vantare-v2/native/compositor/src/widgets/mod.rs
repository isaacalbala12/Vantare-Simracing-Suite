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

pub mod broadcast_tower;
pub mod car_damage_visual;
pub mod delta;
pub mod delta_trace;
pub mod fastest_lap;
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

/// Un aviso ya dado. Lo recuerda el anfitrión para quien sustituya al widget que
/// lo dio (al perder y recuperar los permisos nace otro): así no se repite.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Dado {
    /// Qué aviso.
    pub aviso: String,
    /// La hora a la que se refiere, en milisegundos de `Momento::ahora`. Dice de
    /// qué sesión es aunque el núcleo se haya reiniciado y la numere de nuevo.
    pub hora: u64,
}

/// Un widget de una instancia de la disposición. Si entra en pánico, el
/// anfitrión lo apaga hasta que cambien sus ajustes. Para olvidar todo (se
/// pierden los permisos, la demostración vuelve a empezar) se crea otro.
pub trait Widget {
    /// Los ajustes del usuario: al nacer y cada vez que cambian. Lo que recuerde
    /// (la tabla de la pausa) sigue valiendo.
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences);
    /// Si el derecho del usuario incluye lo de pago. Lo dice el anfitrión, nunca
    /// los ajustes, y sin decirlo es que no. Solo lo mira quien tiene una parte
    /// gratis. Dice si cambia lo que se ve.
    fn completar(&mut self, _completo: bool) -> bool {
        false
    }
    /// Ancho y alto naturales en puntos, con el hueco del aviso de pausa.
    fn tamano(&self) -> (f32, f32);
    /// Lo que, de `tamano`, cuelga al lado de lo que el usuario ha colocado:
    /// un desplegable. La ventana lo incluye; su sitio y su escala, no.
    fn colgante(&self) -> f32 {
        0.0
    }
    /// La caja del Hub a la que se refieren los tamaños guardados, si no es la
    /// de `tamano`: en ella, el 100 %.
    fn caja_del_hub(&self) -> Option<(f32, f32)> {
        None
    }
    /// Hacia qué lado cuelga: a la izquierda si a la derecha no cabe.
    fn lado(&mut self, _izquierda: bool) {}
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
    /// Si tiene una tecla de función elegida, la mira y dice si ha cambiado su
    /// vista. Solo se le pregunta mientras se ve y lo pinta este programa.
    fn tecla(&mut self, _pulsada: &dyn Fn(&str) -> bool) -> Option<bool> {
        None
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
    /// Los avisos que ha dado desde la última vez que se preguntó.
    fn dados(&mut self) -> Vec<Dado> {
        Vec::new()
    }
    /// Recién nacido: los que dio el widget de antes.
    fn recordar(&mut self, _dados: &[Dado]) {}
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
    fastest_lap::DEFINICION,
    fuel_strategy::DEFINICION,
    head_to_head::DEFINICION,
    input_telemetry::DEFINICION,
    multiclass_relative::DEFINICION,
    pedals::DEFINICION,
    pedals_telemetry::DEFINICION,
    racing_flags::DEFINICION,
    radar::DEFINICION,
    relative::DEFINICION,
    session_alerts::DEFINICION,
    standings::DEFINICION,
    track_map::DEFINICION,
    track_weather::DEFINICION,
];

pub fn todos() -> &'static [Definicion] {
    TODOS
}

pub fn definicion(tipo: Kind) -> Option<&'static Definicion> {
    TODOS.iter().find(|d| d.tipo == tipo)
}
