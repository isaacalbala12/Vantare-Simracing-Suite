//! Fuel y stint en el sistema de diseño Vantare (#1497), según el catálogo r10b.
//!
//! El ViewModel es puro (`vantare_domain::fuel_strategy`); aquí se eligen las
//! líneas de cada tamaño (compacto, estándar, ampliado) y estado, se miden y se
//! pintan con el kit Vantare. Las barras se deslizan al cambiar de valor y el
//! borde late con combustible bajo.

use crate::app::Wake;
use crate::efficiency::preview::PaintWindow as Window;
use crate::efficiency::text;
use crate::look::Accent;
use crate::vantare::paint::{Face, Kit, round_rect};
use crate::vantare::style::{Color, Style, Variant};
use crate::vantare::waiting;
use gpui::{App, BorderStyle, Corners, Edges, PathBuilder, point, px, quad};
use std::sync::{Arc, OnceLock};
use std::time::{Duration, Instant};
use vantare_domain::format::{Language, PLACEHOLDER};
use vantare_domain::fuel_strategy::{Banner, Board, Plan, Resource, Tank};
use vantare_domain::{SourceState, TyreCompound};

// ---------------------------------------------------------------------------
// Opciones
// ---------------------------------------------------------------------------

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub(crate) enum Size {
    Compact,
    #[default]
    Standard,
    Expanded,
}

impl Size {
    pub(crate) fn from_name(name: &str) -> Self {
        match name {
            "compact" => Self::Compact,
            "expanded" => Self::Expanded,
            _ => Self::Standard,
        }
    }
}

#[derive(Clone, Debug, PartialEq)]
pub(crate) struct Options {
    pub look: crate::look::Tone,
    pub accent: Accent,
    pub size: Size,
    /// Marca Vantare en la cabecera (`brandVisible`, decidido por la licencia).
    pub brand: bool,
}

impl Options {
    pub(crate) fn from_settings(settings: &super::Settings) -> Self {
        Self {
            look: settings.style,
            accent: settings.accent,
            size: Size::from_name(&settings.size),
            brand: settings.brand_visible == Some(true),
        }
    }

    fn variant<'a>(&self, style: &'a Style) -> &'a Variant {
        match self.look {
            crate::look::Tone::Neo => &style.styles.neo,
            crate::look::Tone::Neutro => &style.styles.neutro,
        }
    }

    fn accent(&self, style: &Style) -> Color {
        match self.accent {
            Accent::Red => style.accents.red,
            Accent::Amber => style.accents.amber,
            Accent::Green => style.accents.green,
            Accent::White => style.accents.white,
        }
    }

    fn width(&self, style: &Style) -> f32 {
        match self.size {
            Size::Compact => style.fuel.width_compact,
            Size::Standard => style.fuel.width_standard,
            Size::Expanded => style.fuel.width_expanded,
        }
    }
}

// ---------------------------------------------------------------------------
// Líneas (puro)
// ---------------------------------------------------------------------------

/// Color de un valor.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Tone {
    Plain,
    Hi,
    Red,
    Amber,
    Green,
    Accent,
}

/// Relleno de una barra.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Fill {
    Accent,
    Fuel,
    Refuel,
    Red,
}

/// Barras animadas: cada una se desliza desde su valor anterior.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Bar {
    Compact,
    Energy,
    Fuel,
    Refuel,
    Now,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Band {
    Low,
    Pits,
    Fcy,
    Yellow(u8),
    Final(u32, u32),
}

#[derive(Clone, Debug, PartialEq)]
enum Line {
    Banner(Band),
    Header {
        left: String,
        right: String,
    },
    /// Compacto: vueltas grandes, parada a la derecha y barra del depósito.
    Big {
        left: String,
        left_label: String,
        right: String,
        right_label: String,
        tone: Tone,
        fraction: Option<f32>,
        fill: Fill,
    },
    Gauge {
        bar: Bar,
        title: String,
        pill: Option<String>,
        value: String,
        suffix: String,
        small: bool,
        fraction: Option<f32>,
        fill: Fill,
    },
    Row {
        key: String,
        value: String,
        tone: Tone,
        me: bool,
    },
    Tiles(Vec<(String, String, Tone)>),
    Sub {
        left: String,
        right: String,
    },
    Spark,
    Window {
        open: f32,
        close: f32,
        now: f32,
    },
    WindowLabels(String, String, String),
    Footer {
        left: String,
        right: Option<String>,
        pill: Option<String>,
        pulse: bool,
    },
}

/// Textos en el idioma del widget.
struct Words {
    es: bool,
}

impl Words {
    fn pick(&self, es: &'static str, en: &'static str) -> &'static str {
        if self.es { es } else { en }
    }

    fn laps(&self, laps: Option<f64>) -> String {
        laps.map_or_else(
            || PLACEHOLDER.into(),
            |l| format!("{l:.1} {}", self.pick("v", "laps")),
        )
    }

    fn lap(&self, lap: u32) -> String {
        format!("{} {lap}", self.pick("v", "lap"))
    }
}

fn litres(value: Option<f64>, decimals: usize) -> String {
    value.map_or_else(|| PLACEHOLDER.into(), |v| format!("{v:.decimals$} L"))
}

fn percent(value: Option<f64>, decimals: usize) -> String {
    value.map_or_else(
        || PLACEHOLDER.into(),
        |v| format!("{:.decimals$} %", v * 100.0),
    )
}

/// Cantidad del recurso en su unidad (litros o % de energía).
fn amount(resource: Resource, value: Option<f64>, decimals: usize) -> String {
    match resource {
        Resource::Fuel => litres(value, decimals),
        Resource::Energy => percent(value, decimals),
    }
}

fn clock(seconds: f64) -> String {
    let total = seconds.max(0.0).round() as u64;
    let (h, m, s) = (total / 3600, total / 60 % 60, total % 60);
    if h > 0 {
        format!("{h}:{m:02}:{s:02}")
    } else {
        format!("{m}:{s:02}")
    }
}

fn fraction(level: Option<f64>, capacity: Option<f64>) -> Option<f32> {
    let (level, capacity) = (level?, capacity?);
    (capacity > 0.0).then(|| (level / capacity).clamp(0.0, 1.0) as f32)
}

fn limiting(board: &Board) -> Tank {
    match board.limit {
        Resource::Fuel => board.fuel,
        Resource::Energy => board.energy.unwrap_or_default(),
    }
}

/// Vuelta de parada teniendo en cuenta el retraso por FCY.
fn stop_lap(board: &Board, lap: u32) -> u32 {
    board.fcy.map_or(lap, |fcy| {
        u32::try_from(i64::from(lap) + fcy.shift).unwrap_or(lap)
    })
}

fn band(board: &Board) -> Option<Band> {
    let in_pits = board.banner == Some(Banner::InPits);
    if in_pits {
        return Some(Band::Pits);
    }
    if board.plan == Plan::Now {
        return Some(Band::Low);
    }
    match board.banner {
        Some(Banner::FullCourseYellow) => Some(Band::Fcy),
        _ if board.final_lap => board
            .lap
            .zip(board.laps_total)
            .map(|(lap, total)| Band::Final(lap, total)),
        Some(Banner::LocalYellow(sector)) => Some(Band::Yellow(sector)),
        _ => None,
    }
}

fn lines(board: Option<&Board>, options: &Options, es: bool) -> Vec<Line> {
    let w = Words { es };
    let mut out = Vec::new();
    let Some(board) = board.filter(|b| !waiting(Some((b.source_state, b.player_present)))) else {
        out.push(header(None, options, &w));
        waiting_lines(board, options, &w, &mut out);
        return out;
    };
    if let Some(band) = band(board) {
        out.push(Line::Banner(band));
    }
    out.push(header(Some(board), options, &w));
    match options.size {
        Size::Compact => out.push(compact(board, &w)),
        Size::Standard => standard(board, &w, &mut out),
        Size::Expanded => expanded(board, &w, &mut out),
    }
    out
}

fn header(board: Option<&Board>, options: &Options, w: &Words) -> Line {
    let stint = board.and_then(|b| b.stint.number);
    let left = match (options.size, stint) {
        (Size::Expanded, Some(stint)) => {
            format!("{} · STINT {stint}", w.pick("FUEL Y STINT", "FUEL & STINT"))
        }
        (Size::Expanded, None) => w.pick("FUEL Y STINT", "FUEL & STINT").into(),
        _ => "FUEL".into(),
    };
    Line::Header {
        left,
        right: board.map_or_else(String::new, |b| b.class.to_uppercase()),
    }
}

fn waiting_lines(board: Option<&Board>, options: &Options, w: &Words, out: &mut Vec<Line>) {
    let spectator = board.is_some_and(|b| {
        !b.player_present && !matches!(b.source_state, SourceState::Waiting | SourceState::Lost)
    });
    if options.size == Size::Compact {
        out.push(Line::Big {
            left: PLACEHOLDER.into(),
            left_label: w.pick("vueltas", "laps").into(),
            right: PLACEHOLDER.into(),
            right_label: w.pick("parar en", "pit on").into(),
            tone: Tone::Plain,
            fraction: None,
            fill: Fill::Accent,
        });
    } else {
        for (key, me) in [
            (w.pick("En depósito", "In tank"), false),
            (w.pick("Por vuelta", "Per lap"), false),
            (w.pick("Restan", "Laps left"), false),
            (w.pick("Parar en", "Pit on"), false),
        ] {
            out.push(Line::Row {
                key: key.into(),
                value: PLACEHOLDER.into(),
                tone: Tone::Plain,
                me,
            });
        }
    }
    out.push(Line::Footer {
        left: if spectator {
            w.pick(
                "Sin coche propio · espectador",
                "No car of your own · spectator",
            )
        } else {
            crate::vantare::waiting_text(if w.es { Language::Es } else { Language::En }, false)
        }
        .into(),
        right: None,
        pill: None,
        pulse: true,
    });
}

/// Parada (o llegada) como texto, su color y la etiqueta de la fila.
fn plan_text(board: &Board, w: &Words) -> (&'static str, String, Tone) {
    match board.plan {
        Plan::Stop(lap) => (
            w.pick("Parar en", "Pit on"),
            w.lap(stop_lap(board, lap)),
            Tone::Plain,
        ),
        Plan::Now => (
            w.pick("Parar en", "Pit on"),
            w.pick("esta vuelta", "this lap").into(),
            Tone::Red,
        ),
        Plan::Finish(spare) => (
            w.pick("Llegada", "Finish"),
            format!(
                "{} {}",
                w.pick("sobran", "spare"),
                amount(board.limit, Some(spare.max(0.0)), 1)
            ),
            Tone::Green,
        ),
        Plan::Unknown => (
            w.pick("Parar en", "Pit on"),
            PLACEHOLDER.into(),
            Tone::Plain,
        ),
    }
}

fn compact(board: &Board, w: &Words) -> Line {
    if let Some(service) = board.service {
        return Line::Big {
            left: service
                .added_l
                .map_or_else(|| PLACEHOLDER.into(), |l| format!("{l:.1}")),
            left_label: service.target_l.map_or_else(
                || w.pick("L cargados", "L added").into(),
                |t| format!("/ {t:.1} L"),
            ),
            right: service
                .remaining_s
                .map_or_else(|| PLACEHOLDER.into(), |s| format!("{s:.1} s")),
            right_label: w.pick("faltan", "left").into(),
            tone: Tone::Plain,
            fraction: refuel_fraction(&service),
            fill: Fill::Refuel,
        };
    }
    let tank = limiting(board);
    let low = board.plan == Plan::Now;
    let (right, right_label, tone) = match board.plan {
        Plan::Stop(lap) => (
            w.lap(stop_lap(board, lap)),
            w.pick("parar en", "pit on"),
            Tone::Accent,
        ),
        Plan::Now => (
            w.pick("ahora", "now").into(),
            w.pick("entra esta vuelta", "pit this lap"),
            Tone::Red,
        ),
        Plan::Finish(spare) => (
            format!("+{}", amount(board.limit, Some(spare.max(0.0)), 1)),
            w.pick("llegas", "you finish"),
            Tone::Green,
        ),
        Plan::Unknown => (
            PLACEHOLDER.into(),
            w.pick("parar en", "pit on"),
            Tone::Accent,
        ),
    };
    Line::Big {
        left: board
            .laps_left
            .map_or_else(|| PLACEHOLDER.into(), |l| format!("{l:.1}")),
        left_label: w.pick("vueltas", "laps").into(),
        right,
        right_label: right_label.into(),
        tone,
        fraction: fraction(tank.level, tank.capacity),
        fill: if low { Fill::Red } else { Fill::Accent },
    }
}

fn standard(board: &Board, w: &Words, out: &mut Vec<Line>) {
    if let Some(service) = board.service {
        out.push(refuel_gauge(&service, w));
        let tyres = match (service.tyres, service.compound) {
            (Some(0), _) => w.pick("sin cambio", "no change").into(),
            (Some(n), Some(c)) => format!("{n} {} · {}", w.pick("nuevos", "new"), compound(c)),
            (Some(n), None) => format!("{n} {}", w.pick("nuevos", "new")),
            (None, _) => PLACEHOLDER.into(),
        };
        let exit = match (service.exit_l, service.exit_laps) {
            (Some(l), Some(laps)) => format!("{l:.1} L · {}", w.laps(Some(laps))),
            (Some(l), None) => format!("{l:.1} L"),
            _ => PLACEHOLDER.into(),
        };
        for (key, value, tone, me) in [
            (
                w.pick("Faltan", "Remaining"),
                service
                    .remaining_s
                    .map_or_else(|| PLACEHOLDER.into(), |s| format!("{s:.1} s")),
                Tone::Hi,
                false,
            ),
            (w.pick("Neumáticos", "Tyres"), tyres, Tone::Plain, false),
            (w.pick("Sales con", "Leave with"), exit, Tone::Plain, true),
        ] {
            out.push(Line::Row {
                key: key.into(),
                value,
                tone,
                me,
            });
        }
        return;
    }
    let tank = limiting(board);
    let low = board.plan == Plan::Now;
    let fcy = board.fcy;
    let (level_key, level, per_lap) = match board.limit {
        Resource::Fuel => (
            w.pick("En depósito", "In tank"),
            litres(tank.level, 1),
            litres(fcy.map(|f| f.per_lap_l).or(tank.per_lap), 2),
        ),
        Resource::Energy => (
            w.pick("Energía virtual", "Virtual energy"),
            percent(tank.level, 1),
            percent(tank.per_lap, 2),
        ),
    };
    let laps_tone = match board.plan {
        Plan::Now => Tone::Red,
        Plan::Finish(_) => Tone::Green,
        _ if fcy.is_some() => Tone::Amber,
        _ => Tone::Plain,
    };
    let (plan_key, plan_value, plan_tone) = plan_text(board, w);
    for (key, value, tone, me) in [
        (
            level_key,
            level,
            if low { Tone::Red } else { Tone::Hi },
            false,
        ),
        (
            w.pick("Por vuelta", "Per lap"),
            per_lap,
            if fcy.is_some() {
                Tone::Amber
            } else {
                Tone::Plain
            },
            false,
        ),
        (
            w.pick("Restan", "Laps left"),
            w.laps(fcy.map(|f| f.laps).or(board.laps_left)),
            laps_tone,
            false,
        ),
        (plan_key, plan_value, plan_tone, true),
    ] {
        out.push(Line::Row {
            key: key.into(),
            value,
            tone,
            me,
        });
    }
    secondary_footer(board, w, out);
    fcy_footer(board, w, out);
}

fn compound(compound: TyreCompound) -> &'static str {
    match compound {
        TyreCompound::Soft => "S",
        TyreCompound::Medium => "M",
        TyreCompound::Hard => "H",
        TyreCompound::Wet => "W",
    }
}

fn refuel_gauge(service: &vantare_domain::fuel_strategy::Service, w: &Words) -> Line {
    Line::Gauge {
        bar: Bar::Refuel,
        title: w.pick("REPOSTANDO", "REFUELLING").into(),
        pill: None,
        value: service
            .added_l
            .map_or_else(|| PLACEHOLDER.into(), |l| format!("{l:.1}")),
        suffix: service
            .target_l
            .map_or_else(|| " L".into(), |t| format!(" / {t:.1} L")),
        small: false,
        fraction: refuel_fraction(service),
        fill: Fill::Refuel,
    }
}

/// Barra de repostaje: solo con objetivo.
fn refuel_fraction(service: &vantare_domain::fuel_strategy::Service) -> Option<f32> {
    let (added, target) = (service.added_l?, service.target_l?);
    Some((added / target).clamp(0.0, 1.0) as f32)
}

/// Con energía virtual: el otro recurso abajo y cuál limita.
fn secondary_footer(board: &Board, w: &Words, out: &mut Vec<Line>) {
    let Some(energy) = board.energy else { return };
    let (left, pill) = match board.limit {
        Resource::Energy => (
            format!(
                "{} {} · {}",
                w.pick("Combustible", "Fuel"),
                litres(board.fuel.level, 1),
                w.laps(board.fuel.laps)
            ),
            w.pick("Limita: energía", "Limit: energy"),
        ),
        Resource::Fuel => (
            format!(
                "{} {} · {}",
                w.pick("Energía", "Energy"),
                percent(energy.level, 1),
                w.laps(energy.laps)
            ),
            w.pick("Limita: combustible", "Limit: fuel"),
        ),
    };
    out.push(Line::Footer {
        left,
        right: None,
        pill: Some(pill.into()),
        pulse: false,
    });
}

fn fcy_footer(board: &Board, w: &Words, out: &mut Vec<Line>) {
    let Some(fcy) = board.fcy else { return };
    out.push(Line::Footer {
        left: format!(
            "{} −{:.0} %",
            w.pick("Ahorro FCY", "FCY saving"),
            fcy.saving * 100.0
        ),
        right: Some(format!(
            "{} {:+} {}",
            w.pick("parada", "stop"),
            fcy.shift,
            w.pick("v", "laps")
        )),
        pill: None,
        pulse: false,
    });
}

fn expanded(board: &Board, w: &Words, out: &mut Vec<Line>) {
    if let Some(service) = board.service {
        out.push(refuel_gauge(&service, w));
    }
    let limit_pill = || Some(w.pick("LIMITA", "LIMIT").into());
    if let Some(energy) = board.energy {
        let limits = board.limit == Resource::Energy;
        out.push(Line::Gauge {
            bar: Bar::Energy,
            title: w.pick("ENERGÍA VIRTUAL", "VIRTUAL ENERGY").into(),
            pill: if limits { limit_pill() } else { None },
            value: percent(energy.level, 1),
            suffix: String::new(),
            small: !limits,
            fraction: energy.level.map(|l| l.clamp(0.0, 1.0) as f32),
            fill: if limits { Fill::Accent } else { Fill::Fuel },
        });
    }
    let fuel_limits = board.limit == Resource::Fuel;
    out.push(Line::Gauge {
        bar: Bar::Fuel,
        title: w.pick("COMBUSTIBLE", "FUEL").into(),
        pill: if fuel_limits && board.energy.is_some() {
            limit_pill()
        } else {
            None
        },
        value: litres(board.fuel.level, 1),
        suffix: board
            .fuel
            .capacity
            .map_or_else(String::new, |c| format!(" / {c:.0}")),
        small: !fuel_limits,
        fraction: fraction(board.fuel.level, board.fuel.capacity),
        fill: match (fuel_limits, board.plan) {
            (true, Plan::Now) => Fill::Red,
            (true, _) => Fill::Accent,
            (false, _) => Fill::Fuel,
        },
    });
    out.push(tiles(board, w));
    if board.positive_history().count() >= 2 {
        let average = board.fuel.per_lap.map(|l| format!("{l:.2} L"));
        let energy = board
            .energy
            .and_then(|e| e.per_lap)
            .map(|e| percent(Some(e), 2));
        let right = [average, energy].into_iter().flatten().collect::<Vec<_>>();
        out.push(Line::Sub {
            left: w
                .pick("CONSUMO · ÚLTIMAS 10 VUELTAS", "CONSUMPTION · LAST 10 LAPS")
                .into(),
            right: if right.is_empty() {
                String::new()
            } else {
                format!(
                    "{} {}",
                    w.pick("MEDIA 3 VUELTAS", "LAST 3 AVG"),
                    right.join(" · ")
                )
            },
        });
        out.push(Line::Spark);
    }
    window_lines(board, w, out);
    stint_footer(board, w, out);
    // Los medidores ya dicen qué recurso limita: sin pie secundario.
    fcy_footer(board, w, out);
}

fn tiles(board: &Board, w: &Words) -> Line {
    let tank = limiting(board);
    let fcy = board.fcy.filter(|_| board.limit == Resource::Fuel);
    let per_lap = match board.limit {
        Resource::Fuel => litres(fcy.map(|f| f.per_lap_l).or(tank.per_lap), 2),
        Resource::Energy => percent(tank.per_lap, 2),
    };
    let (stop, stop_tone) = match board.plan {
        Plan::Stop(lap) => (w.lap(stop_lap(board, lap)), Tone::Accent),
        Plan::Now => (w.pick("ahora", "now").into(), Tone::Red),
        Plan::Finish(_) => (w.pick("meta", "finish").into(), Tone::Green),
        Plan::Unknown => (PLACEHOLDER.into(), Tone::Accent),
    };
    let add = match (board.finish, board.plan) {
        (Some(finish), _) => format!("+{:.1} L", finish.add_l),
        (None, Plan::Finish(_)) => "0 L".into(),
        _ => PLACEHOLDER.into(),
    };
    Line::Tiles(vec![
        (
            w.pick("POR VUELTA", "PER LAP").into(),
            per_lap,
            if fcy.is_some() { Tone::Amber } else { Tone::Hi },
        ),
        (
            w.pick("RESTAN", "LAPS LEFT").into(),
            w.laps(fcy.map(|f| f.laps).or(board.laps_left)),
            match board.plan {
                Plan::Now => Tone::Red,
                _ if fcy.is_some() => Tone::Amber,
                _ => Tone::Hi,
            },
        ),
        (w.pick("PARAR EN", "PIT ON").into(), stop, stop_tone),
        (w.pick("AÑADIR", "ADD").into(), add, Tone::Hi),
    ])
}

fn window_lines(board: &Board, w: &Words, out: &mut Vec<Line>) {
    let (Some(window), Some(lap)) = (board.window, board.lap) else {
        return;
    };
    let close = stop_lap(board, window.close);
    let total = window.total.max(close).max(1) as f32;
    out.push(Line::Sub {
        left: w.pick("VENTANA DE PARADA", "PIT WINDOW").into(),
        right: format!("{} – {}", w.lap(window.open), w.lap(close)).to_uppercase(),
    });
    out.push(Line::Window {
        open: (window.open.saturating_sub(1)) as f32 / total,
        close: close as f32 / total,
        now: lap as f32 / total,
    });
    out.push(Line::WindowLabels(
        w.lap(1),
        format!("{} {}", w.pick("actual", "now"), w.lap(lap)),
        w.lap(window.total.max(close)),
    ));
}

fn stint_footer(board: &Board, w: &Words, out: &mut Vec<Line>) {
    let mut left = Vec::new();
    // Sin número de paradas (ACC) el pie sigue diciendo de qué es el dato.
    left.push(
        board
            .stint
            .number
            .map_or_else(|| "Stint".to_owned(), |number| format!("Stint {number}")),
    );
    if let Some(laps) = board.stint.laps {
        left.push(format!("{laps} {}", w.pick("v", "laps")));
    }
    if let Some(seconds) = board.stint.elapsed_s {
        left.push(clock(seconds));
    }
    let right = match (board.finish, board.plan) {
        (Some(finish), _) => Some(format!(
            "{}: {}{}",
            w.pick("Para terminar", "To finish"),
            match (finish.stops, w.es) {
                (1, true) => "1 parada más".to_owned(),
                (1, false) => "1 more stop".to_owned(),
                (n, true) => format!("{n} paradas más"),
                (n, false) => format!("{n} more stops"),
            },
            // Con gasolina de sobra se para por la energía: «+0.0 L» confunde.
            if finish.add_l < 0.05 {
                String::new()
            } else {
                format!(" · +{:.1} L", finish.add_l)
            }
        )),
        (None, Plan::Finish(_)) => Some(w.pick("Llegas a meta", "You reach the finish").into()),
        _ => None,
    };
    if left.len() == 1 && board.stint.number.is_none() && right.is_none() {
        return;
    }
    out.push(Line::Footer {
        left: left.join(" · "),
        right,
        pill: None,
        pulse: false,
    });
}

// ---------------------------------------------------------------------------
// Medidas
// ---------------------------------------------------------------------------

fn session_lines(
    board: &Board,
    session: crate::session::Session,
    es: bool,
    content: &mut Vec<Line>,
) {
    let w = Words { es };
    content.truncate(1);
    let qualifying = session == crate::session::Session::Qualifying;
    let tank = limiting(board);
    let (level_key, level, average) = match board.limit {
        Resource::Fuel => (
            w.pick("En depósito", "In tank"),
            litres(tank.level, 1),
            litres(tank.per_lap, 2),
        ),
        Resource::Energy => (
            w.pick("Energía virtual", "Virtual energy"),
            percent(tank.level, 1),
            percent(tank.per_lap, 2),
        ),
    };
    let (plan_key, plan_value, plan_tone) = plan_text(board, &w);
    let rows = [
        (level_key, level, Tone::Hi),
        (
            w.pick("Media últimas 3 v", "Last 3 laps avg"),
            average,
            Tone::Plain,
        ),
        (
            w.pick("Restan", "Laps left"),
            w.laps(board.laps_left),
            Tone::Plain,
        ),
        (plan_key, plan_value, plan_tone),
    ];
    for (i, (key, value, tone)) in rows.into_iter().enumerate() {
        if i == 2 && !qualifying {
            // La historia publicada mide litros, no energía virtual. No
            // presentar el consumo de combustible como porcentaje de energía.
            let last = (board.limit == Resource::Fuel)
                .then(|| board.history.last().and_then(|entry| entry.consumed))
                .flatten();
            content.push(Line::Row {
                key: w.pick("Última vuelta", "Last lap").into(),
                value: amount(board.limit, last, 2),
                tone: if last.zip(tank.per_lap).is_some_and(|(a, b)| a < b) {
                    Tone::Green
                } else {
                    Tone::Plain
                },
                me: false,
            });
        }
        content.push(Line::Row {
            key: key.into(),
            value,
            tone,
            me: i == 3,
        });
    }
    content.push(Line::Footer {
        left: if qualifying {
            w.pick("Carga mínima para el plan: —", "Minimum fuel for plan: —")
                .into()
        } else {
            format!(
                "{}: {}",
                w.pick("Tanda", "Run"),
                board
                    .stint
                    .laps
                    .map_or_else(|| "—".into(), |n| format!("{n} {}", w.pick("v", "laps")))
            )
        },
        right: None,
        pill: None,
        pulse: false,
    });
}

fn height(line: &Line, style: &Style, variant: &Variant) -> f32 {
    let g = &style.geometry;
    let f = &style.fuel;
    match line {
        Line::Banner(_) => g.banner_height + g.banner_gap - variant.padding_y,
        Line::Header { .. } => variant.header_height + variant.header_gap,
        Line::Big { .. } => f.big_height,
        Line::Gauge { .. } => f.gauge_height,
        Line::Row { .. } => g.row_height,
        Line::Tiles(_) => f.tile_height + 2.0 * f.tile_margin,
        Line::Sub { .. } => f.sub_height,
        Line::Spark => f.spark_height,
        Line::Window { .. } => f.window_height,
        Line::WindowLabels(..) => f.window_labels,
        Line::Footer { .. } => g.footer_gap + 1.0 + g.footer_gap + g.footer_height,
    }
}

#[derive(Clone, Debug, PartialEq)]
struct Plan2 {
    width: f32,
    height: f32,
    /// Alto del panel: lo que ocupa el contenido; la ventana conserva `height`.
    content: f32,
    /// Tipo y y de cada línea (sin textos: no dependen del idioma).
    tops: Vec<f32>,
}

fn layout_lines(lines: &[Line], options: &Options, style: &Style) -> Plan2 {
    let variant = options.variant(style);
    let mut y = variant.padding_y;
    let mut tops = Vec::new();
    for line in lines {
        if matches!(line, Line::Banner(_)) {
            // La franja ocupa el borde superior del panel.
            tops.push(0.0);
            y = style.geometry.banner_height + style.geometry.banner_gap;
            continue;
        }
        tops.push(y);
        y += height(line, style, variant);
    }
    let content = y + variant.padding_y;
    Plan2 {
        width: options.width(style),
        content,
        height: match options.size {
            // Incluye el pie de espera y ambos márgenes: 137 px en Neo.
            Size::Compact => {
                2.0 * variant.padding_y
                    + variant.header_height
                    + variant.header_gap
                    + style.fuel.big_height
                    + 2.0 * style.geometry.footer_gap
                    + 1.0
                    + style.geometry.footer_height
            }
            Size::Standard => 204.0,
            Size::Expanded => 440.0,
        },
        tops,
    }
}

// ---------------------------------------------------------------------------
// Estado
// ---------------------------------------------------------------------------

/// Deslizamiento de una barra entre dos fracciones.
#[derive(Clone, Copy, Debug)]
struct Ease {
    bar: Bar,
    from: f32,
    to: f32,
    start: Instant,
}

impl Ease {
    fn value(&self, now: Instant, duration: Duration) -> f32 {
        let t = if duration.is_zero() {
            1.0
        } else {
            (now.saturating_duration_since(self.start).as_secs_f32() / duration.as_secs_f32())
                .clamp(0.0, 1.0)
        };
        // Salida suave (cúbica).
        let k = 1.0 - (1.0 - t).powi(3);
        self.from + (self.to - self.from) * k
    }

    fn moving(&self, now: Instant, duration: Duration) -> bool {
        self.from != self.to && now.saturating_duration_since(self.start) < duration
    }
}

fn targets(lines: &[Line]) -> impl Iterator<Item = (Bar, f32)> + '_ {
    lines.iter().filter_map(|line| match line {
        Line::Big { fraction, .. } => Some((Bar::Compact, (*fraction)?)),
        Line::Gauge { bar, fraction, .. } => Some((*bar, (*fraction)?)),
        Line::Window { now, .. } => Some((Bar::Now, *now)),
        _ => None,
    })
}
#[derive(Clone)]
pub(crate) struct Movement {
    bars: Vec<Ease>,
    #[cfg(feature = "parity-capture")]
    capture_time: Option<Instant>,
    pub(super) started: Instant,
}
impl Movement {
    pub(crate) fn new(started: Instant) -> Self {
        Self {
            bars: Vec::new(),
            #[cfg(feature = "parity-capture")]
            capture_time: None,
            started,
        }
    }
    #[cfg(feature = "parity-capture")]
    pub(crate) fn freeze_for_capture(&mut self) {
        self.settle();
        self.capture_time = Some(self.started);
    }
    pub(crate) fn settle(&mut self) {
        for ease in &mut self.bars {
            ease.from = ease.to;
        }
    }
}
#[cfg(test)]
impl Movement {
    pub(super) fn state_signature(&self) -> (Instant, Vec<(u8, f32, f32, Instant)>) {
        (
            self.started,
            self.bars
                .iter()
                .map(|b| (b.bar as u8, b.from, b.to, b.start))
                .collect(),
        )
    }
}
// Normalized spark geometry derives from the one Board history; no second consumption list.
#[derive(Default)]
struct Spark {
    points: Vec<(f32, f32)>,
    average: f32,
}
impl Spark {
    fn new(board: Option<&Board>, options: &Options, style: &Style) -> Self {
        let Some(board) = board else {
            return Self::default();
        };
        let count = board.positive_history().count();
        if count < 2 {
            return Self::default();
        }
        let variant = options.variant(style);
        let w = options.width(style) - 2.0 * variant.padding_x;
        let average = board.positive_history().sum::<f64>() / count as f64;
        let low = board.positive_history().fold(f64::INFINITY, f64::min);
        let high = board.positive_history().fold(f64::NEG_INFINITY, f64::max);
        let margin = ((high - low) * 0.15).max(0.05);
        let (low, high) = (low - margin, high + margin);
        let at = |index: usize, value: f64| {
            let x = variant.padding_x + 2.0 + index as f32 * (w - 4.0) / (count - 1) as f32;
            let t = ((value - low) / (high - low)) as f32;
            (x, t)
        };
        Self {
            points: board
                .positive_history()
                .enumerate()
                .map(|(i, v)| at(i, v))
                .collect(),
            average: at(0, average).1,
        }
    }
}
#[derive(Clone)]
pub(crate) struct Visual {
    options: Arc<Options>,
    style: Arc<Style>,
    board: Option<Arc<Board>>,
    plan: Arc<Plan2>,
    lines: Arc<Vec<Line>>,
    spark: Arc<Spark>,
    language: Language,
    session: Option<crate::session::Session>,
    band_text: Arc<(String, String)>,
    fitted_tiles: Arc<OnceLock<Vec<Vec<String>>>>,
}
impl Visual {
    pub(crate) fn new(options: Options) -> Self {
        let style = Style::compiled();
        let language = Language::Es;
        let lines = Arc::new(lines(None, &options, true));
        let plan = Arc::new(layout_lines(&lines, &options, &style));
        Self {
            options: Arc::new(options),
            style,
            board: None,
            plan,
            lines,
            spark: Arc::new(Spark::default()),
            language,
            session: None,
            band_text: Arc::new((String::new(), String::new())),
            fitted_tiles: Arc::new(OnceLock::new()),
        }
    }
    fn duration(&self) -> Duration {
        self.style.motion.timing().reorder
    }
    fn rebuild(&mut self) {
        #[cfg(feature = "parity-capture")]
        crate::benchmark::mark(crate::benchmark::Work::Plan);
        self.fitted_tiles = Arc::new(OnceLock::new());
        self.band_text = Arc::new(match self.board.as_deref().and_then(band) {
            Some(Band::Yellow(sector)) => (
                format!(
                    "{} · Sector {sector}",
                    if self.language == Language::Es {
                        "Amarilla"
                    } else {
                        "Yellow"
                    }
                ),
                String::new(),
            ),
            Some(Band::Final(lap, total)) => (String::new(), format!("{lap}/{total}")),
            _ => (String::new(), String::new()),
        });
        let mut content = lines(
            self.board.as_deref(),
            &self.options,
            self.language == Language::Es,
        );
        if let Some(session) = self.session.filter(|s| *s != crate::session::Session::Race)
            && self
                .board
                .as_deref()
                .is_some_and(|b| !waiting(Some((b.source_state, b.player_present))))
        {
            let es = self.language == Language::Es;
            let label = match (session, es) {
                (crate::session::Session::Qualifying, true) => "CLASIFICACIÓN",
                (crate::session::Session::Qualifying, false) => "QUALIFYING",
                (_, true) => "PRÁCTICA",
                (_, false) => "PRACTICE",
            };
            if let Some(Line::Header { left, .. }) = content
                .iter_mut()
                .find(|l| matches!(l, Line::Header { .. }))
            {
                *left = format!("FUEL · {label}");
            }
            if self.options.size == Size::Standard
                && self
                    .board
                    .as_deref()
                    .is_some_and(|b| band(b).is_none() && b.service.is_none())
            {
                let board = self.board.as_deref().expect("tablero presente");
                session_lines(board, session, es, &mut content);
            }
        }
        self.lines = Arc::new(content);
        self.plan = Arc::new(layout_lines(&self.lines, &self.options, &self.style));
        self.spark = Arc::new(Spark::new(
            self.board.as_deref(),
            &self.options,
            &self.style,
        ));
    }
    pub(crate) fn presentation(&mut self, language: Language) -> bool {
        if self.language == language {
            return false;
        }
        self.language = language;
        self.rebuild();
        true
    }
    pub(crate) fn set_session(&mut self, session: Option<crate::session::Session>) -> bool {
        if self.session == session {
            return false;
        }
        self.session = session;
        self.rebuild();
        true
    }
    pub(crate) fn ingest_shared(&mut self, board: Arc<Board>, motion: &mut Movement) -> bool {
        if self.board.as_deref() == Some(&*board) {
            return false;
        }
        self.board = Some(board);
        self.rebuild();
        let now = Instant::now();
        let duration = self.duration();
        for (bar, to) in targets(&self.lines) {
            if let Some(ease) = motion.bars.iter_mut().find(|e| e.bar == bar) {
                // Un cambio de Look no reinicia el reloj ni descarta canales ocultos.
                if ease.to != to {
                    *ease = Ease {
                        bar,
                        from: ease.value(now, duration),
                        to,
                        start: now,
                    };
                }
            } else {
                motion.bars.push(Ease {
                    bar,
                    from: to,
                    to,
                    start: now,
                });
            }
        }
        true
    }
    pub(crate) fn set_style(&mut self, style: Arc<Style>) {
        self.style = style;
        self.rebuild();
    }
    #[cfg(test)]
    pub(super) fn reuses_preparation(&self, previous: &Self) -> bool {
        Arc::ptr_eq(&self.plan, &previous.plan) && Arc::ptr_eq(&self.lines, &previous.lines)
    }
    pub(crate) fn size(&self) -> (f32, f32) {
        (self.plan.width, self.plan.height)
    }
    fn low(&self) -> bool {
        self.board.as_deref().is_some_and(|b| {
            !waiting(Some((b.source_state, b.player_present)))
                && b.plan == Plan::Now
                && b.service.is_none()
        })
    }
    pub(crate) fn wake(&self, motion: &Movement, now: Instant) -> Wake {
        #[cfg(feature = "parity-capture")]
        if motion.capture_time.is_some() {
            return Wake::Idle;
        }
        if motion.bars.iter().any(|e| e.moving(now, self.duration())) {
            Wake::Frame
        } else if self.low() {
            Wake::At(Duration::from_millis(50))
        } else {
            Wake::Idle
        }
    }
    /// Window aporta las métricas de fuente: `OnceLock` las fija en la primera
    /// preparación de este Board/presentación. Rebuild/nuevas etiquetas invalidan
    /// la caché; después paint solo lee. No modifica datos, historial ni Motion.
    pub(crate) fn prepare(&self, window: &Window) {
        self.fitted_tiles.get_or_init(|| {
            let f = &self.style.fuel;
            let variant = self.options.variant(&self.style);
            let span = self.plan.width - 2.0 * variant.padding_x;
            self.lines
                .iter()
                .map(|line| {
                    if let Line::Tiles(tiles) = line {
                        let count = tiles.len().max(1) as f32;
                        let cell = (span - (count - 1.0)) / count;
                        let painter = Painter {
                            kit: Kit {
                                style: &self.style,
                                variant,
                                accent: self.options.accent(&self.style),
                                language: self.language,
                                width: self.plan.width,
                            },
                            options: &self.options,
                            spark: &self.spark,
                            band_text: &self.band_text,
                        };
                        tiles
                            .iter()
                            .map(|(_, value, tone)| {
                                let ink = painter.ink(
                                    Face::Display,
                                    f.tile_value,
                                    0.3,
                                    painter.tone(*tone),
                                );
                                text::fit(window, value, &ink, cell - 12.0)
                            })
                            .collect()
                    } else {
                        Vec::new()
                    }
                })
                .collect()
        });
    }
    pub(crate) fn paint(
        &self,
        motion: &Movement,
        language: Language,
        window: &mut Window,
        cx: &mut App,
    ) {
        let now = Instant::now();
        #[cfg(feature = "parity-capture")]
        let now = motion.capture_time.unwrap_or(now);
        let duration = self.duration();
        let bar = |bar: Bar, target: f32| {
            motion
                .bars
                .iter()
                .find(|e| e.bar == bar)
                .map_or(target, |e| e.value(now, duration))
        };
        let painter = Painter {
            kit: Kit {
                style: &self.style,
                variant: self.options.variant(&self.style),
                accent: self.options.accent(&self.style),
                language,
                width: self.plan.width,
            },
            options: &self.options,
            spark: &self.spark,
            band_text: &self.band_text,
        };
        painter.panel(window, self.plan.content.min(self.plan.height));
        if self.low() {
            let period = self.style.fuel.low_pulse_ms.max(1.0) / 1000.0;
            let phase = now.saturating_duration_since(motion.started).as_secs_f32() / period;
            let alpha = 0.55 + 0.45 * (phase * std::f32::consts::TAU).cos().abs();
            painter.border(window, self.plan.content.min(self.plan.height), alpha);
        }
        let fitted = self.fitted_tiles.get().expect("prepared before paint");
        for ((line, &y), fitted) in self.lines.iter().zip(&self.plan.tops).zip(fitted) {
            painter.line(window, cx, line, y, &bar, fitted);
        }
    }
}
#[cfg(test)]
fn layout(board: Option<&Board>, options: &Options, style: &Style) -> Plan2 {
    layout_lines(&lines(board, options, true), options, style)
}
#[cfg(test)]
struct State {
    visual: Visual,
    motion: Movement,
}
#[cfg(test)]
impl State {
    fn new(options: Options) -> Self {
        Self {
            visual: Visual::new(options),
            motion: Movement::new(Instant::now()),
        }
    }
    fn project(snapshot: &vantare_domain::Snapshot) -> Board {
        vantare_domain::fuel_strategy::project(
            snapshot,
            vantare_domain::format::Preferences::default(),
        )
    }
    fn ingest(&mut self, board: Board) -> bool {
        self.visual.ingest_shared(Arc::new(board), &mut self.motion)
    }
    fn settle(&mut self) {
        self.motion.settle();
    }
    fn wake(&self, now: Instant) -> Wake {
        self.visual.wake(&self.motion, now)
    }
}

// ---------------------------------------------------------------------------
// Pintado
// ---------------------------------------------------------------------------

fn paint_row_text(
    kit: &Kit<'_>,
    y: f32,
    key: &str,
    value: &str,
    color: gpui::Hsla,
    mut draw: impl FnMut(crate::vantare::paint::Label<'_>),
) {
    let height = kit.style.geometry.row_height;
    draw(crate::vantare::paint::Label {
        value: key,
        x: kit.variant.padding_x,
        right: None,
        top: y,
        height,
        face: Face::Body,
        ink: kit.ink(
            Face::Body,
            kit.style.fuel.row_label,
            0.0,
            kit.style.colors.text.hsla(),
        ),
    });
    draw(crate::vantare::paint::Label {
        value,
        x: 0.0,
        right: Some(kit.width - kit.variant.padding_x),
        top: y,
        height,
        face: Face::Mono,
        ink: kit.ink(Face::Mono, kit.style.fonts.mono, 0.0, color),
    });
}

struct Painter<'a> {
    kit: Kit<'a>,
    options: &'a Options,
    spark: &'a Spark,
    band_text: &'a (String, String),
}

impl<'a> std::ops::Deref for Painter<'a> {
    type Target = Kit<'a>;
    fn deref(&self) -> &Self::Target {
        &self.kit
    }
}

impl Painter<'_> {
    fn tone(&self, tone: Tone) -> gpui::Hsla {
        let c = &self.style.colors;
        match tone {
            Tone::Plain => c.value.hsla(),
            Tone::Hi => c.text.hsla(),
            Tone::Red => c.loss.hsla(),
            Tone::Amber => c.yellow_text.hsla(),
            Tone::Green => c.gain.hsla(),
            Tone::Accent => self.accent.hsla(),
        }
    }

    fn fill(&self, fill: Fill) -> gpui::Hsla {
        let f = &self.style.fuel;
        match fill {
            Fill::Accent => self.accent.hsla(),
            Fill::Fuel => f.fuel_bar.hsla(),
            Fill::Refuel => f.refuel.hsla(),
            Fill::Red => f.low_border.hsla(),
        }
    }

    /// Borde rojo que late con combustible bajo.
    fn border(&self, window: &mut Window, height: f32, alpha: f32) {
        window.paint_quad(quad(
            crate::efficiency::rect(0.0, 0.0, self.width, height),
            Corners::all(px(self.variant.radius)),
            gpui::transparent_black(),
            Edges::all(px(1.0)),
            self.style.fuel.low_border.alpha(alpha),
            BorderStyle::default(),
        ));
    }

    /// Barra con pista y relleno desde la izquierda.
    fn bar(&self, window: &mut Window, x: f32, y: f32, w: f32, h: f32, value: f32, fill: Fill) {
        round_rect(window, x, y, w, h, h / 2.0, self.style.fuel.track.hsla());
        round_rect(
            window,
            x,
            y,
            w * value.clamp(0.0, 1.0),
            h,
            h / 2.0,
            self.fill(fill),
        );
    }

    fn line(
        &self,
        window: &mut Window,
        cx: &mut App,
        line: &Line,
        y: f32,
        bar: &dyn Fn(Bar, f32) -> f32,
        fitted_tiles: &[String],
    ) {
        match line {
            Line::Banner(band) => self.band_line(window, cx, *band),
            Line::Header { left, right } => self.header(window, cx, y, left, right),
            Line::Big {
                left,
                left_label,
                right,
                right_label,
                tone,
                fraction,
                fill,
            } => {
                self.big(window, cx, y, [left, left_label, right, right_label], *tone);
                if let Some(fraction) = fraction {
                    let f = &self.style.fuel;
                    let pad = self.variant.padding_x;
                    let top = y + f.big_height - f.bar - 4.0;
                    let value = bar(Bar::Compact, *fraction);
                    self.bar(
                        window,
                        pad,
                        top,
                        self.width - 2.0 * pad,
                        f.bar,
                        value,
                        *fill,
                    );
                }
            }
            Line::Gauge {
                bar: kind,
                title,
                pill,
                value,
                suffix,
                small,
                fraction,
                fill,
            } => {
                self.gauge(window, cx, y, title, pill.as_deref(), value, suffix, *small);
                if let Some(fraction) = fraction {
                    let f = &self.style.fuel;
                    let pad = self.variant.padding_x;
                    let top = y + f.gauge_height - f.gauge_bar - 8.0;
                    let value = bar(*kind, *fraction);
                    self.bar(
                        window,
                        pad,
                        top,
                        self.width - 2.0 * pad,
                        f.gauge_bar,
                        value,
                        *fill,
                    );
                }
            }
            Line::Row {
                key,
                value,
                tone,
                me,
            } => self.row(window, cx, y, key, value, *tone, *me),
            Line::Tiles(tiles) => self.tiles(window, cx, y, tiles, fitted_tiles),
            Line::Sub { left, right } => self.sub(window, cx, y, left, right),
            Line::Spark => self.spark(window, y),
            Line::Window { open, close, now } => {
                self.pit_window(window, y, *open, *close, bar(Bar::Now, *now));
            }
            Line::WindowLabels(first, now, last) => {
                self.window_labels(window, cx, y, [first, now, last]);
            }
            Line::Footer {
                left,
                right,
                pill,
                pulse,
            } => self.footer(
                window,
                cx,
                y,
                left,
                right.as_deref(),
                pill.as_deref(),
                *pulse,
            ),
        }
    }

    fn band_line(&self, window: &mut Window, cx: &mut App, band: Band) {
        let c = &self.style.colors;
        let f = &self.style.fuel;
        let es = self.es();
        match band {
            Band::Low => self.band(
                window,
                cx,
                f.low_fill,
                f.low_text,
                if es { "Combustible bajo" } else { "Low fuel" },
                Some(if es {
                    "entra esta vuelta"
                } else {
                    "pit this lap"
                }),
                false,
                None,
            ),
            Band::Pits => self.band(
                window,
                cx,
                c.stops_fill,
                c.text,
                if es { "En boxes" } else { "In the pits" },
                None,
                false,
                Some(c.line),
            ),
            Band::Fcy => self.band(window, cx, c.fcy_fill, c.fcy_text, "FCY", None, false, None),
            Band::Yellow(_) => {
                self.band(
                    window,
                    cx,
                    c.yellow_fill,
                    c.yellow_text,
                    &self.band_text.0,
                    None,
                    false,
                    Some(c.yellow_line),
                );
            }
            Band::Final(_, _) => self.band(
                window,
                cx,
                c.final_fill,
                c.final_text,
                if es { "Última vuelta" } else { "Final lap" },
                Some(&self.band_text.1),
                true,
                None,
            ),
        }
    }

    fn header(&self, window: &mut Window, cx: &mut App, y: f32, left: &str, right: &str) {
        let v = self.variant;
        let h = v.header_height - if v.header_rule > 0.0 { 6.0 } else { 0.0 };
        let (pad, w) = (v.padding_x, self.width);
        let face = if v.header_display {
            Face::Display
        } else {
            Face::Body
        };
        let ink = self.ink(
            face,
            v.header_size,
            v.header_tracking,
            v.header_color.hsla(),
        );
        self.label(window, cx, left, pad, None, y, h, face, &ink);
        let mut edge = w - pad;
        if self.options.brand {
            edge -= self.brand(window, cx, edge, y, h) + self.style.brand.margin;
        }
        self.label(window, cx, right, 0.0, Some(edge), y, h, face, &ink);
        if v.header_rule > 0.0 {
            round_rect(
                window,
                pad,
                y + v.header_height - 1.0,
                w - 2.0 * pad,
                1.0,
                0.0,
                self.accent.alpha(v.header_rule),
            );
        }
    }

    fn big(&self, window: &mut Window, cx: &mut App, y: f32, text: [&String; 4], tone: Tone) {
        let f = &self.style.fuel;
        let c = &self.style.colors;
        let fonts = &self.style.fonts;
        let (pad, w) = (self.variant.padding_x, self.width);
        let big = self.ink(Face::Display, f.big, 0.5, c.text.hsla());
        self.label(
            window,
            cx,
            text[0],
            pad,
            None,
            y,
            f.big,
            Face::Display,
            &big,
        );
        let second = self.ink(Face::Display, f.big_secondary, 0.5, self.tone(tone));
        self.label(
            window,
            cx,
            text[2],
            0.0,
            Some(w - pad),
            y + f.big - f.big_secondary,
            f.big_secondary,
            Face::Display,
            &second,
        );
        let small = self.ink(Face::Body, fonts.small, 0.0, c.muted.hsla());
        let label_top = y + f.big + 2.0;
        self.label(
            window,
            cx,
            text[1],
            pad,
            None,
            label_top,
            16.0,
            Face::Body,
            &small,
        );
        self.label(
            window,
            cx,
            text[3],
            0.0,
            Some(w - pad),
            label_top,
            16.0,
            Face::Body,
            &small,
        );
    }

    #[allow(clippy::too_many_arguments)] // Medidor: título, píldora, valor y sufijo.
    fn gauge(
        &self,
        window: &mut Window,
        cx: &mut App,
        y: f32,
        title: &str,
        pill: Option<&str>,
        value: &str,
        suffix: &str,
        small: bool,
    ) {
        let f = &self.style.fuel;
        let c = &self.style.colors;
        let (pad, w) = (self.variant.padding_x, self.width);
        let h = f.gauge_value;
        let title_ink = self.ink(Face::Body, f.gauge_title, 0.3, c.muted.hsla());
        self.label(window, cx, title, pad, None, y, h, Face::Body, &title_ink);
        let mut right = w - pad;
        if !suffix.is_empty() {
            let ink = self.ink(Face::Body, f.gauge_suffix, 0.0, c.muted.hsla());
            right -= self.label(
                window,
                cx,
                suffix,
                0.0,
                Some(right),
                y + 2.0,
                h,
                Face::Body,
                &ink,
            );
        }
        let size = if small {
            f.gauge_value_small
        } else {
            f.gauge_value
        };
        let ink = self.ink(Face::Display, size, 0.5, c.text.hsla());
        right -= self.label(
            window,
            cx,
            value,
            0.0,
            Some(right),
            y,
            h,
            Face::Display,
            &ink,
        );
        if let Some(pill) = pill {
            let width = self.pill_width(window, pill);
            let g = &self.style.geometry;
            self.pill(
                window,
                cx,
                pill,
                right - 8.0 - width,
                y + (h - g.row_height) / 2.0,
                self.accent.alpha(0.2),
                self.accent.hsla(),
            );
        }
    }

    #[allow(clippy::too_many_arguments)] // Fila: etiqueta, valor, color y si es la propia.
    fn row(
        &self,
        window: &mut Window,
        cx: &mut App,
        y: f32,
        key: &str,
        value: &str,
        tone: Tone,
        me: bool,
    ) {
        if me {
            let own = if self.variant.player_white > 0.0 {
                crate::vantare::paint::WHITE
            } else {
                self.accent
            };
            self.highlight(window, y, own, 1.0);
        }
        paint_row_text(&self.kit, y, key, value, self.tone(tone), |label| {
            label.paint(&self.kit, window, cx);
        });
    }

    fn tiles(
        &self,
        window: &mut Window,
        cx: &mut App,
        y: f32,
        tiles: &[(String, String, Tone)],
        fitted: &[String],
    ) {
        let f = &self.style.fuel;
        let c = &self.style.colors;
        let pad = self.variant.padding_x;
        let top = y + f.tile_margin;
        let span = self.width - 2.0 * pad;
        round_rect(
            window,
            pad,
            top,
            span,
            f.tile_height,
            f.tile_radius,
            f.tile_line.hsla(),
        );
        let count = tiles.len().max(1) as f32;
        let cell = (span - (count - 1.0)) / count;
        for (index, ((label, _, tone), fitted)) in tiles.iter().zip(fitted).enumerate() {
            let x = pad + index as f32 * (cell + 1.0);
            let radius = if index == 0 || index + 1 == tiles.len() {
                f.tile_radius
            } else {
                0.0
            };
            round_rect(
                window,
                x,
                top,
                cell,
                f.tile_height,
                radius,
                f.tile_fill.hsla(),
            );
            let small = self.ink(Face::Body, f.tile_label, 0.3, c.muted.hsla());
            self.label(
                window,
                cx,
                label,
                x + 8.0,
                None,
                top + 6.0,
                14.0,
                Face::Body,
                &small,
            );
            let ink = self.ink(Face::Display, f.tile_value, 0.3, self.tone(*tone));
            self.label(
                window,
                cx,
                fitted,
                x + 8.0,
                None,
                top + 20.0,
                f.tile_value,
                Face::Display,
                &ink,
            );
        }
    }

    fn sub(&self, window: &mut Window, cx: &mut App, y: f32, left: &str, right: &str) {
        let c = &self.style.colors;
        let v = self.variant;
        let (pad, w) = (v.padding_x, self.width);
        let top = y + 6.0;
        let h = self.style.fuel.sub_height - 6.0;
        let ink = self.ink(
            Face::Body,
            v.header_size,
            v.header_tracking,
            v.header_color.hsla(),
        );
        self.label(window, cx, left, pad, None, top, h, Face::Body, &ink);
        let em = self.ink(
            Face::Body,
            v.header_size,
            v.header_tracking,
            c.header_em.hsla(),
        );
        self.label(
            window,
            cx,
            right,
            0.0,
            Some(w - pad),
            top,
            h,
            Face::Body,
            &em,
        );
    }

    /// Gráfica de consumo: polilínea de las vueltas medidas y línea de media.
    fn spark(&self, window: &mut Window, y: f32) {
        let spark = self.spark;
        if spark.points.len() < 2 {
            return;
        }
        let f = &self.style.fuel;
        let pad = self.variant.padding_x;
        let w = self.width - 2.0 * pad;
        let (ox, oy) = text::origin();
        round_rect(
            window,
            pad,
            y + f.spark_height - 2.0 - spark.average * (f.spark_height - 4.0),
            w,
            1.0,
            0.0,
            f.average_line.hsla(),
        );
        let mut path = PathBuilder::stroke(px(f.spark_stroke));
        for (index, &(x, top)) in spark.points.iter().enumerate() {
            let top = y + f.spark_height - 2.0 - top * (f.spark_height - 4.0);
            let p = point(px(x + ox), px(top + oy));
            if index == 0 {
                path.move_to(p);
            } else {
                path.line_to(p);
            }
        }
        if let Ok(path) = path.build() {
            window.paint_path(path, self.accent.hsla());
        }
        let &(x, top) = spark.points.last().expect("two spark points");
        let r = f.spark_dot;
        let top = y + f.spark_height - 2.0 - top * (f.spark_height - 4.0);
        round_rect(window, x - r, top - r, 2.0 * r, 2.0 * r, r, f.now.hsla());
    }

    fn pit_window(&self, window: &mut Window, y: f32, open: f32, close: f32, now: f32) {
        let f = &self.style.fuel;
        let pad = self.variant.padding_x;
        let w = self.width - 2.0 * pad;
        round_rect(window, pad, y + 7.0, w, 4.0, 2.0, f.track.hsla());
        let left = pad + open * w;
        let width = ((close - open) * w).max(4.0);
        window.paint_quad(quad(
            crate::efficiency::rect(left, y + 5.0, width, 8.0),
            Corners::all(px(2.0)),
            self.accent.alpha(f.window_fill),
            Edges::all(px(1.0)),
            self.accent.hsla(),
            BorderStyle::default(),
        ));
        round_rect(
            window,
            pad + now * w - 1.0,
            y + 1.0,
            2.0,
            16.0,
            1.0,
            f.now.hsla(),
        );
    }

    fn window_labels(&self, window: &mut Window, cx: &mut App, y: f32, text: [&String; 3]) {
        let c = &self.style.colors;
        let (pad, w) = (self.variant.padding_x, self.width);
        let h = self.style.fuel.window_labels;
        let ink = self.ink(Face::Mono, 10.0, 0.0, c.column.hsla());
        self.label(window, cx, text[0], pad, None, y, h, Face::Mono, &ink);
        let middle = text::width(window, text[1], &ink);
        self.label(
            window,
            cx,
            text[1],
            (w - middle) / 2.0,
            None,
            y,
            h,
            Face::Mono,
            &ink,
        );
        self.label(
            window,
            cx,
            text[2],
            0.0,
            Some(w - pad),
            y,
            h,
            Face::Mono,
            &ink,
        );
    }

    #[allow(clippy::too_many_arguments)] // Pie: textos, píldora y pulso de espera.
    fn footer(
        &self,
        window: &mut Window,
        cx: &mut App,
        y: f32,
        left: &str,
        right: Option<&str>,
        pill: Option<&str>,
        pulse: bool,
    ) {
        let g = &self.style.geometry;
        let c = &self.style.colors;
        let fonts = &self.style.fonts;
        let (pad, w) = (self.variant.padding_x, self.width);
        self.rule(window, y + g.footer_gap);
        let top = y + g.footer_gap + 1.0 + g.footer_gap;
        let h = g.footer_height;
        let mut x = pad;
        if pulse {
            let d = g.pulse;
            round_rect(
                window,
                x,
                top + (h - d) / 2.0,
                d,
                d,
                d / 2.0,
                c.pulse.hsla(),
            );
            x += d + 8.0;
        }
        let ink = self.ink(Face::Body, fonts.header, 0.0, c.muted.hsla());
        self.label(window, cx, left, x, None, top, h, Face::Body, &ink);
        if let Some(right) = right {
            self.label(
                window,
                cx,
                right,
                0.0,
                Some(w - pad),
                top,
                h,
                Face::Body,
                &ink,
            );
        }
        if let Some(pill) = pill {
            let width = self.pill_width(window, &pill.to_uppercase());
            self.pill(
                window,
                cx,
                &pill.to_uppercase(),
                w - pad - width,
                top + (h - g.row_height) / 2.0,
                c.stops_fill.hsla(),
                c.stops_text.hsla(),
            );
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn frames(json: &str) -> Vec<vantare_domain::Snapshot> {
        let scene: serde_json::Value = serde_json::from_str(json).expect("escena");
        scene["frames"]
            .as_array()
            .expect("fases")
            .iter()
            .map(|f| vantare_ipc::snapshot_from_json(&f["snapshot"].to_string()).expect("foto"))
            .collect()
    }

    fn options(size: Size) -> Options {
        Options {
            look: crate::look::Tone::Neo,
            accent: Accent::Red,
            size,
            brand: false,
        }
    }

    fn texts(lines: &[Line]) -> String {
        format!("{lines:?}")
    }

    #[test]
    fn every_fuel_state_keeps_its_frame_and_all_lines_fit() {
        let photos = frames(include_str!("../../fixtures/fuel-vantare.scene.json"));
        let style = Style::compiled();
        for size in [Size::Compact, Size::Standard, Size::Expanded] {
            let options = options(size);
            let initial = layout(None, &options, &style);
            for photo in &photos {
                let board = State::project(photo);
                let lines = lines(Some(&board), &options, true);
                let plan = layout_lines(&lines, &options, &style);
                assert_eq!((plan.width, plan.height), (initial.width, initial.height));
                for (line, top) in lines.iter().zip(&plan.tops) {
                    assert!(
                        *top + height(line, &style, options.variant(&style)) <= plan.height,
                        "{size:?}: línea fuera de marco {line:?}"
                    );
                }
            }
        }
    }

    #[test]
    fn catalogue_widths_and_every_state_have_their_lines() {
        let photos = frames(include_str!("../../fixtures/fuel-vantare.scene.json"));
        let style = Style::compiled();
        for (size, width) in [
            (Size::Compact, 230.0),
            (Size::Standard, 300.0),
            (Size::Expanded, 460.0),
        ] {
            assert_eq!(layout(None, &options(size), &style).width, width);
        }
        let board = |i: usize| State::project(&photos[i]);
        let standard = |i: usize| texts(&lines(Some(&board(i)), &options(Size::Standard), true));
        assert!(standard(0).contains("42.6 L") && standard(0).contains("v 24"));
        assert!(standard(1).contains("Energía virtual") && standard(1).contains("Limita: energía"));
        let low = standard(2);
        assert!(low.contains("Banner(Low)") && low.contains("esta vuelta"));
        let pits = standard(3);
        assert!(pits.contains("REPOSTANDO") && pits.contains("4 nuevos · M"));
        let fcy = standard(4);
        assert!(
            fcy.contains("Banner(Fcy)") && fcy.contains("1.41 L") && fcy.contains("Ahorro FCY")
        );
        let last = standard(5);
        assert!(last.contains("Final(38, 38)") && last.contains("sobran"));
        assert!(standard(6).contains("Esperando al simulador"));
        assert!(standard(7).contains("Sin coche propio"));
        let expanded = texts(&lines(Some(&board(1)), &options(Size::Expanded), true));
        for part in [
            "ENERGÍA VIRTUAL",
            "LIMITA",
            "AÑADIR",
            "Spark",
            "VENTANA DE PARADA",
            "Stint 2",
        ] {
            assert!(expanded.contains(part), "{part}");
        }
    }

    #[test]
    fn bars_slide_between_laps_and_low_fuel_pulses() {
        let photos = frames(include_str!(
            "../../fixtures/fuel-vantare-carrera.scene.json"
        ));
        let mut state = State::new(options(Size::Expanded));
        assert!(state.ingest(State::project(&photos[0])));
        assert_eq!(state.wake(Instant::now()), Wake::Idle, "aparecer no anima");
        assert!(state.ingest(State::project(&photos[1])));
        assert_eq!(
            state.wake(Instant::now()),
            Wake::Frame,
            "la barra se desliza"
        );
        state.settle();
        assert_eq!(state.wake(Instant::now()), Wake::Idle);
        let low = photos
            .iter()
            .position(|p| State::project(p).plan == Plan::Now)
            .expect("fase con combustible bajo");
        state.ingest(State::project(&photos[low]));
        state.settle();
        assert!(
            matches!(state.wake(Instant::now()), Wake::At(_)),
            "el borde late"
        );
        assert!(
            !state.ingest(State::project(&photos[low])),
            "misma foto, sin repintar"
        );
    }

    #[test]
    fn sessions_relabel_the_same_fuel_without_resizing_or_overflowing() {
        let photos = crate::workshop::snapshots_from_json(include_str!(
            "../../fixtures/fuel-strategy-design-system.sequence.json"
        ))
        .expect("estados aprobados");
        for size in [Size::Compact, Size::Standard, Size::Expanded] {
            let mut state = State::new(options(size));
            let original = state.visual.size();
            for photo in &photos {
                state.ingest(State::project(photo));
                let board = state.visual.board.clone();
                for session in [
                    crate::session::Session::Qualifying,
                    crate::session::Session::Practice,
                    crate::session::Session::Race,
                ] {
                    state.visual.set_session(Some(session));
                    assert_eq!(
                        state.visual.board, board,
                        "el contexto no recalcula las medidas"
                    );
                    assert_eq!(state.visual.size(), original);
                    assert!(
                        state.visual.plan.content <= state.visual.plan.height,
                        "{size:?} {session:?}: contenido {} / marco {}; líneas {:?}",
                        state.visual.plan.content,
                        state.visual.plan.height,
                        state.visual.lines
                    );
                }
            }
        }
        let mut state = State::new(options(Size::Standard));
        state.ingest(State::project(&photos[0]));
        state
            .visual
            .set_session(Some(crate::session::Session::Qualifying));
        assert!(
            state
                .visual
                .lines
                .iter()
                .any(|l| matches!(l, Line::Header { left, .. } if left=="FUEL · CLASIFICACIÓN"))
        );
        state.visual.presentation(Language::En);
        assert!(
            state
                .visual
                .lines
                .iter()
                .any(|l| matches!(l, Line::Header { left, .. } if left=="FUEL · QUALIFYING"))
        );
    }

    #[test]
    fn english_keeps_the_same_layout() {
        let photos = frames(include_str!("../../fixtures/fuel-vantare.scene.json"));
        for photo in &photos {
            let board = State::project(photo);
            for size in [Size::Compact, Size::Standard, Size::Expanded] {
                let es = lines(Some(&board), &options(size), true);
                let en = lines(Some(&board), &options(size), false);
                assert_eq!(es.len(), en.len());
            }
        }
    }
}

#[cfg(test)]
mod resource_render_tests {
    use super::*;

    #[test]
    fn practice_last_lap_paints_the_last_measurement_and_fits_the_standard_panel() {
        use vantare_domain::fuel_strategy::HistoryEntry;
        let mut board = State::project(&crate::source::fixed());
        board.source_state = SourceState::Live;
        board.player_present = true;
        board.status = None;
        board.banner = None;
        board.service = None;
        board.fcy = None;
        board.history = vec![
            HistoryEntry {
                lap: 11,
                consumed: Some(3.80),
            },
            HistoryEntry {
                lap: 12,
                consumed: Some(3.69),
            },
        ];
        for look in [crate::look::Tone::Neo, crate::look::Tone::Neutro] {
            for language in [Language::Es, Language::En] {
                for (resource, last, expected) in [
                    (Resource::Fuel, Some(3.69), "3.69 L"),
                    (Resource::Fuel, None, PLACEHOLDER),
                    (Resource::Energy, Some(3.69), PLACEHOLDER),
                ] {
                    board.limit = resource;
                    board.history.last_mut().expect("última vuelta").consumed = last;
                    let mut visual = Visual::new(Options {
                        size: Size::Standard,
                        look,
                        accent: Accent::Red,
                        brand: true,
                    });
                    visual
                        .ingest_shared(Arc::new(board.clone()), &mut Movement::new(Instant::now()));
                    visual.set_session(Some(crate::session::Session::Practice));
                    visual.presentation(language);
                    assert!(
                        visual.plan.content <= visual.plan.height,
                        "pie fuera del panel"
                    );
                    crate::paint_tests::with_kit(visual.plan.width, language, |kit| {
                        let painted = crate::paint_tests::observe(|draw| {
                            for (line, &top) in visual.lines.iter().zip(&visual.plan.tops) {
                                if let Line::Row { key, value, .. } = line {
                                    paint_row_text(
                                        kit,
                                        top,
                                        key,
                                        value,
                                        kit.style.colors.value.hsla(),
                                        &mut *draw,
                                    );
                                }
                            }
                        });
                        let title = if language == Language::Es {
                            "Última vuelta"
                        } else {
                            "Last lap"
                        };
                        let index = painted
                            .iter()
                            .position(|label| label.value == title)
                            .expect("rótulo pintado");
                        assert_eq!(painted[index + 1].value, expected);
                        assert!(
                            painted[index].top + kit.style.geometry.row_height
                                <= visual.plan.height
                        );
                        assert!(painted.iter().any(|label| label.value
                            == if language == Language::Es {
                                "Restan"
                            } else {
                                "Laps left"
                            }));
                    });
                }
            }
        }
    }
    #[test]
    fn practice_and_qualifying_paint_the_limiting_resource() {
        for session in [
            crate::session::Session::Practice,
            crate::session::Session::Qualifying,
        ] {
            for resource in [Resource::Fuel, Resource::Energy] {
                let mut board = State::project(&crate::source::fixed());
                board.source_state = SourceState::Live;
                board.player_present = true;
                board.status = None;
                board.banner = None;
                board.service = None;
                board.fcy = None;
                board.fuel = Tank {
                    level: Some(80.0),
                    capacity: Some(100.0),
                    per_lap: Some(2.0),
                    laps: Some(40.0),
                };
                board.energy = Some(Tank {
                    level: Some(0.5),
                    capacity: Some(1.0),
                    per_lap: Some(0.1),
                    laps: Some(5.0),
                });
                board.limit = resource;
                board.laps_left = Some(if resource == Resource::Fuel {
                    40.0
                } else {
                    5.0
                });
                board.plan = Plan::Stop(10);
                let mut visual = Visual::new(Options {
                    size: Size::Standard,
                    look: crate::look::Tone::Neo,
                    accent: Accent::Red,
                    brand: false,
                });
                let mut motion = Movement::new(Instant::now());
                visual.ingest_shared(Arc::new(board), &mut motion);
                visual.set_session(Some(session));
                for language in [Language::Es, Language::En] {
                    visual.presentation(language);
                    crate::paint_tests::with_kit(300.0, language, |kit| {
                        let painted = crate::paint_tests::observe(|draw| {
                            for line in visual.lines.iter() {
                                if let Line::Row { key, value, .. } = line {
                                    paint_row_text(
                                        kit,
                                        0.0,
                                        key,
                                        value,
                                        kit.style.colors.value.hsla(),
                                        &mut *draw,
                                    );
                                }
                            }
                        });
                        let values: Vec<_> =
                            painted.iter().map(|label| label.value.as_str()).collect();
                        let es = language == Language::Es;
                        if resource == Resource::Energy {
                            assert!(values.contains(&if es {
                                "Energía virtual"
                            } else {
                                "Virtual energy"
                            }));
                            assert!(values.contains(&"50.0 %") && values.contains(&"10.00 %"));
                            assert!(values.contains(&if es { "5.0 v" } else { "5.0 laps" }));
                            assert!(
                                !values.iter().any(|value| value.ends_with(" L")),
                                "energía no se rotula en litros: {values:?}"
                            );
                        } else {
                            assert!(values.contains(&"80.0 L") && values.contains(&"2.00 L"));
                        }
                    });
                }
            }
        }
    }
    #[test]
    fn session_average_paints_the_three_measured_lap_window() {
        let board = State::project(&crate::source::fixed());
        for (language, session, expected) in [
            (
                Language::Es,
                crate::session::Session::Practice,
                "Media últimas 3 v",
            ),
            (
                Language::En,
                crate::session::Session::Qualifying,
                "Last 3 laps avg",
            ),
        ] {
            let mut lines = Vec::new();
            session_lines(&board, session, language == Language::Es, &mut lines);
            crate::paint_tests::with_kit(300.0, language, |kit| {
                let painted = crate::paint_tests::observe(|draw| {
                    for line in &lines {
                        if let Line::Row { key, value, .. } = line {
                            paint_row_text(
                                kit,
                                0.0,
                                key,
                                value,
                                kit.style.colors.value.hsla(),
                                &mut *draw,
                            );
                        }
                    }
                });
                assert!(painted.iter().any(|label| label.value == expected));
                assert!(
                    !painted
                        .iter()
                        .any(|label| label.value == "Media tanda" || label.value == "Run average")
                );
            });
        }
    }
}
