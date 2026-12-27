//! El aspecto Eficiencia (523 × 272), con la geometría de
//! `native/ui/src/fuel_strategy/eficiencia.rs`.
use serde_json::{Value, json};
use vantare_domain::Snapshot;
use vantare_domain::format::PLACEHOLDER;
use vantare_domain::fuel_strategy::{LapsBasis, history_consumed, history_lap, labels};

use super::modelo::Ajustes;
use crate::comun::eficiencia::{self as comun, APAGADO, Obra, TINTA};
use crate::comun::obra::{Diseno, caja, con, texto, visible};

pub const TAMANO: (f32, f32) = (523.0, 272.0);
const MARGEN: f32 = 7.0;
const FILA: f32 = 23.0;
/// Donde empiezan las filas de datos y las del historial.
const DATOS: f32 = 58.0;
const HISTORIAL: f32 = 173.0;
const POR_COLUMNA: usize = 4;
const DORADO: &str = "#e2c568";

fn ancho_de_columna(columnas: usize) -> f32 {
    (TAMANO.0 - 2.0 * MARGEN) / if columnas > 1 { 2.0 } else { 1.0 }
}

pub fn modelo(foto: &Snapshot, a: &Ajustes) -> Value {
    let board = a.tablero(foto);
    let t = labels(&board, a.prefs);
    let visibles: Vec<_> = board.history_rows().map(|(_, fila)| fila).collect();
    let columnas = visibles.len().div_ceil(POR_COLUMNA);
    let historial: Vec<Value> = visibles
        .iter()
        .enumerate()
        .map(|(i, fila)| {
            let segunda = i >= POR_COLUMNA;
            json!({
                "id": i.to_string(),
                // La capa, a píxel entero; lo que falta lo pone el diseño por dentro.
                "x": if segunda { (ancho_de_columna(columnas) * a.zoom).floor() } else { 0.0 },
                "segunda": segunda,
                "y": f32::from(u8::try_from(i % POR_COLUMNA).unwrap_or(0)) * FILA * a.zoom,
                "vuelta": history_lap(fila.lap, a.prefs.language),
                "consumo": history_consumed(fila.consumed),
            })
        })
        .collect();
    json!({
        "en_garaje": false,
        "pausa": false,
        "pausa_texto": "",
        "esperando": t.status.is_some(),
        "hay_estado": t.status.is_some(),
        "estado": t.status.unwrap_or_default(),
        "nivel": t.fuel,
        "media": t.average,
        "minimo": t.minimum,
        "maximo": t.maximum,
        "paradas": t.stops,
        // Sin autonomía, el dominio da las vueltas que quedan de carrera: aquí se
        // leerían como las que aguanta el depósito.
        "vueltas": if t.laps_basis == Some(LapsBasis::Session) {
            PLACEHOLDER.to_owned()
        } else {
            t.laps
        },
        "necesario": t.required,
        "meta": t.finish,
        "hay_historial": !historial.is_empty(),
        "dos_columnas": columnas > 1,
        "historial": historial,
    })
}

pub fn diseno(a: &Ajustes, zoom: f32) -> Diseno {
    let (ancho, alto) = TAMANO;
    let o = Obra { ancho, zoom };
    // Los rótulos, en el idioma del usuario, son los del dominio.
    let t = labels(&a.tablero(&Snapshot::default()), a.prefs);
    let mut estado = texto(
        "estado",
        "{estado}",
        con(
            o.en(MARGEN, (alto - 14.0) / 2.0, ancho - 2.0 * MARGEN, 14.0),
            json!({
                "tipo": o.fuente(600, 14.0, 0.14, 14.0), "color": APAGADO,
                "alinear_texto": "centro",
            }),
        ),
    );
    estado["visible"] = json!("hay_estado");
    let mut datos = principales(o, t.labels, t.stops_label, a.widget.show_projection);
    datos.push(historial(o, t.history_label));
    let cuerpo = visible(
        json!({
            "tipo": "caja", "id": "datos",
            "estilo": o.en(0.0, 0.0, ancho, alto),
            "hijos": datos,
        }),
        "!hay_estado",
    );
    let mut raiz = comun::panel(&o, alto, vec![estado, cuerpo]);
    // El marco del 12 % con el borde de arriba al 24 % (`paint_highlighted_frame`);
    // el de la pieza común es el del Relative, más apagado.
    raiz["estilo"]["borde"]["color"] = json!("#ffffff1f");
    for hijo in raiz["hijos"].as_array_mut().into_iter().flatten() {
        if hijo["id"] == "borde_brillo" {
            hijo["estilo"]["fondo"] = json!("#ffffff23");
        }
    }
    comun::diseno(
        ("combustible", "combustible-eficiencia/1"),
        &raiz,
        include_str!("combustible-eficiencia.modelo.json"),
    )
}

fn principales(o: Obra, rotulos: [&str; 5], paradas: &str, proyeccion: bool) -> Vec<Value> {
    let interior = o.ancho - 2.0 * MARGEN;
    let rotulo = |id: &str, valor: &str, x: f32, y: f32, alto: f32| {
        texto(
            id,
            valor,
            con(
                o.en(x, y, 150.0, alto),
                json!({ "tipo": o.fuente(600, 11.0, 0.0, alto), "color": APAGADO }),
            ),
        )
    };
    let valor = |id: &str, (x, y, ancho): (f32, f32, f32), color: &str, alinear: &str| {
        texto(
            &format!("v_{id}"),
            &format!("{{{id}}}"),
            con(
                o.en(x, y, ancho, FILA),
                json!({
                    "tipo": o.fuente(650, 14.0, 0.0, FILA), "color": color,
                    "alinear_texto": alinear,
                }),
            ),
        )
    };
    let mut hijos = vec![
        rotulo("r_nivel", rotulos[0], MARGEN, 22.0, 11.0),
        texto(
            "v_nivel",
            "{nivel}",
            con(
                o.en(MARGEN, 14.0, interior, 28.0),
                json!({
                    "tipo": o.fuente(700, 28.0, 0.0, 28.0), "color": TINTA,
                    "alinear_texto": "fin",
                }),
            ),
        ),
        rotulo("r_minimo", "MIN", 104.0, DATOS, FILA),
        valor("minimo", (134.0, DATOS, 87.0), TINTA, "inicio"),
        rotulo("r_maximo", "MAX", 250.0, DATOS, FILA),
        valor("maximo", (280.0, DATOS, 87.0), TINTA, "inicio"),
    ];
    let filas = [
        ("media", TINTA),
        ("vueltas", TINTA),
        ("necesario", DORADO),
        ("meta", DORADO),
    ];
    let cuantas = if proyeccion { filas.len() } else { 1 };
    let mut y = DATOS;
    for ((id, color), nombre) in filas.iter().zip(&rotulos[1..]).take(cuantas) {
        hijos.push(caja(
            &format!("raya_{id}"),
            con(
                o.en(MARGEN, y, interior, 1.0),
                json!({ "fondo": "#f5f5f514" }),
            ),
        ));
        hijos.push(rotulo(&format!("r_{id}"), nombre, MARGEN, y, FILA));
        hijos.push(valor(id, (MARGEN, y, interior), color, "fin"));
        y += FILA;
    }
    if proyeccion {
        let y = DATOS + 3.0 * FILA;
        hijos.push(rotulo("r_paradas", paradas, 164.0, y, FILA));
        hijos.push(valor("paradas", (240.0, y, 90.0), DORADO, "inicio"));
    }
    hijos
}

/// Hasta ocho vueltas, de la más reciente a la más antigua, en una o dos
/// columnas de cuatro.
fn historial(o: Obra, rotulo: &str) -> Value {
    let uno = ancho_de_columna(1);
    let dos = ancho_de_columna(2);
    // Lo que la segunda columna empieza pasado su píxel.
    let resto = o.px(dos).fract();
    let estados = |izquierda: f32, ancho: f32| {
        json!([
            { "cuando": "dos_columnas", "estilo": { "ancho": o.px(ancho) } },
            { "cuando": "h.segunda", "estilo": { "izquierda": o.px(izquierda) + resto } },
        ])
    };
    let celda = |id: &str, campo: &str, alinear: &str, color: &str, tipo: Value| {
        let mut nodo = texto(
            id,
            campo,
            con(
                o.en(6.0, 0.0, uno - 12.0, FILA),
                json!({ "tipo": tipo, "color": color, "alinear_texto": alinear }),
            ),
        );
        nodo["estados"] = estados(6.0, dos - 12.0);
        nodo
    };
    let mut fondo = caja(
        "h_fondo",
        con(
            o.en(0.0, 0.0, uno, FILA - 1.0),
            json!({ "fondo": "#f5f5f508" }),
        ),
    );
    fondo["estados"] = estados(0.0, dos);
    visible(
        json!({
            "tipo": "caja", "id": "historial",
            "estilo": o.en(MARGEN, HISTORIAL - FILA, o.ancho - 2.0 * MARGEN, 5.0 * FILA),
            "hijos": [
                texto("h_rotulo", rotulo, con(o.en(0.0, 0.0, 150.0, FILA), json!({
                    "tipo": o.fuente(600, 11.0, 0.0, FILA), "color": APAGADO,
                }))),
                {
                    "tipo": "lista", "id": "vueltas", "de": "historial", "como": "h", "clave": "id",
                    "estilo": o.en(0.0, FILA, o.ancho - 2.0 * MARGEN, 4.0 * FILA),
                    "plantilla": {
                        "tipo": "caja", "id": "h_fila",
                        "estilo": con(o.en(0.0, 0.0, uno, FILA), json!({ "x": "{h.x}", "y": "{h.y}" })),
                        "hijos": [
                            fondo,
                            celda("h_vuelta", "{h.vuelta}", "inicio", APAGADO, o.fuente(600, 11.0, 0.0, FILA)),
                            celda("h_consumo", "{h.consumo}", "fin", TINTA, o.fuente(700, 14.0, 0.0, FILA)),
                        ],
                    },
                },
            ],
        }),
        "hay_historial",
    )
}
