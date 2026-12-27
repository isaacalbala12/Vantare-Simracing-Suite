//! El dibujo de `native/ui/src/fastest_lap/mod.rs`: panel de 480 × 104, tinte
//! del color del aviso, tiempo a la izquierda y mejora, sectores y vuelta a la
//! derecha.
use serde_json::{Value, json};
use vantare_domain::widget_settings::look::{Accent, Tone};

use super::modelo::TRANSICION_S;
use crate::comun::obra::{Diseno, Obra, alfa, caja, con, lineal, mapa, texto, visible};
use crate::comun::vantare;

pub const ANCHO: f32 = 480.0;
pub const ALTO: f32 = 104.0;
const CONTRATO: &str = include_str!("vuelta.modelo.json");
const MORADO: &str = "#b26bff";
const VERDE: &str = "#4ade80";
/// Donde acaba todo lo de la derecha.
const DERECHA: f32 = 464.0;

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

/// El título y la pastilla de la clase, que va detrás de lo que mida.
fn titulo(o: &Obra) -> Value {
    // La letra Rajdhani va un punto más abajo: dos más de línea.
    let baja = 2.0 * o.n("fonts.display_baseline");
    json!({
        "tipo": "caja", "id": "titulo_fila",
        "estilo": con(o.en(16.0, 12.0, 330.0, 20.0), json!({
            "direccion": "fila", "alinear": "inicio", "hueco": o.px(8.0),
        })),
        "hijos": [
            texto("titulo", "{titulo}", json!({
                "tipo": o.display(12.0, 1.6, 16.0 + baja), "color": "$color.tono.{tono}",
                "encoger": 0,
            })),
            visible(texto("clase", "{clase_texto}", json!({
                "tipo": o.display(10.0, 0.0, 14.0 + baja), "color": "#ffffff",
                "fondo": "$color.clase.{clase}", "radio": o.px(3.0),
                "alto": o.px(14.0), "max_ancho": o.px(104.0), "relleno": [0, o.px(6.0)],
                "encoger": 0,
            })), "con_clase"),
        ],
    })
}

/// Una línea pegada a la derecha.
fn derecha(
    o: &Obra,
    (id, dice): (&str, &str),
    (y, alto): (f32, f32),
    letra: Value,
    color: &str,
) -> Value {
    let mut estilo = con(
        o.en(340.0, y, DERECHA - 340.0, alto),
        json!({ "color": color, "alinear_texto": "fin" }),
    );
    estilo["tipo"] = letra;
    texto(id, dice, estilo)
}

fn sectores(o: &Obra) -> impl Iterator<Item = Value> {
    let o = *o;
    [371.0, 404.0, 437.0]
        .into_iter()
        .zip(1..)
        .flat_map(move |(x, i)| {
            let baja = o.n("fonts.display_baseline");
            let mut fondo = caja(
                &format!("sector_{i}"),
                cuadro(&o, [x, 55.0, 30.0, 16.0], 3.0, json!(alfa("#ffffff", 0.08))),
            );
            fondo["estados"] = json!([
                { "cuando": format!("sector_{i}=mejor"), "estilo": { "fondo": MORADO } },
                { "cuando": format!("sector_{i}=bien"), "estilo": { "fondo": "#22c55e" } },
            ]);
            let rotulo = texto(
                &format!("sector_{i}_rotulo"),
                &format!("S{i}"),
                con(
                    o.en(x + 8.0, 55.0 + baja, 22.0, 16.0),
                    json!({ "tipo": o.display(10.0, 1.0, 16.0), "color": o.c("text") }),
                ),
            );
            [fondo, rotulo]
        })
}

fn cuerpo(o: &Obra) -> Vec<Value> {
    let baja = o.n("fonts.display_baseline");
    let muted = o.c("muted");
    let tinte = |color: &str| lineal(90.0, &alfa(color, 0.26), &alfa(color, 0.0));
    let mut fondo = caja(
        "tinte",
        cuadro(o, [1.0, 1.0, 280.0, 102.0], 9.0, tinte(MORADO)),
    );
    fondo["estados"] = json!([{ "cuando": "tono=personal", "estilo": { "fondo": tinte(VERDE) } }]);
    let mut hijos = vec![
        fondo,
        titulo(o),
        texto(
            "tiempo",
            "{tiempo}",
            con(
                o.en(16.0, 30.0 + baja, 320.0, 40.0),
                json!({ "tipo": o.display(40.0, 0.5, 40.0), "color": "#faf7f7" }),
            ),
        ),
        texto(
            "piloto",
            "{piloto}",
            con(
                o.en(16.0, 74.0, 320.0, 16.0),
                json!({ "tipo": o.cuerpo(12.0, 16.0), "color": "#c9c0c2" }),
            ),
        ),
        derecha(
            o,
            ("mejora", "{mejora}"),
            (12.0 + baja, 22.0),
            o.display(22.0, 0.0, 22.0),
            "$color.tono.{tono}",
        ),
        derecha(
            o,
            ("anterior", "{anterior}"),
            (32.0, 14.0),
            o.mono(10.0, 14.0),
            &muted,
        ),
        derecha(
            o,
            ("vuelta", "{vuelta}"),
            (76.0, 14.0),
            o.mono(10.0, 14.0),
            &muted,
        ),
    ];
    hijos.extend(sectores(o));
    hijos
}

pub fn diseno(zoom: f32) -> Diseno {
    let o = Obra::nueva(Tone::Neo, Accent::Red, zoom);
    let vista = |id: &str, hijos: Vec<Value>, cuando: &str| {
        visible(
            json!({
                "tipo": "caja", "id": id,
                "estilo": o.en(0.0, 0.0, ANCHO, ALTO), "hijos": hijos,
            }),
            cuando,
        )
    };
    let aviso = texto(
        "aviso",
        "{aviso}",
        con(
            o.en(12.0, 44.0, ANCHO - 24.0, 16.0),
            json!({ "tipo": o.cuerpo(12.0, 16.0), "color": o.c("text"), "alinear_texto": "centro" }),
        ),
    );
    let hijos = [
        vista("letrero", cuerpo(&o), "!con_aviso"),
        vista("sin_datos", vec![aviso], "con_aviso"),
    ];
    let mut panel = vantare::panel(&o, ANCHO, vec![o.seccion("cuerpo", ALTO, None, &hijos)]);
    // Aquí el dibujo llega hasta abajo: el margen final sobra.
    if let Some(secciones) = panel["hijos"].as_array_mut() {
        secciones.pop();
    }
    // El fundido va en la opacidad y no en `entrada`: una ventana rehecha con el
    // aviso puesto no lo vuelve a hacer entrar.
    let raiz = json!({
        "tipo": "caja", "id": "todo", "estilo": { "ancho": o.px(ANCHO) },
        "hijos": [{
            "tipo": "caja", "id": "aviso_entero", "capa": true,
            "estilo": { "ancho": o.px(ANCHO), "opacidad": 0 },
            "estados": [{ "cuando": "a_la_vista", "estilo": { "opacidad": 1 } }],
            "transiciones": { "opacidad": {
                "duracion": TRANSICION_S * 1000.0, "curva": [0, 0, 0.58, 1],
            } },
            "hijos": [panel],
        }],
    });
    let tonos = mapa(&[("clase", MORADO.to_owned()), ("personal", VERDE.to_owned())]);
    vantare::diseno(
        &o,
        ("vuelta", "vuelta/1"),
        &raiz,
        json!({ "tono": tonos }),
        CONTRATO,
    )
}
