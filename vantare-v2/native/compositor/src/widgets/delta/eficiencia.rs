//! El aspecto Eficiencia (280 × 96), con la geometría de
//! `native/ui/src/delta/view.rs`: instrumento y cápsula.
// `Obra` se pasa igual en los dos aspectos, mida lo que mida (como `comun`).
#![allow(clippy::trivially_copy_pass_by_ref, clippy::many_single_char_names)]
use serde_json::{Value, json};

use super::diseno::separadores;
use super::modelo::Ajustes;
use crate::comun::eficiencia::{self as comun, APAGADO, Obra, TINTA};
use crate::comun::obra::{Diseno, PAUSA, caja, con, lineal, mapa, visible};

pub const ANCHO: f32 = 280.0;
const ALTO: f32 = 96.0;
pub const TAMANO: (f32, f32) = (ANCHO, ALTO + PAUSA);
/// Lo que asoma el brillo de la cápsula a cada lado de la barra.
pub const COLA: f32 = 18.0;
const GANA: &str = "#7fb686";
const PIERDE: &str = "#d95360";

/// Principio y largo de la pista de la barra.
pub fn pista(capsula: bool) -> (f32, f32) {
    if capsula {
        (10.0, 260.0)
    } else {
        (16.0, 248.0)
    }
}

fn alfa(color: &str, a: f32) -> String {
    crate::comun::obra::alfa(color, a)
}

/// A píxel entero, como `efficiency::rect`.
fn en(o: &Obra, x: f32, y: f32, w: f32, h: f32) -> Value {
    let p = |v: f32| (v * o.zoom + 0.5).floor() / o.zoom;
    o.en(p(x), p(y), p(x + w) - p(x), p(y + h) - p(y))
}

fn letra(id: &str, campo: &str, mut estilo: Value, fuente: Value, color: &str) -> Value {
    estilo["tipo"] = fuente;
    estilo["color"] = json!(color);
    json!({ "tipo": "texto", "id": id, "texto": campo, "estilo": estilo })
}

pub fn diseno(a: &Ajustes, zoom: f32) -> Diseno {
    let o = Obra { ancho: ANCHO, zoom };
    let mut contenido = if a.capsula {
        capsula(&o)
    } else {
        instrumento(&o)
    };
    contenido.extend(avisos(&o, a));
    let estado = if a.capsula { (12.0, 67.0) } else { (8.0, 3.0) };
    contenido.push(letra(
        "estado",
        "{estado}",
        o.en(estado.0, estado.1, 260.0, 9.0),
        o.fuente(600, 7.0, 0.08, 9.0),
        APAGADO,
    ));
    let contenido = visible(
        json!({
            "tipo": "caja", "id": "normal",
            "estilo": o.en(0.0, 0.0, ANCHO, ALTO), "hijos": contenido,
        }),
        "!nota",
    );
    let mut raiz = comun::panel(&o, ALTO, vec![contenido, nota(&o)]);
    // El borde de este widget es más claro que el de la pieza común.
    raiz["estilo"]["borde"]["color"] = json!(alfa("#ffffff", 0.12));
    for h in raiz["hijos"].as_array_mut().into_iter().flatten() {
        if h["id"] == "borde_brillo" {
            h["estilo"]["fondo"] = json!(alfa("#ffffff", 0.136));
        }
    }
    if a.capsula {
        // Sin panel: solo lo de dentro y el aviso de pausa, con su fondo.
        raiz["estilo"] = json!({ "ancho": o.px(ANCHO), "alto": o.px(ALTO + PAUSA) });
        if let Some(hijos) = raiz["hijos"].as_array_mut() {
            hijos.retain(|h| h["id"] != "brillo" && h["id"] != "borde_brillo");
            for h in hijos.iter_mut() {
                if h["id"] == "pausa" || h["id"] == "nota" {
                    h["estilo"]["fondo"] = json!("#101113f2");
                }
            }
        }
    }
    // El panel común no sabe de los colores de este widget: van como tokens.
    comun_con_colores(&raiz)
}

fn comun_con_colores(raiz: &Value) -> Diseno {
    let mut d = comun::diseno(
        ("delta", "delta-eficiencia/1"),
        raiz,
        include_str!("delta-eficiencia.modelo.json"),
    );
    let tono = mapa(&[
        ("neutro", TINTA.into()),
        ("gana", GANA.into()),
        ("pierde", PIERDE.into()),
    ]);
    let borde = mapa(&[
        ("neutro", alfa("#ffffff", 0.11)),
        ("gana", alfa(GANA, 0.4)),
        ("pierde", alfa(PIERDE, 0.4)),
    ]);
    if let Ok(mut s) = serde_json::from_str::<Value>(&d.sistema) {
        s["color"]["tono"] = tono;
        s["color"]["borde_tono"] = borde;
        s["mov"]["aviso"] = json!({ "duracion": 180, "curva": [1.0 / 3.0, 1, 2.0 / 3.0, 1] });
        s["mov"]["cruce"] = json!({ "duracion": 350, "curva": "lineal" });
        d.sistema = s.to_string();
    }
    d
}

/// Lo que dice `sin_datos`, en el sitio del número.
fn nota(o: &Obra) -> Value {
    let linea = |id: &str, campo: &str, y: f32| {
        let mut e = o.en(8.0, y, ANCHO - 16.0, 18.0);
        e["alinear_texto"] = json!("centro");
        letra(id, campo, e, o.fuente(600, 12.0, 0.0, 18.0), TINTA)
    };
    visible(
        json!({
            "tipo": "caja", "id": "nota", "estilo": o.en(0.0, 0.0, ANCHO, ALTO),
            "hijos": [
                linea("nota_1", "{nota_1}", 30.0),
                linea("nota_2", "{nota_2}", 48.0),
            ],
        }),
        "nota",
    )
}

/// El relleno, que se mueve con `barra_x` y mide lo que sumen sus separadores.
fn relleno(o: &Obra, (y, alto): (f32, f32), (fuerte, debil): (f32, f32), radio: f32) -> Value {
    let capsula = fuerte > 1.0;
    let fuerte = fuerte.min(1.0);
    let r = o.px(radio);
    let (izquierda, derecha) = if capsula {
        (json!([r, 0, 0, r]), json!([0, r, r, 0]))
    } else {
        (json!(r), json!(r))
    };
    let brillo = |color: &str| {
        json!({ "sombra": {
            "color": alfa(color, 0.4), "desenfoque": o.px(7.0), "x": 0, "y": 0,
        } })
    };
    let aspecto = |color: &str, gana: bool| {
        let (de, a) = if gana {
            (debil, fuerte)
        } else {
            (fuerte, debil)
        };
        let mut e = json!({
            "fondo": lineal(90.0, &alfa(color, de), &alfa(color, a)),
            "radio": if gana { izquierda.clone() } else { derecha.clone() },
        });
        if !capsula {
            e["sombra"] = brillo(color);
        }
        e
    };
    json!({
        "tipo": "caja", "id": "relleno",
        "estilo": {
            "posicion": "absoluta", "izquierda": 0, "arriba": o.px(y), "alto": o.px(alto),
            "direccion": "fila", "x": "{barra_x}",
        },
        "estados": [
            { "cuando": "tono=gana", "estilo": aspecto(GANA, true) },
            { "cuando": "tono=pierde", "estilo": aspecto(PIERDE, false) },
            { "cuando": "tono=neutro", "estilo": aspecto(TINTA, false) },
        ],
        "hijos": separadores("b", o.px(131.0)),
    })
}

/// La marca del cero, encendida al cruzarlo: una capa que solo cambia de opacidad.
fn cruce(o: &Obra, y: f32, alto: f32) -> Value {
    let color = |c: &str| {
        json!({ "fondo": c, "sombra": { "sombra": {
            "color": alfa(c, 0.7), "desenfoque": o.px(8.0), "x": 0, "y": 0,
        } } })
    };
    json!({
        "tipo": "caja", "id": "cruce",
        "estilo": con(o.en(140.0, y, 1.0, alto), json!({ "opacidad": 0 })),
        "transiciones": { "opacidad": "$mov.cruce" },
        "estados": [
            { "cuando": "cruce_tono=gana", "estilo": color(GANA) },
            { "cuando": "cruce_tono=pierde", "estilo": color(PIERDE) },
            { "cuando": "cruce", "estilo": { "opacidad": 1 } },
        ],
    })
}

/// Número y flecha, centrados juntos. Sin flecha, su hueco sigue.
fn instrumento(o: &Obra) -> Vec<Value> {
    let linea = 40.5;
    let tono = "$color.tono.{tono}";
    let mut flecha = o.en(-6.0, 4.0, 24.0, linea);
    flecha["alinear_texto"] = json!("centro");
    let valor = json!({ "encoger": 0, "alto": o.px(linea) });
    let numero = json!({
        "tipo": "caja", "id": "linea",
        "estilo": con(o.en(0.0, 14.5, ANCHO, linea), json!({
            "direccion": "fila", "justificar": "centro", "hueco": o.px(8.0),
        })),
        "hijos": [
            {
                "tipo": "caja", "id": "flecha", "capa": true,
                "estilo": { "ancho": o.px(12.0), "alto": o.px(linea), "encoger": 0 },
                "hijos": [letra("signo", "{flecha}", flecha, o.fuente(700, 13.0, -0.025, linea), tono)],
            },
            {
                "tipo": "caja", "id": "valor", "capa": true, "estilo": { "encoger": 0 },
                "hijos": [letra("numero", "{numero}", valor, o.fuente(700, 27.0, -0.025, linea), tono)],
            },
        ],
    });
    let mut hijos = vec![
        numero,
        caja(
            "pista",
            con(
                o.en(16.0, 68.0, 248.0, 5.0),
                json!({ "radio": o.px(3.0), "fondo": alfa(TINTA, 0.08) }),
            ),
        ),
    ];
    for (id, x, a) in [
        ("m1", 16.0, 0.22),
        ("m2", 77.5, 0.16),
        ("m3", 201.5, 0.16),
        ("m4", 263.0, 0.22),
    ] {
        hijos.push(caja(
            id,
            con(en(o, x, 68.0, 1.0, 5.0), json!({ "fondo": alfa(TINTA, a) })),
        ));
    }
    hijos.push(caja(
        "cero",
        con(
            o.en(140.0, 65.0, 1.0, 11.0),
            json!({ "fondo": alfa(TINTA, 0.5) }),
        ),
    ));
    hijos.push(cruce(o, 65.0, 11.0));
    hijos.push(relleno(o, (68.0, 5.0), (1.0, 0.3), 3.0));
    let escala: Vec<Value> = [
        ("menos", "-1.5", "inicio"),
        ("medio", "0", "centro"),
        ("mas", "+1.5", "fin"),
    ]
    .into_iter()
    .map(|(id, t, alinear)| {
        let mut e = o.en(16.0, 0.0, 248.0, 11.0);
        e["alinear_texto"] = json!(alinear);
        letra(id, t, e, o.fuente(400, 11.0, 0.04, 11.0), TINTA)
    })
    .collect();
    // Encima del brillo de la barra, y quieta.
    hijos.push(json!({
        "tipo": "caja", "id": "escala", "capa": true,
        "estilo": o.en(0.0, 77.0, ANCHO, 13.0), "hijos": escala,
    }));
    hijos
}

fn avisos(o: &Obra, a: &Ajustes) -> Vec<Value> {
    let (y, margen) = if a.capsula {
        (37.0, 16.0)
    } else {
        (26.75, 8.0)
    };
    let aviso = |id: &str, rotulo: &str, campo: &str, derecha: bool, color: &str| {
        let x = if derecha {
            ANCHO - margen - 75.0
        } else {
            margen
        };
        let linea = |id: &str, t: &str, y: f32, h: f32, fuente: Value, color: &str| {
            let mut e = o.en(0.0, y, 75.0, h);
            e["alinear_texto"] = json!(if derecha { "fin" } else { "inicio" });
            letra(id, t, e, fuente, color)
        };
        json!({
            "tipo": "caja", "id": id,
            "estilo": con(o.en(x, y, 75.0, 24.0), json!({
                "opacidad": 0, "x": o.px(if derecha { 6.0 } else { -6.0 }),
            })),
            "transiciones": { "opacidad": "$mov.aviso", "x": "$mov.aviso" },
            "estados": [{ "cuando": id, "estilo": { "opacidad": 1, "x": 0 } }],
            "hijos": [
                linea("rotulo", rotulo, 0.0, 7.0, o.fuente(600, 7.0, 0.1, 7.0), APAGADO),
                linea("tiempo", campo, 10.0, 12.0, o.fuente(650, 12.0, 0.0, 12.0), color),
            ],
        })
    };
    let mejor = a.elige("MEJOR PERSONAL", "PERSONAL BEST");
    let ultima = a.elige("ÚLT. VUELTA", "LAST LAP");
    vec![
        aviso("aviso_mejor", mejor, "{mejor}", false, GANA),
        aviso("aviso_ultima", ultima, "{ultima}", true, TINTA),
    ]
}

/// `vf-delta-capsule`: la pista arriba y el número en una pastilla debajo.
fn capsula(o: &Obra) -> Vec<Value> {
    let mut hijos = vec![caja(
        "pista",
        con(
            o.en(10.0, 8.0, 260.0, 17.0),
            json!({ "fondo": alfa("#0a0a0e", 0.88), "radio": o.px(8.5) }),
        ),
    )];
    hijos.push(brillo(o));
    hijos.push(relleno(o, (11.0, 11.0), (2.0, 0.35), 5.0));
    hijos.push(json!({
        "tipo": "caja", "id": "cero", "capa": true,
        "estilo": con(o.en(140.0, 8.0, 1.0, 17.0), json!({ "fondo": alfa(TINTA, 0.55) })),
    }));
    hijos.push(cruce(o, 8.0, 17.0));
    let tono = "$color.tono.{tono}";
    let suelto = |v: f32| json!({ "encoger": 0, "alto": o.px(v) });
    // El fondo, a píxel entero; el texto, centrado con sus decimales.
    hijos.push(json!({
        "tipo": "caja", "id": "pastilla_fondo",
        "estilo": {
            "posicion": "absoluta", "izquierda": 0, "arriba": o.px(31.0), "alto": o.px(27.0),
            "direccion": "fila", "x": "{pastilla_x}",
            "radio": o.px(13.0), "fondo": alfa("#121216", 0.92),
            "borde": { "ancho": o.px(1.0), "color": "$color.borde_tono.{tono}" },
        },
        "hijos": separadores("p", o.px(ANCHO)),
    }));
    hijos.push(json!({
        "tipo": "caja", "id": "linea",
        "estilo": con(o.en(0.0, 31.0, ANCHO, 27.0), json!({ "direccion": "fila", "justificar": "centro" })),
        "hijos": [{
            "tipo": "caja", "id": "pastilla", "capa": true,
            "estilo": {
                "direccion": "fila", "hueco": o.px(6.0), "encoger": 0,
                "relleno": [o.px(3.0), o.px(17.0), 0, o.px(17.0)],
            },
            "hijos": [
                {
                    "tipo": "caja", "id": "flecha", "estilo": { "encoger": 0, "relleno": [o.px(2.0), 0, 0, 0] },
                    "hijos": [letra("signo", "{flecha}", suelto(21.0), o.fuente(750, 10.0, -0.01, 21.0), tono)],
                },
                letra("numero", "{numero}", suelto(21.0), o.fuente(750, 14.0, -0.01, 21.0), tono),
            ],
        }],
    }));
    hijos
}

/// El brillo de la barra dentro de la pista. Hoy es una sombra recortada; una
/// receta no puede recortar, así que son dos colas y un cuerpo.
fn brillo(o: &Obra) -> Value {
    let cola = |id: &str, campo: &str, x: Value, entra: bool| {
        let aspecto = |color: &str| {
            let (de, a) = if entra { (0.0, 0.08) } else { (0.08, 0.0) };
            json!({ "fondo": lineal(90.0, &alfa(color, de), &alfa(color, a)) })
        };
        let mut e = json!({
            "posicion": "absoluta", "arriba": 0, "ancho": o.px(COLA), "alto": o.px(17.0),
        });
        e[if entra { "izquierda" } else { "derecha" }] = x;
        let nodo = json!({
            "tipo": "caja", "id": id, "estilo": e,
            "estados": [
                { "cuando": "tono=gana", "estilo": aspecto(GANA) },
                { "cuando": "tono=pierde", "estilo": aspecto(PIERDE) },
            ],
        });
        visible(nodo, campo)
    };
    let cuerpo = |c: &str| json!({ "fondo": alfa(c, 0.12) });
    let mut hijos = separadores("b", o.px(131.0));
    hijos.push(cola("cola_a", "cola_izquierda", json!(o.px(-COLA)), true));
    hijos.push(cola("cola_b", "cola_derecha", json!(o.px(-COLA)), false));
    json!({
        "tipo": "caja", "id": "brillo_barra",
        "estilo": {
            "posicion": "absoluta", "izquierda": 0, "arriba": o.px(8.0), "alto": o.px(17.0),
            "direccion": "fila", "x": "{barra_x}",
        },
        "estados": [
            { "cuando": "tono=gana", "estilo": cuerpo(GANA) },
            { "cuando": "tono=pierde", "estilo": cuerpo(PIERDE) },
        ],
        "hijos": hijos,
    })
}

/// Avance de las letras de la pastilla (Inter 750), en milésimas de su tamaño;
/// lo comprueba `pruebas::la_pastilla_mide_su_texto`.
fn avance(letra: char) -> f32 {
    match letra {
        '.' => 268.6,
        '—' => 1000.0,
        '▲' | '▼' => 861.3,
        _ => 646.0,
    }
}

/// Lo que mide la pastilla: flecha a 10, hueco de 6, número a 14 y márgenes.
pub fn ancho_de_pastilla(flecha: &str, numero: &str) -> f32 {
    let mide = |t: &str, tamano: f32| -> f32 {
        t.chars()
            .map(|c| (avance(c) / 1000.0 - 0.01) * tamano)
            .sum()
    };
    mide(flecha, 10.0) + 6.0 + mide(numero, 14.0) + 34.0
}
