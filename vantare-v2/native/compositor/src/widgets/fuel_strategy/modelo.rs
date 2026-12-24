//! Los textos y las barras del aspecto Vantare a partir del tablero del
//! dominio. Mismas frases que `native/ui/src/fuel_strategy/vantare.rs`.
#![allow(clippy::many_single_char_names)] // m, modelo; v, vista; a, ajustes; f, frases.
use serde_json::{Map, Value, json};
use vantare_domain::format::{Language, PLACEHOLDER, Preferences, waiting_text};
use vantare_domain::fuel_strategy::{
    Banner, Board, Config, Plan, Resource, Service, Tank, project_with_config,
};
use vantare_domain::widget_session::Session;
use vantare_domain::widget_settings::fuel_strategy::Settings;
use vantare_domain::{Snapshot, SourceState, TyreCompound};

use super::diseno;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Tamano {
    Compacto,
    Estandar,
    Ampliado,
}

/// Lo elegido en Studio, ya normalizado, y el zoom en marcha.
#[derive(Clone, Debug, PartialEq)]
pub struct Ajustes {
    pub widget: Settings,
    pub prefs: Preferences,
    pub zoom: f32,
}

impl Ajustes {
    pub fn de(widget: &Settings, prefs: Preferences, zoom: f32) -> Self {
        Self {
            widget: widget.normalized(),
            prefs,
            zoom,
        }
    }

    pub fn tamano(&self) -> Tamano {
        match self.widget.size.as_str() {
            "compact" => Tamano::Compacto,
            "expanded" => Tamano::Ampliado,
            _ => Tamano::Estandar,
        }
    }

    pub fn frases(&self) -> Frases {
        Frases {
            es: self.prefs.language == Language::Es,
        }
    }

    pub fn tablero(&self, foto: &Snapshot) -> Board {
        let contenido = Config {
            history_rows: self.widget.history_rows,
            show_projection: self.widget.show_projection,
            virtual_energy: self.widget.source == "virtual-energy",
        };
        project_with_config(foto, self.prefs, contenido)
    }
}

/// Textos en el idioma del usuario.
#[derive(Clone, Copy)]
pub struct Frases {
    es: bool,
}

impl Frases {
    pub fn di(self, es: &'static str, en: &'static str) -> &'static str {
        if self.es { es } else { en }
    }

    fn vueltas(self, vueltas: Option<f64>) -> String {
        falta_o(creible(vueltas), |v| {
            format!("{v:.1} {}", self.di("v", "laps"))
        })
    }

    fn vuelta(self, vuelta: u32) -> String {
        format!("{} {vuelta}", self.di("v", "lap"))
    }
}

fn falta_o<T>(valor: Option<T>, texto: impl FnOnce(T) -> String) -> String {
    valor.map_or_else(|| PLACEHOLDER.into(), texto)
}

/// Una cifra que no puede ser de un coche cuenta como que falta.
fn creible(valor: Option<f64>) -> Option<f64> {
    valor.filter(|v| v.is_finite() && v.abs() < 1e6)
}

fn litros(valor: Option<f64>, decimales: usize) -> String {
    falta_o(creible(valor), |v| format!("{v:.decimales$} L"))
}

fn por_ciento(valor: Option<f64>, decimales: usize) -> String {
    falta_o(creible(valor), |v| format!("{:.decimales$} %", v * 100.0))
}

/// En la unidad del recurso: litros o % de energía.
fn cantidad(recurso: Resource, valor: Option<f64>, decimales: usize) -> String {
    match recurso {
        Resource::Fuel => litros(valor, decimales),
        Resource::Energy => por_ciento(valor, decimales),
    }
}

#[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)] // Segundos sin signo.
fn reloj(segundos: f64) -> String {
    let total = segundos.max(0.0).round() as u64;
    let (h, m, s) = (total / 3600, total / 60 % 60, total % 60);
    if h > 0 {
        format!("{h}:{m:02}:{s:02}")
    } else {
        format!("{m}:{s:02}")
    }
}

#[allow(clippy::cast_possible_truncation)] // De 0 a 1.
fn parte(valor: Option<f64>, total: Option<f64>) -> Option<f32> {
    let (valor, total) = (valor?, total?);
    (total > 0.0).then(|| (valor / total).clamp(0.0, 1.0) as f32)
}

fn compuesto(compuesto: TyreCompound) -> &'static str {
    match compuesto {
        TyreCompound::Soft => "S",
        TyreCompound::Medium => "M",
        TyreCompound::Hard => "H",
        TyreCompound::Wet => "W",
    }
}

/// El tablero con las lecturas que comparten los tres tamaños.
struct Vista<'a> {
    b: &'a Board,
    /// `board.plan`, sin dar por llegado a quien no se le conocen los litros.
    plan: Plan,
    /// El recurso que limita.
    limite: Tank,
    f: Frases,
}

impl<'a> Vista<'a> {
    fn de(b: &'a Board, f: Frases) -> Self {
        Self {
            b,
            // Con energía de sobra pero sin saber los litros, no se sabe si llega.
            plan: match b.plan {
                Plan::Finish(_) if b.fuel.laps.is_none() => Plan::Unknown,
                plan => plan,
            },
            limite: match b.limit {
                Resource::Fuel => b.fuel,
                Resource::Energy => b.energy.unwrap_or_default(),
            },
            f,
        }
    }

    /// Vuelta de parada, con lo que la retrasa la FCY.
    fn parada(&self, vuelta: u32) -> u32 {
        self.b.fcy.map_or(vuelta, |fcy| {
            u32::try_from(i64::from(vuelta) + fcy.shift).unwrap_or(vuelta)
        })
    }

    fn aviso(&self) -> Option<Aviso> {
        if self.b.banner == Some(Banner::InPits) {
            return Some(Aviso::Boxes);
        }
        if self.plan == Plan::Now {
            return Some(Aviso::Baja);
        }
        match self.b.banner {
            Some(Banner::FullCourseYellow) => Some(Aviso::Fcy),
            _ if self.b.final_lap => self
                .b
                .lap
                .zip(self.b.laps_total)
                .map(|(vuelta, total)| Aviso::Final(vuelta, total)),
            Some(Banner::LocalYellow(sector)) => Some(Aviso::Amarilla(sector)),
            _ => None,
        }
    }

    /// Nivel del recurso que limita, con su nombre.
    fn nivel(&self) -> (&'static str, String) {
        match self.b.limit {
            Resource::Fuel => (
                self.f.di("En depósito", "In tank"),
                litros(self.limite.level, 1),
            ),
            Resource::Energy => (
                self.f.di("Energía virtual", "Virtual energy"),
                por_ciento(self.limite.level, 1),
            ),
        }
    }

    /// Consumo por vuelta; bajo FCY, el de la FCY.
    fn por_vuelta(&self) -> String {
        match self.b.limit {
            Resource::Fuel => litros(
                self.b.fcy.map(|fcy| fcy.per_lap_l).or(self.limite.per_lap),
                2,
            ),
            Resource::Energy => por_ciento(self.limite.per_lap, 2),
        }
    }

    fn restan(&self) -> String {
        self.f
            .vueltas(self.b.fcy.map(|fcy| fcy.laps).or(self.b.laps_left))
    }

    /// La fila de la parada o de la llegada.
    fn fila_del_plan(&self) -> Value {
        let f = self.f;
        let parar = f.di("Parar en", "Pit on");
        let (rotulo, valor, tono) = match self.plan {
            Plan::Stop(vuelta) => (parar, f.vuelta(self.parada(vuelta)), "normal"),
            Plan::Now => (parar, f.di("esta vuelta", "this lap").into(), "rojo"),
            Plan::Finish(sobra) => (
                f.di("Llegada", "Finish"),
                format!(
                    "{} {}",
                    f.di("sobran", "spare"),
                    cantidad(self.b.limit, Some(sobra.max(0.0)), 1)
                ),
                "verde",
            ),
            Plan::Unknown => (parar, PLACEHOLDER.into(), "normal"),
        };
        fila("plan", rotulo, valor, tono, true)
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Aviso {
    Baja,
    Boxes,
    Fcy,
    Amarilla(u8),
    Final(u32, u32),
}

/// Nombre, título, texto de la derecha y título junto a la bandera a cuadros.
fn franja(aviso: Option<Aviso>, f: Frases) -> (&'static str, String, String, &'static str) {
    let nada = String::new;
    match aviso {
        None => ("ninguno", nada(), nada(), ""),
        Some(Aviso::Baja) => (
            "baja",
            f.di("COMBUSTIBLE BAJO", "LOW FUEL").into(),
            f.di("entra esta vuelta", "pit this lap").into(),
            "",
        ),
        Some(Aviso::Boxes) => ("boxes", f.di("EN BOXES", "IN THE PITS").into(), nada(), ""),
        Some(Aviso::Fcy) => ("fcy", "FCY".into(), nada(), ""),
        Some(Aviso::Amarilla(sector)) => (
            "amarilla",
            format!("{} · SECTOR {sector}", f.di("AMARILLA", "YELLOW")),
            nada(),
            "",
        ),
        Some(Aviso::Final(vuelta, total)) => (
            "final",
            nada(),
            format!("{vuelta}/{total}"),
            f.di("ÚLTIMA VUELTA", "FINAL LAP"),
        ),
    }
}

fn fila(id: &str, rotulo: &str, valor: impl Into<String>, tono: &str, resaltada: bool) -> Value {
    json!({
        "id": id, "rotulo": rotulo, "valor": valor.into(), "tono": tono,
        "resalte": if resaltada { "jugador" } else { "ninguno" },
    })
}

fn poner(m: &mut Value, mas: Value) {
    if let (Some(m), Value::Object(mas)) = (m.as_object_mut(), mas) {
        m.extend(mas);
    }
}

/// Todos los campos del contrato, sin nada que enseñar.
fn vacio() -> Value {
    let mut m = json!({
        "en_garaje": false, "esperando": false, "pausa": false, "pausa_texto": "",
        "titulo": "", "contexto": "", "bajo": false, "late": false,
        "aviso_visible": false, "aviso": "ninguno", "aviso_texto": "", "aviso_derecha": "",
        "final_texto": "",
        "grande_izquierda": "", "grande_izquierda_rotulo": "",
        "grande_derecha": "", "grande_derecha_rotulo": "", "grande_tono": "normal",
        "grande_barra": false, "grande_largo": 0, "grande_relleno": "acento",
    });
    poner(
        &mut m,
        json!({
            "casillas": false, "filas": [],
            "consumo": false, "consumo_media": "", "consumo_puntos": [],
            "consumo_media_y": 0, "consumo_ultimo_x": 0, "consumo_ultimo_y": 0,
            "ventana": false, "ventana_texto": "", "ventana_puntos": [], "ventana_ahora": 0,
            "ventana_primera": "", "ventana_actual": "", "ventana_ultima": "",
            "pie_visible": false, "pie": "ninguno", "pie_texto": "", "pie_derecha": "",
            "pie_limita": "", "fcy": false, "fcy_texto": "", "fcy_derecha": "",
        }),
    );
    for id in ["vuelta", "restan", "parar", "poner"] {
        m[format!("casilla_{id}")] = json!("");
        m[format!("casilla_{id}_tono")] = json!("normal");
    }
    for id in ["carga", "energia", "litros"] {
        let nada = Medidor {
            valor: String::new(),
            sufijo: String::new(),
            chico: false,
            limita: "",
            parte: None,
            relleno: "acento",
        };
        nada.poner(&mut m, id, |_| 0.0);
        m[format!("{id}_hay")] = json!(false);
    }
    m
}

/// Los píxeles de barra de una parte del todo.
fn largo(a: &Ajustes, parte: f32) -> f32 {
    (diseno::interior(a) * parte.clamp(0.0, 1.0) * a.zoom).round()
}

/// Un medidor del ampliado: valor grande, sufijo y barra.
struct Medidor {
    valor: String,
    sufijo: String,
    chico: bool,
    /// «LIMITA», si es el recurso que se acaba antes.
    limita: &'static str,
    parte: Option<f32>,
    relleno: &'static str,
}

impl Medidor {
    /// `largo`: los píxeles de barra de cada parte.
    fn poner(self, m: &mut Value, id: &str, largo: impl Fn(f32) -> f32) {
        let campos: Map<String, Value> = [
            ("hay", json!(true)),
            ("valor", json!(self.valor)),
            ("sufijo", json!(self.sufijo)),
            ("chico", json!(self.chico)),
            ("limita", json!(!self.limita.is_empty())),
            ("limita_texto", json!(self.limita)),
            ("barra", json!(self.parte.is_some())),
            ("largo", json!(self.parte.map_or(0.0, largo))),
            ("relleno", json!(self.relleno)),
        ]
        .into_iter()
        .map(|(campo, valor)| (format!("{id}_{campo}"), valor))
        .collect();
        poner(m, Value::Object(campos));
    }
}

/// El modelo de una foto en marcha.
pub fn modelo(foto: &Snapshot, a: &Ajustes) -> Value {
    let board = a.tablero(foto);
    let f = a.frases();
    let mut m = vacio();
    if !board.player_present
        || matches!(board.source_state, SourceState::Waiting | SourceState::Lost)
    {
        esperar(&mut m, &board, a);
        return m;
    }
    let v = Vista::de(&board, f);
    let aviso = v.aviso();
    let (nombre, texto, derecha, final_texto) = franja(aviso, f);
    let sesion = Session::of(&foto.state.session.kind).filter(|s| *s != Session::Race);
    poner(
        &mut m,
        json!({
            "titulo": titulo(&board, sesion, a),
            "contexto": board.class.to_uppercase(),
            "aviso_visible": aviso.is_some(),
            "aviso": nombre,
            "aviso_texto": texto,
            "aviso_derecha": derecha,
            "final_texto": final_texto,
            "bajo": v.plan == Plan::Now && board.service.is_none(),
        }),
    );
    match a.tamano() {
        Tamano::Compacto => {
            // No caben los dos textos en la franja, y la frase ya sale debajo.
            if aviso == Some(Aviso::Baja) {
                m["aviso_derecha"] = json!("");
            }
            compacto(&mut m, &v, a);
        }
        Tamano::Estandar => match (sesion, aviso, &board.service) {
            (Some(sesion), None, None) => de_sesion(&mut m, &v, sesion),
            (_, _, Some(service)) => en_boxes(&mut m, &v, service, a),
            _ => estandar(&mut m, &v),
        },
        Tamano::Ampliado => ampliado(&mut m, &v, a),
    }
    m
}

fn titulo(board: &Board, sesion: Option<Session>, a: &Ajustes) -> String {
    let f = a.frases();
    match sesion {
        Some(Session::Qualifying) => {
            return format!("FUEL · {}", f.di("CLASIFICACIÓN", "QUALIFYING"));
        }
        Some(_) => return format!("FUEL · {}", f.di("PRÁCTICA", "PRACTICE")),
        None => {}
    }
    if a.tamano() != Tamano::Ampliado {
        return "FUEL".into();
    }
    let nombre = f.di("FUEL Y STINT", "FUEL & STINT");
    board
        .stint
        .number
        .map_or_else(|| nombre.into(), |n| format!("{nombre} · STINT {n}"))
}

/// Sin datos: las mismas filas, todas con «—», y por qué.
fn esperar(m: &mut Value, board: &Board, a: &Ajustes) {
    let f = a.frases();
    // Una señal parada no quiere decir que se esté mirando a otro.
    let mira_a_otro = !board.player_present && board.source_state == SourceState::Live;
    poner(
        m,
        json!({
            "esperando": true,
            "titulo": titulo(board, None, a),
            "pie_visible": true,
            "pie": "espera",
            "pie_texto": if mira_a_otro {
                f.di("Sin coche propio · espectador", "No car of your own · spectator")
            } else {
                waiting_text(a.prefs.language, false)
            },
        }),
    );
    if a.tamano() == Tamano::Compacto {
        poner(
            m,
            json!({
                "grande_izquierda": PLACEHOLDER,
                "grande_izquierda_rotulo": f.di("vueltas", "laps"),
                "grande_derecha": PLACEHOLDER,
                "grande_derecha_rotulo": f.di("parar en", "pit on"),
            }),
        );
    } else {
        let hueco = |id, rotulo| fila(id, rotulo, PLACEHOLDER, "normal", false);
        m["filas"] = json!([
            hueco("nivel", f.di("En depósito", "In tank")),
            hueco("vuelta", f.di("Por vuelta", "Per lap")),
            hueco("restan", f.di("Restan", "Laps left")),
            hueco("plan", f.di("Parar en", "Pit on")),
        ]);
    }
}

fn compacto(m: &mut Value, v: &Vista<'_>, a: &Ajustes) {
    let f = v.f;
    let (izquierda, izquierda_rotulo, derecha, derecha_rotulo, tono, parte, relleno);
    if let Some(service) = &v.b.service {
        izquierda = falta_o(service.added_l, |l| format!("{l:.1}"));
        izquierda_rotulo = service.target_l.map_or_else(
            || f.di("L cargados", "L added").to_owned(),
            |t| format!("/ {t:.1} L"),
        );
        derecha = falta_o(service.remaining_s, |s| format!("{s:.1} s"));
        derecha_rotulo = f.di("faltan", "left");
        tono = "normal";
        parte = cargado(service);
        relleno = "carga";
    } else {
        izquierda = falta_o(v.b.laps_left, |l| format!("{l:.1}"));
        izquierda_rotulo = f.di("vueltas", "laps").to_owned();
        (derecha, derecha_rotulo, tono) = match v.plan {
            Plan::Stop(vuelta) => (
                f.vuelta(v.parada(vuelta)),
                f.di("parar en", "pit on"),
                "acento",
            ),
            Plan::Now => (
                f.di("ahora", "now").into(),
                f.di("entra esta vuelta", "pit this lap"),
                "rojo",
            ),
            Plan::Finish(sobra) => (
                format!("+{}", cantidad(v.b.limit, Some(sobra.max(0.0)), 1)),
                f.di("llegas", "you finish"),
                "verde",
            ),
            Plan::Unknown => (PLACEHOLDER.into(), f.di("parar en", "pit on"), "acento"),
        };
        parte = self::parte(v.limite.level, v.limite.capacity);
        relleno = if v.plan == Plan::Now {
            "rojo"
        } else {
            "acento"
        };
    }
    poner(
        m,
        json!({
            "grande_izquierda": izquierda,
            "grande_izquierda_rotulo": izquierda_rotulo,
            "grande_derecha": derecha,
            "grande_derecha_rotulo": derecha_rotulo,
            "grande_tono": tono,
            "grande_barra": parte.is_some(),
            "grande_largo": parte.map_or(0.0, |p| largo(a, p)),
            "grande_relleno": relleno,
        }),
    );
}

/// La barra de repostaje solo tiene sentido con objetivo.
fn cargado(service: &Service) -> Option<f32> {
    parte(service.added_l, service.target_l)
}

fn medidor_de_carga(m: &mut Value, service: &Service, a: &Ajustes) {
    Medidor {
        valor: falta_o(service.added_l, |l| format!("{l:.1}")),
        sufijo: service
            .target_l
            .map_or_else(|| " L".into(), |t| format!(" / {t:.1} L")),
        chico: false,
        limita: "",
        parte: cargado(service),
        relleno: "carga",
    }
    .poner(m, "carga", |p| largo(a, p));
}

/// Estándar durante el repostaje.
fn en_boxes(m: &mut Value, v: &Vista<'_>, service: &Service, a: &Ajustes) {
    let f = v.f;
    medidor_de_carga(m, service, a);
    let ruedas = match (service.tyres, service.compound) {
        (Some(0), _) => f.di("sin cambio", "no change").into(),
        (Some(n), Some(c)) => format!("{n} {} · {}", f.di("nuevos", "new"), compuesto(c)),
        (Some(n), None) => format!("{n} {}", f.di("nuevos", "new")),
        (None, _) => PLACEHOLDER.into(),
    };
    let salida = match (service.exit_l, service.exit_laps) {
        (Some(l), Some(vueltas)) => format!("{l:.1} L · {}", f.vueltas(Some(vueltas))),
        (l, _) => litros(l, 1),
    };
    let faltan = falta_o(service.remaining_s, |s| format!("{s:.1} s"));
    m["filas"] = json!([
        fila("faltan", f.di("Faltan", "Remaining"), faltan, "vivo", false),
        fila(
            "ruedas",
            f.di("Neumáticos", "Tyres"),
            ruedas,
            "normal",
            false
        ),
        fila(
            "salida",
            f.di("Sales con", "Leave with"),
            salida,
            "normal",
            true
        ),
    ]);
}

fn estandar(m: &mut Value, v: &Vista<'_>) {
    let f = v.f;
    let fcy = v.b.fcy.is_some();
    let (rotulo, nivel) = v.nivel();
    let restan = match v.plan {
        Plan::Now => "rojo",
        Plan::Finish(_) => "verde",
        _ if fcy => "ambar",
        _ => "normal",
    };
    m["filas"] = json!([
        fila(
            "nivel",
            rotulo,
            nivel,
            if v.plan == Plan::Now { "rojo" } else { "vivo" },
            false
        ),
        fila(
            "vuelta",
            f.di("Por vuelta", "Per lap"),
            v.por_vuelta(),
            if fcy { "ambar" } else { "normal" },
            false
        ),
        fila(
            "restan",
            f.di("Restan", "Laps left"),
            v.restan(),
            restan,
            false
        ),
        v.fila_del_plan(),
    ]);
    // Con energía virtual: el otro recurso abajo y cuál limita.
    if let Some(energia) = v.b.energy {
        let (texto, limita) = match v.b.limit {
            Resource::Energy => (
                format!(
                    "{} {} · {}",
                    f.di("Combustible", "Fuel"),
                    litros(v.b.fuel.level, 1),
                    f.vueltas(v.b.fuel.laps)
                ),
                f.di("LIMITA: ENERGÍA", "LIMIT: ENERGY"),
            ),
            Resource::Fuel => (
                format!(
                    "{} {} · {}",
                    f.di("Energía", "Energy"),
                    por_ciento(energia.level, 1),
                    f.vueltas(energia.laps)
                ),
                f.di("LIMITA: COMBUSTIBLE", "LIMIT: FUEL"),
            ),
        };
        poner(
            m,
            json!({ "pie_visible": true, "pie": "limita", "pie_texto": texto, "pie_limita": limita }),
        );
    }
    pie_de_fcy(m, v);
}

fn pie_de_fcy(m: &mut Value, v: &Vista<'_>) {
    let Some(fcy) = v.b.fcy else { return };
    let f = v.f;
    poner(
        m,
        json!({
            "fcy": true,
            "fcy_texto": format!("{} −{:.0} %", f.di("Ahorro FCY", "FCY saving"), fcy.saving * 100.0),
            "fcy_derecha": format!("{} {:+} {}", f.di("parada", "stop"), fcy.shift, f.di("v", "laps")),
        }),
    );
}

/// Estándar en práctica y clasificación, sin aviso ni repostaje.
fn de_sesion(m: &mut Value, v: &Vista<'_>, sesion: Session) {
    let f = v.f;
    let clasificacion = sesion == Session::Qualifying;
    let (rotulo, nivel) = v.nivel();
    let media = cantidad(v.b.limit, v.limite.per_lap, 2);
    let mut filas = vec![
        fila("nivel", rotulo, nivel, "vivo", false),
        fila(
            "vuelta",
            f.di("Media últimas 3 v", "Last 3 laps avg"),
            media,
            "normal",
            false,
        ),
    ];
    if !clasificacion {
        // La historia mide litros: no vale como porcentaje de energía.
        let ultima = (v.b.limit == Resource::Fuel)
            .then(|| v.b.history.last().and_then(|h| h.consumed))
            .flatten();
        let ahorra = ultima.zip(v.limite.per_lap).is_some_and(|(u, m)| u < m);
        filas.push(fila(
            "ultima",
            f.di("Última vuelta", "Last lap"),
            cantidad(v.b.limit, ultima, 2),
            if ahorra { "verde" } else { "normal" },
            false,
        ));
    }
    filas.push(fila(
        "restan",
        f.di("Restan", "Laps left"),
        f.vueltas(v.b.laps_left),
        "normal",
        false,
    ));
    filas.push(v.fila_del_plan());
    let pie = if clasificacion {
        f.di("Carga mínima para el plan: —", "Minimum fuel for plan: —")
            .to_owned()
    } else {
        format!(
            "{}: {}",
            f.di("Tanda", "Run"),
            falta_o(v.b.stint.laps, |n| format!("{n} {}", f.di("v", "laps")))
        )
    };
    poner(
        m,
        json!({ "filas": filas, "pie_visible": true, "pie": "textos", "pie_texto": pie }),
    );
}

fn ampliado(m: &mut Value, v: &Vista<'_>, a: &Ajustes) {
    let limita = v.f.di("LIMITA", "LIMIT");
    if let Some(service) = &v.b.service {
        medidor_de_carga(m, service, a);
    }
    let manda_litros = v.b.limit == Resource::Fuel;
    if let Some(energia) = v.b.energy {
        Medidor {
            valor: por_ciento(energia.level, 1),
            sufijo: String::new(),
            chico: manda_litros,
            limita: if manda_litros { "" } else { limita },
            parte: parte(energia.level, Some(1.0)),
            relleno: if manda_litros { "litros" } else { "acento" },
        }
        .poner(m, "energia", |p| largo(a, p));
    }
    Medidor {
        valor: litros(v.b.fuel.level, 1),
        sufijo: v
            .b
            .fuel
            .capacity
            .map_or_else(String::new, |c| format!(" / {c:.0}")),
        chico: !manda_litros,
        limita: if manda_litros && v.b.energy.is_some() {
            limita
        } else {
            ""
        },
        parte: parte(v.b.fuel.level, v.b.fuel.capacity),
        relleno: match (manda_litros, v.plan) {
            (true, Plan::Now) => "rojo",
            (true, _) => "acento",
            (false, _) => "litros",
        },
    }
    .poner(m, "litros", |p| largo(a, p));
    casillas(m, v);
    consumo(m, v, a);
    ventana(m, v, a);
    pie_del_stint(m, v);
    pie_de_fcy(m, v);
}

fn casillas(m: &mut Value, v: &Vista<'_>) {
    let f = v.f;
    let fcy = v.b.fcy.is_some();
    let (parar, parar_tono) = match v.plan {
        Plan::Stop(vuelta) => (f.vuelta(v.parada(vuelta)), "acento"),
        Plan::Now => (f.di("ahora", "now").into(), "rojo"),
        Plan::Finish(_) => (f.di("meta", "finish").into(), "verde"),
        Plan::Unknown => (PLACEHOLDER.into(), "acento"),
    };
    poner(
        m,
        json!({
            "casillas": true,
            "casilla_vuelta": v.por_vuelta(),
            "casilla_vuelta_tono": if fcy { "ambar" } else { "vivo" },
            "casilla_restan": v.restan(),
            "casilla_restan_tono": match v.plan {
                Plan::Now => "rojo",
                _ if fcy => "ambar",
                _ => "vivo",
            },
            "casilla_parar": parar,
            "casilla_parar_tono": parar_tono,
            "casilla_poner": match (v.b.finish, v.plan) {
                (Some(faltan), _) => format!("+{:.1} L", faltan.add_l),
                // Calculado, no supuesto: con lo que lleva llega.
                (None, Plan::Finish(_)) => "0 L".into(),
                _ => PLACEHOLDER.into(),
            },
            "casilla_poner_tono": "vivo",
        }),
    );
}

/// La gráfica de las últimas vueltas medidas y su media.
#[allow(clippy::cast_possible_truncation, clippy::cast_precision_loss)] // Diez vueltas.
fn consumo(m: &mut Value, v: &Vista<'_>, a: &Ajustes) {
    let vueltas: Vec<f64> = v.b.positive_history().collect();
    if vueltas.len() < 2 {
        return;
    }
    let (ancho, alto) = (diseno::interior(a), diseno::alto_de_grafica());
    let media = vueltas.iter().sum::<f64>() / vueltas.len() as f64;
    let menos = vueltas.iter().copied().fold(f64::INFINITY, f64::min);
    let mas = vueltas.iter().copied().fold(f64::NEG_INFINITY, f64::max);
    let margen = ((mas - menos) * 0.15).max(0.05);
    let (menos, mas) = (menos - margen, mas + margen);
    // Con cifras disparatadas no hay escala, y un `NaN` congelaría el widget.
    if !(media.is_finite() && (mas - menos).is_finite() && mas > menos) {
        return;
    }
    let x = |i: usize| 2.0 + i as f32 * (ancho - 4.0) / (vueltas.len() - 1) as f32;
    let y = |valor: f64| alto - 2.0 - ((valor - menos) / (mas - menos)) as f32 * (alto - 4.0);
    let puntos: Vec<f32> = vueltas
        .iter()
        .enumerate()
        .flat_map(|(i, valor)| [x(i), y(*valor)])
        .collect();
    let radio = diseno::punto_de_grafica();
    let entero = |valor: f32| (valor * a.zoom).round();
    let ultimo = vueltas.last().map_or(0.0, |valor| y(*valor));
    let textos: Vec<String> = [
        v.b.fuel.per_lap.map(|l| litros(Some(l), 2)),
        v.b.energy
            .and_then(|e| e.per_lap)
            .map(|e| por_ciento(Some(e), 2)),
    ]
    .into_iter()
    .flatten()
    .collect();
    poner(
        m,
        json!({
            "consumo": true,
            "consumo_media": if textos.is_empty() {
                String::new()
            } else {
                format!("{} {}", v.f.di("MEDIA 3 VUELTAS", "LAST 3 AVG"), textos.join(" · "))
            },
            "consumo_puntos": puntos,
            "consumo_media_y": entero(y(media)),
            "consumo_ultimo_x": entero(x(vueltas.len() - 1) - radio),
            "consumo_ultimo_y": entero(ultimo - radio),
        }),
    );
}

/// La ventana de parada sobre las vueltas de la carrera.
#[allow(clippy::cast_precision_loss)] // Vueltas de una carrera.
fn ventana(m: &mut Value, v: &Vista<'_>, a: &Ajustes) {
    let (Some(ventana), Some(vuelta)) = (v.b.window, v.b.lap) else {
        return;
    };
    let f = v.f;
    let cierra = v.parada(ventana.close);
    let ultima = ventana.total.max(cierra);
    let total = ultima.max(1) as f32;
    let interior = diseno::interior(a);
    let ahora = (vuelta as f32 / total).min(1.0) * interior - 1.0;
    poner(
        m,
        json!({
            "ventana": true,
            "ventana_texto": format!("{} – {}", f.vuelta(ventana.open), f.vuelta(cierra)).to_uppercase(),
            "ventana_puntos": diseno::tramo(
                interior,
                ventana.open.saturating_sub(1) as f32 / total,
                cierra as f32 / total,
            ),
            "ventana_ahora": (ahora * a.zoom).round(),
            "ventana_primera": f.vuelta(1),
            "ventana_actual": format!("{} {}", f.di("actual", "now"), f.vuelta(vuelta)),
            "ventana_ultima": f.vuelta(ultima),
        }),
    );
}

/// Con gasolina de sobra se para por la energía: «+0.0 L» confunde.
fn litros_de_mas(litros: f64) -> String {
    if litros < 0.05 {
        String::new()
    } else {
        format!(" · +{litros:.1} L")
    }
}

fn pie_del_stint(m: &mut Value, v: &Vista<'_>) {
    let f = v.f;
    let stint = v.b.stint;
    // Sin número de paradas, el pie sigue diciendo de qué es el dato.
    let mut partes = vec![
        stint
            .number
            .map_or_else(|| "Stint".to_owned(), |n| format!("Stint {n}")),
    ];
    partes.extend(stint.laps.map(|n| format!("{n} {}", f.di("v", "laps"))));
    partes.extend(stint.elapsed_s.map(reloj));
    let derecha = match (v.b.finish, v.plan) {
        (Some(faltan), _) => format!(
            "{}: {}{}",
            f.di("Para terminar", "To finish"),
            match faltan.stops {
                1 => f.di("1 parada más", "1 more stop").to_owned(),
                n => format!("{n} {}", f.di("paradas más", "more stops")),
            },
            litros_de_mas(faltan.add_l)
        ),
        (None, Plan::Finish(_)) => f.di("Llegas a meta", "You reach the finish").to_owned(),
        _ => String::new(),
    };
    if partes.len() == 1 && stint.number.is_none() && derecha.is_empty() {
        return;
    }
    poner(
        m,
        json!({
            "pie_visible": true, "pie": "textos",
            "pie_texto": partes.join(" · "), "pie_derecha": derecha,
        }),
    );
}

#[cfg(test)]
mod tests {
    #[test]
    fn sin_litros_que_echar_no_se_dice_cero() {
        assert_eq!(super::litros_de_mas(0.0), "");
        assert_eq!(super::litros_de_mas(12.34), " · +12.3 L");
    }
}
