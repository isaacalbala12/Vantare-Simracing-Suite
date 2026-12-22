//! Modelo del relativo (contrato `relativo/1`) a partir de una foto. La
//! selección, el orden, las diferencias, las vueltas y los boxes salen de
//! `vantare_domain::relative`, igual que en el Relative actual; aquí solo se
//! formatean los textos que hoy produce `native/ui/src/relative/vantare.rs`.
//! Sale de `examples/relativo/nucleo.rs`, con los ajustes del usuario.

use serde_json::{Value, json};
use vantare_domain::format::{Language, PLACEHOLDER, Preferences, waiting_text};
use vantare_domain::relative::{self, Banner, Board, PitExit, Row, Side};
use vantare_domain::widget_settings::columns::MAX_CHARS_LIMIT;
use vantare_domain::widget_settings::relative::{Settings, vantare_template};
use vantare_domain::{CarId, Snapshot, SourceState};

/// Umbral de `cerca`: menos de un segundo del jugador en valor absoluto.
const CERCA_S: f64 = 1.0;

/// Ajustes del usuario ya resueltos.
#[derive(Clone, Debug, PartialEq)]
#[allow(clippy::struct_excessive_bools)] // Una bandera por columna.
pub struct Ajustes {
    pub prefs: Preferences,
    pub contenido: relative::Content,
    pub marca: bool,
    posicion: bool,
    dorsal: bool,
    coche: bool,
    vueltas: bool,
    gap: bool,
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
            posicion: activa("position"),
            dorsal: activa("carNumber"),
            coche: activa("vehicle"),
            vueltas: activa("lapDelta"),
            gap: activa("gap"),
            nombre_modo: piloto.map_or_else(String::new, |c| c.format.mode.clone()),
            nombre_max: piloto
                .and_then(|c| c.format.max_chars)
                .unwrap_or(16)
                .min(MAX_CHARS_LIMIT),
        }
    }

    fn es(&self) -> bool {
        self.prefs.language == Language::Es
    }
}

/// La tabla común; la misma llamada que hace el widget actual.
pub fn tablero(foto: &Snapshot, ajustes: &Ajustes) -> Board {
    relative::project_configured(foto, ajustes.prefs, ajustes.contenido, &[])
}

/// Modelo para una foto. `filas` lleva un elemento por hueco (también vacíos);
/// sin jugador o sin fuente no hay filas y el pie dice que se espera.
pub fn modelo(foto: &Snapshot, ajustes: &Ajustes) -> Value {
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
            .map(|(i, fila)| fila_de(fila.as_deref(), i, foto, ajustes))
            .collect()
    };
    let atras = ajustes.contenido.range_behind;
    let rango = format!("±{}", ajustes.contenido.range_ahead.max(atras));
    let sesion_nombre = board.session.as_str();
    json!({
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
    let mut m = modelo(&Snapshot::default(), ajustes);
    m["pie_sesion"] = Value::String(texto.to_owned());
    m
}

/// Última foto pintada: en pausa el widget actual conserva la tabla y añade
/// «EN PAUSA» (`ui/src/app.rs`, `project_snapshot`).
#[derive(Default)]
pub struct Memoria(Option<Value>);

impl Memoria {
    pub fn pintar(&mut self, foto: &Snapshot, ajustes: &Ajustes) -> Value {
        if foto.state.source_state != SourceState::Paused {
            let m = modelo(foto, ajustes);
            self.0 = Some(m.clone());
            return m;
        }
        let mut m = self.0.clone().unwrap_or_else(|| modelo(foto, ajustes));
        m["aviso"] = json!("boxes");
        m["aviso_visible"] = json!(true);
        m["aviso_texto"] = json!(if ajustes.es() { "EN PAUSA" } else { "PAUSED" });
        m["aviso_derecha"] = json!("");
        m
    }
}

fn fila_de(fila: Option<&Row>, indice: usize, foto: &Snapshot, ajustes: &Ajustes) -> Value {
    let Some(fila) = fila else {
        let delante = ajustes.contenido.range_ahead;
        return json!({
            "id": format!("hueco-{indice}"),
            "vacio": true,
            "posicion": "",
            "piloto": "",
            "detalle": "",
            "vueltas": "",
            "vueltas_visible": false,
            "vueltas_tipo": "ninguna",
            "gap": "",
            "clase": "ninguna",
            "lado": match indice.cmp(&delante) {
                std::cmp::Ordering::Less => "delante",
                std::cmp::Ordering::Equal => "jugador",
                std::cmp::Ordering::Greater => "detras",
            },
            "jugador": false,
            "cerca": false,
            "boxes": false,
        });
    };
    let es = ajustes.es();
    let delta = fila.lap_delta.filter(|v| ajustes.vueltas && *v != 0);
    let vueltas = delta.map_or_else(String::new, |v| {
        let signo = if v < 0 { "−" } else { "+" };
        format!("{signo}{} {}", v.unsigned_abs(), if es { "V" } else { "L" })
    });
    let piloto = if fila.side == Side::Player {
        (if es { "Tú" } else { "You" }).to_owned()
    } else if fila.driver.is_empty() {
        PLACEHOLDER.to_owned()
    } else {
        vantare_domain::standings::driver_name(&fila.driver, &ajustes.nombre_modo, ajustes.nombre_max)
    };
    json!({
        "id": fila.id.0.to_string(),
        "vacio": false,
        "posicion": if ajustes.posicion { fila.class_position.as_ref() } else { "" },
        "piloto": piloto,
        "detalle": detalle_de(&fila.vehicle, &fila.number, ajustes),
        "vueltas": vueltas,
        "vueltas_visible": delta.is_some(),
        "vueltas_tipo": match delta {
            Some(v) if v < 0 => "abajo",
            Some(_) => "arriba",
            None => "ninguna",
        },
        "gap": if ajustes.gap { fila.rich_gap.as_ref() } else { "" },
        "clase": clase_de(&fila.class),
        "lado": match fila.side {
            Side::Ahead => "delante",
            Side::Player => "jugador",
            Side::Behind => "detras",
        },
        "jugador": fila.is_player,
        "cerca": !fila.is_player
            && gap_relativo(foto, fila.id).is_some_and(|s| s.abs() < CERCA_S),
        "boxes": fila.in_pits,
    })
}

/// `vehicle_detail` del pintor. La receta no tiene columna de dorsal: con ella
/// activada, el dorsal va delante del coche completo.
fn detalle_de(vehiculo: &str, numero: &str, ajustes: &Ajustes) -> String {
    let dorsal = if numero.is_empty() {
        String::new()
    } else {
        format!("#{numero}")
    };
    let marca = if ajustes.coche {
        vehiculo.split_whitespace().next().unwrap_or("")
    } else {
        ""
    };
    let detalle = match (ajustes.dorsal, ajustes.coche) {
        (true, true) => format!("{dorsal} {vehiculo}"),
        (true, false) => dorsal,
        (false, true) => format!("{marca} {dorsal}"),
        (false, false) => String::new(),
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
            format!("{} · Sector {sector}", if es { "Amarilla" } else { "Yellow" }).to_uppercase(),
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
