//! Aspecto Eficiencia: modelo y receta con la geometría de
//! `native/ui/src/relative/eficiencia.rs` (470 × 277 con ±3, filas de 29).

use serde_json::{Value, json};
use vantare_domain::format::{Language, waiting_text};
use vantare_domain::relative::{Row, Side};
use vantare_domain::{Snapshot, SourceState};

use super::diseno::{Diseno, Tokenizador, caja, con, mapa, texto, visible};
use super::modelo::{Ajustes, tablero};

pub const ANCHO: f32 = 470.0;
const ALTO: f32 = 277.0;
const FILA: f32 = 29.0;
const BANDA: f32 = 36.0;
const PIE: f32 = 38.0;
const ESTADO: f32 = 38.0;
const PAUSA: f32 = 22.0;
/// Columnas fijas (`EDGES`) cuando el usuario no ha configurado otras.
const BORDES: [f32; 7] = [0.0, 30.0, 38.0, 68.0, 300.0, 364.0, 470.0];
const TINTA: &str = "#f5f5f5";
const APAGADO: &str = "#b9b9bd";

pub fn alto(a: &Ajustes) -> f32 {
    ALTO + (a.huecos() as f32 - 7.0) * FILA
}

pub fn modelo(foto: &Snapshot, a: &Ajustes) -> Value {
    let board = tablero(foto, a);
    let es = a.prefs.language == Language::Es;
    let filas: Vec<Value> = if board.slots.iter().all(Option::is_none) {
        Vec::new()
    } else {
        let ultima = board.slots.len() - 1;
        board
            .slots
            .iter()
            .enumerate()
            .map(|(i, fila)| fila_de(fila.as_deref(), i, i < ultima, a))
            .collect()
    };
    let sesion = [&board.session, &board.remaining]
        .into_iter()
        .filter(|v| !v.is_empty())
        .map(String::as_str)
        .collect::<Vec<_>>()
        .join(" ");
    let estado = board.status.clone().unwrap_or_default();
    let celdas: Vec<Value> = board
        .footer_cells
        .iter()
        .map(|c| json!({ "id": c.id, "etiqueta": c.label, "valor": c.value }))
        .collect();
    let vacia = filas.is_empty() && estado.is_empty();
    let pie = (celdas.is_empty() || !estado.is_empty())
        && [&sesion, &board.air, &board.track_temperature, &board.wind]
            .iter()
            .any(|v| !v.is_empty());
    json!({
        "en_garaje": false,
        "pausa": false,
        "pausa_texto": "",
        "hay_meta": !board.track.is_empty() || !board.player_badge.is_empty(),
        "pista": board.track,
        "pista_viejo": board.header_stale.track,
        "insignia": board.player_badge,
        "insignia_viejo": board.header_stale.player_badge,
        "hay_estado": !estado.is_empty() && board.source_state != SourceState::Live,
        "estado": estado,
        "mensaje": if vacia { if es { "SIN DATOS" } else { "NO DATA" } } else { "" },
        "filas": filas,
        "hay_pie": pie,
        "hay_celdas": !celdas.is_empty() && estado.is_empty(),
        "celdas": celdas,
        "hay_sesion": !sesion.is_empty(),
        "sesion": sesion,
        "hay_aire": !board.air.is_empty(),
        "aire": board.air,
        "hay_temperatura": !board.track_temperature.is_empty(),
        "temperatura": board.track_temperature,
        "hay_viento": !board.wind.is_empty(),
        "viento": board.wind,
    })
}

/// Sin datos o sin acceso: el panel con un texto.
pub fn modelo_de_texto(mensaje: &str, a: &Ajustes) -> Value {
    let mut m = modelo(&Snapshot::default(), a);
    let espera = mensaje == waiting_text(a.prefs.language, false);
    if !espera {
        m["mensaje"] = json!(mensaje);
    }
    m
}

fn fila_de(fila: Option<&Row>, indice: usize, raya: bool, a: &Ajustes) -> Value {
    let Some(fila) = fila else {
        return json!({
            "id": format!("hueco-{indice}"), "vacio": true, "raya": false,
            "posicion": "", "posicion_larga": false, "dorsal": "", "piloto": "", "vueltas": "", "gap": "",
            "mejor": "", "ultima": "", "clase": "ninguna", "resalte": "ninguno",
            "jugador": false, "con_vueltas": false, "lado": "", "boxes": false, "trafico": false,
            "posicion_viejo": false, "gap_viejo": false, "mejor_viejo": false, "ultima_viejo": false,
        });
    };
    let jugador = fila.side == Side::Player;
    let delta = fila.lap_delta.filter(|n| *n != 0 && !jugador);
    let vueltas = delta.map_or_else(String::new, |n| {
        format!(
            "{}{} {}",
            if n > 0 { "+" } else { "−" },
            n.unsigned_abs(),
            if a.prefs.language == Language::Es {
                "V"
            } else {
                "L"
            }
        )
    });
    json!({
        "id": fila.id.0.to_string(),
        "vacio": false,
        "raya": raya,
        "posicion": fila.position.as_ref(),
        "posicion_larga": fila.position.chars().count() > 2,
        "dorsal": fila.number,
        "piloto": a.nombre_eficiencia(&fila.driver),
        "con_vueltas": delta.is_some(),
        "vueltas": vueltas,
        "gap": fila.gap.as_ref(),
        "mejor": fila.best_lap.as_ref(),
        "ultima": fila.last_lap.as_ref(),
        "clase": match fila.class.to_uppercase().as_str() {
            "HYPERCAR" => "hyper",
            "LMP2" => "lmp2",
            "LMP3" => "lmp3",
            "GT3" | "LMGT3" => "gt3",
            _ => "otra",
        },
        "resalte": if jugador { "jugador" } else { "ninguno" },
        "jugador": jugador,
        "lado": match fila.side {
            Side::Ahead => "delante",
            Side::Player => "jugador",
            Side::Behind => "detras",
        },
        "boxes": false,
        "trafico": false,
        "posicion_viejo": fila.position_stale,
        "gap_viejo": fila.gap_stale,
        "mejor_viejo": fila.best_lap_stale,
        "ultima_viejo": fila.last_lap_stale,
    })
}

/// Columna pintada: métrica, caja y alineación.
struct Columna {
    metrica: String,
    x: f32,
    ancho: f32,
    alinear: &'static str,
    marca: bool,
}

fn columnas(a: &Ajustes) -> Vec<Columna> {
    let Some(configuradas) = &a.columnas_eficiencia else {
        // Posición centrada con su marca de clase, dorsal, piloto, gap y mejor.
        let c = |metrica: &str, i: usize, alinear, marca| Columna {
            metrica: metrica.to_owned(),
            x: BORDES[i],
            ancho: BORDES[i + 1] - BORDES[i],
            alinear,
            marca,
        };
        return vec![
            c("position", 0, "centro", true),
            c("carNumber", 2, "centro", false),
            c("driverName", 3, "inicio", false),
            c("gap", 4, "fin", false),
            c("bestLap", 5, "fin", false),
        ];
    };
    let ancho = |c: &(String, String, Option<String>)| match c.1.as_str() {
        "xs" => 20.0,
        "sm" => 36.0,
        "md" => 60.0,
        "lg" => 90.0,
        _ => match c.0.as_str() {
            "position" => 24.0,
            "class" => 6.0,
            "carNumber" => 28.0,
            "driverName" => 120.0,
            "gap" => 48.0,
            _ => 62.0,
        },
    };
    let total = configuradas.iter().map(&ancho).sum::<f32>().max(1.0);
    let hay = |m: &str| configuradas.iter().any(|c| c.0 == m);
    let mut x = 0.0;
    configuradas
        .iter()
        .map(|c| {
            let w = ancho(c) / total * ANCHO;
            let metrica = c.0.as_str();
            let alinear = match c.2.as_deref() {
                Some("left") => "inicio",
                Some("center") => "centro",
                None if metrica == "driverName" => "inicio",
                None if matches!(metrica, "position" | "class" | "carNumber") => "centro",
                Some(_) | None => "fin",
            };
            let columna = Columna {
                metrica: c.0.clone(),
                x,
                ancho: w,
                alinear,
                marca: (metrica == "class" && !hay("position"))
                    || (metrica == "position" && hay("class")),
            };
            x += w;
            columna
        })
        .collect()
}

pub fn diseno(a: &Ajustes, z: f32) -> Diseno {
    let px = |v: f32| v * z;
    let fuente = |peso: u16, tamano: f32, tracking: f32, linea: f32| {
        json!({
            "familia": "Inter", "peso": peso, "tamano": px(tamano),
            "interletra": px(tracking * tamano), "interlinea": px(linea),
            "tabulares": true, "mayusculas": false,
        })
    };
    let en = |x: f32, y: f32, ancho: f32, alto: f32| {
        json!({
            "posicion": "absoluta", "izquierda": px(x), "arriba": px(y),
            "ancho": px(ancho), "alto": px(alto),
        })
    };
    let es = a.prefs.language == Language::Es;
    let alto = alto(a);
    let filas_alto = ((alto - PIE - BANDA) / a.huecos() as f32).min(FILA);
    let cabecera = visible(
        json!({
            "tipo": "caja", "id": "cabecera",
            "estilo": en(0.0, 0.0, ANCHO, BANDA),
            "hijos": [
                caja("cabecera_raya", con(en(0.0, BANDA - 1.0, ANCHO, 1.0), json!({ "fondo": "#f5f5f51a" }))),
                {
                    "tipo": "caja", "id": "pista",
                    "estilo": con(en(12.0, 0.0, 330.0, BANDA), json!({ "direccion": "fila", "alinear": "centro", "hueco": px(6.0) })),
                    "hijos": [
                        texto("pista_etiqueta", if es { "PISTA" } else { "TRACK" }, json!({ "tipo": fuente(600, 11.0, 0.1, BANDA), "color": APAGADO, "encoger": 0, "y": px(1.0) })),
                        {
                            "tipo": "texto", "id": "pista_nombre", "texto": "{pista}",
                            "estilo": { "tipo": fuente(650, 14.0, -0.01, BANDA), "color": TINTA, "encoger": 1 },
                            "estados": [{ "cuando": "pista_viejo", "estilo": { "color": "#f5f5f599" } }],
                        },
                    ],
                },
                {
                    "tipo": "texto", "id": "insignia", "texto": "{insignia}",
                    "estilo": con(en(ANCHO - 132.0, 0.0, 120.0, BANDA), json!({ "tipo": fuente(650, 14.0, -0.01, BANDA), "color": TINTA, "alinear_texto": "fin" })),
                    "estados": [{ "cuando": "insignia_viejo", "estilo": { "color": "#f5f5f599" } }],
                },
            ],
        }),
        "hay_meta",
    );
    let seccion = |id: &str, base: f32, cuando: &str, otro: f32, hijos: Vec<Value>| {
        json!({
            "tipo": "caja", "id": id, "estilo": { "alto": px(base) },
            "estados": [{ "cuando": cuando, "estilo": { "alto": px(otro) } }],
            "hijos": hijos,
        })
    };

    let mut celdas = vec![
        json!({
            "tipo": "caja", "id": "resalte",
            "estilo": con(en(0.0, 0.0, ANCHO, filas_alto), json!({ "fondo": "#bfc2ca00" })),
            "transiciones": { "fondo": "$mov.resalte" },
            "estados": [
                { "cuando": "fila.resalte=jugador", "estilo": { "fondo": "#bfc2ca3b" } },
                { "cuando": "fila.resalte=gana", "estilo": { "fondo": "#7fb68624" } },
                { "cuando": "fila.resalte=pierde", "estilo": { "fondo": "#d9536024" } },
            ],
        }),
        json!({
            "tipo": "caja", "id": "raya",
            "estilo": en(0.0, filas_alto - 1.0, ANCHO, 1.0),
            "estados": [
                { "cuando": "fila.raya", "estilo": { "fondo": "#f5f5f51a" } },
                { "cuando": "fila.jugador", "estilo": { "fondo": "#ffffff14" } },
            ],
        }),
    ];
    // El tablero de columnas configurables usa solo el fondo plano.
    if a.columnas_eficiencia.is_none() {
        celdas.splice(
            1..1,
            [
                json!({
                    "tipo": "caja", "id": "degradado_jugador",
                    "estilo": en(0.0, 0.0, ANCHO, filas_alto),
                    "estados": [{ "cuando": "fila.jugador", "estilo": {
                        "fondo": { "lineal": { "angulo": 180,
                            "paradas": [["#ffffff0a", 0], ["#ffffff00", 0.6]] } },
                    } }],
                }),
                json!({
                    "tipo": "caja", "id": "raya_superior_jugador",
                    "estilo": en(0.0, 0.0, ANCHO, 1.0),
                    "estados": [{ "cuando": "fila.jugador", "estilo": { "fondo": "#ffffff21" } }],
                }),
            ],
        );
    }
    for columna in columnas(a) {
        let Columna {
            metrica,
            x,
            ancho,
            alinear,
            marca,
        } = columna;
        if marca {
            let x_marca = if a.columnas_eficiencia.is_none() {
                x + ancho / 2.0 + 9.0
            } else {
                x + ancho - 4.0
            };
            celdas.push(caja(
                &format!("marca_{metrica}"),
                con(
                    en(x_marca, ((filas_alto - 14.0) / 2.0).round(), 3.0, 14.0),
                    json!({ "fondo": "$color.clase.{fila.clase}" }),
                ),
            ));
        }
        let fija = a.columnas_eficiencia.is_none();
        let (campo, viejo, peso, tamano, color) = match metrica.as_str() {
            "position" => (
                "posicion",
                Some("posicion_viejo"),
                600,
                13.0,
                if fija { "#b9bbc1" } else { TINTA },
            ),
            "carNumber" => (
                "dorsal",
                None,
                600,
                if fija { 11.0 } else { 13.0 },
                if fija { "#a5a5ab" } else { TINTA },
            ),
            "driverName" => ("piloto", None, 700, 14.0, TINTA),
            "gap" => (
                "gap",
                Some("gap_viejo"),
                if fija { 650 } else { 600 },
                16.0,
                TINTA,
            ),
            "bestLap" => (
                "mejor",
                Some("mejor_viejo"),
                600,
                13.0,
                if fija { "#e6e5e9" } else { TINTA },
            ),
            "lastLap" => ("ultima", Some("ultima_viejo"), 600, 13.0, TINTA),
            _ => continue,
        };
        // La posición por defecto va en su hueco de dos cifras, antes de la marca.
        let (cx, cw) = if fija && campo == "posicion" {
            (x + (ancho - 24.0) / 2.0, 17.0)
        } else {
            match alinear {
                "inicio" => (x, ancho - 10.0),
                "centro" => (x, ancho),
                _ => (x, ancho - 6.0),
            }
        };
        let mut celda = texto(
            &format!("c_{campo}"),
            &format!("{{fila.{campo}}}"),
            con(
                en(cx, 0.0, cw, filas_alto),
                json!({ "tipo": fuente(peso, tamano, if campo == "piloto" { -0.025 } else { -0.02 }, filas_alto), "color": color, "alinear_texto": alinear }),
            ),
        );
        let mut estados = Vec::new();
        if let Some(viejo) = viejo {
            estados.push(json!({ "cuando": format!("fila.{viejo}"), "estilo": { "color": format!("{color}99") } }));
        }
        if campo == "piloto" {
            estados.push(
                json!({ "cuando": "fila.con_vueltas", "estilo": { "ancho": px(cw - 37.0) } }),
            );
        }
        if campo == "posicion" && fija {
            estados.push(json!({ "cuando": "fila.jugador", "estilo": { "color": "#ffffff" } }));
        }
        if campo == "posicion" {
            // Tres cifras: más pequeña y, en el hueco fijo, hasta la marca.
            let mut larga = json!({ "tipo": fuente(peso, 10.0, -0.02, filas_alto) });
            if fija {
                larga["izquierda"] = json!(px(x));
                larga["ancho"] = json!(px(ancho / 2.0 + 9.0));
            }
            estados.push(json!({ "cuando": "fila.posicion_larga", "estilo": larga }));
        }
        celda["estados"] = json!(estados);
        celdas.push(celda);
        if campo == "piloto" {
            // Un solo nodo (la plantilla de fila tiene tope), anclado por la derecha.
            let mut distintivo = texto(
                "vueltas",
                "{fila.vueltas}",
                json!({
                    "posicion": "absoluta", "derecha": px(ANCHO - (x + ancho - 10.0)),
                    "arriba": px(((filas_alto - 14.0) / 2.0).round()), "alto": px(14.0),
                    "relleno": [0, px(5.0)], "radio": px(3.0),
                    // Línea de 12: deja la base a 17 del borde de la fila.
                    "tipo": fuente(650, 8.0, 0.01, 12.0), "color": "#c6c6cb",
                }),
            );
            distintivo["estados"] = json!([{ "cuando": "fila.con_vueltas", "estilo": { "borde": { "ancho": px(1.0), "color": "#f5f5f529" } } }]);
            celdas.push(distintivo);
        }
    }
    let filas = json!({
        "tipo": "lista", "id": "filas", "de": "filas", "como": "fila", "clave": "id",
        "movimiento": "$mov.desliza",
        "entrada": { "desde": { "opacidad": 0 }, "transicion": "$mov.fila" },
        "salida": { "hacia": { "opacidad": 0 }, "transicion": "$mov.fila" },
        "plantilla": {
            "tipo": "caja", "id": "fila", "capa": true,
            "estilo": { "ancho": px(ANCHO), "alto": px(filas_alto) },
            "hijos": celdas,
        },
    });
    let mut mensaje = texto(
        "mensaje",
        "{mensaje}",
        con(
            en(12.0, BANDA + 9.0, ANCHO - 24.0, 18.0),
            json!({ "tipo": fuente(600, 12.0, 0.0, 18.0), "color": APAGADO }),
        ),
    );
    mensaje["estados"] = json!([{ "cuando": "!hay_meta", "estilo": { "arriba": px(9.0) } }]);
    let par = |id: &str, etiqueta: &str, campo: &str, hay: &str| {
        let mut hijos = Vec::new();
        if !etiqueta.is_empty() {
            hijos.push(texto(
                &format!("{id}_e"),
                etiqueta,
                json!({ "tipo": fuente(600, 11.0, 0.1, BANDA), "color": APAGADO, "encoger": 0, "y": px(1.0) }),
            ));
        }
        hijos.push(texto(
            &format!("{id}_v"),
            &format!("{{{campo}}}"),
            json!({ "tipo": fuente(650, 14.0, -0.01, BANDA), "color": TINTA, "encoger": 0 }),
        ));
        json!({
            "tipo": "caja", "id": id,
            "estilo": { "direccion": "fila", "hueco": px(6.0), "alto": px(BANDA), "encoger": 0 },
            // Sin dato sale del flujo y no deja hueco.
            "estados": [{ "cuando": format!("!{hay}"), "estilo": { "posicion": "absoluta" } }],
            "hijos": hijos,
        })
    };
    let fila_pie = |id: &str, hueco: f32, hijos: Value| {
        json!({
            "tipo": "caja", "id": id,
            "estilo": con(en(0.0, 0.0, ANCHO, BANDA), json!({ "direccion": "fila", "justificar": "centro", "alinear": "centro", "hueco": px(hueco) })),
            "hijos": hijos,
        })
    };
    let campos = visible(
        fila_pie(
            "campos",
            16.0,
            json!([
                par("sesion", "", "sesion", "hay_sesion"),
                par("aire", if es { "AIRE" } else { "AIR" }, "aire", "hay_aire"),
                par(
                    "temperatura",
                    if es { "PISTA" } else { "TRACK" },
                    "temperatura",
                    "hay_temperatura"
                ),
                par(
                    "viento",
                    if es { "VIENTO" } else { "WIND" },
                    "viento",
                    "hay_viento"
                ),
            ]),
        ),
        "hay_pie",
    );
    let elegidas = visible(
        fila_pie(
            "elegidas",
            14.0,
            json!([{
                "tipo": "lista", "id": "celdas", "de": "celdas", "como": "celda", "clave": "id",
                "estilo": { "direccion": "fila", "hueco": px(14.0), "justificar": "centro" },
                "plantilla": {
                    "tipo": "caja", "id": "celda",
                    "estilo": { "direccion": "fila", "hueco": px(6.0), "alto": px(PIE), "encoger": 0 },
                    "hijos": [
                        texto("celda_etiqueta", "{celda.etiqueta}", json!({ "tipo": fuente(600, 9.0, 0.1, PIE), "color": APAGADO, "encoger": 0 })),
                        texto("celda_valor", "{celda.valor}", json!({ "tipo": fuente(650, 11.0, 0.0, PIE), "color": TINTA, "encoger": 0 })),
                    ],
                },
            }]),
        ),
        "hay_celdas",
    );
    let mut pie = caja("pie", en(0.0, alto - PIE, ANCHO, PIE));
    pie["hijos"] = json!([
        visible(
            caja(
                "pie_raya",
                con(en(0.0, 0.0, ANCHO, 1.0), json!({ "fondo": "#f5f5f51a" }))
            ),
            "hay_pie"
        ),
        campos,
        elegidas,
    ]);
    let raiz = json!({
        "tipo": "caja", "id": "panel",
        "estilo": {
            "ancho": px(ANCHO), "alto": px(alto), "direccion": "columna",
            "fondo": "#101113de",
            "borde": { "ancho": px(1.0), "color": "#ffffff16" },
            "radio": px(6.0),
        },
        "hijos": [
            caja("brillo", con(en(0.0, 0.0, ANCHO, alto), json!({ "fondo": { "lineal": { "angulo": 120, "paradas": [["#ffffff08", 0], ["#ffffff00", 0.38]] } }, "radio": px(6.0) }))),
            seccion("meta", BANDA, "!hay_meta", 0.0, Vec::new()),
            seccion("estado", 0.0, "hay_estado", ESTADO, vec![texto(
                "estado_texto",
                "{estado}",
                con(en(12.0, 10.0, ANCHO - 24.0, 18.0), json!({ "tipo": fuente(700, 12.0, 0.0, 18.0), "color": "#e2c568" })),
            )]),
            filas,
            cabecera,
            mensaje,
            pie,
            // El segundo trazo del borde superior del pintor.
            caja("borde_brillo", con(en(6.0, 0.0, ANCHO - 12.0, 1.0), json!({ "fondo": "#ffffff16" }))),
            {
                "tipo": "caja", "id": "pausa", "visible": "pausa",
                "estilo": en(0.0, alto, ANCHO, PAUSA),
                "hijos": [texto("pausa_texto", "{pausa_texto}", con(en(12.0, 3.0, 200.0, 16.0), json!({ "tipo": fuente(600, 11.0, 0.02, 16.0), "color": "#ffffff" })))],
            },
        ],
    });
    let mut receta = json!({
        "receta": 1, "tipo": "overlay", "nombre": "relativo", "modelo": "relativo-eficiencia/1",
        "visible": "!en_garaje",
        "entrada": { "desde": { "opacidad": 0 }, "transicion": "$mov.fila" },
        "salida": { "hacia": { "opacidad": 0 }, "transicion": "$mov.fila" },
        "raiz": raiz,
    });
    let clase = mapa(&[
        ("hyper", "#c1121f".into()),
        ("lmp2", "#0055a4".into()),
        ("lmp3", "#f59e0b".into()),
        ("gt3", "#2ecc71".into()),
        ("otra", "#6b7280".into()),
        ("ninguna", "#00000000".into()),
    ]);
    let mut sistema = json!({
        "sistema": 1, "nombre": "eficiencia", "fuentes": ["Inter"],
        "color": { "clase": clase }, "medida": {}, "tipo": {}, "efecto": {},
        "mov": {
            "desliza": { "duracion": 320, "curva": [0.2, 0.65, 0.3, 1] },
            "fila": { "duracion": 120, "curva": "salida" },
            "resalte": { "duracion": 480, "curva": "salida" },
            "cambio_sistema": { "duracion": 300, "curva": "entrada-salida" },
        },
    });
    Tokenizador::default().recorrer(&mut receta, &mut sistema);
    Diseno {
        receta: receta.to_string(),
        sistema: sistema.to_string(),
        contrato: include_str!("relativo-eficiencia.modelo.json"),
    }
}
