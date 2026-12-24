//! Mapa del circuito: el trazado y los coches vistos desde arriba.
//! La proyección es la de `vantare_domain::track_map`; aquí, de dónde sale el
//! trazado, los rótulos, la pausa y el dibujo.
//!
//! El núcleo no publica aún la geometría de ningún circuito: como en el programa
//! actual, solo hay trazado en la demostración y en carrera dice «PISTA SIN MAPA».
use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::{Kind, Settings, track_map};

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
    tipo: Kind::TrackMap,
    nuevo: || Box::new(Mapa::nuevo()),
    escenas: &["track-map-default", "radar-nearby-traffic"],
};

struct Mapa {
    ajustes: Ajustes,
    memoria: Memoria,
}

impl Mapa {
    fn nuevo() -> Self {
        Self {
            ajustes: Ajustes::de(&track_map::Settings::default(), Preferences::default()),
            memoria: Memoria::default(),
        }
    }
}

impl Widget for Mapa {
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences) {
        if let Settings::TrackMap(ajustes) = ajustes {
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
            ("mapa.receta.json", &receta),
            ("mapa.sistema.json", &sistema),
            ("mapa.modelo.json", contrato),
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
        let trazado = modelo::trazado(foto);
        self.memoria
            .pintar(foto, trazado.as_ref(), &self.ajustes, momento)
    }

    fn sin_datos(&self, texto: &str) -> Value {
        modelo::modelo_de_texto(texto, &self.ajustes)
    }
}
