//! El reloj de los avisos, qué suena y qué dice cada uno
//! (`native/ui/src/session_alerts/{mod,paint}.rs`).
use std::fmt::Write as _;

use serde_json::{Value, json};
use vantare_domain::format::{self, Language, PLACEHOLDER, Preferences};
use vantare_domain::freshness::shows_last_live;
use vantare_domain::session_alerts::{
    self as dominio, CalendarInput, Kind, Machine, Mini, Notice, Options, Phase, SessionInput,
    Tone, View,
};
use vantare_domain::widget_settings::session_alerts::Settings;
use vantare_domain::{Snapshot, SourceKind, SourceState};

use super::{Dado, Momento, Sonido};
use crate::comun::pausa::{self, Foto};

/// Lo que tarda en aparecer y en apagarse.
pub const TRANSICION_MS: u64 = 150;
/// La hora de una carrera va y viene unos milisegundos al pasarla de reloj.
const MISMA_HORA_MS: u64 = 250;
/// Dos avisos iguales para casi la misma hora son el mismo: el reloj de la sesión
/// se vuelve a leer tras un corte.
const MISMO_AVISO_MS: u64 = 10_000;
/// Una salida no dura más que esto.
const SALIDA_MS: u64 = 600_000;
/// Avisos ya dados que se recuerdan.
const DADOS: usize = 64;

#[derive(Clone, Debug, PartialEq)]
pub struct Ajustes {
    pub s: Settings,
    opciones: Options,
    prefs: Preferences,
}

impl Ajustes {
    pub fn de(ajustes: &Settings, prefs: Preferences) -> Self {
        let s = ajustes.normalized();
        Self {
            opciones: Options {
                thresholds: s.thresholds.clone(),
                session: s.session,
                calendar: s.calendar,
                finished: s.finished,
                starts: s.starts,
                duration_ms: u64::from(s.duration_seconds) * 1000,
                mini: s.mini,
                mini_session: s.mini_session,
                mini_final: s.mini_final,
                mini_calendar: s.mini_calendar,
                mini_start: s.mini_start,
                mini_limit: usize::from(s.mini_limit),
            },
            s,
            prefs,
        }
    }

    /// Es la ventana de las cuentas atrás pequeñas, unida a la del aviso.
    pub fn pequeno(&self) -> bool {
        self.s.companion_for.is_some()
    }

    /// El dominio nombra las sesiones en español; las carreras del calendario
    /// llevan su propio nombre.
    fn nombre(&self, nombre: &str, calendario: bool) -> String {
        if calendario || self.prefs.language == Language::Es {
            return nombre.to_owned();
        }
        match nombre {
            "PRÁCTICAS" => "PRACTICE",
            "QUALY" => "QUALIFYING",
            "CARRERA" => "RACE",
            "SESIÓN" => "SESSION",
            "SALIDA" => "START",
            otro => otro,
        }
        .to_owned()
    }
}

/// Milisegundos de `Momento::ahora`: el único reloj de los avisos.
#[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
fn ms(ahora: f64) -> u64 {
    (ahora.max(0.0) * 1000.0).round() as u64
}

#[derive(Default)]
#[allow(clippy::struct_excessive_bools)] // Independientes entre sí.
pub struct Memoria {
    maquina: Machine,
    vista: View,
    agenda: Vec<CalendarInput>,
    /// Con qué se le dio la agenda a la máquina: `calendar` encendido o no.
    con_agenda: bool,
    cursor: Option<(u64, u64)>,
    entrada: Option<SessionInput>,
    /// Lo de antes de la pausa sigue valiendo.
    hubo_marcha: bool,
    /// Los ya dados, también por el widget de antes.
    dados: Vec<Dado>,
    /// Los que aún no ha recogido el anfitrión.
    sin_recoger: Vec<Dado>,
    /// La fase de salida en curso puede haberla anunciado el widget de antes.
    renacida: bool,
    /// El aviso de ahora es uno ya dado: ni se enseña ni suena.
    repetido: bool,
    suena: u64,
    suena_cero: u64,
    pendientes: Vec<Sonido>,
    /// Lo último que se enseñó: sigue puesto mientras se apaga.
    letrero: Option<Value>,
    /// Queda un umbral por llegar.
    espera: bool,
}

impl Memoria {
    pub fn queda_algo(&self) -> bool {
        self.vista.active.is_some()
            || self.vista.queued > 0
            || !self.vista.minis.is_empty()
            || self.espera
    }

    pub fn dados(&mut self) -> Vec<Dado> {
        std::mem::take(&mut self.sin_recoger)
    }

    pub fn recordar(&mut self, dados: &[Dado]) {
        self.dados = dados.to_vec();
        self.renacida = !dados.is_empty();
    }

    /// Si este aviso ya se dio; si no, lo apunta.
    fn repetido_ya(&mut self, n: &Notice, ahora: u64) -> bool {
        let queda = self.maquina.countdown(&n.event, ahora);
        let (que, hora) = match n.kind {
            Kind::Threshold(m) => (m.to_string(), ahora + queda.map_or(0, |c| c.seconds * 1000)),
            Kind::Finished { .. } => ("fin".to_owned(), ahora),
            Kind::Formation => ("formación".to_owned(), ahora),
            Kind::Start => ("salida".to_owned(), ahora),
        };
        let este = Dado {
            aviso: format!("{}/{que}", n.label),
            hora,
        };
        // Una carrera se puede relanzar: su salida solo es la de antes si ya
        // estaba en marcha al nacer.
        let margen = match n.kind {
            Kind::Formation | Kind::Start if self.renacida => SALIDA_MS,
            Kind::Formation | Kind::Start => 0,
            _ => MISMO_AVISO_MS,
        };
        let ya = self
            .dados
            .iter()
            .any(|d| d.aviso == este.aviso && d.hora.abs_diff(este.hora) < margen);
        if !ya {
            self.dados.push(este.clone());
            let sobran = self.dados.len().saturating_sub(DADOS);
            self.dados.drain(..sobran);
            self.sin_recoger.push(este);
        }
        ya
    }

    pub fn sonidos(&mut self) -> Vec<Sonido> {
        std::mem::take(&mut self.pendientes)
    }

    /// Las carreras del calendario. Dice si ha cambiado algo.
    pub fn agenda(&mut self, carreras: &[CalendarInput], a: &Ajustes, ahora: f64) -> bool {
        let iguales = self.agenda.len() == carreras.len()
            && self.agenda.iter().zip(carreras).all(|(x, y)| {
                x.id == y.id
                    && x.label == y.label
                    && x.starts_at_ms.abs_diff(y.starts_at_ms) < MISMA_HORA_MS
            });
        if iguales {
            return false;
        }
        self.agenda = carreras.to_vec();
        self.poner_agenda(a, ahora);
        true
    }

    fn poner_agenda(&mut self, a: &Ajustes, ahora: f64) {
        self.con_agenda = a.opciones.calendar;
        self.maquina.calendar(&self.agenda, ms(ahora), &a.opciones);
    }

    fn mirar(&mut self, foto: &Snapshot, a: &Ajustes, ahora: u64) {
        let cursor = (foto.epoch, foto.sequence);
        let entrada = dominio::project(foto);
        // Sin foto nueva se vuelve a pasar la misma: no es una noticia.
        if self.cursor == Some(cursor) && self.entrada == entrada {
            return;
        }
        self.cursor = Some(cursor);
        self.entrada.clone_from(&entrada);
        // La salida ha seguido adelante: la próxima ya es otra.
        if let Some(e) = &entrada
            && !matches!(e.phase, Some(Phase::Formation | Phase::Start))
        {
            self.renacida = false;
        }
        self.maquina.session(entrada, ahora, &a.opciones);
    }

    fn anotar_sonido(&mut self, a: &Ajustes, clave: String, tono: Tone, en_vivo: bool) {
        if en_vivo && !a.pequeno() && a.s.sound && a.s.volume > 0 {
            self.pendientes.push(Sonido {
                clave,
                tono,
                volumen: a.s.volume,
            });
        }
    }

    /// Avanza la máquina y apunta lo que tiene que sonar, una vez.
    fn avanzar(&mut self, a: &Ajustes, ahora: u64, en_vivo: bool) {
        self.vista = self.maquina.tick(ahora, &a.opciones);
        if self.vista.sound_revision != self.suena {
            self.suena = self.vista.sound_revision;
            if let Some(n) = self.vista.active.clone() {
                self.repetido = self.repetido_ya(&n, ahora);
                if !self.repetido {
                    self.anotar_sonido(a, n.sound_key(), n.tone(), en_vivo);
                }
            }
        }
        if self.vista.zero_revision != self.suena_cero {
            self.suena_cero = self.vista.zero_revision;
            if a.s.sound_zero {
                self.anotar_sonido(a, self.maquina.zero_sound_key(), Tone::Final, en_vivo);
            }
        }
        self.espera = self.maquina.next_wake_at(ahora, &a.opciones).is_some();
    }

    pub fn pintar(&mut self, foto: &dyn Foto, a: &Ajustes, momento: Momento) -> Value {
        let ahora = ms(momento.ahora);
        if self.con_agenda != a.opciones.calendar {
            self.poner_agenda(a, momento.ahora);
        }
        let pausa = foto.state.source_state == SourceState::Paused;
        if !pausa {
            self.mirar(foto, a, ahora);
            self.hubo_marcha = shows_last_live(foto);
        } else if !self.hubo_marcha {
            let mut viva = foto.ver().clone();
            viva.state.source_state = SourceState::Live;
            self.mirar(&viva, a, ahora);
            self.hubo_marcha = true;
        }
        // Una grabación no es una carrera: es la vista del Studio, y calla.
        let en_vivo = foto.origin.source.kind == SourceKind::Live;
        self.avanzar(a, ahora, en_vivo);
        if a.pequeno() {
            return cuentas(&self.vista.minis, !en_vivo, pausa, a);
        }
        let aviso = self.vista.active.as_ref().filter(|_| !self.repetido);
        let a_la_vista = match aviso {
            Some(n) => {
                let cuenta = self.maquina.countdown(&n.event, ahora);
                self.letrero = Some(letrero(n, cuenta.as_ref(), self.vista.queued, a));
                // Sin movimiento no hay fundido: se ve hasta el final.
                momento.reducido || ahora + TRANSICION_MS < n.ends_at_ms
            }
            None if en_vivo => false,
            None => {
                self.letrero = Some(vista_del_studio(a));
                true
            }
        };
        let mut m = self.letrero.clone().unwrap_or_else(|| vista_del_studio(a));
        m["a_la_vista"] = json!(a_la_vista);
        en_pausa(&mut m, pausa, a);
        m
    }
}

fn en_pausa(m: &mut Value, pausa: bool, a: &Ajustes) {
    m["pausa"] = json!(pausa);
    m["pausa_texto"] = json!(pausa::letrero(pausa, a.prefs));
}

/// Los textos de un letrero, con lo que es igual en todos.
fn base(tono: &str, franja: &str, contexto: &str, titulo: &str, detalle: &str) -> Value {
    json!({
        "en_garaje": false,
        "pausa": false,
        "pausa_texto": "",
        "a_la_vista": false,
        "con_aviso": false,
        "aviso": "",
        "tono": tono,
        "franja": franja.to_uppercase(),
        "contexto": contexto,
        "titulo": titulo,
        "detalle": detalle,
        "valor": "",
        "rotulo": "",
    })
}

fn vista_del_studio(a: &Ajustes) -> Value {
    base(
        "estudio",
        a.prefs.dice("Avisos de sesión", "Session alerts"),
        a.prefs.dice("vista del Studio", "Studio preview"),
        a.prefs.dice("SIN AVISOS", "NO ALERTS"),
        a.prefs.dice(
            "En pista no ocupa nada si no hay avisos",
            "Takes no space on track when there are none",
        ),
    )
}

fn franja(n: &Notice, a: &Ajustes) -> String {
    match n.kind {
        Kind::Threshold(m) if n.calendar => {
            format!("{} · {m} min", a.prefs.dice("Calendario", "Calendar"))
        }
        Kind::Threshold(m) if n.scheduled => {
            format!(
                "{} · {m} min",
                a.prefs.dice("Fin previsto", "Scheduled end")
            )
        }
        Kind::Threshold(1) => a.prefs.dice("Último minuto", "Last minute").into(),
        Kind::Threshold(m) => format!("{} · {m} min", a.prefs.dice("Aviso", "Alert")),
        Kind::Finished {
            qualifying: true, ..
        } => a
            .prefs
            .dice("Qualy terminada", "Qualifying finished")
            .into(),
        Kind::Finished { .. } => a
            .prefs
            .dice("Prácticas terminadas", "Practice finished")
            .into(),
        Kind::Formation => a.prefs.dice("Vuelta de formación", "Formation lap").into(),
        Kind::Start => a.prefs.dice("Salida", "Start").into(),
    }
}

fn titulo(n: &Notice, nombre: &str, a: &Ajustes) -> String {
    match n.kind {
        Kind::Finished {
            best_lap_ms: None, ..
        } => a.prefs.dice("SIN VUELTA VÁLIDA", "NO VALID LAP").into(),
        #[allow(clippy::cast_precision_loss)] // Una vuelta en milésimas.
        Kind::Finished {
            best_lap_ms: Some(ms),
            ..
        } => format!(
            "{} {}",
            a.prefs.dice("MEJOR VUELTA", "BEST LAP"),
            format::lap_time(Some(ms as f64 / 1000.0))
        ),
        Kind::Formation => a.prefs.dice("VUELTA DE FORMACIÓN", "FORMATION LAP").into(),
        Kind::Start => a.prefs.dice("SALIDA INMINENTE", "START IMMINENT").into(),
        Kind::Threshold(_) if n.scheduled => {
            format!(
                "{} · {nombre}",
                a.prefs.dice("FIN PREVISTO", "SCHEDULED END")
            )
        }
        Kind::Threshold(_) if n.calendar => a
            .prefs
            .dice("TU CARRERA EMPIEZA PRONTO", "YOUR RACE STARTS SOON")
            .into(),
        Kind::Threshold(_) => match a.prefs.language {
            Language::Es => format!("EMPIEZA {nombre}"),
            Language::En => format!("{nombre} STARTING"),
        },
    }
}

fn letrero(n: &Notice, cuenta: Option<&Mini>, en_cola: usize, a: &Ajustes) -> Value {
    let nombre = a.nombre(&n.label, n.calendar);
    let terminada = matches!(n.kind, Kind::Finished { .. });
    let mut contexto = if n.calendar {
        "cal".to_owned()
    } else {
        nombre.clone()
    };
    if en_cola > 0 {
        let _ = write!(contexto, " · 1/{}", en_cola + 1);
    }
    if !a.s.sound {
        contexto.push_str(a.prefs.dice(" · sin sonido", " · muted"));
    }
    let detalle = if n.calendar {
        n.label.as_str()
    } else if terminada {
        a.prefs.dice("Resultado de tu clase", "Your class result")
    } else if n.scheduled {
        a.prefs.dice(
            "Horario programado · puede prolongarse",
            "Scheduled time · may be extended",
        )
    } else {
        a.prefs.dice(
            "Inicio anunciado por la sesión",
            "Start announced by the session",
        )
    };
    let tono = match n.tone() {
        Tone::Mild => "suave",
        Tone::Final => "final",
        Tone::Finished => "terminada",
    };
    let mut m = base(
        tono,
        &franja(n, a),
        &contexto,
        &titulo(n, &nombre, a),
        detalle,
    );
    m["valor"] = json!(match n.kind {
        Kind::Finished { position, .. } =>
            position.map_or_else(|| PLACEHOLDER.into(), |p| format!("P{p}")),
        _ => cuenta.map_or_else(|| PLACEHOLDER.into(), |c| valor(c, a)),
    });
    m["rotulo"] = json!(if n.scheduled {
        a.prefs.dice("FIN PREVISTO", "SCHEDULED END")
    } else if terminada {
        a.prefs.dice("POSICIÓN", "POSITION")
    } else if cuenta.is_some_and(|c| c.distance_m.is_some()) {
        a.prefs.dice("A LA LÍNEA", "TO THE LINE")
    } else {
        a.prefs.dice("RESTANTE", "REMAINING")
    });
    m
}

/// «04:59», «≈120 m» o «YA».
fn valor(c: &Mini, a: &Ajustes) -> String {
    let valor = c.value();
    if valor == "YA" {
        a.prefs.dice("YA", "NOW").into()
    } else {
        valor
    }
}

/// Las cuentas atrás pequeñas; en el Studio, sin ninguna, una de muestra.
fn cuentas(minis: &[Mini], studio: bool, pausa: bool, a: &Ajustes) -> Value {
    let mut lista: Vec<Value> = minis
        .iter()
        .map(|c| {
            let fin = if c.scheduled {
                a.prefs.dice("FIN ", "END ")
            } else {
                ""
            };
            let cal = if c.calendar { " · cal" } else { "" };
            json!({
                "id": c.event,
                "rotulo": format!("{fin}{}{cal}", a.nombre(&c.label, c.calendar)),
                "valor": valor(c, a),
                "final": c.tone() == Tone::Final,
            })
        })
        .collect();
    if studio && a.s.mini && lista.is_empty() {
        lista.push(json!({
            "id": "muestra",
            "rotulo": a.prefs.dice("Mini cuenta atrás", "Mini countdown"),
            "valor": "",
            "final": false,
        }));
    }
    // Sin ninguna no se ve nada, tampoco la pausa.
    let pausa = pausa && !lista.is_empty();
    let mut m = json!({ "en_garaje": false, "cuentas": [] });
    m["cuentas"] = Value::Array(lista);
    en_pausa(&mut m, pausa, a);
    m
}

/// Sin datos o sin acceso: solo el texto, en el panel. En las pequeñas no cabe
/// y ya lo dice la otra ventana.
pub fn modelo_de_texto(texto: &str, a: &Ajustes) -> Value {
    if a.pequeno() {
        return cuentas(&[], false, false, a);
    }
    let mut m = vista_del_studio(a);
    m["a_la_vista"] = json!(!texto.is_empty());
    m["con_aviso"] = json!(!texto.is_empty());
    m["aviso"] = json!(texto);
    m
}
