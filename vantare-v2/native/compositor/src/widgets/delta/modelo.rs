//! De la foto al modelo: los textos y medidas de esta foto, y lo que se
//! recuerda entre una y otra.
#![allow(clippy::cast_possible_truncation, clippy::cast_precision_loss)]
#![allow(clippy::many_single_char_names)] // Tablero, ajustes, momento, modelo.
use serde_json::{Map, Value, json};
use vantare_domain::delta::{
    self, Banner, Board, Event, Pause, Phase, Reference, Sector, SectorTone, Tone,
};
use vantare_domain::format::{Language, PLACEHOLDER, Preferences, lap_time, waiting_text};
use vantare_domain::widget_settings::delta::{
    DELTA_REFERENCE_LEADER, DELTA_REFERENCE_OPTIMAL, DELTA_SIZE_BAR, DELTA_SIZE_EXPANDED,
    DELTA_TEMPLATE_CAPSULE, Settings,
};
use vantare_domain::widget_settings::look::{Accent, Look, Tone as Tono};
use vantare_domain::{Snapshot, SourceState};

use super::diseno;
use super::eficiencia;
use super::movimiento::Movimiento;
use crate::comun::pausa::{Foto, Pausa, Pintado};
use crate::widgets::Momento;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Formato {
    Pildora,
    Barra,
    Ampliado,
}

/// Los ajustes del usuario ya resueltos.
#[derive(Clone, Debug, PartialEq)]
#[allow(clippy::struct_excessive_bools)] // Opciones sueltas del usuario.
pub struct Ajustes {
    pub aspecto: Look,
    pub tono: Tono,
    pub acento: Accent,
    pub formato: Formato,
    pub referencia: Reference,
    pub barra: bool,
    pub sectores: bool,
    pub transparente: bool,
    pub marca: bool,
    /// Eficiencia: la cápsula en vez del instrumento.
    pub capsula: bool,
    pub prefs: Preferences,
}

impl Ajustes {
    pub fn de(ajustes: &Settings, prefs: Preferences) -> Self {
        let s = ajustes.normalized();
        Self {
            aspecto: s.design_system,
            tono: s.style,
            acento: s.accent,
            formato: match s.size.as_str() {
                DELTA_SIZE_BAR => Formato::Barra,
                DELTA_SIZE_EXPANDED => Formato::Ampliado,
                _ => Formato::Pildora,
            },
            referencia: match s.reference.as_str() {
                DELTA_REFERENCE_OPTIMAL => Reference::Optimal,
                DELTA_REFERENCE_LEADER => Reference::Leader,
                _ => Reference::PersonalBest,
            },
            barra: s.show_bar,
            sectores: s.show_sectors,
            transparente: s.transparent_background,
            marca: s.brand_visible == Some(true),
            capsula: s.template_id == DELTA_TEMPLATE_CAPSULE,
            prefs,
        }
    }
    pub fn es(&self) -> bool {
        self.prefs.language == Language::Es
    }
    pub fn elige(&self, es: &'static str, en: &'static str) -> &'static str {
        if self.es() { es } else { en }
    }
}

/// Cifras en base 8 del ancho de una barra: hasta 4095 píxeles.
pub const CIFRAS: usize = 4;
pub const OCHO: [&str; 8] = ["0", "1", "2", "3", "4", "5", "6", "7"];

/// Borde a píxel entero, como `efficiency::rect` del pintor actual.
fn pixel(v: f32) -> f32 {
    (v + 0.5).floor()
}

/// Un ancho en píxeles repartido en los separadores `<letra>0`… del diseño, que
/// es como una receta puede medir lo que diga el modelo.
#[allow(clippy::cast_sign_loss)] // Acotado a 0..4095.
fn medir(m: &mut Map<String, Value>, letra: char, pixeles: f32) {
    let mut n = pixeles.clamp(0.0, 4095.0) as usize;
    for i in 0..CIFRAS {
        m.insert(format!("{letra}{i}"), Value::from(OCHO[n % 8]));
        n /= 8;
    }
}

/// Lo que dura más que una foto.
#[derive(Default)]
pub struct Memoria {
    pausa: Pausa<Reference, Board>,
    antes: Option<Board>,
    movimiento: Movimiento,
    activa: bool,
}

impl Memoria {
    /// Algo se mueve o caduca: hay que volver a pintar sin foto nueva.
    pub fn activa(&self) -> bool {
        self.activa
    }

    pub fn pintar(&mut self, foto: &dyn Foto, a: &Ajustes, m: Momento) -> Value {
        let t = m.ahora;
        let calcular = |f: &Snapshot, r: &Reference| delta::project_reference(f, a.prefs, *r);
        let hecho = self
            .pausa
            .pintar(foto, &a.referencia, t, calcular, |b| b.player_present);
        let (b, en_pausa) = match hecho {
            Pintado::EnMarcha(b) => (b, false),
            Pintado::EnPausa(b) => (b, true),
        };
        if self.antes.as_ref() != Some(&b) {
            let antes = self.antes.as_ref();
            match a.aspecto {
                Look::Vantare => {
                    let destino = (diseno::valor_de_barra(&b), diseno::frenada_s());
                    self.movimiento.vantare(antes, &b, destino, t);
                }
                Look::Eficiencia => {
                    if let Some(antes) = antes {
                        self.movimiento.eficiencia(antes, &b, t);
                    }
                }
            }
        }
        let mut modelo = match a.aspecto {
            Look::Vantare => {
                if m.reducido {
                    self.movimiento.asentar();
                }
                vantare(&b, a, &self.movimiento, m)
            }
            Look::Eficiencia => de_eficiencia(&b, a, &self.movimiento, m),
        };
        self.activa = self.movimiento.mueve(t)
            && (a.aspecto == Look::Eficiencia || a.formato != Formato::Pildora)
            || match a.aspecto {
                Look::Vantare => {
                    a.formato != Formato::Pildora
                        && self.movimiento.destello(t, diseno::destello_s()) > 0.0
                }
                Look::Eficiencia => {
                    self.movimiento.aviso(t).is_some() || self.movimiento.cruce(t).0
                }
            };
        self.antes = Some(b);
        if en_pausa {
            modelo["pausa"] = json!(true);
            modelo["pausa_texto"] = json!(a.elige("EN PAUSA", "PAUSED"));
        }
        modelo
    }
}

/// Sin foto que enseñar, con un texto. El de espera es el estado de siempre.
pub fn de_texto(texto: &str, a: &Ajustes) -> Value {
    let quieto = Momento {
        ahora: 0.0,
        zoom: 1.0,
        reducido: true,
    };
    let mut m = Memoria::default().pintar(&Snapshot::default(), a, quieto);
    if texto == waiting_text(a.prefs.language, false) {
        return m;
    }
    if a.aspecto == Look::Vantare && a.formato != Formato::Pildora {
        m["mensaje_titulo"] = json!("");
        m["mensaje_pista"] = json!(texto);
        return m;
    }
    let (largo, cuantas) = match a.aspecto {
        Look::Vantare => (25, 3),
        Look::Eficiencia => (36, 2),
    };
    m["nota"] = json!(true);
    for (i, linea) in lineas(texto, largo, cuantas).into_iter().enumerate() {
        m[format!("nota_{}", i + 1)] = json!(linea);
    }
    m
}

/// Parte por palabras; lo que no quepa sigue en la última línea.
fn lineas(texto: &str, largo: usize, cuantas: usize) -> Vec<String> {
    let mut salida = vec![String::new()];
    for palabra in texto.split_whitespace() {
        let llenas = salida.len();
        if let Some(linea) = salida.last_mut() {
            let junto = linea.chars().count() + 1 + palabra.chars().count();
            if linea.is_empty() {
                palabra.clone_into(linea);
            } else if junto <= largo || llenas == cuantas {
                linea.push(' ');
                linea.push_str(palabra);
            } else {
                salida.push(palabra.to_owned());
            }
        }
    }
    salida
}

// ------------------------------------------------------------------- Vantare

/// Sin número que enseñar: aviso en su lugar.
fn sin_numero(b: &Board) -> bool {
    !b.player_present
        || matches!(b.source_state, SourceState::Waiting | SourceState::Lost)
        || b.phase == Phase::NoReference
}

/// `−0.214` (signo menos tipográfico) o `+0.382`.
fn con_signo(segundos: f64) -> String {
    let texto = format!("{:.3}", segundos.abs());
    if segundos < 0.0 && texto != "0.000" {
        format!("\u{2212}{texto}")
    } else {
        format!("+{texto}")
    }
}

fn mensaje(b: &Board, a: &Ajustes) -> (&'static str, &'static str) {
    if b.player_present && b.phase == Phase::NoReference {
        (
            a.elige("SIN REFERENCIA", "NO REFERENCE"),
            a.elige(
                "Completa una vuelta lanzada para empezar",
                "Complete a flying lap to start",
            ),
        )
    } else if matches!(b.source_state, SourceState::Waiting | SourceState::Lost) {
        (
            waiting_text(a.prefs.language, true),
            a.elige(
                "Abre el simulador y entra en una sesión",
                "Open the simulator and join a session",
            ),
        )
    } else {
        (
            a.elige("SIN COCHE PROPIO", "NO CAR OF YOUR OWN"),
            a.elige("Modo espectador", "Spectator mode"),
        )
    }
}

fn vantare(b: &Board, a: &Ajustes, mov: &Movimiento, m: Momento) -> Value {
    let calla = sin_numero(b);
    let numero = match b.phase {
        _ if calla => "-.---".to_owned(),
        Phase::Paused(_) => "—.———".to_owned(),
        _ => b.delta_s.map_or_else(|| PLACEHOLDER.into(), con_signo),
    };
    let tono = match b.phase {
        Phase::Live if !calla => {
            if b.delta_s.is_some_and(|d| d < 0.0) {
                "gana"
            } else {
                "pierde"
            }
        }
        _ => "gris",
    };
    let detalle = match b.phase {
        _ if calla => "",
        Phase::Invalid => a.elige(
            "Vuelta invalidada · límites de pista",
            "Lap invalidated · track limits",
        ),
        Phase::Paused(Pause::Pits) => a.elige("En boxes", "In the pits"),
        Phase::Paused(Pause::OutLap) => a.elige("Vuelta de salida", "Out lap"),
        Phase::Paused(Pause::Fcy) => a.elige("FCY · en pausa", "FCY · paused"),
        _ => a.elige("Predicha ", "Predicted "),
    };
    let viva = !calla && b.phase == Phase::Live;
    let vuelta = a.elige("Vuelta", "Lap");
    let vuelta = match (b.lap, b.sector) {
        (Some(v), Some(s)) if !calla => format!("{vuelta} {v} · S{s}"),
        (Some(v), None) if !calla => format!("{vuelta} {v}"),
        _ => String::new(),
    };
    let (aviso, aviso_texto) = match b.banner {
        Some(Banner::InPits) => ("boxes", a.elige("EN BOXES", "IN THE PITS")),
        Some(Banner::FullCourseYellow) if !waiting(b) => ("fcy", "FCY"),
        _ => ("ninguno", ""),
    };
    let (titulo, pista) = if calla { mensaje(b, a) } else { ("", "") };
    let [menos, cero, mas] = if calla {
        <[String; 3]>::default()
    } else {
        diseno::escala()
    };
    let mut o = json!({
        "en_garaje": false, "pausa": false, "pausa_texto": "",
        "nota": false, "nota_1": "", "nota_2": "", "nota_3": "",
        "escala_menos": menos, "escala_cero": cero, "escala_mas": mas,
        "aviso": aviso, "aviso_visible": aviso != "ninguno", "aviso_texto": aviso_texto,
        "aviso_derecha": a.elige("delta en pausa", "delta paused"),
        "referencia": lap_time(b.reference_lap_s),
        "mensaje": calla, "mensaje_titulo": titulo, "mensaje_pista": pista,
        "numero_tono": tono, "invalida": !calla && b.phase == Phase::Invalid,
        "detalle": detalle,
        "predicha": if viva { lap_time(b.predicted_s) } else { String::new() },
        "vuelta": vuelta,
        "destello": if calla { 0.0 } else { mov.destello(m.ahora, diseno::destello_s()) },
        "avisos": uno(aviso != "ninguno"), "mensajes": uno(calla),
        "sectores": sectores(b, a),
    });
    let geometria = diseno::Pista::de(a);
    let valor = if viva && a.barra {
        mov.barra(m.ahora)
    } else {
        0.0
    };
    let largo = geometria.mitad * valor.abs();
    let izquierda = pixel((geometria.centro - if valor < 0.0 { largo } else { 0.0 }) * m.zoom);
    let derecha = pixel((geometria.centro + if valor < 0.0 { 0.0 } else { largo }) * m.zoom);
    let curso = en_curso(b, a, m.zoom);
    o["sector_x"] = json!(curso.0);
    o["sector_gana"] = json!(b.delta_s.is_some_and(|d| d < 0.0));
    o["barra_x"] = json!(izquierda);
    o["barra_tono"] = json!(if valor < 0.0 { "gana" } else { "pierde" });
    if let Some(o) = o.as_object_mut() {
        medir(o, 's', curso.1);
        medir(o, 'b', derecha - izquierda);
        medir(
            o,
            'p',
            pixel(diseno::ancho_de_pildora(&numero, calla) * m.zoom),
        );
        o.insert("numero".into(), Value::String(numero));
    }
    o
}

/// Una lista con un elemento, o vacía.
fn uno(hay: bool) -> Value {
    if hay {
        json!([{ "id": "uno" }])
    } else {
        json!([])
    }
}

fn waiting(b: &Board) -> bool {
    !b.player_present || matches!(b.source_state, SourceState::Waiting | SourceState::Lost)
}

/// Los sectores que se enseñan: ninguno si el delta no está en marcha.
fn visibles<'a>(b: &'a Board, a: &Ajustes) -> &'a [Sector] {
    let gris = matches!(b.phase, Phase::Invalid | Phase::Paused(_));
    if a.formato != Formato::Ampliado || !a.sectores || gris || sin_numero(b) {
        return &[];
    }
    &b.sectors[..b.sectors.len().min(diseno::MAX_SECTORES)]
}

/// Principio y ancho, en píxeles, de lo recorrido del sector en curso.
fn en_curso(b: &Board, a: &Ajustes, zoom: f32) -> (f32, f32) {
    let sectores = visibles(b, a);
    let parte = sectores.iter().enumerate().find_map(|(i, s)| match s {
        Sector::Live(Some(p)) => Some((i, *p as f32)),
        _ => None,
    });
    let Some((i, parte)) = parte else {
        return (0.0, 0.0);
    };
    let pista = diseno::Pista::de(a);
    let celda = pista.celda(sectores.len());
    let x = pista.sector_x(i, celda);
    let izquierda = pixel(x * zoom);
    (izquierda, pixel((x + celda * parte) * zoom) - izquierda)
}

fn sectores(b: &Board, a: &Ajustes) -> Vec<Value> {
    let sectores = visibles(b, a);
    // Lo del sector en curso: la diferencia total menos la de los ya cerrados.
    let cerrados: Option<f64> = sectores
        .iter()
        .map_while(|s| match s {
            Sector::Done(_, d) => Some(*d),
            _ => None,
        })
        .sum();
    let en_curso = b.delta_s.zip(cerrados).map(|(total, hecho)| total - hecho);
    sectores
        .iter()
        .enumerate()
        .map(|(i, s)| {
            let (tono, valor) = match s {
                Sector::Done(t, d) => (
                    match t {
                        SectorTone::SessionBest => "sesion",
                        SectorTone::PersonalBest => "personal",
                        SectorTone::Slower => "lento",
                    },
                    *d,
                ),
                Sector::Live(_) => ("ninguno", en_curso),
                Sector::Pending => ("ninguno", None),
            };
            let titulo = if matches!(s, Sector::Live(_)) {
                format!("S{} · {}", i + 1, a.elige("en curso", "live"))
            } else {
                format!("S{}", i + 1)
            };
            json!({
                "id": i.to_string(), "titulo": titulo, "tono": tono,
                "valor": valor.map_or_else(|| PLACEHOLDER.into(), con_signo),
            })
        })
        .collect()
}

// ---------------------------------------------------------------- Eficiencia

fn nombre(tono: Tone) -> &'static str {
    match tono {
        Tone::Gaining => "gana",
        Tone::Losing => "pierde",
        Tone::Neutral => "neutro",
    }
}

fn de_eficiencia(b: &Board, a: &Ajustes, mov: &Movimiento, m: Momento) -> Value {
    let relleno = if m.reducido {
        super::movimiento::geometria(b)
    } else {
        mov.relleno(b, m.ahora)
    };
    let (inicio, largo) = eficiencia::pista(a.capsula);
    let x = inicio + largo * relleno[0];
    let izquierda = pixel(x * m.zoom);
    let derecha = pixel((x + largo * relleno[1]) * m.zoom);
    let hay = derecha > izquierda;
    let cola = eficiencia::COLA * m.zoom;
    let aviso = mov.aviso(m.ahora);
    let (cruce, cruce_tono) = mov.cruce(m.ahora);
    let mut o = json!({
        "en_garaje": false, "pausa": false, "pausa_texto": "",
        "nota": false, "nota_1": "", "nota_2": "",
        "estado": b.status_text(a.prefs.language).unwrap_or_default(),
        "numero": b.delta_text(),
        "flecha": match b.tone {
            Tone::Gaining => "▲",
            Tone::Losing => "▼",
            Tone::Neutral => "",
        },
        "tono": nombre(b.tone),
        "cruce": cruce, "cruce_tono": cruce_tono.map_or("neutro", nombre),
        "aviso_mejor": aviso == Some(Event::PersonalBest), "aviso_ultima": aviso.is_some(),
        "mejor": b.best_text(), "ultima": b.last_text(),
        "barra_x": izquierda,
        "cola_izquierda": hay && izquierda - cola >= pixel(inicio * m.zoom),
        "cola_derecha": hay && derecha + cola <= pixel((inicio + largo) * m.zoom),
    });
    let texto = |k: &str| o[k].as_str().unwrap_or_default();
    let pastilla = eficiencia::ancho_de_pastilla(texto("flecha"), texto("numero"));
    let desde = (eficiencia::ANCHO - pastilla) / 2.0;
    let principio = pixel(desde * m.zoom);
    o["pastilla_x"] = json!(principio);
    if let Some(o) = o.as_object_mut() {
        medir(o, 'b', derecha - izquierda);
        medir(o, 'p', pixel((desde + pastilla) * m.zoom) - principio);
    }
    o
}
