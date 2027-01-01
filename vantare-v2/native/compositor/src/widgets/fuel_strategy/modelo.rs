//! Los textos, la tira y la tabla del aspecto Vantare: «¿llego o no llego?».
//! El consejo es el del núcleo (`Player::live_strategy`) y el depósito, el
//! tablero del dominio. Un número que no se sabe no se enseña.
#![allow(clippy::many_single_char_names)] // m, modelo; a, ajustes; f, frases; s, consejo.
use serde_json::{Value, json};
use vantare_domain::format::{Language, PLACEHOLDER, Preferences, waiting_text};
use vantare_domain::fuel_strategy::{
    Board, Config, Plan, Resource, Service, Tank, project_with_config,
};
use vantare_domain::live_strategy::{Alert, Confidence, LiveStrategy, Reason, Verdict};
use vantare_domain::widget_session::Session;
use vantare_domain::widget_settings::fuel_strategy::Settings;
use vantare_domain::widget_settings::look::Look;
use vantare_domain::{Quality, Snapshot, SourceState, TyreCompound};

use super::diseno;
use super::tira::{Meta, Tira};
use crate::comun::obra::lineas;

/// Letras que caben en cada línea de la frase de la cabecera.
pub const FRASE: usize = 26;

/// Lo elegido en Studio, ya normalizado, y el zoom en marcha.
#[derive(Clone, Debug, PartialEq)]
pub struct Ajustes {
    pub widget: Settings,
    pub prefs: Preferences,
    pub zoom: f32,
    /// Con lo de pago: cuándo parar, cuánto cargar, ahorro, motivo y tira.
    /// Gratis queda si llegas y «Entra en esta vuelta».
    pub completo: bool,
}

impl Ajustes {
    pub fn de(widget: &Settings, prefs: Preferences, zoom: f32) -> Self {
        Self {
            widget: widget.normalized(),
            prefs,
            zoom,
            completo: true,
        }
    }

    /// Lo que deja ver el derecho. Sin lo de pago el aspecto es siempre el
    /// Vantare: Eficiencia es entero de pago (paradas, cargas e historial).
    #[must_use]
    pub fn limitar(mut self, completo: bool) -> Self {
        self.completo = completo;
        if !completo {
            self.widget.design_system = Look::Vantare;
        }
        self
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

    /// Un número con coma en español.
    fn numero(self, valor: f64, decimales: usize) -> String {
        let n = format!("{valor:.decimales$}");
        if self.es { n.replace('.', ",") } else { n }
    }

    fn litros(self, valor: Option<f64>, decimales: usize) -> String {
        falta_o(creible(valor), |v| {
            format!("{} L", self.numero(v, decimales))
        })
    }

    fn por_ciento(self, valor: Option<f64>, decimales: usize) -> String {
        falta_o(creible(valor), |v| {
            let n = self.numero(v * 100.0, decimales);
            format!("{n}{}%", self.di(" ", ""))
        })
    }

    fn vueltas(self, valor: Option<f64>) -> String {
        falta_o(creible(valor), |v| {
            format!("{} {}", self.numero(v, 1), self.di("v", "lp"))
        })
    }
}

fn falta_o<T>(valor: Option<T>, texto: impl FnOnce(T) -> String) -> String {
    valor.map_or_else(|| PLACEHOLDER.into(), texto)
}

/// Una cifra que no puede ser de un coche cuenta como que falta.
fn creible(valor: Option<f64>) -> Option<f64> {
    valor.filter(|v| v.is_finite() && v.abs() < 1e6)
}

/// Un punto de la tira que no tiembla: solo se mueve con un cambio apreciable.
#[derive(Clone, Copy, Debug, Default)]
pub struct Estable {
    valor: Option<f64>,
    /// Desde cuándo pide saltar justo una vuelta.
    salto: Option<f64>,
}

/// Al cruzar meta las vueltas del coche y el consejo (cada 0,2 s) llegan
/// desacompasados: un salto de una vuelta solo vale si dura.
const SALTO_S: f64 = 0.6;

impl Estable {
    fn mirar(&mut self, nuevo: f64, umbral: f64, ahora: f64) -> f64 {
        if let Some(antes) = self.valor {
            let salto = (nuevo - antes).abs();
            if salto < umbral {
                self.salto = None;
                return antes;
            }
            if (0.75..1.25).contains(&salto) && ahora - *self.salto.get_or_insert(ahora) < SALTO_S {
                return antes;
            }
        }
        (self.valor, self.salto) = (Some(nuevo), None);
        nuevo
    }
}

/// Lo que la tira recuerda entre fotos.
#[derive(Clone, Copy, Debug, Default)]
pub struct Memoria {
    manda: Option<Resource>,
    se_acaba: Estable,
    llegada: Estable,
    sobran: Estable,
}

fn poner(m: &mut Value, mas: Value) {
    if let (Some(m), Value::Object(mas)) = (m.as_object_mut(), mas) {
        m.extend(mas);
    }
}

/// Todos los campos del contrato, sin nada que enseñar.
fn vacio() -> Value {
    let mut m = json!({
        "en_garaje": false, "pausa": false, "pausa_texto": "",
        "bajo": false, "late": false, "talla": "completa", "roja": false,
        "icono": "nada", "titulo": "", "titulo_tono": "blanco", "detalle": "",
        "frase1": "", "frase2": "", "frase_sola": true, "atenuado": false,
        "hay_confianza": false, "confianza": "baja",
        "linea_izq": "", "linea_der": "", "motivo": "", "edad": "",
        "carga_barra": false, "carga_largo": 0, "stint": "",
    });
    poner(
        &mut m,
        json!({
            "apagadas": [], "quedan": [], "ventana": [], "sin_gasolina": [],
            "verdes_hechas": [], "verdes": [], "verdes_sobran": [], "ahora": [],
            "bandera": false, "bandera_x": 0,
            "manda": "ninguno", "hay_energia": true,
            "comb_nivel": PLACEHOLDER, "comb_vuelta": PLACEHOLDER,
            "comb_resta": PLACEHOLDER, "comb_tono": "normal",
            "ene_nivel": PLACEHOLDER, "ene_vuelta": PLACEHOLDER,
            "ene_resta": PLACEHOLDER, "ene_tono": "normal",
        }),
    );
    m
}

/// El modelo de una foto en marcha.
pub fn modelo(foto: &Snapshot, a: &Ajustes, memoria: &mut Memoria, ahora: f64) -> Value {
    let board = a.tablero(foto);
    let f = a.frases();
    let mut m = vacio();
    if !board.player_present
        || matches!(board.source_state, SourceState::Waiting | SourceState::Lost)
    {
        esperar(&mut m, &board, a);
        talla(&mut m, a, true);
        return m;
    }
    let consejo = foto
        .state
        .player
        .as_ref()
        .map_or(Quality::Unavailable, |p| p.live_strategy);
    let carrera = Session::of(&foto.state.session.kind).is_none_or(|s| s == Session::Race);
    let parado = matches!(consejo, Quality::Stale(_)) && carrera;
    if !parado {
        tabla(&mut m, &board, f);
    }
    let energia = board.energy.is_some();
    talla(&mut m, a, energia);
    let bajo = board.plan == Plan::Now && board.service.is_none();
    // Con la cabecera roja, el borde que late sobra.
    let roja = carrera
        && consejo
            .current()
            .is_some_and(|s| s.alert == Alert::Now && s.verdict != Verdict::Finish);
    m["bajo"] = json!(bajo && !roja);
    if let Some(service) = &board.service {
        repostando(&mut m, service, a);
    } else if !carrera {
        de_sesion(&mut m, foto, &board, a);
    } else if parado {
        frase(&mut m, f.di("Sin datos del juego", "No game data"));
    } else {
        // Sin consejo se enseña lo mismo que si aún no lo hubiera, sin motivo.
        let s = consejo.current().copied().unwrap_or_default();
        en_carrera(&mut m, foto, &board, &s, a, memoria, ahora);
    }
    m
}

fn talla(m: &mut Value, a: &Ajustes, energia: bool) {
    m["hay_energia"] = json!(energia);
    m["talla"] = json!(match (a.completo, energia) {
        (true, true) => "completa",
        (true, false) => "sin_energia",
        (false, true) => "gratis",
        (false, false) => "gratis_sin_energia",
    });
}

/// La frase de la cabecera, en letra pequeña y hasta en dos líneas.
fn frase(m: &mut Value, texto: &str) {
    let l = lineas(texto, FRASE, 2);
    m["frase_sola"] = json!(l.len() < 2);
    m["frase1"] = json!(l.first().map_or("", String::as_str));
    m["frase2"] = json!(l.get(1).map_or("", String::as_str));
}

/// Sin datos: la tabla con «—» y por qué.
fn esperar(m: &mut Value, board: &Board, a: &Ajustes) {
    let f = a.frases();
    // Una señal parada no quiere decir que se esté mirando a otro.
    let mira_a_otro = !board.player_present && board.source_state == SourceState::Live;
    frase(
        m,
        if mira_a_otro {
            f.di(
                "Sin coche propio · espectador",
                "No car of your own · spectator",
            )
        } else {
            waiting_text(a.prefs.language, false)
        },
    );
}

fn fila(m: &mut Value, f: Frases, id: &str, tanque: Tank, litros: bool) {
    let cantidad = |v, d| {
        if litros {
            f.litros(v, d)
        } else {
            f.por_ciento(v, d)
        }
    };
    m[format!("{id}_nivel")] = json!(cantidad(tanque.level, 1));
    m[format!("{id}_vuelta")] = json!(cantidad(tanque.per_lap, 2));
    m[format!("{id}_resta")] = json!(f.vueltas(tanque.laps));
}

/// Combustible y energía: en depósito, por vuelta y para cuántas da.
fn tabla(m: &mut Value, board: &Board, f: Frases) {
    fila(m, f, "comb", board.fuel, true);
    if let Some(energia) = board.energy {
        fila(m, f, "ene", energia, false);
    }
    let manda = match board.limit {
        Resource::Fuel => "combustible",
        Resource::Energy => "energia",
    };
    m["manda"] = json!(manda);
}

/// Poner en rojo para cuántas vueltas da lo que manda.
fn en_rojo(m: &mut Value, board: &Board) {
    let campo = match board.limit {
        Resource::Fuel => "comb_tono",
        Resource::Energy => "ene_tono",
    };
    m[campo] = json!("rojo");
}

fn motivo(razon: Reason, f: Frases) -> &'static str {
    match razon {
        Reason::Fuel => f.di("Manda la gasolina", "Fuel is the limit"),
        Reason::Energy => f.di("Manda la energía", "Energy is the limit"),
        Reason::FuelOnly => f.di(
            "Falta la energía: solo miro la gasolina",
            "No energy data: checking fuel only",
        ),
        Reason::FewLaps => f.di(
            "Necesito alguna vuelta limpia más",
            "I need a few more clean laps",
        ),
        Reason::Neutral => f.di("Coche de seguridad: espero", "Safety car: waiting"),
        Reason::Rain => f.di(
            "Cambia la lluvia: vuelvo a medir",
            "Rain is changing: measuring again",
        ),
        Reason::Confirming => f.di(
            "Parece que llegas: confirmando",
            "Should make it: confirming",
        ),
        Reason::Leader => f.di(
            "Quizá una vuelta más: falta el líder",
            "One more lap? Waiting for the leader",
        ),
        Reason::Pits => f.di(
            "Te lo digo al salir de boxes",
            "I'll tell you when you leave the pits",
        ),
        Reason::NoWindow | Reason::Other => "",
    }
}

/// Un decimal hacia abajo o hacia arriba, sin que 0,6 pase a 0,7 por la coma.
fn decima(valor: f64, arriba: bool) -> f64 {
    let v = valor * 10.0;
    if arriba {
        (v - 1e-6).ceil() / 10.0
    } else {
        (v + 1e-6).floor() / 10.0
    }
}

/// Título y «por cuánto» del veredicto. Con `None` no hay frase propia.
fn respuesta(s: &LiveStrategy, f: Frases) -> (String, String) {
    let margen = if s.margin_laps.is_finite() && s.margin_laps.abs() < 1000.0 {
        s.margin_laps
    } else {
        0.0
    };
    match s.verdict {
        Verdict::Finish => {
            let sobra = if margen > 0.0 {
                decima(margen, false)
            } else {
                0.0
            };
            let detalle = if sobra <= 0.0 {
                String::new()
            } else if (sobra - 1.0).abs() < 1e-9 {
                f.di("te sobra 1 vuelta", "+1 lap").into()
            } else if f.es {
                format!("te sobran {} vueltas", f.numero(sobra, 1))
            } else {
                format!("+{} laps", f.numero(sobra, 1))
            };
            (f.di("Llegas", "You'll make it").into(), detalle)
        }
        Verdict::Stop if s.stops >= 2 => {
            let n = s.stops;
            let frase = if f.es {
                format!("Quedan {n} paradas")
            } else {
                format!("{n} stops to go")
            };
            (frase, String::new())
        }
        Verdict::Stop => {
            let falta = if margen < 0.0 {
                decima(-margen, true)
            } else {
                0.0
            };
            if falta <= 0.0 {
                (f.di("No llegas", "You won't make it").into(), String::new())
            } else {
                let cuanto = if (falta - 1.0).abs() < 1e-9 {
                    f.di("por 1 vuelta", "by 1 lap").to_owned()
                } else {
                    format!(
                        "{} {} {}",
                        f.di("por", "by"),
                        f.numero(falta, 1),
                        f.di("vueltas", "laps")
                    )
                };
                (f.di("No llegas", "You're short").into(), cuanto)
            }
        }
        Verdict::None => (String::new(), String::new()),
    }
}

/// Qué hacer, solo con parada.
fn orden(s: &LiveStrategy, vuelta: Option<u32>, f: Frases) -> String {
    if s.reason == Reason::NoWindow {
        return f.di("Entra cuanto antes", "Box as soon as you can").into();
    }
    if s.alert == Alert::Soon {
        return f
            .di("Entra en la próxima o antes", "Box next lap at latest")
            .into();
    }
    let (primera, ultima) = (s.first_stop_lap, s.last_stop_lap);
    if ultima == 0 {
        String::new()
    } else if primera == 0 || primera == ultima || vuelta.is_some_and(|v| primera <= v) {
        let como = if ultima < 100 {
            "Para como tarde en la"
        } else {
            "Como tarde en la"
        };
        format!("{} {ultima}", f.di(como, "Stop by lap"))
    } else if f.es {
        // Con tres cifras, sin el «Para» no se monta con la carga.
        let para = if ultima < 100 { "Para entre" } else { "Entre" };
        format!("{para} la {primera} y la {ultima}")
    } else {
        format!("Stop laps {primera} to {ultima}")
    }
}

/// Cuánto cargar, redondeado hacia arriba.
fn carga(s: &LiveStrategy, f: Frases) -> String {
    let arriba = |v: f64| (v.is_finite() && v > 0.0 && v < 10_000.0).then(|| (v - 1e-6).ceil());
    let litros = arriba(s.fuel_add_l).map(|l| format!("{l:.0} L"));
    let energia = arriba(s.energy_add * 100.0).map(|e| format!("{e:.0}{}%", f.di(" ", "")));
    match (litros, energia) {
        (Some(l), Some(e)) => format!("{l} {} {e}", f.di("y", "and")),
        (Some(solo), None) | (None, Some(solo)) => solo,
        (None, None) => String::new(),
    }
}

fn en_carrera(
    m: &mut Value,
    foto: &Snapshot,
    board: &Board,
    s: &LiveStrategy,
    a: &Ajustes,
    memoria: &mut Memoria,
    ahora: f64,
) {
    let f = a.frases();
    // Mientras confirma que llegas, el «no llegas» en espera no se enseña: es
    // como si aún no hubiera veredicto.
    let sin_veredicto = LiveStrategy {
        verdict: Verdict::None,
        held: false,
        ..*s
    };
    let confirmando = s.verdict == Verdict::Stop && s.held && s.reason == Reason::Confirming;
    let s = if confirmando { &sin_veredicto } else { s };
    let roja = s.alert == Alert::Now && s.verdict != Verdict::Finish;
    // Cuántas paradas quedan ya es estrategia: gratis solo se dice que no llegas.
    let s_visto = LiveStrategy {
        stops: if a.completo { s.stops } else { s.stops.min(1) },
        ..*s
    };
    let (titulo, detalle) = respuesta(&s_visto, f);
    m["atenuado"] = json!(s.held);
    if roja {
        m["roja"] = json!(true);
        m["icono"] = json!("entra");
        m["titulo"] = json!(f.di("Entra en esta vuelta", "Box this lap"));
        en_rojo(m, board);
    } else if s.verdict == Verdict::None {
        let razon = motivo(s.reason, f);
        frase(
            m,
            match s.reason {
                // El motivo es de pago.
                _ if !a.completo || razon.is_empty() => f.di("Calculando", "Working it out"),
                Reason::Fuel | Reason::Energy => f.di("Calculando", "Working it out"),
                _ => razon,
            },
        );
    } else {
        let llega = s.verdict == Verdict::Finish;
        m["icono"] = json!(if llega { "llega" } else { "no" });
        m["titulo"] = json!(titulo);
        m["titulo_tono"] = json!(if llega { "verde" } else { "ambar" });
        m["detalle"] = json!(detalle);
        if board.plan == Plan::Now {
            en_rojo(m, board);
        }
    }
    if s.verdict != Verdict::None {
        m["hay_confianza"] = json!(true);
        m["confianza"] = json!(match s.confidence {
            Confidence::Indicative => "baja",
            Confidence::Probable => "media",
            Confidence::Sure => "alta",
        });
    }
    if !a.completo {
        return;
    }
    if s.verdict == Verdict::Stop {
        if roja {
            // La frase principal baja a la segunda línea: arriba va la orden.
            let mut frase = format!("{titulo} {detalle}").trim().to_owned();
            // Con cifras muy largas no cabe junto a la carga: se acorta.
            let largas = frase.chars().count() + carga(s, f).chars().count() > 37;
            if largas && !detalle.is_empty() {
                let v = f.numero(decima(-s.margin_laps, true), 1);
                frase = if f.es {
                    format!("Faltan {v} vueltas")
                } else {
                    format!("{v} laps short")
                };
            }
            m["linea_izq"] = json!(frase);
        } else {
            let mut que = orden(s, board.lap, f);
            // Con una carga muy larga, la orden en corto.
            if que.chars().count() + carga(s, f).chars().count() > 35 {
                if s.reason == Reason::NoWindow {
                    que = f.di("Entra cuanto antes", "Box ASAP").into();
                } else if s.alert == Alert::Soon && s.fuel_add_l >= 100.0 {
                    que = f.di("Entra en la próxima", "Box next lap").into();
                }
            }
            m["linea_izq"] = json!(que);
        }
        if s.last_stop_lap > 0 {
            m["linea_der"] = json!(carga(s, f));
        }
    }
    pie(m, s, roja, f);
    if m["motivo"] == "" && m["edad"] == "" && !roja {
        tira(m, foto, board, s, a, memoria, ahora);
    }
}

/// Lo que va en el sitio de la tira cuando es un aviso.
fn pie(m: &mut Value, s: &LiveStrategy, roja: bool, f: Frases) {
    if roja {
        return;
    }
    let aviso = !matches!(
        s.reason,
        Reason::Fuel | Reason::Energy | Reason::NoWindow | Reason::Other
    );
    if s.held {
        m["motivo"] = json!(motivo(s.reason, f));
        if s.age_s >= 10.0 && s.age_s < 100_000.0 {
            m["edad"] =
                json!(format!("{} {:.0} s{}", f.di("hace", ""), s.age_s, f.di("", " ago")).trim());
        }
    } else if aviso && s.verdict != Verdict::None {
        m["motivo"] = json!(motivo(s.reason, f));
    } else if s.verdict == Verdict::Stop && s.stops == 1 {
        let ahorro = (s.saving_per_lap * 100.0).round();
        if (1.0..100.0).contains(&ahorro) {
            m["motivo"] = json!(if f.es {
                format!("O ahorra un {ahorro:.0} % por vuelta y no pares")
            } else {
                format!("Or save {ahorro:.0}% a lap and skip the stop")
            });
        }
    }
}

fn tira(
    m: &mut Value,
    foto: &Snapshot,
    board: &Board,
    s: &LiveStrategy,
    a: &Ajustes,
    memoria: &mut Memoria,
    ahora: f64,
) {
    let Some(vuelta) = board.lap.filter(|v| *v < 100_000) else {
        return;
    };
    if memoria.manda.replace(board.limit) != Some(board.limit) {
        memoria.se_acaba = Estable::default();
    }
    let meta = match s.verdict {
        Verdict::Stop if s.last_stop_lap > 0 && s.last_stop_lap < 100_000 => {
            // Dónde se queda seco: lo recorrido más lo que de verdad queda. Sin
            // la posición en la vuelta no se pinta.
            let recorrido = foto
                .state
                .player_car()
                .and_then(|c| c.lap_distance_m.current().copied())
                .zip(foto.state.session.track_length_m.current().copied())
                .filter(|(en, largo)| *largo > 0.0 && en.is_finite())
                .map(|(en, largo)| (en / largo).clamp(0.0, 1.0));
            let se_acaba = recorrido
                .zip(creible(board.laps_left))
                .filter(|_| !board.energy_unknown)
                .map(|(hecho, quedan)| {
                    memoria
                        .se_acaba
                        .mirar(f64::from(vuelta - 1) + hecho + quedan, 0.1, ahora)
                });
            Meta::Parada {
                primera: s.first_stop_lap,
                ultima: s.last_stop_lap,
                se_acaba,
            }
        }
        Verdict::Finish if s.race_laps > 0 && s.race_laps < 100_000 => {
            let ultima =
                memoria
                    .llegada
                    .mirar(f64::from(vuelta - 1) + f64::from(s.race_laps), 0.5, ahora);
            #[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)] // Vueltas.
            let ultima = ultima.max(0.0) as u32;
            Meta::Llegada {
                ultima,
                sobran: memoria.sobran.mirar(s.margin_laps.max(0.0), 0.1, ahora),
            }
        }
        _ => return,
    };
    let hechas = foto
        .state
        .player
        .as_ref()
        .and_then(|p| p.stint.laps.current().copied())
        .unwrap_or(0);
    // Más de dos cifras no caben; sin número, la tira ocupa todo.
    let stint = board.stint.number.filter(|n| *n < 100);
    let p = Tira {
        vuelta,
        hechas,
        meta,
        numero: stint.is_some(),
    }
    .puntos();
    poner(
        m,
        json!({
            "stint": stint.map_or_else(String::new, |n| format!("S{n}")),
            "apagadas": p.apagadas, "quedan": p.quedan, "ventana": p.ventana,
            "sin_gasolina": p.sin_gasolina, "verdes_hechas": p.verdes_hechas,
            "verdes": p.verdes, "verdes_sobran": p.verdes_sobran, "ahora": p.ahora,
            "bandera": p.bandera.is_some(),
            "bandera_x": p.bandera.map_or(0.0, |x| (x * a.zoom).round()),
        }),
    );
}

fn compuesto(compuesto: TyreCompound) -> &'static str {
    match compuesto {
        TyreCompound::Soft => "S",
        TyreCompound::Medium => "M",
        TyreCompound::Hard => "H",
        TyreCompound::Wet => "W",
    }
}

fn titulo(m: &mut Value, titulo: &str, detalle: &str) {
    m["titulo"] = json!(titulo);
    m["detalle"] = json!(detalle);
}

/// Mientras se reposta en boxes.
fn repostando(m: &mut Value, service: &Service, a: &Ajustes) {
    let f = a.frases();
    let faltan = service.remaining_s.and_then(|s| creible(Some(s)));
    titulo(
        m,
        f.di("Repostando", "Refuelling"),
        &faltan.map_or_else(String::new, |s| {
            format!(
                "{} {} s{}",
                f.di("faltan", ""),
                f.numero(s, 1),
                f.di("", " left")
            )
            .trim()
            .to_owned()
        }),
    );
    if !a.completo {
        // Cuánto se carga y con cuánto sales es de pago; el tiempo que falta, con ello.
        m["detalle"] = json!("");
        return;
    }
    let cargado = creible(service.added_l);
    let objetivo = creible(service.target_l);
    m["linea_izq"] = json!(match (cargado, objetivo) {
        (Some(c), Some(t)) => format!("{} / {}", f.numero(c, 1), f.litros(Some(t), 1)),
        (c, _) => format!("+{}", f.litros(c, 1)),
    });
    m["linea_der"] = json!(match (service.tyres, service.compound) {
        (Some(0), _) => f.di("sin cambio", "no tyres").to_owned(),
        (Some(n), Some(c)) => format!("{n} {} {}", f.di("nuevos", "new"), compuesto(c)),
        (Some(n), None) => format!("{n} {}", f.di("nuevos", "new")),
        (None, _) => PLACEHOLDER.to_owned(),
    });
    let salida = f.litros(service.exit_l, 1);
    m["motivo"] = json!(match creible(service.exit_laps) {
        Some(v) => format!(
            "{} {salida} ({})",
            f.di("Sales con", "Leave with"),
            f.vueltas(Some(v))
        ),
        None => format!("{} {salida}", f.di("Sales con", "Leave with")),
    });
    if let Some((c, t)) = cargado.zip(objetivo).filter(|(_, t)| *t > 0.0) {
        #[allow(clippy::cast_possible_truncation)] // De 0 a 1.
        let parte = (c / t).clamp(0.0, 1.0) as f32;
        m["carga_barra"] = json!(true);
        m["carga_largo"] = json!((diseno::INTERIOR * parte * a.zoom).round());
    }
}

/// Práctica y clasificación: lo de hoy, en el mismo sitio.
fn de_sesion(m: &mut Value, foto: &Snapshot, board: &Board, a: &Ajustes) {
    let f = a.frases();
    let clasificacion = Session::of(&foto.state.session.kind) == Some(Session::Qualifying);
    let tanda = board.stint.laps.filter(|_| !clasificacion);
    titulo(
        m,
        if clasificacion {
            f.di("Clasificación", "Qualifying")
        } else {
            f.di("Práctica", "Practice")
        },
        &tanda.map_or_else(String::new, |n| {
            format!("{}: {n} {}", f.di("tanda", "run"), f.di("v", "laps"))
        }),
    );
    if board.plan == Plan::Now {
        en_rojo(m, board);
    }
    if !a.completo {
        return;
    }
    // La historia mide litros: no vale como porcentaje de energía.
    let ultima = (!clasificacion && board.limit == Resource::Fuel)
        .then(|| board.history.last().and_then(|h| h.consumed))
        .flatten();
    if let Some(ultima) = ultima {
        m["linea_izq"] = json!(format!(
            "{}: {}",
            f.di("Última", "Last lap"),
            f.litros(Some(ultima), 2)
        ));
    }
    m["motivo"] = json!(match board.plan {
        Plan::Stop(vuelta) => format!("{} {vuelta}", f.di("Parar en la vuelta", "Pit on lap")),
        Plan::Now => f.di("Parar en esta vuelta", "Pit this lap").into(),
        Plan::Finish(sobra) => {
            let sobra = Some(sobra.max(0.0));
            format!(
                "{} {}",
                f.di("Llegada: sobran", "Finish: spare"),
                match board.limit {
                    Resource::Fuel => f.litros(sobra, 1),
                    Resource::Energy => f.por_ciento(sobra, 1),
                }
            )
        }
        Plan::Unknown => String::new(),
    });
}
