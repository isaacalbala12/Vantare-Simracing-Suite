//! El dibujo de `native/ui/src/car_damage_visual/mod.rs`: 200 × 272, con la
//! silueta o las cifras según los ajustes.
use serde_json::{Value, json};
use vantare_domain::widget_settings::look::{Accent, Tone};

use super::modelo::{Ajustes, ZONAS};
use crate::comun::obra::{Diseno, Obra, alfa, caja, con, mapa, texto, visible};
use crate::comun::vantare;

pub const ANCHO: f32 = 200.0;
pub const ALTO: f32 = 272.0;
const CONTRATO: &str = include_str!("danos.modelo.json");
const MARGEN: f32 = 12.0;
/// Color de cada tono (`tone`).
const TONOS: [(&str, &str); 4] = [
    ("grave", "#f25a5a"),
    ("tocado", "#f59e0b"),
    ("bien", "#22c55e"),
    ("sin", "#5a5052"),
];
/// La silueta aprobada, en su cuadro de 120 × 180: 0,88 puntos por unidad desde
/// (47,2, 70).
const SILUETA: (f32, f32, f32) = (47.2, 70.0, 0.88);
const CARROCERIA: &str = "M32 34Q30 14 48 9H72Q90 14 88 34L90 58Q85 90 90 122\
                          L88 148Q86 158 76 158H44Q34 158 32 148L30 122Q35 90 30 58Z";
const JUNTAS: &str = "M60 54V124M30 124H90";
/// La junta de delante se ve hoy medio punto más fina: el programa actual recorta
/// su primera media fila de píxeles. Aquí nace ya así, a cualquier tamaño.
const JUNTA_DELANTERA: &str = "M30 54.2841H90";
const CABINA: &str = "M52 62Q60 50 68 62V92Q60 98 52 92Z";

/// Caja absoluta con los bordes a píxel entero, mitades hacia arriba:
/// `efficiency::rect` del programa actual.
fn cuadro(o: &Obra, [x, y, ancho, alto]: [f32; 4], radio: f32, fondo: &str) -> Value {
    let px = |v: f32| (v * o.zoom + 0.5).floor();
    json!({
        "posicion": "absoluta", "izquierda": px(x), "arriba": px(y),
        "ancho": px(x + ancho) - px(x), "alto": px(y + alto) - px(y),
        "radio": o.px(radio), "fondo": fondo,
    })
}

fn banda(o: &Obra, a: &Ajustes) -> Value {
    let dice = if a.es() {
        "REVISA EL COCHE"
    } else {
        "CHECK YOUR CAR"
    };
    visible(
        json!({
            "tipo": "caja", "id": "banda",
            "estilo": cuadro(o, [1.0, 1.0, 198.0, 22.0], 9.0, "#b52b35"),
            "hijos": [texto("banda_texto", dice, con(
                o.en(MARGEN - 1.0, 1.0 + o.n("fonts.display_baseline"), 180.0, 18.0),
                json!({ "tipo": o.display(12.0, 1.4, 18.0), "color": o.c("text") }),
            ))],
        }),
        "grave",
    )
}

fn cabecera(o: &Obra, a: &Ajustes) -> Vec<Value> {
    let es = a.es();
    let mut nodos = vec![texto(
        "titulo",
        if es { "DAÑOS" } else { "DAMAGE" },
        con(
            o.en(MARGEN, 31.0, 84.0, 18.0),
            json!({ "tipo": o.fuente("Inter", 400, 11.0, 0.3, 18.0), "color": o.c("muted") }),
        ),
    )];
    for (id, dice, x, elegida) in [
        (
            "ficha_coche",
            if es { "Coche" } else { "Car" },
            100.0,
            !a.cifras,
        ),
        (
            "ficha_cifras",
            if es { "Cifras" } else { "Values" },
            144.0,
            a.cifras,
        ),
    ] {
        let fondo = if elegida {
            alfa("#e14a54", 0.38)
        } else {
            alfa("#ffffff", 0.03)
        };
        nodos.push(caja(id, cuadro(o, [x, 28.0, 44.0, 24.0], 4.0, &fondo)));
        if elegida {
            nodos.push(caja(
                "ficha_elegida",
                cuadro(o, [x + 1.0, 29.0, 42.0, 22.0], 3.0, "#51272c"),
            ));
        }
        nodos.push(texto(
            &format!("{id}_texto"),
            dice,
            con(
                o.en(x + 6.0, 32.0, 38.0, 16.0),
                json!({
                    "tipo": o.cuerpo(10.0, 16.0),
                    "color": if elegida { o.c("text") } else { o.c("muted") },
                }),
            ),
        ));
    }
    nodos
}

fn coche(o: &Obra, a: &Ajustes) -> Vec<Value> {
    let (x0, y0, k) = SILUETA;
    let camino = |id: &str, d: &str, estilo: Value| {
        json!({
            "tipo": "camino", "id": id, "vista": [120, 180], "camino": d,
            "estilo": con(o.en(x0, y0, 120.0 * k, 180.0 * k), estilo),
        })
    };
    let borde = |ancho: f32, color: String| json!({ "ancho": o.px(ancho), "color": color });
    let mut carroceria = camino(
        "carroceria",
        CARROCERIA,
        json!({
            "fondo": "$color.zona.{carroceria_tono}",
            "borde": borde(1.2, alfa("#ffffff", 0.28)),
        }),
    );
    carroceria["estados"] =
        json!([{ "cuando": "carroceria_intacta", "estilo": { "fondo": alfa("#3a3335", 0.5) } }]);
    let mut nodos = vec![carroceria];
    for (i, (x, y)) in [(18.0, 24.0), (92.0, 24.0), (18.0, 118.0), (92.0, 118.0)]
        .into_iter()
        .enumerate()
    {
        nodos.push(caja(
            &format!("rueda_{i}"),
            cuadro(o, [x0 + x * k, y0 + y * k, 8.8, 24.64], 3.0, "#5a5052"),
        ));
    }
    nodos.push(camino(
        "juntas",
        JUNTAS,
        json!({ "borde": borde(2.0, "#110f10".into()) }),
    ));
    nodos.push(camino(
        "junta_delantera",
        JUNTA_DELANTERA,
        json!({ "borde": borde(1.5, "#110f10".into()) }),
    ));
    nodos.push(camino(
        "cabina",
        CABINA,
        json!({ "fondo": "#0d0b0c", "borde": borde(1.0, alfa("#ffffff", 0.18)) }),
    ));
    if a.aero {
        nodos.push(caja(
            "aleron",
            cuadro(o, [68.32, 212.56, 63.36, 7.92], 2.0, &alfa("#ffffff", 0.09)),
        ));
    }
    if a.aero && a.porcentaje {
        nodos.push(texto(
            "aero_queda",
            "{aero_queda}",
            con(
                o.en(MARGEN, 62.0, 100.0, 16.0),
                json!({ "tipo": o.mono(10.0, 16.0), "color": "$color.tono.{aero_tono}" }),
            ),
        ));
    }
    nodos
}

fn cifras(o: &Obra, a: &Ajustes) -> Vec<Value> {
    let rotulos = if a.es() {
        ["Aero", "Carrocería", "Suspensión", "Neumáticos"]
    } else {
        ["Aero", "Body", "Suspension", "Tyres"]
    };
    let mut nodos = Vec::new();
    let mut y = 62.0;
    for (i, rotulo) in rotulos.into_iter().enumerate() {
        if i == 0 && !a.aero {
            continue;
        }
        nodos.push(caja(
            &format!("raya_{i}"),
            cuadro(
                o,
                [MARGEN, y + 39.0, 176.0, 1.0],
                0.0,
                &alfa("#ffffff", 0.06),
            ),
        ));
        nodos.push(texto(
            &format!("rotulo_{i}"),
            rotulo,
            con(
                o.en(MARGEN, y, 100.0, 18.0),
                json!({ "tipo": o.fuente("Inter", 400, 11.0, 0.3, 18.0), "color": o.c("muted") }),
            ),
        ));
        if let Some(zona) = ZONAS.get(i) {
            nodos.push(texto(
                zona,
                &format!("{{{zona}}}"),
                con(
                    o.en(88.0, y + 12.0 + o.n("fonts.display_baseline"), 100.0, 24.0),
                    json!({
                        "tipo": o.display(22.0, 0.0, 24.0),
                        "color": format!("$color.tono.{{{zona}_tono}}"),
                        "alinear_texto": "fin",
                    }),
                ),
            ));
        } else {
            for (j, x) in [16.0, 59.0, 102.0, 145.0].into_iter().enumerate() {
                nodos.push(texto(
                    &format!("rueda_{j}"),
                    &format!("{{rueda_{j}}}"),
                    con(
                        o.en(x, y + 18.0, 43.0, 16.0),
                        json!({
                            "tipo": o.mono(10.0, 16.0),
                            "color": format!("$color.tono.{{rueda_{j}_tono}}"),
                        }),
                    ),
                ));
            }
        }
        y += 43.0;
    }
    nodos
}

pub fn diseno(a: &Ajustes, zoom: f32) -> Diseno {
    let o = Obra::nueva(Tone::Neo, Accent::Red, zoom);
    let todo = |id: &str, hijos: Vec<Value>| {
        json!({
            "tipo": "caja", "id": id, "estilo": o.en(0.0, 0.0, ANCHO, ALTO), "hijos": hijos,
        })
    };
    let vista = if a.cifras {
        cifras(&o, a)
    } else {
        coche(&o, a)
    };
    let aviso = json!({
        "tipo": "caja", "id": "aviso_caja", "visible": "con_aviso",
        "estilo": con(o.en(MARGEN, 62.0, 176.0, 176.0), json!({
            "direccion": "columna", "justificar": "centro",
        })),
        "hijos": [{
            "tipo": "lista", "id": "aviso", "de": "aviso", "como": "linea", "clave": "id",
            "plantilla": texto("linea", "{linea.texto}", json!({
                "ancho": o.px(176.0), "alto": o.px(16.0), "encoger": 0,
                "tipo": o.cuerpo(12.0, 16.0), "color": o.c("text"), "alinear_texto": "centro",
            })),
        }],
    });
    let mut hijos = vec![banda(&o, a)];
    hijos.extend(cabecera(&o, a));
    hijos.push(visible(todo("vista", vista), "!con_aviso"));
    hijos.push(aviso);
    hijos.push(caja(
        "raya",
        cuadro(&o, [MARGEN, 244.0, 176.0, 1.0], 0.0, &alfa("#ffffff", 0.08)),
    ));
    hijos.push(texto(
        "estado",
        "{estado}",
        con(
            o.en(MARGEN, 248.0, 176.0, 16.0),
            json!({ "tipo": o.fuente("Inter", 400, 11.0, 0.3, 16.0), "color": o.c("muted") }),
        ),
    ));
    let mut panel = vantare::panel(&o, ANCHO, vec![o.seccion("cuerpo", ALTO, None, &hijos)]);
    // Aquí el dibujo llega hasta abajo: el margen final sobra.
    if let Some(secciones) = panel["hijos"].as_array_mut() {
        secciones.pop();
    }
    let colores = |opacidad: f32| mapa(&TONOS.map(|(tono, color)| (tono, alfa(color, opacidad))));
    let propios = json!({ "tono": colores(1.0), "zona": colores(0.22) });
    vantare::diseno(&o, ("danos", "danos/1"), &panel, propios, CONTRATO)
}
