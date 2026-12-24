//! Relative multiclase: los coches de alrededor con su clase, y el tráfico más
//! rápido que se acerca. El cálculo es el de `vantare_domain::multiclass_relative`;
//! aquí, los textos, la pausa y el dibujo.
use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::{Kind, Settings, multiclass_relative};

use super::{Definicion, Momento, Widget};
use crate::comun::obra::{Diseno, PAUSA};
use crate::comun::pausa::Foto;
use crate::receta::{self, Carga};
use modelo::{Ajustes, Memoria};

#[cfg(all(test, windows))]
pub(super) mod ayuda;
mod diseno;
mod modelo;
#[cfg(all(test, windows))]
mod pruebas;

pub const DEFINICION: Definicion = Definicion {
    tipo: Kind::MulticlassRelative,
    nuevo: || Box::new(Multiclase::nuevo()),
    escenas: &[
        "multiclass-relative-default",
        "relative-functional-sequence",
        "relative-vantare-carrera",
    ],
};

struct Multiclase {
    ajustes: Ajustes,
    memoria: Memoria,
}

impl Multiclase {
    fn nuevo() -> Self {
        Self {
            ajustes: Ajustes::de(
                &multiclass_relative::Settings::default(),
                Preferences::default(),
            ),
            memoria: Memoria::default(),
        }
    }
}

impl Widget for Multiclase {
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences) {
        if let Settings::MulticlassRelative(ajustes) = ajustes {
            self.ajustes = Ajustes::de(ajustes, prefs);
        }
    }

    fn tamano(&self) -> (f32, f32) {
        (diseno::ANCHO, diseno::alto(&self.ajustes) + PAUSA)
    }

    fn receta(&self, zoom: f32) -> Result<Carga, String> {
        let Diseno {
            receta,
            sistema,
            contrato,
        } = diseno::diseno(&self.ajustes, zoom);
        receta::cargar_con_fuentes(
            ("multiclase.receta.json", &receta),
            ("multiclase.sistema.json", &sistema),
            ("multiclase.modelo.json", contrato),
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
