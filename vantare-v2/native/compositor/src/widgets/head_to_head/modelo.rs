//! Los textos del duelo (`native/ui/src/head_to_head/mod.rs`).
use serde_json::{Value, json};
use vantare_domain::Snapshot;
use vantare_domain::format::{Language, PLACEHOLDER, Preferences};
use vantare_domain::head_to_head::{Row, Target, ViewModel, project};
use vantare_domain::widget_settings::head_to_head::Settings;

use crate::comun::pausa::{Foto, Pausa, Pintado};

/// Los ajustes del usuario, normalizados.
#[derive(Clone, Debug, PartialEq)]
pub struct Ajustes {
    pub rival: Target,
    pub sectores: bool,
    pub prefs: Preferences,
}

impl Ajustes {
    pub fn de(ajustes: &Settings, prefs: Preferences) -> Self {
        let s = ajustes.normalized();
        Self {
            rival: if s.target == "behind" {
                Target::Behind
            } else {
                Target::Ahead
            },
            sectores: s.show_sectors,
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
    project(foto, a.prefs, a.rival)
}

#[derive(Default)]
pub struct Memoria {
    pausa: Pausa<Ajustes, ViewModel>,
}

impl Memoria {
    pub fn pintar(&mut self, foto: &dyn Foto, a: &Ajustes, ahora: f64) -> Value {
        // Vale todo lo visto en marcha: congelar solo los duelos enseñaría en
        // pausa la diferencia con un rival que ya no estaba.
        let pintado = self.pausa.pintar(foto, a, ahora, calcular, |_| true);
        match pintado {
            Pintado::EnMarcha(vm) => modelo(&vm, false, a),
            Pintado::EnPausa(vm) => modelo(&vm, true, a),
        }
    }
}

/// Lo que falta se enseña como falta.
fn o_raya(texto: &str) -> &str {
    if texto.is_empty() { PLACEHOLDER } else { texto }
}

/// Menos tiempo es ganar; sin número, ni una cosa ni la otra.
fn tono(valor: &str) -> &'static str {
    match valor.replace('−', "-").parse::<f64>() {
        Ok(v) if v < 0.0 => "gana",
        Ok(v) if v > 0.0 => "pierde",
        _ => "neutro",
    }
}

fn piloto(r: &Row, a: &Ajustes) -> String {
    let nombre = if r.is_player {
        a.dice("Tú", "You")
    } else {
        &r.name
    };
    format!("P{}  {nombre}  #{}", r.place, r.number)
}

fn modelo(vm: &ViewModel, pausa: bool, a: &Ajustes) -> Value {
    let mut m = json!({
        "en_garaje": false,
        "pausa": pausa,
        "pausa_texto": if pausa { a.dice("EN PAUSA", "PAUSED") } else { "" },
        "con_duelo": false,
        "mensaje": vm.no_rival,
        "titulo": "",
        "propio_izquierda": false,
        "propio_derecha": false,
        "piloto_izquierda": "",
        "piloto_derecha": "",
        "vuelta_izquierda": "",
        "vuelta_derecha": "",
        "vuelta_rotulo": "",
        "gap": "",
        "gap_tono": "neutro",
        "ritmo": "",
        "ritmo_tono": "neutro",
        "alcance": "",
        "sector_1": "",
        "sector_2": "",
        "sector_3": "",
        "tono_1": "neutro",
        "tono_2": "neutro",
        "tono_3": "neutro",
    });
    let Some(d) = &vm.duel else {
        return m;
    };
    let ritmo_tono = if matches!(d.trend.as_str(), "" | PLACEHOLDER) {
        "neutro"
    } else if d.good {
        "gana"
    } else {
        "pierde"
    };
    let duelo = json!({
        "con_duelo": true,
        "mensaje": "",
        "titulo": vm.header.replace("H2H · ", "VS "),
        "propio_izquierda": d.left.is_player,
        "propio_derecha": d.right.is_player,
        "piloto_izquierda": piloto(&d.left, a),
        "piloto_derecha": piloto(&d.right, a),
        "vuelta_izquierda": o_raya(&d.laps[0]),
        "vuelta_derecha": o_raya(&d.laps[1]),
        "vuelta_rotulo": if d.best_laps {
            a.dice("MEJOR", "BEST")
        } else {
            a.dice("ÚLTIMA", "LAST")
        },
        "gap": o_raya(&d.gap),
        "gap_tono": tono(&d.gap),
        "ritmo": d.trend,
        "ritmo_tono": ritmo_tono,
        "alcance": d.catch,
    });
    if let (Some(m), Value::Object(duelo)) = (m.as_object_mut(), duelo) {
        m.extend(duelo);
    }
    if a.sectores {
        for (i, s) in (1..).zip(&d.sectors) {
            m[format!("sector_{i}")] = json!(o_raya(s));
            m[format!("tono_{i}")] = json!(tono(s));
        }
    }
    m
}

/// Sin datos o sin acceso: solo el texto.
pub fn modelo_de_texto(texto: &str, a: &Ajustes) -> Value {
    let mut m = modelo(&calcular(&Snapshot::default(), a), false, a);
    if !texto.is_empty() {
        m["mensaje"] = json!(texto);
    }
    m
}
