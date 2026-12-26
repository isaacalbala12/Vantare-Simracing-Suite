//! El Relative. Su modelo y su diseño son los de `vantare-relativo`
//! (`crate::datos`) mientras ese programa exista.
use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::{Kind, Settings, relative};

use super::{Definicion, Momento, Widget};
use crate::comun::pausa::Foto;
use crate::datos::modelo::{Ajustes, Memoria, modelo_de_texto};
use crate::datos::{diseno, recursos};
use crate::receta::Carga;

#[cfg(all(test, windows))]
mod pruebas;

pub const DEFINICION: Definicion = Definicion {
    tipo: Kind::Relative,
    nuevo: || Box::new(Relative::nuevo()),
    escenas: &[
        "relative-default",
        "relative-functional-sequence",
        "relative-vantare",
        "relative-vantare-carrera",
    ],
};

struct Relative {
    ajustes: Ajustes,
    memoria: Memoria,
}

impl Relative {
    fn nuevo() -> Self {
        Self {
            ajustes: Ajustes::de(&relative::Settings::default(), Preferences::default()),
            memoria: Memoria::default(),
        }
    }
}

impl Widget for Relative {
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences) {
        if let Settings::Relative(ajustes) = ajustes {
            self.ajustes = Ajustes::de(ajustes, prefs);
        }
    }

    fn tamano(&self) -> (f32, f32) {
        (
            diseno::ancho(&self.ajustes),
            diseno::alto(&self.ajustes) + diseno::PAUSA,
        )
    }

    fn receta(&self, zoom: f32) -> Result<Carga, String> {
        recursos::receta_de(&self.ajustes, zoom)
    }

    fn modelo(&mut self, foto: &dyn Foto, momento: Momento) -> Value {
        self.ajustes.zoom = momento.zoom;
        self.memoria.reducida = momento.reducido;
        self.memoria.pintar(foto, &self.ajustes, momento.ahora)
    }

    fn sin_datos(&self, texto: &str) -> Value {
        modelo_de_texto(texto, &self.ajustes)
    }

    fn activo(&self) -> bool {
        self.memoria.activa()
    }
}
