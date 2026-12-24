//! Daños del coche: la silueta con sus zonas, o las cifras.
//! El cálculo es el de `vantare_domain::car_damage_visual`; aquí, los textos, la
//! pausa y el dibujo. La tecla que alterna la vista es del programa actual.
use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::car_damage_visual::Settings as Opciones;
use vantare_domain::widget_settings::{Kind, Settings};

use super::{Definicion, Momento, Widget};
use crate::comun::obra::PAUSA;
use crate::comun::pausa::Foto;
use crate::receta::Carga;
use modelo::{Ajustes, Memoria};

mod diseno;
mod modelo;
#[cfg(all(test, windows))]
mod pruebas;

pub const DEFINICION: Definicion = Definicion {
    tipo: Kind::CarDamageVisual,
    nuevo: || Box::new(Danos::nuevo()),
    escenas: &["car-damage-visual-default"],
};

struct Danos {
    /// Los que guardó el usuario y los de ahora: su tecla cambia la vista sin guardar.
    pedidos: Opciones,
    opciones: Opciones,
    /// La tecla sigue abajo.
    abajo: bool,
    ajustes: Ajustes,
    memoria: Memoria,
}

impl Danos {
    fn nuevo() -> Self {
        Self {
            pedidos: Opciones::default(),
            opciones: Opciones::default(),
            abajo: false,
            ajustes: Ajustes::de(&Opciones::default(), Preferences::default()),
            memoria: Memoria::default(),
        }
    }
}

impl Widget for Danos {
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences) {
        if let Settings::CarDamageVisual(ajustes) = ajustes {
            let nuevos = ajustes.normalized();
            if nuevos != self.pedidos {
                self.opciones.clone_from(&nuevos);
                self.pedidos = nuevos;
            }
            self.ajustes = Ajustes::de(&self.opciones, prefs);
        }
    }

    fn tamano(&self) -> (f32, f32) {
        (diseno::ANCHO, diseno::ALTO + PAUSA)
    }

    fn receta(&self, zoom: f32) -> Result<Carga, String> {
        diseno::diseno(&self.ajustes, zoom).cargar("danos", &[])
    }

    fn version_de_receta(&self) -> usize {
        usize::from(self.ajustes.cifras)
    }

    /// Una vez por pulsación, como `handle_shortcut` del programa actual.
    fn tecla(&mut self, pulsada: &dyn Fn(&str) -> bool) -> Option<bool> {
        if self.pedidos.toggle_key.is_empty() {
            return None;
        }
        let abajo = pulsada(&self.pedidos.toggle_key);
        let cambia = abajo && !self.abajo;
        self.abajo = abajo;
        if cambia {
            self.opciones.toggle_view();
            self.ajustes = Ajustes::de(&self.opciones, self.ajustes.prefs);
        }
        Some(cambia)
    }

    fn modelo(&mut self, foto: &dyn Foto, momento: Momento) -> Value {
        self.memoria.pintar(foto, &self.ajustes, momento.ahora)
    }

    fn sin_datos(&self, texto: &str) -> Value {
        modelo::modelo_de_texto(texto, &self.ajustes)
    }
}
