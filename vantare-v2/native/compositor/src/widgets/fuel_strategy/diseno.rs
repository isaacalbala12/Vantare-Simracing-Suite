//! El aspecto Vantare: 260 de ancho, con la maqueta comprimida de «llego o no
//! llego». Medidas naturales en puntos del panel, borde incluido.
#![allow(clippy::cast_possible_truncation)] // Medidas de la tira, en puntos.
use serde_json::{Value, json};

use super::modelo::Ajustes;
use super::tira;
use crate::comun::obra::{Diseno, Obra, caja, con, mapa, texto, visible};
use crate::comun::vantare;

const ANCHO: f32 = 260.0;
/// Con energía virtual y lo de pago. El marco de la ventana es siempre este.
const ALTO: f32 = 113.0;
/// Lo que quita no tener energía virtual (una fila).
const FILA: f32 = 17.0;
const ALTO_GRATIS: f32 = 79.0;
/// Margen lateral y ancho útil.
const X: f32 = 11.0;
pub const INTERIOR: f32 = 238.0;
/// Donde empieza la tabla, con y sin lo de pago.
const TABLA: f32 = 72.0;
const TABLA_GRATIS: f32 = 38.0;
/// La fila de la tira; los cuadrados van `tira::BORDE` más adentro.
const TIRA: f32 = 54.5;

const TEXTO: &str = "#ece8e9";
const TENUE: &str = "#a59c9f";

/// La caja del widget: la de siempre (la que da el Hub y la que tiene guardada
/// quien ya lo colocó), para no cambiarle la escala ni el sitio. El panel se
/// pinta arriba a la izquierda y el resto queda transparente. El compacto medía
/// 230, menos que el panel: ese se ensancha a 260.
pub fn tamano(a: &Ajustes) -> (f32, f32) {
    match a.widget.size.as_str() {
        "compact" => (ANCHO, 137.0),
        "expanded" => (460.0, 440.0),
        _ => (300.0, 204.0),
    }
}

fn obra(a: &Ajustes, zoom: f32) -> Obra {
    Obra::nueva(a.widget.style, a.widget.accent, zoom)
}

fn letra(o: &Obra, peso: u16, tamano: f32, linea: f32) -> Value {
    o.fuente("Inter", peso, tamano, 0.0, linea)
}

/// Un texto en su sitio.
#[allow(clippy::needless_pass_by_value)] // La letra se consume en la receta.
fn linea(
    o: &Obra,
    id: &str,
    contenido: &str,
    [x, y, ancho, alto]: [f32; 4],
    tipo: Value,
    color: &str,
    alinear: &str,
) -> Value {
    texto(
        id,
        contenido,
        con(
            o.en(x, y, ancho, alto),
            json!({ "tipo": tipo, "color": color, "alinear_texto": alinear }),
        ),
    )
}

/// Cambia el estilo cuando se cumple cada condición.
fn estados(mut nodo: Value, cambios: &[(&str, Value)]) -> Value {
    nodo["estados"] = cambios
        .iter()
        .map(|(cuando, estilo)| json!({ "cuando": cuando, "estilo": estilo }))
        .collect();
    nodo
}

/// El cuadrado de color de 24 con su signo.
fn icono(o: &Obra, id: &str, fondo: &str, signo: &str) -> Value {
    visible(
        json!({
            "tipo": "caja", "id": format!("icono_{id}"),
            "estilo": con(o.en(X, 8.0, 24.0, 24.0), json!({
                "fondo": fondo, "radio": o.px(6.0),
            })),
            "hijos": [{
                "tipo": "camino", "id": "signo", "vista": [24, 24], "camino": signo,
                "estilo": con(o.en(0.0, 0.0, 24.0, 24.0), json!({
                    "borde": { "ancho": o.px(3.0), "color": "#141113" },
                })),
            }],
        }),
        &format!("icono={id}"),
    )
}

/// Respuesta, por cuánto y confianza; o la frase mientras no hay respuesta.
fn cabecera(o: &Obra) -> Vec<Value> {
    let mut hijos = vec![visible(
        caja(
            "roja",
            con(
                o.en(0.0, 0.0, ANCHO, 37.0),
                json!({ "fondo": "#b32934", "radio": [o.px(7.0), o.px(7.0), 0, 0] }),
            ),
        ),
        "roja",
    )];
    hijos.extend([
        icono(
            o,
            "nada",
            "#ffffff17",
            "M5.500 12H8M10.750 12H13.250M16 12H18.500",
        ),
        icono(o, "llega", "#22c55e", "M7 12.5L10.500 16L17 9"),
        icono(o, "no", "#f59e0b", "M8 8L16 16M16 8L8 16"),
        icono(
            o,
            "entra",
            "#ffffff",
            "M12 6V14M8.500 11L12 14.500L15.500 11M6 15V18H18V15",
        ),
    ]);
    // Los signos sobre fondo tenue van claros.
    hijos[1]["hijos"][0]["estilo"]["borde"]["color"] = json!(TEXTO);
    let apagado = json!({ "opacidad": 0.55 });
    hijos.push(estados(
        json!({
            "tipo": "caja", "id": "respuesta",
            "estilo": con(o.en(43.0, 8.0, 184.0, 24.0), json!({
                "direccion": "fila", "alinear": "centro", "hueco": o.px(8.0),
            })),
            "hijos": [
                texto("titulo", "{titulo}", json!({
                    "tipo": o.display(21.0, 0.0, 24.0),
                    "color": "$color.titulo.{titulo_tono}", "encoger": 0,
                })),
                texto("detalle", "{detalle}", json!({
                    "tipo": letra(o, 600, 11.0, 14.0), "color": TEXTO, "encoger": 0,
                })),
            ],
        }),
        &[("atenuado", apagado.clone())],
    ));
    for (id, campo, y, sola) in [
        ("frase1", "{frase1}", 7.0, true),
        ("frase2", "{frase2}", 20.0, false),
    ] {
        let nodo = linea(
            o,
            id,
            campo,
            [43.0, y, 206.0, 13.0],
            letra(o, 600, 11.0, 13.0),
            TEXTO,
            "inicio",
        );
        hijos.push(if sola {
            estados(nodo, &[("frase_sola", json!({ "arriba": o.px(13.5) }))])
        } else {
            nodo
        });
    }
    for (i, (x, alto)) in [(234.0, 4.0), (239.5, 7.5), (245.0, 11.0)]
        .into_iter()
        .enumerate()
    {
        let lleno = json!({ "fondo": TEXTO });
        let mut barra = visible(
            caja(
                &format!("confianza{i}"),
                con(
                    o.en(x, 25.5 - alto, 4.0, alto),
                    json!({
                        "fondo": if i == 0 { TEXTO } else { "#ffffff30" },
                        "radio": o.px(1.0),
                    }),
                ),
            ),
            "hay_confianza",
        );
        if i == 1 {
            barra = estados(
                barra,
                &[
                    ("confianza=media", lleno.clone()),
                    ("confianza=alta", lleno),
                ],
            );
        } else if i == 2 {
            barra = estados(barra, &[("confianza=alta", lleno)]);
        }
        hijos.push(barra);
    }
    hijos
}

/// Qué hacer a la izquierda y cuánto cargar a la derecha.
fn orden(o: &Obra) -> Vec<Value> {
    [
        ("linea_izq", "{linea_izq}", "inicio"),
        ("linea_der", "{linea_der}", "fin"),
    ]
    .into_iter()
    .map(|(id, campo, alinear)| {
        estados(
            linea(
                o,
                id,
                campo,
                [X, 37.0, INTERIOR, 15.0],
                letra(o, 600, 12.0, 15.0),
                TEXTO,
                alinear,
            ),
            &[
                ("atenuado", json!({ "opacidad": 0.55 })),
                ("roja", json!({ "arriba": o.px(49.0) })),
            ],
        )
    })
    .collect()
}

/// La tira del stint, el motivo que la sustituye y la barra de repostaje.
fn centro(o: &Obra) -> Vec<Value> {
    let (ancho, alto) = (
        (tira::ANCHO + 2.0 * tira::BORDE) as f32,
        (tira::ALTO + 2.0 * tira::BORDE) as f32,
    );
    let x = X - tira::BORDE as f32;
    let camino = |campo: &str, pintura: Value| {
        json!({
            "tipo": "linea", "id": campo, "de": campo, "vista": [ancho, alto],
            "cerrada": true, "estilo": con(o.en(x, TIRA, ancho, alto), pintura),
        })
    };
    let color = |campo, color: &str| camino(campo, json!({ "fondo": color }));
    let mut hijos = vec![
        color("apagadas", "#ffffff17"),
        color("quedan", "#ffffff45"),
        color("ventana", "#f59e0b"),
        color("sin_gasolina", "#ff3b30"),
        color("verdes_hechas", "#22c55e40"),
        color("verdes", "#22c55e"),
        color("verdes_sobran", "#22c55e80"),
        camino(
            "ahora",
            json!({ "borde": { "ancho": o.px(1.5), "color": "#ffffff" } }),
        ),
    ];
    let bandera = |id: &str, vista: &str, fondo: &str| {
        visible(
            json!({
                "tipo": "camino", "id": id, "vista": [tira::BANDERA, tira::ALTO],
                "camino": vista,
                "estilo": con(
                    o.en(x, TIRA + tira::BORDE as f32, tira::BANDERA as f32, tira::ALTO as f32),
                    json!({ "fondo": fondo, "x": "{bandera_x}" }),
                ),
            }),
            "bandera",
        )
    };
    hijos.extend([
        bandera("bandera_fondo", "M0 0H13V9H0Z", "#ffffff"),
        bandera(
            "bandera_cuadros",
            "M0 0H3V3H0ZM6 0H9V3H6ZM3 3H6V6H3ZM9 3H13V6H9ZM0 6H3V9H0ZM6 6H9V9H6Z",
            "#111111",
        ),
    ]);
    // El número de stint, en el hueco que la tira le deja.
    hijos.push(linea(
        o,
        "stint",
        "{stint}",
        [X, 55.0, tira::NUMERO as f32 - 4.0, 12.0],
        letra(o, 500, 10.0, 12.0),
        TENUE,
        "inicio",
    ));
    for (id, campo, alinear) in [("motivo", "{motivo}", "inicio"), ("edad", "{edad}", "fin")] {
        hijos.push(linea(
            o,
            id,
            campo,
            [X, 55.0, INTERIOR, 12.0],
            letra(o, 500, 10.0, 12.0),
            TENUE,
            alinear,
        ));
    }
    hijos.extend([
        visible(
            caja(
                "carga_pista",
                con(
                    o.en(X, 68.0, INTERIOR, 3.0),
                    json!({ "fondo": "#ffffff17", "radio": o.px(1.5) }),
                ),
            ),
            "carga_barra",
        ),
        visible(
            json!({
                "tipo": "barra", "id": "carga_lleno",
                "estilo": con(o.en(X, 68.0, INTERIOR, 3.0), json!({
                    "fondo": o.color("fuel.refuel"), "radio": o.px(1.5),
                    "largo": "{carga_largo}",
                })),
                "transiciones": { "largo": vantare::frenada(o.n("motion.reorder_ms")) },
            }),
            "carga_barra",
        ),
    ]);
    hijos
}

/// Una fila: nombre, en depósito, por vuelta y para cuántas vueltas.
fn fila(o: &Obra, id: &str, nombre: &str, y: f32, (propio, otro): (&str, &str)) -> Value {
    // La fila que manda va clara; la otra, tenue.
    let cambia = ("manda=energia", json!({ "color": otro }));
    let mut hijos = vec![estados(
        linea(
            o,
            "nombre",
            nombre,
            [X, 1.0, 70.0, 14.0],
            letra(o, 500, 10.5, 14.0),
            propio,
            "inicio",
        ),
        std::slice::from_ref(&cambia),
    )];
    let columna = (INTERIOR + 10.0 - 10.0 - 66.0) / 3.0;
    for (n, campo) in (0_u8..).zip(["nivel", "vuelta", "resta"]) {
        let derecha = X + 66.0 + columna * f32::from(n + 1);
        let mut cambios = vec![cambia.clone()];
        let rojo = format!("{id}_tono=rojo");
        if campo == "resta" {
            cambios.push((&rojo, json!({ "color": "#ff6b61" })));
        }
        hijos.push(estados(
            linea(
                o,
                campo,
                &format!("{{{id}_{campo}}}"),
                [derecha - columna, -0.5, columna, FILA],
                o.display(14.0, 0.0, FILA),
                propio,
                "fin",
            ),
            &cambios,
        ));
    }
    json!({
        "tipo": "caja", "id": format!("fila_{id}"),
        "estilo": o.en(0.0, y, ANCHO, FILA),
        "hijos": hijos,
    })
}

fn tabla(o: &Obra, a: &Ajustes) -> Value {
    let f = a.frases();
    let resalte = estados(
        caja(
            "resalte",
            con(
                o.en(X - 5.0, 0.0, INTERIOR + 10.0, FILA),
                json!({ "fondo": "#ffffff17", "radio": o.px(4.0) }),
            ),
        ),
        &[
            ("manda=energia", json!({ "arriba": o.px(FILA) })),
            ("manda=ninguno", json!({ "opacidad": 0 })),
        ],
    );
    let energia = visible(
        fila(o, "ene", f.di("Energía", "Energy"), FILA, (TENUE, TEXTO)),
        "hay_energia",
    );
    let arriba = json!({ "arriba": o.px(TABLA_GRATIS) });
    estados(
        json!({
            "tipo": "caja", "id": "tabla",
            "estilo": o.en(0.0, TABLA, ANCHO, 2.0 * FILA),
            "hijos": [
                resalte,
                fila(o, "comb", f.di("Combustible", "Fuel"), 0.0, (TEXTO, TENUE)),
                energia,
            ],
        }),
        &[
            ("talla=gratis", arriba.clone()),
            ("talla=gratis_sin_energia", arriba),
        ],
    )
}

/// Rojo alrededor del panel con combustible bajo; `late` lo hace latir.
fn borde_bajo(o: &Obra) -> Value {
    let mut borde = caja(
        "borde_bajo",
        json!({
            "posicion": "absoluta", "izquierda": 0, "arriba": 0,
            "ancho": o.px(ANCHO), "alto": "100%",
            "radio": o.px(7.0),
            "borde": { "ancho": o.px(1.0), "color": o.color("fuel.low_border") },
        }),
    );
    // |cos| del pintor actual: media vuelta de `low_pulse_ms`.
    borde["bucle"] = json!({
        "propiedad": "opacidad", "valores": [1.0, 0.55],
        "duracion": f64::from(o.n("fuel.low_pulse_ms")) / 2.0, "cuando": "late",
    });
    visible(borde, "bajo")
}

pub fn diseno(a: &Ajustes, zoom: f32) -> Diseno {
    let o = obra(a, zoom);
    let mut hijos = cabecera(&o);
    hijos.extend(orden(&o));
    hijos.extend(centro(&o));
    hijos.push(tabla(&o, a));
    hijos.push(borde_bajo(&o));
    let alto = |v: f32| json!({ "alto": o.px(v) });
    let cuerpo = estados(
        o.seccion("cuerpo", ALTO, None, &hijos),
        &[
            ("talla=sin_energia", alto(ALTO - FILA)),
            ("talla=gratis", alto(ALTO_GRATIS)),
            ("talla=gratis_sin_energia", alto(ALTO_GRATIS - FILA)),
        ],
    );
    let mut raiz = vantare::panel_con(&o, ANCHO, vec![cuerpo], 0.0);
    raiz["estilo"]["radio"] = json!(o.px(7.0));
    let colores = json!({
        "titulo": mapa(&[
            ("blanco", "#ffffff".to_owned()),
            ("ambar", "#ffb52e".to_owned()),
            ("verde", "#4ade80".to_owned()),
        ]),
    });
    vantare::diseno(
        &o,
        ("combustible", "combustible/1"),
        &raiz,
        colores,
        include_str!("combustible.modelo.json"),
    )
}
