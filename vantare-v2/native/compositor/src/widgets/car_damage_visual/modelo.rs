//! Los porcentajes y el color de cada zona
//! (`native/ui/src/car_damage_visual/mod.rs`).
use serde_json::{Value, json};
use vantare_domain::Snapshot;
use vantare_domain::car_damage_visual::{ViewModel, project};
use vantare_domain::format::{Preferences, percent};
use vantare_domain::widget_settings::car_damage_visual::Settings;

use crate::comun::obra::partir;
use crate::comun::pausa::{Foto, Pausa, letrero};

/// Zonas de las cifras, de arriba abajo; las ruedas van aparte.
pub const ZONAS: [&str; 3] = ["aero", "carroceria", "suspension"];
/// Letras del aviso que caben en una línea.
const CABEN: usize = 27;

/// Los ajustes del usuario, normalizados.
#[derive(Clone, Debug, PartialEq)]
pub struct Ajustes {
    pub cifras: bool,
    pub aero: bool,
    pub porcentaje: bool,
    pub prefs: Preferences,
}

impl Ajustes {
    pub fn de(ajustes: &Settings, prefs: Preferences) -> Self {
        let s = ajustes.normalized();
        Self {
            cifras: s.view == "numbers",
            aero: s.show_aero,
            porcentaje: s.show_percent,
            prefs,
        }
    }
}

/// `tone`: el color según lo que queda entero.
fn tono(queda: Option<f64>) -> &'static str {
    match queda {
        Some(v) if v < 0.6 => "grave",
        Some(v) if v < 0.9 => "tocado",
        Some(_) => "bien",
        None => "sin",
    }
}

/// Intacto es «0%»; «—» es que no hay dato.
fn perdido(queda: Option<f64>) -> String {
    percent(queda.map(|v| ((1.0 - v) * 100.0).round() / 100.0))
}

#[derive(Default)]
pub struct Memoria {
    pausa: Pausa<Ajustes, ViewModel>,
}

impl Memoria {
    pub fn pintar(&mut self, foto: &dyn Foto, a: &Ajustes, ahora: f64) -> Value {
        let calcular = |foto: &Snapshot, a: &Ajustes| project(foto, a.prefs);
        let (vm, pausa) = self.pausa.pintar(foto, a, ahora, calcular);
        modelo(&vm, pausa, a)
    }
}

fn modelo(vm: &ViewModel, pausa: bool, a: &Ajustes) -> Value {
    let es = a.prefs.es();
    let intacto = vm.integrity.iter().all(|v| *v == Some(1.0));
    let estado = vm.status.unwrap_or(match (intacto, es) {
        (true, true) => "Coche intacto",
        (true, false) => "Car intact",
        (false, true) => "Daños del coche",
        (false, false) => "Car damage",
    });
    let mut m = json!({
        "en_garaje": false,
        "pausa": pausa,
        "pausa_texto": letrero(pausa, a.prefs),
        "con_aviso": false,
        "aviso": [],
        "grave": vm.integrity.iter().flatten().any(|v| *v < 0.6),
        "estado": estado,
        // Siempre lo perdido, igual en la silueta que en las cifras.
        "aero_perdido": format!("Aero {}", perdido(vm.integrity[0])),
        "carroceria_intacta": vm.integrity[1] == Some(1.0),
    });
    for (zona, queda) in ZONAS.iter().zip(vm.integrity) {
        m[*zona] = json!(perdido(queda));
        m[format!("{zona}_tono")] = json!(tono(queda));
    }
    for (i, queda) in vm.tyres.iter().enumerate() {
        m[format!("rueda_{i}")] = json!(perdido(*queda));
        m[format!("rueda_{i}_tono")] = json!(tono(*queda));
    }
    m
}

/// Sin datos o sin acceso: el texto, partido en líneas, en vez del coche.
pub fn modelo_de_texto(texto: &str, a: &Ajustes) -> Value {
    let mut m = modelo(&project(&Snapshot::default(), a.prefs), false, a);
    if !texto.is_empty() {
        m["con_aviso"] = json!(true);
        m["aviso"] = partir(texto, CABEN, 10);
        m["estado"] = json!("");
    }
    m
}
