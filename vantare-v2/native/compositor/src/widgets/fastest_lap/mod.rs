//! Vuelta rápida: un aviso de unos segundos cuando cae el mejor tiempo de tu
//! clase o el tuyo. Las reglas son las de `vantare_domain::fastest_lap`; aquí,
//! cuánto dura, los textos y el dibujo.
use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::{Kind, Settings, fastest_lap};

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
    tipo: Kind::FastestLap,
    nuevo: || Box::new(VueltaRapida::nueva()),
    escenas: &["fastest-lap-alert", "fastest-lap-default"],
};

struct VueltaRapida {
    ajustes: Ajustes,
    memoria: Memoria,
}

impl VueltaRapida {
    fn nueva() -> Self {
        Self {
            ajustes: Ajustes::de(&fastest_lap::Settings::default(), Preferences::default()),
            memoria: Memoria::default(),
        }
    }
}

impl Widget for VueltaRapida {
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences) {
        if let Settings::FastestLap(ajustes) = ajustes {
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
        } = diseno::diseno(zoom);
        receta::cargar_con_fuentes(
            ("vuelta.receta.json", &receta),
            ("vuelta.sistema.json", &sistema),
            ("vuelta.modelo.json", contrato),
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
        modelo::modelo_de_texto(texto)
    }

    fn activo(&self) -> bool {
        self.memoria.queda_algo()
    }
}
