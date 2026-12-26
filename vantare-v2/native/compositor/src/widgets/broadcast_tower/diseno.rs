//! El dibujo de `native/ui/src/broadcast_tower/mod.rs`: una tira de 1400 × 56.
//! Cada tarjeta va en su capa: al adelantar o con el carrusel solo se mueven.
use serde_json::{Value, json};
use vantare_domain::widget_settings::look::{Accent, Tone};

use super::carrusel::TRAMO_S;
use super::modelo::Ajustes;
use crate::comun::obra::{Diseno, Obra, alfa, caja, con, mapa, texto};
use crate::comun::vantare;

pub const ANCHO: f32 = 1400.0;
pub const ALTO: f32 = 56.0;
const CONTRATO: &str = include_str!("torre.modelo.json");
/// El lienzo de las líneas que dibuja el modelo: la tarjeta doble más ancha.
const LIENZO: f32 = 240.0;
/// Lo que tarda una tarjeta en cambiar de puesto: hoy, de 347 a 360 ms.
const DESLIZA_MS: f64 = 350.0;
const FUNDIDO_MS: f64 = 120.0;
const MARCA_MS: f64 = 300.0;

/// Una línea cerrada con los puntos de `campo`.
fn linea(o: &Obra, id: &str, campo: &str, pintura: Value) -> Value {
    json!({
        "tipo": "linea", "id": id, "de": campo, "vista": [LIENZO, ALTO], "cerrada": true,
        "estilo": con(o.en(0.0, 0.0, LIENZO, ALTO), pintura),
    })
}

/// La letra, corrida la parte de píxel que le falta a su capa: octavos por fuera
/// y octavos de octavo por dentro, por el medio para no caer justo en un cuarto.
fn letras(alias: &str, hijos: &[Value]) -> Value {
    let corrida = |campo: &str, medio: f32, partes: f32, hijos: &[Value]| {
        let estados: Vec<Value> = (0_u8..8)
            .map(|n| {
                json!({
                    "cuando": format!("{alias}.{campo}=p{n}"),
                    "estilo": { "izquierda": (f32::from(n) + medio) / partes },
                })
            })
            .collect();
        json!({
            "tipo": "caja", "id": campo,
            "estilo": {
                "posicion": "absoluta", "izquierda": 0, "arriba": 0, "ancho": LIENZO, "alto": 0,
            },
            "estados": estados,
            "hijos": hijos,
        })
    };
    corrida("parte", 0.0, 8.0, &[corrida("resto", 0.5, 64.0, hijos)])
}

/// Una pastilla con los bordes a píxel entero: desde medio, el siguiente.
fn pastilla(id: &str, estilo: Value) -> Value {
    let mut nodo = caja(id, estilo);
    nodo["estados"] = json!([{ "cuando": "f.siguiente", "estilo": { "izquierda": 1 } }]);
    nodo
}

/// Una lista de piezas que se mueven por su `x`.
fn piezas(a: &Ajustes, (id, alias): (&str, &str), deslizan: bool, hijos: &[Value]) -> Value {
    let mut plantilla = json!({
        "tipo": "caja", "id": "pieza",
        "estilo": {
            "posicion": "absoluta", "izquierda": 0, "arriba": 0, "ancho": 0, "alto": 0,
            "x": format!("{{{alias}.x}}"),
        },
        "hijos": hijos,
    });
    if a.carrusel {
        plantilla["transiciones"] =
            json!({ "x": { "duracion": TRAMO_S * 1000.0, "curva": "lineal" } });
    } else if deslizan {
        plantilla["transiciones"] =
            json!({ "x": { "duracion": DESLIZA_MS, "curva": [0.2, 0.75, 0.3, 1] } });
    }
    let mut lista = json!({
        "tipo": "lista", "id": id, "de": id, "como": alias, "clave": "id",
        "estilo": { "posicion": "absoluta", "izquierda": 0, "arriba": 0 },
        "plantilla": plantilla,
    });
    if a.carrusel || deslizan {
        let fundido = json!({ "duracion": FUNDIDO_MS, "curva": "salida" });
        lista["entrada"] = json!({ "desde": { "opacidad": 0 }, "transicion": fundido });
        lista["salida"] = json!({ "hacia": { "opacidad": 0 }, "transicion": fundido });
    }
    lista
}

/// Las pastillas de clase y los marcos de quien va a menos de un segundo.
fn fijos(o: &Obra, a: &Ajustes) -> Value {
    let radio = o.px(3.0);
    let mut intervalo = pastilla(
        "intervalo_fondo",
        con(
            o.en(0.0, 2.0, 28.0, 12.0),
            json!({ "radio": o.px(6.0), "fondo": "#00000000" }),
        ),
    );
    if let Some(estados) = intervalo["estados"].as_array_mut() {
        estados.push(json!({ "cuando": "f.con_intervalo", "estilo": { "fondo": "#f2eeee" } }));
    }
    let hijos = [
        pastilla(
            "clase_fondo",
            con(
                o.en(0.0, 17.0, 36.0, 22.0),
                json!({ "radio": radio, "fondo": "$color.acento.{f.acento}" }),
            ),
        ),
        linea(
            o,
            "marco",
            "f.marco",
            json!({ "borde": { "ancho": o.px(1.0), "color": alfa("#ffffff", 0.22) } }),
        ),
        intervalo,
        letras(
            "f",
            &[
                texto(
                    "clase",
                    "{f.clase}",
                    con(
                        o.en(5.0, 17.0 + o.n("fonts.display_baseline"), 34.0, 22.0),
                        json!({ "tipo": o.display(11.0, 1.2, 22.0), "color": "#ffffff" }),
                    ),
                ),
                texto(
                    "intervalo",
                    "{f.intervalo}",
                    con(
                        o.en(0.0, 1.0, 28.0, 12.0),
                        json!({
                            "tipo": o.mono(9.0, 12.0), "color": "#161314",
                            "alinear_texto": "centro",
                        }),
                    ),
                ),
            ],
        ),
    ];
    piezas(a, ("fijos", "f"), false, &hijos)
}

fn tarjetas(o: &Obra, a: &Ajustes) -> Value {
    let baja = o.n("fonts.display_baseline");
    let celda = |id: &str, x: f32, y: f32, ancho: f32, alto: f32, tipo: Value, color: &str| {
        texto(
            id,
            &format!("{{t.{id}}}"),
            con(
                o.en(x, y, ancho, alto),
                json!({ "tipo": tipo, "color": color }),
            ),
        )
    };
    // Mide lo suyo: el modelo ya la ha recortado a lo que cabe.
    let mut gap = celda(
        "gap",
        65.0,
        19.0,
        0.0,
        18.0,
        o.mono(10.0, 18.0),
        &o.c("value"),
    );
    if let Some(estilo) = gap["estilo"].as_object_mut() {
        estilo.remove("ancho");
    }
    let mut marca = linea(
        o,
        "marca",
        "t.marca",
        json!({ "fondo": "$color.marca.{t.marca_tono}", "opacidad": 0 }),
    );
    marca["estados"] = json!([{ "cuando": "t.marca_viva", "estilo": { "opacidad": 1 } }]);
    marca["transiciones"] = json!({ "opacidad": { "duracion": MARCA_MS, "curva": "salida" } });
    let hijos = [
        linea(
            o,
            "propia",
            "t.propia",
            json!({ "fondo": alfa("#e14a54", 0.28) }),
        ),
        letras(
            "t",
            &[
                celda(
                    "puesto",
                    6.0,
                    18.0 + baja,
                    24.0,
                    20.0,
                    o.display(15.0, 0.0, 20.0),
                    &o.c("muted"),
                ),
                celda(
                    "piloto",
                    25.0,
                    18.0 + baja,
                    46.0,
                    20.0,
                    o.display(16.0, 1.2, 20.0),
                    "#faf7f7",
                ),
                gap,
            ],
        ),
        marca,
    ];
    piezas(a, ("tarjetas", "t"), true, &hijos)
}

pub fn diseno(a: &Ajustes, zoom: f32) -> Diseno {
    let o = Obra::nueva(Tone::Neo, Accent::Red, zoom);
    let muted = o.c("muted");
    let pequena = o.mono(11.0, 14.0);
    let mut hijos = vec![
        caja(
            "rotulo",
            con(
                o.en(1.0, 1.0, 150.0, 54.0),
                json!({ "radio": o.px(9.0), "fondo": alfa("#ffffff", 0.04) }),
            ),
        ),
        texto(
            "sesion",
            "{sesion}",
            con(
                o.en(16.0, 9.0 + o.n("fonts.display_baseline"), 142.0, 20.0),
                json!({ "tipo": o.display(18.0, 1.6, 20.0), "color": "#faf7f7" }),
            ),
        ),
        texto(
            "vuelta",
            "{vuelta}",
            con(
                o.en(16.0, 32.0, 142.0, 14.0),
                json!({ "tipo": pequena, "color": muted }),
            ),
        ),
        texto(
            "estado",
            "{estado}",
            con(
                o.en(190.0, 18.0, 1100.0, 20.0),
                json!({ "tipo": o.cuerpo(12.0, 20.0), "color": muted }),
            ),
        ),
        fijos(&o, a),
        tarjetas(&o, a),
    ];
    if a.tiempo {
        hijos.push(texto(
            "temperatura",
            "{temperatura}",
            con(
                o.en(1338.0, 20.0, 50.0, 16.0),
                json!({ "tipo": o.mono(11.0, 16.0), "color": muted, "alinear_texto": "fin" }),
            ),
        ));
    }
    let mut panel = vantare::panel(&o, ANCHO, vec![o.seccion("cuerpo", ALTO, None, &hijos)]);
    // Aquí el dibujo llega hasta abajo: el margen final sobra.
    if let Some(secciones) = panel["hijos"].as_array_mut() {
        secciones.pop();
    }
    let colores = json!({
        "acento": mapa(&[
            ("ninguno", "#00000000".to_owned()),
            ("rojo", "#e14a54".to_owned()),
            ("azul", "#4f8ef7".to_owned()),
            ("verde", "#22c55e".to_owned()),
            ("gris", "#8e8587".to_owned()),
        ]),
        "marca": mapa(&[("gana", o.c("gain")), ("pierde", o.c("loss"))]),
    });
    vantare::diseno(&o, ("torre", "torre/1"), &panel, colores, CONTRATO)
}
