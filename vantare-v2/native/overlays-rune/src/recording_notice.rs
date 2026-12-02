//! Aviso de grabación en pista (#2932, tramo P3): decide qué aviso se ve y
//! cuándo. Lógica pura con reloj inyectado; sin pintor, colocación, hilos ni
//! estado global.
//!
//! El Core repite `recordingEvent` en cada foto mientras dure la situación y
//! la ausencia no afirma nada (contrato v74 / IPC v11). `degraded` solo llega
//! cuando ya se perdió al menos un bloque de esa grabación. Por eso:
//! - la clave `(startedAtMs, estado)` deduplica: repetirla no alarga el aviso;
//! - «parada» (B) y «no se está grabando» (C, #2953) son terminales: sustituyen a
//!   «con pérdidas» (A) y un A posterior de la misma grabación se ignora. El Core
//!   nunca alterna B y C en una grabación, así que comparten memoria;
//! - B y C se recuerdan al empezar cada sesión nueva del juego, mientras sigan
//!   llegando; si ya están en pantalla, cambiar de sesión no reinicia sus 10 s (un
//!   id de sesión provisional que pasa al real no alarga el aviso);
//! - con los overlays ocultos o en repetición el aviso espera sin marcarse visto;
//! - si empieza una repetición con un aviso ya en pantalla, ese aviso queda visto y
//!   caduca sin pintarse (`active` sigue corriendo): lo ya visto no vuelve;
//! - el aviso siempre caduca: nunca queda fijo.
use std::time::{Duration, Instant};
use vantare_domain::{DrivingSituation, Snapshot};
use vantare_ipc::{Demand, Photo, RecordingEventState, Signal};

/// Situación de la grabación que el Core anuncia.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Kind {
    /// A: la grabación sigue, pero ya falta al menos un tramo. El Core solo lo
    /// emite tras registrar un bloque perdido en esa grabación; un relanzamiento
    /// del guardado sin pérdida no avisa. Por eso «Falta un tramo» es exacto.
    Degraded,
    /// B: la grabación se ha parado.
    Stopped,
    /// C: la grabación se pidió y no ha llegado a guardar nada.
    NotStarted,
}

/// Aviso leído de una foto. `started_at_ms` identifica la grabación.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Event {
    pub started_at_ms: u64,
    pub kind: Kind,
}

/// Textos aprobados por la raíz (30-nov; el detalle de A pasó a «Falta un
/// tramo» en la revisión de #2955). Los títulos van unidos con NBSP (U+00A0)
/// para que nunca se partan; el pintor pone la etiqueta en mayúsculas.
#[derive(Debug, PartialEq, Eq)]
pub struct Text {
    pub label: &'static str,
    pub title: &'static str,
    pub detail: &'static str,
}

pub const DEGRADED_TEXT: Text = Text {
    label: "Grabación",
    title: "Grabando\u{a0}con\u{a0}pérdidas",
    detail: "Falta un tramo",
};
pub const STOPPED_TEXT: Text = Text {
    label: "Grabación",
    title: "La\u{a0}grabación\u{a0}se\u{a0}ha\u{a0}parado",
    detail: "Lo guardado hasta ahora se conserva",
};
pub const NOT_STARTED_TEXT: Text = Text {
    label: "Grabación",
    title: "No\u{a0}se\u{a0}está\u{a0}grabando",
    detail: "Las grabaciones anteriores se conservan",
};

const DEGRADED_FOR: Duration = Duration::from_secs(6);
const ENDED_FOR: Duration = Duration::from_secs(10);

impl Kind {
    pub const fn text(self) -> &'static Text {
        match self {
            Self::Degraded => &DEGRADED_TEXT,
            Self::Stopped => &STOPPED_TEXT,
            Self::NotStarted => &NOT_STARTED_TEXT,
        }
    }
    pub const fn duration(self) -> Duration {
        match self {
            Self::Degraded => DEGRADED_FOR,
            Self::Stopped | Self::NotStarted => ENDED_FOR,
        }
    }
    /// B y C: no se está grabando y ya no se va a grabar.
    pub const fn ended(self) -> bool {
        matches!(self, Self::Stopped | Self::NotStarted)
    }
}

/// Único punto que traduce el aviso público de `ipc` (#2963) a los tipos del
/// overlay. Viaja con la foto en la que llegó; su ausencia no afirma nada.
pub fn event_of(photo: &Photo) -> Option<Event> {
    photo.recording.map(|event| Event {
        started_at_ms: event.started_at_ms,
        kind: match event.state {
            RecordingEventState::Degraded => Kind::Degraded,
            RecordingEventState::Stopped => Kind::Stopped,
            RecordingEventState::NotStarted => Kind::NotStarted,
        },
    })
}

/// Lo mínimo que se pide al Core mientras los overlays estén a la vista, para
/// recibir fotos (y con ellas el aviso) aunque ningún widget pida datos. La
/// identidad de sesión viaja en la cabecera de cada foto; `SessionInfo` es la
/// señal más barata y además la mantiene al día.
pub fn minimum_demand(shown: bool) -> Demand {
    let mut demand = Demand::default();
    if shown {
        // 1000 ms es la demanda mínima (coste): el aviso puede tardar hasta ~1 s
        // en salir tras producirse; no se baja para cumplir los 250 ms antiguos.
        demand.request(Signal::SessionInfo, 1000);
    }
    demand
}

/// Aviso en pantalla: qué es y entre qué instantes se ve. El fundido es del pintor.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Shown {
    pub kind: Kind,
    pub since: Instant,
    pub until: Instant,
}

/// Identidad de la sesión del juego: época del Core y sesión del simulador.
type Session = (u64, u64);

pub struct Notices {
    active: Option<Shown>,
    /// Grabación cuyo aviso A ya se vio.
    degraded_seen: Option<u64>,
    /// Grabación y sesión en las que B o C se vieron por última vez.
    ended_seen: Option<(u64, Session)>,
    shown: bool,
    replay: bool,
}

impl Notices {
    pub fn new(shown: bool) -> Self {
        Self {
            active: None,
            degraded_seen: None,
            ended_seen: None,
            shown,
            replay: false,
        }
    }

    /// Una foto recibida, con su aviso si lo trae. Se llama antes de cualquier
    /// filtro de demanda: una foto que no sirve a los widgets sigue avisando.
    pub fn observe(&mut self, event: Option<Event>, snapshot: &Snapshot, now: Instant) {
        self.replay = snapshot.state.driving_situation == DrivingSituation::Replay;
        // La ausencia no crea, alarga ni sustituye un aviso.
        let Some(event) = event else { return };
        if !self.presentable() {
            // Retenido: el Core lo repite y saldrá con la primera foto visible.
            return;
        }
        let session = (snapshot.epoch, snapshot.state.session.id.0);
        let recording = event.started_at_ms;
        let due = match event.kind {
            Kind::Degraded => {
                self.degraded_seen != Some(recording)
                    && self.ended_seen.is_none_or(|(seen, _)| seen != recording)
                    && !self.running(now).is_some_and(|a| a.kind.ended())
            }
            Kind::Stopped | Kind::NotStarted => self.ended_seen != Some((recording, session)),
        };
        if !due {
            return;
        }
        match event.kind {
            Kind::Degraded => self.degraded_seen = Some(recording),
            Kind::Stopped | Kind::NotStarted => {
                let same_recording = self.ended_seen.is_some_and(|(seen, _)| seen == recording);
                self.ended_seen = Some((recording, session));
                // Aviso final de esta grabación ya en pantalla: la sesión nueva cuenta
                // como vista y el temporizador sigue; nunca se alarga por un cambio de id.
                if same_recording && self.running(now).is_some_and(|a| a.kind.ended()) {
                    return;
                }
            }
        }
        self.active = Some(Shown {
            kind: event.kind,
            since: now,
            until: now + event.kind.duration(),
        });
    }

    /// Mostrar u ocultar los overlays. Lo que ya se vio no vuelve a salir.
    pub fn set_shown(&mut self, shown: bool) {
        self.shown = shown;
    }

    /// El aviso que debe pintarse ahora, si hay alguno.
    pub fn visible(&self, now: Instant) -> Option<Shown> {
        self.running(now).filter(|_| self.presentable())
    }

    fn running(&self, now: Instant) -> Option<Shown> {
        self.active.filter(|a| now < a.until)
    }

    fn presentable(&self) -> bool {
        self.shown && !self.replay
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use vantare_domain::SessionId;

    fn snapshot(session: u64, situation: DrivingSituation) -> Snapshot {
        let mut snapshot = vantare_ipc::source::fixed();
        snapshot.state.session.id = SessionId(session);
        snapshot.state.driving_situation = situation;
        snapshot
    }
    fn on_track(session: u64) -> Snapshot {
        snapshot(session, DrivingSituation::OnTrack)
    }
    const fn event(started_at_ms: u64, kind: Kind) -> Option<Event> {
        Some(Event {
            started_at_ms,
            kind,
        })
    }
    fn ms(start: Instant, ms: u64) -> Instant {
        start + Duration::from_millis(ms)
    }

    #[test]
    fn a_shows_six_seconds_once_and_repeating_it_never_extends_it() {
        let start = Instant::now();
        let mut notices = Notices::new(true);
        let photo = on_track(1);
        assert_eq!(notices.visible(start), None);
        // El Core repite el aviso en cada foto, 1000 veces a 100 Hz.
        for step in 0..1000 {
            notices.observe(event(5, Kind::Degraded), &photo, ms(start, step * 10));
        }
        let shown = notices.visible(start).expect("A visible");
        assert_eq!(shown.kind, Kind::Degraded);
        assert_eq!((shown.since, shown.until), (start, ms(start, 6000)));
        assert_eq!(notices.visible(ms(start, 5999)), Some(shown));
        assert_eq!(notices.visible(ms(start, 6000)), None);
        notices.observe(event(5, Kind::Degraded), &photo, ms(start, 60_000));
        assert_eq!(notices.visible(ms(start, 60_000)), None, "una sola vez");
        // Otra sesión no repite A: el recordatorio es solo de B.
        notices.observe(event(5, Kind::Degraded), &on_track(2), ms(start, 61_000));
        assert_eq!(notices.visible(ms(start, 61_000)), None);
    }

    #[test]
    fn b_replaces_a_at_once_and_a_later_a_of_that_recording_is_ignored() {
        let start = Instant::now();
        let mut notices = Notices::new(true);
        let photo = on_track(1);
        notices.observe(event(5, Kind::Degraded), &photo, start);
        notices.observe(event(5, Kind::Stopped), &photo, ms(start, 2000));
        let shown = notices.visible(ms(start, 2000)).expect("B visible");
        assert_eq!(shown.kind, Kind::Stopped);
        assert_eq!(shown.until, ms(start, 12_000));
        notices.observe(event(5, Kind::Degraded), &photo, ms(start, 3000));
        assert_eq!(notices.visible(ms(start, 3000)), Some(shown));
        notices.observe(event(5, Kind::Degraded), &photo, ms(start, 20_000));
        assert_eq!(notices.visible(ms(start, 20_000)), None);
    }

    #[test]
    fn b_is_ten_seconds_and_reminded_only_when_a_new_game_session_starts() {
        let start = Instant::now();
        let mut notices = Notices::new(true);
        notices.observe(event(5, Kind::Stopped), &on_track(1), start);
        assert_eq!(
            notices.visible(ms(start, 9999)).map(|s| s.kind),
            Some(Kind::Stopped)
        );
        assert_eq!(notices.visible(ms(start, 10_000)), None);
        // La misma sesión no lo repite.
        notices.observe(event(5, Kind::Stopped), &on_track(1), ms(start, 30_000));
        assert_eq!(notices.visible(ms(start, 30_000)), None);
        // Clasificación: recordatorio de 10 s, y una sola vez en esa sesión.
        notices.observe(event(5, Kind::Stopped), &on_track(2), ms(start, 40_000));
        let reminder = notices.visible(ms(start, 40_000)).expect("recordatorio");
        assert_eq!(reminder.until, ms(start, 50_000));
        notices.observe(event(5, Kind::Stopped), &on_track(2), ms(start, 45_000));
        assert_eq!(notices.visible(ms(start, 45_000)), Some(reminder));
        assert_eq!(notices.visible(ms(start, 50_000)), None);
        // Sin aviso en la sesión nueva no hay recordatorio: la ausencia no afirma nada.
        notices.observe(None, &on_track(3), ms(start, 60_000));
        assert_eq!(notices.visible(ms(start, 60_000)), None);
        // Un Core nuevo es otra identidad de sesión aunque el simulador repita el id.
        let mut restarted = on_track(2);
        restarted.epoch += 1;
        notices.observe(event(5, Kind::Stopped), &restarted, ms(start, 70_000));
        assert!(notices.visible(ms(start, 70_000)).is_some());
    }

    #[test]
    fn event_of_translates_every_ipc_state_and_absence_stays_absent() {
        let mut photo = Photo::full(std::sync::Arc::new(vantare_ipc::source::fixed()));
        assert_eq!(event_of(&photo), None);
        for (state, kind) in [
            (RecordingEventState::Degraded, Kind::Degraded),
            (RecordingEventState::Stopped, Kind::Stopped),
            (RecordingEventState::NotStarted, Kind::NotStarted),
        ] {
            photo.recording = Some(vantare_ipc::RecordingEvent {
                started_at_ms: 1_700_000_000_000,
                state,
            });
            assert_eq!(event_of(&photo), event(1_700_000_000_000, kind));
        }
    }

    #[test]
    fn c_shows_ten_seconds_once_per_game_session_and_a_never_covers_it() {
        let start = Instant::now();
        let mut notices = Notices::new(true);
        notices.observe(event(5, Kind::Degraded), &on_track(0), start);
        // C sustituye a A y, repetido 1000 veces, ni se alarga ni se reinicia,
        // tampoco cuando el id de sesión provisional pasa al real.
        for step in 0..1000 {
            let photo = on_track(u64::from(step >= 100));
            notices.observe(
                event(5, Kind::NotStarted),
                &photo,
                ms(start, 1000 + step * 10),
            );
        }
        let shown = notices.visible(ms(start, 10_999)).expect("C visible");
        assert_eq!(shown.kind, Kind::NotStarted);
        assert_eq!(
            (shown.since, shown.until),
            (ms(start, 1000), ms(start, 11_000))
        );
        notices.observe(event(5, Kind::Degraded), &on_track(1), ms(start, 20_000));
        assert_eq!(notices.visible(ms(start, 20_000)), None, "A posterior");
        notices.observe(event(5, Kind::NotStarted), &on_track(1), ms(start, 21_000));
        assert_eq!(notices.visible(ms(start, 21_000)), None, "ya visto");
        // Sesión nueva: recordatorio, que un A de otra grabación no interrumpe.
        notices.observe(event(5, Kind::NotStarted), &on_track(2), ms(start, 30_000));
        notices.observe(event(9, Kind::Degraded), &on_track(2), ms(start, 31_000));
        let reminder = notices.visible(ms(start, 31_000)).expect("recordatorio");
        assert_eq!(reminder.kind, Kind::NotStarted);
        assert_eq!(reminder.until, ms(start, 40_000));
        // Una grabación nueva vuelve a avisar en la misma sesión.
        notices.observe(event(12, Kind::NotStarted), &on_track(2), ms(start, 50_000));
        assert!(notices.visible(ms(start, 50_000)).is_some());
    }

    #[test]
    fn c_waits_while_hidden_or_in_replay_without_being_marked_seen() {
        let start = Instant::now();
        let mut notices = Notices::new(false);
        notices.observe(event(5, Kind::NotStarted), &on_track(1), start);
        notices.set_shown(true);
        let replay = snapshot(1, DrivingSituation::Replay);
        notices.observe(event(5, Kind::NotStarted), &replay, ms(start, 1000));
        assert_eq!(notices.visible(ms(start, 1000)), None);
        notices.observe(event(5, Kind::NotStarted), &on_track(1), ms(start, 20_000));
        let shown = notices.visible(ms(start, 20_000)).expect("C");
        assert_eq!(shown.since, ms(start, 20_000));
    }

    #[test]
    fn a_provisional_session_id_becoming_real_never_restarts_a_visible_b() {
        let start = Instant::now();
        let mut notices = Notices::new(true);
        notices.observe(event(5, Kind::Stopped), &on_track(0), start);
        let shown = notices.visible(start).expect("B");
        // El id provisional pasa al real dos segundos después: B sigue igual.
        notices.observe(event(5, Kind::Stopped), &on_track(7), ms(start, 2000));
        assert_eq!(notices.visible(ms(start, 2000)), Some(shown));
        assert_eq!(notices.visible(ms(start, 10_000)), None, "no se alarga");
        // Y esa sesión ya cuenta como vista: no hay recordatorio al caducar.
        notices.observe(event(5, Kind::Stopped), &on_track(7), ms(start, 11_000));
        assert_eq!(notices.visible(ms(start, 11_000)), None);
        // La sesión siguiente sí lo recuerda.
        notices.observe(event(5, Kind::Stopped), &on_track(8), ms(start, 30_000));
        assert!(notices.visible(ms(start, 30_000)).is_some());
    }

    #[test]
    fn a_new_recording_warns_again() {
        let start = Instant::now();
        let mut notices = Notices::new(true);
        let photo = on_track(1);
        notices.observe(event(5, Kind::Degraded), &photo, start);
        notices.observe(event(9, Kind::Degraded), &photo, ms(start, 7000));
        assert!(notices.visible(ms(start, 7000)).is_some());
        notices.observe(event(5, Kind::Stopped), &photo, ms(start, 20_000));
        notices.observe(event(9, Kind::Stopped), &photo, ms(start, 31_000));
        let shown = notices
            .visible(ms(start, 31_000))
            .expect("B de la grabación nueva");
        assert_eq!(shown.since, ms(start, 31_000));
    }

    #[test]
    fn a_never_interrupts_a_running_b_and_waits_for_it() {
        let start = Instant::now();
        let mut notices = Notices::new(true);
        let photo = on_track(1);
        notices.observe(event(5, Kind::Stopped), &photo, start);
        notices.observe(event(9, Kind::Degraded), &photo, ms(start, 1000));
        assert_eq!(
            notices.visible(ms(start, 1000)).map(|s| s.kind),
            Some(Kind::Stopped)
        );
        notices.observe(event(9, Kind::Degraded), &photo, ms(start, 10_000));
        assert_eq!(
            notices.visible(ms(start, 10_000)).map(|s| s.kind),
            Some(Kind::Degraded)
        );
    }

    #[test]
    fn absence_never_creates_extends_or_replaces_a_notice() {
        let start = Instant::now();
        let mut notices = Notices::new(true);
        for step in 0..100 {
            notices.observe(None, &on_track(step), ms(start, step));
        }
        assert_eq!(notices.visible(ms(start, 100)), None);
        notices.observe(event(5, Kind::Degraded), &on_track(1), ms(start, 200));
        let shown = notices.visible(ms(start, 200)).expect("A");
        notices.observe(None, &on_track(1), ms(start, 3000));
        assert_eq!(notices.visible(ms(start, 3000)), Some(shown));
        assert_eq!(notices.visible(shown.until), None);
    }

    #[test]
    fn hidden_overlays_and_replays_hold_the_notice_without_marking_it_seen() {
        let start = Instant::now();
        let mut notices = Notices::new(false);
        notices.observe(event(5, Kind::Stopped), &on_track(1), start);
        assert_eq!(notices.visible(start), None);
        notices.set_shown(true);
        let replay = snapshot(1, DrivingSituation::Replay);
        notices.observe(event(5, Kind::Stopped), &replay, ms(start, 1000));
        assert_eq!(
            notices.visible(ms(start, 1000)),
            None,
            "espera a salir de la repetición"
        );
        // Garaje y pausa se ven: es cuando mejor se lee.
        notices.observe(
            event(5, Kind::Stopped),
            &snapshot(1, DrivingSituation::Paused),
            ms(start, 2000),
        );
        let shown = notices
            .visible(ms(start, 2000))
            .expect("sale al salir de la repetición");
        assert_eq!(shown.since, ms(start, 2000));
        // Ocultar durante el aviso lo esconde; lo ya visto no vuelve a salir.
        notices.set_shown(false);
        assert_eq!(notices.visible(ms(start, 3000)), None);
        notices.set_shown(true);
        notices.observe(
            event(5, Kind::Stopped),
            &snapshot(1, DrivingSituation::Garage),
            ms(start, 12_000),
        );
        assert_eq!(notices.visible(ms(start, 12_000)), None);
    }

    #[test]
    fn approved_texts_never_claim_recording_is_fine_and_titles_never_break() {
        for kind in [Kind::Degraded, Kind::Stopped, Kind::NotStarted] {
            let text = kind.text();
            assert_eq!(text.label, "Grabación");
            assert!(
                !text.title.contains(' '),
                "{:?}: título con espacios normales",
                kind
            );
            assert!(text.title.contains('\u{a0}'));
            for line in [text.label, text.title, text.detail] {
                // Se compara el texto normalizado: el NBSP no debe esconder nada.
                let plain = line.replace('\u{a0}', " ");
                assert_ne!(plain.trim(), "Grabando");
                for banned in [
                    "Completa",
                    "OK",
                    "Sin grabar",
                    "Puede faltar",
                    "storage",
                    "writer",
                    "cuota",
                    "poda",
                ] {
                    assert!(!plain.contains(banned), "{kind:?}: «{banned}»");
                }
                assert!(!plain.chars().any(|c| c.is_ascii_digit()));
            }
        }
        assert_eq!(
            Kind::Degraded.text().title.replace('\u{a0}', " "),
            "Grabando con pérdidas"
        );
        assert_eq!(Kind::Degraded.text().detail, "Falta un tramo");
        assert_eq!(
            Kind::Stopped.text().title.replace('\u{a0}', " "),
            "La grabación se ha parado"
        );
        assert_eq!(
            Kind::Stopped.text().detail,
            "Lo guardado hasta ahora se conserva"
        );
        assert_eq!(
            Kind::NotStarted.text().title.replace('\u{a0}', " "),
            "No se está grabando"
        );
        assert_eq!(
            Kind::NotStarted.text().detail,
            "Las grabaciones anteriores se conservan"
        );
    }

    #[test]
    fn the_minimum_demand_exists_only_while_the_overlays_are_shown() {
        let shown = minimum_demand(true);
        assert!(shown.contains(Signal::SessionInfo));
        assert!(!shown.contains(Signal::Cars), "sin datos por coche");
        assert!(minimum_demand(false).is_empty());
    }
}
