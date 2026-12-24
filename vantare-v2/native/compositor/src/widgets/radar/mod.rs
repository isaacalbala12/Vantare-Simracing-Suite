//! Radar: los coches de alrededor vistos desde arriba, 8 puntos por metro.
//! El cálculo es el de `vantare_domain::radar`; aquí, los sitios en píxeles, la
//! frase, la pausa y el dibujo.
use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::{Kind, Settings, radar};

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
    tipo: Kind::Radar,
    nuevo: || Box::new(Radar::nuevo()),
    escenas: &["radar-default", "radar-nearby-traffic"],
};

struct Radar {
    ajustes: Ajustes,
    memoria: Memoria,
}

impl Radar {
    fn nuevo() -> Self {
        Self {
            ajustes: Ajustes::de(&radar::Settings::default(), Preferences::default()),
            memoria: Memoria::default(),
        }
    }
}

impl Widget for Radar {
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences) {
        if let Settings::Radar(ajustes) = ajustes {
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
            ("radar.receta.json", &receta),
            ("radar.sistema.json", &sistema),
            ("radar.modelo.json", contrato),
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
        self.memoria
            .pintar(foto, &self.ajustes, momento.ahora, momento.zoom)
    }

    fn sin_datos(&self, texto: &str) -> Value {
        modelo::modelo_de_texto(texto, &self.ajustes)
    }
}
