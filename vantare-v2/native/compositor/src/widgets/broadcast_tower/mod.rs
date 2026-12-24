//! Torre de posiciones: una tira de lado a lado con los primeros, por clases.
//! El cálculo es el de `vantare_domain::broadcast_tower`; aquí, los textos, los
//! sitios, los adelantamientos, el carrusel, la pausa y el dibujo.
use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::{Kind, Settings, broadcast_tower};

use super::{Definicion, Momento, Widget};
use crate::comun::obra::PAUSA;
use crate::comun::pausa::Foto;
use crate::receta::Carga;
use modelo::{Ajustes, Memoria};

mod carrusel;
mod diseno;
mod modelo;
#[cfg(all(test, windows))]
mod pruebas;
mod sitios;

pub const DEFINICION: Definicion = Definicion {
    tipo: Kind::BroadcastTower,
    nuevo: || Box::new(Torre::nuevo()),
    escenas: &[
        "broadcast-tower-default",
        "broadcast-tower-overtake-sequence",
        "standings-functional-pit",
    ],
};

struct Torre {
    ajustes: Ajustes,
    memoria: Memoria,
}

impl Torre {
    fn nuevo() -> Self {
        Self {
            ajustes: Ajustes::de(
                &broadcast_tower::Settings::default(),
                Preferences::default(),
            ),
            memoria: Memoria::default(),
        }
    }
}

impl Widget for Torre {
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences) {
        if let Settings::BroadcastTower(ajustes) = ajustes {
            self.memoria.recolocar();
            self.ajustes = Ajustes::de(ajustes, prefs);
        }
    }

    fn tamano(&self) -> (f32, f32) {
        (diseno::ANCHO, diseno::ALTO + PAUSA)
    }

    fn receta(&self, zoom: f32) -> Result<Carga, String> {
        diseno::diseno(&self.ajustes, zoom).cargar("torre", &[])
    }

    fn modelo(&mut self, foto: &dyn Foto, momento: Momento) -> Value {
        self.memoria.pintar(foto, &self.ajustes, momento)
    }

    fn sin_datos(&self, texto: &str) -> Value {
        modelo::modelo_de_texto(texto, &self.ajustes)
    }

    fn activo(&self) -> bool {
        self.memoria.activa()
    }
}
