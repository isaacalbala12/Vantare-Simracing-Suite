//! Historial corto del widget construido solo con fotos observadas.
use crate::{
    CarId, Quality, SessionId, SourceState,
    delta::{Board, Reference},
};
use std::collections::VecDeque;
use std::time::Duration;

use crate::Snapshot;
use crate::format::{self, Language, Preferences};

const MAX_SAMPLES: usize = 120;
// Hasta ocho segundos a la cadencia del widget, incluyendo ambos extremos.
const EXTENDED_MAX_SAMPLES: usize = 161;
const WINDOW: Duration = Duration::from_secs(4);
const CADENCE: Duration = Duration::from_millis(50);
// El silencio supera el plazo de frescura del nucleo (500 ms).
const GAP: Duration = Duration::from_millis(500);

type Identity = (
    u64,
    SessionId,
    Option<CarId>,
    Option<u32>,
    Reference,
    Option<u64>,
);

#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Sample {
    pub at: Duration,
    pub delta_seconds: Option<f64>,
    /// Comienza otro tramo, sin interpolar a traves de un hueco.
    pub break_before: bool,
}

#[derive(Clone, Debug, Default)]
pub struct Trace {
    samples: VecDeque<Sample>,
    identity: Option<Identity>,
    last_seen: Option<(u64, Duration)>,
    cut: bool,
}

impl Trace {
    pub fn samples(&self) -> &VecDeque<Sample> {
        &self.samples
    }
    pub fn push(&mut self, snapshot: &Snapshot) -> bool {
        self.push_with_window(snapshot, WINDOW)
    }
    pub fn push_with_window(&mut self, snapshot: &Snapshot, window: Duration) -> bool {
        let reference = snapshot
            .state
            .player_car()
            .and_then(|c| displayed(&c.best_lap_s))
            .filter(|v| *v > 0.0);
        self.push_values(
            snapshot,
            window,
            Reference::PersonalBest,
            reference,
            snapshot
                .state
                .player
                .map_or(Quality::Unavailable, |p| p.delta_best_s),
        )
    }

    /// Misma historia observada, con la referencia ya proyectada por Delta.
    pub fn push_with_board(
        &mut self,
        snapshot: &Snapshot,
        window: Duration,
        board: &Board,
    ) -> bool {
        self.push_values(
            snapshot,
            window,
            board.reference,
            board.reference_lap_s,
            board.delta,
        )
    }

    fn push_values(
        &mut self,
        snapshot: &Snapshot,
        window: Duration,
        reference_kind: Reference,
        reference: Option<f64>,
        delta: Quality<f64>,
    ) -> bool {
        let window = window.clamp(Duration::from_secs(1), Duration::from_secs(8));
        let car = snapshot.state.player_car();
        let lap = car.and_then(|c| c.laps.last_known().copied());
        let reference = reference.map(f64::to_bits);
        let mut identity = (
            snapshot.epoch,
            snapshot.state.session.id,
            snapshot.state.player.map(|p| p.car),
            lap,
            reference_kind,
            reference,
        );
        // Mantener la serie observada durante una pausa/stale no crea muestras
        // nuevas ni convierte la referencia anterior en un dato fresco.
        if matches!(
            snapshot.state.source_state,
            SourceState::Paused | SourceState::Stale
        ) && identity.5.is_none()
            && let Some(previous) = self.identity
            && (identity.0, identity.1, identity.2, identity.3, identity.4)
                == (previous.0, previous.1, previous.2, previous.3, previous.4)
        {
            identity.5 = previous.5;
        }
        let mut changed = false;
        if self.identity != Some(identity) {
            changed = !self.samples.is_empty();
            self.samples.clear();
            self.identity = Some(identity);
            self.last_seen = None;
            self.cut = true;
        }
        if snapshot.state.source_state != SourceState::Live {
            self.cut = true;
            if matches!(
                snapshot.state.source_state,
                SourceState::Waiting | SourceState::Lost
            ) {
                changed |= !self.samples.is_empty();
                self.samples.clear();
            }
            return changed;
        }
        let at = snapshot.origin.received_at;
        if let Some((sequence, previous)) = self.last_seen {
            if snapshot.sequence <= sequence {
                return changed;
            }
            self.cut |= at.saturating_sub(previous) > GAP;
            if at < previous {
                changed |= !self.samples.is_empty();
                self.samples.clear();
                self.cut = true;
            }
        }
        self.last_seen = Some((snapshot.sequence, at));
        let value = delta.current().copied().filter(|v| v.is_finite());
        self.cut |= value.is_none();
        if self
            .samples
            .back()
            .is_some_and(|p| at.saturating_sub(p.at) < CADENCE)
            || (self.samples.is_empty() && value.is_none())
        {
            return changed;
        }
        self.samples.push_back(Sample {
            at,
            delta_seconds: value,
            break_before: self.cut,
        });
        self.cut = value.is_none();
        let max_samples = if window > WINDOW {
            EXTENDED_MAX_SAMPLES
        } else {
            MAX_SAMPLES
        };
        while self.samples.len() > max_samples
            || self
                .samples
                .front()
                .is_some_and(|p| at.saturating_sub(p.at) > window)
        {
            self.samples.pop_front();
        }
        true
    }
}

/// Solo los valores dibujados: revisiones y cambios bajo el redondeo no repintan.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct ViewModel {
    pub current_text: String,
    pub trend_text: &'static str,
    pub trend: Trend,
    pub status_text: Option<&'static str>,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Trend {
    Gaining,
    Losing,
    Stable,
    Unknown,
}

pub fn project(snapshot: &Snapshot, prefs: Preferences) -> ViewModel {
    project_delta(
        snapshot,
        prefs,
        snapshot
            .state
            .player
            .map_or(Quality::Unavailable, |p| p.delta_best_s),
    )
}

fn project_delta(snapshot: &Snapshot, prefs: Preferences, delta: Quality<f64>) -> ViewModel {
    let current = snapshot
        .state
        .player
        .filter(|_| {
            !matches!(
                snapshot.state.source_state,
                SourceState::Waiting | SourceState::Lost
            )
        })
        .and_then(|_| displayed(&delta));
    ViewModel {
        current_text: delta_text(current),
        trend_text: match prefs.language {
            Language::Es => "DESCONOCIDO",
            Language::En => "UNKNOWN",
        },
        trend: Trend::Unknown,
        status_text: match (
            // La fuente sigue viva, pero el delta que se enseña ha caducado.
            match (snapshot.state.source_state, delta) {
                (SourceState::Live, Quality::Stale(_)) => SourceState::Stale,
                (state, _) => state,
            },
            prefs.language,
        ) {
            (SourceState::Live, _) => None,
            (SourceState::Paused, Language::Es) => Some("EN PAUSA"),
            (SourceState::Paused, Language::En) => Some("PAUSED"),
            (SourceState::Waiting, Language::Es) => Some("SIN DATOS"),
            (SourceState::Waiting, Language::En) => Some("NO DATA"),
            (SourceState::Stale, Language::Es) => Some("DATOS ANTIGUOS"),
            (SourceState::Stale, Language::En) => Some("DATA OUT OF DATE"),
            (SourceState::Lost, Language::Es) => Some("DESCONECTADO"),
            (SourceState::Lost, Language::En) => Some("DISCONNECTED"),
        },
    }
}

fn displayed(q: &crate::Quality<f64>) -> Option<f64> {
    match q {
        crate::Quality::Reliable(v) | crate::Quality::Estimated(v) | crate::Quality::Stale(v)
            if v.is_finite() =>
        {
            Some(*v)
        }
        _ => None,
    }
}

impl Trace {
    pub fn project(&self, snapshot: &Snapshot, prefs: Preferences) -> ViewModel {
        self.project_delta(
            snapshot,
            prefs,
            snapshot
                .state
                .player
                .map_or(Quality::Unavailable, |p| p.delta_best_s),
        )
    }

    pub fn project_with_board(
        &self,
        snapshot: &Snapshot,
        prefs: Preferences,
        board: &Board,
    ) -> ViewModel {
        self.project_delta(snapshot, prefs, board.delta)
    }

    fn project_delta(
        &self,
        snapshot: &Snapshot,
        prefs: Preferences,
        delta: Quality<f64>,
    ) -> ViewModel {
        let mut vm = project_delta(snapshot, prefs, delta);
        if matches!(
            snapshot.state.source_state,
            SourceState::Waiting | SourceState::Lost
        ) {
            return vm;
        }
        // Una ausencia actual no hereda el ultimo valor conocido como fresco.
        if displayed(&delta).is_some()
            && let Some(value) = self.samples.back().and_then(|p| p.delta_seconds)
        {
            vm.current_text = delta_text(Some(value));
        }
        let recent: Vec<_> = self.samples.iter().rev().take(20).collect();
        if !self.cut
            && recent.len() == 20
            && recent.iter().take(19).all(|p| !p.break_before)
            && recent.iter().all(|p| p.delta_seconds.is_some())
        {
            let mean = |points: &[&Sample]| {
                // El productivo suma de antigua a reciente, también en los empates.
                points
                    .iter()
                    .rev()
                    .filter_map(|p| p.delta_seconds)
                    .sum::<f64>()
                    / 10.0
            };
            let current = mean(&recent[..10]);
            let previous = mean(&recent[10..]);
            vm.trend = if current < previous - 0.01 {
                Trend::Gaining
            } else if current > previous + 0.01 {
                Trend::Losing
            } else {
                Trend::Stable
            };
        }
        vm.trend_text = match (vm.trend, prefs.language) {
            (Trend::Gaining, Language::Es) => "GANANDO",
            (Trend::Gaining, Language::En) => "GAINING",
            (Trend::Losing, Language::Es) => "PERDIENDO",
            (Trend::Losing, Language::En) => "LOSING",
            (Trend::Stable, Language::Es) => "ESTABLE",
            (Trend::Stable, Language::En) => "STABLE",
            (Trend::Unknown, Language::Es) => "DESCONOCIDO",
            (Trend::Unknown, Language::En) => "UNKNOWN",
        };
        vm
    }
}

/// El kit `format` no tiene delta con signo, tres decimales y cero válido.
/// Mantener aquí hasta compartirlo con otro consumidor; empate como JS toFixed.
#[allow(clippy::float_cmp)] // La igualdad exacta distingue el empate de toFixed.
fn delta_text(seconds: Option<f64>) -> String {
    let Some(seconds) = seconds.filter(|value| value.is_finite()) else {
        return format::PLACEHOLDER.into();
    };
    let magnitude = seconds.abs();
    // Exact binary ties at three decimals are odd multiples of 1/16.
    let scaled = magnitude * 1000.0;
    let rounded = if magnitude.rem_euclid(0.125) == 0.0625 {
        (scaled.floor() + 1.0) / 1000.0
    } else {
        magnitude
    };
    format!("{}{rounded:.3}", if seconds < 0.0 { "-" } else { "+" })
}

/// Prepara la misma referencia para la traza, la vuelta y sus detalles.
pub fn project_board(snapshot: &Snapshot, prefs: Preferences, reference: &str) -> Board {
    let reference = match reference {
        "optimal" => crate::delta::Reference::Optimal,
        "leader" => crate::delta::Reference::Leader,
        _ => crate::delta::Reference::PersonalBest,
    };
    let mut board = crate::delta::project_reference(snapshot, prefs, reference);
    if reference != crate::delta::Reference::PersonalBest && board.reference_lap_s.is_none() {
        board.delta = crate::Quality::Unavailable;
    }
    board
}

/// Historia de vuelta observada, indexada por distancia; nunca rellena huecos.
#[derive(Clone, Copy, Debug)]
pub struct LapPoint {
    pub progress: f32,
    pub delta: f32,
    pub cut: bool,
}
type LapIdentity = (
    u64,
    SessionId,
    CarId,
    crate::delta::Reference,
    Option<u64>,
    Option<u64>,
);

#[derive(Clone, Default)]
pub struct LapHistory {
    pub points: Vec<LapPoint>,
    pub previous: Vec<LapPoint>,
    identity: Option<LapIdentity>,
    lap: Option<u32>,
    last_sequence: Option<u64>,
    cut: bool,
    last_at: Option<std::time::Duration>,
}
impl LapHistory {
    pub fn push(&mut self, snapshot: &Snapshot) -> bool {
        let board = crate::delta::project(snapshot, crate::format::Preferences::default());
        self.push_with_board(snapshot, &board)
    }

    #[allow(
        clippy::too_many_lines,
        clippy::cast_possible_truncation,
        clippy::cast_sign_loss
    )] // Traslado literal desde GPUI: conserva los casts y los cortes observados.
    pub fn push_with_board(&mut self, snapshot: &Snapshot, board: &crate::delta::Board) -> bool {
        let mut changed = false;
        let reference = board.reference_lap_s.map(f64::to_bits);
        let length = snapshot
            .state
            .session
            .track_length_m
            .current()
            .filter(|v| v.is_finite() && **v > 0.0)
            .map(|v| v.to_bits());
        let identity = snapshot.state.player.map(|p| {
            (
                snapshot.epoch,
                snapshot.state.session.id,
                p.car,
                board.reference,
                reference,
                length,
            )
        });
        if identity != self.identity
            || matches!(
                snapshot.state.source_state,
                SourceState::Waiting | SourceState::Lost
            )
        {
            changed = !self.points.is_empty() || !self.previous.is_empty();
            *self = Self {
                identity,
                ..Self::default()
            };
            if snapshot.state.source_state != SourceState::Live {
                return changed;
            }
        }
        let lap = snapshot
            .state
            .player_car()
            .and_then(|c| c.laps.current().copied());
        if lap != self.lap {
            self.previous = if self.lap.and_then(|n| n.checked_add(1)) == lap {
                std::mem::take(&mut self.points)
            } else {
                self.points.clear();
                Vec::new()
            };
            self.lap = lap;
            self.last_sequence = None;
            self.cut = true;
        }
        let Some(_player) = snapshot.state.player else {
            return changed;
        };
        let car = snapshot.state.player_car();
        let progress = car
            .and_then(|c| c.lap_distance_m.current())
            .zip(snapshot.state.session.track_length_m.current())
            .and_then(|(d, l)| {
                (d.is_finite() && l.is_finite() && *l > 0.0 && *d >= 0.0 && d <= l)
                    .then_some((d / l) as f32)
            });
        let delta = match board.delta {
            Quality::Reliable(v) | Quality::Estimated(v) if v.is_finite() => Some(v as f32),
            _ => None,
        };
        if snapshot.state.source_state != SourceState::Live || progress.is_none() || delta.is_none()
        {
            self.cut = true;
            return changed;
        }
        if self.last_sequence.is_some_and(|n| snapshot.sequence <= n) {
            return changed;
        }
        let at = snapshot.origin.received_at;
        self.cut |= self.last_at.is_some_and(|last| {
            at < last || at.saturating_sub(last) > std::time::Duration::from_millis(500)
        });
        self.last_at = Some(at);
        self.last_sequence = Some(snapshot.sequence);
        let (Some(progress), Some(delta)) = (progress, delta) else {
            return changed;
        };
        if self.points.last().is_some_and(|p| progress < p.progress) {
            self.points.clear();
            self.cut = true;
        }
        // Un punto por milésima de vuelta limita memoria y coste a 1001 puntos.
        if self
            .points
            .last()
            .is_some_and(|p| (p.progress * 1000.0) as u32 == (progress * 1000.0) as u32)
        {
            return changed;
        }
        self.points.push(LapPoint {
            progress,
            delta,
            cut: self.cut,
        });
        self.cut = false;
        true
    }
}

#[derive(Clone, Default, PartialEq)]
pub struct Details {
    pub invalid: bool,
    pub header: String,
    pub position: String,
    pub sectors: [Option<f64>; 3],
    pub sector_text: [String; 3],
}
impl Details {
    pub fn from(snapshot: &Snapshot, prefs: Preferences, board: &crate::delta::Board) -> Self {
        let es = prefs.language == crate::format::Language::Es;
        let car = snapshot.state.player_car();
        let best = crate::format::lap_time(board.reference_lap_s);
        let reference = match (board.reference, es) {
            (crate::delta::Reference::Optimal, true) => "ÓPTIMA",
            (crate::delta::Reference::Optimal, false) => "OPTIMAL",
            (crate::delta::Reference::Leader, true) => "LÍDER DE CLASE",
            (crate::delta::Reference::Leader, false) => "CLASS LEADER",
            (_, true) => "TU MEJOR",
            (_, false) => "YOUR BEST",
        };
        let progress = car
            .and_then(|c| c.lap_distance_m.current())
            .zip(snapshot.state.session.track_length_m.current())
            .filter(|(d, l)| d.is_finite() && l.is_finite() && **l > 0.0 && **d >= 0.0 && d <= l)
            .map(|(d, l)| d / l * 100.0);
        let sectors = std::array::from_fn(|i| {
            car.filter(|_| board.reference != crate::delta::Reference::Leader)
                .and_then(|c| c.current_sectors_s.get(i).zip(c.best_sectors_s.get(i)))
                .and_then(|(a, b)| a.current().zip(b.current()))
                .filter(|(a, b)| a.is_finite() && b.is_finite() && **a > 0.0 && **b > 0.0)
                .map(|(a, b)| a - b)
                .filter(|v| v.is_finite())
        });
        Self {
            invalid: snapshot
                .state
                .player
                .is_some_and(|p| p.lap_invalid.current() == Some(&true)),
            header: if es {
                format!("HISTORIAL DE DELTA · VS {reference} {best}")
            } else {
                format!("DELTA HISTORY · VS {reference} {best}")
            },
            position: car
                .and_then(|c| c.laps.current())
                .zip(progress)
                .map_or_else(String::new, |(lap, p)| {
                    format!(
                        "{} {} · {p:.0} %",
                        if es { "VUELTA" } else { "LAP" },
                        lap.saturating_add(1)
                    )
                }),
            sectors,
            sector_text: sectors
                .map(|delta| delta.map_or_else(|| "—".into(), |v| format!("{v:+.3}"))),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::{Player, Quality, Source, State};

    #[test]
    fn projects_quality_without_inventing_a_value_or_a_trend() {
        for (quality, expected) in [
            (Quality::Reliable(0.214), "+0.214"),
            (Quality::Estimated(-0.08), "-0.080"),
            (Quality::Reliable(0.0), "+0.000"),
            (Quality::Stale(0.214), "+0.214"),
            (Quality::Unavailable, format::PLACEHOLDER),
            (Quality::Reliable(f64::NAN), format::PLACEHOLDER),
            (Quality::Estimated(f64::INFINITY), format::PLACEHOLDER),
        ] {
            let snapshot = Snapshot {
                state: State {
                    source_state: SourceState::Live,
                    player: Some(Player {
                        delta_best_s: quality,
                        ..Player::default()
                    }),
                    ..State::default()
                },
                ..Snapshot::default()
            };
            for (language, trend) in [(Language::Es, "DESCONOCIDO"), (Language::En, "UNKNOWN")] {
                let vm = project(
                    &snapshot,
                    Preferences {
                        language,
                        ..Preferences::default()
                    },
                );
                assert_eq!(vm.current_text, expected, "{quality:?}");
                assert_eq!(vm.trend_text, trend, "no hay historia canónica");
                // Un número viejo no se enseña sin decirlo.
                assert_eq!(
                    vm.status_text.is_some(),
                    matches!(quality, Quality::Stale(_))
                );
            }
        }
    }

    #[test]
    fn delta_format_matches_the_renderer_including_zero_and_ties() {
        for (value, expected) in [
            (0.256_957_161_625_497_4, "+0.257"),
            (-0.08, "-0.080"),
            (-0.0, "+0.000"),
            (-0.000_1, "-0.000"),
            (0.062_5, "+0.063"),
            (-0.062_5, "-0.063"),
            (f64::NEG_INFINITY, format::PLACEHOLDER),
        ] {
            assert_eq!(delta_text(Some(value)), expected);
        }
        assert_eq!(delta_text(None), format::PLACEHOLDER);
    }

    #[test]
    fn no_player_is_empty_and_revisions_do_not_create_history() {
        let mut snapshot = Snapshot::default();
        let expected = project(&snapshot, Preferences::default());
        assert_eq!(expected.current_text, format::PLACEHOLDER);
        for simulator in ["lmu", "acc", "unknown"] {
            snapshot.origin.source = Source {
                simulator,
                ..Source::default()
            };
            snapshot.epoch += 1;
            snapshot.sequence += 1;
            assert_eq!(project(&snapshot, Preferences::default()), expected);
        }
    }
}

#[cfg(test)]
mod trace_tests {
    #[test]
    fn stale_retains_observed_reference_history_without_adding_fresh_samples() {
        for reference in [Reference::PersonalBest, Reference::Optimal] {
            let mut trace = Trace::default();
            let first = sample(1, 0, Quality::Reliable(0.1));
            let mut board = crate::delta::project(&first, Preferences::default());
            board.reference = reference;
            board.reference_lap_s = Some(90.0);
            trace.push_with_board(&first, WINDOW, &board);
            let mut stale = sample(2, 100, Quality::Stale(0.1));
            stale.state.source_state = SourceState::Stale;
            board.reference_lap_s = None;
            board.delta = Quality::Stale(0.1);
            assert!(!trace.push_with_board(&stale, WINDOW, &board));
            assert_eq!(trace.samples().len(), 1);
            stale.state.source_state = SourceState::Lost;
            assert!(trace.push_with_board(&stale, WINDOW, &board));
            assert!(trace.samples().is_empty());
        }
    }

    #[test]
    fn switching_reference_does_not_join_samples_even_with_equal_reference_times() {
        let mut trace = Trace::default();
        let first = sample(1, 0, Quality::Reliable(-0.1));
        let mut board = crate::delta::project(&first, Preferences::default());
        board.reference_lap_s = Some(90.0);
        trace.push_with_board(&first, WINDOW, &board);
        let next = sample(2, 100, Quality::Reliable(-0.1));
        board.reference = Reference::Optimal;
        board.delta = Quality::Reliable(0.4);
        trace.push_with_board(&next, WINDOW, &board);
        assert_eq!(trace.samples().len(), 1);
        assert_eq!(trace.samples()[0].delta_seconds, Some(0.4));
        assert!(trace.samples()[0].break_before);
        board.delta = Quality::Unavailable;
        assert_eq!(
            trace
                .project_with_board(&next, Preferences::default(), &board)
                .current_text,
            "—"
        );
    }

    #[test]
    fn eight_seconds_retain_the_full_window_at_native_cadence() {
        let mut trace = Trace::default();
        let step = u64::try_from(CADENCE.as_millis()).expect("cadencia acotada");
        for i in 0..=EXTENDED_MAX_SAMPLES as u64 {
            let snapshot = sample(i + 1, i * step, Quality::Reliable(0.2));
            trace.push_with_window(&snapshot, Duration::from_secs(8));
        }
        assert_eq!(trace.samples().len(), EXTENDED_MAX_SAMPLES);
        let first = trace.samples().front().expect("primera muestra");
        let last = trace.samples().back().expect("última muestra");
        assert_eq!(last.at.checked_sub(first.at), Some(Duration::from_secs(8)));
    }

    #[test]
    fn configurable_window_clips_observed_samples_and_stays_bounded() {
        let mut short = Trace::default();
        let mut long = Trace::default();
        let mut snapshot = sample(1, 0, Quality::Reliable(0.2));
        for i in 0..=80_u64 {
            snapshot.sequence = i + 1;
            snapshot.origin.received_at = Duration::from_millis(i * 100);
            short.push_with_window(&snapshot, Duration::from_secs(1));
            long.push_with_window(&snapshot, Duration::from_secs(8));
        }
        assert_eq!(short.samples().len(), 11);
        assert_eq!(long.samples().len(), 81);
        assert!(long.samples().len() <= MAX_SAMPLES);
        assert_eq!(
            short.samples().front().expect("sample").at,
            Duration::from_secs(7)
        );
        snapshot.sequence += 2;
        snapshot.origin.received_at += Duration::from_millis(100);
        long.push_with_window(&snapshot, Duration::from_secs(8));
        assert!(!long.samples().back().expect("sample").break_before);
        snapshot.origin.received_at += Duration::from_millis(501);
        snapshot.sequence += 1;
        long.push_with_window(&snapshot, Duration::from_secs(8));
        assert!(long.samples().back().expect("sample").break_before);
    }

    use super::*;
    use crate::{Player, Quality, State};

    #[test]
    fn trend_at_the_threshold_matches_product_comparisons() {
        let mut trace = Trace::default();
        let mut s = sample(1, 0, Quality::Reliable(1.0));
        for i in 0..20 {
            s = sample(
                i + 1,
                i * 50,
                Quality::Reliable(if i < 10 { 1.0 } else { 0.99 }),
            );
            trace.push(&s);
        }
        assert_eq!(
            trace.project(&s, Preferences::default()).trend,
            Trend::Stable
        );
    }

    #[test]
    fn lap_and_reference_changes_restart_the_trace() {
        let mut trace = Trace::default();
        let mut s = sample(1, 0, Quality::Reliable(0.5));
        s.state.cars.push(crate::Car {
            id: crate::CarId(0),
            laps: Quality::Reliable(2),
            best_lap_s: Quality::Reliable(90.0),
            ..crate::Car::default()
        });
        trace.push(&s);
        s.sequence = 2;
        s.origin.received_at = CADENCE;
        trace.push(&s);
        s.state.cars[0].laps = Quality::Reliable(3);
        assert!(trace.push(&s));
        assert_eq!(trace.samples().len(), 1);
        s.sequence = 3;
        s.origin.received_at += CADENCE;
        trace.push(&s);
        s.state.cars[0].best_lap_s = Quality::Reliable(89.0);
        assert!(trace.push(&s));
        assert_eq!(trace.samples().len(), 1);
        s.state.source_state = SourceState::Stale;
        s.state.cars[0].laps = Quality::Stale(3);
        s.state.cars[0].best_lap_s = Quality::Stale(89.0);
        assert!(!trace.push(&s));
        assert_eq!(trace.samples().len(), 1);
    }

    #[test]
    fn trend_compares_two_contiguous_windows_and_never_crosses_a_cut() {
        for (slope, trend) in [
            (-0.01, Trend::Gaining),
            (0.01, Trend::Losing),
            (0.0, Trend::Stable),
        ] {
            let mut trace = Trace::default();
            let mut s = sample(1, 0, Quality::Reliable(0.0));
            for i in 0_u32..20 {
                s = sample(
                    u64::from(i) + 1,
                    u64::from(i) * 50,
                    Quality::Reliable(f64::from(i) * slope),
                );
                trace.push(&s);
            }
            assert_eq!(trace.project(&s, Preferences::default()).trend, trend);
            s = sample(22, 1451, Quality::Reliable(0.0));
            trace.push(&s);
            assert_eq!(
                trace.project(&s, Preferences::default()).trend,
                Trend::Unknown
            );
            s = sample(23, 1501, Quality::Unavailable);
            trace.push(&s);
            assert_eq!(
                trace.project(&s, Preferences::default()).current_text,
                format::PLACEHOLDER
            );
        }
    }
    fn sample(i: u64, ms: u64, value: Quality<f64>) -> Snapshot {
        let player = Player {
            delta_best_s: value,
            ..Player::default()
        };
        let mut snapshot = Snapshot {
            sequence: i,
            state: State {
                source_state: SourceState::Live,
                player: Some(player),
                ..State::default()
            },
            ..Snapshot::default()
        };
        snapshot.origin.received_at = Duration::from_millis(ms);
        snapshot
    }
    /// La misma foto, `i` metros después de meta en una vuelta de un kilómetro.
    fn on_track(mut s: Snapshot, i: u64) -> Snapshot {
        s.state.session.track_length_m = Quality::Reliable(1000.0);
        s.state.cars.push(crate::Car {
            id: crate::CarId(0),
            laps: Quality::Reliable(2),
            lap_distance_m: Quality::Reliable(f64::from(u32::try_from(i).expect("metros"))),
            ..crate::Car::default()
        });
        s
    }
    /// Diez segundos a 60 Hz por la cadencia de cada nivel: sin huecos, sin cortes.
    #[test]
    fn photos_skipped_by_the_performance_level_are_not_cuts() {
        use crate::performance::Cadence;
        for hz in [0, 60, 40, 30, 20] {
            let (mut trace, mut cadence) = (Trace::default(), Cadence::default());
            let mut lap = LapHistory::default();
            let start = std::time::Instant::now();
            for i in 1..=600_u64 {
                let s = sample(i, i * 50 / 3, Quality::Reliable(0.5));
                if cadence.due(hz, (0, SourceState::Live), start + s.origin.received_at) {
                    trace.push(&s);
                    lap.push(&on_track(s, i));
                }
            }
            assert!(trace.samples().len() > 20);
            let cuts = trace.samples().iter().skip(1).filter(|s| s.break_before);
            assert_eq!(cuts.count(), 0, "{hz} Hz");
            assert!(lap.points.len() > 100);
            assert!(lap.points[1..].iter().all(|p| !p.cut), "vuelta a {hz} Hz");
        }
    }
    #[test]
    fn bounded_window_and_cadence_ignore_duplicates() {
        let mut trace = Trace::default();
        for i in 0..200 {
            let s = sample(
                i + 1,
                i * u64::try_from(CADENCE.as_millis()).expect("cadencia"),
                Quality::Reliable(0.5),
            );
            assert!(trace.push(&s));
            assert!(!trace.push(&s));
        }
        assert_eq!(trace.samples().len(), 81);
        let last = trace.samples().back().expect("last").at;
        assert!(
            trace
                .samples()
                .iter()
                .all(|p| last.saturating_sub(p.at) <= WINDOW)
        );
        let s = sample(
            201,
            u64::try_from(last.as_millis()).expect("instante") + 1,
            Quality::Reliable(0.6),
        );
        assert!(!trace.push(&s));
        assert!(!trace.push(&sample(199, 0, Quality::Reliable(0.2))));
    }
    #[test]
    fn epoch_session_and_car_reset_before_sampling() {
        let mut trace = Trace::default();
        let mut s = sample(1, 0, Quality::Reliable(0.5));
        trace.push(&s);
        for change in 0..3 {
            s.sequence += 1;
            s.origin.received_at += CADENCE;
            trace.push(&s);
            match change {
                0 => s.epoch += 1,
                1 => s.state.session.id.0 += 1,
                _ => s.state.player.as_mut().expect("player").car.0 += 1,
            }
            assert!(trace.push(&s));
            assert_eq!(trace.samples().len(), 1);
            assert!(trace.samples()[0].break_before);
        }
        s.state.player = None;
        assert!(trace.push(&s));
        assert!(trace.samples().is_empty());
    }
    #[test]
    fn absence_stale_and_gaps_never_join_or_become_zero() {
        let mut trace = Trace::default();
        let step = u64::try_from(CADENCE.as_millis()).expect("cadencia");
        for (i, q) in [
            Quality::Reliable(0.0),
            Quality::Unavailable,
            Quality::Reliable(0.5),
            Quality::Reliable(f64::NAN),
            Quality::Stale(0.5),
            Quality::Estimated(0.5),
        ]
        .into_iter()
        .enumerate()
        {
            trace.push(&sample(i as u64 + 1, i as u64 * step, q));
        }
        assert_eq!(trace.samples()[0].delta_seconds, Some(0.0));
        for i in [1, 3, 4] {
            assert_eq!(trace.samples()[i].delta_seconds, None);
        }
        assert!(trace.samples()[2].break_before);
        assert!(trace.samples()[5].break_before);
        // Que falte un número no es un corte: la cadencia del programa salta fotos.
        trace.push(&sample(9, 6 * step, Quality::Reliable(0.5)));
        assert!(!trace.samples().back().expect("gap").break_before);
        trace.push(&sample(10, 6 * step + 501, Quality::Reliable(0.5)));
        assert!(trace.samples().back().expect("time gap").break_before);
        let mut stale = sample(11, 6 * step + 502, Quality::Reliable(0.5));
        stale.state.source_state = SourceState::Stale;
        let len = trace.samples().len();
        assert!(!trace.push(&stale));
        assert_eq!(trace.samples().len(), len);
        trace.push(&sample(12, 6 * step + 551, Quality::Reliable(0.5)));
        assert!(trace.samples().back().expect("resume").break_before);
        stale.state.source_state = SourceState::Lost;
        assert!(trace.push(&stale));
        assert!(trace.samples().is_empty());
    }
    #[test]
    fn absence_between_cadenced_samples_and_clock_rollback_cut() {
        let mut trace = Trace::default();
        trace.push(&sample(1, 1000, Quality::Reliable(0.5)));
        assert!(!trace.push(&sample(2, 1001, Quality::Unavailable)));
        trace.push(&sample(3, 1100, Quality::Reliable(0.5)));
        assert!(trace.samples().back().expect("cut").break_before);
        trace.push(&sample(4, 0, Quality::Reliable(0.5)));
        assert_eq!(trace.samples().len(), 1);
        assert!(trace.samples()[0].break_before);
    }
}
