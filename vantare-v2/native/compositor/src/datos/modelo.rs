//! Modelo del relativo (contrato `relativo/1`) a partir de una foto. La
//! selección, el orden, las diferencias, las vueltas y los boxes salen de
//! `vantare_domain::relative`, igual que en el Relative actual; aquí solo se
//! formatean los textos que hoy produce `native/ui/src/relative/vantare.rs`.
//! Sale de `examples/relativo/nucleo.rs`, con los ajustes del usuario.

use std::collections::HashMap;

use serde_json::{Value, json};
use vantare_domain::DriverRating;
use vantare_domain::format::{Language, PLACEHOLDER, Preferences, waiting_text};
use vantare_domain::relative::{self, Banner, Board, PitExit, Row, Side};
use vantare_domain::widget_settings::columns::MAX_CHARS_LIMIT;
use vantare_domain::widget_settings::look::{Accent, Look, Tone};
use vantare_domain::widget_settings::relative::{Settings, vantare_template};
use vantare_domain::{CarId, Snapshot, SourceState};

use super::{diseno, eficiencia};

/// Umbral de `cerca`: menos de un segundo del jugador en valor absoluto.
const CERCA_S: f64 = 1.0;
/// Sin fuente más que esto, la tabla congelada ya no vale.
const CADUCA_S: f64 = 30.0;
/// Puntos que admite la tira: el tope de una lista del motor.
const PUNTOS: usize = 128;
/// Cuánto se mantiene un destello; la transición de color sube y baja en otro tanto.
const DESTELLO_S: f64 = 0.7;
/// Medio periodo del pulso de tráfico (`relative.pulse_ms` / 2).
const PULSO_S: f64 = 0.6;

/// Columna colocable, en el orden del usuario; el punto de clase va siempre primero.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Columna {
    Posicion,
    Dorsal,
    Piloto,
    Vueltas,
    Valoracion,
    Seguridad,
    Tendencia,
    Gap,
}

impl Columna {
    fn de(metrica: &str) -> Option<Self> {
        Some(match metrica {
            "position" => Self::Posicion,
            "carNumber" | "driverNumber" => Self::Dorsal,
            "driverName" => Self::Piloto,
            "lapDelta" => Self::Vueltas,
            "driverRating" => Self::Valoracion,
            "safetyRating" => Self::Seguridad,
            "trend" => Self::Tendencia,
            "gap" => Self::Gap,
            _ => return None,
        })
    }
}

/// Ajustes del usuario ya resueltos (`Options` del pintor actual).
#[derive(Clone, Debug, PartialEq)]
pub struct Ajustes {
    pub prefs: Preferences,
    pub contenido: relative::Content,
    pub marca: bool,
    pub aspecto: Look,
    pub tono: Tone,
    pub acento: Accent,
    /// Columnas visibles de izquierda a derecha.
    pub columnas: Vec<Columna>,
    pub coche: bool,
    pub tira: bool,
    /// `widthPreset` del piloto.
    pub ancho_piloto: String,
    /// Tamaño elegido respecto al natural; lo fija quien coloca la ventana.
    pub zoom: f32,
    /// Columnas de Eficiencia: (métrica, ancho, alineación); `None`, las fijas.
    pub columnas_eficiencia: Option<Vec<(String, String, Option<String>)>>,
    /// Celdas de pie elegidas (solo Eficiencia).
    pub pie: Vec<String>,
    nombre_modo: String,
    nombre_max: usize,
}

impl Ajustes {
    pub fn de(ajustes: &Settings, prefs: Preferences) -> Self {
        let ajustes = ajustes.normalized();
        let columnas = ajustes
            .columns
            .clone()
            .unwrap_or_else(|| vantare_template("standard"));
        let activa = |id: &str| columnas.iter().any(|c| c.enabled && c.metric_id == id);
        let mut orden: Vec<Columna> = Vec::new();
        for c in &columnas {
            if let Some(columna) = Columna::de(&c.metric_id)
                && (c.enabled || columna == Columna::Piloto)
                && !orden.contains(&columna)
            {
                orden.push(columna);
            }
        }
        if !orden.contains(&Columna::Piloto) {
            let i = orden
                .iter()
                .position(|c| *c == Columna::Dorsal)
                .map_or(0, |i| i + 1);
            orden.insert(i, Columna::Piloto);
        }
        let piloto = columnas.iter().find(|c| c.metric_id == "driverName");
        Self {
            prefs,
            contenido: relative::Content {
                range_ahead: ajustes.range_ahead,
                range_behind: ajustes.range_behind,
                same_class: ajustes.class_scope == "sameClass",
                include_player: ajustes.include_player,
            },
            marca: ajustes.brand_visible == Some(true),
            aspecto: ajustes.design_system,
            tono: ajustes.style,
            acento: ajustes.accent,
            columnas: orden,
            coche: activa("vehicle"),
            tira: activa("trackStrip"),
            zoom: 1.0,
            columnas_eficiencia: ajustes.columns.as_ref().map(|columnas| {
                columnas
                    .iter()
                    .filter(|c| {
                        c.enabled
                            && [
                                "position",
                                "class",
                                "carNumber",
                                "driverName",
                                "gap",
                                "bestLap",
                                "lastLap",
                            ]
                            .contains(&c.metric_id.as_str())
                    })
                    .take(7)
                    .map(|c| {
                        (
                            c.metric_id.clone(),
                            c.width_preset.clone(),
                            c.style.align.clone(),
                        )
                    })
                    .collect()
            }),
            pie: ajustes.footer_slots.clone(),
            ancho_piloto: piloto.map_or_else(String::new, |c| c.width_preset.clone()),
            nombre_modo: piloto.map_or_else(String::new, |c| c.format.mode.clone()),
            nombre_max: piloto
                .and_then(|c| c.format.max_chars)
                .unwrap_or(16)
                .min(MAX_CHARS_LIMIT),
        }
    }

    pub fn huecos(&self) -> usize {
        self.contenido.range_ahead + self.contenido.range_behind + 1
    }

    pub fn tiene(&self, columna: Columna) -> bool {
        self.columnas.contains(&columna)
    }

    /// El piloto en mayúsculas; con columnas propias, en el formato elegido.
    pub(super) fn nombre_eficiencia(&self, nombre: &str) -> String {
        if self.columnas_eficiencia.is_some() {
            vantare_domain::standings::driver_name(nombre, &self.nombre_modo, self.nombre_max)
                .to_uppercase()
        } else {
            nombre.to_uppercase()
        }
    }

    fn es(&self) -> bool {
        self.prefs.language == Language::Es
    }
}

/// La tabla común; la misma llamada que hace el widget actual.
pub fn tablero(foto: &Snapshot, ajustes: &Ajustes) -> Board {
    relative::project_configured(foto, ajustes.prefs, ajustes.contenido, &ajustes.pie)
}

/// Modelo para una foto. `filas` lleva un elemento por hueco (también vacíos);
/// sin jugador o sin fuente no hay filas y el pie dice que se espera.
pub fn modelo(foto: &Snapshot, ajustes: &Ajustes) -> Value {
    if ajustes.aspecto == Look::Eficiencia {
        return eficiencia::modelo(foto, ajustes);
    }
    let board = tablero(foto, ajustes);
    let es = ajustes.es();
    let esperando = !board.player_present
        || matches!(board.source_state, SourceState::Waiting | SourceState::Lost);
    let (aviso, aviso_texto, aviso_derecha) = if esperando {
        ("ninguno", String::new(), String::new())
    } else {
        aviso_de(&board, es)
    };
    let (pie, trafico, salida, perdida, sesion) = if esperando {
        let texto = waiting_text(ajustes.prefs.language, false).to_owned();
        ("espera", String::new(), String::new(), String::new(), texto)
    } else {
        pie_de(&board, es)
    };
    let filas: Vec<Value> = if esperando {
        Vec::new()
    } else {
        board
            .slots
            .iter()
            .enumerate()
            .map(|(i, fila)| {
                fila_de(
                    fila.as_deref(),
                    i,
                    foto,
                    ajustes,
                    board.banner == Some(Banner::FullCourseYellow),
                )
            })
            .collect()
    };
    let atras = ajustes.contenido.range_behind;
    let rango = format!("±{}", ajustes.contenido.range_ahead.max(atras));
    let sesion_nombre = board.session.as_str();
    let fcy = !esperando && board.banner == Some(Banner::FullCourseYellow);
    let leyenda =
        !esperando && ajustes.tiene(Columna::Tendencia) && matches!(pie, "ninguno" | "sesion");
    let pie = if leyenda { "leyenda" } else { pie };
    let puntos: Vec<Value> = if esperando || !ajustes.tira {
        Vec::new()
    } else {
        let ancho = diseno::ancho(ajustes);
        // Por encima del tope, los más cercanos, sin cambiar su orden.
        let lejania = |s: f64| (s.abs(), s);
        let mut cercanos: Vec<_> = board.strip.iter().enumerate().collect();
        if cercanos.len() > PUNTOS {
            cercanos.sort_by(|(_, a), (_, b)| {
                b.is_player.cmp(&a.is_player).then(
                    lejania(a.offset_s)
                        .partial_cmp(&lejania(b.offset_s))
                        .unwrap_or(std::cmp::Ordering::Equal),
                )
            });
            cercanos.truncate(PUNTOS);
            cercanos.sort_by_key(|(i, _)| *i);
        }
        cercanos
            .into_iter()
            .map(|(_, p)| {
                json!({
                    "id": p.id.0.to_string(),
                    "x": diseno::x_de_punto(ajustes, ancho, p.offset_s) * ajustes.zoom,
                    "clase": clase_de(&p.class),
                    "jugador": p.is_player,
                })
            })
            .collect()
    };
    json!({
        "esperando": esperando,
        "fcy": fcy,
        "pausa": false,
        "pausa_texto": "",
        "puntos": puntos,
        "en_garaje": false,
        "titulo": if matches!(sesion_nombre, "" | "CARRERA" | "RACE") {
            "RELATIVE".to_owned()
        } else {
            format!("RELATIVE · {sesion_nombre}")
        },
        "contexto": board.slower_class.as_ref().map_or_else(
            || rango.clone(),
            |clase| format!("{} · {rango}", clase.to_uppercase()),
        ),
        "marca": ajustes.marca,
        "aviso_visible": aviso != "ninguno",
        "aviso": aviso,
        "aviso_texto": aviso_texto,
        "aviso_derecha": aviso_derecha,
        "filas": filas,
        "pie_visible": pie != "ninguno",
        "pie": pie,
        "pie_trafico": trafico,
        "pie_salida": salida,
        "pie_perdida": perdida,
        "pie_sesion": sesion,
    })
}

/// Modelo sin tabla con un texto en el pie (aviso de acceso, sin datos aún).
pub fn modelo_de_texto(texto: &str, ajustes: &Ajustes) -> Value {
    if ajustes.aspecto == Look::Eficiencia {
        return eficiencia::modelo_de_texto(texto, ajustes);
    }
    let mut m = modelo(&Snapshot::default(), ajustes);
    m["pie_sesion"] = Value::String(texto.to_owned());
    m
}

/// La última tabla de una foto en marcha que de verdad tenía coches, para
/// congelarla en pausa. Solo vale para su sesión.
struct Congelada {
    /// Época (fuente y núcleo) y sesión.
    sesion: (u64, u64),
    foto: Snapshot,
    ajustes: Ajustes,
    tabla: Value,
}

fn coches(tabla: &Value) -> usize {
    tabla["filas"]
        .as_array()
        .map_or(0, |f| f.iter().filter(|f| f["vacio"] != true).count())
}

/// Lo que dura más que una foto: la tabla congelada en pausa («EN PAUSA»,
/// `ui/src/app.rs`), los destellos de fila (adelantar, ser adelantado, entrar
/// en boxes; `relative/motion.rs`) y el pulso de tráfico.
#[derive(Default)]
pub struct Memoria {
    congelada: Option<Congelada>,
    /// Desde cuándo se espera o se ha perdido la fuente.
    sin_fuente: Option<f64>,
    /// Lado y boxes anteriores por coche.
    antes: HashMap<String, (String, bool)>,
    destellos: HashMap<String, (&'static str, f64)>,
    pulsando: bool,
    /// Movimiento reducido: sin destellos.
    pub reducida: bool,
}

impl Memoria {
    /// Quedan destellos o pulso: hay que volver a pintar sin foto nueva.
    pub fn activa(&self) -> bool {
        self.pulsando || !self.destellos.is_empty()
    }

    /// Se han perdido los permisos: nada de antes vuelve a enseñarse.
    pub fn olvidar(&mut self) {
        *self = Self {
            reducida: self.reducida,
            ..Self::default()
        };
    }

    /// Tira la tabla congelada si ya no es de esta carrera.
    fn caducar(&mut self, foto: &Snapshot, sesion: (u64, u64), t: f64) {
        let estado = foto.state.source_state;
        if matches!(estado, SourceState::Waiting | SourceState::Lost) {
            self.sin_fuente.get_or_insert(t);
            return;
        }
        let larga = self
            .sin_fuente
            .take()
            .is_some_and(|desde| t - desde > CADUCA_S);
        let otra = matches!(estado, SourceState::Live | SourceState::Paused)
            && self.congelada.as_ref().is_some_and(|c| c.sesion != sesion);
        if larga || otra {
            self.congelada = None;
        }
    }

    /// La tabla de la pausa, como `project_snapshot` en `ui/src/app.rs`: la
    /// congelada o, si no hay, los coches que trae la propia foto de pausa.
    fn en_pausa(&mut self, foto: &Snapshot, sesion: (u64, u64), ajustes: &Ajustes) -> Value {
        if let Some(c) = &mut self.congelada {
            // Con otros ajustes se rehace con la misma foto.
            if c.ajustes != *ajustes {
                c.tabla = modelo(&c.foto, ajustes);
                c.ajustes = ajustes.clone();
            }
            return c.tabla.clone();
        }
        let mut viva = foto.clone();
        viva.state.source_state = SourceState::Live;
        let tabla = modelo(&viva, ajustes);
        if coches(&tabla) > 0 {
            self.congelada = Some(Congelada {
                sesion,
                foto: viva,
                ajustes: ajustes.clone(),
                tabla: tabla.clone(),
            });
        }
        tabla
    }

    pub fn pintar(&mut self, foto: &Snapshot, ajustes: &Ajustes, t: f64) -> Value {
        let sesion = (foto.epoch, foto.state.session.id.0);
        self.caducar(foto, sesion, t);
        if foto.state.source_state == SourceState::Paused {
            self.destellos.clear();
            self.pulsando = false;
            let mut m = self.en_pausa(foto, sesion, ajustes);
            m["pausa"] = json!(true);
            m["pausa_texto"] = json!(if ajustes.es() { "EN PAUSA" } else { "PAUSED" });
            return m;
        }
        let mut m = modelo(foto, ajustes);
        if foto.state.source_state == SourceState::Live && coches(&m) > 0 {
            self.congelada = Some(Congelada {
                sesion,
                foto: foto.clone(),
                ajustes: ajustes.clone(),
                tabla: m.clone(),
            });
        }
        let reducida = self.reducida;
        self.destellos.retain(|_, (_, fin)| !reducida && t < *fin);
        self.pulsando = false;
        let fcy = m["fcy"] == true;
        let mut ahora = HashMap::new();
        for fila in m["filas"].as_array_mut().into_iter().flatten() {
            if fila["vacio"] == true {
                continue;
            }
            let id = fila["id"].as_str().unwrap_or_default().to_owned();
            let lado = fila["lado"].as_str().unwrap_or_default().to_owned();
            let boxes = fila["boxes"] == true;
            if let Some((lado_antes, boxes_antes)) = self.antes.get(&id) {
                let destello = if boxes && !boxes_antes {
                    Some("boxes")
                } else if lado_antes == "delante" && lado == "detras" {
                    Some("gana")
                } else if lado_antes == "detras" && lado == "delante" {
                    Some("pierde")
                } else {
                    None
                };
                if let Some(d) = destello.filter(|_| !reducida) {
                    self.destellos.insert(id.clone(), (d, t + DESTELLO_S));
                }
            }
            if fila["trafico"] == true && !fcy {
                self.pulsando = true;
                if ((t / PULSO_S) as u64).is_multiple_of(2) {
                    fila["resalte"] = json!("trafico");
                }
            }
            if let Some((destello, _)) = self.destellos.get(&id) {
                fila["resalte"] = json!(destello);
            }
            ahora.insert(id, (lado, boxes));
        }
        self.antes = ahora;
        m
    }
}

fn fila_de(
    fila: Option<&Row>,
    indice: usize,
    foto: &Snapshot,
    ajustes: &Ajustes,
    fcy: bool,
) -> Value {
    let Some(fila) = fila else {
        let delante = ajustes.contenido.range_ahead;
        return json!({
            "id": format!("hueco-{indice}"),
            "vacio": true,
            "posicion": "",
            "dorsal": "",
            "piloto": "",
            "detalle": "",
            "vueltas": "",
            "vueltas_visible": false,
            "vueltas_tipo": "ninguna",
            "rating": "ninguno",
            "rating_texto": "",
            "seguridad": "",
            "tendencia": "",
            "tendencia_tipo": "ninguna",
            "gap": "",
            "gap_tono": "normal",
            "clase": "ninguna",
            "lado": match indice.cmp(&delante) {
                std::cmp::Ordering::Less => "delante",
                std::cmp::Ordering::Equal => "jugador",
                std::cmp::Ordering::Greater => "detras",
            },
            "resalte": "ninguno",
            "jugador": false,
            "cerca": false,
            "boxes": false,
            "box": "",
            "trafico": false,
        });
    };
    let es = ajustes.es();
    let delta = fila
        .lap_delta
        .filter(|v| ajustes.tiene(Columna::Vueltas) && *v != 0);
    let vueltas = delta.map_or_else(String::new, |v| {
        let signo = if v < 0 { "−" } else { "+" };
        format!("{signo}{} {}", v.unsigned_abs(), if es { "V" } else { "L" })
    });
    let piloto = if fila.side == Side::Player {
        (if es { "Tú" } else { "You" }).to_owned()
    } else if fila.driver.is_empty() {
        PLACEHOLDER.to_owned()
    } else {
        vantare_domain::standings::driver_name(
            &fila.driver,
            &ajustes.nombre_modo,
            ajustes.nombre_max,
        )
    };
    let (rating, rating_texto) = match fila.rating {
        Some(DriverRating::Platinum) => ("platino", if es { "PLATINO" } else { "PLATINUM" }),
        Some(DriverRating::Gold) => ("oro", if es { "ORO" } else { "GOLD" }),
        Some(DriverRating::Silver) => ("plata", if es { "PLATA" } else { "SILVER" }),
        Some(DriverRating::Bronze) => ("bronce", if es { "BRONCE" } else { "BRONZE" }),
        None => ("ninguno", PLACEHOLDER),
    };
    let tendencia = fila.trend.as_ref().filter(|_| !fcy);
    json!({
        "id": fila.id.0.to_string(),
        "vacio": false,
        "posicion": fila.class_position.as_ref(),
        "dorsal": if fila.number.is_empty() {
            PLACEHOLDER.to_owned()
        } else {
            format!("#{}", fila.number)
        },
        "piloto": piloto,
        "detalle": detalle_de(&fila.vehicle, &fila.number, ajustes),
        "vueltas": vueltas,
        "vueltas_visible": delta.is_some(),
        "vueltas_tipo": match delta {
            Some(v) if v < 0 => "abajo",
            Some(_) => "arriba",
            None => "ninguna",
        },
        "rating": rating,
        "rating_texto": rating_texto,
        "seguridad": fila.safety.as_ref(),
        "tendencia": tendencia.map_or_else(String::new, |t| {
            format!("{} {}", if t.closing { "▲" } else { "▼" }, t.value)
        }),
        "tendencia_tipo": match tendencia {
            Some(t) if t.good => "buena",
            Some(_) => "mala",
            None => "ninguna",
        },
        "gap": fila.rich_gap.as_ref(),
        "gap_tono": if fcy {
            "congelado"
        } else if fila.is_player {
            "propio"
        } else {
            "normal"
        },
        "clase": clase_de(&fila.class),
        "lado": match fila.side {
            Side::Ahead => "delante",
            Side::Player => "jugador",
            Side::Behind => "detras",
        },
        "resalte": if fila.is_player { "jugador" } else { "ninguno" },
        "jugador": fila.is_player,
        "cerca": !fila.is_player
            && gap_relativo(foto, fila.id).is_some_and(|s| s.abs() < CERCA_S),
        "boxes": fila.in_pits,
        "box": if fila.in_pits { "BOX" } else { "" },
        "trafico": fila.fast_traffic,
    })
}

/// `vehicle_detail` del pintor: con columna de dorsal, el coche completo; sin
/// ella, la marca y el dorsal.
fn detalle_de(vehiculo: &str, numero: &str, ajustes: &Ajustes) -> String {
    if !ajustes.coche {
        return String::new();
    }
    let detalle = if ajustes.tiene(Columna::Dorsal) {
        vehiculo.to_owned()
    } else {
        let marca = vehiculo.split_whitespace().next().unwrap_or("");
        if numero.is_empty() {
            marca.to_owned()
        } else {
            format!("{marca} #{numero}")
        }
    };
    match detalle.trim() {
        "" => String::new(),
        detalle => format!(" · {detalle}"),
    }
}

/// Clase de color del kit Vantare (`styles/vantare.json`).
fn clase_de(nombre: &str) -> &'static str {
    let nombre = nombre.to_lowercase();
    ["hyper", "lmp", "gt"]
        .into_iter()
        .find(|c| nombre.contains(c))
        .unwrap_or("otra")
}

fn gap_relativo(foto: &Snapshot, id: CarId) -> Option<f64> {
    foto.state
        .cars
        .iter()
        .find(|c| c.id == id)?
        .relative_s
        .last_known()
        .copied()
        .filter(|s| s.is_finite())
}

fn aviso_de(board: &Board, es: bool) -> (&'static str, String, String) {
    match board.banner.as_ref() {
        None => ("ninguno", String::new(), String::new()),
        Some(Banner::FullCourseYellow) => ("fcy", "FCY".to_owned(), String::new()),
        Some(Banner::LocalYellow(sector)) => (
            "amarilla",
            format!(
                "{} · Sector {sector}",
                if es { "Amarilla" } else { "Yellow" }
            )
            .to_uppercase(),
            String::new(),
        ),
        Some(Banner::InPits) => (
            "boxes",
            if es { "EN BOXES" } else { "IN THE PITS" }.to_owned(),
            match (board.pit_limiter, es) {
                (true, true) => "limitador",
                (true, false) => "limiter",
                (false, _) => "",
            }
            .to_owned(),
        ),
    }
}

/// Pie visible (`plan` del pintor): boxes, tráfico o sesión.
fn pie_de(board: &Board, es: bool) -> (&'static str, String, String, String, String) {
    let vacio = String::new;
    if board.player_in_pits
        && let Some(salida) = &board.pit_exit
    {
        let perdida = format!("{} {}", if es { "pérdida" } else { "loss" }, salida.loss);
        return ("boxes", vacio(), salida_de(salida, es), perdida, vacio());
    }
    if let Some(t) = &board.traffic {
        let texto = format!(
            "{} {} {}",
            t.count,
            t.class,
            if es { "a menos de 6 s" } else { "within 6 s" }
        );
        return ("trafico", texto, vacio(), vacio(), vacio());
    }
    if matches!(board.session.as_str(), "" | "CARRERA" | "RACE") {
        return ("ninguno", vacio(), vacio(), vacio(), vacio());
    }
    let texto = match (board.session.to_lowercase().starts_with("pr"), es) {
        (true, true) => "Tanda —",
        (true, false) => "Run —",
        (false, true) => "Delta de vuelta lanzada —",
        (false, false) => "Flying lap delta —",
    };
    ("sesion", vacio(), vacio(), vacio(), texto.to_owned())
}

fn salida_de(salida: &PitExit, es: bool) -> String {
    match (&salida.ahead, &salida.behind, es) {
        (Some(a), Some(b), true) => format!("Sales entre {a} y {b}"),
        (Some(a), Some(b), false) => format!("You rejoin between {a} and {b}"),
        (Some(a), None, true) => format!("Sales tras {a}"),
        (Some(a), None, false) => format!("You rejoin behind {a}"),
        (None, Some(b), true) => format!("Sales delante de {b}"),
        (None, Some(b), false) => format!("You rejoin ahead of {b}"),
        (None, None, true) => "Sales con pista libre".to_owned(),
        (None, None, false) => "You rejoin on a clear track".to_owned(),
    }
}
