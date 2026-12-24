//! Historial de delta: la diferencia con la vuelta de referencia a lo largo de la
//! vuelta (y la vuelta anterior, tenue) o, sin distancia, de los últimos segundos.
//! El cálculo y las historias son los de `vantare_domain::delta_trace`; aquí, las
//! trazas en el formato del motor y el dibujo.
use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::{Kind, Settings, delta_trace};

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
    tipo: Kind::DeltaTrace,
    nuevo: || Box::new(Historial::nuevo()),
    escenas: &[
        "delta-trace-default",
        "delta-vantare",
        "delta-vantare-carrera",
    ],
};

struct Historial {
    ajustes: Ajustes,
    memoria: Memoria,
}

impl Historial {
    fn nuevo() -> Self {
        Self {
            ajustes: Ajustes::de(&delta_trace::Settings::default(), Preferences::default()),
            memoria: Memoria::default(),
        }
    }
}

impl Widget for Historial {
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences) {
        if let Settings::DeltaTrace(ajustes) = ajustes {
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
            ("historial.receta.json", &receta),
            ("historial.sistema.json", &sistema),
            ("historial.modelo.json", contrato),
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
