//! Cara a cara: tú y el rival de delante o de detrás, con la diferencia, el
//! ritmo y los sectores. El cálculo es el de `vantare_domain::head_to_head`;
//! aquí, los textos, la pausa y el dibujo.
use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::{Kind, Settings, head_to_head};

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
    tipo: Kind::HeadToHead,
    nuevo: || Box::new(CaraACara::nuevo()),
    escenas: &["head-to-head-default", "relative-vantare-carrera"],
};

struct CaraACara {
    ajustes: Ajustes,
    memoria: Memoria,
}

impl CaraACara {
    fn nuevo() -> Self {
        Self {
            ajustes: Ajustes::de(&head_to_head::Settings::default(), Preferences::default()),
            memoria: Memoria::default(),
        }
    }
}

impl Widget for CaraACara {
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences) {
        if let Settings::HeadToHead(ajustes) = ajustes {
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
            ("cara.receta.json", &receta),
            ("cara.sistema.json", &sistema),
            ("cara.modelo.json", contrato),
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
