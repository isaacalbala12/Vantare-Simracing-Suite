//! Telemetría de pedales: marcha, velocidad, una barra por pedal y el volante,
//! que gira. El cálculo es el de `vantare_domain::pedals_telemetry`; aquí, el
//! movimiento de las barras, la pausa, el dibujo y la imagen de cada volante.
use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::{Kind, Settings, pedals_telemetry};

use super::{Definicion, Momento, Widget};
use crate::comun::obra::{Diseno, PAUSA};
use crate::comun::pausa::Foto;
use crate::receta::{self, Carga};
use modelo::{Ajustes, Memoria};

mod diseno;
mod modelo;
#[cfg(all(test, windows))]
mod pruebas;
mod volantes;

pub const DEFINICION: Definicion = Definicion {
    tipo: Kind::PedalsTelemetry,
    nuevo: || Box::new(Instrumentos::nuevo()),
    escenas: &["pedals-telemetry-default", "pedals-lap", "pedals-clutch"],
};

struct Instrumentos {
    ajustes: Ajustes,
    memoria: Memoria,
}

impl Instrumentos {
    fn nuevo() -> Self {
        Self {
            ajustes: Ajustes::de(
                &pedals_telemetry::Settings::default(),
                Preferences::default(),
            ),
            memoria: Memoria::default(),
        }
    }
}

impl Widget for Instrumentos {
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences) {
        if let Settings::PedalsTelemetry(ajustes) = ajustes {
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
        receta::cargar_con_recursos(
            ("instrumentos.receta.json", &receta),
            ("instrumentos.sistema.json", &sistema),
            ("instrumentos.modelo.json", contrato),
            &["Inter", "Rajdhani", "Space Mono"],
            &[("volante", volantes::svg(self.ajustes.volante()))],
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

    /// Una barra a medio camino llega a su sitio aunque no vengan más fotos.
    fn activo(&self) -> bool {
        self.memoria.en_movimiento()
    }
}
