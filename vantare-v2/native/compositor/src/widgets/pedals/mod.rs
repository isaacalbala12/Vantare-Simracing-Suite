//! Pedales: tres barras (embrague, freno y gas) con su porcentaje.
//! El cálculo es el de `vantare_domain::pedals`; aquí, el pico de frenada, la
//! pausa y el dibujo de los dos aspectos.
use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::look::Look;
use vantare_domain::widget_settings::{Kind, Settings, pedals};

use super::{Definicion, Momento, Widget};
use crate::comun::obra::PAUSA;
use crate::comun::pausa::Foto;
use crate::receta::Carga;
use modelo::{Ajustes, Memoria};

mod diseno;
mod eficiencia;
mod modelo;
#[cfg(all(test, windows))]
mod pruebas;

pub const DEFINICION: Definicion = Definicion {
    tipo: Kind::Pedals,
    nuevo: || Box::new(Pedales::nuevo()),
    escenas: &["pedals-default", "pedals-lap", "pedals-clutch"],
};

struct Pedales {
    ajustes: Ajustes,
    memoria: Memoria,
}

impl Pedales {
    fn nuevo() -> Self {
        Self {
            ajustes: Ajustes::de(&pedals::Settings::default(), Preferences::default()),
            memoria: Memoria::default(),
        }
    }
}

impl Widget for Pedales {
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences) {
        if let Settings::Pedals(ajustes) = ajustes {
            self.ajustes = Ajustes::de(ajustes, prefs);
        }
    }

    fn tamano(&self) -> (f32, f32) {
        (self.ajustes.ancho(), modelo::ALTO + PAUSA)
    }

    fn receta(&self, zoom: f32) -> Result<Carga, String> {
        let d = match self.ajustes.aspecto {
            Look::Vantare => diseno::diseno(&self.ajustes, zoom),
            Look::Eficiencia => eficiencia::diseno(&self.ajustes, zoom),
        };
        d.cargar("pedales", &[])
    }

    fn modelo(&mut self, foto: &dyn Foto, momento: Momento) -> Value {
        self.memoria
            .pintar(foto, &self.ajustes, momento.ahora, momento.zoom)
    }

    fn sin_datos(&self, texto: &str) -> Value {
        modelo::modelo_de_texto(texto, &self.ajustes)
    }
}
