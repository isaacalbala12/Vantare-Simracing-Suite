//! Tiempo en pista: temperaturas, viento, agua y lluvia de ahora, en tarjeta
//! horizontal o en columna. El cálculo es el de `vantare_domain::track_weather`;
//! aquí, los textos, la pausa y el dibujo.
use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::{Kind, Settings, track_weather};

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
    tipo: Kind::TrackWeather,
    nuevo: || Box::new(Tiempo::nuevo()),
    escenas: &["track-weather-default", "standings-vantare-carrera"],
};

struct Tiempo {
    ajustes: Ajustes,
    memoria: Memoria,
}

impl Tiempo {
    fn nuevo() -> Self {
        Self {
            ajustes: Ajustes::de(&track_weather::Settings::default(), Preferences::default()),
            memoria: Memoria::default(),
        }
    }
}

impl Widget for Tiempo {
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences) {
        if let Settings::TrackWeather(ajustes) = ajustes {
            self.ajustes = Ajustes::de(ajustes, prefs);
        }
    }

    fn tamano(&self) -> (f32, f32) {
        let (ancho, alto) = diseno::medidas(self.ajustes.vertical);
        (ancho, alto + PAUSA)
    }

    fn receta(&self, zoom: f32) -> Result<Carga, String> {
        let Diseno {
            receta,
            sistema,
            contrato,
        } = diseno::diseno(&self.ajustes, zoom);
        receta::cargar_con_fuentes(
            ("tiempo.receta.json", &receta),
            ("tiempo.sistema.json", &sistema),
            ("tiempo.modelo.json", contrato),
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
        self.memoria.pintar(foto, &self.ajustes, momento)
    }

    fn sin_datos(&self, texto: &str) -> Value {
        modelo::modelo_de_texto(texto, &self.ajustes)
    }
}
