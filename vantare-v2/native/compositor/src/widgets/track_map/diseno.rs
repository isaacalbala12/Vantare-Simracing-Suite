//! El dibujo de `native/ui/src/track_map/mod.rs`: 320 × 248. El trazado se pinta
//! una vez; cada coche es una capa y moverlo no pinta nada.
use serde_json::{Value, json};
use vantare_domain::widget_settings::look::{Accent, Tone};

use super::modelo::{Ajustes, ESCALA, ORIGEN};
use crate::comun::obra::{Diseno, Obra, alfa, con, mapa, texto};
use crate::comun::vantare;

pub const ANCHO: f32 = 320.0;
pub const ALTO: f32 = 248.0;
const CONTRATO: &str = include_str!("mapa.modelo.json");
const PROPIO: &str = "#e14a54";

/// `Kit::label_shadow`: las copias oscuras de debajo (color, x, y) y el texto.
fn con_sombra(color: &str, copia: impl Fn(usize, &str, f32, f32) -> Value) -> Vec<Value> {
    let suave = alfa("#000000", 0.35);
    [
        (suave.as_str(), -1.0, 0.0),
        (&suave, 1.0, 0.0),
        (&suave, 0.0, -1.0),
        (&suave, 0.0, 2.0),
        (&alfa("#000000", 0.9), 0.0, 1.0),
        (color, 0.0, 0.0),
    ]
    .into_iter()
    .enumerate()
    .map(|(i, (color, dx, dy))| copia(i, color, dx, dy))
    .collect()
}

/// El circuito a la izquierda, recortado con «…» si no cabe, y la sesión.
fn cabecera(o: &Obra) -> Value {
    let letra = o.fuente("Inter", 400, 10.0, 0.3, 18.0);
    let filas = con_sombra(&o.c("muted"), |i, color, dx, dy| {
        let estilo = json!({ "tipo": letra, "color": color, "alto": o.px(18.0) });
        json!({
            "tipo": "caja", "id": format!("fila_{i}"),
            "estilo": con(o.en(12.0 + dx, 2.0 + dy, ANCHO - 24.0, 18.0), json!({
                "direccion": "fila", "justificar": "entre", "hueco": o.px(8.0),
            })),
            "hijos": [
                texto("circuito", "{circuito}", con(estilo.clone(), json!({ "min_ancho": 0, "encoger": 1 }))),
                texto("sesion", "{sesion}", con(estilo, json!({ "encoger": 0 }))),
            ],
        })
    });
    json!({
        "tipo": "caja", "id": "cabecera", "capa": true,
        "estilo": o.en(0.0, 8.0, ANCHO, 24.0), "hijos": filas,
    })
}

/// Un texto suelto con su sombra, en su capa.
fn rotulo(o: &Obra, id: &str, [x, y, ancho, alto]: [f32; 4], letra: &Value) -> Value {
    let copias = con_sombra(&o.c("muted"), |i, color, dx, dy| {
        texto(
            &format!("{id}_{i}"),
            &format!("{{{id}}}"),
            con(
                o.en(2.0 + dx, 2.0 + dy, ancho, alto),
                json!({ "tipo": letra, "color": color }),
            ),
        )
    });
    json!({
        "tipo": "caja", "id": format!("{id}_caja"), "capa": true,
        "estilo": o.en(x - 2.0, y - 2.0, ancho + 4.0, alto + 6.0), "hijos": copias,
    })
}

/// La pista: un trazo ancho y tenue y otro fino encima, de los mismos puntos.
fn pista(o: &Obra, transparente: bool) -> Value {
    let ancho = if transparente {
        alfa("#000000", 0.55)
    } else {
        alfa("#ffffff", 0.07)
    };
    let trazos: Vec<Value> = [(13.0, ancho), (5.0, "#a39a9c".to_owned())]
        .into_iter()
        .enumerate()
        .map(|(i, (grosor, color))| {
            json!({
                "tipo": "linea", "id": format!("trazo_{i}"), "de": "pista",
                "vista": [320, 220], "cerrada": true,
                "estilo": con(
                    o.en(ORIGEN.0, ORIGEN.1, 320.0 * ESCALA, 220.0 * ESCALA),
                    json!({ "borde": { "ancho": o.px(grosor), "color": color } }),
                ),
            })
        })
        .collect();
    json!({
        "tipo": "caja", "id": "pista", "capa": true,
        "estilo": o.en(0.0, 0.0, ANCHO, ALTO), "hijos": trazos,
    })
}

/// Los coches en el orden de la foto, el jugador incluido: el último tapa.
fn coches(o: &Obra) -> Value {
    let circulo = |radio: f32| o.en(-radio, -radio, 2.0 * radio, 2.0 * radio);
    let punto = json!({
        "tipo": "arco", "id": "punto",
        "estilo": con(circulo(4.5), json!({
            "fondo": "$color.clase_mapa.{c.clase}",
            "borde": { "ancho": o.px(1.5), "color": "#110f10" },
        })),
        "estados": [{ "cuando": "c.propio", "estilo": con(circulo(5.5), json!({
            "borde": { "ancho": o.px(2.0), "color": "#ffffff" },
        })) }],
    });
    // Sin ancho no hay halo: solo el jugador lo lleva.
    let halo = json!({
        "tipo": "arco", "id": "halo",
        "estilo": con(o.en(0.0, 0.0, 0.0, 0.0), json!({ "fondo": alfa(PROPIO, 0.25) })),
        "estados": [{ "cuando": "c.propio", "estilo": circulo(9.0) }],
    });
    json!({
        "tipo": "lista", "id": "coches", "de": "coches", "como": "c", "clave": "id",
        "plantilla": {
            "tipo": "caja", "id": "coche",
            "estilo": con(o.en(0.0, 0.0, 0.0, 0.0), json!({ "x": "{c.x}", "y": "{c.y}" })),
            "hijos": [halo, punto],
        },
    })
}

pub fn diseno(a: &Ajustes, zoom: f32) -> Diseno {
    let o = Obra::nueva(Tone::Neo, Accent::Red, zoom);
    let display = o.n("fonts.display_baseline");
    let letra_aviso = o.cuerpo(11.0, 16.0);
    let aviso = json!({
        "tipo": "lista", "id": "aviso", "de": "aviso", "como": "linea", "clave": "id",
        "plantilla": {
            "tipo": "caja", "id": "linea",
            "estilo": { "ancho": o.px(ANCHO), "alto": o.px(16.0), "encoger": 0 },
            "hijos": con_sombra(&o.c("text"), |i, color, dx, dy| {
                texto(&format!("linea_{i}"), "{linea.texto}", con(
                    o.en(dx, dy, ANCHO, 16.0),
                    json!({ "tipo": letra_aviso, "color": color, "alinear_texto": "centro" }),
                ))
            }),
        },
    });
    let hijos = [
        cabecera(&o),
        pista(&o, a.transparente),
        coches(&o),
        rotulo(
            &o,
            "vacio",
            [22.0, 115.0 + display, 290.0, 20.0],
            &o.display(13.0, 1.0, 20.0),
        ),
        rotulo(&o, "pie", [12.0, 222.0, 296.0, 18.0], &o.cuerpo(11.0, 18.0)),
        json!({
            "tipo": "caja", "id": "aviso_caja",
            "estilo": con(o.en(0.0, 92.0, ANCHO, 64.0), json!({ "direccion": "columna", "justificar": "centro" })),
            "hijos": [aviso],
        }),
    ];
    let mut panel = vantare::panel(&o, ANCHO, vec![o.seccion("cuerpo", ALTO, None, &hijos)]);
    // Aquí el dibujo llega hasta abajo: el margen final sobra.
    if let Some(secciones) = panel["hijos"].as_array_mut() {
        secciones.pop();
    }
    if a.transparente
        && let Some(estilo) = panel["estilo"].as_object_mut()
    {
        for quitar in ["fondo", "borde", "sombra"] {
            estilo.remove(quitar);
        }
    }
    let colores = json!({ "clase_mapa": mapa(&[
        ("hypercar", PROPIO.into()),
        ("lmp2", "#4f8ef7".into()),
        ("lmp3", "#f59e0b".into()),
        ("gt3", "#22c55e".into()),
        ("otra", "#6b7280".into()),
        ("propio", PROPIO.into()),
    ]) });
    vantare::diseno(&o, ("mapa", "mapa/1"), &panel, colores, CONTRATO)
}
