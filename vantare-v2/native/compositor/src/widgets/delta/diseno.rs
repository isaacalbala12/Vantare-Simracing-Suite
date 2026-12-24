//! El aspecto Vantare, con la geometría de `native/ui/src/delta/vantare.rs`:
//! píldora de 150, barra de 380 y ampliado de 768.
//!
//! Cada cosa que cambia sola va en su capa: con una centésima más se repintan
//! el número, la predicha y el relleno de la barra, nunca el panel.
#![allow(clippy::many_single_char_names)] // Geometría: x, y, w, h, o, t.
use serde_json::{Value, json};
use vantare_domain::SourceState;
use vantare_domain::delta::{Board, Phase, Reference};

use super::modelo::{Ajustes, CIFRAS, Formato, OCHO};
use crate::comun::obra::{Diseno, Obra, PAUSA, alfa, caja, con, lineal, mapa, visible};
use crate::comun::vantare;

pub const MAX_SECTORES: usize = 16;
/// Entre la etiqueta y el número de la píldora.
const HUECO_PILDORA: f32 = 14.0;
const ALTO_PILDORA: f32 = 34.0;
/// Lo que baja la franja de boxes o FCY todo lo demás.
const FRANJA: f32 = 27.0;
const HUECO_SECTORES: f32 = 6.0;

fn obra(a: &Ajustes, zoom: f32) -> Obra {
    Obra::nueva(a.tono, a.acento, zoom)
}

/// Un número del estilo sin tener ajustes delante.
fn estilo(ruta: &str) -> f32 {
    use vantare_domain::widget_settings::look::{Accent, Tone};
    Obra::nueva(Tone::Neo, Accent::Red, 1.0).n(ruta)
}

pub fn frenada_s() -> f64 {
    f64::from(estilo("delta.ease_ms")) / 1000.0
}

pub fn destello_s() -> f64 {
    f64::from(estilo("motion.flash_ms")) / 1000.0
}

/// Parte de media barra, con signo: negativo crece a la izquierda.
#[allow(clippy::cast_possible_truncation)]
pub fn valor_de_barra(b: &Board) -> f32 {
    b.delta_s
        .filter(|_| b.phase == Phase::Live && b.source_state == SourceState::Live)
        .map_or(0.0, |d| {
            (d as f32 / estilo("delta.range_s").max(0.01)).clamp(-1.0, 1.0)
        })
}

fn ancho(o: &Obra, a: &Ajustes) -> f32 {
    o.n(match a.formato {
        Formato::Pildora => "delta.pill_width",
        Formato::Barra => "delta.width_bar",
        Formato::Ampliado => "delta.width_expanded",
    })
}

/// Dónde cae la barra, en puntos naturales.
pub struct Pista {
    margen: f32,
    interior: f32,
    pub centro: f32,
    pub mitad: f32,
}

impl Pista {
    pub fn de(a: &Ajustes) -> Self {
        let o = obra(a, 1.0);
        let margen = o.var("padding_x");
        let interior = ancho(&o, a) - 2.0 * margen;
        Self {
            margen,
            interior,
            centro: margen + interior / 2.0,
            mitad: interior / 2.0,
        }
    }
    /// Ancho de cada sector si son `cuantos`.
    #[allow(clippy::cast_precision_loss)]
    pub fn celda(&self, cuantos: usize) -> f32 {
        let n = cuantos.max(1) as f32;
        (self.interior - HUECO_SECTORES * (n - 1.0)) / n
    }
    #[allow(clippy::cast_precision_loss)]
    pub fn sector_x(&self, i: usize, celda: f32) -> f32 {
        self.margen + i as f32 * (celda + HUECO_SECTORES)
    }
}

/// Alto de lo que va bajo el margen superior, sin él ni el inferior.
fn alto_cuerpo(o: &Obra, a: &Ajustes) -> f32 {
    o.var("header_height")
        + o.var("header_gap")
        + alto_grande(o)
        + if a.barra {
            o.n("delta.bar") + o.n("delta.tick_labels")
        } else {
            0.0
        }
        + if a.formato == Formato::Ampliado && a.sectores {
            o.n("delta.sector_height")
        } else {
            0.0
        }
}

fn alto_grande(o: &Obra) -> f32 {
    o.n("delta.message_height").max(o.n("delta.big_height"))
}

/// Con la franja, haya aviso o no, y el hueco de la pausa.
pub fn tamano(a: &Ajustes) -> (f32, f32) {
    let o = obra(a, 1.0);
    let alto = if a.formato == Formato::Pildora {
        o.n("delta.pill_height")
    } else {
        2.0 * o.var("padding_y") + alto_cuerpo(&o, a) + FRANJA
    };
    (ancho(&o, a), alto + PAUSA)
}

/// Avance de cada letra del número de la píldora, en milésimas de su tamaño
/// (Rajdhani 600; sin número, Space Mono). El panel mide lo que su texto y un
/// modelo no puede medir: `pruebas::la_pildora_mide_su_texto` lo comprueba.
fn avance(letra: char, mono: bool) -> f32 {
    if mono {
        return 612.0;
    }
    match letra {
        '1' => 327.0,
        '2' => 487.0,
        '3' => 504.0,
        '4' | '8' => 533.0,
        '5' => 497.0,
        '6' | '9' => 515.0,
        '7' => 412.0,
        '.' => 199.0,
        '+' | '\u{2212}' => 549.0,
        '—' => 597.0,
        _ => 528.0,
    }
}

/// «DELTA» en su letra (Inter 400 a 11 con 0,3 de más).
const ETIQUETA: f32 = 34.967;

pub fn ancho_de_pildora(numero: &str, mudo: bool) -> f32 {
    let tamano = estilo("delta.pill_value") - if mudo { 2.0 } else { 0.0 };
    let texto: f32 = numero.chars().map(|c| avance(c, mudo)).sum::<f32>() * tamano / 1000.0;
    (2.0 * MARGEN_PILDORA + ETIQUETA + HUECO_PILDORA + texto).min(estilo("delta.pill_width"))
}
const MARGEN_PILDORA: f32 = 17.0;

/// Cajas invisibles que miden la cifra `<campo>0`, `1`… (en base 8) por su peso
/// en píxeles: lo que las envuelve mide la suma. Solo las que hacen falta para
/// llegar a `tope` píxeles.
#[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)] // Medidas de pantalla.
pub fn separadores(campo: &str, tope: f32) -> Vec<Value> {
    let tope = tope.ceil().clamp(1.0, 4095.0) as u32;
    (0..CIFRAS)
        .filter(|i| tope >> (3 * i) > 0)
        .map(|i| {
            let estados: Vec<Value> = OCHO
                .iter()
                .zip(0_u32..)
                .skip(1)
                .filter(|(_, n)| n << (3 * i) <= tope)
                .map(|(cifra, n)| {
                    json!({
                        "cuando": format!("{campo}{i}={cifra}"),
                        "estilo": { "ancho": n << (3 * i) },
                    })
                })
                .collect();
            json!({
                "tipo": "caja", "id": format!("px{i}"),
                "estilo": { "ancho": 0, "encoger": 0 }, "estados": estados,
            })
        })
        .collect()
}

/// Una línea de texto: su tipografía, lo que baja y su color.
#[derive(Clone)]
struct Letra {
    fuente: Value,
    dy: f32,
    color: String,
    /// Otra tipografía cuando no hay número.
    muda: Option<Value>,
}

/// Los rótulos de un widget, con sombra si va sin fondo.
struct Taller<'a> {
    o: &'a Obra,
    transparente: bool,
}

impl Taller<'_> {
    /// Sin fondo, los grises suben para leerse sobre el juego.
    fn tinta(&self, color: &str) -> String {
        if self.transparente && color == self.o.var_c("header_color") {
            self.o.c("text")
        } else if self.transparente && color == self.o.c("muted") {
            self.o.c("header_em")
        } else {
            color.to_owned()
        }
    }
    fn letra(&self, fuente: Value, color: &str) -> Letra {
        Letra {
            fuente,
            dy: 0.0,
            color: self.tinta(color),
            muda: None,
        }
    }
    fn cuerpo(&self, tamano: f32, alto: f32, color: &str) -> Letra {
        self.letra(self.o.cuerpo(tamano, alto), color)
    }
    fn mono(&self, tamano: f32, alto: f32, color: &str) -> Letra {
        self.letra(self.o.mono(tamano, alto), color)
    }
    fn display(&self, tamano: f32, interletra: f32, alto: f32, color: &str) -> Letra {
        Letra {
            dy: self.o.n("fonts.display_baseline"),
            ..self.letra(self.o.display(tamano, interletra, alto), color)
        }
    }
    /// Desplazamientos y colores: las sombras de `Kit::label_shadow` y el texto.
    fn pasadas(&self, color: &str) -> Vec<(f32, f32, String)> {
        let mut p = Vec::new();
        if self.transparente {
            for (x, y) in [(-1.0, 0.0), (1.0, 0.0), (0.0, -1.0), (0.0, 2.0)] {
                p.push((x, y, alfa("#000000", 0.35)));
            }
            p.push((0.0, 1.0, alfa("#000000", 0.9)));
        }
        p.push((0.0, 0.0, color.to_owned()));
        p
    }
    /// Texto en una caja fija, en su propia capa si `suelto`.
    fn fijo(
        &self,
        id: &str,
        campo: &str,
        caja_: (f32, f32, f32, f32),
        l: &Letra,
        (alinear, suelto): (&str, bool),
    ) -> Value {
        let (x, y, w, h) = caja_;
        if !self.transparente && l.muda.is_none() {
            let mut estilo = con(
                self.o.en(x, y + l.dy, w, h),
                json!({ "color": l.color, "alinear_texto": alinear }),
            );
            estilo["tipo"] = l.fuente.clone();
            return json!({
                "tipo": "texto", "id": id, "capa": suelto, "texto": campo, "estilo": estilo,
            });
        }
        let hijos: Vec<Value> = self
            .pasadas(&l.color)
            .into_iter()
            .enumerate()
            .map(|(i, (dx, dy, color))| {
                let mut estilo = con(
                    self.o.en(dx, l.dy + dy, w, h),
                    json!({ "color": color, "alinear_texto": alinear }),
                );
                estilo["tipo"] = l.fuente.clone();
                let mut nodo = json!({
                    "tipo": "texto", "id": format!("t{i}"), "texto": campo, "estilo": estilo,
                });
                if let Some(muda) = &l.muda {
                    nodo["estados"] = json!([{ "cuando": "mensaje", "estilo": {
                        "tipo": muda, "arriba": self.o.px(dy),
                    } }]);
                }
                nodo
            })
            .collect();
        json!({
            "tipo": "caja", "id": id, "capa": suelto,
            "estilo": self.o.en(x, y, w, h), "hijos": hijos,
        })
    }
    /// Texto que ocupa lo que mide, para ponerlo en fila.
    fn suelto(&self, id: &str, campo: &str, alto: f32, l: &Letra, capa: bool) -> Value {
        let o = self.o;
        if !self.transparente {
            return json!({ "tipo": "texto", "id": id, "capa": capa, "texto": campo, "estilo": {
                "arriba": o.px(l.dy), "alto": o.px(alto), "encoger": 0,
                "tipo": l.fuente, "color": l.color,
            } });
        }
        let mut pasadas = self.pasadas(&l.color);
        let propio = pasadas.pop().map_or_else(String::new, |p| p.2);
        let mut hijos: Vec<Value> = pasadas
            .into_iter()
            .enumerate()
            .map(|(i, (dx, dy, color))| {
                json!({ "tipo": "texto", "id": format!("s{i}"), "texto": campo, "estilo": {
                    "posicion": "absoluta", "izquierda": o.px(dx), "derecha": o.px(-dx - 4.0),
                    "arriba": o.px(l.dy + dy), "alto": o.px(alto),
                    "tipo": l.fuente, "color": color,
                } })
            })
            .collect();
        hijos.push(
            json!({ "tipo": "texto", "id": "t", "texto": campo, "estilo": {
                "arriba": o.px(l.dy), "alto": o.px(alto), "encoger": 0,
                "tipo": l.fuente, "color": propio,
            } }),
        );
        json!({
            "tipo": "caja", "id": id, "capa": capa,
            "estilo": { "alto": o.px(alto), "encoger": 0 }, "hijos": hijos,
        })
    }
}

/// El aviso de pausa de hoy, bajo el widget: para lo que no tiene panel entero.
fn pausa(o: &Obra, ancho: f32, y: f32) -> Value {
    let letra = o.fuente("Inter", 600, 11.0, 0.22, 18.0);
    let mut aviso = json!({
        "tipo": "texto", "id": "pausa_texto", "texto": "{pausa_texto}",
        "estilo": con(o.en(8.0, 3.0, ancho - 16.0, 18.0), json!({ "color": "#ffffff" })),
    });
    aviso["estilo"]["tipo"] = letra;
    visible(
        json!({
            "tipo": "caja", "id": "pausa",
            "estilo": con(o.en(0.0, y, ancho, PAUSA), json!({ "fondo": "#101113f2" })),
            "hijos": [aviso],
        }),
        "pausa",
    )
}

pub fn diseno(a: &Ajustes, zoom: f32) -> Diseno {
    let o = obra(a, zoom);
    let t = Taller {
        o: &o,
        transparente: a.transparente,
    };
    let raiz = if a.formato == Formato::Pildora {
        pildora(&t)
    } else {
        panel(&t, a)
    };
    let gris = o.color("delta.grey");
    let apagado = t.tinta(&o.c("muted"));
    let colores = json!({
        "numero": mapa(&[("gris", gris), ("gana", o.c("gain")), ("pierde", o.c("loss"))]),
        "sector": mapa(&[
            ("ninguno", o.c("sector_pending")),
            ("sesion", o.c("purple")),
            ("personal", o.c("green")),
            ("lento", o.c("yellow")),
        ]),
        "sector_valor": mapa(&[
            ("ninguno", apagado),
            ("sesion", o.c("purple")),
            ("personal", o.c("gain")),
            ("lento", o.c("yellow")),
        ]),
    });
    vantare::diseno(
        &o,
        ("delta", "delta/1"),
        &raiz,
        colores,
        include_str!("delta.modelo.json"),
    )
}

// ------------------------------------------------------------------- píldora

fn pildora(t: &Taller) -> Value {
    let o = t.o;
    let ancho = o.n("delta.pill_width");
    let alto = o.n("delta.pill_height");
    let margen = MARGEN_PILDORA - if t.transparente { 1.0 } else { 0.0 };
    let mut numero = t.display(
        o.n("delta.pill_value"),
        0.0,
        ALTO_PILDORA,
        "$color.numero.{numero_tono}",
    );
    numero.muda = Some(o.mono(o.n("delta.pill_value") - 2.0, ALTO_PILDORA));
    let etiqueta = t.cuerpo(o.n("delta.pill_label"), ALTO_PILDORA, &o.c("muted"));
    let etiqueta = Letra {
        fuente: o.fuente("Inter", 400, o.n("delta.pill_label"), 0.3, ALTO_PILDORA),
        ..etiqueta
    };
    let x = margen + ETIQUETA + HUECO_PILDORA;
    let mut contenido = Vec::new();
    if !t.transparente {
        // El mismo panel, con el ancho de su texto.
        let mut fondo = vantare::panel(o, ancho, Vec::new());
        fondo["id"] = json!("fondo");
        fondo["capa"] = json!(true);
        if let Some(e) = fondo["estilo"].as_object_mut() {
            e.remove("ancho");
        }
        fondo["estilo"] = con(
            fondo["estilo"].take(),
            json!({
                "posicion": "absoluta", "izquierda": 0, "arriba": 0,
                "alto": o.px(ALTO_PILDORA), "direccion": "fila",
            }),
        );
        fondo["hijos"] = json!(separadores("p", o.px(ancho)));
        contenido.push(fondo);
    }
    contenido.push(t.fijo(
        "etiqueta",
        "DELTA",
        (margen, 0.0, ETIQUETA + HUECO_PILDORA, ALTO_PILDORA),
        &etiqueta,
        ("inicio", true),
    ));
    contenido.push(t.fijo(
        "numero",
        "{numero}",
        (x, 0.0, ancho - x, ALTO_PILDORA),
        &numero,
        ("inicio", true),
    ));
    let normal = visible(
        json!({
            "tipo": "caja", "id": "normal", "estilo": o.en(0.0, 0.0, ancho, alto),
            "hijos": contenido,
        }),
        "!nota",
    );
    json!({
        "tipo": "caja", "id": "panel",
        "estilo": { "ancho": o.px(ancho), "alto": o.px(alto + PAUSA) },
        "hijos": [normal, pausa(o, ancho, alto), nota(o, ancho, alto + PAUSA)],
    })
}

/// Lo que dice `sin_datos`: en la píldora no cabe en otro sitio.
fn nota(o: &Obra, ancho: f32, alto: f32) -> Value {
    let hijos: Vec<Value> = (0_u8..3)
        .map(|i| {
            let mut estilo = con(
                o.en(4.0, 8.0 + 14.0 * f32::from(i), ancho - 8.0, 14.0),
                json!({ "color": o.c("text"), "alinear_texto": "centro" }),
            );
            estilo["tipo"] = o.fuente("Inter", 500, 10.0, 0.0, 14.0);
            let n = i + 1;
            json!({
                "tipo": "texto", "id": format!("nota_{n}"),
                "texto": format!("{{nota_{n}}}"), "estilo": estilo,
            })
        })
        .collect();
    let fondo = json!({
        "fondo": lineal(180.0, &o.var_c("top"), &o.var_c("bottom")),
        "borde": { "ancho": o.px(1.0), "color": o.var_c("border") },
        "radio": o.px(o.var("radius")),
    });
    visible(
        json!({
            "tipo": "caja", "id": "nota",
            "estilo": con(o.en(0.0, 0.0, ancho, alto), fondo), "hijos": hijos,
        }),
        "nota",
    )
}

// ----------------------------------------------------------- barra y ampliado

/// Un grupo que casi nunca se ve, en una lista de cero o un elemento: vacía no
/// cuesta nada, mientras que oculto se calcularía en cada foto.
fn si_hay(lista: &str, mut grupo: Value) -> Value {
    if let Some(g) = grupo.as_object_mut() {
        g.remove("visible");
    }
    json!({
        "tipo": "lista", "id": lista, "de": lista, "como": "uno", "clave": "id",
        "estilo": { "posicion": "absoluta", "izquierda": 0, "arriba": 0 },
        "plantilla": grupo,
    })
}

fn panel(t: &Taller, a: &Ajustes) -> Value {
    let o = t.o;
    let ancho = ancho(o, a);
    let margen = o.var("padding_y");
    // La franja común, con los huecos de este widget.
    let mut franja = vantare::franja(o, ancho);
    franja["estilo"]["alto"] = json!(o.px(margen));
    franja["estados"][0]["estilo"]["alto"] = json!(o.px(margen + FRANJA));
    if let Some(banda) = franja["hijos"].as_array_mut().and_then(Vec::pop) {
        franja["hijos"] = json!([si_hay("avisos", banda)]);
    }
    let mut y = o.var("header_height") + o.var("header_gap");
    let mut hijos = cabecera(t, a, ancho);
    hijos.extend(grande(t, a, ancho, y));
    y += alto_grande(o);
    if a.barra {
        hijos.extend(barra(t, ancho, y));
        y += o.n("delta.bar") + o.n("delta.tick_labels");
    }
    if a.formato == Formato::Ampliado && a.sectores {
        hijos.extend(sectores(t, ancho, y));
    }
    let alto = alto_cuerpo(o, a);
    if t.transparente {
        let cuerpo = o.seccion("cuerpo", alto + margen, None, &hijos);
        return json!({
            "tipo": "caja", "id": "panel",
            "estilo": { "ancho": o.px(ancho), "alto": o.px(tamano(a).1), "direccion": "columna" },
            "hijos": [franja, cuerpo, pausa(o, ancho, tamano(a).1 - PAUSA)],
        });
    }
    // `panel` añade un punto al margen de abajo.
    let cuerpo = o.seccion("cuerpo", alto - 1.0, None, &hijos);
    vantare::panel(o, ancho, vec![franja, cuerpo])
}

fn nombre(r: Reference, a: &Ajustes) -> &'static str {
    match r {
        Reference::PersonalBest => a.elige("Mejor", "Best"),
        Reference::Optimal => a.elige("Óptima", "Optimal"),
        Reference::Leader => a.elige("Líder", "Leader"),
        Reference::SessionBest | Reference::PreviousLap => a.elige("No disponible", "Unavailable"),
    }
}

fn cabecera(t: &Taller, a: &Ajustes, ancho: f32) -> Vec<Value> {
    let o = t.o;
    let margen = o.var("padding_x");
    let interior = ancho - 2.0 * margen;
    let raya = o.var("header_rule");
    let alto = o.var("header_height") - if raya > 0.0 { 6.0 } else { 0.0 };
    let (tamano, interletra) = (o.var("header_size"), o.var("header_tracking"));
    let color = o.var_c("header_color");
    let titulo = if o.var_si("header_display") {
        t.display(tamano, interletra, alto, &color)
    } else {
        t.letra(o.fuente("Inter", 400, tamano, interletra, alto), &color)
    };
    let mut derecha = if a.formato == Formato::Ampliado {
        vec![referencias(t, a)]
    } else {
        let letra = t.mono(o.n("fonts.mono_small"), alto, &o.c("header_em"));
        vec![t.suelto("referencia", "{referencia}", alto, &letra, true)]
    };
    if a.marca {
        derecha.push(vantare::marca(o, alto, &color));
    }
    let mut hijos = vec![
        t.fijo(
            "titulo",
            &format!("DELTA · VS {}", nombre(a.referencia, a).to_uppercase()),
            (margen, 0.0, interior, alto),
            &titulo,
            ("inicio", false),
        ),
        json!({
            "tipo": "caja", "id": "cabecera_derecha",
            "estilo": con(o.en(margen, 0.0, interior, alto), json!({
                "direccion": "fila", "justificar": "fin", "alinear": "centro",
                "hueco": o.px(o.n("brand.margin")),
            })),
            "hijos": derecha,
        }),
    ];
    if raya > 0.0 {
        let y = o.var("header_height") - 1.0;
        hijos.push(caja(
            "cabecera_raya",
            con(
                o.en(margen, y, interior, 1.0),
                json!({ "fondo": alfa(&o.acento(), raya) }),
            ),
        ));
    }
    hijos
}

/// Las tres referencias del ampliado, con la elegida resaltada.
fn referencias(t: &Taller, a: &Ajustes) -> Value {
    let o = t.o;
    let alto = o.n("delta.segment_height");
    let hijos: Vec<Value> = [
        ("mejor", Reference::PersonalBest),
        ("optima", Reference::Optimal),
        ("lider", Reference::Leader),
    ]
    .into_iter()
    .map(|(id, r)| {
        let elegida = r == a.referencia;
        let color = o.c(if elegida { "text" } else { "value" });
        let letra = t.cuerpo(o.n("fonts.small"), alto, &color);
        let mut estilo = json!({ "alto": o.px(alto), "relleno": [0, o.px(10.0)], "encoger": 0 });
        if elegida {
            estilo = con(
                estilo,
                json!({
                    "radio": o.px(4.0), "fondo": alfa(&o.acento(), 0.25),
                    "borde": { "ancho": o.px(1.0), "color": alfa(&o.acento(), 0.5) },
                }),
            );
        }
        if !t.transparente {
            let mut n = t.suelto(id, nombre(r, a), alto, &letra, false);
            n["estilo"] = con(n["estilo"].take(), estilo);
            return n;
        }
        json!({
            "tipo": "caja", "id": id, "estilo": estilo,
            "hijos": [t.suelto("nombre", nombre(r, a), alto, &letra, false)],
        })
    })
    .collect();
    json!({
        "tipo": "caja", "id": "referencias",
        "estilo": { "direccion": "fila", "encoger": 0 }, "hijos": hijos,
    })
}

/// El número con la predicha y la vuelta, o el mensaje que ocupa su sitio.
fn grande(t: &Taller, a: &Ajustes, ancho: f32, y: f32) -> Vec<Value> {
    let o = t.o;
    let margen = o.var("padding_x");
    let interior = ancho - 2.0 * margen;
    let alto = o.n("delta.big");
    let fila = o.g("row_height");
    let sangria = margen - o.g("player_bleed");
    let morado = o.c("purple");
    let angulo = if o.var_si("player_vertical") {
        180.0
    } else {
        90.0
    };
    let destello = caja(
        "destello",
        con(
            o.en(sangria, (alto - fila) / 2.0, ancho - 2.0 * sangria, fila),
            json!({
                "opacidad": "{destello}", "radio": o.px(o.var("player_radius")),
                "fondo": lineal(
                    angulo,
                    &alfa(&morado, o.var("player_from")),
                    &alfa(&morado, o.var("player_to")),
                ),
            }),
        ),
    );
    // En fila, `arriba` no mueve un texto: lo que baja la letra es relleno.
    let mut cifra = t.display(alto, 0.5, alto, "$color.numero.{numero_tono}");
    let baja = std::mem::take(&mut cifra.dy);
    let numero = json!({
        "tipo": "caja", "id": "numero", "capa": true,
        "estilo": { "alto": o.px(alto + baja), "encoger": 0, "relleno": [o.px(baja), 0, 0, 0] },
        "hijos": [t.suelto("cifra", "{numero}", alto, &cifra, false), {
            // En el flujo y subido: así mide lo que el número.
            "tipo": "caja", "id": "tachado",
            "estilo": {
                "alto": o.px(2.0), "encoger": 0, "radio": o.px(1.0), "y": o.px(-alto / 2.0 - baja),
            },
            "estados": [{ "cuando": "invalida", "estilo": { "fondo": o.color("delta.grey") } }],
        }],
    });
    // La predicha comparte la línea de base de la cifra grande.
    let (hasta_la_base, alto_texto) = (12.0, alto - 6.0);
    let menudo = t.cuerpo(o.n("fonts.small"), alto_texto, &o.c("muted"));
    let predicha = t.mono(o.n("fonts.mono"), alto_texto, &o.c("text"));
    let mut hijos = vec![
        destello,
        json!({
            "tipo": "caja", "id": "linea",
            "estilo": con(o.en(margen, 0.0, interior, alto), json!({
                "direccion": "fila", "alinear": "inicio", "hueco": o.px(12.0),
            })),
            "hijos": [numero, {
                "tipo": "caja", "id": "detalles", "capa": true,
                "estilo": {
                    "direccion": "fila", "encoger": 0, "alinear": "inicio",
                    "relleno": [o.px(hasta_la_base), 0, 0, 0],
                },
                "hijos": [
                    t.suelto("detalle", "{detalle}", alto_texto, &menudo, false),
                    t.suelto("predicha", "{predicha}", alto_texto, &predicha, true),
                ],
            }],
        }),
    ];
    if a.formato == Formato::Ampliado {
        hijos.push(t.fijo(
            "vuelta",
            "{vuelta}",
            (margen, hasta_la_base, interior, alto_texto),
            &menudo,
            ("fin", false),
        ));
    }
    let numero = json!({
        "tipo": "caja", "id": "grande",
        "estilo": o.en(0.0, y, ancho, alto_grande(o)), "hijos": hijos,
    });
    let titulo = o.n("fonts.wait_title");
    let mensaje = json!({
        "tipo": "caja", "id": "mensaje",
        "estilo": o.en(0.0, y, ancho, alto_grande(o)),
        "hijos": [
            t.fijo(
                "mensaje_titulo", "{mensaje_titulo}", (margen, 4.0, interior, titulo),
                &t.display(titulo, o.n("fonts.separator_tracking"), titulo, &o.c("header_em")),
                ("centro", false),
            ),
            t.fijo(
                "mensaje_pista", "{mensaje_pista}", (margen, 20.0, interior, 18.0),
                &t.cuerpo(o.n("fonts.small"), 18.0, &o.c("muted")), ("centro", false),
            ),
        ],
    });
    vec![visible(numero, "!mensaje"), si_hay("mensajes", mensaje)]
}

fn barra(t: &Taller, ancho: f32, y: f32) -> Vec<Value> {
    let o = t.o;
    let margen = o.var("padding_x");
    let interior = ancho - 2.0 * margen;
    let alto = o.n("delta.bar");
    let radio = o.px(alto / 2.0);
    let centro = ancho / 2.0;
    let mut pista = con(
        o.en(margen, y, interior, alto),
        json!({
            "radio": radio,
            "fondo": if t.transparente { alfa("#000000", 0.5) } else { o.color("delta.track") },
        }),
    );
    if t.transparente {
        pista["borde"] = json!({ "ancho": o.px(1.0), "color": alfa("#ffffff", 0.14) });
    }
    let degradado = |angulo: f32, color: &str| {
        let color = o.color(color);
        lineal(angulo, &alfa(&color, o.n("delta.fill_from")), &color)
    };
    let relleno = json!({
        "tipo": "caja", "id": "relleno",
        "estilo": {
            "posicion": "absoluta", "izquierda": 0, "arriba": o.px(y), "alto": o.px(alto),
            "direccion": "fila", "x": "{barra_x}",
            "radio": [0, radio, radio, 0], "fondo": degradado(90.0, "delta.fill_loss"),
        },
        "estados": [{ "cuando": "barra_tono=gana", "estilo": {
            "radio": [radio, 0, 0, radio], "fondo": degradado(270.0, "delta.fill_gain"),
        } }],
        "hijos": separadores("b", o.px(interior / 2.0) + 1.0),
    });
    let marca = o.n("delta.tick");
    let eje = json!({
        "tipo": "caja", "id": "eje",
        "estilo": con(o.en(centro - 1.0, (alto - marca) / 2.0, 2.0, marca), json!({
            "radio": o.px(1.0), "fondo": o.color("delta.center"),
        })),
        "estados": [{ "cuando": "mensaje", "estilo": { "fondo": o.c("pulse") } }],
    });
    let alto_rango = o.n("delta.tick_labels") - 2.0;
    let letra = t.mono(9.0, alto_rango, &o.c("column"));
    let sitio = (margen, alto + 2.0, interior, alto_rango);
    // Sin número no hay escala: el modelo la manda vacía.
    let encima = json!({
        "tipo": "caja", "id": "encima", "capa": true,
        "estilo": o.en(0.0, y, ancho, alto + 2.0 + alto_rango),
        "hijos": [
            eje,
            t.fijo("menos", "{escala_menos}", sitio, &letra, ("inicio", false)),
            t.fijo("cero", "{escala_cero}", sitio, &letra, ("centro", false)),
            t.fijo("mas", "{escala_mas}", sitio, &letra, ("fin", false)),
        ],
    });
    vec![caja("pista", pista), relleno, encima]
}

/// Los extremos de la escala.
pub fn escala() -> [String; 3] {
    let rango = estilo("delta.range_s");
    [
        format!("\u{2212}{rango:.1}"),
        "0".to_owned(),
        format!("+{rango:.1}"),
    ]
}

/// Los sectores. El relleno del que está en curso va aparte: es lo único de
/// aquí que se mueve en cada foto.
fn sectores(t: &Taller, ancho: f32, y: f32) -> Vec<Value> {
    let o = t.o;
    let margen = o.var("padding_x");
    let interior = ancho - 2.0 * margen;
    let alto = o.n("delta.sector_bar");
    let radio = o.px(alto / 2.0);
    let texto = 14.0;
    let linea = |id: &str, campo: &str, color: &str| {
        t.suelto(id, campo, texto, &t.mono(10.0, texto, color), false)
    };
    let lista = json!({
        "tipo": "lista", "id": "sectores", "de": "sectores", "como": "s", "clave": "id",
        "estilo": con(
            o.en(margen, y + 6.0, interior, alto + 3.0 + texto),
            json!({ "direccion": "fila", "hueco": o.px(HUECO_SECTORES) }),
        ),
        "plantilla": {
            "tipo": "caja", "id": "sector",
            "estilo": { "ancho": 0, "min_ancho": 0, "crecer": 1 },
            "hijos": [
                caja("fondo", json!({
                    "alto": o.px(alto), "encoger": 0, "radio": radio,
                    "fondo": "$color.sector.{s.tono}",
                })),
                {
                    "tipo": "caja", "id": "linea",
                    "estilo": {
                        "direccion": "fila", "justificar": "entre", "encoger": 0,
                        "relleno": [o.px(3.0), 0, 0, 0],
                    },
                    "hijos": [
                        linea("titulo", "{s.titulo}", &o.c("muted")),
                        linea("valor", "{s.valor}", "$color.sector_valor.{s.tono}"),
                    ],
                },
            ],
        },
    });
    let en_curso = json!({
        "tipo": "caja", "id": "en_curso",
        "estilo": {
            "posicion": "absoluta", "izquierda": 0, "arriba": o.px(y + 6.0), "alto": o.px(alto),
            "direccion": "fila", "x": "{sector_x}", "radio": radio,
            "fondo": o.color("delta.fill_loss"),
        },
        "estados": [{ "cuando": "sector_gana", "estilo": { "fondo": o.c("green") } }],
        "hijos": separadores("s", o.px(interior) + 1.0),
    });
    vec![lista, en_curso]
}
