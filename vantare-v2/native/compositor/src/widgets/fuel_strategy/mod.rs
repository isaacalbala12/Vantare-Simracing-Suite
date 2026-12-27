//! Combustible: «¿llego o no llego?». El consejo lo calcula el núcleo
//! (`Player::live_strategy`) y el depósito, el dominio
//! (`vantare_domain::fuel_strategy`); aquí se eligen los textos y el dibujo.
//!
//! Regla de este widget: sin nivel, sin consumo o sin vueltas que quedan, se
//! dice que falta. Nunca un cero ni un «llegas».
use std::cell::RefCell;

use serde_json::{Value, json};
use vantare_domain::Snapshot;
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::look::Look;
use vantare_domain::widget_settings::{Kind, Settings, fuel_strategy};

use super::{Definicion, Momento, Widget};
use crate::comun::obra::PAUSA;
use crate::comun::pausa::{Foto, Pausa, en_pausa};
use crate::receta::Carga;

mod diseno;
mod eficiencia;
mod modelo;
#[cfg(all(test, windows))]
mod pruebas;
mod tira;

use modelo::{Ajustes, Memoria};

pub const DEFINICION: Definicion = Definicion {
    tipo: Kind::FuelStrategy,
    nuevo: || Box::new(Combustible::nuevo()),
    escenas: &[
        "fuel-strategy-default",
        "fuel-vantare",
        "fuel-vantare-carrera",
        // La escena del consejo vive aquí: las de `ui/fixtures` las comparten el
        // Hub y el empaquetado. La ruta se resuelve desde esa carpeta.
        "../../compositor/src/widgets/fuel_strategy/llego",
    ],
};

/// El borde de combustible bajo se enciende entero y, pasado esto, late.
const LATE_TRAS_S: f64 = 1.0;

struct Combustible {
    ajustes: Ajustes,
    /// Lo guardado por el usuario, para rehacer `ajustes` si cambia el derecho.
    elegidos: fuel_strategy::Settings,
    pausa: Pausa<Ajustes, Value>,
    /// Desde cuándo hay que entrar esta vuelta.
    bajo_desde: Option<f64>,
    /// Lo que la tira recuerda para no temblar.
    memoria: RefCell<Memoria>,
}

impl Combustible {
    fn nuevo() -> Self {
        Self {
            ajustes: Ajustes::de(
                &fuel_strategy::Settings::default(),
                Preferences::default(),
                1.0,
            )
            .limitar(false),
            elegidos: fuel_strategy::Settings::default(),
            pausa: Pausa::default(),
            bajo_desde: None,
            memoria: RefCell::default(),
        }
    }
}

fn modelo_de(foto: &Snapshot, ajustes: &Ajustes, memoria: &mut Memoria, ahora: f64) -> Value {
    match ajustes.widget.design_system {
        Look::Vantare => modelo::modelo(foto, ajustes, memoria, ahora),
        Look::Eficiencia => eficiencia::modelo(foto, ajustes),
    }
}

impl Widget for Combustible {
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences) {
        if let Settings::FuelStrategy(ajustes) = ajustes {
            self.elegidos.clone_from(ajustes);
            self.ajustes =
                Ajustes::de(ajustes, prefs, self.ajustes.zoom).limitar(self.ajustes.completo);
        }
    }

    fn completar(&mut self, completo: bool) -> bool {
        if completo == self.ajustes.completo {
            return false;
        }
        self.ajustes =
            Ajustes::de(&self.elegidos, self.ajustes.prefs, self.ajustes.zoom).limitar(completo);
        // Nada calculado con lo de antes vuelve a verse.
        (self.pausa, self.bajo_desde) = (Pausa::default(), None);
        self.memoria = RefCell::default();
        true
    }

    fn tamano(&self) -> (f32, f32) {
        let (ancho, alto) = match self.ajustes.widget.design_system {
            Look::Vantare => diseno::tamano(&self.ajustes),
            Look::Eficiencia => eficiencia::TAMANO,
        };
        (ancho, alto + PAUSA)
    }

    fn receta(&self, zoom: f32) -> Result<Carga, String> {
        let d = match self.ajustes.widget.design_system {
            Look::Vantare => diseno::diseno(&self.ajustes, zoom),
            Look::Eficiencia => eficiencia::diseno(&self.ajustes, zoom),
        };
        d.cargar("combustible", &[])
    }

    fn modelo(&mut self, foto: &dyn Foto, momento: Momento) -> Value {
        self.ajustes.zoom = momento.zoom;
        let memoria = &self.memoria;
        let (mut m, pausa) = self
            .pausa
            .pintar(foto, &self.ajustes, momento.ahora, |f, a| {
                modelo_de(f, a, &mut memoria.borrow_mut(), momento.ahora)
            });
        if pausa {
            self.bajo_desde = None;
            en_pausa(&mut m, self.ajustes.prefs);
            return m;
        }
        if m["bajo"] == true {
            let desde = *self.bajo_desde.get_or_insert(momento.ahora);
            m["late"] = json!(!momento.reducido && momento.ahora - desde >= LATE_TRAS_S);
        } else {
            self.bajo_desde = None;
        }
        m
    }

    fn sin_datos(&self, texto: &str) -> Value {
        let mut m = modelo_de(
            &Snapshot::default(),
            &self.ajustes,
            &mut Memoria::default(),
            0.0,
        );
        match self.ajustes.widget.design_system {
            Look::Vantare => {
                let l = crate::comun::obra::lineas(texto, modelo::FRASE, 2);
                m["frase_sola"] = json!(l.len() < 2);
                m["frase1"] = json!(l.first().map_or("", String::as_str));
                m["frase2"] = json!(l.get(1).map_or("", String::as_str));
            }
            Look::Eficiencia => m["estado"] = json!(texto),
        }
        m
    }
}
