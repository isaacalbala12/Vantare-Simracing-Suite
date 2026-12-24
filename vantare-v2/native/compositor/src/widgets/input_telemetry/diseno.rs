//! El dibujo de `native/ui/src/input_telemetry/mod.rs`: 600 × 84. La traza va en
//! su capa y avanza sin repintarse; cada barra y cada texto, en la suya.
#![allow(clippy::cast_precision_loss)]
use serde_json::{Value, json};
use vantare_domain::widget_settings::look::{Accent, Tone};

use super::modelo::{Ajustes, PEDALES};
use crate::comun::obra::{Diseno, Obra, alfa, caja, con, texto};
use crate::comun::vantare;

pub const ANCHO: f32 = 600.0;
pub const ALTO: f32 = 84.0;
const CONTRATO: &str = include_str!("telemetria.modelo.json");
const COLORES: [&str; 3] = ["#4f8ef7", "#e14a54", "#22c55e"];

/// La traza: de x = 12 a 452 y de y = 11 (100 %) a 73 (0 %), rellena hasta 74.
/// Su capa empieza en un píxel entero, con sitio para el grosor.
fn traza(o: &Obra, a: &Ajustes) -> (Value, Value) {
    let z = o.zoom;
    let (izquierda, arriba) = ((8.0 * z).floor(), (8.0 * z).floor());
    let abajo = (75.0 * z).ceil();
    let holgura = 12.0 * z - izquierda;
    // Qué porcentaje cae en cada altura, en píxeles.
    let valor = |y: f32| (73.0 * z - y) / (0.62 * z);
    let lineas: Vec<Value> = PEDALES
        .iter()
        .map(|p| json!({ "color": format!("$color.linea_{p}"), "grosor": "$medida.trazo", "relleno": 0.14 }))
        .collect();
    let nodo = json!({
        "tipo": "traza", "id": "traza", "de": "historia",
        "estilo": {
            "posicion": "absoluta", "izquierda": izquierda, "arriba": arriba,
            "ancho": 440.0 * z + 2.0 * holgura, "alto": abajo - arriba,
        },
        "traza": {
            "fin": "{ahora}", "ventana": a.segundos(),
            "rango": [valor(abajo), valor(arriba)], "base": valor(74.0 * z),
            "holgura": "$medida.aire", "lineas": lineas,
        },
    });
    (nodo, json!({ "trazo": 2.0 * z, "aire": holgura }))
}

/// Un pedal, solo en su capa: el hueco y el relleno, que crece desde abajo en 80 ms
/// y en línea recta. Con el embrague a la vista, los otros dos se corren.
fn barra(o: &Obra, i: usize) -> Value {
    let pedal = PEDALES[i];
    let sitio = |x: f32| o.cuadro([x, 10.0, 9.0, 64.0], 4.0, alfa("#ffffff", 0.08));
    let con_embrague = 462.0 + 12.0 * i as f32;
    let reposo = if i == 0 { 462.0 } else { con_embrague - 12.0 };
    let mut nodo = json!({
        "tipo": "caja", "id": pedal, "capa": true,
        "estilo": sitio(reposo),
        "estados": [{ "cuando": "con_embrague", "estilo": { "izquierda": sitio(con_embrague)["izquierda"] } }],
        "hijos": [{
            "tipo": "barra", "id": "relleno", "crece": "arriba",
            "estilo": {
                "posicion": "absoluta", "izquierda": 0, "arriba": 0,
                "ancho": sitio(reposo)["ancho"], "alto": sitio(reposo)["alto"],
                "radio": o.px(4.0), "fondo": COLORES[i], "largo": format!("{{{pedal}_largo}}"),
            },
            "transiciones": { "largo": { "duracion": 80, "curva": "lineal" } },
        }],
    });
    if i == 0 {
        nodo["visible"] = json!("con_embrague");
    }
    nodo
}

/// Un dato de la derecha, centrado en 544 o, con embrague, en 550.
fn dato(o: &Obra, campo: &str, arriba: f32, alto: f32, letra: &Value, color: &str) -> Value {
    json!({
        "tipo": "caja", "id": format!("{campo}_caja"), "capa": true,
        "estilo": o.en(494.0, arriba, 100.0, alto),
        "estados": [{ "cuando": "con_embrague", "estilo": { "izquierda": o.px(500.0) } }],
        "hijos": [texto(campo, &format!("{{{campo}}}"), json!({
            "ancho": o.px(100.0), "alto": o.px(alto), "encoger": 0,
            "tipo": letra, "color": color, "alinear_texto": "centro",
        }))],
    })
}

/// `Diseno::cerrar` no mira dentro de `traza`: sus medidas van aparte.
fn con_medidas(mut diseno: Diseno, medidas: Value) -> Diseno {
    let mut sistema: Value = serde_json::from_str(&diseno.sistema).unwrap_or(Value::Null);
    sistema["medida"] = con(sistema["medida"].take(), medidas);
    diseno.sistema = sistema.to_string();
    diseno
}

pub fn diseno(a: &Ajustes, zoom: f32) -> Diseno {
    let o = Obra::nueva(Tone::Neo, Accent::Red, zoom);
    let display = o.n("fonts.display_baseline");
    let mut fondo: Vec<Value> = [(0.25, 0.05), (0.5, 0.05), (0.75, 0.05), (1.0, 0.12)]
        .into_iter()
        .enumerate()
        .map(|(i, (parte, opacidad))| {
            let sitio = [12.0, 10.0 + parte * 64.0 - 0.5, 440.0, 1.0];
            caja(
                &format!("raya_{i}"),
                o.cuadro(sitio, 0.0, alfa("#ffffff", opacidad)),
            )
        })
        .collect();
    let (nodo_traza, medidas) = traza(&o, a);
    fondo.push(nodo_traza);
    let punto = caja(
        "punto",
        con(
            o.cuadro([448.0, 0.0, 6.0, 6.0], 3.0, "#ffffff"),
            json!({ "y": "{punto_y}", "opacidad": "{punto_opacidad}" }),
        ),
    );
    let ventana = json!({
        "tipo": "caja", "id": "ventana_caja", "capa": true,
        "estilo": o.en(16.0, 60.0, 60.0, 14.0),
        "hijos": [texto("ventana", &format!("{} s", a.segundos()), json!({
            "ancho": o.px(60.0), "alto": o.px(14.0),
            "tipo": o.mono(9.0, 14.0), "color": o.c("column"),
        }))],
    });
    let aviso = json!({
        "tipo": "caja", "id": "aviso_caja", "capa": true,
        "estilo": o.en(12.0, 34.0 + display, 440.0, 16.0),
        "hijos": [texto("aviso", "{aviso}", json!({
            "ancho": o.px(440.0), "alto": o.px(16.0),
            "tipo": o.display(12.0, 1.4, 16.0), "color": o.c("muted"), "alinear_texto": "centro",
        }))],
    });
    let hijos: Vec<Value> = fondo
        .into_iter()
        .chain([punto, ventana, aviso])
        .chain((0..3).map(|i| barra(&o, i)))
        .chain([
            dato(
                &o,
                "revoluciones",
                10.0,
                10.0,
                &o.mono(9.0, 10.0),
                &o.c("muted"),
            ),
            dato(
                &o,
                "marcha",
                22.0 + display,
                36.0,
                &o.display(40.0, 0.0, 36.0),
                &o.c("text"),
            ),
            dato(
                &o,
                "velocidad",
                60.0,
                14.0,
                &o.mono(10.0, 14.0),
                &o.c("muted"),
            ),
        ])
        .collect();
    let mut panel = vantare::panel(&o, ANCHO, vec![o.seccion("cuerpo", ALTO, None, &hijos)]);
    // Aquí el dibujo llega hasta abajo: el margen final sobra.
    if let Some(secciones) = panel["hijos"].as_array_mut() {
        secciones.pop();
    }
    let colores = json!({
        "linea_embrague": COLORES[0], "linea_freno": COLORES[1], "linea_gas": COLORES[2],
    });
    let hecho = vantare::diseno(
        &o,
        ("telemetria", "telemetria/1"),
        &panel,
        colores,
        CONTRATO,
    );
    con_medidas(hecho, medidas)
}
