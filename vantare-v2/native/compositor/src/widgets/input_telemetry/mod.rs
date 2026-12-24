//! Telemetría de entrada: la traza de los pedales de los últimos segundos, sus
//! barras, la marcha, las revoluciones y la velocidad.
//! El cálculo y la historia son los de `vantare_domain::input_telemetry`; aquí,
//! la traza en el formato del motor, el movimiento de las barras y el dibujo.
use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::{Kind, Settings, input_telemetry};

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
    tipo: Kind::InputTelemetry,
    nuevo: || Box::new(Telemetria::nuevo()),
    escenas: &["input-telemetry-default", "pedals-lap", "pedals-clutch"],
};

struct Telemetria {
    ajustes: Ajustes,
    memoria: Memoria,
}

impl Telemetria {
    fn nuevo() -> Self {
        Self {
            ajustes: Ajustes::de(
                &input_telemetry::Settings::default(),
                Preferences::default(),
            ),
            memoria: Memoria::default(),
        }
    }
}

impl Widget for Telemetria {
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences) {
        if let Settings::InputTelemetry(ajustes) = ajustes {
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
            ("telemetria.receta.json", &receta),
            ("telemetria.sistema.json", &sistema),
            ("telemetria.modelo.json", contrato),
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

    /// Una barra a medio camino llega a su sitio aunque no vengan más fotos.
    fn activo(&self) -> bool {
        self.memoria.en_movimiento()
    }
}
