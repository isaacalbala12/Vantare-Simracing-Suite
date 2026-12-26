//! Dónde va cada coche, en píxeles, y la frase (`native/ui/src/radar.rs`).
#![allow(clippy::cast_possible_truncation)] // Metros a píxeles.
use serde_json::{Value, json};
use vantare_domain::format::Preferences;
use vantare_domain::radar::{ViewModel, project};
use vantare_domain::widget_settings::radar::Settings;
use vantare_domain::{Capability, Snapshot};

use crate::comun::obra::{ajustado, partir};
use crate::comun::pausa::{Foto, Pausa, letrero};
use crate::comun::vantare::clase_de;

pub const CENTRO: f32 = 110.0;
/// Puntos por metro.
const ESCALA: f32 = 8.0;
/// De la esquina de un coche a su centro.
pub const MEDIO: (f32, f32) = (8.0, 19.2);
/// Una lista admite 128; con más, el motor rechazaría la foto entera.
const MAX_COCHES: usize = 120;
/// Letras del aviso que caben en una línea.
const CABEN: usize = 31;

#[derive(Clone, Debug, PartialEq)]
pub struct Ajustes {
    pub frases: bool,
    pub prefs: Preferences,
}

impl Ajustes {
    pub fn de(ajustes: &Settings, prefs: Preferences) -> Self {
        Self {
            frases: ajustes.normalized().show_phrases,
            prefs,
        }
    }
}

/// Lo que se congela con la pausa.
#[derive(Clone, Debug, PartialEq)]
struct Contenido {
    vm: ViewModel,
    /// La clase de cada coche de `vm.cars`, en su orden.
    clases: Vec<&'static str>,
}

fn calcular(foto: &Snapshot, _: &Ajustes) -> Contenido {
    let mut vm = project(foto);
    vm.cars.truncate(MAX_COCHES);
    let clases = vm
        .cars
        .iter()
        .map(|c| {
            foto.state
                .cars
                .iter()
                .find(|otro| otro.id == c.id)
                .and_then(|c| c.class.as_ref())
                .map_or("otra", |c| clase_de(&c.name))
        })
        .collect();
    Contenido { vm, clases }
}

#[derive(Default)]
pub struct Memoria {
    pausa: Pausa<Ajustes, Contenido>,
}

impl Memoria {
    pub fn pintar(&mut self, foto: &dyn Foto, a: &Ajustes, ahora: f64, zoom: f32) -> Value {
        let (c, pausa) = self.pausa.pintar(foto, a, ahora, calcular);
        modelo(&c, pausa, a, zoom)
    }
}

fn modelo(c: &Contenido, pausa: bool, a: &Ajustes, zoom: f32) -> Value {
    let vm = &c.vm;
    let coches: Vec<Value> = vm
        .cars
        .iter()
        .zip(&c.clases)
        .filter(|_| vm.available)
        .filter_map(|(coche, clase)| {
            let x = CENTRO + coche.right_m as f32 * ESCALA;
            let y = CENTRO - coche.ahead_m as f32 * ESCALA;
            // Los que se cortarían en el borde no se enseñan.
            ((8.0..=212.0).contains(&x) && (20.0..=200.0).contains(&y)).then(|| {
                json!({
                    "id": coche.id.0.to_string(),
                    "x": ajustado(x - MEDIO.0, zoom),
                    "y": ajustado(y - MEDIO.1, zoom),
                    "clase": clase,
                    "cerca": coche.near,
                })
            })
        })
        .collect();
    let frase = frase(vm, a.prefs.es()).to_uppercase();
    json!({
        "en_garaje": false,
        "pausa": pausa,
        "pausa_texto": letrero(pausa, a.prefs),
        "con_aviso": false,
        "aviso": [],
        "disponible": vm.available,
        "luz_izquierda": vm.overlap_left,
        "luz_derecha": vm.overlap_right,
        "coches": coches,
        "con_frase": a.frases && !frase.is_empty() || !vm.available,
        "frase": frase,
        "al_lado": vm.overlap_left || vm.overlap_right,
    })
}

fn frase(vm: &ViewModel, es: bool) -> String {
    let dice = |es_t: &'static str, en_t: &'static str| if es { es_t } else { en_t };
    if !vm.available {
        return match vm.capability {
            Capability::Unsupported => {
                dice("Sin posición espacial", "Spatial position unavailable")
            }
            Capability::Supported => dice(
                "Esperando posición espacial",
                "Waiting for spatial position",
            ),
            Capability::WithData => dice("Datos espaciales antiguos", "Spatial data out of date"),
            Capability::Fresh => dice("Esperando posición propia", "Waiting for player position"),
        }
        .into();
    }
    match (vm.overlap_left, vm.overlap_right) {
        (true, true) => return dice("Tres en paralelo", "Three wide").into(),
        (true, false) => return dice("Coche a la izquierda", "Car left").into(),
        (false, true) => return dice("Coche a la derecha", "Car right").into(),
        (false, false) => {}
    }
    // El que más rápido se acerca por detrás, si se nota.
    let se_acerca = vm
        .cars
        .iter()
        .filter(|c| c.ahead_m < 0.0)
        .filter_map(|c| c.closing_mps)
        .map(|v| (v * 3.6).round())
        .filter(|v| *v >= 1.0)
        .max_by(f64::total_cmp);
    match se_acerca {
        Some(kmh) => format!(
            "{} · +{kmh:.0} km/h",
            dice("Se acerca detrás", "Closing behind")
        ),
        None if vm.stopped => String::new(),
        None => dice("Pista libre", "Clear track").into(),
    }
}

/// Sin datos o sin acceso: el texto, partido en líneas, en vez de la frase.
pub fn modelo_de_texto(texto: &str, a: &Ajustes) -> Value {
    let mut m = modelo(&calcular(&Snapshot::default(), a), false, a, 1.0);
    if !texto.is_empty() {
        m["con_aviso"] = json!(true);
        m["aviso"] = partir(texto, CABEN, 4);
        m["con_frase"] = json!(false);
        m["frase"] = json!("");
    }
    m
}
