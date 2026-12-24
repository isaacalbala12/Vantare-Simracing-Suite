//! El aspecto Vantare, con la geometría de `native/ui/src/standings/vantare.rs`
//! y las piezas de `crate::comun::vantare`.
use serde_json::{Value, json};

use vantare_domain::widget_settings::look::{Accent, Tone};

use super::modelo::{Ajustes, AnchoPiloto, Columna, FRANJAS, Modo};
use super::{medidas, paginas};
use crate::comun::obra::{Diseno, Obra, caja, con, mapa, texto, visible};
use crate::comun::vantare;

/// `geometry.row_height`.
pub const FILA: f32 = 24.0;
/// Franja de clase con sus huecos: `separator_gap_top`, `separator_height` y
/// `separator_gap_bottom`.
pub const FRANJA: f32 = 30.0;
/// Símbolo y «VANTARE», con el hueco entre ellos.
const MARCA: f32 = 65.5;

fn obra(a: &Ajustes, zoom: f32) -> Obra {
    Obra::nueva(a.tono, a.acento, zoom)
}

/// Ancho máximo del piloto según su `widthPreset` y las demás columnas.
fn ancho_piloto(o: &Obra, a: &Ajustes) -> f32 {
    let minimo = o.g("driver_xs");
    let detallada = !a.tiene(Columna::Dorsal) && !a.tiene(Columna::Sectores);
    let hasta = |total: f32| (total - colocar(o, a, 0.0).1).max(minimo);
    match a.piloto {
        AnchoPiloto::Largo if a.sectores_en_cifras() => hasta(900.0),
        AnchoPiloto::Normal if a.tiene(Columna::Mejor) && detallada => hasta(520.0),
        AnchoPiloto::Normal if detallada && !a.tiene(Columna::Boxes) => 343.0,
        AnchoPiloto::Minimo => minimo,
        AnchoPiloto::Corto => o.g("driver_sm"),
        AnchoPiloto::Normal => o.g("driver_md"),
        AnchoPiloto::Largo => o.g("driver_lg"),
    }
}

/// Columnas colocadas (x, ancho) y ancho total, sin zoom.
fn colocar(o: &Obra, a: &Ajustes, piloto: f32) -> (Vec<(Columna, f32, f32)>, f32) {
    let hueco = o.g("cell_gap");
    let margen = o.var("padding_x");
    let punto = o.g("class_dot") + hueco;
    let mut x = margen + o.g("col_position");
    let colocadas = a
        .columnas
        .iter()
        .map(|&c| {
            let ancho = match c {
                Columna::Ganadas => o.g("col_gained"),
                Columna::Dorsal => punto + o.g("number_min_width"),
                Columna::Piloto if a.tiene(Columna::Dorsal) => piloto,
                Columna::Piloto => piloto + punto,
                Columna::Compuesto => o.g("compound_size"),
                Columna::Boxes
                    if a.tiene(Columna::Mejor)
                        && !a.tiene(Columna::Dorsal)
                        && !a.tiene(Columna::Sectores) =>
                {
                    56.0
                }
                Columna::Boxes => o.g("col_pit"),
                Columna::Vueltas => 34.0,
                Columna::Sectores if a.sectores_en_cifras() => 3.0 * o.g("col_gap") + 2.0 * hueco,
                Columna::Sectores => 3.0 * o.g("sector_width") + 2.0 * o.g("sector_gap"),
                Columna::Ultima | Columna::Mejor => o.g("col_lap"),
                Columna::Intervalo | Columna::Gap => o.g("col_gap"),
            };
            x += hueco;
            let colocada = (c, x, ancho);
            x += ancho;
            colocada
        })
        .collect();
    (colocadas, x + margen)
}

pub fn ancho(a: &Ajustes) -> f32 {
    let o = obra(a, 1.0);
    colocar(&o, a, ancho_piloto(&o, a)).1
}

/// Por debajo de `narrow_width`, cabecera y pie abreviados.
pub fn estrecho(ancho: f32) -> bool {
    ancho < Obra::nueva(Tone::Neo, Accent::Red, 1.0).g("narrow_width")
}

/// Desde `wide_width`, el tiempo que queda va también a la derecha.
pub fn holgado(ancho: f32) -> bool {
    ancho >= Obra::nueva(Tone::Neo, Accent::Red, 1.0).g("wide_width")
}

pub fn ancho_de_cabecera(texto: &str) -> f32 {
    medidas::ancho(texto, 400, 11.0, 0.3)
}

/// Lo que se reparten el título y el contexto, sin contar el hueco entre ellos.
pub fn sitio_de_contexto(a: &Ajustes) -> f32 {
    let o = obra(a, 1.0);
    let marca = if a.marca {
        MARCA + o.n("brand.margin")
    } else {
        0.0
    };
    ancho(a) - 2.0 * o.var("padding_x") - o.g("cell_gap") - marca
}

/// Alto fijo, con sitio para la franja de aviso y el pie (`fixed_height`).
pub fn alto(a: &Ajustes) -> f32 {
    let o = obra(a, 1.0);
    let g = |n: &str| o.g(n);
    let rotulos = if a.con_rotulos() {
        g("column_header_height")
    } else {
        0.0
    };
    let franjas = if a.modo == Modo::Multiclase {
        FRANJAS as f32 * FRANJA
    } else {
        0.0
    };
    let tabla = a.filas as f32 * FILA + rotulos + franjas;
    2.0 + o.var("padding_y")
        + o.var("header_height")
        + o.var("header_gap")
        + tabla.max(g("wait_height") + 5.0 * FILA)
        + (2.0 * g("footer_gap") + 1.0 + g("footer_height"))
        + g("banner_height")
        + g("banner_gap")
}

/// Las columnas de todas las páginas, sin repetir: las que una página no tenga
/// van con ancho cero.
fn todas(paginas: &[&Ajustes]) -> Vec<Columna> {
    let mut todas = Vec::new();
    for c in paginas.iter().flat_map(|a| &a.columnas) {
        if !todas.contains(c) {
            todas.push(*c);
        }
    }
    todas
}

pub fn diseno(paginas: &[&Ajustes], es: bool, zoom: f32) -> Diseno {
    let o = obra(paginas[0], zoom);
    let columnas = todas(paginas);
    let comunes = Comunes {
        columnas: &columnas,
        cifras: paginas.iter().any(|a| a.sectores_en_cifras()),
        barras: paginas
            .iter()
            .any(|a| a.tiene(Columna::Sectores) && !a.sectores_en_cifras()),
        franjas: paginas[0].modo == Modo::Multiclase,
        huecos: if paginas.iter().all(|a| estrecho(ancho(a))) {
            4
        } else {
            5
        },
    };
    let raiz = paginas::fundir(
        paginas
            .iter()
            .map(|a| pagina(&o, a, &comunes, es))
            .collect(),
    );
    vantare::diseno(
        &o,
        ("clasificacion", "clasificacion/1"),
        &raiz,
        colores(&o),
        include_str!("clasificacion.modelo.json"),
    )
}

/// Lo que tiene que ser igual en todas las páginas: decide qué nodos hay.
struct Comunes<'a> {
    columnas: &'a [Columna],
    cifras: bool,
    barras: bool,
    franjas: bool,
    huecos: usize,
}

fn pagina(o: &Obra, a: &Ajustes, c: &Comunes<'_>, es: bool) -> Value {
    let (suyas, ancho) = colocar(o, a, ancho_piloto(o, a));
    let sitio = |columna: Columna| {
        suyas
            .iter()
            .find(|(c, ..)| *c == columna)
            .map(|(_, x, w)| (*x, *w))
    };
    let mut secciones = vec![
        franja_de_aviso(o, ancho),
        cabecera(o, ancho, a.marca),
        espera(o, ancho),
        vantare::esqueleto(o, ancho, c.huecos, None),
    ];
    if c.columnas
        .iter()
        .any(|c| matches!(c, Columna::Ultima | Columna::Vueltas | Columna::Sectores))
    {
        secciones.push(rotulos(o, a, c, &sitio, ancho, es));
    }
    secciones.push(tabla(o, a, c, &sitio, ancho));
    secciones.push(pie(o, ancho));
    vantare::panel(o, ancho, secciones)
}

fn colores(o: &Obra) -> Value {
    let nada = "#00000000".to_owned();
    let tonos = mapa(&[
        ("normal", o.c("value")),
        ("propio", o.c("text")),
        ("congelado", o.c("frozen")),
        ("pole", o.c("purple")),
    ]);
    // Los avisos comunes, más el de la última vuelta.
    json!({
        "aviso_fondo": mapa(&[
            ("ninguno", nada.clone()),
            ("fcy", o.c("fcy_fill")),
            ("amarilla", o.c("yellow_fill")),
            ("boxes", nada.clone()),
            ("final", o.c("final_fill")),
        ]),
        "aviso_texto": mapa(&[
            ("ninguno", nada.clone()),
            ("fcy", o.c("fcy_text")),
            ("amarilla", o.c("yellow_text")),
            ("boxes", nada.clone()),
            ("final", o.c("final_text")),
        ]),
        "aviso_linea": mapa(&[
            ("ninguno", nada.clone()),
            ("fcy", nada.clone()),
            ("amarilla", o.c("yellow_line")),
            ("boxes", nada.clone()),
            ("final", nada.clone()),
        ]),
        "aviso_cuadros": mapa(&[
            ("ninguno", nada.clone()),
            ("fcy", nada.clone()),
            ("amarilla", nada.clone()),
            ("boxes", nada.clone()),
            ("final", o.c("final_text")),
        ]),
        "ganadas": mapa(&[("sube", o.c("gain")), ("baja", o.c("loss")), ("igual", o.c("even"))]),
        "compuesto": mapa(&[
            ("ninguno", nada.clone()),
            ("blando", o.c("compound_soft")),
            ("medio", o.c("compound_medium")),
            ("duro", o.c("compound_hard")),
            ("lluvia", o.c("compound_wet")),
        ]),
        "paradas_fondo": mapa(&[
            ("ninguna", nada.clone()),
            ("boxes", o.c("box_fill")),
            ("paradas", o.c("stops_fill")),
        ]),
        "paradas_texto": mapa(&[
            ("ninguna", nada.clone()),
            ("boxes", o.c("box_text")),
            ("paradas", o.c("stops_text")),
        ]),
        "barra": mapa(&[
            ("ninguna", nada.clone()),
            ("mejor", o.c("purple")),
            ("personal", o.c("green")),
            ("lenta", o.c("yellow")),
            ("pendiente", o.c("sector_pending")),
        ]),
        "cifra": mapa(&[
            ("ninguna", o.c("value")),
            ("mejor", o.c("purple")),
            ("personal", o.c("value")),
            ("lenta", o.c("value")),
            ("pendiente", o.c("value")),
        ]),
        "mejor": mapa(&[
            ("normal", o.c("value")),
            ("mejor", o.c("purple")),
            ("personal", o.c("best_personal")),
        ]),
        "tono": tonos,
    })
}

/// La franja común, con la bandera a cuadros de la última vuelta (`Kit::band`).
fn franja_de_aviso(o: &Obra, ancho: f32) -> Value {
    let mut franja = vantare::franja(o, ancho);
    let margen = o.var("padding_x");
    let arriba = (o.g("banner_height") - 8.0) / 2.0;
    let Some(hijos) = franja
        .pointer_mut("/hijos/0/hijos")
        .and_then(Value::as_array_mut)
    else {
        return franja;
    };
    for hijo in hijos.iter_mut().filter(|h| h["id"] == "banda_titulo") {
        hijo["estados"] = json!([{ "cuando": "aviso=final", "estilo": {
            "izquierda": o.px(margen + 24.0),
            "ancho": o.px(ancho - 2.0 * margen - 24.0),
        }}]);
    }
    for (i, (x, y)) in [(0.0, 0.0), (2.0, 0.0), (1.0, 1.0), (3.0, 1.0)]
        .into_iter()
        .enumerate()
    {
        hijos.push(caja(
            &format!("cuadro_{i}"),
            con(
                o.en(margen + x * 4.0, arriba + y * 4.0, 4.0, 4.0),
                json!({ "fondo": "$color.aviso_cuadros.{aviso}" }),
            ),
        ));
    }
    franja
}

/// La cabecera común, con la vuelta en otro color tras el título y el contexto
/// en lo que quede libre: nunca pisa al título.
fn cabecera(o: &Obra, ancho: f32, marca: bool) -> Value {
    let mut cabecera = vantare::cabecera(o, ancho, marca);
    let margen = o.var("padding_x");
    let Some(hijos) = cabecera["hijos"].as_array_mut() else {
        return cabecera;
    };
    let mut titulo = hijos[0].clone();
    let fuente = titulo["estilo"]["tipo"].clone();
    let color = titulo["estilo"]["color"].clone();
    let alto = titulo["estilo"]["alto"].clone();
    titulo["estilo"] = json!({ "tipo": fuente, "color": color, "encoger": 0 });
    let em = if o.var_si("header_display") {
        o.acento()
    } else {
        o.c("header_em")
    };
    let vuelta = texto(
        "titulo_vuelta",
        "{titulo_vuelta}",
        json!({ "tipo": fuente, "color": em, "encoger": 0 }),
    );
    let contexto = texto(
        "contexto",
        "{contexto}",
        json!({
            "tipo": fuente, "color": color, "alinear_texto": "fin",
            "crecer": 1, "encoger": 1, "min_ancho": 0,
        }),
    );
    let mut derecha = vec![contexto];
    if let Some(marca) = hijos[1]["hijos"].get(1).cloned() {
        derecha.push(marca);
    }
    let mut estilo = o.en(margen, 0.0, ancho - 2.0 * margen, 1.0);
    estilo["alto"] = alto;
    hijos[0] = json!({
        "tipo": "caja", "id": "cabecera_linea",
        "estilo": con(estilo, json!({ "direccion": "fila", "hueco": o.px(o.g("cell_gap")) })),
        "hijos": [
            {
                "tipo": "caja", "id": "cabecera_titulo",
                "estilo": { "direccion": "fila", "encoger": 0 },
                "hijos": [titulo, vuelta],
            },
            {
                "tipo": "caja", "id": "cabecera_resto",
                "estilo": {
                    "direccion": "fila", "alinear": "centro", "crecer": 1, "encoger": 1,
                    "min_ancho": 0, "hueco": o.px(o.n("brand.margin")),
                },
                "hijos": derecha,
            },
        ],
    });
    hijos.remove(1);
    cabecera
}

/// «ESPERANDO AL SIMULADOR» centrado, con su punto (`Kit::wait`).
fn espera(o: &Obra, ancho: f32) -> Value {
    let punto = o.g("pulse");
    let margen = o.var("padding_x");
    let titulo = o.n("fonts.wait_title");
    let linea = |id: &str, campo: &str, y: f32, alto: f32, tipo: Value, color: String| {
        texto(
            id,
            campo,
            con(
                o.en(margen, y, ancho - 2.0 * margen, alto),
                json!({ "tipo": tipo, "color": color, "alinear_texto": "centro" }),
            ),
        )
    };
    let grupo = visible(
        json!({
            "tipo": "caja", "id": "espera_grupo",
            "estilo": o.en(0.0, 0.0, ancho, o.g("wait_height")),
            "hijos": [
                caja("espera_punto", con(
                    o.en((ancho - punto) / 2.0, 10.0, punto, punto),
                    json!({ "radio": o.px(punto / 2.0), "fondo": o.c("pulse") }),
                )),
                linea(
                    "espera_titulo", "{espera_titulo}",
                    22.0 + o.n("fonts.display_baseline"), titulo,
                    o.display(titulo, o.n("fonts.separator_tracking"), titulo), o.c("header_em"),
                ),
                linea(
                    "espera_texto", "{espera_texto}", 40.0, 20.0,
                    o.cuerpo(o.n("fonts.small"), 20.0), o.c("muted"),
                ),
            ],
        }),
        "esperando",
    );
    o.seccion(
        "espera",
        0.0,
        Some(("esperando", o.g("wait_height"))),
        &[grupo],
    )
}

type Sitio<'a> = &'a dyn Fn(Columna) -> Option<(f32, f32)>;

/// Los nombres de las columnas, en el sitio de sus celdas.
fn rotulos(
    o: &Obra,
    a: &Ajustes,
    c: &Comunes<'_>,
    sitio: Sitio<'_>,
    ancho: f32,
    es: bool,
) -> Value {
    let alto = if a.con_rotulos() {
        o.g("column_header_height")
    } else {
        0.0
    };
    let letra = o.fuente(
        "Inter",
        400,
        o.n("fonts.column"),
        o.n("fonts.column_tracking"),
        o.g("column_header_height"),
    );
    // Una caja sin ancho no pinta nada: así se esconde lo que esta página no tiene.
    let rotulo = |id: &str, valor: &str, borde: (f32, f32), derecha: bool| {
        let (x, w) = borde;
        let (x, w) = match (alto > 0.0 && w > 0.0, derecha) {
            (false, _) => (0.0, 0.0),
            // Crece hacia el hueco de la columna de al lado, como hoy.
            (true, true) => (x - 40.0, w + 40.0),
            (true, false) => (x, w + 40.0),
        };
        texto(
            id,
            valor,
            con(
                o.en(x, 0.0, w, o.g("column_header_height")),
                json!({
                    "tipo": letra.clone(), "color": o.c("column"),
                    "alinear_texto": if derecha { "fin" } else { "inicio" },
                }),
            ),
        )
    };
    let margen = o.var("padding_x");
    let mut hijos = vec![rotulo("r_p", "P", (margen, o.g("col_position")), true)];
    let punto = o.g("class_dot") + o.g("cell_gap");
    for &columna in c.columnas {
        let (x, w) = sitio(columna).unwrap_or((0.0, 0.0));
        let (id, valor, derecha) = match columna {
            Columna::Ganadas => ("r_ganadas", "±", false),
            Columna::Dorsal => ("r_dorsal", if es { "DORSAL" } else { "NO." }, false),
            Columna::Piloto => {
                let salto = if a.tiene(Columna::Dorsal) { 0.0 } else { punto };
                hijos.push(rotulo(
                    "r_piloto",
                    "{rotulo_piloto}",
                    (x + salto, w - salto),
                    false,
                ));
                continue;
            }
            Columna::Compuesto => ("r_compuesto", "N", false),
            Columna::Boxes => ("r_boxes", "{rotulo_boxes}", false),
            Columna::Vueltas => ("r_vueltas", if es { "VLT" } else { "LAPS" }, true),
            Columna::Sectores => {
                let (cifras, paso) = (a.sectores_en_cifras(), o.g("col_gap") + o.g("cell_gap"));
                if c.cifras {
                    for (i, valor) in ["S1", "S2", "S3"].into_iter().enumerate() {
                        let w = if cifras { o.g("col_gap") } else { 0.0 };
                        let id = format!("r_s{}", i + 1);
                        hijos.push(rotulo(&id, valor, (x + i as f32 * paso, w), true));
                    }
                }
                if c.barras {
                    let w = if cifras { 0.0 } else { w };
                    hijos.push(rotulo("r_sectores", "SECT.", (x, w), false));
                }
                continue;
            }
            Columna::Ultima => ("r_ultima", if es { "ÚLTIMA" } else { "LAST" }, true),
            Columna::Mejor => ("r_mejor", if es { "MEJOR" } else { "BEST" }, true),
            Columna::Intervalo => ("r_intervalo", "INT.", true),
            Columna::Gap => ("r_gap", "{rotulo_gap}", true),
        };
        hijos.push(rotulo(id, valor, (x, w), derecha));
    }
    let grupo = visible(
        json!({
            "tipo": "caja", "id": "rotulos_grupo",
            "estilo": o.en(0.0, 0.0, ancho, o.g("column_header_height")),
            "hijos": hijos,
        }),
        "!esperando",
    );
    o.seccion("rotulos", alto, Some(("esperando", 0.0)), &[grupo])
}

fn tabla(o: &Obra, a: &Ajustes, c: &Comunes<'_>, sitio: Sitio<'_>, ancho: f32) -> Value {
    let destello = o.n("motion.flash_boost");
    let alto = o.g("row_height");
    let mut celdas = vec![
        vantare::resalte(
            o,
            ancho,
            &[
                ("gana", o.c("flash_gain"), destello),
                ("pierde", o.c("flash_loss"), destello),
                ("lidera", o.c("leader"), destello),
                ("mejor", o.c("purple"), destello),
                ("boxes", o.c("box_fill"), destello),
            ],
        ),
        vantare::cifras(
            o,
            ("posicion", "{fila.posicion}"),
            (
                o.var("padding_x"),
                o.g("col_position"),
                o.n("fonts.display_baseline"),
            ),
            o.display(o.n("fonts.position"), 0.0, alto),
            &o.c("muted"),
        ),
        punto_de_clase(o, sitio),
    ];
    for &columna in c.columnas {
        celda(o, a, c, columna, sitio(columna), &mut celdas);
    }
    if c.franjas {
        separador(o, ancho, &mut celdas);
    }
    let mut filas = vantare::filas(o, ancho, &celdas);
    let mut estados = vec![json!({ "cuando": "fila.sin_vuelta", "estilo": { "opacidad": 0.45 } })];
    if c.franjas {
        estados.push(json!({ "cuando": "fila.separador", "estilo": { "alto": o.px(FRANJA) } }));
    }
    filas["plantilla"]["estados"] = estados.into();
    filas
}

/// Va con el dorsal o, si no hay, con el piloto.
fn punto_de_clase(o: &Obra, sitio: Sitio<'_>) -> Value {
    let mut punto = vantare::punto_de_clase(o);
    let x = sitio(Columna::Dorsal).or_else(|| sitio(Columna::Piloto));
    let x = x.map_or(0.0, |s| s.0);
    // Como el pintor actual, en píxel entero.
    punto["estilo"]["izquierda"] = json!(o.px(x).round());
    punto
}

/// «—» en letra pequeña donde falta un dato que no es una cifra.
fn falta(o: &Obra, id: &str, campo: &str, x: f32, ancho: f32) -> Value {
    let alto = o.g("row_height");
    texto(
        id,
        campo,
        con(
            o.en(x, 0.0, ancho, alto),
            json!({ "tipo": o.cuerpo(o.n("fonts.small"), alto), "color": o.c("even") }),
        ),
    )
}

fn celda(
    o: &Obra,
    a: &Ajustes,
    c: &Comunes<'_>,
    columna: Columna,
    sitio: Option<(f32, f32)>,
    celdas: &mut Vec<Value>,
) {
    let alto = o.g("row_height");
    let hay = sitio.is_some();
    let (x, w) = sitio.unwrap_or((0.0, 0.0));
    let cifras = |id: &str, campo: &str, fuente: Value, color: &str, x: f32, w: f32| {
        // `cifras` crece 8 puntos a la izquierda: sin columna, que no quede nada.
        let w = if hay && w > 0.0 { w } else { -8.0 };
        vantare::cifras(o, (id, campo), (x, w, 0.0), fuente, color)
    };
    let mono = o.mono(o.n("fonts.mono"), alto);
    let pequena = o.mono(o.n("fonts.mono_small"), alto);
    match columna {
        Columna::Ganadas => celdas.push(texto(
            "ganadas",
            "{fila.ganadas}",
            con(
                // Puede crecer hasta la columna siguiente.
                o.en(x, 0.0, if hay { w + 8.0 } else { 0.0 }, alto),
                json!({ "tipo": pequena, "color": "$color.ganadas.{fila.ganadas_tipo}" }),
            ),
        )),
        Columna::Dorsal => celdas.push(dorsal(o, x, w, hay)),
        Columna::Piloto => celdas.push(piloto(o, a, x, w)),
        Columna::Compuesto => compuesto(o, x, w, celdas),
        Columna::Boxes => {
            let mut pildora = vantare::pildora(
                o,
                ("paradas", "{fila.paradas}"),
                (x, w + 6.0),
                (
                    "$color.paradas_texto.{fila.paradas_tipo}",
                    "$color.paradas_fondo.{fila.paradas_tipo}",
                ),
            );
            pildora["estilo"]["encoger"] = json!(0);
            celdas.push(pildora);
            celdas.push(falta(o, "paradas_falta", "{fila.paradas_falta}", x, w));
        }
        Columna::Vueltas => celdas.push(cifras(
            "vueltas",
            "{fila.vueltas}",
            mono,
            &o.c("value"),
            x,
            w,
        )),
        Columna::Sectores => sectores(o, a, c, x, w, celdas),
        Columna::Ultima => {
            celdas.push(cifras("ultima", "{fila.ultima}", mono, &o.c("value"), x, w));
        }
        Columna::Mejor => celdas.push(cifras(
            "mejor",
            "{fila.mejor}",
            mono,
            "$color.mejor.{fila.mejor_tipo}",
            x,
            w,
        )),
        Columna::Intervalo => celdas.push(cifras(
            "intervalo",
            "{fila.intervalo}",
            mono,
            "$color.tono.{fila.intervalo_tono}",
            x,
            w,
        )),
        Columna::Gap => celdas.push(cifras(
            "gap",
            "{fila.gap}",
            mono,
            "$color.tono.{fila.gap_tono}",
            x,
            w,
        )),
    }
}

/// El dorsal común, que crece con los números largos (`Kit::chip_width`).
fn dorsal(o: &Obra, x: f32, w: f32, hay: bool) -> Value {
    let punto = o.g("class_dot") + o.g("cell_gap");
    let minimo = w - punto;
    let mut nodo = vantare::dorsal(o, x + punto, minimo.max(0.0));
    if hay && let Some(estilo) = nodo["estilo"].as_object_mut() {
        estilo.insert("ancho".into(), json!("auto"));
        estilo.insert("min_ancho".into(), json!(o.px(minimo)));
        estilo.insert("max_ancho".into(), json!(o.px(minimo + 30.0)));
        estilo.insert("relleno".into(), json!([0, o.px(o.g("number_padding"))]));
    } else if let Some(estilo) = nodo["estilo"].as_object_mut() {
        estilo.insert("min_ancho".into(), json!(0));
        estilo.insert("max_ancho".into(), json!(0));
        estilo.insert("relleno".into(), json!([0, 0]));
    }
    nodo
}

/// Nombre, coche en lo que sobre y BOX si no hay columna de paradas.
fn piloto(o: &Obra, a: &Ajustes, x: f32, w: f32) -> Value {
    let alto = o.g("row_height");
    let salto = if a.tiene(Columna::Dorsal) {
        0.0
    } else {
        o.g("class_dot") + o.g("cell_gap")
    };
    let nombre = json!({
        "tipo": "caja", "id": "nombre",
        "estilo": { "direccion": "fila", "alinear": "centro", "crecer": 1, "encoger": 1, "min_ancho": 0 },
        "estados": [{ "cuando": "fila.en_boxes", "estilo": { "relleno": [0, o.px(o.g("cell_gap")), 0, 0] } }],
        "hijos": [
            texto("piloto", "{fila.piloto}", json!({
                "tipo": o.cuerpo(o.n("fonts.body"), alto), "color": o.c("text"),
                "encoger": 0, "max_ancho": "100%",
            })),
            texto("detalle", "{fila.detalle}", json!({
                "tipo": o.cuerpo(o.n("fonts.small"), alto), "color": o.c("muted"),
                "encoger": 1, "min_ancho": 0,
            })),
        ],
    });
    let mut boxes = texto(
        "box",
        "{fila.box}",
        json!({
            "alto": o.px(o.g("pill_height")), "encoger": 0, "tipo": o.pildora(),
            "color": o.c("box_text"), "radio": o.px(o.g("chip_radius")), "alinear_texto": "centro",
        }),
    );
    boxes["estados"] = json!([{ "cuando": "fila.en_boxes", "estilo": {
        "fondo": o.c("box_fill"), "relleno": [0, o.px(o.g("pill_padding"))],
    }}]);
    json!({
        "tipo": "caja", "id": "columna_piloto",
        "estilo": con(o.en(x + salto, 0.0, w - salto, alto), json!({ "direccion": "fila", "alinear": "centro" })),
        "hijos": [nombre, boxes],
    })
}

/// El aro del compuesto con su letra; «—» si no se sabe.
fn compuesto(o: &Obra, x: f32, w: f32, celdas: &mut Vec<Value>) {
    let arriba = (o.g("row_height") - w) / 2.0;
    let lado = o.g("compound_size");
    let mut aro = caja(
        "compuesto_aro",
        con(
            o.en(x, arriba, w, w),
            json!({
                "radio": o.px(lado / 2.0),
                "borde": { "ancho": o.px(o.g("compound_border")), "color": "$color.compuesto.{fila.compuesto}" },
            }),
        ),
    );
    if w <= 0.0 {
        aro["estilo"]["arriba"] = json!(0);
    }
    celdas.push(aro);
    let letra = |tamano: f32| o.fuente("Inter", o.n("fonts.bold_weight") as u16, tamano, 0.0, lado);
    let tamano = o.n("fonts.compound");
    let mut nombre = texto(
        "compuesto_letra",
        "{fila.compuesto_letra}",
        con(
            o.en(x, (o.g("row_height") - lado) / 2.0, w, lado),
            json!({ "tipo": letra(tamano), "color": o.c("text"), "alinear_texto": "centro" }),
        ),
    );
    // «LL» (lluvia en español) va un punto más pequeña.
    nombre["estados"] =
        json!([{ "cuando": "fila.compuesto=lluvia", "estilo": { "tipo": letra(tamano - 1.0) } }]);
    celdas.push(nombre);
    celdas.push(falta(o, "compuesto_falta", "{fila.compuesto_falta}", x, w));
}

fn sectores(o: &Obra, a: &Ajustes, c: &Comunes<'_>, x: f32, w: f32, celdas: &mut Vec<Value>) {
    let alto = o.g("row_height");
    let en_cifras = a.sectores_en_cifras() && w > 0.0;
    if c.cifras {
        let paso = o.g("col_gap") + o.g("cell_gap");
        for i in 0..3_u8 {
            let w = if en_cifras { o.g("col_gap") } else { -8.0 };
            let n = i + 1;
            celdas.push(vantare::cifras(
                o,
                (&format!("s{n}"), &format!("{{fila.s{n}}}")),
                (x + f32::from(i) * paso, w, 0.0),
                o.mono(o.n("fonts.mono_small"), alto),
                &format!("$color.cifra.{{fila.m{n}}}"),
            ));
        }
    }
    if c.barras {
        let hay = !en_cifras && w > 0.0;
        let ancho = if hay { o.g("sector_width") } else { 0.0 };
        for i in 0..3_u8 {
            let sitio = x + f32::from(i) * (o.g("sector_width") + o.g("sector_gap"));
            celdas.push(caja(
                &format!("barra{}", i + 1),
                con(
                    o.en(
                        sitio,
                        (alto - o.g("sector_height")) / 2.0,
                        ancho,
                        o.g("sector_height"),
                    ),
                    json!({
                        "radio": o.px(o.g("sector_radius")),
                        "fondo": format!("$color.barra.{{fila.m{}}}", i + 1),
                    }),
                ),
            ));
        }
        let w = if hay { w } else { 0.0 };
        celdas.push(falta(o, "sectores_falta", "{fila.sectores_falta}", x, w));
    }
}

/// La franja de una clase: banda, nombre y «7 coches · mejor 1:49.017».
fn separador(o: &Obra, ancho: f32, celdas: &mut Vec<Value>) {
    let (alto, margen) = (o.g("separator_height"), o.var("padding_x"));
    let arriba = o.g("separator_gap_top");
    let mut banda = caja("sep_banda", o.en(0.0, arriba, ancho, alto));
    banda["estados"] =
        json!([{ "cuando": "fila.separador", "estilo": { "fondo": o.c("separator_band") } }]);
    celdas.push(banda);
    celdas.push(texto(
        "sep_nombre",
        "{fila.sep_nombre}",
        con(
            o.en(
                margen,
                arriba + o.n("fonts.display_baseline"),
                ancho / 2.0 - margen,
                alto,
            ),
            json!({
                "tipo": o.display(o.n("fonts.separator"), o.n("fonts.separator_tracking"), alto),
                "color": "$color.tinta.{fila.sep_clase}",
            }),
        ),
    ));
    celdas.push(texto(
        "sep_detalle",
        "{fila.sep_detalle}",
        con(
            o.en(
                ancho / 2.0 - 40.0,
                arriba,
                ancho / 2.0 + 40.0 - margen,
                alto,
            ),
            json!({
                "tipo": o.mono(o.n("fonts.mono_small"), alto),
                "color": o.c("muted"), "alinear_texto": "fin",
            }),
        ),
    ));
}

fn pie(o: &Obra, ancho: f32) -> Value {
    let (margen, h, y) = (o.var("padding_x"), o.g("footer_height"), vantare::pie_y(o));
    let letra = o.cuerpo(o.n("fonts.header"), h);
    let suelto = |id: &str, campo: &str, encoger: u8| {
        texto(
            id,
            campo,
            json!({ "tipo": letra.clone(), "color": o.c("muted"), "encoger": encoger, "min_ancho": 0 }),
        )
    };
    let linea = |nombre: &str, hueco: f32, hijos: Vec<Value>| {
        let fila = json!({
            "tipo": "caja", "id": "pie_fila",
            "estilo": con(o.en(margen, y, ancho - 2.0 * margen, h), json!({
                "direccion": "fila", "alinear": "centro", "hueco": o.px(hueco),
            })),
            "hijos": hijos,
        });
        vantare::variante_pie(o, ancho, nombre, &[fila])
    };
    let punto = o.g("pulse");
    let hueco = o.g("cell_gap");
    // El de la izquierda cede: el de la derecha se ve entero.
    let relleno = |id: &str| caja(id, json!({ "crecer": 1, "min_ancho": o.px(hueco) }));
    let variantes = vec![
        vantare::variante_pie(
            o,
            ancho,
            "congelado",
            &[vantare::pie_izquierda(
                o,
                ancho,
                ("pie_congelado_texto", "{pie_texto}"),
                margen,
            )],
        ),
        linea(
            "espectador",
            0.0,
            vec![
                caja(
                    "pie_punto",
                    json!({
                        "ancho": o.px(punto), "alto": o.px(punto), "encoger": 0,
                        "radio": o.px(punto / 2.0), "fondo": o.c("pulse"),
                    }),
                ),
                caja(
                    "pie_punto_hueco",
                    json!({ "ancho": o.px(hueco), "encoger": 0 }),
                ),
                suelto("pie_espectador_texto", "{pie_texto}", 1),
                relleno("pie_medio"),
                suelto("pie_espectador_derecha", "{pie_derecha}", 0),
            ],
        ),
        linea(
            "boxes",
            hueco,
            vec![
                texto(
                    "pie_box",
                    "BOX",
                    json!({
                        "alto": o.px(o.g("pill_height")), "encoger": 0,
                        "relleno": [0, o.px(o.g("pill_padding"))],
                        "tipo": o.pildora(), "color": o.c("box_text"), "fondo": o.c("box_fill"),
                        "radio": o.px(o.g("chip_radius")), "alinear_texto": "centro",
                    }),
                ),
                suelto("pie_boxes_texto", "{pie_texto}", 1),
            ],
        ),
        linea(
            "sesion",
            0.0,
            vec![
                suelto("pie_sesion_texto", "{pie_texto}", 0),
                texto(
                    "pie_sesion_tiempo",
                    "{pie_tiempo}",
                    json!({
                        "tipo": o.mono(o.n("fonts.mono_small"), h), "color": o.c("purple"), "encoger": 0,
                    }),
                ),
                suelto("pie_sesion_piloto", "{pie_piloto}", 1),
                relleno("pie_medio"),
                suelto("pie_sesion_derecha", "{pie_derecha}", 0),
            ],
        ),
    ];
    vantare::pie(o, ancho, variantes)
}
