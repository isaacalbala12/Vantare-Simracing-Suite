//! El trazado y los coches de cada foto, en puntos del dibujo, y los rótulos
//! (`native/ui/src/track_map/mod.rs`).
// Metros a píxeles; segundos enteros de un reloj.
#![allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
use std::sync::OnceLock;

use serde_json::{Value, json};
use vantare_domain::format::Preferences;
use vantare_domain::track_map::{
    DEMO_LE_MANS_POINTS, Geometry, ViewModel, project_with_geometry, same_scene,
};
use vantare_domain::widget_settings::track_map::Settings;
use vantare_domain::{SessionKind, Snapshot};

use super::Momento;
use super::pistas::{self, Espera};
use crate::comun::obra::partir;
use crate::comun::pausa::{Foto, Pausa, letrero};

/// La proyección mide 320 × 220 y aquí caben 188 de alto.
pub const ESCALA: f32 = 188.0 / 220.0;
/// Dónde cae la esquina de la proyección.
pub const ORIGEN: (f32, f32) = ((320.0 - 320.0 * ESCALA) / 2.0, 32.0);
/// Una lista admite 128; con más, el motor rechazaría la foto entera. De la pista
/// bastan 1024 puntos: el dibujo no llega a mil píxeles de contorno.
const MAX_COCHES: usize = 120;
pub const MAX_PUNTOS: usize = 1024;
/// Letras del aviso que caben en una línea.
const CABEN: usize = 44;

#[derive(Clone, Debug, PartialEq)]
pub struct Ajustes {
    pub transparente: bool,
    pub prefs: Preferences,
}

impl Ajustes {
    /// «Mostrar el nombre» no cambia nada, como en el programa actual.
    pub fn de(ajustes: &Settings, prefs: Preferences) -> Self {
        Self {
            transparente: ajustes.normalized().transparent,
            prefs,
        }
    }
}

/// La geometría de la demostración, y solo si la foto es exactamente una de las
/// suyas (`track_map/scene.rs`). La de verdad la da `Pistas`.
pub fn de_la_demo(foto: &Snapshot) -> Option<Geometry<'static>> {
    static DEMO: OnceLock<Vec<Snapshot>> = OnceLock::new();
    let demo = DEMO.get_or_init(|| {
        let texto = include_str!("../../../../ui/fixtures/track-map-design-system.sequence.json");
        serde_json::from_str::<Vec<Value>>(texto)
            .unwrap_or_default()
            .iter()
            .filter_map(|f| vantare_ipc::snapshot_from_saved_json(&f.to_string()).ok())
            .collect()
    });
    demo.iter()
        .any(|f| same_scene(f, foto))
        .then_some(Geometry {
            track_name: "Le Mans",
            label: "Le Mans",
            points_m: DEMO_LE_MANS_POINTS,
            synthetic: true,
        })
}

/// Lo que se congela con la pausa.
#[derive(Clone, Debug, PartialEq)]
struct Contenido {
    vm: ViewModel,
    rotulos: [String; 3],
    espera: Espera,
}

#[derive(Default)]
pub struct Memoria {
    /// Qué falta para tener trazado.
    pub espera: Espera,
    pausa: Pausa<Ajustes, Contenido>,
}

impl Memoria {
    pub fn pintar(
        &mut self,
        foto: &dyn Foto,
        trazado: Option<&Geometry<'_>>,
        a: &Ajustes,
        momento: Momento,
    ) -> Value {
        let espera = self.espera;
        let calcular = |f: &Snapshot, a: &Ajustes| Contenido {
            vm: project_with_geometry(f, a.prefs, trazado),
            rotulos: rotulos(f, a),
            espera,
        };
        let (c, pausa) = self.pausa.pintar(foto, a, momento.ahora, calcular);
        modelo(&c, pausa, a, momento.zoom)
    }
}

/// Como el programa actual: GTE va con las desconocidas.
fn clase_de(nombre: Option<&str>) -> &'static str {
    match nombre.unwrap_or_default().to_ascii_uppercase().as_str() {
        "HYPERCAR" => "hypercar",
        "LMP2" => "lmp2",
        "LMP3" => "lmp3",
        "GT3" | "LMGT3" => "gt3",
        _ => "otra",
    }
}

fn modelo(c: &Contenido, pausa: bool, a: &Ajustes, zoom: f32) -> Value {
    let vm = &c.vm;
    let paso = vm.outline.len().div_ceil(MAX_PUNTOS).max(1);
    let pista: Vec<Value> = vm
        .outline
        .iter()
        .step_by(paso)
        .flat_map(|p| [json!(p.x), json!(p.y)])
        .collect();
    let [circuito, sesion, yo] = &c.rotulos;
    let propio = vm.markers.iter().any(|m| m.is_player);
    let mut sobran = vm.markers.len().saturating_sub(MAX_COCHES);
    let coches: Vec<Value> = vm
        .markers
        .iter()
        // Si no caben todos, sobra cualquiera menos el del jugador.
        .filter(|m| {
            let fuera = sobran > 0 && !m.is_player;
            sobran -= usize::from(fuera);
            !fuera
        })
        // Uno muy lejos de la pista (otro circuito) quedaría fuera de la ventana.
        .filter(|m| (-12.0..=332.0).contains(&m.point.x) && (-24.0..=236.0).contains(&m.point.y))
        .map(|m| {
            json!({
                "id": m.id.0.to_string(),
                "x": (ORIGEN.0 + m.point.x as f32 * ESCALA) * zoom,
                "y": (ORIGEN.1 + m.point.y as f32 * ESCALA) * zoom,
                "clase": if m.is_player { "propio" } else { clase_de(m.class_name.as_deref()) },
                "propio": m.is_player,
            })
        })
        .collect();
    let pie = match (propio, vm.outline.is_empty(), c.espera) {
        (true, ..) => yo.as_str(),
        (_, false, _) => a.prefs.dice("Coches por clase", "Cars by class"),
        (_, _, Espera::Datos) => a
            .prefs
            .dice("Esperando trazado de la pista", "Waiting for track layout"),
        (_, _, Espera::Meta) => a.prefs.dice(
            "Aprendiendo el circuito: da una vuelta completa",
            "Learning the track: drive one full lap",
        ),
        (_, _, Espera::EstaVuelta) => a.prefs.dice(
            "Aprendiendo el circuito: sale al acabar esta vuelta",
            "Learning the track: ready when this lap ends",
        ),
    };
    let mut m = json!({
        "en_garaje": false,
        "pausa": pausa,
        "pausa_texto": letrero(pausa, a.prefs),
        "circuito": circuito,
        "sesion": sesion,
        "vacio": vm.empty_text,
        "aviso": [],
        "pie": pie,
    });
    m["pista"] = Value::Array(pista);
    m["coches"] = Value::Array(coches);
    m
}

/// Circuito y longitud, sesión con vueltas o tiempo, y la posición del jugador.
fn rotulos(foto: &Snapshot, a: &Ajustes) -> [String; 3] {
    let es = a.prefs.es();
    let s = &foto.state.session;
    let yo = foto.state.player_car();
    let nombre = s
        .track_name
        .current()
        .map_or(if es { "CIRCUITO" } else { "TRACK" }, String::as_str);
    let metros = s
        .track_length_m
        .current()
        .copied()
        .filter(|v| v.is_finite() && *v > 0.0);
    let nombre = pistas::corto(nombre, metros).unwrap_or(nombre);
    let largo = metros.map_or_else(String::new, |v| format!(" · {:.3} KM", v / 1000.0));
    let sesion = match (s.kind.current(), es) {
        (Some(SessionKind::Race), true) => "CARRERA",
        (Some(SessionKind::Race), false) => "RACE",
        (Some(SessionKind::Qualifying), true) => "CLASIFICACIÓN",
        (Some(SessionKind::Qualifying), false) => "QUALIFYING",
        (Some(SessionKind::Practice), true) => "PRÁCTICA",
        (Some(SessionKind::Practice), false) => "PRACTICE",
        _ => "",
    };
    let por_tiempo = s.kind.current().is_some_and(SessionKind::ranks_by_best_lap);
    let resto = if por_tiempo {
        s.remaining_s
            .current()
            .filter(|v| v.is_finite() && **v >= 0.0)
            .map(|v| {
                let total = *v as u64;
                format!("{:02}:{:02}", total / 60, total % 60)
            })
    } else {
        yo.and_then(|c| c.laps.current())
            .zip(s.laps_total.current())
            .map(|(van, total)| format!("{} {van}/{total}", if es { "V" } else { "L" }))
    };
    let tu = if es { "Tú" } else { "You" };
    [
        format!("{}{largo}", nombre.to_uppercase()),
        resto.map_or_else(|| sesion.to_owned(), |r| format!("{sesion} · {r}")),
        yo.and_then(|c| c.position.current())
            .map_or_else(|| tu.to_owned(), |p| format!("{tu} P{p}")),
    ]
}

/// Sin datos o sin acceso: el texto, partido en líneas, donde iría la pista.
pub fn modelo_de_texto(texto: &str, a: &Ajustes) -> Value {
    let nada = Snapshot::default();
    let contenido = Contenido {
        vm: project_with_geometry(&nada, a.prefs, None),
        rotulos: rotulos(&nada, a),
        espera: Espera::Datos,
    };
    let mut m = modelo(&contenido, false, a, 1.0);
    if !texto.is_empty() {
        m["vacio"] = json!("");
        m["pie"] = json!("");
        m["aviso"] = partir(texto, CABEN, 4);
    }
    m
}
