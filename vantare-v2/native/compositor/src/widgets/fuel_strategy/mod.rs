//! Combustible y stint. El cálculo es el del dominio
//! (`vantare_domain::fuel_strategy`); aquí se eligen los textos y el dibujo.
//!
//! Regla de este widget: sin nivel, sin consumo o sin vueltas que quedan, se
//! dice que falta. Nunca un cero ni un «llegas».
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

use modelo::Ajustes;

pub const DEFINICION: Definicion = Definicion {
    tipo: Kind::FuelStrategy,
    nuevo: || Box::new(Combustible::nuevo()),
    escenas: &[
        "fuel-strategy-default",
        "fuel-vantare",
        "fuel-vantare-carrera",
    ],
};

/// El borde de combustible bajo se enciende entero y, pasado esto, late.
const LATE_TRAS_S: f64 = 1.0;

struct Combustible {
    ajustes: Ajustes,
    pausa: Pausa<Ajustes, Value>,
    /// Desde cuándo hay que entrar esta vuelta.
    bajo_desde: Option<f64>,
}

impl Combustible {
    fn nuevo() -> Self {
        Self {
            ajustes: Ajustes::de(
                &fuel_strategy::Settings::default(),
                Preferences::default(),
                1.0,
            ),
            pausa: Pausa::default(),
            bajo_desde: None,
        }
    }
}

fn modelo_de(foto: &Snapshot, ajustes: &Ajustes) -> Value {
    match ajustes.widget.design_system {
        Look::Vantare => modelo::modelo(foto, ajustes),
        Look::Eficiencia => eficiencia::modelo(foto, ajustes),
    }
}

impl Widget for Combustible {
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences) {
        if let Settings::FuelStrategy(ajustes) = ajustes {
            self.ajustes = Ajustes::de(ajustes, prefs, self.ajustes.zoom);
        }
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
        let (mut m, pausa) = self
            .pausa
            .pintar(foto, &self.ajustes, momento.ahora, modelo_de);
        if pausa {
            self.bajo_desde = None;
            en_pausa(&mut m, self.ajustes.prefs);
            if self.ajustes.widget.design_system == Look::Vantare {
                diseno::hacer_sitio_a_la_pausa(&mut m, &self.ajustes);
            }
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
        let mut m = modelo_de(&Snapshot::default(), &self.ajustes);
        let campo = match self.ajustes.widget.design_system {
            Look::Vantare => "pie_texto",
            Look::Eficiencia => "estado",
        };
        m[campo] = json!(texto);
        m
    }
}
