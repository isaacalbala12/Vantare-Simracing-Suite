//! El dibujo de `native/ui/src/pedals_telemetry/mod.rs`: 380 × 64. El volante se
//! pinta una vez y gira su capa.
#![allow(clippy::cast_precision_loss)]
use serde_json::{Value, json};
use vantare_domain::widget_settings::look::{Accent, Tone};

use super::modelo::{Ajustes, PEDALES};
use crate::comun::obra::{Diseno, Obra, ajustado, alfa, con, texto};
use crate::comun::vantare;

pub const ANCHO: f32 = 380.0;
pub const ALTO: f32 = 64.0;
const CONTRATO: &str = include_str!("instrumentos.modelo.json");
const COLORES: [&str; 3] = ["#4f8ef7", "#e14a54", "#22c55e"];
const GRIS: &str = "#6e6668";

/// Un texto solo en su capa: cambia sin repintar lo demás.
fn suelto(o: &Obra, id: &str, dice: &str, [x, y, ancho, alto]: [f32; 4], estilo: Value) -> Value {
    json!({
        "tipo": "caja", "id": format!("{id}_caja"), "capa": true,
        "estilo": o.en(x, y, ancho, alto),
        "hijos": [texto(id, dice, con(
            json!({ "ancho": o.px(ancho), "alto": o.px(alto), "encoger": 0 }), estilo,
        ))],
    })
}

/// Un pedal: su letra, el hueco, el relleno (va en 60 ms, en línea recta) y el número.
fn pedal(o: &Obra, a: &Ajustes, i: usize) -> [Value; 3] {
    let nombre = PEDALES[i];
    let y = 10.0 + i as f32 * 16.0;
    let letra = if a.prefs.es() {
        ["E", "F", "A"]
    } else {
        ["C", "B", "T"]
    }[i];
    let display = o.n("fonts.display_baseline");
    let sitio = o.cuadro([90.0, y + 2.0, 188.0, 8.0], 4.0, alfa("#ffffff", 0.08));
    let barra = json!({
        "tipo": "caja", "id": nombre, "capa": true,
        "estilo": sitio,
        "hijos": [{
            "tipo": "barra", "id": "relleno", "crece": "derecha",
            "estilo": {
                "posicion": "absoluta", "izquierda": 0, "arriba": 0,
                "ancho": sitio["ancho"], "alto": sitio["alto"],
                "radio": o.px(4.0), "fondo": COLORES[i], "largo": format!("{{{nombre}_largo}}"),
            },
            "transiciones": { "largo": { "duracion": 60, "curva": "lineal" } },
        }],
    });
    [
        suelto(
            o,
            &format!("{nombre}_letra"),
            letra,
            [76.0, y + display, 14.0, 12.0],
            json!({ "tipo": o.display(10.0, 1.0, 12.0), "color": GRIS }),
        ),
        barra,
        suelto(
            o,
            &format!("{nombre}_texto"),
            &format!("{{{nombre}_texto}}"),
            [280.0, y, 28.0, 12.0],
            json!({ "tipo": o.mono(10.0, 12.0), "color": o.c("text"), "alinear_texto": "fin" }),
        ),
    ]
}

pub fn diseno(a: &Ajustes, zoom: f32) -> Diseno {
    let o = Obra::nueva(Tone::Neo, Accent::Red, zoom);
    let display = o.n("fonts.display_baseline");
    let gris = |alto: f32| json!({ "tipo": o.mono(10.0, alto), "color": o.c("muted"), "alinear_texto": "centro" });
    let mut marcha = suelto(
        &o,
        "marcha",
        "{marcha}",
        [2.0, 8.0 + display, 72.0, 32.0],
        json!({ "tipo": o.display(36.0, 0.0, 32.0), "color": o.c("text"), "alinear_texto": "centro" }),
    );
    marcha["hijos"][0]["estados"] = json!([{ "cuando": "antiguos", "estilo": { "color": GRIS } }]);
    let px = |v: f32| ajustado(v, o.zoom);
    let volante = json!({
        "tipo": "imagen", "id": "volante", "recurso": "volante",
        "estilo": {
            "posicion": "absoluta", "izquierda": px(320.0), "arriba": px(2.0),
            "ancho": px(360.0) - px(320.0), "alto": px(42.0) - px(2.0), "giro": "{giro}",
        },
        "estados": [{ "cuando": "antiguos", "estilo": { "opacidad": 0.55 } }],
    });
    let mut hijos = vec![
        suelto(
            &o,
            "aviso",
            "{aviso}",
            [8.0, 0.0, 306.0, 10.0],
            json!({ "tipo": o.cuerpo(9.0, 10.0), "color": o.c("loss") }),
        ),
        marcha,
        suelto(
            &o,
            "velocidad",
            "{velocidad}",
            [2.0, 42.0, 72.0, 14.0],
            gris(14.0),
        ),
    ];
    // Sin embrague, los otros dos se quedan donde estaban.
    let primero = usize::from(!a.ajustes.show_clutch);
    hijos.extend((primero..3).flat_map(|i| pedal(&o, a, i)));
    hijos.push(volante);
    hijos.push(suelto(
        &o,
        "angulo",
        "{angulo}",
        [310.0, 46.0, 60.0, 12.0],
        gris(12.0),
    ));
    let mut panel = vantare::panel(&o, ANCHO, vec![o.seccion("cuerpo", ALTO, None, &hijos)]);
    // Aquí el dibujo llega hasta abajo: el margen final sobra.
    if let Some(secciones) = panel["hijos"].as_array_mut() {
        secciones.pop();
    }
    vantare::diseno(
        &o,
        ("instrumentos", "instrumentos/1"),
        &panel,
        json!({}),
        CONTRATO,
    )
}
