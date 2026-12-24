//! El dibujo de `native/ui/src/track_weather/mod.rs`: tarjeta de 280 × 210 o
//! columna de 132 × 440.
use serde_json::{Value, json};
use vantare_domain::format::PLACEHOLDER;
use vantare_domain::widget_settings::look::{Accent, Tone};

use super::modelo::Ajustes;
use crate::comun::obra::{Diseno, Obra, alfa, caja, con, texto, visible};
use crate::comun::vantare;

const CONTRATO: &str = include_str!("tiempo.modelo.json");
pub const ALTO_BARRA: f32 = 5.0;
const CLARO: &str = "#faf7f7";
/// Los pasos del pronóstico, que el simulador aún no da.
const PASOS: [&str; 5] = ["", "+15", "+30", "+45", "+60"];

pub fn medidas(vertical: bool) -> (f32, f32) {
    if vertical {
        (132.0, 440.0)
    } else {
        (280.0, 210.0)
    }
}

pub fn ancho_barra(vertical: bool) -> f32 {
    if vertical { 108.0 } else { 176.0 }
}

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

#[derive(Clone, Copy)]
enum Letra {
    Cuerpo,
    Rotulo,
    Cifras,
}

/// Quien escribe: la letra de `Kit::ink` y la caja de `Kit::label`.
struct Pluma<'a> {
    o: &'a Obra,
    ancho: f32,
}

impl Pluma<'_> {
    fn tipo(&self, letra: Letra, tamano: f32, interletra: f32, alto: f32) -> Value {
        let (familia, peso) = match letra {
            Letra::Cuerpo => ("Inter", 400),
            Letra::Rotulo => ("Rajdhani", 600),
            Letra::Cifras => ("Space Mono", 400),
        };
        self.o.fuente(familia, peso, tamano, interletra, alto)
    }

    /// Desde `x` hasta el margen derecho del panel.
    fn izquierda(
        &self,
        (id, dice): (&str, &str),
        (x, y, alto): (f32, f32, f32),
        letra: (Letra, f32, f32),
        color: &str,
    ) -> Value {
        self.linea(
            (id, dice),
            (x, self.ancho - 6.0, y, alto),
            letra,
            color,
            "inicio",
        )
    }

    /// Pegado a `hasta` por la derecha.
    fn derecha(
        &self,
        (id, dice): (&str, &str),
        (desde, hasta, y, alto): (f32, f32, f32, f32),
        letra: (Letra, f32, f32),
        color: &str,
    ) -> Value {
        self.linea((id, dice), (desde, hasta, y, alto), letra, color, "fin")
    }

    fn linea(
        &self,
        (id, dice): (&str, &str),
        (desde, hasta, y, alto): (f32, f32, f32, f32),
        (letra, tamano, interletra): (Letra, f32, f32),
        color: &str,
        alinear: &str,
    ) -> Value {
        let baja = match letra {
            Letra::Rotulo => self.o.n("fonts.display_baseline"),
            Letra::Cuerpo | Letra::Cifras => 0.0,
        };
        texto(
            id,
            dice,
            con(
                self.o.en(desde, y + baja, hasta - desde, alto),
                json!({
                    "tipo": self.tipo(letra, tamano, interletra, alto),
                    "color": color, "alinear_texto": alinear,
                }),
            ),
        )
    }

    /// Rótulo gris pequeño.
    fn gris(&self, id: &str, dice: &str, x: f32, y: f32, alto: f32) -> Value {
        let muted = self.o.c("muted");
        self.izquierda((id, dice), (x, y, alto), (Letra::Cuerpo, 10.0, 0.4), &muted)
    }
}

/// La franja de arriba: azul con la pista mojada.
fn franja(o: &Obra, ancho: f32, alto: f32) -> Value {
    let mut franja = caja(
        "franja",
        cuadro(o, [1.0, 1.0, ancho - 2.0, alto], 8.0, "#2b2527"),
    );
    franja["estados"] = json!([{ "cuando": "mojada", "estilo": { "fondo": "#20334f" } }]);
    franja
}

/// La barra del agua y su relleno.
fn barra(o: &Obra, vertical: bool, x: f32, y: f32) -> [Value; 2] {
    let ancho = ancho_barra(vertical);
    [
        caja(
            "agua_hueco",
            cuadro(o, [x, y, ancho, ALTO_BARRA], 2.5, &alfa("#ffffff", 0.08)),
        ),
        json!({
            "tipo": "linea", "id": "agua_barra", "de": "agua_puntos",
            "vista": [ancho, ALTO_BARRA], "cerrada": true,
            "estilo": con(o.en(x, y, ancho, ALTO_BARRA), json!({ "fondo": "#4f8ef7" })),
        }),
    ]
}

fn fondo_del_paso(i: usize) -> String {
    alfa(if i == 0 { "#2a2426" } else { "#110f10" }, 0.98)
}

/// La tarjeta con datos.
fn tarjeta(o: &Obra, a: &Ajustes) -> Vec<Value> {
    let p = Pluma { o, ancho: 280.0 };
    let es = a.prefs.es();
    let tinta = o.c("text");
    let muted = o.c("muted");
    let gris = (Letra::Cuerpo, 10.0, 0.4);
    let cifras = (Letra::Cifras, 13.0, 0.0);
    let dice = |es_t: &'static str, en_t: &'static str| if es { es_t } else { en_t };
    let mut hijos = vec![
        franja(o, 280.0, 26.0),
        p.izquierda(
            ("estado", "{estado}"),
            (12.0, 6.0, 18.0),
            (Letra::Rotulo, 11.0, 0.5),
            &tinta,
        ),
        p.gris(
            "titulo",
            dice("TIEMPO EN PISTA", "TRACK WEATHER"),
            14.0,
            38.0,
            14.0,
        ),
        p.derecha(
            ("sesion", "{sesion}"),
            (116.0, 266.0, 38.0, 14.0),
            gris,
            &muted,
        ),
        p.izquierda(
            ("pista", "{pista}"),
            (14.0, 54.0, 34.0),
            (Letra::Rotulo, 32.0, 0.0),
            CLARO,
        ),
        p.gris("pista_rotulo", dice("PISTA", "TRACK"), 14.0, 92.0, 14.0),
        p.izquierda(
            ("aire", "{aire}"),
            (104.0, 62.0, 26.0),
            (Letra::Rotulo, 22.0, 0.0),
            &tinta,
        ),
        p.gris("aire_rotulo", dice("AIRE", "AIR"), 104.0, 92.0, 14.0),
        visible(
            json!({
                "tipo": "caja", "id": "rumbo",
                "estilo": con(o.en(193.0, 69.0, 20.0, 20.0), json!({
                    "radio": o.px(10.0),
                    "borde": { "ancho": o.px(1.0), "color": alfa("#ffffff", 0.12) },
                })),
            }),
            "con_flecha",
        ),
        json!({
            "tipo": "linea", "id": "flecha", "de": "flecha", "vista": [20, 20], "cerrada": true,
            "estilo": con(o.en(193.0, 69.0, 20.0, 20.0), json!({ "fondo": tinta })),
        }),
        p.derecha(
            ("viento", "{viento}"),
            (150.0, 266.0, 70.0, 18.0),
            cifras,
            &tinta,
        ),
        p.derecha(
            ("viento_rotulo", dice("VIENTO", "WIND")),
            (170.0, 266.0, 92.0, 14.0),
            gris,
            &muted,
        ),
        p.gris("agua_rotulo", dice("Pista", "Track"), 14.0, 116.0, 16.0),
    ];
    hijos.extend(barra(o, false, 56.0, 122.0));
    hijos.push(p.derecha(
        ("agua", "{agua}"),
        (200.0, 266.0, 116.0, 16.0),
        cifras,
        &tinta,
    ));
    for (i, paso) in PASOS.into_iter().enumerate() {
        #[allow(clippy::cast_precision_loss)] // Son cinco.
        let x = 14.0 + i as f32 * 50.4;
        let ahora = i == 0;
        hijos.push(json!({
            "tipo": "caja", "id": format!("paso_{i}"),
            "estilo": o.en(0.0, 0.0, 280.0, 210.0),
            "hijos": [
                caja("fondo", cuadro(o, [x, 142.0, 49.0, 58.0], 3.0, &fondo_del_paso(i))),
                caja("cielo", cuadro(o, [x + 18.0, 150.0, 13.0, 13.0], 6.5, &alfa("#ffffff", 0.06))),
                p.derecha(
                    ("lluvia", if ahora { "{lluvia}" } else { PLACEHOLDER }),
                    (x - 8.0, x + 32.5, 168.0, 14.0),
                    (Letra::Cifras, 11.0, 0.0),
                    &tinta,
                ),
                p.gris("cuando", if ahora { dice("Ahora", "Now") } else { paso }, x + 10.0, 183.0, 14.0),
            ],
        }));
    }
    hijos
}

/// La tarjeta sin simulador, sin tiempo o sin acceso.
fn espera(o: &Obra, a: &Ajustes) -> Vec<Value> {
    let p = Pluma { o, ancho: 280.0 };
    let es = a.prefs.es();
    let muted = o.c("muted");
    let gris = (Letra::Cuerpo, 11.0, 0.3);
    let mut hijos = vec![p.izquierda(
        (
            "espera_titulo",
            if es {
                "TIEMPO EN PISTA"
            } else {
                "TRACK WEATHER"
            },
        ),
        (14.0, 10.0, 18.0),
        gris,
        &muted,
    )];
    for (id, x, tamano, rotulo) in [
        ("pista", 14.0, 24.0, if es { "pista" } else { "track" }),
        ("aire", 104.0, 18.0, if es { "aire" } else { "air" }),
    ] {
        hijos.push(p.izquierda(
            (&format!("espera_{id}"), "--°"),
            (x, 36.0, 34.0),
            (Letra::Cifras, tamano, 0.0),
            "#5e5658",
        ));
        hijos.push(p.izquierda(
            (&format!("espera_{id}_rotulo"), rotulo),
            (x, 74.0, 14.0),
            gris,
            &muted,
        ));
    }
    hijos.push(caja(
        "espera_punto",
        cuadro(o, [14.0, 109.0, 7.0, 7.0], 3.5, &muted),
    ));
    for (i, y) in [(1, 102.0), (2, 118.0), (3, 134.0), (4, 150.0)] {
        let campo = format!("espera_{i}");
        hijos.push(p.izquierda(
            (&campo, &format!("{{{campo}}}")),
            (28.0, y, 20.0),
            gris,
            &muted,
        ));
    }
    hijos
}

/// La columna con datos (o con sus guiones).
fn columna(o: &Obra, a: &Ajustes) -> Vec<Value> {
    let p = Pluma { o, ancho: 132.0 };
    let es = a.prefs.es();
    let tinta = o.c("text");
    let dice = |es_t: &'static str, en_t: &'static str| if es { es_t } else { en_t };
    let mut hijos = vec![
        franja(o, 132.0, 22.0),
        p.izquierda(
            ("estado", "{estado}"),
            (12.0, 3.0, 18.0),
            (Letra::Rotulo, 11.0, 0.5),
            &tinta,
        ),
        p.gris("titulo", dice("TIEMPO", "WEATHER"), 12.0, 30.0, 18.0),
        p.izquierda(
            ("pista", "{pista}"),
            (12.0, 52.0, 40.0),
            (Letra::Rotulo, 40.0, 0.0),
            CLARO,
        ),
        p.gris("pista_rotulo", dice("PISTA", "TRACK"), 83.0, 68.0, 14.0),
    ];
    for (id, rotulo, y, tamano) in [
        ("aire", dice("AIRE", "AIR"), 98.0, 13.0),
        ("viento", dice("VIENTO", "WIND"), 122.0, 9.0),
        ("agua", dice("AGUA", "WATER"), 146.0, 13.0),
    ] {
        hijos.push(caja(
            &format!("{id}_raya"),
            cuadro(o, [12.0, y, 108.0, 1.0], 0.0, &alfa("#ffffff", 0.05)),
        ));
        hijos.push(p.gris(&format!("{id}_rotulo"), rotulo, 12.0, y + 3.0, 20.0));
        hijos.push(p.derecha(
            (id, &format!("{{{id}}}")),
            (52.0, 120.0, y + 3.0, 20.0),
            (Letra::Cifras, tamano, 0.0),
            &tinta,
        ));
    }
    hijos.extend(barra(o, true, 12.0, 174.0));
    for (i, paso) in PASOS.into_iter().enumerate() {
        #[allow(clippy::cast_precision_loss)] // Son cinco.
        let y = 189.0 + i as f32 * 47.5;
        let ahora = i == 0;
        hijos.push(json!({
            "tipo": "caja", "id": format!("paso_{i}"),
            "estilo": o.en(0.0, 0.0, 132.0, 440.0),
            "hijos": [
                caja("fondo", cuadro(o, [12.0, y, 108.0, 46.5], 3.0, &fondo_del_paso(i))),
                p.gris("cuando", if ahora { dice("Ahora", "Now") } else { paso }, 20.0, y + 15.0, 16.0),
                caja("cielo", cuadro(o, [64.0, y + 16.0, 14.0, 14.0], 7.0, &alfa("#ffffff", 0.06))),
                p.derecha(
                    ("lluvia", if ahora { "{lluvia}" } else { PLACEHOLDER }),
                    (72.0, 113.0, y + 15.0, 16.0),
                    (Letra::Cifras, 11.0, 0.0),
                    &tinta,
                ),
            ],
        }));
    }
    hijos
}

/// La columna sin acceso: el aviso, en líneas cortas.
fn columna_en_espera(o: &Obra) -> Vec<Value> {
    let p = Pluma { o, ancho: 132.0 };
    [(1, 180.0), (2, 196.0), (3, 212.0), (4, 228.0)]
        .into_iter()
        .map(|(i, y)| {
            let campo = format!("espera_{i}");
            p.linea(
                (&campo, &format!("{{{campo}}}")),
                (6.0, 126.0, y, 16.0),
                (Letra::Cuerpo, 11.0, 0.3),
                &o.c("muted"),
                "centro",
            )
        })
        .collect()
}

pub fn diseno(a: &Ajustes, zoom: f32) -> Diseno {
    let o = Obra::nueva(Tone::Neo, Accent::Red, zoom);
    let (ancho, alto) = medidas(a.vertical);
    let (datos, espera) = if a.vertical {
        (columna(&o, a), columna_en_espera(&o))
    } else {
        (tarjeta(&o, a), espera(&o, a))
    };
    let vista = |id: &str, hijos: Vec<Value>, cuando: &str| {
        visible(
            json!({
                "tipo": "caja", "id": id,
                "estilo": o.en(0.0, 0.0, ancho, alto), "hijos": hijos,
            }),
            cuando,
        )
    };
    let hijos = [
        vista("datos", datos, "!esperando"),
        vista("espera", espera, "esperando"),
    ];
    let mut panel = vantare::panel(&o, ancho, vec![o.seccion("cuerpo", alto, None, &hijos)]);
    // Aquí el dibujo llega hasta abajo: el margen final sobra.
    if let Some(secciones) = panel["hijos"].as_array_mut() {
        secciones.pop();
    }
    vantare::diseno(&o, ("tiempo", "tiempo/1"), &panel, json!({}), CONTRATO)
}
