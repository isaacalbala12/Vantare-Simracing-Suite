//! Aspecto Eficiencia (`native/ui/src/pedals.rs`): barras rectas con su rótulo
//! (C, B, T) debajo y el porcentaje encima.
#![allow(clippy::cast_precision_loss)]
use serde_json::{Value, json};
use vantare_domain::widget_settings::look::Look;

use super::diseno::{
    CONTRATO, barra, columnas, con_aviso, en_px, encoger, mensaje, porcentaje, sin_fondo,
};
use super::modelo::{ALTO, Ajustes, Aviso, MENSAJE, PEDALES, hueco};
use crate::comun::eficiencia::{self as comun, APAGADO, Obra, TINTA};
use crate::comun::obra::{Diseno, ajustado, alfa, caja, con, lineal, texto};

const PISTA: f32 = 14.0;
/// Letra de los avisos antes de encogerla.
pub const AVISO: f32 = 14.0;

/// Ancho de cada línea de aviso en Inter 700, en partes del tamaño. Los
/// comprueba `los_anchos_de_los_avisos_son_los_reales`.
pub fn ancho_de_linea(linea: &str) -> f32 {
    match linea {
        "DESCONECTADO" => 8.422,
        "DISCONNECTED" => 8.037,
        "DATOS" => 3.399,
        "ANTIGUOS" | "SIN DATOS" => 5.365,
        "DATA OUT OF" => 6.728,
        "DATE" => 2.613,
        "NO DATA" => 4.464,
        _ => 0.0,
    }
}

/// El aviso amarillo, en una o dos líneas de 18.
fn avisos(o: Obra, a: &Ajustes) -> [Value; 2] {
    let sitio = o.ancho - 24.0;
    [0, 1].map(|i| {
        let linea = texto(
            &format!("aviso_{}", i + 1),
            &format!("{{aviso_{}}}", i + 1),
            con(
                o.en(12.0, 10.0 + i as f32 * 18.0, sitio + 1.0, 18.0),
                json!({ "tipo": o.fuente(700, AVISO, 0.0, 18.0), "color": "#e2c568" }),
            ),
        );
        con_aviso(linea, |aviso| {
            let larga = aviso
                .lineas(Look::Eficiencia, a.prefs.es())
                .map(ancho_de_linea)
                .into_iter()
                .fold(0.0, f32::max);
            let letra = encoger(AVISO, AVISO * larga, sitio);
            json!({ "tipo": o.fuente(700, letra, 0.0, 18.0) })
        })
    })
}

pub fn diseno(a: &Ajustes, zoom: f32) -> Diseno {
    let o = Obra {
        ancho: a.ancho(),
        zoom,
    };
    let px = |v: f32| ajustado(v, zoom);
    let (arriba, abajo) = hueco(Look::Eficiencia, Aviso::Ninguno);
    let mut hijos = avisos(o, a).to_vec();
    for (i, (pedal, (rotulo, color))) in PEDALES
        .iter()
        .zip([("C", "#c9a15c"), ("B", "#d95360"), ("T", "#6fae7d")])
        .enumerate()
    {
        let centro = 10.0 + i as f32 * (28.0 + a.separacion) + 14.0;
        let x = centro - PISTA / 2.0;
        // Con su borde de un punto por fuera del relleno.
        let borde = |aviso: Aviso| px(hueco(Look::Eficiencia, aviso).0 - 1.0);
        let fin = px(abajo + 1.0);
        hijos.push(con_aviso(
            caja(
                &format!("{pedal}_pista"),
                con(
                    en_px(px(x), borde(Aviso::Ninguno), px(x + PISTA), fin),
                    json!({
                        "fondo": lineal(180.0, &alfa(TINTA, 0.08), &alfa(TINTA, 0.05)),
                        "borde": { "ancho": o.px(1.0), "color": alfa(TINTA, 0.08) },
                        "radio": o.px(4.0),
                    }),
                ),
            ),
            |aviso| json!({ "arriba": borde(aviso), "alto": fin - borde(aviso) }),
        ));
        hijos.push(barra(
            pedal,
            [px(x + 1.0), px(arriba), px(x + PISTA - 1.0), px(abajo)],
            json!({ "fondo": color, "radio": [o.px(3.0), o.px(3.0), 0, 0] }),
        ));
        hijos.push(texto(
            &format!("{pedal}_rotulo"),
            rotulo,
            con(
                o.en(centro - 14.0, 139.0, 28.0, 11.0),
                json!({
                    "tipo": o.fuente(600, 11.0, 0.18, 11.0),
                    "color": alfa(APAGADO, 0.78), "alinear_texto": "centro",
                }),
            ),
        ));
        hijos.push(porcentaje(
            a,
            zoom,
            pedal,
            (centro, 8.0, 11.0),
            &o.fuente(700, 11.0, 0.0, 11.0),
            TINTA,
            &[],
        ));
    }
    let letra = o.fuente(600, MENSAJE, 0.0, 15.0);
    let mut raiz = comun::panel(
        &o,
        ALTO,
        vec![
            columnas(o.ancho, zoom, &hijos),
            mensaje(o.ancho, zoom, &letra, APAGADO),
        ],
    );
    ajustar_panel(o, &mut raiz, a.transparente);
    comun::diseno(("pedales-eficiencia", "pedales/1"), &raiz, CONTRATO)
}

/// Este panel no es el de las tablas: algo más opaco, con el brillo de arriba
/// abajo y otro borde. Sin fondo, solo quedan las barras.
fn ajustar_panel(o: Obra, raiz: &mut Value, transparente: bool) {
    if transparente {
        sin_fondo(raiz);
    } else {
        raiz["estilo"]["fondo"] = json!(alfa("#101113", 0.9));
        raiz["estilo"]["borde"] = json!({ "ancho": o.px(1.0), "color": alfa("#ffffff", 0.12) });
    }
    for nodo in raiz["hijos"].as_array_mut().into_iter().flatten() {
        let fondo = match nodo["id"].as_str() {
            Some("brillo") => json!({ "lineal": { "angulo": 180,
                "paradas": [[alfa("#ffffff", 0.04), 0], [alfa("#ffffff", 0.0), 0.32]] } }),
            Some("borde_brillo") => json!(alfa("#ffffff", 0.136)),
            _ => continue,
        };
        if transparente {
            sin_fondo(nodo);
        } else {
            nodo["estilo"]["fondo"] = fondo;
        }
        if nodo["id"] == "borde_brillo" {
            // La línea de arriba sigue hasta la mitad de cada curva.
            nodo["estilo"] = con(nodo["estilo"].take(), o.en(3.0, 0.0, o.ancho - 6.0, 1.0));
        }
    }
    // El aviso de pausa de las tablas mide 200 puntos: aquí no caben.
    if let Some(aviso) = raiz
        .pointer_mut("/hijos")
        .and_then(Value::as_array_mut)
        .and_then(|hijos| hijos.iter_mut().find(|n| n["id"] == "pausa"))
    {
        aviso["hijos"][0]["estilo"]["ancho"] = json!(o.px(o.ancho - 24.0));
    }
}
