//! El dibujo de `native/ui/src/radar.rs`: 220 × 220. Cada cosa que cambia va en
//! su capa: mover un coche es mover su capa, sin pintar nada.
use serde_json::{Value, json};
use vantare_domain::widget_settings::look::{Accent, Tone};

use super::modelo::{Ajustes, CENTRO, MEDIO, ajustado};
use crate::comun::obra::{Diseno, Obra, alfa, caja, con, mapa, texto, visible};
use crate::comun::vantare;

pub const LADO: f32 = 220.0;
pub const ANCHO: f32 = LADO;
pub const ALTO: f32 = LADO;
const CONTRATO: &str = include_str!("radar.modelo.json");
/// Hasta dónde llega la luz lateral.
const LUZ: f32 = 54.0;

/// Caja absoluta con los bordes a píxel entero.
fn cuadro(o: &Obra, [x, y, ancho, alto]: [f32; 4], radio: f32, fondo: &str) -> Value {
    let px = |v: f32| ajustado(v, o.zoom);
    json!({
        "posicion": "absoluta", "izquierda": px(x), "arriba": px(y),
        "ancho": px(x + ancho) - px(x), "alto": px(y + alto) - px(y),
        "radio": o.px(radio), "fondo": fondo,
    })
}

/// Un borde del grosor entero que pinta el programa actual, mitades hacia abajo.
fn borde(o: &Obra, ancho: f32, color: &str) -> Value {
    json!({ "borde": { "ancho": (o.px(ancho) - 0.5).ceil().max(1.0), "color": color } })
}

/// `Diseno::cerrar` toma un degradado radial por un color: la luz sale con un
/// color provisional y aquí se le pone el suyo.
fn con_luces(mut diseno: Diseno) -> Diseno {
    for (id, centro) in [("luz_izquierda", 0), ("luz_derecha", 1)] {
        let radial = json!({ "radial": {
            "centro": [centro, 0.5], "radio": [1, 0.55],
            "paradas": [["$color.luz", 0], ["$color.sin_luz", 1]],
        } });
        diseno.receta = diseno
            .receta
            .replace(&format!("\"$color.{id}\""), &radial.to_string());
    }
    diseno
}

fn luz(o: &Obra, id: &str, izquierda: bool) -> Value {
    let radio = o.px(8.0);
    let (x, radios) = if izquierda {
        (0.0, json!([radio, 0, 0, radio]))
    } else {
        (LADO - LUZ, json!([0, radio, radio, 0]))
    };
    json!({
        "tipo": "caja", "id": id, "capa": true,
        "estilo": con(o.en(x, 0.0, LUZ, LADO), json!({
            "radio": radios, "opacidad": 0,
            "fondo": format!("$color.{id}"),
        })),
        "estados": [{ "cuando": id, "estilo": { "opacidad": 1 } }],
    })
}

/// Los anillos de 5 y 10 metros, la cruz y sus rótulos: se pintan una vez.
fn rejilla(o: &Obra) -> Value {
    let mut hijos: Vec<Value> = [40.0, 80.0]
        .into_iter()
        .enumerate()
        .map(|(i, r)| {
            let sitio = [CENTRO - r, CENTRO - r, 2.0 * r, 2.0 * r];
            caja(
                &format!("anillo_{i}"),
                con(
                    cuadro(o, sitio, r, "#00000000"),
                    borde(o, 1.0, &alfa("#ffffff", 0.07)),
                ),
            )
        })
        .collect();
    let linea = alfa("#ffffff", 0.05);
    hijos.push(caja(
        "cruz_v",
        cuadro(o, [109.5, 8.0, 1.0, 204.0], 0.0, &linea),
    ));
    hijos.push(caja(
        "cruz_h",
        cuadro(o, [8.0, 109.5, 204.0, 1.0], 0.0, &linea),
    ));
    for (id, dice, x) in [("metros_5", "5", 153.0), ("metros_10", "10 m", 193.0)] {
        hijos.push(texto(
            id,
            dice,
            con(
                o.en(x, 94.0, LADO - x, 13.0),
                json!({ "tipo": o.mono(9.0, 13.0), "color": o.c("column") }),
            ),
        ));
    }
    json!({
        "tipo": "caja", "id": "rejilla", "capa": true,
        "estilo": o.en(0.0, 0.0, LADO, LADO), "hijos": hijos,
    })
}

/// La luna, desde la esquina del coche. El coche entero son dos nodos: hay muchos
/// y se recolocan 30 veces por segundo.
fn luna(o: &Obra) -> Value {
    let negro = alfa("#000000", 0.35);
    caja("luna", cuadro(o, [3.0, 5.0, 10.0, 6.0], 2.0, &negro))
}

/// Los rivales, el hueco de cuando no hay posición y el coche del jugador.
fn coches(o: &Obra) -> [Value; 3] {
    let (medio_ancho, medio_alto) = MEDIO;
    let esquina = [CENTRO - medio_ancho, CENTRO - medio_alto];
    let hueco = cuadro(
        o,
        [esquina[0], esquina[1], 2.0 * medio_ancho, 2.0 * medio_alto],
        4.0,
        "#00000000",
    );
    let rivales = json!({
        "tipo": "lista", "id": "coches", "de": "coches", "como": "c", "clave": "id",
        "plantilla": {
            "tipo": "caja", "id": "coche",
            "estilo": con(hueco.clone(), json!({
                "izquierda": 0, "arriba": 0, "x": "{c.x}", "y": "{c.y}",
                "fondo": "$color.lejos.{c.clase}",
            })),
            "estados": [{ "cuando": "c.cerca", "estilo": { "fondo": "$color.cerca.{c.clase}" } }],
            "hijos": [luna(o)],
        },
    });
    let propio = json!({
        "tipo": "caja", "id": "propio", "capa": true, "visible": "disponible",
        "estilo": con(
            con(hueco.clone(), json!({ "fondo": "#f2eeee" })),
            borde(o, 2.5, "#e14a54"),
        ),
        "hijos": [luna(o)],
    });
    let sin_sitio = json!({
        "tipo": "caja", "id": "sin_sitio", "capa": true, "visible": "!disponible",
        "estilo": con(hueco, borde(o, 1.0, &o.c("pulse"))),
    });
    [rivales, sin_sitio, propio]
}

/// Faja opaca de abajo, de `y` al borde, mientras `cuando`.
fn faja(o: &Obra, id: &str, y: f32, cuando: &str, hijo: &Value) -> Value {
    visible(
        json!({
            "tipo": "caja", "id": id, "capa": true,
            "estilo": con(
                cuadro(o, [1.0, y, 218.0, 219.0 - y], 0.0, &alfa("#110f10", 0.92)),
                json!({ "direccion": "columna", "justificar": "centro" }),
            ),
            "hijos": [hijo],
        }),
        cuando,
    )
}

pub fn diseno(_: &Ajustes, zoom: f32) -> Diseno {
    let o = Obra::nueva(Tone::Neo, Accent::Red, zoom);
    let mut frase = texto(
        "frase",
        "{frase}",
        con(
            o.en(8.0, 7.0 + o.n("fonts.display_baseline"), 202.0, 16.0),
            json!({
                "tipo": o.display(11.0, 1.4, 16.0), "color": o.c("muted"),
                "alinear_texto": "centro",
            }),
        ),
    );
    frase["estados"] = json!([{ "cuando": "al_lado", "estilo": { "color": "#ff8a8a" } }]);
    let lineas = json!({
        "tipo": "lista", "id": "aviso", "de": "aviso", "como": "linea", "clave": "id",
        "plantilla": texto("linea", "{linea.texto}", json!({
            "ancho": o.px(218.0), "alto": o.px(15.0), "encoger": 0,
            "tipo": o.cuerpo(11.0, 15.0), "color": o.c("text"), "alinear_texto": "centro",
        })),
    });
    let [rivales, sin_sitio, propio] = coches(&o);
    let hijos = [
        luz(&o, "luz_izquierda", true),
        luz(&o, "luz_derecha", false),
        rejilla(&o),
        rivales,
        sin_sitio,
        propio,
        faja(&o, "faja", 190.0, "con_frase", &frase),
        faja(&o, "faja_aviso", 148.0, "con_aviso", &lineas),
    ];
    let mut panel = vantare::panel(&o, LADO, vec![o.seccion("cuerpo", LADO, None, &hijos)]);
    // Aquí el dibujo llega hasta abajo: el margen final sobra.
    if let Some(secciones) = panel["hijos"].as_array_mut() {
        secciones.pop();
    }
    let clases = o.valor("classes").as_array().cloned().unwrap_or_default();
    let color = |opacidad: f32| {
        mapa(&["hyper", "lmp", "gt", "otra"].map(|nombre| {
            let buscado = if nombre == "otra" { "" } else { nombre };
            let punto = clases
                .iter()
                .find(|c| c["match"] == buscado)
                .and_then(|c| c["dot"].as_str())
                .unwrap_or("#b0a7a9");
            (nombre, alfa(punto, opacidad))
        }))
    };
    let propios = json!({
        "cerca": color(0.92),
        "lejos": color(0.35),
        "luz": alfa("#f25a5a", 0.55),
        "sin_luz": alfa("#f25a5a", 0.0),
    });
    con_luces(vantare::diseno(
        &o,
        ("radar", "radar/1"),
        &panel,
        propios,
        CONTRATO,
    ))
}
