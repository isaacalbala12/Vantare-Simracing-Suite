//! El dibujo de `native/ui/src/multiclass_relative/mod.rs`: panel de 440 de
//! ancho y filas de 24, con la clase en una pastilla de su color.
#![allow(clippy::cast_precision_loss)] // Pocas filas y pocos coches.
use serde_json::{Value, json};
use vantare_domain::widget_settings::look::{Accent, Tone};

use super::modelo::Ajustes;
use crate::comun::obra::{Diseno, Obra, alfa, caja, con, mapa, texto, visible};
use crate::comun::vantare;

pub const ANCHO: f32 = 440.0;
/// Aquí el margen es un punto más ancho que el del kit.
const MARGEN: f32 = 13.0;
const CONTRATO: &str = include_str!("multiclase.modelo.json");
/// Donde empieza el nombre y donde acaba, con la diferencia a su derecha.
const NOMBRE: f32 = 137.0;
const FIN_NOMBRE: f32 = ANCHO - MARGEN - 56.0;

pub fn alto(a: &Ajustes) -> f32 {
    77.0 + 24.0 * a.contenido.row_count as f32
}

fn cabecera(o: &Obra) -> Value {
    let (alto, hueco) = (o.var("header_height"), o.var("header_gap"));
    let letra = o.fuente("Inter", 400, 11.0, 0.3, alto);
    let sitio = o.en(MARGEN, 0.0, ANCHO - 2.0 * MARGEN, alto);
    let titulo = json!({ "tipo": letra, "color": o.c("muted") });
    let contexto = con(titulo.clone(), json!({ "alinear_texto": "fin" }));
    o.seccion(
        "cabecera",
        o.var("padding_y") + 1.0 + alto + hueco,
        None,
        &[json!({
            "tipo": "caja", "id": "cabecera_linea",
            "estilo": o.en(0.0, o.var("padding_y") + 1.0, ANCHO, alto),
            "hijos": [
                texto("titulo", "{titulo}", con(sitio.clone(), titulo)),
                texto("contexto", "{contexto}", con(sitio, contexto)),
            ],
        })],
    )
}

#[allow(clippy::too_many_lines)] // Una celda detrás de otra.
fn celdas(o: &Obra) -> Vec<Value> {
    let alto = o.g("row_height");
    let chapa = |x: f32, ancho: f32| o.en(x, 4.0, ancho, 16.0);
    let radio = o.px(3.0);
    let baja = o.n("fonts.display_baseline");
    let mut clase = texto(
        "clase_texto",
        "{fila.clase_texto}",
        con(
            chapa(MARGEN, 38.0),
            json!({
                "arriba": o.px(4.0 + baja), "tipo": o.display(11.0, 1.0, 16.0),
                "color": "#ffffff", "alinear_texto": "centro",
            }),
        ),
    );
    clase["estados"] = json!([{ "cuando": "fila.gt3", "estilo": { "color": "#06210f" } }]);
    let mut gap = vantare::cifras(
        o,
        ("gap", "{fila.gap}"),
        (ANCHO - MARGEN - 48.0, 48.0, 0.0),
        o.mono(12.0, alto),
        &o.c("value"),
    );
    gap["estados"] = json!([
        { "cuando": "fila.resalte=jugador", "estilo": { "color": o.c("text") } },
        { "cuando": "congelado", "estilo": { "color": o.c("frozen") } },
    ]);
    // El nombre deja libre lo que ocupe el aviso: el tráfico mide su texto; la
    // tendencia, siempre lo mismo.
    let mut aviso = texto(
        "aviso",
        "{fila.aviso}",
        json!({
            "encoger": 0, "alto": o.px(16.0), "radio": radio,
            "tipo": o.mono(11.0, 16.0), "color": "$color.aviso.{fila.aviso_tipo}",
            "alinear_texto": "fin",
        }),
    );
    aviso["estados"] = json!([
        { "cuando": "fila.aviso_tipo=encima", "estilo": {
            "relleno": [0, o.px(5.0)], "fondo": alfa("#f25a5a", 0.75),
        } },
        { "cuando": "fila.aviso_tipo=buena", "estilo": { "min_ancho": o.px(58.0) } },
        { "cuando": "fila.aviso_tipo=mala", "estilo": { "min_ancho": o.px(58.0) } },
    ]);
    let mut nombre = json!({
        "tipo": "caja", "id": "nombre",
        "estilo": { "direccion": "fila", "crecer": 1, "min_ancho": 0 },
        "hijos": [texto("piloto", "{fila.piloto}", json!({
            "tipo": o.cuerpo(13.0, alto), "color": o.c("text"),
        }))],
    });
    let separado = |cuando: &str, hueco: f32| {
        json!({
            "cuando": format!("fila.aviso_tipo={cuando}"),
            "estilo": { "relleno": [0, o.px(hueco), 0, 0] },
        })
    };
    nombre["estados"] = json!([separado("encima", 10.0), separado("cerca", 20.0)]);
    let mut separador = caja(
        "separador",
        con(
            o.en(MARGEN, 0.0, ANCHO - 2.0 * MARGEN, 1.0),
            json!({ "fondo": "#00000000" }),
        ),
    );
    separador["estados"] =
        json!([{ "cuando": "fila.separador", "estilo": { "fondo": o.c("line") } }]);
    vec![
        vantare::resalte(o, ANCHO, &[]),
        separador,
        caja(
            "clase",
            con(
                chapa(MARGEN, 38.0),
                json!({ "radio": radio, "fondo": "$color.clase.{fila.clase}" }),
            ),
        ),
        clase,
        texto(
            "posicion",
            "{fila.posicion}",
            con(
                o.en(61.0, baja, 32.0, alto),
                json!({ "tipo": o.display(14.0, 0.0, alto), "color": o.c("muted") }),
            ),
        ),
        caja(
            "dorsal_chapa",
            con(
                chapa(93.0, 34.0),
                json!({ "radio": radio, "fondo": alfa("#ffffff", 0.06) }),
            ),
        ),
        texto(
            "dorsal",
            "{fila.dorsal}",
            con(
                chapa(97.0, 38.0),
                json!({ "tipo": o.mono(11.0, 16.0), "color": "#b0a7a9" }),
            ),
        ),
        json!({
            "tipo": "caja", "id": "nombre_y_aviso",
            "estilo": con(
                o.en(NOMBRE, 0.0, FIN_NOMBRE - NOMBRE, alto),
                json!({ "direccion": "fila", "alinear": "centro" }),
            ),
            "hijos": [nombre, aviso],
        }),
        gap,
    ]
}

/// Las barras de cada hueco sin coche, debajo de las filas.
fn huecos(o: &Obra, cuantas: usize) -> Vec<Value> {
    let barras = vantare::esqueleto(o, ANCHO, cuantas, None);
    let barras = barras["hijos"][0]["hijos"].as_array().cloned();
    barras
        .unwrap_or_default()
        .chunks(4)
        .enumerate()
        .map(|(i, barras)| {
            visible(
                json!({
                    "tipo": "caja", "id": format!("hueco{i}"),
                    "estilo": o.en(0.0, 0.0, ANCHO, cuantas as f32 * o.g("row_height")),
                    "hijos": barras,
                }),
                &format!("hueco_{i}"),
            )
        })
        .collect()
}

fn filas(o: &Obra, cuantas: usize) -> Value {
    let mut lista = vantare::filas(o, ANCHO, &celdas(o));
    lista["plantilla"]["visible"] = json!("!fila.vacio");
    let mut hijos = huecos(o, cuantas);
    hijos.push(lista);
    o.seccion("tabla", cuantas as f32 * o.g("row_height"), None, &hijos)
}

fn pie(o: &Obra) -> Value {
    let (y, alto) = (vantare::pie_y(o), o.g("footer_height"));
    let ancho = ANCHO - 2.0 * MARGEN;
    let linea = o.en(MARGEN, o.g("footer_gap"), ancho, 1.0);
    let letra = json!({ "tipo": o.cuerpo(o.n("fonts.header"), alto), "color": o.c("muted") });
    o.seccion(
        "pie",
        y + alto,
        None,
        &[
            caja("pie_linea", con(linea, json!({ "fondo": o.c("line") }))),
            texto(
                "pie_texto",
                "{pie}",
                con(o.en(MARGEN, y, ancho, alto), letra),
            ),
        ],
    )
}

pub fn diseno(a: &Ajustes, zoom: f32) -> Diseno {
    let o = Obra::nueva(Tone::Neo, Accent::Red, zoom);
    let raiz = vantare::panel(
        &o,
        ANCHO,
        vec![cabecera(&o), filas(&o, a.contenido.row_count), pie(&o)],
    );
    let avisos = mapa(&[
        ("ninguno", "#00000000".to_owned()),
        ("encima", "#ffffff".to_owned()),
        ("cerca", "#ff8a8a".to_owned()),
        ("buena", o.c("gain")),
        ("mala", o.c("loss")),
    ]);
    vantare::diseno(
        &o,
        ("multiclase", "multiclase/1"),
        &raiz,
        json!({ "aviso": avisos }),
        CONTRATO,
    )
}
