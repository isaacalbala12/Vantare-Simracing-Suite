//! La maqueta elegida: la foto del coche con su marco de ocho tramos y, al
//! abrirse, la tabla. 104 puntos cerrado y 324 abierto, hacia un lado.
use serde_json::{Value, json};
use vantare_domain::widget_settings::look::{Accent, Tone};

use super::foto::{self, Foto};
use super::modelo::Ajustes;
use crate::comun::obra::{Diseno, Obra, caja, con, lineal, mapa, texto, visible};
use crate::comun::vantare;

/// El panel del coche, que no se mueve.
pub const COCHE: f32 = 104.0;
/// Lo que ocupa el desplegable a su lado.
pub const COLGANTE: f32 = 220.0;
pub const ANCHO: f32 = COCHE + COLGANTE;
/// Sin nada debajo del coche, y con los segundos o el desplegable.
pub const BAJO: f32 = 164.0;
pub const ALTO: f32 = 186.0;
pub const CAJA_DEL_HUB: (f32, f32) = (200.0, 272.0);
/// El hueco de la foto dentro del panel del coche: x, y, ancho, alto.
const HUECO: [f32; 4] = [24.0, 15.0, 56.0, 134.0];
const CONTRATO: &str = include_str!("danos.modelo.json");

const GRIS: &str = "#ffffff2e";
const AMBAR: &str = "#f59e0b";
const ROJO: &str = "#ff3b30";
const VERDE: &str = "#22c55e";

/// Los ocho tramos del marco, en el orden de las zonas: desde el morro por la
/// izquierda.
const TRAMOS: [&str; 8] = [
    "M40 9H64",
    "M9 49V22A13 13 0 0 1 22 9H32",
    "M9 57V107",
    "M9 115V142A13 13 0 0 0 22 155H32",
    "M40 155H64",
    "M72 155H82A13 13 0 0 0 95 142V115",
    "M95 57V107",
    "M72 9H82A13 13 0 0 1 95 22V49",
];

/// La silueta de antes, para cuando no hay foto, en su cuadro de 120 × 180.
const CARROCERIA: &str = "M32 34Q30 14 48 9H72Q90 14 88 34L90 58Q85 90 90 122\
                          L88 148Q86 158 76 158H44Q34 158 32 148L30 122Q35 90 30 58Z";
const CABINA: &str = "M52 62Q60 50 68 62V92Q60 98 52 92Z";

/// El fondo de un panel Vantare.
fn panel(o: &Obra, id: &str, [x, y, ancho, alto]: [f32; 4]) -> Value {
    let mut estilo = o.en(x, y, ancho, alto);
    estilo["fondo"] = lineal(180.0, &o.var_c("top"), &o.var_c("bottom"));
    estilo["borde"] = json!({ "ancho": o.px(1.0), "color": o.var_c("border") });
    estilo["radio"] = json!(o.px(o.var("radius")));
    caja(id, estilo)
}

/// Aparece y se va en 200 ms, desde el lado del coche.
fn desliza(o: &Obra, mut nodo: Value, x: f32) -> Value {
    nodo["entrada"] =
        json!({ "desde": { "opacidad": 0, "x": o.px(x) }, "transicion": "$mov.desaparecer" });
    nodo["salida"] =
        json!({ "hacia": { "opacidad": 0, "x": o.px(x) }, "transicion": "$mov.desaparecer" });
    nodo
}

fn marco(o: &Obra, x: f32) -> Vec<Value> {
    TRAMOS
        .iter()
        .enumerate()
        .map(|(i, tramo)| {
            let borde = |ancho: f32, color: &str| json!({ "ancho": o.px(ancho), "color": color });
            let mut estilo = o.en(x, 0.0, COCHE, BAJO);
            estilo["borde"] = borde(3.0, GRIS);
            json!({
                "tipo": "camino", "id": format!("tramo_{i}"),
                "vista": [COCHE, BAJO], "camino": tramo, "extremos": "redondo",
                "estilo": estilo,
                "estados": [
                    { "cuando": format!("z{i}=toque"), "estilo": { "borde": borde(5.0, AMBAR) } },
                    { "cuando": format!("z{i}=fuerte"), "estilo": { "borde": borde(5.0, ROJO) } },
                ],
            })
        })
        .collect()
}

fn silueta(o: &Obra, x: f32) -> Value {
    // Su cuerpo (60 × 149 de los 120 × 180) centrado donde va la foto.
    const K: f32 = 0.86;
    let (x0, y0) = (x + 52.0 - 60.0 * K, 82.0 - 83.5 * K);
    let camino = |id: &str, d: &str, fondo: &str| {
        json!({
            "tipo": "camino", "id": id, "vista": [120, 180], "camino": d,
            "estilo": con(o.en(x0, y0, 120.0 * K, 180.0 * K), json!({
                "fondo": fondo,
                "borde": { "ancho": o.px(1.0), "color": GRIS },
            })),
        })
    };
    let mut hijos = vec![camino("carroceria", CARROCERIA, "#3a3335")];
    for (i, (rx, ry)) in [(18.0, 24.0), (92.0, 24.0), (18.0, 118.0), (92.0, 118.0)]
        .into_iter()
        .enumerate()
    {
        hijos.push(caja(
            &format!("llanta_{i}"),
            o.cuadro([x0 + rx * K, y0 + ry * K, 8.0, 23.0], 3.0, "#5a5052"),
        ));
    }
    hijos.push(camino("cabina", CABINA, "#0d0b0c"));
    visible(
        json!({ "tipo": "caja", "id": "silueta", "estilo": o.en(0.0, 0.0, ANCHO, ALTO), "hijos": hijos }),
        "sin_foto",
    )
}

fn coche(o: &Obra, x: f32, con_foto: bool) -> Value {
    let mut hijos = marco(o, x);
    hijos.push(silueta(o, x));
    if con_foto {
        let [fx, fy, ancho, alto] = HUECO;
        hijos.push(visible(
            json!({
                "tipo": "imagen", "id": "foto", "recurso": "coche",
                "estilo": o.en(x + fx, fy, ancho, alto),
            }),
            "con_foto",
        ));
    }
    for i in 0..4 {
        let bx = if i % 2 == 0 { 19.0 } else { 80.0 };
        let by = if i < 2 { 34.0 } else { 100.0 };
        hijos.push(visible(
            caja(
                &format!("barra_{i}"),
                o.cuadro(
                    [x + bx, by, 5.0, 26.0],
                    3.0,
                    format!("$color.barra.{{s{i}}}"),
                ),
            ),
            &format!("b{i}"),
        ));
    }
    hijos.push(texto(
        "abajo",
        "{abajo}",
        con(
            o.en(x, 163.0, COCHE, 19.0),
            json!({
                "tipo": o.display(19.0, 0.0, 19.0),
                "color": o.c("text"),
                "alinear_texto": "centro",
            }),
        ),
    ));
    visible(
        json!({ "tipo": "caja", "id": "coche", "estilo": o.en(0.0, 0.0, ANCHO, ALTO), "hijos": hijos }),
        "sin_aviso",
    )
}

/// La tabla: nombre a la izquierda y dos columnas de cifras de ancho fijo.
fn tabla(o: &Obra, a: &Ajustes, x: f32) -> Vec<Value> {
    let dice = |es: &'static str, en: &'static str| a.prefs.dice(es, en);
    let celda = |id: &str, contenido: &str, [cx, cy, ancho, alto]: [f32; 4], estilo: Value| {
        texto(id, contenido, con(o.en(x + cx, cy, ancho, alto), estilo))
    };
    let cabecera = json!({
        "tipo": o.cuerpo(9.5, 16.0), "color": o.c("muted"), "alinear_texto": "fin",
    });
    let mut nodos = vec![
        celda(
            "izq",
            dice("Izq.", "Left"),
            [114.0, 38.0, 38.0, 16.0],
            cabecera.clone(),
        ),
        celda(
            "der",
            dice("Der.", "Right"),
            [152.0, 38.0, 38.0, 16.0],
            cabecera,
        ),
        caja(
            "separador",
            o.cuadro([x, 98.0, 190.0, 1.0], 0.0, "#ffffff1a"),
        ),
    ];
    let filas = [
        (dice("Suspensión delantera", "Front suspension"), 54.0),
        (dice("Suspensión trasera", "Rear suspension"), 74.0),
        (dice("Aerodinámica", "Aerodynamics"), 103.0),
        (dice("Carrocería", "Bodywork"), 123.0),
    ];
    for (i, (nombre, y)) in filas.into_iter().enumerate() {
        nodos.push(celda(
            &format!("nombre_{i}"),
            nombre,
            [0.0, y, 114.0, 20.0],
            json!({ "tipo": o.cuerpo(11.0, 20.0), "color": o.c("text") }),
        ));
    }
    // Aero y carrocería, en la última columna.
    let cifras = [
        ("di", 114.0, 54.0),
        ("dd", 152.0, 54.0),
        ("ti", 114.0, 74.0),
        ("td", 152.0, 74.0),
        ("aero", 152.0, 103.0),
        ("carroceria", 152.0, 123.0),
    ];
    for (campo, cx, y) in cifras {
        nodos.push(celda(
            campo,
            &format!("{{{campo}}}"),
            [cx, y, 38.0, 20.0],
            json!({
                "tipo": o.display(15.0, 0.0, 20.0),
                "color": format!("$color.cifra.{{{campo}_tono}}"),
                "alinear_texto": "fin",
            }),
        ));
    }
    nodos
}

/// `izquierda`: el desplegable se abre hacia ese lado y el coche queda a la
/// derecha de la ventana.
pub fn diseno(a: &Ajustes, zoom: f32, izquierda: bool, con_foto: bool) -> Diseno {
    let o = Obra::nueva(Tone::Neo, Accent::Red, zoom);
    let x = if izquierda { COLGANTE } else { 0.0 };
    let lado = if izquierda { 8.0 } else { -8.0 };

    let mut cerrado = panel(&o, "cerrado", [x, 0.0, COCHE, BAJO]);
    cerrado["estados"] = json!([{ "cuando": "con_abajo", "estilo": { "alto": o.px(ALTO) } }]);
    let cerrado = desliza(&o, visible(cerrado, "cerrado"), 0.0);

    let mut abierto = panel(&o, "abierto", [0.0, 0.0, ANCHO, ALTO]);
    let (raya, columna) = if izquierda {
        (ANCHO - 112.0, 12.0)
    } else {
        (112.0, 122.0)
    };
    let mut hijos = vec![caja(
        "raya",
        o.cuadro([raya, 10.0, 1.0, 166.0], 0.0, "#ffffff1a"),
    )];
    hijos.extend(tabla(&o, a, columna));
    abierto["hijos"] = Value::Array(hijos);
    let abierto = desliza(&o, visible(abierto, "abierto"), lado);

    let aviso = json!({
        "tipo": "caja", "id": "aviso_caja", "visible": "con_aviso",
        "estilo": con(o.en(x + 6.0, 6.0, COCHE - 12.0, BAJO - 12.0), json!({
            "direccion": "columna", "justificar": "centro",
        })),
        "hijos": [{
            "tipo": "lista", "id": "aviso", "de": "aviso", "como": "linea", "clave": "id",
            "plantilla": texto("linea", "{linea.texto}", json!({
                "ancho": o.px(COCHE - 12.0), "alto": o.px(15.0), "encoger": 0,
                "tipo": o.cuerpo(11.0, 15.0), "color": o.c("text"), "alinear_texto": "centro",
            })),
        }],
    });
    let pausa = texto(
        "pausa_texto",
        "{pausa_texto}",
        con(
            o.en(x, ALTO + 2.0, COCHE, 18.0),
            json!({
                "tipo": o.fuente("Inter", 600, 11.0, 0.02, 18.0),
                "color": "#ffffff",
                "alinear_texto": "centro",
            }),
        ),
    );
    let raiz = json!({
        "tipo": "caja", "id": "panel",
        "estilo": { "ancho": o.px(ANCHO), "alto": o.px(ALTO + crate::comun::obra::PAUSA) },
        "hijos": [cerrado, abierto, coche(&o, x, con_foto), aviso, pausa],
    });
    let nada = "#00000000".to_owned();
    let colores = json!({
        "barra": mapa(&[("grave", ROJO.into()), ("tocado", AMBAR.into()), ("bien", nada)]),
        "cifra": mapa(&[
            ("grave", ROJO.into()),
            ("tocado", AMBAR.into()),
            ("bien", VERDE.into()),
            ("sin", o.c("muted")),
        ]),
    });
    vantare::diseno(&o, ("danos", "danos/2"), &raiz, colores, CONTRATO)
}

/// El diseño cargado, con la foto del coche a su tamaño si la hay.
pub fn cargar(
    a: &Ajustes,
    zoom: f32,
    izquierda: bool,
    coche: Option<&Foto>,
) -> Result<crate::receta::Carga, String> {
    let png = coche.map(|f| foto::png(f, (HUECO[2], HUECO[3]), zoom));
    let diseno = diseno(a, zoom, izquierda, png.is_some());
    match &png {
        Some(png) => diseno.cargar("danos", &[("coche", png)]),
        None => diseno.cargar("danos", &[]),
    }
}
