//! El aspecto Vantare: compacto (230), estándar (300) y ampliado (460), con la
//! geometría de `native/ui/src/fuel_strategy/vantare.rs`.
use serde_json::{Value, json};

use super::modelo::{Ajustes, Tamano};
use crate::comun::obra::{Diseno, Obra, alfa, caja, con, mapa, texto, visible};
use crate::comun::vantare;

/// Altos de barra de `styles/vantare.json` (`fuel.bar` y `fuel.gauge_bar`).
pub const BARRA: f32 = 6.0;
pub const BARRA_MEDIDOR: f32 = 8.0;
/// Alto de la caja de la ventana de parada.
const TRAMO: f32 = 8.0;

fn obra(a: &Ajustes, zoom: f32) -> Obra {
    Obra::nueva(a.widget.style, a.widget.accent, zoom)
}

fn ancho(o: &Obra, a: &Ajustes) -> f32 {
    o.n(match a.tamano() {
        Tamano::Compacto => "fuel.width_compact",
        Tamano::Estandar => "fuel.width_standard",
        Tamano::Ampliado => "fuel.width_expanded",
    })
}

/// Ancho sin los márgenes.
pub fn interior(a: &Ajustes) -> f32 {
    let o = obra(a, 1.0);
    ancho(&o, a) - 2.0 * o.var("padding_x")
}

fn alto_de_pie(o: &Obra) -> f32 {
    vantare::pie_y(o) + o.g("footer_height")
}

/// El marco fijo del widget actual, sin el aviso de pausa.
pub fn tamano(a: &Ajustes) -> (f32, f32) {
    let o = obra(a, 1.0);
    let alto = match a.tamano() {
        Tamano::Compacto => {
            2.0 * o.var("padding_y")
                + o.var("header_height")
                + o.var("header_gap")
                + o.n("fuel.big_height")
                + alto_de_pie(&o)
        }
        Tamano::Estandar => 204.0,
        Tamano::Ampliado => 440.0,
    };
    (ancho(&o, a), alto)
}

/// Con franja, energía y FCY a la vez el estándar mide 224 y ya ocupa el hueco
/// del aviso de pausa: en pausa se quita el pie de la FCY para que quepa.
pub fn hacer_sitio_a_la_pausa(m: &mut Value, a: &Ajustes) {
    if a.tamano() == Tamano::Estandar && m["fcy"] == true && m["pie_visible"] == true {
        m["fcy"] = json!(false);
    }
}

pub fn alto_de_grafica() -> f32 {
    obra_de_medidas().n("fuel.spark_height")
}

pub fn punto_de_grafica() -> f32 {
    obra_de_medidas().n("fuel.spark_dot")
}

/// Para leer medidas que no dependen de los ajustes.
fn obra_de_medidas() -> Obra {
    use vantare_domain::widget_settings::look::{Accent, Tone};
    Obra::nueva(Tone::default(), Accent::default(), 1.0)
}

/// Contorno de un rectángulo de esquinas redondas, `x, y` seguidos.
fn redondeado(x: f32, y: f32, ancho: f32, alto: f32, radio: f32) -> Vec<f32> {
    const PASOS: u8 = 6;
    let r = radio.min(ancho / 2.0).min(alto / 2.0);
    let centros = [
        (x + ancho - r, y + r, -90.0_f32),
        (x + ancho - r, y + alto - r, 0.0),
        (x + r, y + alto - r, 90.0),
        (x + r, y + r, 180.0),
    ];
    centros
        .iter()
        .flat_map(|&(cx, cy, desde)| {
            (0..=PASOS).flat_map(move |paso| {
                let grados = desde + 90.0 * f32::from(paso) / f32::from(PASOS);
                let (seno, coseno) = grados.to_radians().sin_cos();
                [cx + r * coseno, cy + r * seno]
            })
        })
        .collect()
}

/// El relleno de una barra hasta `parte`; vacía no pinta nada.
pub fn barra(ancho: f32, alto: f32, parte: f32) -> Vec<f32> {
    let lleno = (ancho * parte.clamp(0.0, 1.0)).round();
    if lleno <= 0.0 {
        return Vec::new();
    }
    redondeado(0.0, 0.0, lleno, alto, alto / 2.0)
}

/// La caja de la ventana de parada; medio punto adentro, por su borde.
pub fn tramo(ancho: f32, desde: f32, hasta: f32) -> Vec<f32> {
    let largo = ((hasta - desde) * ancho).max(4.0).round().min(ancho);
    let x = (desde * ancho).round().clamp(0.0, ancho - largo);
    redondeado(x + 0.5, 0.5, largo - 1.0, TRAMO - 1.0, 1.5)
}

pub fn diseno(a: &Ajustes, zoom: f32) -> Diseno {
    let o = obra(a, zoom);
    let ancho = ancho(&o, a);
    let f = a.frases();
    let mut secciones = vec![
        borde_bajo(&o, ancho),
        franja(&o, ancho),
        vantare::cabecera(&o, ancho, a.widget.brand_visible == Some(true)),
    ];
    match a.tamano() {
        Tamano::Compacto => secciones.push(grande(&o, ancho)),
        Tamano::Estandar => {
            secciones.push(medidor(
                &o,
                ancho,
                "carga",
                f.di("REPOSTANDO", "REFUELLING"),
            ));
            secciones.push(filas(&o, ancho));
        }
        Tamano::Ampliado => {
            secciones.extend([
                medidor(&o, ancho, "carga", f.di("REPOSTANDO", "REFUELLING")),
                medidor(
                    &o,
                    ancho,
                    "energia",
                    f.di("ENERGÍA VIRTUAL", "VIRTUAL ENERGY"),
                ),
                medidor(&o, ancho, "litros", f.di("COMBUSTIBLE", "FUEL")),
                filas(&o, ancho),
                casillas(
                    &o,
                    ancho,
                    [
                        ("vuelta", f.di("POR VUELTA", "PER LAP")),
                        ("restan", f.di("RESTAN", "LAPS LEFT")),
                        ("parar", f.di("PARAR EN", "PIT ON")),
                        ("poner", f.di("AÑADIR", "ADD")),
                    ],
                ),
                consumo(
                    &o,
                    ancho,
                    f.di("CONSUMO · ÚLTIMAS 10 VUELTAS", "CONSUMPTION · LAST 10 LAPS"),
                ),
                ventana(&o, ancho, f.di("VENTANA DE PARADA", "PIT WINDOW")),
            ]);
        }
    }
    secciones.push(pie(&o, ancho));
    secciones.push(pie_de_fcy(&o, ancho));
    // Después de lo demás: va encima de la franja común.
    secciones.push(bandera(&o, ancho));
    let mut raiz = vantare::panel(&o, ancho, secciones);
    // Aquí el borde de 1 punto va dentro del margen, no fuera como en el Relative.
    if let Some(base) = raiz["hijos"].as_array_mut().and_then(|h| h.last_mut()) {
        base["estilo"]["alto"] = json!(o.px(o.var("padding_y")));
    }
    vantare::diseno(
        &o,
        ("combustible", "combustible/1"),
        &raiz,
        colores(&o),
        include_str!("combustible.modelo.json"),
    )
}

fn colores(o: &Obra) -> Value {
    let nada = "#00000000".to_owned();
    let avisos = |campo: &str, boxes: String, linea: bool| {
        let c = |n: &str| o.c(&format!("{n}_{campo}"));
        let si = |color: String| if linea { nada.clone() } else { color };
        mapa(&[
            ("ninguno", nada.clone()),
            ("fcy", si(c("fcy"))),
            ("amarilla", c("yellow")),
            ("boxes", boxes),
            ("baja", si(o.color(&format!("fuel.low_{campo}")))),
            ("final", si(c("final"))),
        ])
    };
    json!({
        "aviso_fondo": avisos("fill", o.c("stops_fill"), false),
        "aviso_texto": avisos("text", o.c("text"), false),
        "aviso_linea": avisos("line", o.c("line"), true),
        "tono": mapa(&[
            ("normal", o.c("value")),
            ("vivo", o.c("text")),
            ("rojo", o.c("loss")),
            ("ambar", o.c("yellow_text")),
            ("verde", o.c("gain")),
            ("acento", o.acento()),
        ]),
        "relleno": mapa(&[
            ("acento", o.acento()),
            ("litros", o.color("fuel.fuel_bar")),
            ("carga", o.color("fuel.refuel")),
            ("rojo", o.color("fuel.low_border")),
        ]),
    })
}

/// Grupo de alto fijo que se pliega entero sin `cuando`.
fn plegable(o: &Obra, ancho: f32, (id, cuando): (&str, &str), alto: f32, hijos: &[Value]) -> Value {
    let grupo = json!({
        "tipo": "caja", "id": format!("{id}_grupo"),
        "estilo": o.en(0.0, 0.0, ancho, alto),
        "hijos": hijos,
    });
    o.seccion(id, 0.0, Some((cuando, alto)), &[visible(grupo, cuando)])
}

/// Rojo alrededor del panel con combustible bajo; `late` lo hace latir.
fn borde_bajo(o: &Obra, ancho: f32) -> Value {
    let mut borde = caja(
        "borde_bajo",
        json!({
            "posicion": "absoluta", "izquierda": 0, "arriba": 0,
            "ancho": o.px(ancho), "alto": "100%",
            "radio": o.px(o.var("radius")),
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

/// La franja común, sin el punto de borde que le suma el Relative.
fn franja(o: &Obra, ancho: f32) -> Value {
    let mut franja = vantare::franja(o, ancho);
    franja["estilo"]["alto"] = json!(o.px(o.var("padding_y")));
    franja["estados"][0]["estilo"]["alto"] = json!(o.px(o.g("banner_height") + o.g("banner_gap")));
    franja
}

/// Última vuelta: bandera a cuadros y título, encima de la franja común.
fn bandera(o: &Obra, ancho: f32) -> Value {
    let alto = o.g("banner_height");
    let margen = o.var("padding_x");
    let color = o.c("final_text");
    let mut hijos: Vec<Value> = [(0.0, 0.0), (2.0, 0.0), (1.0, 1.0), (3.0, 1.0)]
        .iter()
        .enumerate()
        .map(|(i, (x, y))| {
            caja(
                &format!("cuadro{i}"),
                con(
                    o.en(margen + x * 4.0, (alto - 8.0) / 2.0 + y * 4.0, 4.0, 4.0),
                    json!({ "fondo": color }),
                ),
            )
        })
        .collect();
    let x = margen + 24.0;
    hijos.push(texto(
        "final_titulo",
        "{final_texto}",
        con(
            o.en(x, o.n("fonts.display_baseline"), ancho - margen - x, alto),
            json!({
                "tipo": o.display(o.n("fonts.banner"), o.n("fonts.banner_tracking"), alto),
                "color": color,
            }),
        ),
    ));
    visible(
        json!({
            "tipo": "caja", "id": "bandera",
            "estilo": o.en(0.0, 0.0, ancho, alto),
            "hijos": hijos,
        }),
        "aviso=final",
    )
}

/// La pista de una barra y su relleno (`<id>_puntos`, `<id>_relleno`).
fn barra_en(o: &Obra, id: &str, (x, y): (f32, f32), (ancho, alto): (f32, f32)) -> Value {
    visible(
        json!({
            "tipo": "caja", "id": format!("{id}_barra"),
            "estilo": con(o.en(x, y, ancho, alto), json!({
                "fondo": o.color("fuel.track"), "radio": o.px(alto / 2.0),
            })),
            "hijos": [{
                "tipo": "linea", "id": format!("{id}_lleno"), "de": format!("{id}_puntos"),
                "vista": [ancho, alto], "cerrada": true,
                "estilo": con(o.en(0.0, 0.0, ancho, alto), json!({
                    "fondo": format!("$color.relleno.{{{id}_relleno}}"),
                })),
            }],
        }),
        &format!("{id}_barra"),
    )
}

/// Compacto: vueltas grandes, parada a la derecha y barra del depósito.
fn grande(o: &Obra, ancho: f32) -> Value {
    let margen = o.var("padding_x");
    let interior = ancho - 2.0 * margen;
    let (alto, menor) = (o.n("fuel.big"), o.n("fuel.big_secondary"));
    let base = o.n("fonts.display_baseline");
    let rotulo = |id: &str, campo: &str, alinear: &str| {
        texto(
            id,
            campo,
            con(
                o.en(margen, alto + 2.0, interior, 16.0),
                json!({
                    "tipo": o.cuerpo(o.n("fonts.small"), 16.0),
                    "color": o.c("muted"), "alinear_texto": alinear,
                }),
            ),
        )
    };
    let seccion = o.n("fuel.big_height");
    o.seccion(
        "grande",
        seccion,
        None,
        &[
            texto(
                "grande_izquierda",
                "{grande_izquierda}",
                con(
                    o.en(margen, base, interior, alto),
                    json!({ "tipo": o.display(alto, 0.5, alto), "color": o.c("text") }),
                ),
            ),
            texto(
                "grande_derecha",
                "{grande_derecha}",
                con(
                    o.en(margen, alto - menor + base, interior, menor),
                    json!({
                        "tipo": o.display(menor, 0.5, menor),
                        "color": "$color.tono.{grande_tono}", "alinear_texto": "fin",
                    }),
                ),
            ),
            rotulo("grande_ri", "{grande_izquierda_rotulo}", "inicio"),
            rotulo("grande_rd", "{grande_derecha_rotulo}", "fin"),
            barra_en(
                o,
                "grande",
                (margen, seccion - BARRA - 4.0),
                (interior, BARRA),
            ),
        ],
    )
}

/// Título, «LIMITA», valor, sufijo y barra; se pliega sin `<id>_hay`.
fn medidor(o: &Obra, ancho: f32, id: &str, titulo: &str) -> Value {
    let margen = o.var("padding_x");
    let interior = ancho - 2.0 * margen;
    let seccion = o.n("fuel.gauge_height");
    let h = o.n("fuel.gauge_value");
    let muted = o.c("muted");
    // Baja lo de dentro `dy` puntos.
    let bajado = |sobre: &str, dy: f32, derecha: f32, hijo: Value| {
        json!({
            "tipo": "caja", "id": sobre,
            "estilo": { "relleno": [o.px(dy), o.px(derecha), 0, 0], "encoger": 0 },
            "hijos": [hijo],
        })
    };
    let mut limita = texto(
        "limita",
        &format!("{{{id}_limita_texto}}"),
        json!({
            "tipo": o.pildora(), "color": o.acento(), "alto": o.px(o.g("pill_height")),
            "radio": o.px(o.g("chip_radius")), "encoger": 0,
        }),
    );
    limita["estados"] = json!([{ "cuando": format!("{id}_limita"), "estilo": {
        "fondo": alfa(&o.acento(), 0.2), "relleno": [0, o.px(o.g("pill_padding"))],
    }}]);
    let mut valor = texto(
        "valor",
        &format!("{{{id}_valor}}"),
        json!({ "tipo": o.display(h, 0.5, h), "color": o.c("text"), "encoger": 0 }),
    );
    valor["estados"] = json!([{ "cuando": format!("{id}_chico"), "estilo": {
        "tipo": o.display(o.n("fuel.gauge_value_small"), 0.5, h),
    }}]);
    let sufijo = texto(
        "sufijo",
        &format!("{{{id}_sufijo}}"),
        json!({ "tipo": o.cuerpo(o.n("fuel.gauge_suffix"), h), "color": muted, "encoger": 0 }),
    );
    let pildora_y = (h - o.g("pill_height")) / 2.0;
    plegable(
        o,
        ancho,
        (id, &format!("{id}_hay")),
        seccion,
        &[
            texto(
                "titulo_medidor",
                titulo,
                con(
                    o.en(margen, 0.0, interior, h),
                    json!({
                        "tipo": o.fuente("Inter", 400, o.n("fuel.gauge_title"), 0.3, h),
                        "color": muted,
                    }),
                ),
            ),
            json!({
                "tipo": "caja", "id": "cifras",
                "estilo": con(o.en(margen, 0.0, interior, h + 2.0), json!({
                    "direccion": "fila", "justificar": "fin", "alinear": "inicio",
                })),
                "hijos": [
                    bajado("limita_caja", pildora_y, 8.0, limita),
                    bajado("valor_caja", o.n("fonts.display_baseline"), 0.0, valor),
                    bajado("sufijo_caja", 2.0, 0.0, sufijo),
                ],
            }),
            barra_en(
                o,
                id,
                (margen, seccion - BARRA_MEDIDOR - 8.0),
                (interior, BARRA_MEDIDOR),
            ),
        ],
    )
}

/// Rótulo y valor; la del plan va resaltada como la fila propia.
fn filas(o: &Obra, ancho: f32) -> Value {
    let margen = o.var("padding_x");
    let interior = ancho - 2.0 * margen;
    let alto = o.g("row_height");
    vantare::filas(
        o,
        ancho,
        &[
            vantare::resalte(o, ancho, &[]),
            texto(
                "rotulo",
                "{fila.rotulo}",
                con(
                    o.en(margen, 0.0, interior, alto),
                    json!({ "tipo": o.cuerpo(o.n("fuel.row_label"), alto), "color": o.c("text") }),
                ),
            ),
            vantare::cifras(
                o,
                ("valor", "{fila.valor}"),
                (margen, interior, 0.0),
                o.mono(o.n("fonts.mono"), alto),
                "$color.tono.{fila.tono}",
            ),
        ],
    )
}

fn casillas(o: &Obra, ancho: f32, cuatro: [(&str, &str); 4]) -> Value {
    let margen = o.var("padding_x");
    let interior = ancho - 2.0 * margen;
    let f = |n: &str| o.n(&format!("fuel.{n}"));
    let (alto, arriba) = (f("tile_height"), f("tile_margin"));
    let radio = o.px(f("tile_radius"));
    let celda = (interior - 3.0) / 4.0;
    // En píxel entero, como las coloca el pintor actual.
    let entero = |v: f32| o.px(v).round() / o.zoom;
    let mut hijos = vec![caja(
        "casillas_fondo",
        con(
            o.en(margen, arriba, interior, alto),
            json!({ "fondo": o.color("fuel.tile_line"), "radio": radio }),
        ),
    )];
    for (i, (id, rotulo)) in (0_u8..).zip(cuatro) {
        let x = margen + f32::from(i) * (celda + 1.0);
        let (desde, hasta) = (entero(x), entero(x + celda));
        let extremo = i == 0 || i == 3;
        hijos.push(caja(
            &format!("casilla_{id}_fondo"),
            con(
                o.en(desde, arriba, hasta - desde, alto),
                json!({
                    "fondo": o.color("fuel.tile_fill"),
                    "radio": if extremo { radio } else { 0.0 },
                }),
            ),
        ));
        hijos.push(texto(
            &format!("casilla_{id}_rotulo"),
            rotulo,
            con(
                o.en(x + 8.0, arriba + 6.0, celda - 8.0, 14.0),
                json!({
                    "tipo": o.fuente("Inter", 400, f("tile_label"), 0.3, 14.0),
                    "color": o.c("muted"),
                }),
            ),
        ));
        let letra = f("tile_value");
        hijos.push(texto(
            &format!("casilla_{id}_valor"),
            &format!("{{casilla_{id}}}"),
            con(
                o.en(
                    x + 8.0,
                    arriba + 20.0 + o.n("fonts.display_baseline"),
                    celda - 12.0,
                    letra,
                ),
                json!({
                    "tipo": o.display(letra, 0.3, letra),
                    "color": format!("$color.tono.{{casilla_{id}_tono}}"),
                }),
            ),
        ));
    }
    plegable(
        o,
        ancho,
        ("casillas", "casillas"),
        alto + 2.0 * arriba,
        &hijos,
    )
}

/// Un subtítulo con su dato a la derecha.
fn subtitulo(o: &Obra, ancho: f32, rotulo: &str, campo: &str) -> [Value; 2] {
    let margen = o.var("padding_x");
    let h = o.n("fuel.sub_height") - 6.0;
    let linea = |id: &str, contenido: &str, color: String, alinear: &str| {
        texto(
            id,
            contenido,
            con(
                o.en(margen, 6.0, ancho - 2.0 * margen, h),
                json!({
                    "tipo": o.fuente("Inter", 400, o.var("header_size"), o.var("header_tracking"), h),
                    "color": color, "alinear_texto": alinear,
                }),
            ),
        )
    };
    [
        linea("subtitulo", rotulo, o.var_c("header_color"), "inicio"),
        linea("subtitulo_dato", campo, o.c("header_em"), "fin"),
    ]
}

/// Las vueltas medidas en una línea, su media y un punto en la última.
fn consumo(o: &Obra, ancho: f32, rotulo: &str) -> Value {
    let margen = o.var("padding_x");
    let interior = ancho - 2.0 * margen;
    let arriba = o.n("fuel.sub_height");
    let alto = o.n("fuel.spark_height");
    let punto = 2.0 * o.n("fuel.spark_dot");
    let mut hijos = subtitulo(o, ancho, rotulo, "{consumo_media}").to_vec();
    hijos.extend([
        caja(
            "media",
            con(
                o.en(margen, arriba, interior, 1.0),
                json!({ "fondo": o.color("fuel.average_line"), "y": "{consumo_media_y}" }),
            ),
        ),
        json!({
            "tipo": "linea", "id": "grafica", "de": "consumo_puntos",
            "capa": true, "vista": [interior, alto],
            "estilo": con(o.en(margen, arriba, interior, alto), json!({
                "borde": { "ancho": o.px(o.n("fuel.spark_stroke")), "color": o.acento() },
            })),
        }),
        caja(
            "ultimo",
            con(
                o.en(margen, arriba, punto, punto),
                json!({
                    "fondo": o.color("fuel.now"), "radio": o.px(punto / 2.0),
                    "x": "{consumo_ultimo_x}", "y": "{consumo_ultimo_y}",
                }),
            ),
        ),
    ]);
    plegable(o, ancho, ("consumo", "consumo"), arriba + alto, &hijos)
}

fn ventana(o: &Obra, ancho: f32, rotulo: &str) -> Value {
    let margen = o.var("padding_x");
    let interior = ancho - 2.0 * margen;
    let arriba = o.n("fuel.sub_height");
    let alto = o.n("fuel.window_height");
    let pie = o.n("fuel.window_labels");
    let mut hijos = subtitulo(o, ancho, rotulo, "{ventana_texto}").to_vec();
    let mut ahora = caja(
        "ventana_ahora",
        con(
            o.en(margen, arriba + 1.0, 2.0, 16.0),
            json!({ "fondo": o.color("fuel.now"), "radio": o.px(1.0), "x": "{ventana_ahora}" }),
        ),
    );
    ahora["transiciones"] = json!({ "x": "$mov.desliza" });
    hijos.extend([
        caja(
            "ventana_pista",
            con(
                o.en(margen, arriba + 7.0, interior, 4.0),
                json!({ "fondo": o.color("fuel.track"), "radio": o.px(2.0) }),
            ),
        ),
        json!({
            "tipo": "linea", "id": "ventana_tramo", "de": "ventana_puntos",
            "vista": [interior, TRAMO], "cerrada": true,
            "estilo": con(o.en(margen, arriba + 5.0, interior, TRAMO), json!({
                "fondo": alfa(&o.acento(), o.n("fuel.window_fill")),
                "borde": { "ancho": o.px(1.0), "color": o.acento() },
            })),
        }),
        ahora,
    ]);
    for (id, alinear) in [
        ("primera", "inicio"),
        ("actual", "centro"),
        ("ultima", "fin"),
    ] {
        hijos.push(texto(
            &format!("ventana_{id}"),
            &format!("{{ventana_{id}}}"),
            con(
                o.en(margen, arriba + alto, interior, pie),
                json!({
                    "tipo": o.mono(10.0, pie), "color": o.c("column"), "alinear_texto": alinear,
                }),
            ),
        ));
    }
    plegable(
        o,
        ancho,
        ("ventana", "ventana"),
        arriba + alto + pie,
        &hijos,
    )
}

fn pie(o: &Obra, ancho: f32) -> Value {
    let margen = o.var("padding_x");
    let h = o.g("pill_height");
    let limita = texto(
        "pie_limita",
        "{pie_limita}",
        json!({
            "posicion": "absoluta", "derecha": o.px(margen),
            "arriba": o.px(vantare::pie_y(o) + (o.g("footer_height") - h) / 2.0),
            "alto": o.px(h), "relleno": [0, o.px(o.g("pill_padding"))],
            "tipo": o.pildora(), "radio": o.px(o.g("chip_radius")), "alinear_texto": "centro",
            "color": o.c("stops_text"), "fondo": o.c("stops_fill"),
        }),
    );
    // Aquí el texto de la espera va a 8 puntos del suyo, no a los 10 de las tablas.
    let mut espera = vantare::pie_espera(o, ancho, "{pie_texto}");
    let x = margen + o.g("pulse") + 8.0;
    espera["hijos"][1]["estilo"]["izquierda"] = json!(o.px(x));
    espera["hijos"][1]["estilo"]["ancho"] = json!(o.px(ancho - margen - x));
    vantare::pie(
        o,
        ancho,
        vec![
            espera,
            vantare::variante_pie(
                o,
                ancho,
                "textos",
                &[
                    vantare::pie_izquierda(o, ancho, ("pie_i", "{pie_texto}"), margen),
                    vantare::pie_derecha(o, ancho, ("pie_d", "{pie_derecha}")),
                ],
            ),
            vantare::variante_pie(
                o,
                ancho,
                "limita",
                &[
                    vantare::pie_izquierda(o, ancho, ("pie_otro", "{pie_texto}"), margen),
                    limita,
                ],
            ),
        ],
    )
}

/// Segundo pie, bajo el primero: lo que ahorra la FCY.
fn pie_de_fcy(o: &Obra, ancho: f32) -> Value {
    let margen = o.var("padding_x");
    plegable(
        o,
        ancho,
        ("fcy", "fcy"),
        alto_de_pie(o),
        &[
            caja(
                "fcy_linea",
                con(
                    o.en(margen, o.g("footer_gap"), ancho - 2.0 * margen, 1.0),
                    json!({ "fondo": o.c("line") }),
                ),
            ),
            vantare::pie_izquierda(o, ancho, ("fcy_i", "{fcy_texto}"), margen),
            vantare::pie_derecha(o, ancho, ("fcy_d", "{fcy_derecha}")),
        ],
    )
}
