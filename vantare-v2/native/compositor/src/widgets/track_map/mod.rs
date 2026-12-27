//! Mapa del circuito: el trazado y los coches vistos desde arriba.
//! La proyección es la de `vantare_domain::track_map`; aquí, de dónde sale el
//! trazado, los rótulos, la pausa y el dibujo.
//!
//! El núcleo no publica la geometría de ningún circuito: la pone `pistas`, que trae
//! los de LMU y aprende los demás con una vuelta.
use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::track_map::Geometry;
use vantare_domain::widget_settings::{Kind, Settings, track_map};

use super::{Definicion, Momento, Widget};
use crate::comun::obra::PAUSA;
use crate::comun::pausa::Foto;
use crate::receta::Carga;
use modelo::{Ajustes, Memoria};
use pistas::Pistas;

mod diseno;
mod modelo;
mod pistas;
#[cfg(all(test, windows))]
mod pruebas;

pub const DEFINICION: Definicion = Definicion {
    tipo: Kind::TrackMap,
    nuevo: || Box::new(Mapa::nuevo()),
    escenas: &["track-map-default", "radar-nearby-traffic"],
};

struct Mapa {
    ajustes: Ajustes,
    memoria: Memoria,
    pistas: Pistas,
}

impl Mapa {
    fn nuevo() -> Self {
        Self {
            ajustes: Ajustes::de(&track_map::Settings::default(), Preferences::default()),
            memoria: Memoria::default(),
            pistas: Pistas::default(),
        }
    }
}

impl Widget for Mapa {
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences) {
        if let Settings::TrackMap(ajustes) = ajustes {
            self.ajustes = Ajustes::de(ajustes, prefs);
        }
    }

    fn tamano(&self) -> (f32, f32) {
        (diseno::ANCHO, diseno::ALTO + PAUSA)
    }

    fn receta(&self, zoom: f32) -> Result<Carga, String> {
        diseno::diseno(&self.ajustes, zoom).cargar("mapa", &[])
    }

    fn modelo(&mut self, foto: &dyn Foto, momento: Momento) -> Value {
        let demo = modelo::de_la_demo(foto);
        let trazado = if demo.is_some() {
            demo
        } else {
            let (puntos, espera) = self.pistas.mirar(foto, momento.ahora);
            self.memoria.espera = espera;
            // `mirar` ya ha comprobado que es el circuito de esta foto.
            let nombre = foto.state.session.track_name.last_known();
            puntos.zip(nombre).map(|(points_m, nombre)| Geometry {
                track_name: nombre.trim(),
                label: nombre,
                points_m,
                synthetic: false,
            })
        };
        self.memoria
            .pintar(foto, trazado.as_ref(), &self.ajustes, momento)
    }

    fn sin_datos(&self, texto: &str) -> Value {
        modelo::modelo_de_texto(texto, &self.ajustes)
    }
}
