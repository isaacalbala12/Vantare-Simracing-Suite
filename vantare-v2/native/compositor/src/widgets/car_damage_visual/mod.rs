//! Daños del coche: la silueta con sus zonas, o las cifras.
//! El cálculo es el de `vantare_domain::car_damage_visual`; aquí, los textos, la
//! pausa y el dibujo. La tecla que alterna la vista es del programa actual.
use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::{Kind, Settings, car_damage_visual};

use super::{Definicion, Momento, Widget};
use crate::comun::obra::{Diseno, PAUSA};
use crate::comun::pausa::Foto;
use crate::receta::{self, Carga};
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
    ajustes: Ajustes,
    memoria: Memoria,
}

impl Danos {
    fn nuevo() -> Self {
        Self {
            ajustes: Ajustes::de(
                &car_damage_visual::Settings::default(),
                Preferences::default(),
            ),
            memoria: Memoria::default(),
        }
    }
}

impl Widget for Danos {
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences) {
        if let Settings::CarDamageVisual(ajustes) = ajustes {
            self.ajustes = Ajustes::de(ajustes, prefs);
        }
    }

    fn tamano(&self) -> (f32, f32) {
        (diseno::ANCHO, diseno::ALTO + PAUSA)
    }

    fn receta(&self, zoom: f32) -> Result<Carga, String> {
        let Diseno {
            receta,
            sistema,
            contrato,
        } = diseno::diseno(&self.ajustes, zoom);
        receta::cargar_con_fuentes(
            ("danos.receta.json", &receta),
            ("danos.sistema.json", &sistema),
            ("danos.modelo.json", contrato),
            &["Inter", "Rajdhani", "Space Mono"],
        )
        .map_err(|errores| {
            errores
                .iter()
                .map(ToString::to_string)
                .collect::<Vec<_>>()
                .join("\n")
        })
    }

    fn modelo(&mut self, foto: &dyn Foto, momento: Momento) -> Value {
        self.memoria.pintar(foto, &self.ajustes, momento.ahora)
    }

    fn sin_datos(&self, texto: &str) -> Value {
        modelo::modelo_de_texto(texto, &self.ajustes)
    }
}
