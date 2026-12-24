//! Dónde va cada coche, en píxeles, y la frase (`native/ui/src/radar.rs`).
#![allow(clippy::cast_possible_truncation)] // Metros a píxeles.
use serde_json::{Value, json};
use vantare_domain::format::{Language, Preferences};
use vantare_domain::radar::{ViewModel, project};
use vantare_domain::widget_settings::radar::Settings;
use vantare_domain::{Capability, Car, Session, Snapshot, State};

use crate::comun::pausa::{Pausa, Pintado};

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

    fn es(&self) -> bool {
        self.prefs.language == Language::Es
    }
}

/// Lo que se congela con la pausa.
#[derive(Clone, Debug, PartialEq)]
struct Contenido {
    vm: ViewModel,
    /// La clase de cada coche de `vm.cars`, en su orden.
    clases: Vec<&'static str>,
}

/// Bordes a píxel entero, mitades hacia arriba: `efficiency::rect`.
pub fn ajustado(v: f32, zoom: f32) -> f32 {
    (v * zoom + 0.5).floor()
}

/// Clase de color del kit Vantare (`styles/vantare.json`).
fn clase_de(nombre: &str) -> &'static str {
    let nombre = nombre.to_lowercase();
    ["hyper", "lmp", "gt"]
        .into_iter()
        .find(|c| nombre.contains(c))
        .unwrap_or("otra")
}

/// Solo lo que mira este widget: la pausa copia la foto 30 veces por segundo.
fn recortada(foto: &Snapshot) -> Snapshot {
    Snapshot {
        epoch: foto.epoch,
        state: State {
            source_state: foto.state.source_state,
            capabilities: foto.state.capabilities,
            session: Session {
                id: foto.state.session.id,
                ..Session::default()
            },
            player: foto.state.player,
            cars: foto
                .state
                .cars
                .iter()
                .map(|c| Car {
                    id: c.id,
                    class: c.class.clone(),
                    pose: c.pose,
                    velocity_mps: c.velocity_mps,
                    ..Car::default()
                })
                .collect(),
            ..State::default()
        },
        ..Snapshot::default()
    }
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
    pub fn pintar(&mut self, foto: &Snapshot, a: &Ajustes, ahora: f64, zoom: f32) -> Value {
        let pintado = self
            .pausa
            .pintar(&recortada(foto), a, ahora, calcular, |c| c.vm.available);
        match pintado {
            Pintado::EnMarcha(c) => modelo(&c, false, a, zoom),
            Pintado::EnPausa(c) => modelo(&c, true, a, zoom),
        }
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
    json!({
        "en_garaje": false,
        "pausa": pausa,
        "pausa_texto": match (pausa, a.es()) {
            (false, _) => "",
            (true, true) => "EN PAUSA",
            (true, false) => "PAUSED",
        },
        "con_aviso": false,
        "aviso": [],
        "disponible": vm.available,
        "luz_izquierda": vm.overlap_left,
        "luz_derecha": vm.overlap_right,
        "coches": coches,
        "con_frase": a.frases || !vm.available,
        "frase": frase(vm, a.es()).to_uppercase(),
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
        None => dice("Pista libre", "Clear track").into(),
    }
}

/// Sin datos o sin acceso: el texto, partido en líneas, en vez de la frase.
pub fn modelo_de_texto(texto: &str, a: &Ajustes) -> Value {
    let mut m = modelo(&calcular(&Snapshot::default(), a), false, a, 1.0);
    if !texto.is_empty() {
        m["con_aviso"] = json!(true);
        m["aviso"] = partir(texto);
        m["con_frase"] = json!(false);
        m["frase"] = json!("");
    }
    m
}

/// Por palabras y a ojo: el widget no puede medir texto. Una prueba comprueba
/// que los avisos reales caben.
fn partir(texto: &str) -> Value {
    let mut lineas: Vec<String> = Vec::new();
    for palabra in texto.split_whitespace() {
        match lineas.last_mut() {
            Some(l) if l.chars().count() + 1 + palabra.chars().count() <= CABEN => {
                l.push(' ');
                l.push_str(palabra);
            }
            _ => lineas.push(palabra.to_owned()),
        }
    }
    lineas
        .iter()
        .take(4)
        .enumerate()
        .map(|(i, l)| json!({ "id": i.to_string(), "texto": l }))
        .collect()
}
