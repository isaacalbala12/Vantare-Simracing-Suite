//! El Delta: diferencia con la referencia y su barra. El cálculo es el del
//! dominio (`vantare_domain::delta`); aquí, lo que recuerda entre fotos
//! (`movimiento`), los textos (`modelo`) y el dibujo de sus dos aspectos.
use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::look::Look;
use vantare_domain::widget_settings::{Kind, Settings, delta};

use super::{Definicion, Momento, Widget};
use crate::comun::pausa::Foto;
use crate::receta::{self, Carga};

mod diseno;
mod eficiencia;
mod modelo;
mod movimiento;
#[cfg(all(test, windows))]
mod pruebas;

use modelo::{Ajustes, Memoria};

pub const DEFINICION: Definicion = Definicion {
    tipo: Kind::Delta,
    nuevo: || Box::new(Delta::nuevo()),
    escenas: &[
        "delta-default",
        "delta-cross-zero",
        "delta-new-best",
        "delta-vantare",
        "delta-vantare-carrera",
    ],
};

struct Delta {
    ajustes: Ajustes,
    memoria: Memoria,
}

impl Delta {
    fn nuevo() -> Self {
        Self {
            ajustes: Ajustes::de(&delta::Settings::default(), Preferences::default()),
            memoria: Memoria::default(),
        }
    }
}

impl Widget for Delta {
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences) {
        if let Settings::Delta(ajustes) = ajustes {
            self.ajustes = Ajustes::de(ajustes, prefs);
        }
    }

    fn tamano(&self) -> (f32, f32) {
        match self.ajustes.aspecto {
            Look::Eficiencia => eficiencia::TAMANO,
            Look::Vantare => diseno::tamano(&self.ajustes),
        }
    }

    fn receta(&self, zoom: f32) -> Result<Carga, String> {
        let d = match self.ajustes.aspecto {
            Look::Eficiencia => eficiencia::diseno(&self.ajustes, zoom),
            Look::Vantare => diseno::diseno(&self.ajustes, zoom),
        };
        receta::cargar_con_fuentes(
            ("delta.receta.json", &d.receta),
            ("delta.sistema.json", &d.sistema),
            ("delta.modelo.json", d.contrato),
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
        modelo::de_texto(texto, &self.ajustes)
    }

    fn activo(&self) -> bool {
        self.memoria.activa()
    }
}
