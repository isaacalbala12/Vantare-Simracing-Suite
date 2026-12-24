//! El dibujo de `native/ui/src/racing_flags/mod.rs`: panel de 340 × 88, tinte
//! del color de la bandera, placa a la izquierda y dos líneas de texto.
use serde_json::{Value, json};
use vantare_domain::widget_settings::look::{Accent, Tone};

use super::modelo::Ajustes;
use crate::comun::obra::{Diseno, Obra, alfa, caja, con, lineal, texto, visible};
use crate::comun::vantare;

pub const ANCHO: f32 = 340.0;
pub const ALTO: f32 = 88.0;
const CONTRATO: &str = include_str!("banderas.modelo.json");
const GRIS: &str = "#8e8587";
const ROJO: &str = "#e14a54";
const CLARO: &str = "#f2eeee";
const AMARILLO: &str = "#f5c518";

/// Cada placa con color: el del tinte y el suyo.
const COLORES: [(&str, &str, &str); 9] = [
    ("otra", GRIS, GRIS),
    ("verde", "#22c55e", "#22c55e"),
    ("amarilla", AMARILLO, AMARILLO),
    ("roja", ROJO, ROJO),
    ("azul", "#4f8ef7", "#4f8ef7"),
    ("blanca", CLARO, CLARO),
    ("cuadros", CLARO, CLARO),
    ("negra", ROJO, "#0b0b0b"),
    ("sancion", ROJO, ROJO),
];

/// Caja absoluta con los bordes a píxel entero, mitades hacia arriba:
/// `efficiency::rect` del programa actual.
fn cuadro(o: &Obra, [x, y, ancho, alto]: [f32; 4], radio: f32, fondo: Value) -> Value {
    let px = |v: f32| (v * o.zoom + 0.5).floor();
    let mut estilo = json!({
        "posicion": "absoluta", "izquierda": px(x), "arriba": px(y),
        "ancho": px(x + ancho) - px(x), "alto": px(y + alto) - px(y), "radio": o.px(radio),
    });
    estilo["fondo"] = fondo;
    estilo
}

/// Un fondo por placa.
fn por_placa(nodo: Value, fondo: impl Fn(&str, &str) -> Value) -> Value {
    let mut nodo = nodo;
    nodo["estados"] = COLORES
        .iter()
        .map(|(placa, tinte, propio)| {
            json!({
                "cuando": format!("placa={placa}"),
                "estilo": { "fondo": fondo(tinte, propio) },
            })
        })
        .collect();
    nodo
}

fn placa(o: &Obra) -> Vec<Value> {
    let sitio = [14.0, 27.0, 48.0, 34.0];
    let mut cuadros = vec![caja(
        "blanco",
        cuadro(o, [0.0, 0.0, 48.0, 34.0], 0.0, json!(CLARO)),
    )];
    for (i, (fila, columna)) in (0_u8..5)
        .flat_map(|f| (0_u8..6).map(move |c| (f, c)))
        .filter(|(f, c)| (f + c) % 2 == 0)
        .enumerate()
    {
        let (x, y) = (f32::from(columna) * 8.0, f32::from(fila) * 8.0);
        let alto = if fila == 4 { 2.0 } else { 8.0 };
        cuadros.push(caja(
            &format!("negro_{i}"),
            cuadro(o, [x, y, 8.0, alto], 0.0, json!("#111111")),
        ));
    }
    vec![
        por_placa(
            caja("placa", cuadro(o, sitio, 4.0, json!(alfa("#ffffff", 0.08)))),
            |_, propio| json!(propio),
        ),
        visible(
            caja(
                "placa_vacia",
                cuadro(o, [15.0, 28.0, 46.0, 32.0], 3.0, json!("#151213")),
            ),
            "quieta",
        ),
        visible(
            caja(
                "placa_punto",
                cuadro(o, [34.0, 40.0, 8.0, 8.0], 4.0, json!(alfa(GRIS, 0.6))),
            ),
            "placa=espera",
        ),
        visible(
            json!({
                "tipo": "caja", "id": "chapa",
                "estilo": cuadro(o, [16.0, 29.0, 44.0, 30.0], 2.0, json!("#1a1214")),
                "hijos": [texto("sancion", "{sancion}", con(
                    o.en(0.0, 6.0, 44.0, 20.0),
                    json!({
                        "tipo": o.display(16.0, 1.6, 20.0), "color": "#ff7a82",
                        "alinear_texto": "centro",
                    }),
                ))],
            }),
            "placa=sancion",
        ),
        visible(
            json!({
                "tipo": "linea", "id": "franja_azul", "vista": [48, 34], "cerrada": true,
                "puntos": [[2, 29], [6, 33], [46, 5], [42, 1]],
                "estilo": con(
                    o.en(sitio[0], sitio[1], sitio[2], sitio[3]),
                    json!({ "fondo": alfa("#ffffff", 0.75) }),
                ),
            }),
            "placa=azul",
        ),
        visible(
            json!({
                "tipo": "caja", "id": "cuadros",
                "estilo": o.en(sitio[0], sitio[1], sitio[2], sitio[3]),
                "hijos": cuadros,
            }),
            "placa=cuadros",
        ),
    ]
}

fn textos(o: &Obra, a: &Ajustes) -> Vec<Value> {
    let linea = |id: &str, campo: &str, y: f32, alto: f32, tipo: Value| {
        texto(
            id,
            campo,
            con(
                o.en(76.0, y, 250.0, alto),
                json!({ "tipo": tipo, "color": a.color }),
            ),
        )
    };
    let baja = o.n("fonts.display_baseline");
    let blanco = json!({ "cuando": "texto_blanco", "estilo": { "color": "#ffffff" } });
    let mut titulo = linea(
        "titulo",
        "{titulo}",
        21.0 + baja,
        22.0,
        o.display(20.0, 1.4, 22.0),
    );
    titulo["estados"] = json!([
        { "cuando": "con_sectores", "estilo": { "arriba": o.px(11.0 + baja) } },
        { "cuando": "quieta", "estilo": { "tipo": o.display(16.0, 1.4, 22.0) } },
        blanco,
    ]);
    let mut mensaje = linea("mensaje", "{mensaje}", 48.0, 16.0, o.cuerpo(12.0, 16.0));
    mensaje["estados"] = json!([
        { "cuando": "con_sectores", "estilo": { "arriba": o.px(37.0) } },
        blanco,
    ]);
    vec![titulo, mensaje]
}

fn sectores(o: &Obra) -> Value {
    let hijos: Vec<Value> = (1_u8..=3)
        .map(|i| {
            let x = 76.0 + f32::from(i - 1) * 35.0;
            let cuando = format!("sector_{i}");
            let mut fondo = caja(
                "fondo",
                cuadro(o, [x, 59.0, 32.0, 14.0], 3.0, json!(alfa("#ffffff", 0.06))),
            );
            fondo["estados"] = json!([{ "cuando": cuando, "estilo": { "fondo": AMARILLO } }]);
            let mut rotulo = texto(
                "rotulo",
                &format!("S{i}"),
                con(
                    o.en(x + 8.0, 59.0 + o.n("fonts.display_baseline"), 24.0, 14.0),
                    json!({ "tipo": o.display(10.0, 1.0, 14.0), "color": GRIS }),
                ),
            );
            rotulo["estados"] = json!([{ "cuando": cuando, "estilo": { "color": "#1a1205" } }]);
            json!({
                "tipo": "caja", "id": format!("s{i}"),
                "estilo": o.en(0.0, 0.0, ANCHO, ALTO), "hijos": [fondo, rotulo],
            })
        })
        .collect();
    visible(
        json!({
            "tipo": "caja", "id": "sectores",
            "estilo": o.en(0.0, 0.0, ANCHO, ALTO), "hijos": hijos,
        }),
        "con_sectores",
    )
}

pub fn diseno(a: &Ajustes, zoom: f32) -> Diseno {
    let o = Obra::nueva(Tone::Neo, Accent::Red, zoom);
    let nada = json!("#00000000");
    let mut letrero = vec![por_placa(
        caja("tinte", cuadro(&o, [1.0, 1.0, 250.0, 86.0], 9.0, nada)),
        |tinte, _| lineal(90.0, &alfa(tinte, 0.13), &alfa(tinte, 0.0)),
    )];
    letrero.extend(placa(&o));
    letrero.extend(textos(&o, a));
    letrero.push(sectores(&o));
    let letrero = visible(
        json!({
            "tipo": "caja", "id": "letrero",
            "estilo": o.en(0.0, 0.0, ANCHO, ALTO), "hijos": letrero,
        }),
        "!con_aviso",
    );
    let aviso = visible(
        texto(
            "aviso",
            "{aviso}",
            con(
                o.en(12.0, 36.0, ANCHO - 24.0, 16.0),
                json!({ "tipo": o.cuerpo(12.0, 16.0), "color": a.color, "alinear_texto": "centro" }),
            ),
        ),
        "con_aviso",
    );
    let mut panel = vantare::panel(
        &o,
        ANCHO,
        vec![o.seccion("cuerpo", ALTO, None, &[letrero, aviso])],
    );
    // Aquí el dibujo llega hasta abajo: el margen final sobra.
    if let Some(secciones) = panel["hijos"].as_array_mut() {
        secciones.pop();
    }
    // Lo que se oculta en verde es el panel entero.
    let raiz = json!({
        "tipo": "caja", "id": "todo",
        "estilo": { "ancho": o.px(ANCHO) },
        "hijos": [visible(panel, "a_la_vista")],
    });
    vantare::diseno(&o, ("banderas", "banderas/1"), &raiz, json!({}), CONTRATO)
}
