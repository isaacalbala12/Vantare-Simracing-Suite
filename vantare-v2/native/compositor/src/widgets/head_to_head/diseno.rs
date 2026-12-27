//! El dibujo de `native/ui/src/head_to_head/mod.rs`: una tira de 780 × 72 con un
//! coche a cada lado de la diferencia y los sectores al final.
use serde_json::{Value, json};
use vantare_domain::widget_settings::look::{Accent, Tone};

use super::modelo::Ajustes;
use crate::comun::obra::{Diseno, Obra, alfa, caja, con, mapa, texto, visible};
use crate::comun::vantare;

pub const ANCHO: f32 = 780.0;
pub const ALTO: f32 = 72.0;
const CONTRATO: &str = include_str!("cara.modelo.json");
/// Entre los dos coches; la diferencia va en su centro (300).
const CENTRO: (f32, f32) = (208.0, 184.0);

/// Un coche: su recuadro si es el tuyo, puesto, nombre, dorsal y vuelta.
fn coche(o: &Obra, lado: &str, x: f32) -> Vec<Value> {
    // Sin capa propia: iría por encima del texto.
    let mut propio = caja(
        &format!("propio_{lado}"),
        con(
            o.en(x, 6.0, 200.0, 60.0),
            json!({ "radio": o.px(6.0), "fondo": "#00000000" }),
        ),
    );
    propio["estados"] = json!([{
        "cuando": format!("propio_{lado}"),
        "estilo": { "fondo": alfa("#e14a54", 0.18) },
    }]);
    vec![
        propio,
        texto(
            &format!("piloto_{lado}"),
            &format!("{{piloto_{lado}}}"),
            con(
                o.en(x + 10.0, 18.0, 180.0, 18.0),
                json!({ "tipo": o.cuerpo(13.0, 18.0), "color": "#faf7f7" }),
            ),
        ),
        texto(
            &format!("rotulo_{lado}"),
            "{vuelta_rotulo}",
            con(
                o.en(x + 10.0, 40.0, 52.0, 16.0),
                json!({ "tipo": o.fuente("Inter", 400, 10.0, 0.3, 16.0), "color": o.c("muted") }),
            ),
        ),
        texto(
            &format!("vuelta_{lado}"),
            &format!("{{vuelta_{lado}}}"),
            con(
                o.en(x + 62.0, 40.0, 130.0, 16.0),
                json!({ "tipo": o.mono(12.0, 16.0), "color": o.c("text") }),
            ),
        ),
    ]
}

fn diferencia(o: &Obra) -> Vec<Value> {
    let baja = o.n("fonts.display_baseline");
    let centrado = |id: &str, y: f32, alto: f32, tipo: Value, color: &str| {
        texto(
            id,
            &format!("{{{id}}}"),
            con(
                o.en(CENTRO.0, y, CENTRO.1, alto),
                json!({ "tipo": tipo, "color": color, "alinear_texto": "centro" }),
            ),
        )
    };
    vec![
        texto(
            "titulo",
            "{titulo}",
            con(
                o.en(265.0, 6.0 + baja, 120.0, 12.0),
                json!({ "tipo": o.display(10.0, 1.4, 12.0), "color": o.c("muted") }),
            ),
        ),
        centrado(
            "gap",
            18.0 + baja,
            22.0,
            o.display(22.0, 0.5, 22.0),
            "$color.tono.{gap_tono}",
        ),
        centrado(
            "ritmo",
            41.0,
            12.0,
            o.mono(10.0, 12.0),
            "$color.tono.{ritmo_tono}",
        ),
        centrado("alcance", 54.0, 12.0, o.mono(10.0, 12.0), &o.c("muted")),
    ]
}

fn sectores(o: &Obra) -> Vec<Value> {
    (0_u8..3)
        .flat_map(|i| {
            let (x, n) = (610.0 + f32::from(i) * 53.0, i + 1);
            let color = format!("$color.tono.{{tono_{n}}}");
            [
                texto(
                    &format!("rotulo_s{n}"),
                    &format!("S{n}"),
                    con(
                        o.en(x, 15.0 + o.n("fonts.display_baseline"), 47.0, 12.0),
                        json!({ "tipo": o.display(10.0, 1.4, 12.0), "color": o.c("muted") }),
                    ),
                ),
                texto(
                    &format!("sector_{n}"),
                    &format!("{{sector_{n}}}"),
                    con(
                        o.en(x, 30.0, 53.0, 16.0),
                        json!({ "tipo": o.mono(12.0, 16.0), "color": color }),
                    ),
                ),
                caja(
                    &format!("barra_s{n}"),
                    con(
                        o.en(x, 51.0, 47.0, 3.0),
                        json!({ "radio": o.px(1.5), "fondo": color }),
                    ),
                ),
            ]
        })
        .collect()
}

pub fn diseno(a: &Ajustes, zoom: f32) -> Diseno {
    let o = Obra::nueva(Tone::Neo, Accent::Red, zoom);
    let mut hijos = coche(&o, "izquierda", 8.0);
    hijos.extend(coche(&o, "derecha", 392.0));
    hijos.extend(diferencia(&o));
    hijos.push(caja(
        "raya",
        con(
            o.en(600.0, 6.0, 1.0, 60.0),
            json!({ "fondo": alfa("#ffffff", 0.08) }),
        ),
    ));
    if a.sectores {
        hijos.extend(sectores(&o));
    }
    let duelo = visible(
        json!({
            "tipo": "caja", "id": "duelo",
            "estilo": o.en(0.0, 0.0, ANCHO, ALTO), "hijos": hijos,
        }),
        "con_duelo",
    );
    let mensaje = texto(
        "mensaje",
        "{mensaje}",
        con(
            o.en(330.0, 26.0 + o.n("fonts.display_baseline"), 438.0, 20.0),
            json!({ "tipo": o.display(13.0, 1.4, 20.0), "color": o.c("muted") }),
        ),
    );
    let mut panel = vantare::panel(
        &o,
        ANCHO,
        vec![o.seccion("cuerpo", ALTO, None, &[duelo, mensaje])],
    );
    // Aquí el dibujo llega hasta abajo: el margen final sobra.
    if let Some(secciones) = panel["hijos"].as_array_mut() {
        secciones.pop();
    }
    let tonos = mapa(&[
        ("gana", o.c("gain")),
        ("pierde", o.c("loss")),
        ("neutro", o.c("muted")),
    ]);
    vantare::diseno(
        &o,
        ("cara", "cara/1"),
        &panel,
        json!({ "tono": tonos }),
        CONTRATO,
    )
}
