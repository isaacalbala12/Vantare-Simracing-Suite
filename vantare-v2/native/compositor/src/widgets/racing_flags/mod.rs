//! Banderas: la bandera de la sesión o la sanción, con su placa y su aviso.
//! El cálculo es el de `vantare_domain::racing_flags`; aquí, los textos, la
//! pausa, lo que se hace con una bandera vieja y el dibujo.
use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::{Kind, Settings, racing_flags};

use super::{Definicion, Momento, Widget};
use crate::comun::obra::PAUSA;
use crate::comun::pausa::Foto;
use crate::receta::Carga;
use modelo::{Ajustes, Memoria};

mod diseno;
mod modelo;
#[cfg(all(test, windows))]
mod pruebas;

pub const DEFINICION: Definicion = Definicion {
    tipo: Kind::RacingFlags,
    nuevo: || Box::new(Banderas::nuevo()),
    escenas: &["racing-flags-default"],
};

struct Banderas {
    ajustes: Ajustes,
    memoria: Memoria,
}

impl Banderas {
    fn nuevo() -> Self {
        Self {
            ajustes: Ajustes::de(&racing_flags::Settings::default(), Preferences::default()),
            memoria: Memoria::default(),
        }
    }
}

impl Widget for Banderas {
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences) {
        if let Settings::RacingFlags(ajustes) = ajustes {
            self.ajustes = Ajustes::de(ajustes, prefs);
        }
    }

    fn tamano(&self) -> (f32, f32) {
        (diseno::ANCHO, diseno::ALTO + PAUSA)
    }

    fn receta(&self, zoom: f32) -> Result<Carga, String> {
        diseno::diseno(&self.ajustes, zoom).cargar("banderas", &[])
    }

    fn modelo(&mut self, foto: &dyn Foto, momento: Momento) -> Value {
        self.memoria.pintar(foto, &self.ajustes, momento.ahora)
    }

    fn sin_datos(&self, texto: &str) -> Value {
        modelo::modelo_de_texto(texto, &self.ajustes)
    }
}
