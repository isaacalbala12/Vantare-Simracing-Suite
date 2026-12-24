//! La receta del Relative Vantare generada desde los ajustes del usuario y los
//! tokens de `native/ui/styles/vantare.json`, con la geometría del pintor
//! actual (`native/ui/src/relative/vantare.rs`). Todas las medidas y la letra
//! se multiplican por el zoom: otro tamaño se vuelve a pintar, no se estira.

use serde_json::{Value, json};
use vantare_domain::widget_settings::look::Look;

use super::eficiencia;
use super::modelo::{Ajustes, Columna};
pub use crate::comun::obra::{Diseno, Obra, PAUSA};
use crate::comun::obra::{caja, con, mapa, texto, visible};
use crate::comun::vantare;

/// Medio rango de la tira (`relative::STRIP_S`).
const TIRA_S: f64 = 10.0;

fn obra(a: &Ajustes, zoom: f32) -> Obra {
    Obra::nueva(a.tono, a.acento, zoom)
}

fn ancho_piloto(t: &Obra, a: &Ajustes) -> f32 {
    match a.ancho_piloto.as_str() {
        "sm" | "xs" => t.n("relative.driver_sm"),
        "lg" if a.tiene(Columna::Dorsal) && !a.tiene(Columna::Posicion) => {
            t.n("relative.driver_lg")
                - (t.n("geometry.number_min_width") - t.n("relative.col_position"))
        }
        "lg" => t.n("relative.driver_lg"),
        _ => t.n("relative.driver_md"),
    }
}

/// Columnas colocadas (x, ancho) y ancho total del panel, sin zoom.
fn columnas(t: &Obra, a: &Ajustes) -> (Vec<(Columna, f32, f32)>, f32) {
    let margen = t.var("padding_x");
    let hueco = t.n("geometry.cell_gap");
    let mut x = margen + t.n("geometry.class_dot");
    let colocadas = a
        .columnas
        .iter()
        .map(|&c| {
            let ancho = match c {
                Columna::Posicion => t.n("relative.col_position"),
                Columna::Dorsal => t.n("geometry.number_min_width"),
                Columna::Piloto => ancho_piloto(t, a),
                Columna::Vueltas => t.n("relative.col_laps"),
                Columna::Valoracion => t.n("relative.col_rating"),
                Columna::Seguridad => t.n("relative.col_safety"),
                Columna::Tendencia => t.n("relative.col_trend"),
                Columna::Gap => t.n("relative.col_gap"),
            };
            x += hueco;
            let colocada = (c, x, ancho);
            x += ancho;
            colocada
        })
        .collect();
    (colocadas, x + margen)
}

/// Ancho natural del panel en puntos.
pub fn ancho(a: &Ajustes) -> f32 {
    if a.aspecto == Look::Eficiencia {
        return eficiencia::ANCHO;
    }
    columnas(&obra(a, 1.0), a).1
}

/// Alto máximo (con franja y pie), como `Plan::height`.
pub fn alto(a: &Ajustes) -> f32 {
    if a.aspecto == Look::Eficiencia {
        return eficiencia::alto(a);
    }
    let t = obra(a, 1.0);
    let g = |n: &str| t.g(n);
    let margen = t.var("padding_y");
    2.0 + 2.0 * margen
        + t.var("header_height")
        + t.var("header_gap")
        + a.huecos() as f32 * g("row_height")
        + if a.tira {
            t.n("relative.strip_height") + t.n("relative.strip_gap")
        } else {
            0.0
        }
        + if a.tiene(Columna::Tendencia) {
            2.0 * g("footer_gap") + 1.0 + g("footer_height")
        } else {
            0.0
        }
        + g("banner_height")
        + g("banner_gap")
        - margen
        + 2.0 * g("footer_gap")
        + 1.0
        + g("footer_height")
}

/// `x` de un punto de la tira (esquina de su caja de 12) en puntos naturales.
pub fn x_de_punto(a: &Ajustes, ancho: f32, segundos: f64) -> f32 {
    let margen = obra(a, 1.0).var("padding_x");
    let t = ((segundos + TIRA_S) / (2.0 * TIRA_S)).clamp(0.0, 1.0) as f32;
    margen + t * (ancho - 2.0 * margen) - 6.0
}

/// Diseño del Relative para estos ajustes a `zoom` veces su tamaño natural.
pub fn diseno(a: &Ajustes, zoom: f32) -> Diseno {
    if a.aspecto == Look::Eficiencia {
        return eficiencia::diseno(a, zoom);
    }
    let o = obra(a, zoom);
    let (colocadas, ancho) = columnas(&o, a);
    let mut secciones = vec![
        vantare::franja(&o, ancho),
        vantare::cabecera(&o, ancho, a.marca),
    ];
    if a.tira {
        secciones.push(tira(&o, ancho));
    }
    secciones.push(filas(&o, &colocadas, ancho));
    secciones.push(vantare::esqueleto(
        &o,
        ancho,
        a.huecos(),
        Some(a.contenido.range_ahead),
    ));
    secciones.push(pie(&o, a, ancho));
    let raiz = vantare::panel(&o, ancho, secciones);
    vantare::diseno(
        &o,
        ("relativo", "relativo/1"),
        &raiz,
        colores(&o),
        include_str!("relativo.modelo.json"),
    )
}

/// Los colores que solo usa el Relative.
fn colores(o: &Obra) -> Value {
    let nada = "#00000000".to_owned();
    let r = |n: &str| o.color(&format!("relative.{n}"));
    json!({
        "vueltas_fondo": mapa(&[
            ("ninguna", nada.clone()),
            ("abajo", r("laps_down_fill")),
            ("arriba", r("laps_up_fill")),
        ]),
        "vueltas_texto": mapa(&[
            ("ninguna", nada.clone()),
            ("abajo", r("laps_down_text")),
            ("arriba", r("laps_up_text")),
        ]),
        "rating_fondo": mapa(&[
            ("ninguno", nada.clone()),
            ("platino", r("platinum_fill")),
            ("oro", r("gold_fill")),
            ("plata", r("silver_fill")),
            ("bronce", r("bronze_fill")),
        ]),
        "rating_texto": mapa(&[
            ("ninguno", o.c("even")),
            ("platino", r("platinum_text")),
            ("oro", r("gold_text")),
            ("plata", r("silver_text")),
            ("bronce", r("bronze_text")),
        ]),
        "tendencia": mapa(&[
            ("ninguna", nada.clone()),
            ("buena", o.c("gain")),
            ("mala", o.c("loss")),
        ]),
        "gap": mapa(&[
            ("normal", o.c("value")),
            ("propio", o.c("text")),
            ("congelado", o.c("frozen")),
        ]),
    })
}

fn tira(o: &Obra, ancho: f32) -> Value {
    let r = |n: &str| o.color(&format!("relative.{n}"));
    let margen = o.var("padding_x");
    let letra = o.mono(o.n("relative.strip_label"), 11.0);
    let lado = o.n("relative.strip_me");
    let punto = o.n("relative.strip_dot");
    let punto_base = con(
        o.en((lado - punto) / 2.0, (lado - punto) / 2.0, punto, punto),
        json!({ "radio": o.px(punto / 2.0), "fondo": "$color.clase.{punto.clase}" }),
    );
    let regla = visible(
        json!({
            "tipo": "caja",
            "id": "regla",
            "estilo": o.en(0.0, 0.0, ancho, o.n("relative.strip_height")),
            "hijos": [
                caja("regla_linea", con(o.en(margen, 10.0, ancho - 2.0 * margen, 2.0), json!({ "fondo": r("strip_line") }))),
                caja("regla_marca", con(o.en(ancho / 2.0, 4.0, 1.0, 14.0), json!({ "fondo": r("strip_tick") }))),
                texto("regla_menos", "−10 s", con(o.en(margen, 17.0, 50.0, 11.0), json!({ "tipo": letra, "color": r("strip_text") }))),
                texto("regla_mas", "+10 s", con(o.en(ancho - margen - 50.0, 17.0, 50.0, 11.0), json!({ "tipo": letra, "color": r("strip_text"), "alinear_texto": "fin" }))),
            ],
        }),
        "!esperando",
    );
    let puntos = json!({
        "tipo": "lista",
        "id": "puntos",
        "de": "puntos",
        "como": "punto",
        "clave": "id",
        "estilo": o.en(0.0, 11.0 - lado / 2.0, 0.0, lado),
        "entrada": { "desde": { "opacidad": 0 }, "transicion": "$mov.fila" },
        "salida": { "hacia": { "opacidad": 0 }, "transicion": "$mov.fila" },
        "plantilla": {
            "tipo": "caja",
            "id": "punto_caja",
            "estilo": con(o.en(0.0, 0.0, lado, lado), json!({ "x": "{punto.x}" })),
            "transiciones": { "x": "$mov.desliza" },
            "hijos": [{
                "tipo": "caja",
                "id": "punto",
                "estilo": punto_base,
                "estados": [{ "cuando": "punto.jugador", "estilo": {
                    "izquierda": 0, "arriba": 0, "ancho": o.px(lado), "alto": o.px(lado),
                    "radio": o.px(lado / 2.0), "fondo": o.acento(),
                    "borde": { "ancho": o.px(2.0), "color": "#ffffff" },
                }}],
            }],
        },
    });
    o.seccion(
        "tira",
        o.n("relative.strip_height") + o.n("relative.strip_gap"),
        None,
        &[regla, puntos],
    )
}

fn filas(o: &Obra, colocadas: &[(Columna, f32, f32)], ancho: f32) -> Value {
    let alto = o.g("row_height");
    let pastilla = o.g("pill_height");
    let padding = o.g("pill_padding");
    let muted = o.c("muted");
    let destello = o.n("motion.flash_boost");
    let mut celdas = vec![
        vantare::resalte(
            o,
            ancho,
            &[
                ("trafico", o.c("flash_loss"), o.n("relative.pulse_alpha")),
                ("gana", o.c("flash_gain"), destello),
                ("pierde", o.c("flash_loss"), destello),
                ("boxes", o.c("box_fill"), destello),
            ],
        ),
        vantare::punto_de_clase(o),
    ];
    for &(columna, x, w) in colocadas {
        let cifras = |id: &str, campo: &str, fuente: Value, color: &str, dy: f32| {
            vantare::cifras(o, (id, campo), (x, w, dy), fuente, color)
        };
        match columna {
            Columna::Posicion => celdas.push(cifras(
                "posicion",
                "{fila.posicion}",
                o.display(o.n("relative.position_size"), 0.0, alto),
                &muted,
                o.n("fonts.display_baseline"),
            )),
            Columna::Gap => celdas.push(cifras(
                "gap",
                "{fila.gap}",
                o.mono(o.n("fonts.mono"), alto),
                "$color.gap.{fila.gap_tono}",
                0.0,
            )),
            Columna::Seguridad => celdas.push(cifras(
                "seguridad",
                "{fila.seguridad}",
                o.mono(o.n("fonts.mono"), alto),
                &muted,
                0.0,
            )),
            Columna::Tendencia => celdas.push(cifras(
                "tendencia",
                "{fila.tendencia}",
                o.mono(o.n("fonts.mono"), alto),
                "$color.tendencia.{fila.tendencia_tipo}",
                0.0,
            )),
            Columna::Dorsal => celdas.push(vantare::dorsal(o, x, w)),
            Columna::Vueltas => celdas.push(vantare::pildora(
                o,
                ("vueltas", "{fila.vueltas}"),
                (x, w),
                (
                    "$color.vueltas_texto.{fila.vueltas_tipo}",
                    "$color.vueltas_fondo.{fila.vueltas_tipo}",
                ),
            )),
            Columna::Valoracion => celdas.push(vantare::pildora(
                o,
                ("rating", "{fila.rating_texto}"),
                (x, w + o.g("cell_gap")),
                (
                    "$color.rating_texto.{fila.rating}",
                    "$color.rating_fondo.{fila.rating}",
                ),
            )),
            Columna::Piloto => {
                let nombre = json!({
                    "tipo": "caja",
                    "id": "nombre",
                    "estilo": json!({ "direccion": "fila", "alinear": "centro", "crecer": 1, "min_ancho": 0 }),
                    "estados": [{ "cuando": "fila.boxes", "estilo": { "relleno": [0, o.px(o.g("cell_gap")), 0, 0] } }],
                    "hijos": [
                        texto("piloto", "{fila.piloto}", json!({
                            "tipo": o.cuerpo(o.n("fonts.body"), alto), "color": o.c("text"),
                        })),
                        texto("detalle", "{fila.detalle}", json!({
                            "tipo": o.cuerpo(o.n("fonts.small"), alto), "color": muted, "encoger": 1,
                        })),
                    ],
                });
                let mut box_ = texto(
                    "box",
                    "{fila.box}",
                    json!({
                        "alto": o.px(pastilla), "encoger": 0,
                        "tipo": o.pildora(), "color": o.c("box_text"),
                        "radio": o.px(o.g("chip_radius")), "alinear_texto": "centro",
                    }),
                );
                box_["estados"] = json!([{ "cuando": "fila.boxes", "estilo": {
                    "fondo": o.c("box_fill"), "relleno": [0, o.px(padding)],
                }}]);
                celdas.push(json!({
                    "tipo": "caja", "id": "columna_piloto",
                    "estilo": con(o.en(x, 0.0, w, alto), json!({ "direccion": "fila", "alinear": "centro" })),
                    "hijos": [nombre, box_],
                }));
            }
        }
    }
    vantare::filas(o, ancho, &celdas)
}

fn pie(o: &Obra, a: &Ajustes, ancho: f32) -> Value {
    let margen = o.var("padding_x");
    let h = o.g("footer_height");
    let letra = o.cuerpo(o.n("fonts.header"), h);
    let muted = o.c("muted");
    let y = vantare::pie_y(o);
    let interior = ancho - 2.0 * margen;
    let izquierda =
        |id: &str, campo: &str, x: f32| vantare::pie_izquierda(o, ancho, (id, campo), x);
    let derecha = |id: &str, campo: &str| vantare::pie_derecha(o, ancho, (id, campo));
    let variante_pie =
        |nombre: &str, hijos: Vec<Value>| vantare::variante_pie(o, ancho, nombre, &hijos);
    let es = a.prefs.language == vantare_domain::format::Language::Es;
    let pastilla = o.g("pill_height");
    let leyenda_pildora = |id: &str, contenido: &str, cual: &str| {
        texto(
            id,
            contenido,
            json!({
                "relleno": [0, o.px(o.g("pill_padding"))], "alto": o.px(pastilla), "encoger": 0,
                "tipo": o.pildora(), "radio": o.px(o.g("chip_radius")), "alinear_texto": "centro",
                "fondo": o.color(&format!("relative.laps_{cual}_fill")),
                "color": o.color(&format!("relative.laps_{cual}_text")),
            }),
        )
    };
    let leyenda_texto = |id: &str, contenido: &str| {
        texto(
            id,
            contenido,
            json!({ "tipo": letra, "color": muted, "encoger": 0 }),
        )
    };
    let leyenda = json!({
        "tipo": "caja",
        "id": "leyenda_derecha",
        "estilo": con(o.en(margen, y, interior, h), json!({
            "direccion": "fila", "justificar": "fin", "alinear": "centro", "hueco": o.px(6.0),
        })),
        "hijos": [
            leyenda_pildora("menos", if es { "−V" } else { "−L" }, "down"),
            leyenda_texto("doblado", if es { "doblado" } else { "lapped" }),
            leyenda_pildora("mas", if es { "+V" } else { "+L" }, "up"),
            leyenda_texto("te_dobla", if es { "te dobla" } else { "laps you" }),
        ],
    });
    let variantes = vec![
        vantare::pie_espera(o, ancho, "{pie_sesion}"),
        variante_pie(
            "sesion",
            vec![izquierda("sesion_texto", "{pie_sesion}", margen)],
        ),
        variante_pie(
            "trafico",
            vec![
                json!({
                    "tipo": "caja", "id": "trafico_linea",
                    "estilo": con(o.en(margen, y, interior, h), json!({ "direccion": "fila" })),
                    "hijos": [
                        // La flecha ocupa su propio ancho, como el «▲ » actual.
                        texto("flecha", "▲ ", json!({ "tipo": letra, "color": o.c("loss"), "encoger": 0 })),
                        texto("trafico_texto", "{pie_trafico}", json!({ "tipo": letra, "color": muted })),
                    ],
                }),
                derecha(
                    "trafico_consejo",
                    if es {
                        "deja hueco en la curva"
                    } else {
                        "leave room in the corner"
                    },
                ),
            ],
        ),
        variante_pie(
            "boxes",
            vec![
                izquierda("salida", "{pie_salida}", margen),
                derecha("perdida", "{pie_perdida}"),
            ],
        ),
        variante_pie(
            "leyenda",
            vec![
                izquierda(
                    "leyenda_texto",
                    if es {
                        "▲▼ s/vuelta recortados"
                    } else {
                        "▲▼ s/lap gained"
                    },
                    margen,
                ),
                leyenda,
            ],
        ),
    ];
    vantare::pie(o, ancho, variantes)
}
