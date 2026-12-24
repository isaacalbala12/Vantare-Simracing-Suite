//! Los textos de cada fila y del pie (`native/ui/src/multiclass_relative/mod.rs`).
use serde_json::{Value, json};
use vantare_domain::Snapshot;
use vantare_domain::format::{Language, PLACEHOLDER, Preferences};
use vantare_domain::multiclass_relative::{ClassMode, Content, Row, ViewModel, project};
use vantare_domain::widget_settings::multiclass_relative::Settings;

use crate::comun::pausa::{Foto, Pausa, Pintado};

/// Las filas que admite el diseño: ±4.
pub const MAX_FILAS: usize = 9;

/// Los ajustes del usuario, normalizados.
#[derive(Clone, Debug, PartialEq)]
pub struct Ajustes {
    pub contenido: Content,
    pub prefs: Preferences,
}

impl Ajustes {
    pub fn de(ajustes: &Settings, prefs: Preferences) -> Self {
        let s = ajustes.normalized();
        Self {
            contenido: Content {
                row_count: s.row_count,
                class_mode: match s.class_mode.as_str() {
                    "same" => ClassMode::Same,
                    "other" => ClassMode::Other,
                    _ => ClassMode::All,
                },
                show_class_divider: s.show_class_divider,
            },
            prefs,
        }
    }

    fn dice(&self, es: &'static str, en: &'static str) -> &'static str {
        if self.prefs.language == Language::Es {
            es
        } else {
            en
        }
    }
}

fn calcular(foto: &Snapshot, a: &Ajustes) -> ViewModel {
    project(foto, a.prefs, a.contenido)
}

#[derive(Default)]
pub struct Memoria {
    pausa: Pausa<Ajustes, ViewModel>,
}

impl Memoria {
    pub fn pintar(&mut self, foto: &dyn Foto, a: &Ajustes, ahora: f64) -> Value {
        let pintado = self
            .pausa
            .pintar(foto, a, ahora, calcular, |vm| !vm.rows.is_empty());
        match pintado {
            Pintado::EnMarcha(vm) => modelo(&vm, false, a),
            Pintado::EnPausa(vm) => modelo(&vm, true, a),
        }
    }
}

/// Clase de color del kit Vantare (`styles/vantare.json`).
fn clase_de(nombre: &str) -> &'static str {
    let nombre = nombre.to_lowercase();
    ["hyper", "lmp", "gt"]
        .into_iter()
        .find(|c| nombre.contains(c))
        .unwrap_or("otra")
}

/// El nombre que da el dominio a un coche sin clase.
fn sin_clase(nombre: &str) -> bool {
    matches!(nombre, "" | "UNKNOWN")
}

fn fila(r: &Row, vm: &ViewModel, a: &Ajustes) -> Value {
    let (aviso, aviso_tipo) = if vm.fcy {
        (String::new(), "ninguno")
    } else if r.nearby {
        (a.dice("▲ encima", "▲ near").into(), "encima")
    } else if r.fast_traffic {
        (a.dice("▲ cerca", "▲ closing").into(), "cerca")
    } else if let Some((texto, buena)) = &r.trend {
        (texto.clone(), if *buena { "buena" } else { "mala" })
    } else {
        (String::new(), "ninguno")
    };
    json!({
        "id": r.id.0.to_string(),
        "vacio": false,
        "separador": r.divider,
        "resalte": if r.is_player { "jugador" } else { "ninguno" },
        "clase": clase_de(&r.class_name),
        "clase_texto": if sin_clase(&r.class_name) { PLACEHOLDER } else { &r.class_label },
        "gt3": r.class_label == "GT3",
        "posicion": r.place,
        "dorsal": if r.number == PLACEHOLDER {
            r.number.clone()
        } else {
            format!("#{}", r.number)
        },
        "piloto": if r.name.is_empty() { PLACEHOLDER } else { &r.name },
        "aviso": aviso,
        "aviso_tipo": aviso_tipo,
        "gap": r.gap,
    })
}

fn hueco(i: usize) -> Value {
    json!({
        "id": format!("hueco-{i}"),
        "vacio": true,
        "separador": false,
        "resalte": "ninguno",
        "clase": "ninguna",
        "clase_texto": "",
        "gt3": false,
        "posicion": "",
        "dorsal": "",
        "piloto": "",
        "aviso": "",
        "aviso_tipo": "ninguno",
        "gap": "",
    })
}

fn modelo(vm: &ViewModel, pausa: bool, a: &Ajustes) -> Value {
    let cuantas = a.contenido.row_count.min(MAX_FILAS);
    let en_hueco = |i: usize| vm.rows.iter().find(|r| r.slot == i);
    let filas: Vec<Value> = (0..cuantas)
        .map(|i| en_hueco(i).map_or_else(|| hueco(i), |r| fila(r, vm, a)))
        .collect();
    // Sin coche propio no hay clase que echar en falta: lo explica el pie.
    let clase = if !vm.rows.is_empty() && sin_clase(&vm.player_class) {
        PLACEHOLDER
    } else {
        &vm.player_class
    };
    let rapidos = vm.rows.iter().filter(|r| r.fast_traffic).count();
    let pie = match &vm.status {
        Some(estado) => estado.clone(),
        None if vm.fcy => a
            .dice(
                "Gaps congelados · no adelantar",
                "Frozen gaps · no overtaking",
            )
            .into(),
        None => format!(
            "▲ {rapidos} {}",
            a.dice(
                "coches más rápidos a menos de 6 s",
                "faster cars within 6 s"
            )
        ),
    };
    let mut m = json!({
        "en_garaje": false,
        "pausa": pausa,
        "pausa_texto": if pausa { a.dice("EN PAUSA", "PAUSED") } else { "" },
        "titulo": a.dice("RELATIVE MULTICLASE", "MULTICLASS RELATIVE"),
        "contexto": format!("{} {clase} · ±{}", a.dice("Tú en", "You in"), cuantas / 2)
            .to_uppercase(),
        // Con los gaps parados, su color se apaga.
        "congelado": vm.fcy,
        "pie": pie,
    });
    m["filas"] = Value::Array(filas);
    for i in 0..MAX_FILAS {
        m[format!("hueco_{i}")] = json!(i < cuantas && en_hueco(i).is_none());
    }
    m
}

/// Sin datos o sin acceso: las filas vacías y el texto en el pie.
pub fn modelo_de_texto(texto: &str, a: &Ajustes) -> Value {
    let mut m = modelo(&calcular(&Snapshot::default(), a), false, a);
    if !texto.is_empty() {
        m["pie"] = json!(texto);
    }
    m
}
