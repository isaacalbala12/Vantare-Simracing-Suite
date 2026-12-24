//! Aspecto Vantare (`native/ui/src/pedals/vantare.rs`): barras redondeadas
//! juntas, sin rótulos, con el porcentaje encima. Y las piezas de los dos.
#![allow(
    clippy::cast_possible_truncation,
    clippy::cast_precision_loss,
    clippy::cast_sign_loss
)]
use serde_json::{Value, json};
use vantare_domain::widget_settings::look::Look;

use super::modelo::{
    ALTO, Ajustes, Aviso, BITS, MENSAJE, PEDALES, ajustado, hueco, pico_en_reposo,
};
use crate::comun::obra::{Diseno, Obra, alfa, caja, con, lineal, texto, visible};
use crate::comun::vantare;

pub const CONTRATO: &str = include_str!("pedales.modelo.json");
/// Medio ancho de la caja de un porcentaje: «100%» con holgura.
const MEDIO_TEXTO: f32 = 20.0;
const PISTA: f32 = 16.0;

/// Caja absoluta en píxeles ya ajustados, por sus bordes.
pub fn en_px(izquierda: f32, arriba: f32, derecha: f32, abajo: f32) -> Value {
    json!({
        "posicion": "absoluta", "izquierda": izquierda, "arriba": arriba,
        "ancho": derecha - izquierda, "alto": abajo - arriba,
    })
}

/// Con cada aviso, `estilo` en ese caso.
pub fn con_aviso(mut nodo: Value, estilo: impl Fn(Aviso) -> Value) -> Value {
    nodo["estados"] = Aviso::TODOS
        .iter()
        .map(|a| json!({ "cuando": format!("aviso={}", a.nombre()), "estilo": estilo(*a) }))
        .collect();
    nodo
}

/// La barra de un pedal, sola en su capa y siempre del mismo tamaño: al moverse
/// solo se repinta ella. Crece desde abajo lo que suman sus bits encendidos.
pub fn barra(pedal: &str, caja_px: [f32; 4], aspecto: &Value) -> Value {
    let [izquierda, arriba, derecha, abajo] = caja_px;
    let bits: Vec<Value> = (0..BITS)
        .map(|i| (i, (1_u32 << i) as f32))
        .filter(|(_, alto)| *alto <= abajo - arriba)
        .map(|(i, alto)| {
            json!({
                "tipo": "caja", "id": format!("bit_{i}"),
                "estilo": { "alto": 0, "encoger": 0 },
                "estados": [{ "cuando": format!("{pedal}_{i}"), "estilo": { "alto": alto } }],
            })
        })
        .collect();
    json!({
        "tipo": "caja", "id": format!("{pedal}_barra"), "capa": true,
        // Con un fondo invisible la capa nunca queda vacía: si no, cada vez que se
        // suelta y se pisa el pedal perdería su superficie y habría que crearla.
        "estilo": con(en_px(izquierda, arriba, derecha, abajo), json!({ "fondo": "#00000000" })),
        "hijos": [{
            "tipo": "caja", "id": "relleno",
            "estilo": con(
                json!({ "posicion": "absoluta", "izquierda": 0, "abajo": 0, "ancho": derecha - izquierda }),
                aspecto.clone(),
            ),
            "hijos": bits,
        }],
    })
}

/// El porcentaje, en su capa. `centro` y `arriba`, en puntos; `sombras`, copias
/// desplazadas por debajo (color, x, y).
pub fn porcentaje(
    a: &Ajustes,
    zoom: f32,
    pedal: &str,
    (centro, arriba, alto): (f32, f32, f32),
    letra: &Value,
    color: &str,
    sombras: &[(String, f32, f32)],
) -> Value {
    // La capa, en píxel entero y con sitio para la sombra; el texto, donde toque.
    let izquierda = ((centro - MEDIO_TEXTO - 1.0) * zoom).floor();
    let ancho = (2.0 * (MEDIO_TEXTO + 1.0) * zoom).ceil() + 1.0;
    let y = |aviso: Aviso| ((arriba + aviso.alto(a.aspecto) - 1.0) * zoom).floor();
    let dentro = arriba * zoom - y(Aviso::Ninguno);
    let copia = |i: usize, color: &str, dx: f32, dy: f32| {
        texto(
            &format!("t{i}"),
            &format!("{{{pedal}_texto}}"),
            json!({
                "posicion": "absoluta",
                "izquierda": (centro - MEDIO_TEXTO + dx) * zoom - izquierda,
                "arriba": dentro + dy * zoom,
                "ancho": 2.0 * MEDIO_TEXTO * zoom, "alto": alto * zoom,
                "tipo": letra, "color": color, "alinear_texto": "centro",
            }),
        )
    };
    let mut hijos: Vec<Value> = sombras
        .iter()
        .enumerate()
        .map(|(i, (color, dx, dy))| copia(i, color, *dx, *dy))
        .collect();
    hijos.push(copia(sombras.len(), color, 0.0, 0.0));
    let reposo = y(Aviso::Ninguno);
    let nodo = json!({
        "tipo": "caja", "id": format!("{pedal}_valor"), "capa": true,
        "estilo": en_px(izquierda, reposo, izquierda + ancho, reposo + ((alto + 4.0) * zoom).ceil()),
        "hijos": hijos,
    });
    con_aviso(nodo, |aviso| json!({ "arriba": y(aviso) }))
}

/// El texto de `sin_datos` en el centro del panel, una línea por elemento.
pub fn mensaje(ancho: f32, zoom: f32, letra: &Value, color: &str) -> Value {
    json!({
        "tipo": "caja", "id": "mensaje_caja",
        "estilo": {
            "posicion": "absoluta", "izquierda": 0, "arriba": 0,
            "ancho": ancho * zoom, "alto": ALTO * zoom,
            "direccion": "columna", "justificar": "centro",
        },
        "hijos": [{
            "tipo": "lista", "id": "mensaje", "de": "mensaje", "como": "linea", "clave": "id",
            "plantilla": texto("linea", "{linea.texto}", json!({
                "ancho": ancho * zoom, "alto": 15.0 * zoom, "encoger": 0,
                "tipo": letra, "color": color, "alinear_texto": "centro",
            })),
        }],
    })
}

/// Las barras y sus textos: fuera mientras haya un mensaje.
pub fn columnas(ancho: f32, zoom: f32, hijos: &[Value]) -> Value {
    visible(
        json!({
            "tipo": "caja", "id": "columnas",
            "estilo": en_px(0.0, 0.0, ancho * zoom, ALTO * zoom),
            "hijos": hijos,
        }),
        "sin_mensaje",
    )
}

/// Quita el panel de un nodo: su fondo, su borde y su sombra.
pub fn sin_fondo(nodo: &mut Value) {
    if let Some(estilo) = nodo["estilo"].as_object_mut() {
        for quitar in ["fondo", "borde", "sombra"] {
            estilo.remove(quitar);
        }
    }
}

/// El tamaño que hace caber `mide` (a tamaño `letra`) en `sitio`.
pub fn encoger(letra: f32, mide: f32, sitio: f32) -> f32 {
    if mide > sitio {
        letra * sitio / mide
    } else {
        letra
    }
}

/// Ancho de cada aviso en Rajdhani 600, en partes del tamaño y sin interletra:
/// el widget no puede medir. Los comprueba `los_anchos_de_los_avisos_son_los_reales`.
pub fn ancho_del_aviso(texto: &str) -> f32 {
    match texto {
        "LIMITADOR" => 4.302,
        "LIMITER" => 3.127,
        "DESCONECTADO" => 6.367,
        "DISCONNECTED" => 6.103,
        "DATOS ANTIGUOS" => 6.893,
        "DATA OUT OF DATE" => 7.365,
        "SIN DATOS" => 4.259,
        "NO DATA" => 3.458,
        _ => 0.0,
    }
}

pub const INTERLETRA: f32 = 0.6;

/// La franja de arriba (`Visual::status`), centrada y encogida si no cabe.
fn franja(o: &Obra, a: &Ajustes) -> Vec<Value> {
    let ancho = a.ancho();
    let radio = o.px((o.var("radius") - 1.0).max(0.0));
    let fondo = con_aviso(
        caja(
            "franja",
            con(
                o.en(0.0, 0.0, ancho, 0.0),
                json!({ "fondo": o.c("yellow_fill"), "radio": [radio, radio, 0, 0] }),
            ),
        ),
        |aviso| json!({ "alto": ajustado(aviso.alto(a.aspecto), o.zoom) }),
    );
    let raya = con_aviso(
        caja(
            "franja_raya",
            con(
                o.en(0.0, 0.0, ancho, 0.0),
                json!({ "fondo": o.c("yellow_line") }),
            ),
        ),
        |aviso| {
            let arriba = ajustado(aviso.alto(a.aspecto) - 1.0, o.zoom);
            json!({ "arriba": arriba, "alto": ajustado(aviso.alto(a.aspecto), o.zoom) - arriba })
        },
    );
    let titulo = con_aviso(
        texto(
            "franja_texto",
            "{aviso_1}",
            con(
                o.en(0.0, o.n("fonts.display_baseline"), ancho, 0.0),
                json!({
                    "tipo": o.display(o.n("fonts.banner"), INTERLETRA, o.g("banner_height")),
                    "color": o.c("yellow_text"), "alinear_texto": "centro",
                }),
            ),
        ),
        |aviso| {
            let [dice, _] = aviso.lineas(a.aspecto, a.es());
            let letra = if aviso == Aviso::Limitador {
                11.0
            } else {
                o.n("fonts.banner")
            };
            let mide = letra * ancho_del_aviso(dice) + INTERLETRA * dice.chars().count() as f32;
            let alto = aviso.alto(a.aspecto);
            json!({
                "alto": o.px(alto),
                "tipo": o.display(encoger(letra, mide, ancho - 20.0), INTERLETRA, alto),
            })
        },
    );
    vec![fondo, raya, titulo]
}

#[allow(clippy::too_many_lines)] // De arriba abajo, como el pintor actual.
pub fn diseno(a: &Ajustes, zoom: f32) -> Diseno {
    let o = Obra::nueva(a.tono, a.acento, zoom);
    let ancho = a.ancho();
    let px = |v: f32| ajustado(v, zoom);
    let (arriba, abajo) = hueco(Look::Vantare, Aviso::Ninguno);
    let pistas = |id: &str, izquierda: f32, holgura: f32, estilo: Value| {
        let borde = |aviso: Aviso| px(hueco(Look::Vantare, aviso).0 - holgura);
        let fin = px(abajo + holgura);
        con_aviso(
            caja(
                id,
                con(
                    en_px(
                        px(izquierda - holgura),
                        borde(Aviso::Ninguno),
                        px(izquierda + PISTA + holgura),
                        fin,
                    ),
                    estilo,
                ),
            ),
            |aviso| json!({ "arriba": borde(aviso), "alto": fin - borde(aviso) }),
        )
    };
    let sombras: Vec<(String, f32, f32)> = if a.transparente {
        // `Kit::label_shadow`.
        let suave = alfa("#000000", 0.35);
        vec![
            (suave.clone(), -1.0, 0.0),
            (suave.clone(), 1.0, 0.0),
            (suave.clone(), 0.0, -1.0),
            (suave, 0.0, 2.0),
            (alfa("#000000", 0.9), 0.0, 1.0),
        ]
    } else {
        Vec::new()
    };
    let colores = [o.c("compound_wet"), o.c("flash_loss"), o.c("green")];
    let mut hijos = franja(&o, a);
    for (i, (pedal, color)) in PEDALES.iter().zip(&colores).enumerate() {
        // El borde del panel sale de las tres columnas: dos tercios de punto cada una.
        let columna = 24.0 - 2.0 / 3.0;
        let centro = 11.0 + i as f32 * (columna + a.separacion) + columna / 2.0;
        let x = centro - PISTA / 2.0;
        let fondo = if a.transparente {
            alfa("#000000", 0.5)
        } else {
            o.color("fuel.track")
        };
        hijos.push(pistas(
            &format!("{pedal}_pista"),
            x,
            0.0,
            json!({ "fondo": fondo, "radio": o.px(PISTA / 2.0) }),
        ));
        if a.transparente {
            hijos.push(pistas(
                &format!("{pedal}_aro"),
                x,
                1.0,
                json!({
                    "borde": { "ancho": o.px(1.0), "color": alfa("#ffffff", 0.14) },
                    "radio": o.px(PISTA / 2.0 + 1.0),
                }),
            ));
        }
        hijos.push(barra(
            pedal,
            [px(x), px(arriba), px(x + PISTA), px(abajo)],
            // Más intenso en el extremo que avanza. Si mide menos que el radio, el
            // motor lo recorta como el pintor actual.
            &json!({ "fondo": lineal(0.0, &alfa(color, 0.55), color), "radio": o.px(PISTA / 2.0) }),
        ));
        if i == 1 && a.pico {
            let y = pico_en_reposo(a.aspecto, zoom);
            hijos.push(caja(
                "pico",
                con(
                    en_px(px(x - 3.0), y, px(x + PISTA + 3.0), y + px(2.0).max(1.0)),
                    json!({
                        "fondo": alfa("#ffffff", 0.85), "radio": o.px(1.0),
                        "y": "{pico}", "opacidad": "{pico_opacidad}",
                    }),
                ),
            ));
        }
        hijos.push(porcentaje(
            a,
            zoom,
            pedal,
            (centro, 11.0, 14.0),
            &o.mono(10.0, 14.0),
            &o.c("text"),
            &sombras,
        ));
    }
    let base = o.var("padding_y") + 1.0;
    let cuerpo = o.seccion(
        "cuerpo",
        ALTO - base,
        None,
        &[
            columnas(ancho, zoom, &hijos),
            mensaje(ancho, zoom, &o.cuerpo(MENSAJE, 15.0), &o.c("text")),
        ],
    );
    let mut raiz = vantare::panel(&o, ancho, vec![cuerpo]);
    if a.transparente {
        sin_fondo(&mut raiz);
    }
    vantare::diseno(&o, ("pedales", "pedales/1"), &raiz, json!({}), CONTRATO)
}
