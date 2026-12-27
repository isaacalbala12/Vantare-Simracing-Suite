//! Las piezas del aspecto Vantare que se repiten entre widgets
//! (`native/ui/src/vantare/paint.rs`). Cada una dice qué campos del modelo usa;
//! los nombres son los mismos en todos los widgets.
use serde_json::{Value, json};

use super::obra::{Diseno, Obra, PAUSA, alfa, caja, con, lineal, mapa, texto, visible};

/// El panel entero, de arriba abajo, con su margen final. Mide `ancho`.
pub fn panel(o: &Obra, ancho: f32, secciones: Vec<Value>) -> Value {
    panel_con(o, ancho, secciones, o.var("padding_y") + 1.0)
}

/// Lo mismo con otro margen debajo (0, ninguno).
pub fn panel_con(o: &Obra, ancho: f32, mut secciones: Vec<Value>, margen: f32) -> Value {
    secciones.push(pausa(o, ancho));
    if margen > 0.0 {
        secciones.push(o.seccion("base", margen, None, &[]));
    }
    let borde_acento = o.var("border_accent");
    let borde = if borde_acento > 0.0 {
        alfa(&o.acento(), borde_acento)
    } else {
        o.var_c("border")
    };
    let mut raiz = json!({
        "tipo": "caja",
        "id": "panel",
        "estilo": {
            "ancho": o.px(ancho),
            "direccion": "columna",
            "fondo": lineal(180.0, &o.var_c("top"), &o.var_c("bottom")),
            "borde": { "ancho": o.px(1.0), "color": borde },
            "radio": o.px(o.var("radius")),
        },
        "hijos": secciones,
    });
    if o.var("shadow_alpha") > 0.0 {
        raiz["estilo"]["sombra"] = json!({ "sombra": {
            "color": alfa(&o.c("shadow"), o.var("shadow_alpha")),
            "desenfoque": o.px(o.var("shadow_blur")),
            "x": 0,
            "y": o.px(o.var("shadow_y")),
        }});
    }
    raiz
}

/// El aviso de pausa bajo el panel: `pausa`, `pausa_texto`.
fn pausa(o: &Obra, ancho: f32) -> Value {
    let margen = o.var("padding_x");
    let aviso = texto(
        "pausa_texto",
        "{pausa_texto}",
        con(
            o.en(margen, 0.0, ancho - 2.0 * margen, PAUSA - 4.0),
            json!({ "tipo": o.fuente("Inter", 600, 11.0, 0.02, PAUSA - 4.0), "color": "#ffffff" }),
        ),
    );
    o.seccion("pausa", 0.0, Some(("pausa", PAUSA)), &[aviso])
}

/// Receta y sistema de un widget con este panel. `modelo` es la cabecera de su
/// contrato (`relativo/1`); `colores`, sus mapas propios para `$color.x.{campo}`.
pub fn diseno(
    o: &Obra,
    (nombre, modelo): (&str, &str),
    raiz: &Value,
    colores: Value,
    contrato: &'static str,
) -> Diseno {
    let receta = json!({
        "receta": 1,
        "tipo": "overlay",
        "nombre": nombre,
        "modelo": modelo,
        "visible": "!en_garaje",
        "entrada": { "desde": { "opacidad": 0, "y": -8 }, "transicion": "$mov.aparecer" },
        "salida": { "hacia": { "opacidad": 0, "y": -8 }, "transicion": "$mov.desaparecer" },
        "raiz": raiz,
    });
    Diseno::cerrar(receta, sistema(o, colores), contrato)
}

/// Colores de clase y de aviso, y los movimientos comunes.
fn sistema(o: &Obra, propios: Value) -> Value {
    let nada = "#00000000".to_owned();
    let clases = o.valor("classes").as_array().cloned().unwrap_or_default();
    let clase = |campo: &str| {
        let mut pares: Vec<(&str, String)> = ["hyper", "lmp", "gt", "otra"]
            .into_iter()
            .map(|nombre| {
                let buscado = if nombre == "otra" { "" } else { nombre };
                let color = clases
                    .iter()
                    .find(|c| c["match"] == buscado)
                    .and_then(|c| c[campo].as_str())
                    .unwrap_or("#00000000");
                (nombre, color.to_owned())
            })
            .collect();
        pares.push(("ninguna", nada.clone()));
        mapa(&pares)
    };
    let comunes = json!({
        "clase": clase("dot"),
        "tinte": clase("tint"),
        "tinta": clase("ink"),
        "aviso_fondo": mapa(&[
            ("ninguno", nada.clone()),
            ("fcy", o.c("fcy_fill")),
            ("amarilla", o.c("yellow_fill")),
            ("boxes", o.c("stops_fill")),
        ]),
        "aviso_texto": mapa(&[
            ("ninguno", nada.clone()),
            ("fcy", o.c("fcy_text")),
            ("amarilla", o.c("yellow_text")),
            ("boxes", o.c("text")),
        ]),
        "aviso_linea": mapa(&[
            ("ninguno", nada.clone()),
            ("fcy", nada.clone()),
            ("amarilla", o.c("yellow_line")),
            ("boxes", o.c("line")),
        ]),
    });
    let ms = |n: &str| f64::from(o.n(n));
    json!({
        "sistema": 1,
        "nombre": "vantare",
        "fuentes": ["Inter", "Rajdhani", "Space Mono"],
        "color": con(comunes, propios),
        "medida": {},
        "tipo": {},
        "efecto": {},
        "mov": {
            "aparecer": { "duracion": 260, "curva": [0.16, 1, 0.3, 1] },
            "desaparecer": { "duracion": 200, "curva": [0.4, 0, 1, 1] },
            "desliza": { "duracion": ms("motion.reorder_ms"), "curva": [0.2, 0.65, 0.3, 1] },
            "fila": { "duracion": ms("motion.fade_ms"), "curva": "salida" },
            "resalte": { "duracion": 600, "curva": "entrada-salida" },
            "cambio_sistema": { "duracion": 300, "curva": "entrada-salida" },
        },
    })
}

/// La salida cúbica de las barras de hoy: arranca rápido y frena al llegar.
pub fn frenada(ms: f32) -> Value {
    json!({ "duracion": ms, "curva": [1.0 / 3.0, 1, 2.0 / 3.0, 1] })
}

/// La clase de un coche para `$color.clase.{campo}`.
pub fn clase_de(nombre: &str) -> &'static str {
    let nombre = nombre.to_lowercase();
    ["hyper", "lmp", "gt"]
        .into_iter()
        .find(|c| nombre.contains(c))
        .unwrap_or("otra")
}

/// Franja de aviso (`Kit::band`); sin aviso solo queda el margen superior.
pub fn franja(o: &Obra, ancho: f32) -> Value {
    let alto = o.g("banner_height");
    let margen = o.var("padding_x");
    let radio = o.px((o.var("radius") - 1.0).max(0.0));
    let titulo = o.fuente(
        "Rajdhani",
        600,
        o.n("fonts.banner"),
        o.n("fonts.banner_tracking"),
        alto,
    );
    let color = "$color.aviso_texto.{aviso}";
    let banda = json!({
        "tipo": "caja",
        "id": "banda",
        "visible": "aviso_visible",
        "estilo": con(o.en(0.0, 0.0, ancho, alto), json!({
            "fondo": "$color.aviso_fondo.{aviso}",
            "radio": [radio, radio, 0, 0],
        })),
        "hijos": [
            caja("banda_linea", con(o.en(0.0, alto - 1.0, ancho, 1.0), json!({
                "fondo": "$color.aviso_linea.{aviso}",
            }))),
            texto("banda_titulo", "{aviso_texto}", con(o.en(margen, 1.0, ancho - 2.0 * margen, alto), json!({
                "tipo": titulo, "color": color,
            }))),
            texto("banda_derecha", "{aviso_derecha}", con(o.en(margen, 0.0, ancho - 2.0 * margen, alto), json!({
                "tipo": o.mono(o.n("fonts.mono_small"), alto), "color": color, "alinear_texto": "fin",
            }))),
        ],
    });
    o.seccion(
        "franja",
        o.var("padding_y") + 1.0,
        Some(("aviso_visible", 1.0 + alto + o.g("banner_gap"))),
        &[banda],
    )
}

/// Título a la izquierda (`titulo`); contexto (`contexto`) y marca a la derecha.
pub fn cabecera(o: &Obra, ancho: f32, con_marca: bool) -> Value {
    let alto_total = o.var("header_height");
    let margen = o.var("padding_x");
    let tamano = o.var("header_size");
    let interletra = o.var("header_tracking");
    let display = o.var_si("header_display");
    let raya = o.var("header_rule");
    let h = alto_total - if raya > 0.0 { 6.0 } else { 0.0 };
    let fuente = if display {
        o.display(tamano, interletra, h)
    } else {
        o.fuente("Inter", 400, tamano, interletra, h)
    };
    let color = o.var_c("header_color");
    let interior = ancho - 2.0 * margen;
    let contexto = texto(
        "contexto",
        "{contexto}",
        json!({ "tipo": fuente.clone(), "color": color }),
    );
    let mut derecha = vec![contexto];
    if con_marca {
        derecha.push(marca(o, h, &color));
    }
    let mut hijos = vec![
        texto(
            "titulo",
            "{titulo}",
            con(
                o.en(margen, 0.0, interior, h),
                json!({ "tipo": fuente, "color": color }),
            ),
        ),
        json!({
            "tipo": "caja", "id": "cabecera_derecha",
            "estilo": con(o.en(margen, 0.0, interior, h), json!({
                "direccion": "fila", "justificar": "fin", "alinear": "centro",
                "hueco": o.px(o.n("brand.margin")),
            })),
            "hijos": derecha,
        }),
    ];
    if raya > 0.0 {
        hijos.push(caja(
            "cabecera_raya",
            con(
                o.en(margen, alto_total - 1.0, ancho - 2.0 * margen, 1.0),
                json!({ "fondo": alfa(&o.acento(), raya) }),
            ),
        ));
    }
    o.seccion("cabecera", alto_total + o.var("header_gap"), None, &hijos)
}

/// El símbolo y «VANTARE», como `Kit::brand`, en una cabecera de alto `h`.
pub fn marca(o: &Obra, h: f32, color: &str) -> Value {
    // La marca ocupa lo que mide «VANTARE», como `Kit::brand`.
    let alto = o.n("brand.symbol_height");
    json!({
        "tipo": "caja", "id": "marca_grupo",
        "estilo": {
            "direccion": "fila", "alinear": "inicio", "encoger": 0, "alto": o.px(h),
            "hueco": o.px(o.n("brand.gap")),
        },
        "hijos": [
            {
                "tipo": "trazo", "id": "marca_simbolo",
                // `mark.svg`: M9 51 32 10l23 41H42L32 32 22 51Z.
                "puntos": [[0.0, 1.0], [0.5, 0.0], [1.0, 1.0],
                           [33.0 / 46.0, 1.0], [0.5, 22.0 / 41.0], [13.0 / 46.0, 1.0]],
                "estilo": {
                    "ancho": o.px(alto * 46.0 / 41.0), "alto": o.px(alto), "encoger": 0,
                    // A píxel entero, como sale hoy.
                    "arriba": o.px((h - alto) / 2.0).floor(),
                    "fondo": o.color("brand.symbol"),
                },
            },
            texto("marca", "VANTARE", json!({
                "arriba": o.px(o.n("fonts.display_baseline")),
                "tipo": o.display(o.n("brand.size"), o.n("brand.tracking"), h), "color": color,
            })),
        ],
    })
}

/// El fondo de una fila (`Kit::highlight`) según su campo `resalte`: ninguno,
/// jugador y los `destellos` del widget (nombre, color y fuerza).
pub fn resalte(o: &Obra, ancho: f32, destellos: &[(&str, String, f32)]) -> Value {
    let sangria = o.var("padding_x") - o.g("player_bleed");
    let angulo = if o.var_si("player_vertical") {
        180.0
    } else {
        90.0
    };
    let fondo = |color: &str, fuerza: f32| {
        lineal(
            angulo,
            &alfa(color, o.var("player_from") * fuerza),
            &alfa(color, o.var("player_to") * fuerza),
        )
    };
    let jugador = [("jugador", o.propio(), 1.0)];
    let estados: Vec<Value> = jugador
        .iter()
        .chain(destellos)
        .map(|(nombre, color, fuerza)| {
            json!({
                "cuando": format!("fila.resalte={nombre}"),
                "estilo": { "fondo": fondo(color, *fuerza) },
            })
        })
        .collect();
    json!({
        "tipo": "caja",
        "id": "resalte",
        "estilo": con(o.en(sangria, 0.0, ancho - 2.0 * sangria, o.g("row_height")), json!({
            "radio": o.px(o.var("player_radius")),
            "fondo": fondo(&o.propio(), 0.0),
        })),
        "transiciones": { "fondo": "$mov.resalte" },
        "estados": estados,
    })
}

/// El punto de clase al principio de la fila: `clase`.
pub fn punto_de_clase(o: &Obra) -> Value {
    let (alto, punto) = (o.g("row_height"), o.g("class_dot"));
    // Como el pintor actual, el punto cae en píxel entero.
    let y = (o.px((alto - punto) / 2.0)).round() / o.zoom;
    let radio = if o.var_si("square_dots") {
        1.0
    } else {
        punto / 2.0
    };
    caja(
        "clase",
        con(
            o.en(o.var("padding_x"), y, punto, punto),
            json!({ "radio": o.px(radio), "fondo": "$color.clase.{fila.clase}" }),
        ),
    )
}

/// Cifras alineadas a la derecha: pueden crecer 8 puntos hacia el hueco.
/// `dy` baja la línea (la letra Display va un punto más abajo).
pub fn cifras(
    o: &Obra,
    (id, campo): (&str, &str),
    (x, ancho, dy): (f32, f32, f32),
    fuente: Value,
    color: &str,
) -> Value {
    let mut estilo = con(
        o.en(x - 8.0, dy, ancho + 8.0, o.g("row_height")),
        json!({ "color": color, "alinear_texto": "fin" }),
    );
    estilo["tipo"] = fuente;
    texto(id, campo, estilo)
}

/// El dorsal con el color de su clase: `dorsal`, `clase`.
pub fn dorsal(o: &Obra, x: f32, ancho: f32) -> Value {
    let alto = o.g("number_height");
    texto(
        "dorsal",
        "{fila.dorsal}",
        con(
            o.en(x, (o.g("row_height") - alto) / 2.0, ancho, alto),
            json!({
                "tipo": o.mono(o.n("fonts.mono_small"), alto),
                "color": "$color.tinta.{fila.clase}",
                "fondo": "$color.tinte.{fila.clase}",
                "radio": o.px(o.g("chip_radius")),
                "alinear_texto": "centro",
            }),
        ),
    )
}

/// Una pastilla en la fila que mide lo que su texto, hasta `ancho`.
pub fn pildora(
    o: &Obra,
    (id, campo): (&str, &str),
    (x, ancho): (f32, f32),
    (color, fondo): (&str, &str),
) -> Value {
    let alto = o.g("pill_height");
    texto(
        id,
        campo,
        json!({
            "posicion": "absoluta",
            "izquierda": o.px(x),
            "arriba": o.px((o.g("row_height") - alto) / 2.0),
            "max_ancho": o.px(ancho),
            "alto": o.px(alto),
            "relleno": [0, o.px(o.g("pill_padding"))],
            "tipo": o.pildora(),
            "radio": o.px(o.g("chip_radius")),
            "alinear_texto": "centro",
            "color": color,
            "fondo": fondo,
        }),
    )
}

/// La tabla: una fila por elemento de `filas` (clave `id`), que se desliza al
/// cambiar de sitio. Las celdas leen `fila.<campo>`.
pub fn filas(o: &Obra, ancho: f32, celdas: &[Value]) -> Value {
    json!({
        "tipo": "lista",
        "id": "filas",
        "de": "filas",
        "como": "fila",
        "clave": "id",
        "movimiento": "$mov.desliza",
        "entrada": { "desde": { "opacidad": 0 }, "transicion": "$mov.fila" },
        "salida": { "hacia": { "opacidad": 0 }, "transicion": "$mov.fila" },
        "plantilla": {
            "tipo": "caja",
            "id": "fila",
            "capa": true,
            "estilo": { "ancho": o.px(ancho), "alto": o.px(o.g("row_height")) },
            "hijos": celdas,
        },
    })
}

/// Filas fantasma mientras `esperando` (`Kit::skeleton`); `jugador`, la suya.
pub fn esqueleto(o: &Obra, ancho: f32, huecos: usize, jugador: Option<usize>) -> Value {
    let alto = o.g("row_height");
    let margen = o.var("padding_x");
    let barra = o.g("skeleton_bar");
    let punto = o.g("class_dot");
    let color = o.c("skeleton");
    let sangria = margen - o.g("player_bleed");
    let mut hijos = Vec::new();
    if let Some(yo) = jugador {
        let propio = o.propio();
        hijos.push(caja(
            "esqueleto_yo",
            con(
                o.en(sangria, yo as f32 * alto, ancho - 2.0 * sangria, alto),
                json!({
                    "radio": o.px(o.var("player_radius")),
                    "fondo": lineal(
                        90.0,
                        &alfa(&propio, o.var("player_from") * 0.6),
                        &alfa(&propio, o.var("player_to") * 0.6),
                    ),
                }),
            ),
        ));
    }
    for i in 0..huecos {
        let y = i as f32 * alto;
        let arriba = y + (alto - barra) / 2.0;
        let relleno = |x: f32, y: f32, w: f32, h: f32, radio: f32| {
            con(
                o.en(x, y, w, h),
                json!({ "fondo": color, "radio": o.px(radio) }),
            )
        };
        let mut x = margen;
        hijos.push(caja(
            &format!("e{i}a"),
            relleno(x, arriba, 16.0, barra, 2.0),
        ));
        x += 16.0 + o.g("cell_gap");
        hijos.push(caja(
            &format!("e{i}b"),
            relleno(x, y + (alto - punto) / 2.0, punto, punto, punto / 2.0),
        ));
        x += punto + o.g("cell_gap");
        let nombre = 110.0 + ((i * 37) % 70) as f32;
        hijos.push(caja(
            &format!("e{i}c"),
            relleno(x, arriba, nombre, barra, 2.0),
        ));
        hijos.push(caja(
            &format!("e{i}d"),
            relleno(ancho - margen - 48.0, arriba, 48.0, barra, 2.0),
        ));
    }
    let grupo = visible(
        json!({
            "tipo": "caja",
            "id": "fantasmas_grupo",
            "estilo": o.en(0.0, 0.0, ancho, huecos as f32 * alto),
            "hijos": hijos,
        }),
        "esperando",
    );
    o.seccion(
        "fantasmas",
        0.0,
        Some(("esperando", huecos as f32 * alto)),
        &[grupo],
    )
}

/// El pie (`pie_visible`): raya y una de las `variantes`, según `pie`.
pub fn pie(o: &Obra, ancho: f32, variantes: Vec<Value>) -> Value {
    let (margen, hueco) = (o.var("padding_x"), o.g("footer_gap"));
    let linea = visible(
        caja(
            "pie_linea",
            con(
                o.en(margen, hueco, ancho - 2.0 * margen, 1.0),
                json!({ "fondo": o.c("line") }),
            ),
        ),
        "pie_visible",
    );
    let mut hijos = vec![linea];
    hijos.extend(variantes);
    let alto = pie_y(o) + o.g("footer_height");
    o.seccion("pie", 0.0, Some(("pie_visible", alto)), &hijos)
}

/// Dónde empieza el texto del pie, bajo la raya.
pub fn pie_y(o: &Obra) -> f32 {
    o.g("footer_gap") + 1.0 + o.g("footer_gap")
}

/// Se ve cuando `pie` vale `nombre`.
pub fn variante_pie(o: &Obra, ancho: f32, nombre: &str, hijos: &[Value]) -> Value {
    visible(
        json!({
            "tipo": "caja",
            "id": format!("pie_{nombre}"),
            "estilo": o.en(0.0, 0.0, ancho, pie_y(o) + o.g("footer_height")),
            "hijos": hijos,
        }),
        &format!("pie={nombre}"),
    )
}

/// Texto del pie desde `x` hasta el margen derecho.
pub fn pie_izquierda(o: &Obra, ancho: f32, (id, campo): (&str, &str), x: f32) -> Value {
    let h = o.g("footer_height");
    let sitio = o.en(x, pie_y(o), ancho - o.var("padding_x") - x, h);
    let letra = json!({ "tipo": o.cuerpo(o.n("fonts.header"), h), "color": o.c("muted") });
    texto(id, campo, con(sitio, letra))
}

/// Texto del pie pegado a la derecha.
pub fn pie_derecha(o: &Obra, ancho: f32, (id, campo): (&str, &str)) -> Value {
    let (margen, h) = (o.var("padding_x"), o.g("footer_height"));
    texto(
        id,
        campo,
        con(
            o.en(margen, pie_y(o), ancho - 2.0 * margen, h),
            json!({
                "tipo": o.cuerpo(o.n("fonts.header"), h),
                "color": o.c("muted"),
                "alinear_texto": "fin",
            }),
        ),
    )
}

/// «Esperando…» con su punto: el texto sale de `campo`.
pub fn pie_espera(o: &Obra, ancho: f32, campo: &str) -> Value {
    let (margen, punto) = (o.var("padding_x"), o.g("pulse"));
    let y = pie_y(o) + (o.g("footer_height") - punto) / 2.0;
    let latido = caja(
        "latido",
        con(
            o.en(margen, y, punto, punto),
            json!({ "radio": o.px(punto / 2.0), "fondo": o.c("pulse") }),
        ),
    );
    let aviso = pie_izquierda(
        o,
        ancho,
        ("espera_texto", campo),
        margen + punto + o.g("cell_gap"),
    );
    variante_pie(o, ancho, "espera", &[latido, aviso])
}
