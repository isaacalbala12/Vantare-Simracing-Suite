//! El dibujo de `native/ui/src/delta_trace/mod.rs`: 760 × 192. El fondo se pinta
//! una vez; cada traza va en su capa y solo pinta lo nuevo.
#![allow(clippy::cast_precision_loss)]
use std::fmt::Write as _;

use serde_json::{Value, json};
use vantare_domain::widget_settings::look::{Accent, Tone};

use super::modelo::{Ajustes, ajustado};
use crate::comun::obra::{Diseno, Obra, alfa, caja, con, mapa, texto};
use crate::comun::vantare;

pub const ANCHO: f32 = 760.0;
pub const ALTO: f32 = 192.0;
const CONTRATO: &str = include_str!("historial.modelo.json");
const GRIS: &str = "#6e6668";

/// Caja absoluta con los bordes a píxel entero.
fn cuadro(o: &Obra, [x, y, ancho, alto]: [f32; 4], radio: f32, fondo: &str) -> Value {
    let px = |v: f32| ajustado(v, o.zoom);
    json!({
        "posicion": "absoluta", "izquierda": px(x), "arriba": px(y),
        "ancho": px(x + ancho) - px(x), "alto": px(y + alto) - px(y),
        "radio": o.px(radio), "fondo": fondo,
    })
}

/// Un texto solo en su capa: cambia sin repintar lo demás.
fn suelto(o: &Obra, id: &str, dice: &str, [x, y, ancho, alto]: [f32; 4], estilo: Value) -> Value {
    json!({
        "tipo": "caja", "id": format!("{id}_caja"), "capa": true,
        "estilo": o.en(x, y, ancho, alto),
        "hijos": [texto(id, dice, con(
            json!({ "ancho": o.px(ancho), "alto": o.px(alto), "encoger": 0 }), estilo,
        ))],
    })
}

/// Las rayas, las dos divisiones a puntos y sus rótulos: se pintan una vez.
fn fondo(o: &Obra, a: &Ajustes) -> Value {
    let mut hijos: Vec<Value> = [(0.25, 0.05), (0.5, 0.35), (0.75, 0.05)]
        .into_iter()
        .enumerate()
        .map(|(i, (parte, opacidad))| {
            let sitio = [12.0, 32.0 + 120.0 * parte, 736.0, 1.0];
            caja(
                &format!("raya_{i}"),
                cuadro(o, sitio, 0.0, &alfa("#ffffff", opacidad)),
            )
        })
        .collect();
    // En píxeles enteros: cada punto, un rectángulo del mismo camino.
    let px = |v: f32| ajustado(v, o.zoom);
    let mut puntos = String::new();
    for parte in [1.0 / 3.0, 2.0 / 3.0] {
        let x = 12.0 + 736.0 * parte;
        for y in (32_u8..152).step_by(5).map(f32::from) {
            let _ = write!(
                puntos,
                "M{} {}H{}V{}H{}Z",
                px(x),
                px(y),
                px(x + 1.0),
                px(y + 2.0),
                px(x),
            );
        }
    }
    let (ancho, alto) = (o.px(ANCHO).ceil(), o.px(ALTO).ceil());
    hijos.push(json!({
        "tipo": "camino", "id": "divisiones", "vista": [ancho, alto], "camino": puntos,
        "estilo": {
            "posicion": "absoluta", "izquierda": 0, "arriba": 0,
            "ancho": ancho, "alto": alto, "fondo": alfa("#ffffff", 0.08),
        },
    }));
    let rotulos = if a.es() {
        ["+0.25 pierdes", "−0.25 ganas"]
    } else {
        ["+0.25 lost", "−0.25 gained"]
    };
    for (i, (dice, y)) in rotulos.into_iter().zip([46.0, 118.0]).enumerate() {
        hijos.push(texto(
            &format!("rotulo_{i}"),
            dice,
            con(
                o.en(16.0, y, 120.0, 12.0),
                json!({ "tipo": o.mono(9.0, 12.0), "color": GRIS }),
            ),
        ));
    }
    json!({
        "tipo": "caja", "id": "fondo", "capa": true,
        "estilo": o.en(0.0, 0.0, ANCHO, ALTO), "hijos": hijos,
    })
}

/// Una gráfica de x = 12 a 748, con el cero en y = 92 y 108 puntos por segundo.
/// Su capa empieza en un píxel entero, con sitio para el grosor.
fn traza(o: &Obra, id: &str, fin: Value, ventana: f64, lineas: &[Value]) -> Value {
    let z = o.zoom;
    let (izquierda, holgura) = lado(z);
    let (arriba, abajo) = ((32.0 * z).floor(), (152.0 * z).ceil());
    let valor = |y: f32| (92.0 * z - y) / (108.0 * z);
    let mut nodo = json!({
        "tipo": "traza", "id": id, "de": id,
        "estilo": {
            "posicion": "absoluta", "izquierda": izquierda, "arriba": arriba,
            "ancho": 736.0 * z + 2.0 * holgura, "alto": abajo - arriba,
        },
        "traza": {
            "ventana": ventana, "rango": [valor(abajo), valor(arriba)],
            "holgura": "$medida.aire", "lineas": lineas,
        },
    });
    nodo["traza"]["fin"] = fin;
    nodo
}

fn lado(zoom: f32) -> (f32, f32) {
    let izquierda = (8.0 * zoom).floor();
    (izquierda, 12.0 * zoom - izquierda)
}

fn trazas(o: &Obra, a: &Ajustes) -> [Value; 3] {
    let linea = |color: &str, grosor: &str, relleno: f32| {
        let mut l = json!({
            "color": format!("$color.{color}"), "grosor": format!("$medida.{grosor}"),
            "relleno": relleno, "union": "suelta",
        });
        if color == "pierde" {
            l["negativo"] = json!("$color.gana");
        }
        l
    };
    let nula = linea("nula", "trazo", 0.0);
    [
        traza(
            o,
            "previa",
            json!(1),
            1.0,
            &[linea("anterior", "trazo_fino", 0.0)],
        ),
        traza(
            o,
            "vuelta",
            json!(1),
            1.0,
            &[linea("pierde", "trazo", 0.22), nula.clone()],
        ),
        traza(
            o,
            "reciente",
            json!("{ahora}"),
            a.ventana(),
            &[linea("pierde", "trazo", 0.0), nula],
        ),
    ]
}

/// Barra y tiempo de cada sector.
fn sector(o: &Obra, i: usize) -> [Value; 3] {
    let x = 12.0 + i as f32 * 247.3;
    let n = i + 1;
    let letra = json!({ "tipo": o.mono(9.0, 14.0), "color": o.c("muted") });
    let barra = json!({
        "tipo": "caja", "id": format!("sector_{n}"), "capa": true,
        "estilo": cuadro(o, [x, 158.0, 241.3, 4.0], 2.0, &format!("$color.sector.{{sector_{n}}}")),
    });
    let nombre = suelto(
        o,
        &format!("nombre_{n}"),
        &format!("S{n}"),
        [x, 166.0, 60.0, 14.0],
        letra.clone(),
    );
    let tiempo = suelto(
        o,
        &format!("sector_{n}_texto"),
        &format!("{{sector_{n}_texto}}"),
        [x + 80.0, 166.0, 161.3, 14.0],
        con(letra, json!({ "alinear_texto": "fin" })),
    );
    [barra, nombre, tiempo]
}

/// `Diseno::cerrar` no mira dentro de `traza`: sus medidas van aparte.
fn con_medidas(mut diseno: Diseno, medidas: Value) -> Diseno {
    let mut sistema: Value = serde_json::from_str(&diseno.sistema).unwrap_or(Value::Null);
    sistema["medida"] = con(sistema["medida"].take(), medidas);
    diseno.sistema = sistema.to_string();
    diseno
}

pub fn diseno(a: &Ajustes, zoom: f32) -> Diseno {
    let o = Obra::nueva(Tone::Neo, Accent::Red, zoom);
    let display = o.n("fonts.display_baseline");
    let titulo = json!({ "tipo": o.fuente("Inter", 400, 11.0, 0.3, 18.0), "color": o.c("muted") });
    let movil =
        |id: &str, sitio: [f32; 4], radio: f32, color: &str, x: &str, y: Value, ve: &str| {
            let mut nodo = caja(id, cuadro(&o, sitio, radio, color));
            nodo["estilo"]["x"] = json!(x);
            nodo["estilo"]["y"] = y;
            nodo["estilo"]["opacidad"] = json!(ve);
            nodo
        };
    let valor = json!({
        "tipo": "caja", "id": "valor_caja", "capa": true,
        "estilo": cuadro(&o, [638.0, 40.0, 102.0, 54.0], 6.0, &alfa("#110f10", 0.85)),
        "hijos": [
            texto("valor", "{valor}", con(
                o.en(-108.0, 2.0 + display, 202.0, 30.0),
                json!({ "tipo": o.display(30.0, 0.0, 30.0), "color": "$color.valor.{valor_tono}", "alinear_texto": "fin" }),
            )),
            texto("cuando", if a.es() { "ahora" } else { "now" }, con(
                o.en(0.0, 34.0, 94.0, 14.0),
                json!({ "tipo": o.mono(9.0, 14.0), "color": GRIS, "alinear_texto": "fin" }),
            )),
        ],
    });
    let hijos: Vec<Value> = [
        fondo(&o, a),
        suelto(
            &o,
            "cabecera",
            "{cabecera}",
            [12.0, 10.0, 500.0, 18.0],
            titulo.clone(),
        ),
        suelto(
            &o,
            "sitio",
            "{sitio}",
            [528.0, 10.0, 220.0, 18.0],
            con(titulo.clone(), json!({ "alinear_texto": "fin" })),
        ),
    ]
    .into_iter()
    .chain(trazas(&o, a))
    .chain([
        movil(
            "cursor",
            [0.0, 32.0, 1.0, 120.0],
            0.0,
            &alfa("#ffffff", 0.25),
            "{cursor_x}",
            json!(0),
            "{con_cursor}",
        ),
        movil(
            "punto",
            [0.0, 0.0, 8.0, 8.0],
            4.0,
            "#ffffff",
            "{punto_x}",
            json!("{punto_y}"),
            "{con_punto}",
        ),
        valor,
    ])
    .chain((0..3).flat_map(|i| sector(&o, i)))
    .chain([suelto(
        &o,
        "aviso",
        "{aviso}",
        [260.0, 90.0, 376.0, 20.0],
        json!({ "tipo": o.fuente("Inter", 400, 11.0, 0.3, 20.0), "color": o.c("muted") }),
    )])
    .collect();
    let mut panel = vantare::panel(&o, ANCHO, vec![o.seccion("cuerpo", ALTO, None, &hijos)]);
    // Aquí el dibujo llega hasta abajo: el margen final sobra.
    if let Some(secciones) = panel["hijos"].as_array_mut() {
        secciones.pop();
    }
    let colores = json!({
        "gana": "#4ade80", "pierde": "#ff7a82", "nula": GRIS, "anterior": alfa("#ffffff", 0.22),
        "valor": mapa(&[
            ("gana", "#4ade80".into()), ("pierde", "#ff7a82".into()), ("nula", GRIS.into()),
        ]),
        "sector": mapa(&[
            ("pendiente", "#3a3335".into()), ("gana", "#22c55e".into()), ("pierde", "#f25a5a".into()),
        ]),
    });
    let hecho = vantare::diseno(&o, ("historial", "historial/1"), &panel, colores, CONTRATO);
    con_medidas(
        hecho,
        json!({
            "trazo": 2.2 * zoom, "trazo_fino": 1.2 * zoom, "aire": lado(zoom).1,
        }),
    )
}
