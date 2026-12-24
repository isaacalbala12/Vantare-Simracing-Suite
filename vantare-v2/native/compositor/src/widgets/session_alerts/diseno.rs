//! El dibujo de `native/ui/src/session_alerts/paint.rs`: panel de 480 × 88 con
//! su franja, o una columna de cuentas atrás de 210 × 36.
use serde_json::{Value, json};
use vantare_domain::widget_settings::look::{Accent, Tone};

use super::modelo::{Ajustes, TRANSICION_MS};
use crate::comun::obra::{Diseno, Obra, PAUSA, alfa, con, lineal, mapa, texto, visible};
use crate::comun::vantare;

const ANCHO: f32 = 480.0;
const ALTO: f32 = 88.0;
/// Una cuenta atrás pequeña y el hueco hasta la siguiente.
const CUENTA: (f32, f32) = (210.0, 36.0);
const HUECO: f32 = 8.0;
const AVISOS: &str = include_str!("avisos.modelo.json");
const CUENTAS: &str = include_str!("cuentas.modelo.json");
const CLARO: &str = "#faf7f7";

fn escala(a: &Ajustes) -> f32 {
    match a.s.mini_size.as_str() {
        "s" => 0.85,
        "l" => 1.25,
        _ => 1.0,
    }
}

pub fn medidas(a: &Ajustes) -> (f32, f32) {
    if !a.pequeno() {
        return (ANCHO, ALTO);
    }
    let (cuantas, escala) = (f32::from(a.s.mini_limit), escala(a));
    (
        CUENTA.0 * escala,
        (CUENTA.1 * cuantas + HUECO * (cuantas - 1.0)) * escala,
    )
}

/// El panel con el aspecto elegido y el radio que le toca.
fn vestir(o: &Obra, a: &Ajustes, panel: &mut Value) -> f32 {
    let nada = "#00000000";
    let sombra = |y: f32, desenfoque: f32, fuerza: f32| {
        json!({ "sombra": {
            "color": alfa(&o.c("shadow"), fuerza),
            "desenfoque": o.px(desenfoque), "x": 0, "y": o.px(y),
        }})
    };
    let (arriba, abajo, borde, radio, sombra) = match a.s.style.as_str() {
        "carmin" => (
            alfa("#341018", 0.96),
            alfa("#14080c", 0.96),
            alfa(&o.acento(), 0.30),
            6.0,
            Some(sombra(12.0, 28.0, 0.5)),
        ),
        "limpio" => {
            let liso = alfa("#080809", 0.82);
            (liso.clone(), liso, nada.into(), 4.0, None)
        }
        "transparente" => (nada.into(), nada.into(), nada.into(), o.var("radius"), None),
        // Neo: el panel de todos, tal cual.
        _ => return o.var("radius"),
    };
    let estilo = &mut panel["estilo"];
    estilo["fondo"] = lineal(180.0, &arriba, &abajo);
    estilo["borde"]["color"] = json!(borde);
    estilo["radio"] = json!(o.px(radio));
    match sombra {
        Some(sombra) => estilo["sombra"] = sombra,
        None => {
            if let Some(estilo) = estilo.as_object_mut() {
                estilo.remove("sombra");
            }
        }
    }
    radio
}

/// Un texto; sin panel lleva debajo su sombra, para leerse sobre el cielo.
fn suelto(
    o: &Obra,
    a: &Ajustes,
    (id, dice): (&str, &str),
    [x, y, ancho, alto]: [f32; 4],
    estilo: &Value,
) -> Vec<Value> {
    let en = |id: &str, dy: f32| {
        let mut nodo = texto(id, dice, con(o.en(x, y + dy, ancho, alto), estilo.clone()));
        if dy > 0.0 {
            nodo["estilo"]["color"] = json!(alfa("#000000", 0.9));
        }
        nodo
    };
    let mut copias = Vec::new();
    if a.s.style == "transparente" {
        copias.push(en(&format!("{id}_sombra"), 1.0));
    }
    copias.push(en(id, 0.0));
    copias
}

/// La franja de arriba: qué aviso es y de qué sesión.
fn franja(o: &Obra, radio: f32) -> Value {
    let alto = o.g("banner_height");
    let margen = o.var("padding_x");
    let sitio = |baja: f32| o.en(margen, baja, ANCHO - 2.0 * margen, alto);
    let color = "$color.franja_texto.{tono}";
    let radio = o.px((radio - 1.0).max(0.0));
    json!({
        "tipo": "caja", "id": "franja",
        "estilo": con(o.en(0.0, 0.0, ANCHO, alto), json!({
            "fondo": "$color.franja.{tono}", "radio": [radio, radio, 0, 0],
        })),
        "hijos": [
            texto("contexto", "{contexto}", con(sitio(0.0), json!({
                "tipo": o.mono(o.n("fonts.mono_small"), alto),
                "color": color, "alinear_texto": "fin",
            }))),
            texto("franja_titulo", "{franja}", con(sitio(o.n("fonts.display_baseline")), json!({
                "tipo": o.display(o.n("fonts.banner"), o.n("fonts.banner_tracking"), alto),
                "color": color,
            }))),
        ],
    })
}

fn letrero(o: &Obra, a: &Ajustes, radio: f32) -> Vec<Value> {
    let baja = o.n("fonts.display_baseline");
    let mut hijos = vec![franja(o, radio)];
    let mut titulo = suelto(
        o,
        a,
        ("titulo", "{titulo}"),
        [14.0, 31.0 + baja, 340.0, 24.0],
        &json!({ "tipo": o.display(20.0, 1.4, 24.0), "color": CLARO }),
    );
    if let Some(titulo) = titulo.last_mut() {
        titulo["estados"] =
            json!([{ "cuando": "tono=estudio", "estilo": { "color": o.c("text") } }]);
    }
    hijos.extend(titulo);
    hijos.extend(suelto(
        o,
        a,
        ("detalle", "{detalle}"),
        [14.0, 57.0, 338.0, 16.0],
        &json!({ "tipo": o.cuerpo(12.0, 16.0), "color": o.c("header_em") }),
    ));
    hijos.extend(suelto(
        o,
        a,
        ("valor", "{valor}"),
        [340.0, 27.0 + baja, 126.0, 38.0],
        &json!({
            "tipo": o.display(o.n("delta.big"), 0.0, 38.0),
            "color": o.c("text"), "alinear_texto": "fin",
        }),
    ));
    hijos.extend(suelto(
        o,
        a,
        ("rotulo", "{rotulo}"),
        [340.0, 64.0, 126.0, 12.0],
        &json!({
            "tipo": o.mono(10.0, 12.0), "color": o.c("muted"), "alinear_texto": "fin",
        }),
    ));
    hijos
}

fn aviso(o: &Obra, a: &Ajustes) -> Diseno {
    let vista = |id: &str, hijos: Vec<Value>, cuando: &str| {
        visible(
            json!({
                "tipo": "caja", "id": id,
                "estilo": o.en(0.0, 0.0, ANCHO, ALTO), "hijos": hijos,
            }),
            cuando,
        )
    };
    let sin_datos = suelto(
        o,
        a,
        ("aviso", "{aviso}"),
        [12.0, 36.0, ANCHO - 24.0, 16.0],
        &json!({ "tipo": o.cuerpo(12.0, 16.0), "color": o.c("text"), "alinear_texto": "centro" }),
    );
    let mut panel = vantare::panel(o, ANCHO, Vec::new());
    let radio = vestir(o, a, &mut panel);
    let hijos = [
        vista("letrero", letrero(o, a, radio), "!con_aviso"),
        vista("sin_datos", sin_datos, "con_aviso"),
    ];
    if let Some(secciones) = panel["hijos"].as_array_mut() {
        // Aquí el dibujo llega hasta abajo: el margen final sobra.
        secciones.pop();
        secciones.insert(0, o.seccion("cuerpo", ALTO, None, &hijos));
    }
    // El fundido va en la opacidad y no en `entrada`: una ventana rehecha con el
    // aviso puesto no lo vuelve a hacer entrar.
    let raiz = json!({
        "tipo": "caja", "id": "todo", "estilo": { "ancho": o.px(ANCHO) },
        "hijos": [{
            "tipo": "caja", "id": "aviso_entero", "capa": true,
            "estilo": { "ancho": o.px(ANCHO), "opacidad": 0 },
            "estados": [{ "cuando": "a_la_vista", "estilo": { "opacidad": 1 } }],
            "transiciones": { "opacidad": { "duracion": TRANSICION_MS, "curva": "lineal" } },
            "hijos": [panel],
        }],
    });
    let colores = json!({
        "franja": mapa(&[
            ("suave", o.c("fcy_fill")),
            ("final", o.color("fuel.low_fill")),
            ("terminada", o.c("final_fill")),
            ("estudio", o.c("stops_fill")),
        ]),
        "franja_texto": mapa(&[
            ("suave", o.c("fcy_text")),
            ("final", o.color("fuel.low_text")),
            ("terminada", o.c("final_text")),
            ("estudio", o.c("text")),
        ]),
    });
    vantare::diseno(o, ("avisos", "avisos/1"), &raiz, colores, AVISOS)
}

fn cuentas(o: &Obra, a: &Ajustes) -> Diseno {
    let escala = escala(a);
    let e = |v: f32| v * escala;
    let (ancho, alto) = (e(CUENTA.0), e(CUENTA.1));
    let baja = o.n("fonts.display_baseline");
    let mut panel = vantare::panel(o, ancho, Vec::new());
    vestir(o, a, &mut panel);
    panel["estilo"]["alto"] = json!(o.px(alto));
    let mut dentro = suelto(
        o,
        a,
        ("rotulo", "{c.rotulo}"),
        [e(16.0), 0.0, e(104.0), alto],
        &json!({
            "tipo": o.fuente("Inter", 400, o.n("delta.pill_label") * escala, 0.3, alto),
            "color": o.c("muted"),
        }),
    );
    let mut valor = suelto(
        o,
        a,
        ("valor", "{c.valor}"),
        [e(120.0), baja, e(74.0), alto],
        &json!({
            "tipo": o.display(o.n("delta.pill_value") * escala, 0.3, alto),
            "color": o.c("yellow"), "alinear_texto": "fin",
        }),
    );
    if let Some(valor) = valor.last_mut() {
        valor["estados"] = json!([{ "cuando": "c.final", "estilo": { "color": o.c("loss") } }]);
    }
    dentro.extend(valor);
    panel["hijos"] = Value::Array(dentro);
    let lista = json!({
        "tipo": "lista", "id": "cuentas", "de": "cuentas", "como": "c", "clave": "id",
        "estilo": { "direccion": "columna", "hueco": o.px(e(HUECO)) },
        "plantilla": {
            "tipo": "caja", "id": "cuenta",
            "estilo": { "ancho": o.px(ancho), "alto": o.px(alto) },
            "hijos": [panel],
        },
    });
    let pausa = visible(
        json!({
            "tipo": "caja", "id": "pausa_franja",
            "estilo": {
                "ancho": o.px(ancho), "alto": o.px(PAUSA - 2.0), "fondo": alfa("#101113", 0.95),
                "radio": o.px(4.0),
            },
            "hijos": [texto("pausa_texto", "{pausa_texto}", con(
                o.en(8.0, 0.0, ancho - 16.0, PAUSA - 2.0),
                json!({ "tipo": o.fuente("Inter", 600, 11.0, 0.02, PAUSA - 2.0), "color": "#ffffff" }),
            ))],
        }),
        "pausa",
    );
    let raiz = json!({
        "tipo": "caja", "id": "todo",
        "estilo": { "ancho": o.px(ancho), "direccion": "columna" },
        "hijos": [lista, pausa],
    });
    vantare::diseno(o, ("cuentas", "cuentas/1"), &raiz, json!({}), CUENTAS)
}

pub fn diseno(a: &Ajustes, zoom: f32) -> Diseno {
    let o = Obra::nueva(Tone::Neo, Accent::Red, zoom);
    if a.pequeno() {
        cuentas(&o, a)
    } else {
        aviso(&o, a)
    }
}
