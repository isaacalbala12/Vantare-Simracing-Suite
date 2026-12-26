//! Daños del coche: su foto con el marco de ocho tramos y, al recibir un golpe,
//! un desplegable con las cifras.
use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::car_damage_visual::Settings as Opciones;
use vantare_domain::widget_settings::{Kind, Settings};

use super::{Definicion, Momento, Widget};
use crate::comun::obra::PAUSA;
use crate::comun::pausa::Foto;
use crate::receta::Carga;
use foto::{Cargador, Lector};
use modelo::{Ajustes, Memoria};

mod diseno;
mod foto;
mod modelo;
#[cfg(all(test, windows))]
mod pruebas;

pub const DEFINICION: Definicion = Definicion {
    tipo: Kind::CarDamageVisual,
    nuevo: || Box::new(Danos::nuevo(lector())),
    escenas: &["car-damage-visual-default"],
};

/// En las pruebas, un coche inventado: nunca la instalación de quien las corre.
fn lector() -> Lector {
    #[cfg(not(test))]
    return foto::del_juego;
    #[cfg(test)]
    return |_| Some(inventada());
}

/// Un coche que no existe: un rectángulo de dos colores.
#[cfg(test)]
fn inventada() -> foto::Foto {
    let (ancho, alto) = (180_u32, 440_u32);
    let bgra = (0..alto)
        .flat_map(|y| {
            let color = if (150..230).contains(&y) {
                [40, 40, 40, 255]
            } else {
                [200, 120, 30, 255]
            };
            std::iter::repeat_n(color, ancho as usize)
        })
        .flatten()
        .collect();
    foto::Foto { ancho, alto, bgra }
}

struct Danos {
    opciones: Opciones,
    /// La tecla sigue abajo.
    abajo: bool,
    ajustes: Ajustes,
    memoria: Memoria,
    cargador: Cargador,
    izquierda: bool,
}

impl Danos {
    fn nuevo(lector: Lector) -> Self {
        Self {
            opciones: Opciones::default(),
            abajo: false,
            ajustes: Ajustes::de(&Opciones::default(), Preferences::default()),
            memoria: Memoria::default(),
            cargador: Cargador::nuevo(lector),
            izquierda: false,
        }
    }
}

impl Widget for Danos {
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences) {
        if let Settings::CarDamageVisual(ajustes) = ajustes {
            self.opciones = ajustes.normalized();
            self.ajustes = Ajustes::de(&self.opciones, prefs);
        }
    }

    fn tamano(&self) -> (f32, f32) {
        (diseno::ANCHO, diseno::ALTO + PAUSA)
    }

    fn colgante(&self) -> f32 {
        diseno::COLGANTE
    }

    /// La del programa de antes, que es la que dibuja Studio
    /// (`widget-defaults.json`).
    fn caja_del_hub(&self) -> Option<(f32, f32)> {
        Some(diseno::CAJA_DEL_HUB)
    }

    fn lado(&mut self, izquierda: bool) {
        self.izquierda = izquierda;
    }

    fn receta(&self, zoom: f32) -> Result<Carga, String> {
        diseno::cargar(
            &self.ajustes,
            zoom,
            self.izquierda,
            self.cargador.foto().map(std::sync::Arc::as_ref),
        )
    }

    fn version_de_receta(&self) -> usize {
        self.cargador.version * 2 + usize::from(self.izquierda)
    }

    /// Una vez por pulsación: abre o cierra el desplegable.
    fn tecla(&mut self, pulsada: &dyn Fn(&str) -> bool) -> Option<bool> {
        if self.opciones.toggle_key.is_empty() {
            return None;
        }
        let abajo = pulsada(&self.opciones.toggle_key);
        let cambia = abajo && !self.abajo;
        self.abajo = abajo;
        if cambia {
            self.memoria.alternar();
        }
        Some(cambia)
    }

    fn modelo(&mut self, foto: &dyn Foto, momento: Momento) -> Value {
        let visto = self.memoria.ver(foto, &self.ajustes, momento.ahora);
        if visto.otro {
            self.cargador.olvidar();
        }
        self.cargador.pedir(visto.lectura.fichero);
        modelo::modelo(
            &visto,
            self.memoria.abierto(),
            self.cargador.foto().is_some(),
            &self.ajustes,
        )
    }

    fn sin_datos(&self, texto: &str) -> Value {
        modelo::modelo_de_texto(texto, &self.ajustes)
    }

    fn activo(&self) -> bool {
        self.memoria.activo() || self.cargador.cargando()
    }
}
