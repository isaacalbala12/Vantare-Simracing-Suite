//! El aspecto Eficiencia: ajustes, modelo, avisos y receta, con la geometría de
//! `native/ui/src/standings/{model,view,motion}.rs`. Las medidas y los colores
//! son los de `native/ui/styles/standings.json`.
use std::collections::{HashMap, HashSet};

use serde_json::{Value, json};
use vantare_domain::format::{Language, PLACEHOLDER};
use vantare_domain::freshness::Status;
use vantare_domain::standings::{Content, InfoCell, LapFormat, Plan, SelectedRow, driver_name};
use vantare_domain::widget_settings::columns::{ColumnSetting, MAX_CHARS_LIMIT};
use vantare_domain::widget_settings::standings::Settings;
use vantare_domain::{CarId, FlagKind};

use super::{Contenido, Momento, medidas, paginas};
use crate::comun::eficiencia::{self as comun, APAGADO, Obra, TINTA};
use crate::comun::obra::{Diseno, caja, con, mapa, texto, visible};

const FILA: f32 = 30.0;
const FRANJA: f32 = 28.0;
/// Franjas de clase para las que se guarda sitio en la ventana; con más, se ven
/// menos filas.
const FRANJAS: usize = 5;
const PIE: f32 = 22.0;
const CABECERA: f32 = 42.0;
const ROTULOS: f32 = 28.0;
const BANDA_MARCA: f32 = 22.0;
/// Carril de boxes, a la derecha del panel.
const CARRIL: f32 = 34.0;
const DORADO: &str = "#e2c568";
const TINTA_PIT: &str = "#151517";
/// Celdas de pie elegibles (`FOOTER_ITEMS_MAX`).
const CELDAS: usize = 9;

/// Avisos a la vez y lo que duran encendidos; apagarse tarda `chip` más.
const AVISOS: usize = 3;
const AVISO_S: f64 = 0.75;
const BARRIDO_S: f64 = 0.8;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Metrica {
    Posicion,
    Dorsal,
    Piloto,
    Clase,
    Gap,
    Intervalo,
    Vuelta,
    Ultima,
    Mejor,
    Boxes,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Lado {
    Izquierda,
    Centro,
    Derecha,
}

impl Lado {
    const fn alinear(self) -> &'static str {
        match self {
            Self::Izquierda => "inicio",
            Self::Centro => "centro",
            Self::Derecha => "fin",
        }
    }
}

#[derive(Clone, Copy, Debug, PartialEq)]
struct Columna {
    metrica: Metrica,
    ancho: f32,
    lado: Option<Lado>,
}

/// Ajustes de una sesión ya resueltos (`Config` y lo fijo de `Plan`).
#[derive(Clone, Debug, PartialEq)]
#[allow(clippy::struct_excessive_bools)] // Opciones independientes.
pub struct Ajustes {
    retransmision: bool,
    multiclase: bool,
    columnas: Vec<Columna>,
    boxes: bool,
    filas: usize,
    con_cabecera: bool,
    con_pie: bool,
    marca: bool,
    /// Pista y vueltas en el pie (`footerFirst`, `footerSecond`).
    pie_sencillo: Option<[Option<Info>; 2]>,
    celdas_propias: bool,
    /// Los rótulos comparten la banda de la sesión.
    integrada: bool,
    ancho: f32,
    nombre_modo: String,
    nombre_max: usize,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Info {
    Pista,
    Vueltas,
}

fn metrica(id: &str) -> Option<Metrica> {
    Some(match id {
        "position" => Metrica::Posicion,
        "driverNumber" | "carNumber" => Metrica::Dorsal,
        "driverName" => Metrica::Piloto,
        "vehicleClass" | "class" => Metrica::Clase,
        "gap" => Metrica::Gap,
        "interval" => Metrica::Intervalo,
        "currentLap" => Metrica::Vuelta,
        "lastLap" => Metrica::Ultima,
        "bestLap" => Metrica::Mejor,
        "pit" => Metrica::Boxes,
        _ => return None,
    })
}

/// Las columnas de siempre cuando el usuario no ha elegido ninguna.
fn de_fabrica() -> Vec<ColumnSetting> {
    [
        ("position", "xs"),
        ("driverNumber", "sm"),
        ("driverName", "lg"),
        ("gap", "md"),
        ("lastLap", "lg"),
    ]
    .map(|(metrica, ancho)| ColumnSetting {
        id: metrica.into(),
        metric_id: metrica.into(),
        width_preset: ancho.into(),
        ..ColumnSetting::default()
    })
    .into()
}

fn elegidas(ajustes: &Settings) -> Vec<(Metrica, ColumnSetting)> {
    let columnas = ajustes.columns.clone().unwrap_or_else(de_fabrica);
    columnas
        .into_iter()
        .filter(|c| c.enabled)
        .filter_map(|c| metrica(&c.metric_id).map(|m| (m, c)))
        .collect()
}

/// `column_width_for`; `entero`, como si el nombre fuera el completo.
fn ancho_de(m: Metrica, c: &ColumnSetting, retransmision: bool, entero: bool) -> f32 {
    let mas = if retransmision { 20.0 } else { 0.0 };
    let base = match m {
        Metrica::Piloto => match c.format.mode.as_str() {
            _ if entero => 188.0 + mas,
            "initial" => 140.0 + mas,
            "surname" => 124.0 + mas,
            "truncate" => {
                let letras = c.format.max_chars.unwrap_or(16).min(MAX_CHARS_LIMIT);
                (letras as f32 * 8.4 + 24.0)
                    .round()
                    .clamp(96.0, 188.0 + mas)
            }
            _ => 188.0 + mas,
        },
        Metrica::Posicion | Metrica::Dorsal => 30.0,
        Metrica::Gap => 86.0,
        Metrica::Intervalo | Metrica::Ultima | Metrica::Mejor => 76.0,
        Metrica::Boxes => 32.0,
        Metrica::Vuelta => 48.0,
        Metrica::Clase => 54.0,
    };
    base + match c.width_preset.as_str() {
        "md" => 6.0,
        "lg" => 12.0,
        _ => 0.0,
    }
}

/// `resolveFunctionalIdentitySpan`: las primeras columnas dejan sitio a la sesión.
fn cabe_la_sesion(columnas: &[(Metrica, ColumnSetting)]) -> bool {
    let identidad: Vec<_> = columnas
        .iter()
        .filter(|(m, _)| *m != Metrica::Boxes)
        .take_while(|(m, _)| {
            matches!(
                m,
                Metrica::Posicion | Metrica::Dorsal | Metrica::Piloto | Metrica::Clase
            )
        })
        .collect();
    let ancho: f32 = identidad
        .iter()
        .map(|(m, c)| ancho_de(*m, c, false, true))
        .sum();
    identidad.iter().any(|(m, _)| *m == Metrica::Piloto) && ancho >= 238.0
}

impl Ajustes {
    pub fn de(ajustes: &Settings) -> Self {
        let retransmision = ajustes.template_id == "broadcast";
        let elegidas = elegidas(ajustes);
        let visibles: Vec<_> = elegidas
            .iter()
            .filter(|(m, _)| *m != Metrica::Boxes)
            .collect();
        let anchos: Vec<f32> = visibles
            .iter()
            .map(|(m, c)| ancho_de(*m, c, retransmision, false))
            .collect();
        let suma: f32 = anchos.iter().sum();
        let ancho = suma.max(if retransmision { 258.0 } else { 238.0 });
        // Lo que sobra es para el piloto.
        let pilotos = visibles
            .iter()
            .filter(|(m, _)| *m == Metrica::Piloto)
            .count()
            .max(1);
        let sobra = (ancho - suma) / pilotos as f32;
        let columnas: Vec<Columna> = visibles
            .iter()
            .zip(&anchos)
            .map(|((m, c), w)| Columna {
                metrica: *m,
                ancho: if *m == Metrica::Piloto { w + sobra } else { *w },
                lado: match c.style.align.as_deref() {
                    Some("left") => Some(Lado::Izquierda),
                    Some("center") => Some(Lado::Centro),
                    Some("right") => Some(Lado::Derecha),
                    _ => None,
                },
            })
            .collect();
        let piloto = elegidas.iter().find(|(m, _)| *m == Metrica::Piloto);
        let info = |id: &str| match id {
            "track" => Some(Info::Pista),
            "estimatedLaps" => Some(Info::Vueltas),
            _ => None,
        };
        let celdas_propias = ajustes.footer_slots.as_ref().is_some_and(|s| !s.is_empty());
        let ids = [&ajustes.footer_first, &ajustes.footer_second];
        let sencillo = !celdas_propias
            && ids
                .iter()
                .all(|id| ["none", "track", "estimatedLaps"].contains(&id.as_str()));
        Self {
            retransmision,
            multiclase: ajustes.classification_mode == "multiclass",
            boxes: elegidas.iter().any(|(m, _)| *m == Metrica::Boxes),
            filas: ajustes.row_count,
            con_cabecera: ajustes.show_session_header,
            con_pie: ajustes.show_session_footer,
            marca: ajustes
                .brand_visible
                .or(ajustes.show_brand.then_some(true))
                .unwrap_or(ajustes.show_session_header),
            pie_sencillo: sencillo.then(|| ids.map(|id| info(id))),
            celdas_propias,
            integrada: !retransmision && cabe_la_sesion(&elegidas),
            ancho,
            nombre_modo: piloto.map_or_else(String::new, |(_, c)| c.format.mode.clone()),
            nombre_max: piloto
                .and_then(|(_, c)| c.format.max_chars)
                .unwrap_or(16)
                .min(MAX_CHARS_LIMIT),
            columnas,
        }
    }

    fn tiene(&self, m: Metrica) -> bool {
        self.columnas.iter().any(|c| c.metrica == m)
    }

    fn alto_de_sesion(&self) -> f32 {
        if self.retransmision { 46.0 } else { CABECERA }
    }

    /// La banda de la marca, cuando no hay cabecera de sesión.
    fn banda_marca(&self) -> f32 {
        if !self.con_cabecera && self.marca {
            BANDA_MARCA
        } else {
            0.0
        }
    }

    /// Dónde empiezan los rótulos: bajo la sesión si va suelta.
    fn tabla_y(&self) -> f32 {
        let suelta = self.con_cabecera && !self.integrada;
        self.banda_marca() + if suelta { self.alto_de_sesion() } else { 0.0 }
    }

    /// Alto declarado de los rótulos, con el que se reparte el sitio…
    fn rotulos(&self) -> f32 {
        if self.retransmision {
            24.0
        } else if self.integrada && self.con_cabecera {
            CABECERA
        } else {
            ROTULOS
        }
    }

    /// …y el que ocupan: integrados, un punto más.
    fn rotulos_reales(&self) -> f32 {
        self.rotulos()
            + if self.integrada && self.con_cabecera {
                1.0
            } else {
                0.0
            }
    }

    /// Sin franjas de clase (`Config::fit`).
    fn alto(&self) -> f32 {
        self.tabla_y()
            + self.rotulos()
            + self.filas as f32 * FILA
            + if self.con_pie { PIE } else { 0.0 }
    }

    pub fn alto_maximo(&self) -> f32 {
        self.alto()
            + if self.multiclase {
                FRANJAS as f32 * FRANJA
            } else {
                0.0
            }
    }

    pub fn ancho_total(&self) -> f32 {
        self.ancho + if self.boxes { CARRIL } else { 0.0 }
    }

    /// Lo que quita el pie a la tabla con celdas propias (`footer_height`).
    fn alto_del_pie(&self, celdas: &[InfoCell]) -> f32 {
        if !self.con_pie {
            0.0
        } else if self.celdas_propias {
            let lineas = if celdas.len() > 5 {
                let ancho: f32 = celdas
                    .iter()
                    .map(|c| {
                        c.label.chars().count() as f32 * 5.5
                            + c.value.chars().count() as f32 * 7.5
                            + 26.0
                    })
                    .sum();
                (ancho / (self.ancho - 24.0).max(80.0)).ceil()
            } else {
                1.0
            };
            15.0 + lineas * 14.0
        } else {
            PIE
        }
    }
}

/// Qué se le pide al dominio, en los dos aspectos (`Settings::content`).
pub fn contenido(ajustes: &Settings) -> Content {
    let elegidas = elegidas(ajustes);
    let hay = |m| elegidas.iter().any(|(e, _)| *e == m);
    let formato = |id: &str| {
        let columnas = ajustes.columns.as_ref()?;
        let c = columnas.iter().find(|c| c.enabled && c.metric_id == id)?;
        let f = LapFormat {
            compact: c.format.display.as_deref() == Some("compact"),
            decimals: c.format.decimals.unwrap_or(3),
        };
        (f.compact || f.decimals != 3).then_some(f)
    };
    let celdas = ajustes.footer_slots.clone().filter(|s| !s.is_empty());
    let ids = vec![ajustes.footer_first.clone(), ajustes.footer_second.clone()];
    let multiclase = ajustes.classification_mode == "multiclass";
    let su_clase = ajustes.class_scope != "all-classes";
    Content {
        row_count: ajustes.row_count,
        player_window: ajustes.player_window,
        window_around: ajustes.window_around,
        multiclass: multiclase,
        last_lap_format: formato("lastLap"),
        best_lap_format: formato("bestLap"),
        lap_visible: hay(Metrica::Vuelta),
        interval_visible: hay(Metrica::Intervalo),
        footer_visible: ajustes.show_session_footer,
        legacy_track_visible: ajustes.show_session_footer
            && celdas.is_none()
            && ids.iter().any(|id| id == "track")
            && ids
                .iter()
                .all(|id| ["none", "track", "estimatedLaps"].contains(&id.as_str())),
        player_class: su_clase,
        class_gaps: su_clase || multiclase,
        footer_slots: celdas.is_some(),
        footer_ids: celdas.unwrap_or(ids),
    }
}

// ---------------------------------------------------------------------------
// Modelo
// ---------------------------------------------------------------------------

fn rotulo(m: Metrica, al_mejor: bool, es: bool) -> &'static str {
    match (m, es) {
        (Metrica::Posicion, _) => "POS",
        (Metrica::Dorsal, _) => "NO",
        (Metrica::Piloto, true) => "PILOTO",
        (Metrica::Piloto, false) => "DRIVER",
        (Metrica::Clase, true) => "CLASE",
        (Metrica::Clase, false) => "CLASS",
        (Metrica::Gap, true) if al_mejor => "AL MEJOR",
        (Metrica::Gap, false) if al_mejor => "TO BEST",
        (Metrica::Gap, true) => "AL LÍDER",
        (Metrica::Gap, false) => "TO LEADER",
        (Metrica::Intervalo, true) => "INTERVALO",
        (Metrica::Intervalo, false) => "INTERVAL",
        (Metrica::Vuelta, true) => "VUELTA",
        (Metrica::Vuelta, false) => "LAP",
        (Metrica::Ultima, true) => "ÚLT. VUELTA",
        (Metrica::Ultima, false) => "LAST LAP",
        (Metrica::Mejor, true) => "MEJOR V.",
        (Metrica::Mejor, false) => "BEST LAP",
        (Metrica::Boxes, _) => "PIT",
    }
}

fn bandera(flag: Option<&FlagKind>) -> &'static str {
    match flag {
        None | Some(FlagKind::Other(_)) => "desconocida",
        Some(FlagKind::Green) => "verde",
        Some(FlagKind::Yellow) => "amarilla",
        Some(FlagKind::Blue) => "azul",
        Some(FlagKind::Red) => "roja",
        Some(FlagKind::White) => "blanca",
        Some(FlagKind::Black) => "negra",
        Some(FlagKind::Checkered) => "cuadros",
    }
}

fn color_de_clase(id: &str) -> &'static str {
    if id.contains("HYPER") || ["HYP", "DP"].contains(&id) {
        "hyper"
    } else if id.contains("LMP") || id == "P2" {
        "lmp"
    } else if id.contains("GTE") || id.contains("GT3") {
        "gt"
    } else {
        "otra"
    }
}

/// Filas y franjas que caben, en orden (`model::plan`).
enum Linea<'a> {
    Franja(String),
    Fila(&'a SelectedRow),
}

fn lineas<'a>(plan: &'a Plan, a: &Ajustes, franjas: usize) -> Vec<Linea<'a>> {
    let sitio = a.alto() + franjas as f32 * FRANJA
        - a.tabla_y()
        - a.rotulos()
        - a.alto_del_pie(&plan.board.footer_cells);
    let mut lineas = Vec::new();
    let mut y = 0.0;
    let mut clase = "";
    let mut vistos = HashSet::new();
    for fila in &plan.rows {
        // El motor rechaza dos filas con la misma clave.
        if !vistos.insert(fila.id) {
            continue;
        }
        if a.multiclase && !fila.class.is_empty() && clase != &*fila.class {
            if y + FRANJA + FILA > sitio {
                break;
            }
            lineas.push(Linea::Franja(recortar(&fila.class.trim().to_uppercase())));
            y += FRANJA;
            clase = &fila.class;
        }
        if y + FILA > sitio {
            break;
        }
        lineas.push(Linea::Fila(fila));
        y += FILA;
    }
    lineas
}

pub fn modelo(
    c: &Contenido,
    a: &Ajustes,
    es: bool,
    momento: Momento,
    memoria: &mut Memoria,
    quieta: bool,
) -> Value {
    let plan = Plan::new(
        c.tablero.clone(),
        format!("{}:{}", c.sesion.1, c.sesion.0),
        c.secuencia,
    );
    let vacia = plan.rows.is_empty() || !matches!(plan.status, Status::Ready | Status::Stale);
    let clases: HashSet<&str> = plan
        .rows
        .iter()
        .map(|f| &*f.class)
        .filter(|c| a.multiclase && !c.is_empty())
        .collect();
    let franjas = clases.len().min(FRANJAS);
    let lineas = if vacia {
        Vec::new()
    } else {
        lineas(&plan, a, franjas)
    };
    let filas: Vec<&SelectedRow> = lineas
        .iter()
        .filter_map(|l| match l {
            Linea::Fila(f) => Some(*f),
            Linea::Franja(_) => None,
        })
        .collect();
    memoria.anotar(
        &plan,
        &filas,
        a.tiene(Metrica::Mejor),
        momento.ahora,
        quieta,
    );
    let viejo = plan.status == Status::Stale;
    let idioma = if es { Language::Es } else { Language::En };
    let mejor = |m| rotulo(m, plan.board.gap_to_best_lap, es);
    let ultima = filas.last().map(|f| f.id);
    let mut franja = 0;
    let hechas: Vec<Value> = lineas
        .iter()
        .map(|l| match l {
            Linea::Franja(clase) => {
                franja += 1;
                franja_de(clase, franja)
            }
            Linea::Fila(f) => fila_de(&plan, f, a, ultima == Some(f.id), memoria, momento.ahora),
        })
        .collect();
    let info = |i: Info| {
        if vacia && plan.status == Status::Disconnected {
            return PLACEHOLDER.to_owned();
        }
        match i {
            Info::Pista => plan.track(),
            Info::Vueltas => plan.estimated_laps(),
        }
        .chars()
        .take(128)
        .collect()
    };
    let mut m = json!({
        "en_garaje": false,
        "vacia": vacia,
        "pausa": false,
        "pausa_texto": "",
        "mensaje": if vacia {
            let estado = if plan.status == Status::Disconnected {
                Status::Disconnected
            } else {
                Status::Missing
            };
            estado.text(idioma).unwrap_or_default().to_owned()
        } else {
            String::new()
        },
        "bandera": bandera(plan.board.flag.as_ref()),
        "franjas": NUMERO_DE_FRANJAS[franjas],
        "sesion": if viejo {
            Status::Stale.text(idioma).unwrap_or_default()
        } else {
            plan.session_label()
        }
        .chars()
        .take(128)
        .collect::<String>(),
        "viejo": viejo,
        "reloj": plan.remaining_text(),
        "clase": plan.active_class().chars().take(3).collect::<String>().to_uppercase(),
        "rotulo_gap": mejor(Metrica::Gap),
        "al_mejor": plan.board.gap_to_best_lap,
        "filas": [],
        "pie_pista": info(Info::Pista),
        "pie_vueltas": info(Info::Vueltas),
    });
    // Dentro de `json!` se copiarían todas.
    m["filas"] = Value::Array(hechas);
    poner_celdas(&mut m, a, &plan.board.footer_cells, momento.zoom);
    m
}

const NUMERO_DE_FRANJAS: [&str; FRANJAS + 1] = ["f0", "f1", "f2", "f3", "f4", "f5"];

/// Todos los campos de una fila, vacíos. Copiarla cuesta la mitad que hacerla.
fn en_blanco(id: &str) -> Value {
    let mut fila = VACIA.with(Value::clone);
    fila["id"] = json!(id);
    fila
}

thread_local!(static VACIA: Value = json!({
        "id": "", "franja": false, "franja_clase": "ninguna", "franja_nombre": "",
        "jugador": false, "raya": "ninguna", "destello": "ninguno",
        "posicion": "", "dorsal": "", "piloto": "",
        "aviso": "", "aviso_visible": false, "duelo": false,
        "gap": "", "gap_unidad": "", "en_segundos": false,
        "clase": "", "intervalo": "", "vuelta": "", "ultima": "",
        "mejor": "", "mejor_sesion": false, "rombo": "", "barrido": "ninguno",
        "en_boxes": false, "pit": "",
}));

fn franja_de(clase: &str, n: usize) -> Value {
    let mut f = en_blanco(&format!("franja-{n}-{clase}"));
    f["franja"] = json!(true);
    f["franja_clase"] = json!(color_de_clase(clase));
    f["franja_nombre"] = json!(clase);
    f
}

/// `+1.23s` en número y unidad.
fn en_segundos(valor: &str) -> Option<&str> {
    let numero = valor.strip_suffix('s')?;
    let cifras = numero.strip_prefix(['+', '-']).unwrap_or(numero);
    let (entero, decimales) = cifras.split_once('.').unwrap_or((cifras, "0"));
    let son = |t: &str| !t.is_empty() && t.bytes().all(|b| b.is_ascii_digit());
    (son(entero) && son(decimales)).then_some(numero)
}

fn fila_de(
    plan: &Plan,
    fila: &SelectedRow,
    a: &Ajustes,
    ultima: bool,
    memoria: &Memoria,
    t: f64,
) -> Value {
    let mut f = en_blanco(&fila.id.0.to_string());
    f["jugador"] = json!(fila.is_player);
    f["raya"] = json!(match (ultima, fila.is_player) {
        (true, _) => "ninguna",
        (false, true) => "jugador",
        (false, false) => "normal",
    });
    f["duelo"] = json!(memoria.en_duelo(fila.id));
    f["en_boxes"] = json!(fila.in_pits && a.boxes);
    f["pit"] = json!(if a.boxes { "PIT" } else { "" });
    if let Some(aviso) = memoria.avisos.get(&fila.id) {
        match aviso.tipo {
            Tipo::Puesto(n) => {
                let signo = if n > 0 { "+" } else { "−" };
                f["aviso"] = json!(format!("{signo}{}", n.unsigned_abs()));
                f["aviso_visible"] = json!(t < aviso.desde + AVISO_S);
                if t < aviso.desde + AVISO_S {
                    f["destello"] = json!(if n > 0 { "gana" } else { "pierde" });
                }
            }
            Tipo::MejorSuya | Tipo::MejorSesion if t < aviso.desde + BARRIDO_S => {
                let suya = aviso.tipo == Tipo::MejorSuya;
                f["barrido"] = json!(if suya { "personal" } else { "sesion" });
            }
            Tipo::MejorSuya | Tipo::MejorSesion => {}
        }
    }
    for c in &a.columnas {
        match c.metrica {
            Metrica::Posicion => {
                f["posicion"] = json!(if fila.position > 0 {
                    fila.position.to_string()
                } else {
                    PLACEHOLDER.to_owned()
                });
            }
            Metrica::Dorsal => f["dorsal"] = json!(recortar(&fila.number)),
            Metrica::Piloto => {
                let nombre = driver_name(&fila.driver, &a.nombre_modo, a.nombre_max);
                f["piloto"] = json!(if nombre.trim().is_empty() {
                    PLACEHOLDER.to_owned()
                } else {
                    recortar(&nombre.to_uppercase())
                });
            }
            Metrica::Gap => {
                let gap = &fila.classification_gap;
                let segundos = en_segundos(gap);
                f["gap"] = json!(segundos.unwrap_or(gap));
                f["gap_unidad"] = json!(if segundos.is_some() { "s" } else { "" });
                f["en_segundos"] = json!(segundos.is_some());
            }
            Metrica::Clase => {
                f["clase"] = json!(if fila.class.is_empty() {
                    PLACEHOLDER.to_owned()
                } else {
                    recortar(&fila.class)
                });
            }
            Metrica::Intervalo => f["intervalo"] = json!(plan.interval(fila)),
            Metrica::Vuelta => f["vuelta"] = json!(plan.current_lap(fila)),
            Metrica::Ultima => f["ultima"] = json!(plan.last_lap(fila)),
            Metrica::Mejor => {
                let de_la_sesion = plan.session_best.is_some_and(|(id, _)| id == fila.id);
                f["mejor"] = json!(plan.best_lap(fila));
                f["mejor_sesion"] = json!(de_la_sesion);
                f["rombo"] = json!("◆");
            }
            Metrica::Boxes => {}
        }
    }
    f
}

fn recortar(texto: &str) -> String {
    texto.chars().take(128).collect()
}

/// Los tamaños de letra del pie con celdas propias: de 100 % a 30 %.
const ESCALAS: [&str; 15] = [
    "e100", "e95", "e90", "e85", "e80", "e75", "e70", "e65", "e60", "e55", "e50", "e45", "e40",
    "e35", "e30",
];

fn escala(i: usize) -> f32 {
    1.0 - 0.05 * i as f32
}

/// Letra de las celdas al 100 %: rótulo, valor y huecos (`paint_styled_info_cells`).
struct LetraPie {
    rotulo: f32,
    valor: f32,
    interletra: f32,
    pareja: f32,
    hueco: f32,
}

impl Ajustes {
    fn letra_pie(&self) -> LetraPie {
        if self.celdas_propias {
            LetraPie {
                rotulo: (self.ancho * 0.02).clamp(7.0, 9.0),
                valor: (self.ancho * 0.029).clamp(9.0, 11.0),
                interletra: 0.1,
                pareja: 6.0,
                hueco: 14.0,
            }
        } else {
            LetraPie {
                rotulo: 7.0,
                valor: 10.0,
                interletra: 0.055,
                pareja: 5.0,
                hueco: 16.0,
            }
        }
    }
}

/// Las celdas del pie en su sitio: hasta cinco, en una línea que encoge; con
/// más, en varias.
fn poner_celdas(m: &mut Value, a: &Ajustes, celdas: &[InfoCell], zoom: f32) {
    let sin_celdas = a.pie_sencillo.is_some() || !a.con_pie;
    let celdas = if sin_celdas { &[][..] } else { celdas };
    let celdas = &celdas[..celdas.len().min(CELDAS)];
    let letra = a.letra_pie();
    let anchos = |e: f32| -> Vec<f32> {
        celdas
            .iter()
            .map(|c| {
                let (r, v) = (letra.rotulo * e, letra.valor * e);
                medidas::ancho(&c.label, 600, r, letra.interletra * r)
                    + letra.pareja
                    + medidas::ancho(&c.value, 650, v, -0.01 * v)
            })
            .collect()
    };
    let total = |w: &[f32]| w.iter().sum::<f32>() + letra.hueco * w.len().saturating_sub(1) as f32;
    let mut i = 0;
    if a.celdas_propias && celdas.len() <= 5 {
        // El reparto del pintor actual, y además que quepa de verdad.
        let estimado: f32 = celdas
            .iter()
            .map(|c| {
                c.label.chars().count() as f32 * 5.5 + c.value.chars().count() as f32 * 7.5 + 12.0
            })
            .sum::<f32>()
            + 14.0 * celdas.len().saturating_sub(1) as f32;
        let factor = ((a.ancho - 24.0).max(80.0) * 0.97 / estimado.max(1.0)).min(1.0);
        while i + 1 < ESCALAS.len()
            && (escala(i) > factor + 0.025 || total(&anchos(escala(i))) > a.ancho - 8.0)
        {
            i += 1;
        }
    }
    let anchos = anchos(escala(i));
    let mut filas: Vec<Vec<usize>> = vec![Vec::new()];
    let mut usado = 0.0;
    for (n, w) in anchos.iter().enumerate() {
        if celdas.len() > 5 && usado > 0.0 && usado + letra.hueco + w > a.ancho - 24.0 {
            filas.push(Vec::new());
            usado = 0.0;
        }
        usado += w + if usado > 0.0 { letra.hueco } else { 0.0 };
        if let Some(fila) = filas.last_mut() {
            fila.push(n);
        }
    }
    m["pie_escala"] = json!(ESCALAS[i]);
    m["pie_lineas"] = json!(NUMERO_DE_LINEAS[filas.len().min(CELDAS) - 1]);
    for n in 0..CELDAS {
        for (campo, vacio) in [
            ("e", json!("")),
            ("v", json!("")),
            ("x", json!(0)),
            ("y", json!(0)),
        ] {
            m[format!("c{n}_{campo}")] = vacio;
        }
        m[format!("c{n}_viejo")] = json!(false);
    }
    for (linea, fila) in filas.iter().enumerate() {
        let suyos: Vec<f32> = fila.iter().map(|n| anchos[*n]).collect();
        let mut x = (a.ancho - total(&suyos)) / 2.0;
        for (n, w) in fila.iter().zip(&suyos) {
            m[format!("c{n}_e")] = json!(recortar(&celdas[*n].label));
            m[format!("c{n}_v")] = json!(recortar(&celdas[*n].value));
            m[format!("c{n}_viejo")] = json!(celdas[*n].stale);
            m[format!("c{n}_x")] = json!(x * zoom);
            m[format!("c{n}_y")] = json!(linea as f32 * (letra.valor + 4.0) * zoom);
            x += w + letra.hueco;
        }
    }
}

const NUMERO_DE_LINEAS: [&str; CELDAS] = ["l1", "l2", "l3", "l4", "l5", "l6", "l7", "l8", "l9"];

// ---------------------------------------------------------------------------
// Lo que se recuerda entre fotos (`motion.rs`)
// ---------------------------------------------------------------------------

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Tipo {
    MejorSuya,
    /// Puestos ganados (+) o perdidos (−).
    Puesto(i64),
    MejorSesion,
}

impl Tipo {
    const fn prioridad(self) -> u8 {
        match self {
            Self::MejorSesion => 3,
            Self::Puesto(_) => 2,
            Self::MejorSuya => 1,
        }
    }
}

struct Aviso {
    tipo: Tipo,
    desde: f64,
}

/// Los avisos de fila y el duelo en marcha. El deslizar es del motor.
#[derive(Default)]
pub struct Memoria {
    antes: Option<Plan>,
    avisos: HashMap<CarId, Aviso>,
    duelo: Option<(CarId, CarId)>,
}

impl Memoria {
    pub fn activa(&self) -> bool {
        !self.avisos.is_empty()
    }

    fn en_duelo(&self, id: CarId) -> bool {
        self.duelo.is_some_and(|(a, b)| a == id || b == id) && !self.avisos.contains_key(&id)
    }

    fn anotar(
        &mut self,
        plan: &Plan,
        filas: &[&SelectedRow],
        con_mejor: bool,
        t: f64,
        quieta: bool,
    ) {
        if plan.status != Status::Ready {
            *self = Self::default();
            return;
        }
        let sigue = self.antes.take().filter(|a| {
            a.status == Status::Ready
                && a.identity == plan.identity
                && a.session_label() == plan.session_label()
                && plan.sequence >= a.sequence
        });
        let Some(antes) = sigue else {
            *self = Self {
                antes: Some(plan.clone()),
                ..Self::default()
            };
            return;
        };
        self.duelo = duelo(plan, filas, self.duelo);
        // Encendido y con lo que tarda en apagarse.
        self.avisos
            .retain(|_, a| !quieta && t < a.desde + AVISO_S.max(BARRIDO_S) + 0.45);
        if !quieta {
            for (id, tipo) in novedades(&antes, plan, con_mejor) {
                if filas.iter().any(|f| f.id == id) {
                    self.avisar(id, tipo, t);
                }
            }
        }
        self.antes = Some(plan.clone());
    }

    /// Como mucho tres a la vez: gana el más importante.
    fn avisar(&mut self, id: CarId, tipo: Tipo, t: f64) {
        let prioridad = tipo.prioridad();
        if !self.avisos.contains_key(&id) && self.avisos.len() >= AVISOS {
            let menor = self
                .avisos
                .iter()
                .min_by_key(|(id, a)| (a.tipo.prioridad(), id.0))
                .map(|(id, a)| (*id, a.tipo.prioridad()));
            if let Some((menor, suya)) = menor {
                if suya >= prioridad {
                    return;
                }
                self.avisos.remove(&menor);
            }
        }
        if self
            .avisos
            .get(&id)
            .is_none_or(|a| a.tipo.prioridad() <= prioridad)
        {
            self.avisos.insert(id, Aviso { tipo, desde: t });
        }
    }
}

/// Qué ha cambiado (`derive_events`), lo más importante primero.
fn novedades(antes: &Plan, ahora: &Plan, con_mejor: bool) -> Vec<(CarId, Tipo)> {
    let vale = |s: Option<f64>| s.filter(|s| s.is_finite() && *s > 0.0);
    let mejora = |antes: Option<f64>, ahora: Option<f64>| matches!((vale(antes), vale(ahora)), (Some(a), Some(b)) if b < a - 0.0005);
    let viejas: HashMap<CarId, &SelectedRow> = antes.rows.iter().map(|f| (f.id, f)).collect();
    let mut novedades = Vec::new();
    for fila in &ahora.rows {
        let Some(vieja) = viejas.get(&fila.id).filter(|v| v.class == fila.class) else {
            continue;
        };
        let puestos = if vieja.position > 0 && fila.position > 0 {
            vieja.position - fila.position
        } else {
            0
        };
        let suya = con_mejor && mejora(vieja.best_lap_s, fila.best_lap_s);
        let de_la_sesion = suya
            && ahora.session_best.is_some_and(|(id, _)| id == fila.id)
            && mejora(
                antes.session_best.map(|(_, s)| s),
                ahora.session_best.map(|(_, s)| s),
            );
        if de_la_sesion {
            novedades.push((fila.id, Tipo::MejorSesion));
        } else if puestos != 0 {
            novedades.push((fila.id, Tipo::Puesto(puestos)));
        } else if suya {
            novedades.push((fila.id, Tipo::MejorSuya));
        }
    }
    novedades.sort_by_key(|(_, t)| std::cmp::Reverse(t.prioridad()));
    novedades
}

/// Un duelo de la misma clase, en carrera (`select_battle`): empieza a 0,8 s y
/// el que ya estaba aguanta hasta 1,2; manda el del jugador.
fn duelo(
    plan: &Plan,
    filas: &[&SelectedRow],
    antes: Option<(CarId, CarId)>,
) -> Option<(CarId, CarId)> {
    if !plan.race {
        return None;
    }
    let clase = |f: &SelectedRow| f.class.trim().to_uppercase();
    let era = |a: CarId, b: CarId| antes.is_some_and(|d| d == (a, b) || d == (b, a));
    let mut candidatos = Vec::new();
    for detras in filas {
        let suya = clase(detras);
        if suya.is_empty() || detras.class_position < 2 {
            continue;
        }
        let Some(delante) = filas
            .iter()
            .find(|f| f.class_position == detras.class_position - 1 && clase(f) == suya)
        else {
            continue;
        };
        if delante.in_pits
            || detras.in_pits
            || delante.position < 1
            || detras.position <= delante.position
        {
            continue;
        }
        let (Some(a), Some(b)) = (delante.battle_gap_seconds, detras.battle_gap_seconds) else {
            continue;
        };
        let hueco = b - a;
        let tope = if era(delante.id, detras.id) { 1.2 } else { 0.8 };
        if a >= 0.0 && (0.0..=tope).contains(&hueco) {
            let del_jugador = delante.is_player || detras.is_player;
            candidatos.push((del_jugador, hueco, (delante.id, detras.id)));
        }
    }
    if candidatos.iter().any(|c| c.0) {
        candidatos.retain(|c| c.0);
    }
    candidatos
        .iter()
        .find(|c| era(c.2.0, c.2.1))
        .or_else(|| candidatos.iter().min_by(|a, b| a.1.total_cmp(&b.1)))
        .map(|c| c.2)
}

// ---------------------------------------------------------------------------
// Diseño
// ---------------------------------------------------------------------------

/// Ascenso y descenso de Inter, como `efficiency::text`.
fn ascenso(tamano: f32) -> f32 {
    (tamano * 1984.0 / 2048.0).round()
}

fn linea_normal(tamano: f32) -> f32 {
    ascenso(tamano) + (tamano * 494.0 / 2048.0).round()
}

/// Línea de base redondeada de un texto centrado en una fila de `alto`.
fn base_centrada(alto: f32, tamano: f32) -> f32 {
    ((alto - linea_normal(tamano)) / 2.0 + ascenso(tamano)).round()
}

fn a_pixel(v: f32) -> f32 {
    (v + 0.5).floor()
}

/// Peso, tamaño y espaciado (en partes del tamaño).
type Letra = (u16, f32, f32);

/// Texto con su línea de base en `base`.
fn en_base(
    o: &Obra,
    (id, campo): (&str, &str),
    (x, ancho, base): (f32, f32, f32),
    (peso, tamano, espaciado): Letra,
    color: &str,
    lado: Lado,
) -> Value {
    let linea = linea_normal(tamano);
    texto(
        id,
        campo,
        con(
            o.en(x, base - ascenso(tamano), ancho, linea),
            json!({
                "tipo": o.fuente(peso, tamano, espaciado, linea),
                "color": color,
                "alinear_texto": lado.alinear(),
            }),
        ),
    )
}

/// Un texto suelto en una fila flexible, con la base a `base` del borde.
fn en_fila(o: &Obra, (id, campo): (&str, &str), base: f32, letra: Letra, color: &str) -> Value {
    let (peso, tamano, espaciado) = letra;
    let linea = linea_normal(tamano);
    json!({
        "tipo": "caja", "id": format!("{id}_caja"),
        "estilo": { "relleno": [o.px(base - ascenso(tamano)), 0, 0, 0], "encoger": 0 },
        "hijos": [texto(id, campo, json!({
            "tipo": o.fuente(peso, tamano, espaciado, linea), "color": color,
        }))],
    })
}

fn degradado(angulo: f32, paradas: &[(&str, f32)]) -> Value {
    json!({ "lineal": { "angulo": angulo, "paradas": paradas } })
}

pub fn diseno(todas: &[&Ajustes], es: bool, zoom: f32) -> Diseno {
    let mut raiz = paginas::fundir(todas.iter().map(|a| pagina(a, todas, es, zoom)).collect());
    // La cinta de la bandera va debajo de todo y su forma depende del ancho.
    if let Some(hijos) = raiz["hijos"].as_array_mut() {
        for (i, a) in todas.iter().enumerate().filter(|(_, a)| a.con_cabecera) {
            let o = Obra {
                ancho: a.ancho,
                zoom,
            };
            let mut cinta = cinta(&o, a);
            cinta["id"] = json!(format!("cinta_{}", paginas::NOMBRES[i]));
            if todas.len() > 1 {
                cinta = visible(cinta, &format!("pagina={}", paginas::NOMBRES[i]));
            }
            hijos.insert(1, cinta);
        }
    }
    let mut d = comun::diseno(
        ("clasificacion-eficiencia", "clasificacion-eficiencia/1"),
        &raiz,
        include_str!("clasificacion-eficiencia.modelo.json"),
    );
    d.sistema = con_lo_propio(&d.sistema, todas[0], zoom);
    d
}

/// Los colores, letras y ritmos que solo usa la clasificación.
fn con_lo_propio(sistema: &str, a: &Ajustes, zoom: f32) -> String {
    let Ok(mut s) = serde_json::from_str::<Value>(sistema) else {
        return sistema.to_owned();
    };
    let banderas = [
        ("desconocida", "#b1b4bc"),
        ("verde", "#29c36f"),
        ("amarilla", "#ffd03d"),
        ("azul", "#4391ff"),
        ("roja", "#ef303e"),
        ("blanca", "#ffffff"),
        ("negra", "#0c0c0e"),
        ("cuadros", "#d1d1d6"),
    ];
    let cinta = |alfa: &str| {
        let pares: Vec<_> = banderas
            .iter()
            .map(|(n, c)| (*n, format!("{c}{alfa}")))
            .collect();
        mapa(&pares)
    };
    s["color"]["cinta_a"] = cinta("47");
    s["color"]["cinta_b"] = cinta("2b");
    let clases = [
        ("hyper", "#e63946", "1c"),
        ("lmp", "#5b8bd6", "1c"),
        ("gt", DORADO, "1c"),
        ("otra", APAGADO, "0d"),
        ("ninguna", "#000000", "00"),
    ];
    s["color"]["franja"] = mapa(&clases.map(|(n, c, alfa)| {
        (
            n,
            if alfa == "00" {
                "#00000000".to_owned()
            } else {
                c.to_owned()
            },
        )
    }));
    s["color"]["franja_fondo"] = mapa(&clases.map(|(n, c, alfa)| (n, format!("{c}{alfa}"))));
    s["color"]["franja_fin"] = mapa(&clases.map(|(n, c, _)| (n, format!("{c}00"))));
    s["color"]["destello"] = mapa(&[
        ("ninguno", "#7fb68600".into()),
        ("gana", "#7fb6861f".into()),
        ("pierde", "#d953601f".into()),
    ]);
    let letra = a.letra_pie();
    let o = Obra {
        ancho: a.ancho,
        zoom,
    };
    let mut rotulos = serde_json::Map::new();
    let mut valores = serde_json::Map::new();
    for (i, nombre) in ESCALAS.iter().enumerate() {
        let (r, v) = (letra.rotulo * escala(i), letra.valor * escala(i));
        // La misma línea para los dos: comparten la base.
        let linea = linea_normal(letra.valor);
        rotulos.insert((*nombre).into(), o.fuente(600, r, letra.interletra, linea));
        valores.insert((*nombre).into(), o.fuente(650, v, -0.01, linea));
    }
    s["tipo"]["pie_rotulo"] = rotulos.into();
    s["tipo"]["pie_valor"] = valores.into();
    s["mov"]["desliza"] = json!({ "duracion": 320, "curva": [0.22, 0.9, 0.3, 1] });
    s["mov"]["fila"] = json!({ "duracion": 200, "curva": "salida" });
    s["mov"]["chip"] = json!({ "duracion": 450, "curva": "salida" });
    s["mov"]["corto"] = json!({ "duracion": 200, "curva": [0.25, 0.1, 0.25, 1] });
    s["mov"]["barrido"] = json!({ "duracion": BARRIDO_S * 1000.0, "curva": "salida" });
    s.to_string()
}

/// `linear-gradient(131deg, …)` en el rincón: dos bandas del color de la bandera.
fn cinta(o: &Obra, a: &Ajustes) -> Value {
    let (w, h) = if a.retransmision {
        ((a.ancho - 250.0).clamp(0.0, 180.0), 46.0_f32)
    } else {
        (130.0, 50.0)
    };
    let angulo = 131.0_f32.to_radians();
    let (dx, dy) = (angulo.sin(), -angulo.cos());
    let largo = (w * dx).abs() + (h * dy).abs();
    let centro = w / 2.0 * dx + h / 2.0 * dy;
    let cual = |i: usize| ["$color.cinta_a.{bandera}", "$color.cinta_b.{bandera}"][i].to_owned();
    let bandas = if a.retransmision {
        [
            (0.34, 0.48, "#c1121f4d".to_owned()),
            (0.57, 0.76, "#c1121f3b".to_owned()),
        ]
    } else {
        [(0.37, 0.54, cual(0)), (0.62, 0.79, cual(1))]
    };
    let mut hijos = Vec::new();
    if w > 0.0 {
        if a.retransmision {
            hijos.push(caja(
                "cinta_luz",
                con(
                    o.en(0.0, 0.0, w, h),
                    json!({
                        "fondo": degradado(110.0, &[("#c1121f00", 0.55), ("#c1121f29", 1.0)]),
                    }),
                ),
            ));
        }
        for (i, (desde, hasta, color)) in bandas.into_iter().enumerate() {
            let baja = (desde - 0.5) * largo + centro;
            let alta = (hasta - 0.5) * largo + centro;
            let todo = vec![(0.0, 0.0), (w, 0.0), (w, h), (0.0, h)];
            let banda = recorte(&recorte(&todo, dx, dy, baja), -dx, -dy, -alta);
            let puntos: Vec<[f32; 2]> = banda.iter().map(|(x, y)| [*x, *y]).collect();
            hijos.push(json!({
                "tipo": "linea", "id": format!("banda_{i}"), "vista": [w, h], "cerrada": true,
                "puntos": puntos,
                "estilo": con(o.en(0.0, 0.0, w, h), json!({ "fondo": color })),
            }));
        }
    }
    json!({
        "tipo": "caja", "id": "cinta", "estilo": o.en(a.ancho - w, 0.0, w, h), "hijos": hijos,
    })
}

/// Recorta un polígono convexo por el semiplano `nx·x + ny·y ≥ d`.
fn recorte(poligono: &[(f32, f32)], nx: f32, ny: f32, d: f32) -> Vec<(f32, f32)> {
    let mut salida = Vec::new();
    for (i, a) in poligono.iter().enumerate() {
        let b = poligono[(i + 1) % poligono.len()];
        let (da, db) = (nx * a.0 + ny * a.1 - d, nx * b.0 + ny * b.1 - d);
        if da >= 0.0 {
            salida.push(*a);
        }
        if (da >= 0.0) != (db >= 0.0) {
            let t = da / (da - db);
            salida.push((a.0 + (b.0 - a.0) * t, a.1 + (b.1 - a.1) * t));
        }
    }
    salida
}

/// Una columna de la unión de páginas: su métrica y cuál de las repetidas es.
type Clave = (Metrica, usize);

fn con_clave(a: &Ajustes) -> Vec<(Clave, Columna, f32)> {
    let mut x = 0.0;
    let mut veces: Vec<Metrica> = Vec::new();
    a.columnas
        .iter()
        .map(|c| {
            let n = veces.iter().filter(|m| **m == c.metrica).count();
            veces.push(c.metrica);
            let suya = ((c.metrica, n), *c, x);
            x += c.ancho;
            suya
        })
        .collect()
}

fn pagina(a: &Ajustes, todas: &[&Ajustes], es: bool, zoom: f32) -> Value {
    let o = Obra {
        ancho: a.ancho,
        zoom,
    };
    let mut claves: Vec<Clave> = Vec::new();
    for (clave, ..) in todas.iter().flat_map(|a| con_clave(a)) {
        if !claves.contains(&clave) {
            claves.push(clave);
        }
    }
    let mias = con_clave(a);
    let columnas: Vec<(Clave, Option<(Columna, f32)>)> = claves
        .iter()
        .map(|clave| {
            let mia = mias.iter().find(|(c, ..)| c == clave);
            (*clave, mia.map(|(_, c, x)| (*c, *x)))
        })
        .collect();
    let con_boxes = todas.iter().any(|a| a.boxes);

    let mut contenido = Vec::new();
    if con_boxes {
        contenido.push(sombra_del_carril(&o, a));
    }
    if a.banda_marca() > 0.0 {
        contenido.push(banda_marca(&o));
    }
    contenido.push(rotulos(&o, a, &columnas, es));
    if a.con_cabecera {
        contenido.push(sesion(&o, a));
    }
    contenido.push(mensaje(&o, a));
    contenido.push(tabla(&o, a, &columnas, con_boxes));
    if a.con_pie {
        contenido.push(pie(&o, a, es));
    }
    contenido.push(marco(&o));
    con_franjas(comun::panel(&o, a.alto(), contenido), a, zoom)
}

/// El panel común, con el alto según las franjas de clase y sin su borde: aquí
/// el marco va por encima de las filas.
fn con_franjas(mut panel: Value, a: &Ajustes, zoom: f32) -> Value {
    let estados = |campo: &str| -> Value {
        NUMERO_DE_FRANJAS
            .iter()
            .enumerate()
            .skip(1)
            .map(|(n, nombre)| {
                let alto = (a.alto() + n as f32 * FRANJA) * zoom;
                json!({ "cuando": format!("franjas={nombre}"), "estilo": { campo: alto } })
            })
            .collect()
    };
    if let Some(estilo) = panel["estilo"].as_object_mut() {
        estilo.remove("borde");
    }
    if a.multiclase {
        panel["estados"] = estados("alto");
    }
    if let Some(hijos) = panel["hijos"].as_array_mut() {
        hijos.retain(|h| h["id"] != "borde_brillo");
        for hijo in hijos.iter_mut().filter(|_| a.multiclase) {
            if hijo["id"] == "brillo" {
                hijo["estados"] = estados("alto");
            } else if hijo["id"] == "pausa" {
                hijo["estados"] = estados("arriba");
            }
        }
    }
    panel
}

/// Marco interior: un punto de blanco, más claro arriba.
fn marco(o: &Obra) -> Value {
    json!({
        "tipo": "caja", "id": "marco", "capa": true,
        "estilo": {
            "posicion": "absoluta", "izquierda": 0, "arriba": 0,
            "ancho": o.px(o.ancho), "alto": "100%",
            "borde": { "ancho": o.px(1.0), "color": "#ffffff1f" }, "radio": o.px(6.0),
        },
        "hijos": [caja("marco_arriba", con(
            o.en(5.0, 0.0, o.ancho - 10.0, 1.0),
            json!({ "fondo": "#ffffff23" }),
        ))],
    })
}

/// La cola de la sombra del panel sobre el carril (`shadow_strip`): losas de
/// cuatro puntos con el perfil de la gaussiana.
fn sombra_del_carril(o: &Obra, a: &Ajustes) -> Value {
    const SIGMA: f32 = 12.5;
    fn phi(x: f32) -> f32 {
        // Logística: se aparta menos de 0,01 de la normal.
        1.0 / (1.0 + (-1.702 * x).exp())
    }
    let losa = |id: &str, y: Value, alto: Value, fuerza: f32| {
        let paradas: Vec<(String, f32)> = (0..=8_u8)
            .map(|i| {
                let x = f32::from(i) / 8.0;
                let alfa = 0.48 * phi((-12.0 - x * CARRIL) / SIGMA) * fuerza;
                (format!("#000000{:02x}", (alfa * 255.0).round() as u8), x)
            })
            .collect();
        let paradas: Vec<(&str, f32)> = paradas.iter().map(|(c, x)| (c.as_str(), *x)).collect();
        let mut estilo = json!({
            "posicion": "absoluta", "izquierda": 0, "ancho": o.px(CARRIL),
            "alto": alto, "fondo": degradado(90.0, &paradas),
        });
        estilo.as_object_mut().into_iter().for_each(|e| {
            e.extend(y.as_object().cloned().unwrap_or_default());
        });
        caja(id, estilo)
    };
    let mut hijos = Vec::new();
    for i in 0..13_u8 {
        let y = f32::from(i) * 4.0;
        let fuerza = phi((y + 2.0 - 26.0) / SIGMA);
        hijos.push(losa(
            &format!("sombra_a{i}"),
            json!({ "arriba": o.px(y) }),
            json!(o.px(4.0)),
            fuerza,
        ));
    }
    let abajo = 28.0;
    hijos.push(losa(
        "sombra_medio",
        json!({ "arriba": o.px(52.0), "abajo": o.px(abajo) }),
        json!("auto"),
        1.0,
    ));
    for i in 0..7_u8 {
        let y = f32::from(i) * 4.0;
        // El borde de la sombra cae dos puntos por debajo del panel.
        let fuerza = phi((y + 2.0 + 2.0) / SIGMA);
        hijos.push(losa(
            &format!("sombra_b{i}"),
            json!({ "abajo": o.px(y) }),
            json!(o.px(4.0)),
            fuerza,
        ));
    }
    json!({
        "tipo": "caja", "id": "sombra_carril",
        "estilo": {
            "posicion": "absoluta", "izquierda": o.px(o.ancho), "arriba": 0,
            "ancho": if a.boxes { json!(o.px(CARRIL)) } else { json!(0) },
            "alto": "100%",
        },
        "hijos": if a.boxes { hijos } else {
            hijos.into_iter().map(|mut h| { h["estilo"]["ancho"] = json!(0); h }).collect()
        },
    })
}

fn logo(o: &Obra, x: f32, y: f32, lado: f32) -> Value {
    json!({ "tipo": "imagen", "id": "marca", "recurso": "marca", "estilo": o.en(x, y, lado, lado) })
}

fn banda_marca(o: &Obra) -> Value {
    json!({
        "tipo": "caja", "id": "banda_marca",
        "estilo": con(o.en(0.0, 0.0, o.ancho, BANDA_MARCA), json!({ "fondo": "#0000001a" })),
        "hijos": [
            caja("banda_marca_raya", con(o.en(0.0, BANDA_MARCA - 1.0, o.ancho, 1.0), json!({ "fondo": "#f5f5f51a" }))),
            logo(o, 10.0, 2.0, 18.0),
            en_base(o, ("banda_marca_nombre", "VANTARE"), (34.0, 100.0, 15.0), (700, 12.0, 0.075), TINTA, Lado::Izquierda),
        ],
    })
}

/// Marca, sesión, reloj y la clase del jugador.
fn sesion(o: &Obra, a: &Ajustes) -> Value {
    let alto = a.alto_de_sesion();
    let medio = alto / 2.0;
    // Lo que mide «VANTARE» en Inter 700 a 12, con su espaciado: el filete cae en
    // píxel entero.
    let nombre = 63.2;
    let linea_x = a_pixel(10.0 + 24.0 + 6.0 + nombre + 8.0);
    let base = |arriba: f32, linea: f32, tamano: f32| {
        (arriba + ascenso(tamano) + ((linea - linea_normal(tamano)) / 2.0).floor()).round()
    };
    let mut hijos = Vec::new();
    let mut tras = Vec::new();
    let viejo = |mut nodo: Value, color: &str| {
        let texto = if nodo["tipo"] == "texto" {
            &mut nodo
        } else {
            &mut nodo["hijos"][0]
        };
        texto["estados"] = json!([{ "cuando": "viejo", "estilo": { "color": color } }]);
        nodo
    };
    let x = if a.marca {
        hijos.push(logo(o, 10.0, medio - 12.0, 24.0));
        // En línea con lo demás: su ancho exacto solo lo sabe quien pinta.
        tras.push(en_fila(
            o,
            ("sesion_marca", "VANTARE"),
            base(medio - 6.0, 12.0, 12.0),
            (700, 12.0, 0.075),
            TINTA,
        ));
        // Aire, filete y aire.
        tras.push(caja(
            "sesion_hueco",
            json!({ "ancho": o.px(8.0 + 1.0 + 10.0), "encoger": 0 }),
        ));
        let arriba = medio - 15.0;
        hijos.push(caja(
            "sesion_filete",
            con(
                o.en(linea_x, arriba, 1.0, 30.0),
                json!({ "fondo": "#f5f5f53b" }),
            ),
        ));
        let mut tipo = en_fila(
            o,
            ("sesion_tipo", "{sesion}"),
            base(arriba, 7.0, 7.0),
            (600, 7.0, 0.16),
            "#b8bac0",
        );
        tipo["hijos"][0]["estilo"]["max_ancho"] = json!(o.px(68.0));
        // El reloj va debajo: su base cuenta desde donde acaba el tipo de sesión.
        let debajo = base(arriba, 7.0, 7.0) - ascenso(7.0) + linea_normal(7.0);
        let reloj = en_fila(
            o,
            ("sesion_reloj", "{reloj}"),
            base(arriba + 11.0, 19.0, 15.0) - debajo,
            (650, 15.0, -0.025),
            TINTA,
        );
        // Uno encima del otro: el hueco lo manda el más ancho.
        tras.push(json!({
            "tipo": "caja", "id": "sesion_contexto", "estilo": { "encoger": 0 },
            "hijos": [viejo(tipo, DORADO), viejo(reloj, APAGADO)],
        }));
        40.0
    } else {
        let comun = base(medio - linea_normal(17.0) / 2.0, linea_normal(17.0), 17.0);
        let tipo = en_fila(
            o,
            ("sesion_tipo", "{sesion}"),
            comun,
            (600, 10.0, 0.09),
            "#b8bac0",
        );
        let reloj = en_fila(
            o,
            ("sesion_reloj", "{reloj}"),
            comun,
            (700, 17.0, -0.025),
            TINTA,
        );
        tras.push(viejo(tipo, DORADO));
        tras.push(caja(
            "sesion_hueco",
            json!({ "ancho": o.px(7.0), "encoger": 0 }),
        ));
        tras.push(viejo(reloj, APAGADO));
        10.0
    };
    let arriba = a_pixel(medio - 10.5);
    let cabe = base(medio - 10.5 + 5.0, 11.0, 9.0) - arriba;
    let mut chip = en_fila(
        o,
        ("sesion_clase", "{clase}"),
        cabe,
        (700, 9.0, 0.02),
        "#ffffff",
    );
    chip["estilo"] = json!({
        "alto": o.px(21.0), "encoger": 0,
        "relleno": [o.px(cabe - ascenso(9.0)), o.px(6.0), 0, o.px(6.0)],
        "radio": [o.px(4.0), o.px(1.0), o.px(4.0), o.px(4.0)],
        "fondo": degradado(145.0, &[("#e32530", 0.0), ("#ba0f1b", 1.0)]),
    });
    tras.push(json!({
        "tipo": "caja", "id": "sesion_chip",
        "estilo": { "relleno": [o.px(arriba), 0, 0, o.px(8.0)], "encoger": 0 },
        "hijos": [chip],
    }));
    hijos.push(json!({
        "tipo": "caja", "id": "sesion_linea",
        "estilo": con(o.en(x, 0.0, (o.ancho - x).max(0.0), alto), json!({ "direccion": "fila", "alinear": "inicio" })),
        "hijos": tras,
    }));
    json!({
        "tipo": "caja", "id": "sesion",
        "estilo": o.en(0.0, a.banda_marca(), o.ancho, alto),
        "hijos": hijos,
    })
}

fn rotulos(o: &Obra, a: &Ajustes, columnas: &[(Clave, Option<(Columna, f32)>)], es: bool) -> Value {
    let alto = a.rotulos_reales();
    let mut hijos = vec![
        caja(
            "rotulos_luz",
            con(
                o.en(0.0, 0.0, o.ancho, alto),
                json!({ "fondo": degradado(180.0, &[("#ffffff05", 0.0), ("#ffffff00", 1.0)]) }),
            ),
        ),
        caja(
            "rotulos_raya",
            con(
                o.en(0.0, alto - 1.0, o.ancho, 1.0),
                json!({ "fondo": "#f5f5f51a" }),
            ),
        ),
    ];
    if a.retransmision {
        hijos.push(caja(
            "rotulos_fondo",
            con(
                o.en(0.0, 0.0, o.ancho, alto),
                json!({ "fondo": "#00000021" }),
            ),
        ));
    }
    if !a.con_cabecera {
        let ancho = if a.integrada { 120.0 } else { 0.0 };
        hijos.push(en_base(
            o,
            ("rotulo_identidad", rotulo(Metrica::Piloto, false, es)),
            (8.0, ancho, 18.0),
            (600, 8.0, 0.025),
            APAGADO,
            Lado::Izquierda,
        ));
    }
    let mut identidad = a.integrada;
    // La sesión ocupa las primeras columnas de identidad: esas no llevan rótulo.
    let sin_rotulo: Vec<Clave> = con_clave(a)
        .into_iter()
        .take_while(|((m, _), ..)| {
            identidad &= matches!(
                m,
                Metrica::Posicion | Metrica::Dorsal | Metrica::Piloto | Metrica::Clase
            );
            identidad
        })
        .map(|(c, ..)| c)
        .collect();
    for (clave, sitio) in columnas {
        let id = format!("rotulo_{}", nombre(*clave));
        let valor = if clave.0 == Metrica::Gap {
            "{rotulo_gap}"
        } else {
            rotulo(clave.0, false, es)
        };
        let sitio = sitio.filter(|_| !sin_rotulo.contains(clave));
        hijos.push(if a.retransmision {
            rotulo_de_retransmision(o, (&id, valor), clave.0, sitio, alto)
        } else {
            rotulo_suelto(o, (&id, valor), clave.0, sitio, alto)
        });
    }
    visible(
        json!({
            "tipo": "caja", "id": "rotulos",
            "estilo": o.en(0.0, a.tabla_y(), o.ancho, alto),
            "hijos": hijos,
        }),
        "!vacia",
    )
}

fn rotulo_de_retransmision(
    o: &Obra,
    texto: (&str, &str),
    m: Metrica,
    sitio: Option<(Columna, f32)>,
    alto: f32,
) -> Value {
    let lado = match m {
        Metrica::Posicion | Metrica::Dorsal | Metrica::Gap => Lado::Centro,
        Metrica::Piloto => Lado::Izquierda,
        _ => Lado::Derecha,
    };
    let margen = if m == Metrica::Piloto { 24.0 } else { 8.0 };
    // Centrado, puede usar los márgenes de su columna.
    let (x, w) = sitio.map_or((0.0, 0.0), |(c, x)| match lado {
        Lado::Centro => (x, c.ancho),
        Lado::Izquierda => (x + margen, c.ancho - margen - 8.0),
        Lado::Derecha => (x, c.ancho - 8.0),
    });
    en_base(
        o,
        texto,
        (x, w, base_centrada(alto, 8.0)),
        (600, 8.0, 0.025),
        "#bdbfc4",
        lado,
    )
}

/// Rótulo con su raya de 17 puntos debajo.
fn rotulo_suelto(
    o: &Obra,
    (id, valor): (&str, &str),
    m: Metrica,
    sitio: Option<(Columna, f32)>,
    alto: f32,
) -> Value {
    let lado = match m {
        Metrica::Gap => Lado::Centro,
        Metrica::Piloto => Lado::Izquierda,
        _ => sitio.and_then(|(c, _)| c.lado).unwrap_or(Lado::Derecha),
    };
    let arriba = (alto - 1.0 - 14.0) / 2.0 + 2.0;
    let base = (arriba + ascenso(8.0)).round();
    let (x, w) = sitio.map_or((0.0, 0.0), |(c, x)| match lado {
        Lado::Centro => (x, c.ancho),
        Lado::Izquierda => (x + 8.0, c.ancho - 8.0),
        Lado::Derecha => (x, c.ancho - 8.0),
    });
    let hay = w > 0.0;
    let mut letra = texto_de_rotulo(o, valor);
    if m == Metrica::Mejor {
        letra["estados"] = json!([{ "cuando": "al_mejor", "estilo": { "color": TINTA } }]);
    }
    let raya = a_pixel(arriba + 13.0) - (base - ascenso(8.0)) - linea_normal(8.0);
    json!({
        "tipo": "caja", "id": id,
        "estilo": con(o.en(x, base - ascenso(8.0), w, 14.0), json!({
            "direccion": "fila", "justificar": lado.alinear(),
        })),
        "hijos": [{
            "tipo": "caja", "id": "rotulo_grupo",
            "estilo": {
                "alinear": if m == Metrica::Gap { "centro" } else { "inicio" },
                "max_ancho": if hay { json!("100%") } else { json!(0) }, "min_ancho": 0,
            },
            // La raya es una caja dentro de otra: así baja sin moverse el texto.
            "hijos": [letra, {
                "tipo": "caja", "id": "rotulo_raya",
                "estilo": { "relleno": [o.px(raya), 0, 0, 0] },
                "hijos": [caja("rotulo_trazo", json!({
                    "ancho": if hay { json!(o.px(17.0)) } else { json!(0) },
                    "alto": o.px(1.0), "fondo": "#f5f5f559",
                }))],
            }],
        }],
    })
}

fn texto_de_rotulo(o: &Obra, valor: &str) -> Value {
    texto(
        "rotulo_texto",
        valor,
        json!({
            "tipo": o.fuente(600, 8.0, 0.14, linea_normal(8.0)), "color": "#bdbfc4",
            "max_ancho": "100%", "encoger": 1, "min_ancho": 0,
        }),
    )
}

/// Un texto en lugar de la tabla.
fn mensaje(o: &Obra, a: &Ajustes) -> Value {
    let sesion = if a.con_cabecera {
        a.alto_de_sesion()
    } else {
        0.0
    };
    let base = a.banda_marca() + 2.0 * sesion + 10.0 + ascenso(12.0);
    en_base(
        o,
        ("mensaje", "{mensaje}"),
        (12.0, o.ancho - 24.0, base.round()),
        (700, 12.0, 0.0),
        DORADO,
        Lado::Izquierda,
    )
}

fn nombre((m, n): Clave) -> String {
    let m = match m {
        Metrica::Posicion => "posicion",
        Metrica::Dorsal => "dorsal",
        Metrica::Piloto => "piloto",
        Metrica::Clase => "clase",
        Metrica::Gap => "gap",
        Metrica::Intervalo => "intervalo",
        Metrica::Vuelta => "vuelta",
        Metrica::Ultima => "ultima",
        Metrica::Mejor => "mejor",
        Metrica::Boxes => "boxes",
    };
    format!("{m}{n}")
}

fn tabla(
    o: &Obra,
    a: &Ajustes,
    columnas: &[(Clave, Option<(Columna, f32)>)],
    con_boxes: bool,
) -> Value {
    let ancha = |y: f32, alto: f32| o.en(0.0, y, o.ancho, alto);
    let si = |id: &str, estilo: Value, cuando: &str, pintura: Value| {
        let mut nodo = caja(id, estilo);
        nodo["estados"] = json!([{ "cuando": cuando, "estilo": pintura }]);
        nodo
    };
    let jugador = if a.retransmision {
        json!({ "fondo": "#bfc2ca3b", "radio": o.px(6.0) })
    } else {
        json!({ "fondo": "#bfc2ca2b" })
    };
    let mut celdas = vec![
        si("jugador_fondo", ancha(0.0, FILA), "fila.jugador", jugador),
        si(
            "jugador_luz",
            ancha(0.0, FILA),
            "fila.jugador",
            json!({ "fondo": degradado(180.0, &[("#ffffff0a", 0.0), ("#ffffff00", 0.6)]) }),
        ),
    ];
    let mut destello = caja(
        "destello",
        con(
            ancha(0.0, FILA),
            json!({ "fondo": "$color.destello.{fila.destello}" }),
        ),
    );
    destello["transiciones"] = json!({ "fondo": "$mov.chip" });
    celdas.push(destello);
    celdas.push(si(
        "raya_arriba",
        ancha(0.0, 1.0),
        "fila.raya=jugador",
        json!({ "fondo": "#ffffff21" }),
    ));
    let mut raya = caja("raya_abajo", ancha(FILA - 1.0, 1.0));
    raya["estados"] = json!([
        { "cuando": "fila.raya=jugador", "estilo": { "fondo": "#ffffff14" } },
        { "cuando": "fila.raya=normal", "estilo": { "fondo": "#f5f5f51a" } },
    ]);
    celdas.push(raya);
    for (clave, sitio) in columnas {
        celda(o, a, *clave, *sitio, &mut celdas);
    }
    if !a.retransmision {
        celdas.push(si(
            "jugador_marca",
            o.en(3.0, (FILA - 20.0) / 2.0, 2.0, 20.0),
            "fila.jugador",
            json!({ "fondo": "#ed2431" }),
        ));
    }
    if a.multiclase {
        franja(o, &mut celdas);
    }
    if con_boxes {
        celdas.push(insignia_de_boxes(o, a));
    }
    let mut filas = comun::filas(o, FILA, &celdas);
    if a.multiclase {
        filas["plantilla"]["estados"] =
            json!([{ "cuando": "fila.franja", "estilo": { "alto": o.px(FRANJA) } }]);
    }
    filas["estilo"] = o.en(0.0, a.tabla_y() + a.rotulos_reales(), o.ancho, 0.0);
    // Sin alto propio: el de sus filas.
    filas["estilo"]["alto"] = json!("auto");
    filas
}

fn franja(o: &Obra, celdas: &mut Vec<Value>) {
    let mut fondo = caja("franja_fondo", o.en(0.0, 0.0, o.ancho, FRANJA));
    // Un degradado no puede llevar colores del modelo: un estado por clase.
    fondo["estados"] = [
        ("hyper", "#e63946"),
        ("lmp", "#5b8bd6"),
        ("gt", DORADO),
        ("otra", APAGADO),
    ]
    .map(|(clase, color)| {
        let alfa = if clase == "otra" { "0d" } else { "1c" };
        json!({ "cuando": format!("fila.franja_clase={clase}"), "estilo": { "fondo":
            degradado(180.0, &[(&format!("{color}{alfa}"), 0.0), (&format!("{color}00"), 1.0)]),
        }})
    })
    .to_vec()
    .into();
    celdas.push(fondo);
    for (id, y) in [("franja_arriba", 0.0), ("franja_abajo", FRANJA - 1.0)] {
        let mut raya = caja(id, o.en(0.0, y, o.ancho, 1.0));
        raya["estados"] = json!([{ "cuando": "fila.franja", "estilo": { "fondo": "#f5f5f51a" } }]);
        celdas.push(raya);
    }
    let color = "$color.franja.{fila.franja_clase}";
    celdas.push(caja(
        "franja_marca",
        con(o.en(10.0, 7.0, 2.0, 14.0), json!({ "fondo": color })),
    ));
    celdas.push(en_base(
        o,
        ("franja_nombre", "{fila.franja_nombre}"),
        (20.0, o.ancho - 32.0, 18.0),
        (700, 9.0, 0.14),
        color,
        Lado::Izquierda,
    ));
}

fn celda(
    o: &Obra,
    a: &Ajustes,
    clave: Clave,
    sitio: Option<(Columna, f32)>,
    celdas: &mut Vec<Value>,
) {
    let id = nombre(clave);
    let (x, w) = sitio.map_or((0.0, 0.0), |(c, x)| (x, c.ancho));
    let hay = sitio.is_some();
    let elegido = sitio.and_then(|(c, _)| c.lado);
    let base = base_centrada(FILA, 14.0);
    // Los márgenes de la celda: sin columna, nada.
    let dentro = |izquierda: f32, derecha: f32| {
        if hay {
            (x + izquierda, (w - izquierda - derecha).max(0.0))
        } else {
            (0.0, 0.0)
        }
    };
    let cuerpo = |peso: u16| (peso, 14.0, -0.025);
    match clave.0 {
        Metrica::Posicion => {
            let (x, w) = dentro(4.0, 4.0);
            let mut celda = en_base(
                o,
                (&id, "{fila.posicion}"),
                (x, w, base),
                (600, 14.0, -0.02),
                "#b9bbc1",
                elegido.unwrap_or(Lado::Centro),
            );
            celda["estados"] =
                json!([{ "cuando": "fila.jugador", "estilo": { "color": "#ffffff" } }]);
            celdas.push(celda);
        }
        Metrica::Dorsal => {
            // Tres cifras no caben entre los márgenes: puede usarlos.
            let lado = elegido.unwrap_or(Lado::Centro);
            let (x, w) = match lado {
                Lado::Izquierda => dentro(8.0, 0.0),
                Lado::Centro => dentro(0.0, 0.0),
                Lado::Derecha => dentro(0.0, 8.0),
            };
            celdas.push(en_base(
                o,
                (&id, "{fila.dorsal}"),
                (x, w, base_centrada(FILA, 11.0)),
                (600, 11.0, -0.025),
                "#a5a5ab",
                lado,
            ));
        }
        Metrica::Piloto => piloto(o, a, &id, (x, w), elegido, celdas),
        Metrica::Gap => celdas.push(gap(o, &id, dentro(0.0, 0.0))),
        Metrica::Mejor => mejor(o, a, &id, (x, w), elegido, celdas),
        Metrica::Ultima | Metrica::Vuelta | Metrica::Intervalo | Metrica::Clase => {
            let (campo, peso, color, lado) = match clave.0 {
                Metrica::Ultima => ("{fila.ultima}", 600, "#e6e5e9", Lado::Derecha),
                Metrica::Vuelta => ("{fila.vuelta}", 650, TINTA, Lado::Derecha),
                Metrica::Intervalo => ("{fila.intervalo}", 650, TINTA, Lado::Derecha),
                _ => ("{fila.clase}", 650, TINTA, Lado::Centro),
            };
            let de_vuelta = clave.0 == Metrica::Ultima;
            if de_vuelta && a.retransmision {
                celdas.push(tarjeta(o, &id, x, w));
            }
            let lado = elegido.unwrap_or(lado);
            let margen = if de_vuelta && a.retransmision {
                11.0
            } else {
                8.0
            };
            // «Hypercar» no cabe en su columna: usa los márgenes de las de al lado.
            let (x, w) = if clave.0 == Metrica::Clase && lado == Lado::Centro && hay {
                (x - 8.0, w + 16.0)
            } else {
                (x, w)
            };
            celdas.push(en_base(
                o,
                (&id, campo),
                (
                    con_margen(x, w, margen, lado),
                    ancho_con_margen(w, margen, lado),
                    base,
                ),
                cuerpo(peso),
                color,
                lado,
            ));
        }
        Metrica::Boxes => {}
    }
}

/// Un valor alineado a un lado conserva ese margen y puede crecer hacia el otro.
fn con_margen(x: f32, w: f32, margen: f32, lado: Lado) -> f32 {
    if w > 0.0 && lado == Lado::Izquierda {
        x + margen
    } else {
        x
    }
}

fn ancho_con_margen(w: f32, margen: f32, lado: Lado) -> f32 {
    match lado {
        _ if w <= 0.0 => 0.0,
        Lado::Centro => w,
        Lado::Izquierda | Lado::Derecha => w - margen,
    }
}

/// El fondo de los tiempos de vuelta en la plantilla de retransmisión.
fn tarjeta(o: &Obra, id: &str, x: f32, w: f32) -> Value {
    let hay = w > 0.0;
    let mut tarjeta = caja(
        &format!("{id}_tarjeta"),
        o.en(x + 6.0, 2.0, if hay { w - 12.0 } else { 0.0 }, 26.0),
    );
    tarjeta["estilo"]["radio"] = json!(o.px(6.0));
    // Solo en las filas de coches, no en las franjas de clase.
    tarjeta["estados"] = json!([{ "cuando": "!fila.franja", "estilo": {
        "fondo": degradado(145.0, &[("#ffffff17", 0.0), ("#ffffff08", 0.65)]),
    }}]);
    tarjeta
}

fn piloto(
    o: &Obra,
    a: &Ajustes,
    id: &str,
    (x, w): (f32, f32),
    elegido: Option<Lado>,
    celdas: &mut Vec<Value>,
) {
    let margen = if a.retransmision { 24.0 } else { 8.0 };
    // A la derecha quedan 19 puntos para «+2» y 7 de aire.
    let sitio = (w - margen - 8.0 - 26.0).max(0.0);
    celdas.push(en_base(
        o,
        (id, "{fila.piloto}"),
        (x + margen, sitio, base_centrada(FILA, 14.0)),
        (700, 14.0, -0.025),
        TINTA,
        elegido.unwrap_or(Lado::Izquierda),
    ));
    let hay = w > 0.0;
    let fin = x + 8.0 + sitio + 26.0;
    let mut aviso = en_base(
        o,
        (&format!("{id}_aviso"), "{fila.aviso}"),
        (
            fin - 26.0,
            if hay { 26.0 } else { 0.0 },
            base_centrada(FILA, 9.0),
        ),
        (700, 9.0, -0.039),
        "#f5f5f500",
        Lado::Derecha,
    );
    aviso["estados"] = json!([{ "cuando": "fila.aviso_visible", "estilo": { "color": TINTA } }]);
    aviso["transiciones"] = json!({ "color": "$mov.chip" });
    celdas.push(aviso);
    let raya = |fuerza: (&str, &str)| degradado(90.0, &[(fuerza.0, 0.0), (fuerza.1, 0.8)]);
    let mut duelo = caja(
        &format!("{id}_duelo"),
        con(
            o.en(x + 8.0, FILA - 3.0, (w - 16.0).max(0.0), 2.0),
            json!({ "fondo": raya(("#e2c56800", "#e2c56800")) }),
        ),
    );
    duelo["estados"] = json!([{ "cuando": "fila.duelo", "estilo": { "fondo": raya(("#e2c5688c", "#e2c5681a")) } }]);
    duelo["transiciones"] = json!({ "fondo": "$mov.corto" });
    celdas.push(duelo);
}

/// Número y unidad, centrados juntos.
fn gap(o: &Obra, id: &str, (x, w): (f32, f32)) -> Value {
    let base = base_centrada(FILA, 14.0);
    let mut numero = en_fila(
        o,
        ("gap_numero", "{fila.gap}"),
        base,
        (650, 14.0, -0.025),
        TINTA,
    );
    numero["hijos"][0]["estados"] = json!([{ "cuando": "al_mejor", "estilo": {
        "tipo": o.fuente(500, 14.0, -0.025, linea_normal(14.0)), "color": "#bdbdc2",
    }}]);
    let mut unidad = en_fila(
        o,
        ("gap_unidad", "{fila.gap_unidad}"),
        base,
        (500, 9.0, 0.0),
        "#aaa9af",
    );
    // Sin unidad no hay hueco que contar.
    let mut con_hueco = unidad["estilo"]["relleno"].clone();
    con_hueco[3] = json!(o.px(2.0));
    unidad["estados"] =
        json!([{ "cuando": "fila.en_segundos", "estilo": { "relleno": con_hueco } }]);
    let hijos = [numero, unidad].map(|mut n| {
        n["hijos"][0]["estilo"]["ancho"] = if w > 0.0 { json!("auto") } else { json!(0) };
        n
    });
    json!({
        "tipo": "caja", "id": id,
        "estilo": con(o.en(x, 0.0, w, FILA), json!({ "direccion": "fila", "justificar": "centro" })),
        "hijos": hijos,
    })
}

fn mejor(
    o: &Obra,
    a: &Ajustes,
    id: &str,
    (x, w): (f32, f32),
    elegido: Option<Lado>,
    celdas: &mut Vec<Value>,
) {
    let hay = w > 0.0;
    let mitad = w / 2.0;
    // El barrido de mejora cruza la celda de lado a lado, sin salirse.
    let luz = |color: &str, fuerza: &str| {
        let (nada, pico) = (format!("{color}00"), format!("{color}{fuerza}"));
        degradado(100.0, &[(&nada, 0.0), (&pico, 0.5), (&nada, 1.0)])
    };
    let mut barrido = caja(
        &format!("{id}_barrido"),
        con(
            o.en(x, 1.0, mitad, FILA - 2.0),
            json!({ "opacidad": 0, "x": 0, "fondo": luz("#7fb686", "59") }),
        ),
    );
    let paso = |cual: &str, fondo: Value| {
        json!({
            "cuando": format!("fila.barrido={cual}"),
            "estilo": { "x": o.px(mitad), "fondo": fondo },
            // La segunda mitad en cero: si nadie lo apaga a tiempo, no se repite.
            "bucle": { "propiedad": "opacidad", "valores": [0, 0.7, 0.35, 0, 0, 0, 0], "duracion": 2.0 * BARRIDO_S * 1000.0 },
        })
    };
    barrido["estados"] = json!([
        paso("personal", luz("#7fb686", "59")),
        paso("sesion", luz("#b990e8", "73")),
    ]);
    barrido["transiciones"] = json!({ "x": "$mov.barrido" });
    celdas.push(barrido);
    if a.retransmision {
        celdas.push(tarjeta(o, id, x, w));
    }
    let lado = elegido.unwrap_or(Lado::Derecha);
    let margen = if a.retransmision { 11.0 } else { 8.0 };
    let mut tiempo = en_base(
        o,
        (id, "{fila.mejor}"),
        (
            con_margen(x, w, margen, lado),
            ancho_con_margen(w, margen, lado),
            base_centrada(FILA, 14.0),
        ),
        (600, 14.0, -0.025),
        "#e6e5e9",
        lado,
    );
    tiempo["estados"] = json!([
        { "cuando": "al_mejor", "estilo": {
            "tipo": o.fuente(650, 14.0, -0.025, linea_normal(14.0)), "color": TINTA,
        }},
        { "cuando": "fila.mejor_sesion", "estilo": { "color": "#c9b1e9" } },
    ]);
    celdas.push(tiempo);
    let mut rombo = en_base(
        o,
        (&format!("{id}_rombo"), "{fila.rombo}"),
        (
            x + w - 15.0,
            if hay { 12.0 } else { 0.0 },
            3.0 + ascenso(6.0),
        ),
        (400, 6.0, 0.0),
        "#bd9be800",
        Lado::Derecha,
    );
    rombo["estados"] = json!([{ "cuando": "fila.mejor_sesion", "estilo": { "color": "#bd9be8" } }]);
    rombo["transiciones"] = json!({ "color": "$mov.corto" });
    celdas.push(rombo);
}

/// «PIT» en el carril, junto a su fila.
fn insignia_de_boxes(o: &Obra, a: &Ajustes) -> Value {
    // El carril cuenta desde el alto declarado de los rótulos, no desde el real.
    let y = (FILA - 26.0) / 2.0 + a.rotulos() - a.rotulos_reales();
    let radio = o.px(3.0);
    let hay = a.boxes;
    let ancho = |w: f32| if hay { json!(o.px(w)) } else { json!(0) };
    let mut insignia = json!({
        "tipo": "caja", "id": "boxes", "capa": true,
        "estilo": con(o.en(o.ancho, y, 0.0, 26.0), json!({
            "ancho": ancho(CARRIL),
            "opacidad": 0, "x": o.px(-5.0), "fondo": TINTA_PIT, "radio": [0, radio, radio, 0],
            "sombra": { "sombra": { "color": "#e2c56838", "desenfoque": o.px(4.0), "x": 0, "y": 0 } },
        })),
        "hijos": [
            caja("boxes_dentro", con(o.en(1.0, 2.0, 0.0, 22.0), json!({
                "ancho": ancho(CARRIL - 3.0),
                "fondo": DORADO, "radio": [0, o.px(1.0), o.px(1.0), 0],
            }))),
            en_base(
                o,
                ("boxes_texto", "{fila.pit}"),
                (1.0, if hay { CARRIL - 3.0 } else { 0.0 }, (9.0 + ascenso(8.0) - 1.0).round()),
                (800, 8.0, 0.08),
                TINTA_PIT,
                Lado::Centro,
            ),
        ],
    });
    insignia["estados"] =
        json!([{ "cuando": "fila.en_boxes", "estilo": { "opacidad": 1, "x": 0 } }]);
    insignia["transiciones"] = json!({ "opacidad": "$mov.corto", "x": "$mov.corto" });
    insignia
}

fn pie(o: &Obra, a: &Ajustes, es: bool) -> Value {
    let Some(datos) = a.pie_sencillo else {
        return celdas_del_pie(o, a);
    };
    let base = PIE - 6.0;
    let mut parejas = Vec::new();
    for (i, dato) in datos.into_iter().flatten().enumerate() {
        let (rotulo, campo) = match (dato, es) {
            (Info::Pista, true) => ("PISTA", "{pie_pista}"),
            (Info::Pista, false) => ("TRACK", "{pie_pista}"),
            (Info::Vueltas, true) => ("V. REST. EST.", "{pie_vueltas}"),
            (Info::Vueltas, false) => ("EST. LAPS LEFT", "{pie_vueltas}"),
        };
        let mut valor = en_fila(o, ("valor", campo), base, (600, 10.0, -0.015), "#e8e8ed");
        // Un circuito de nombre largo se recorta: nunca se sale del panel.
        valor["estilo"]["encoger"] = json!(1);
        valor["estilo"]["min_ancho"] = json!(0);
        parejas.push(json!({
            "tipo": "caja", "id": format!("pareja_{i}"),
            "estilo": { "direccion": "fila", "hueco": o.px(5.0), "encoger": 1, "min_ancho": 0 },
            "hijos": [
                en_fila(o, ("rotulo", rotulo), base, (600, 7.0, 0.055), "#a7a9b0"),
                valor,
            ],
        }));
    }
    fondo_del_pie(
        o,
        vec![json!({
            "tipo": "caja", "id": "pie_linea",
            "estilo": con(o.en(10.0, 0.0, o.ancho - 20.0, PIE), json!({
                "direccion": "fila", "justificar": "centro", "hueco": o.px(16.0),
            })),
            "hijos": parejas,
        })],
    )
}

/// Va en su capa: tapa el punto de la última fila que se mete debajo.
fn fondo_del_pie(o: &Obra, mas: Vec<Value>) -> Value {
    let mut hijos = vec![caja(
        "pie_raya",
        con(
            o.en(0.0, 0.0, o.ancho, 1.0),
            json!({ "fondo": "#f5f5f51a" }),
        ),
    )];
    hijos.extend(mas);
    json!({
        "tipo": "caja", "id": "pie", "capa": true,
        "estilo": {
            "posicion": "absoluta", "izquierda": 0, "abajo": 0,
            "ancho": o.px(o.ancho), "alto": o.px(PIE), "fondo": "#00000026",
        },
        "hijos": hijos,
    })
}

/// Celdas elegidas por el usuario, colocadas por el modelo.
fn celdas_del_pie(o: &Obra, a: &Ajustes) -> Value {
    let letra = a.letra_pie();
    let linea = linea_normal(letra.valor);
    let celdas = (0..CELDAS).map(|n| {
        let suyo = |id: &str, campo: &str, tipo: &str, color: &str, viejo: &str| {
            let mut t = texto(
                id,
                &format!("{{c{n}_{campo}}}"),
                json!({
                    "tipo": format!("$tipo.{tipo}.{{pie_escala}}"), "color": color, "encoger": 0,
                }),
            );
            t["estados"] =
                json!([{ "cuando": format!("c{n}_viejo"), "estilo": { "color": viejo } }]);
            t
        };
        json!({
            "tipo": "caja", "id": format!("celda_{n}"),
            "estilo": {
                "posicion": "absoluta", "izquierda": 0, "arriba": 0, "alto": o.px(linea),
                "direccion": "fila", "hueco": o.px(letra.pareja),
                "x": format!("{{c{n}_x}}"), "y": format!("{{c{n}_y}}"),
            },
            "hijos": [
                suyo("rotulo", "e", "pie_rotulo", APAGADO, "#b9b9bd99"),
                suyo("valor", "v", "pie_valor", TINTA, "#f5f5f599"),
            ],
        })
    });
    if !a.celdas_propias {
        // Mismo pie, con la base a 15 puntos.
        let sitio = json!({
            "tipo": "caja", "id": "pie_celdas",
            "estilo": o.en(0.0, 15.0 - ascenso(letra.valor), o.ancho, linea),
            "hijos": celdas.collect::<Vec<_>>(),
        });
        return fondo_del_pie(o, vec![sitio]);
    }
    let alto = |lineas: usize| 16.0 + letra.valor + (lineas - 1) as f32 * (letra.valor + 4.0);
    json!({
        "tipo": "caja", "id": "pie", "capa": true,
        "estilo": {
            "posicion": "absoluta", "izquierda": 0, "abajo": 0,
            "ancho": o.px(o.ancho), "alto": o.px(alto(1)),
        },
        "estados": (1..=CELDAS).map(|n| json!({
            "cuando": format!("pie_lineas={}", NUMERO_DE_LINEAS[n - 1]),
            "estilo": { "alto": o.px(alto(n)) },
        })).collect::<Vec<_>>(),
        "hijos": [
            caja("pie_raya", con(o.en(0.0, 0.0, o.ancho, 1.0), json!({ "fondo": "#f5f5f51a" }))),
            {
                "tipo": "caja", "id": "pie_celdas",
                "estilo": o.en(0.0, 8.0, o.ancho, linea),
                "hijos": celdas.collect::<Vec<_>>(),
            },
        ],
    })
}
