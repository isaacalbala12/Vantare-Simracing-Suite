//! Lo que se enseña de cada foto (`native/ui/src/delta_trace/mod.rs`). Con
//! distancia de vuelta, la traza va de 0 a 1 y va creciendo; sin ella, avanza.
// Píxeles pequeños.
#![allow(clippy::cast_possible_truncation)]
use std::time::Duration;

use serde_json::{Map, Value, json};
use vantare_domain::delta_trace::{Details, LapHistory, LapPoint, Trace, project_board};
use vantare_domain::format::{Language, Preferences};
use vantare_domain::widget_settings::delta_trace::Settings;
use vantare_domain::{CarId, Snapshot, SourceState};

use super::Momento;
use crate::comun::pausa::{Foto, Pausa, Pintado};

#[derive(Clone, Debug, PartialEq)]
pub struct Ajustes {
    pub ajustes: Settings,
    pub prefs: Preferences,
}

impl Ajustes {
    pub fn de(ajustes: &Settings, prefs: Preferences) -> Self {
        Self {
            ajustes: ajustes.normalized(),
            prefs,
        }
    }

    pub fn ventana(&self) -> f64 {
        self.ajustes.window_seconds
    }

    pub fn es(&self) -> bool {
        self.prefs.language == Language::Es
    }
}

/// Bordes a píxel entero, mitades hacia arriba: `efficiency::rect`.
pub fn ajustado(v: f32, zoom: f32) -> f32 {
    (v * zoom + 0.5).floor()
}

/// Altura de un delta en la gráfica, en puntos: más de medio segundo se queda en
/// el borde, como hoy.
pub fn altura(delta: f32) -> f32 {
    92.0 - 108.0 * delta.clamp(-0.5, 0.5)
}

/// Lo que se congela con la pausa; las historias se quedan quietas solas.
#[derive(Clone, PartialEq)]
struct Contenido {
    valor: String,
    aviso: &'static str,
    detalles: Details,
}

type Identidad = (u64, u64, Option<CarId>, String);

#[derive(Default)]
pub struct Memoria {
    identidad: Option<Identidad>,
    vuelta: LapHistory,
    reciente: Trace,
    /// El `t` cero de lo reciente: el de su primera muestra.
    cero: Duration,
    /// Instante de la última muestra y cuántas van desde `cero`.
    ultima: Option<Duration>,
    van: usize,
    pausa: Pausa<Ajustes, Contenido>,
}

impl Memoria {
    pub fn pintar(&mut self, foto: &dyn Foto, a: &Ajustes, momento: Momento) -> Value {
        let identidad = (
            foto.epoch,
            foto.state.session.id.0,
            foto.state.player.map(|p| p.car),
            a.ajustes.reference.clone(),
        );
        let otra = self.identidad.as_ref() != Some(&identidad);
        self.identidad = Some(identidad);
        let en_pausa = foto.state.source_state == SourceState::Paused;
        if !en_pausa {
            self.seguir(foto, a);
        } else if otra {
            // Abierto ya en pausa (u otra carrera): lo que trae la foto, una vez.
            let mut viva = foto.ver().clone();
            viva.state.source_state = SourceState::Live;
            self.seguir(&viva, a);
        }
        let reciente = &self.reciente;
        let calcular = |f: &Snapshot, a: &Ajustes| {
            let tabla = project_board(f, a.prefs, &a.ajustes.reference);
            let vm = reciente.project_with_board(f, a.prefs, &tabla);
            Contenido {
                valor: vm.current_text,
                aviso: vm.status_text.unwrap_or_default(),
                detalles: Details::from(f, a.prefs, &tabla),
            }
        };
        let pintado = self.pausa.pintar(foto, a, momento.ahora, calcular, |c| {
            c.valor != vantare_domain::format::PLACEHOLDER || !c.detalles.position.is_empty()
        });
        let (c, pausa) = match pintado {
            Pintado::EnMarcha(c) => (c, false),
            Pintado::EnPausa(c) => (c, true),
        };
        let mut m = modelo(&c);
        if self.vuelta.points.is_empty() {
            self.poner_reciente(&mut m, c.detalles.invalid, a, momento.zoom);
        } else {
            self.poner_vuelta(&mut m, c.detalles.invalid, momento.zoom);
        }
        if pausa {
            m.insert("pausa".into(), json!(true));
            let dice = if a.es() { "EN PAUSA" } else { "PAUSED" };
            m.insert("pausa_texto".into(), json!(dice));
        }
        Value::Object(m)
    }

    fn seguir(&mut self, foto: &Snapshot, a: &Ajustes) {
        let tabla = project_board(foto, a.prefs, &a.ajustes.reference);
        self.vuelta.push_with_board(foto, &tabla);
        let ventana = Duration::from_secs_f64(a.ventana());
        self.reciente.push_with_board(foto, ventana, &tabla);
        let muestras = self.reciente.samples();
        let ultima = muestras.back().map(|s| s.at);
        if let (1, Some(primera)) = (muestras.len(), ultima) {
            (self.cero, self.van) = (primera, 1);
        } else if ultima != self.ultima {
            self.van += 1;
        }
        self.ultima = ultima;
    }

    /// La vuelta en marcha y la anterior, por distancia: de 0 a 1.
    fn poner_vuelta(&self, m: &mut Map<String, Value>, nula: bool, zoom: f32) {
        let (puntos, previos) = (&self.vuelta.points, &self.vuelta.previous);
        m.insert("previa".into(), previa(previos));
        let mut fila = Fila::nueva(nula, puntos.len());
        for (i, p) in puntos.iter().enumerate() {
            fila.poner(i, f64::from(p.progress), Some(p.delta), p.cut);
        }
        m.insert("vuelta".into(), Value::Array(fila.valores));
        if let Some(p) = puntos.last() {
            let x = 12.0 + 736.0 * p.progress;
            poner(m, "con_cursor", 1.0);
            poner(m, "cursor_x", ajustado(x, zoom));
            poner_punto(m, x, p.delta, zoom);
        }
    }

    /// Los últimos segundos. Mientras no se llenan, lo que hay ocupa todo el ancho,
    /// como hoy. Una vez llenos avanzan a ritmo fijo: hoy se estiran y encogen un
    /// poco en cada muestra, y habría que pintarlo todo cada vez.
    fn poner_reciente(&self, m: &mut Map<String, Value>, nula: bool, a: &Ajustes, zoom: f32) {
        let muestras = self.reciente.samples();
        let (Some(primera), Some(ultima)) = (muestras.front(), muestras.back()) else {
            return;
        };
        let ventana = a.ventana();
        let quitadas = self.van.saturating_sub(muestras.len());
        let segundos = |t: Duration| t.saturating_sub(self.cero).as_secs_f64();
        let (inicio, fin) = (segundos(primera.at), segundos(ultima.at));
        let (estira, fin) = if quitadas > 0 {
            (None, fin)
        } else {
            (Some(ventana / (fin - inicio).max(0.001)), ventana)
        };
        let mut fila = Fila::nueva(nula, muestras.len());
        for (i, s) in muestras.iter().enumerate() {
            let t = segundos(s.at);
            let t = estira.map_or(t, |k| ((t - inicio) * k).min(ventana));
            let v = s.delta_seconds.map(|v| v as f32);
            fila.poner(quitadas + i, t, v, s.break_before);
        }
        m.insert("ahora".into(), json!(fin));
        m.insert("reciente".into(), Value::Array(fila.valores));
        // Con una muestra suelta no hay línea ni, como hoy, punto.
        if let Some(v) = ultima.delta_seconds.filter(|_| fila.unidas) {
            poner_punto(m, 748.0, v as f32, zoom);
        }
    }
}

/// Muestras `[t, delta, delta de vuelta anulada, …]`: cada una en su señal.
struct Fila {
    valores: Vec<Value>,
    nula: bool,
    unidas: bool,
    antes: bool,
}

impl Fila {
    fn nueva(nula: bool, muestras: usize) -> Self {
        Self {
            valores: Vec::with_capacity(3 * muestras),
            nula,
            unidas: false,
            antes: false,
        }
    }

    /// Un corte repite su instante sin dato y no une los extremos. Una vuelta
    /// anulada va a rayas: tres tramos sí y tres no, contados desde el principio.
    fn poner(&mut self, i: usize, t: f64, delta: Option<f32>, corte: bool) {
        let raya = self.nula && i > 0 && (i - 1) / 3 % 2 == 1;
        if corte || raya {
            self.valores.extend([json!(t), Value::Null, Value::Null]);
        }
        let valor = json!(delta.map(|v| v.clamp(-0.5, 0.5)));
        self.valores.push(json!(t));
        self.valores.extend(if self.nula {
            [Value::Null, valor]
        } else {
            [valor, Value::Null]
        });
        self.unidas |= self.antes && delta.is_some() && !corte && !raya;
        self.antes = delta.is_some();
    }
}

fn previa(puntos: &[LapPoint]) -> Value {
    let mut fila = Vec::with_capacity(2 * puntos.len());
    for p in puntos {
        if p.cut {
            fila.extend([json!(p.progress), Value::Null]);
        }
        fila.extend([json!(p.progress), json!(p.delta.clamp(-0.5, 0.5))]);
    }
    Value::Array(fila)
}

fn poner(m: &mut Map<String, Value>, campo: &str, v: f32) {
    m.insert(campo.into(), json!(v));
}

/// El punto blanco, centrado en `x` y a la altura del delta.
fn poner_punto(m: &mut Map<String, Value>, x: f32, delta: f32, zoom: f32) {
    poner(m, "con_punto", 1.0);
    poner(m, "punto_x", ajustado(x - 4.0, zoom));
    poner(m, "punto_y", ajustado(altura(delta) - 4.0, zoom));
}

fn modelo(c: &Contenido) -> Map<String, Value> {
    let d = &c.detalles;
    let tono = if d.invalid {
        "nula"
    } else if c.valor.starts_with('-') {
        "gana"
    } else {
        "pierde"
    };
    let mut m: Map<String, Value> = [
        ("en_garaje", json!(false)),
        ("pausa", json!(false)),
        ("pausa_texto", json!("")),
        ("cabecera", json!(d.header)),
        ("sitio", json!(d.position)),
        ("previa", json!([])),
        ("vuelta", json!([])),
        ("reciente", json!([])),
        ("ahora", json!(0.0)),
        ("con_cursor", json!(0.0)),
        ("cursor_x", json!(0.0)),
        ("con_punto", json!(0.0)),
        ("punto_x", json!(0.0)),
        ("punto_y", json!(0.0)),
        ("valor", json!(c.valor)),
        ("valor_tono", json!(tono)),
        ("aviso", json!(c.aviso)),
    ]
    .into_iter()
    .map(|(k, v)| (k.to_owned(), v))
    .collect();
    for (i, (delta, texto)) in d.sectors.iter().zip(&d.sector_text).enumerate() {
        let tono = match delta {
            None => "pendiente",
            Some(v) if *v < 0.0 => "gana",
            Some(_) => "pierde",
        };
        m.insert(format!("sector_{}", i + 1), json!(tono));
        m.insert(format!("sector_{}_texto", i + 1), json!(texto));
    }
    m
}

/// Sin datos o sin acceso: el texto, donde van los avisos.
pub fn modelo_de_texto(texto: &str, a: &Ajustes) -> Value {
    let nada = Snapshot::default();
    let tabla = project_board(&nada, a.prefs, &a.ajustes.reference);
    let vm = vantare_domain::delta_trace::project(&nada, a.prefs);
    let mut m = modelo(&Contenido {
        valor: vm.current_text,
        aviso: vm.status_text.unwrap_or_default(),
        detalles: Details::from(&nada, a.prefs, &tabla),
    });
    if !texto.is_empty() {
        m.insert("aviso".into(), json!(texto));
    }
    Value::Object(m)
}
