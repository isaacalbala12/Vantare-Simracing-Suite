//! Capa del anfitrión para el aviso de grabación (#2932).
use crate::{
    recording_notice::{Kind, Shown},
    scene::{Placement, Viewport},
    vantare::{
        Style, alpha,
        paint::{Face, font},
    },
    widget::Update,
};
use rune::{Color, El, Live, Spring, canvas, el, text};
use std::time::{Duration, Instant};
use vantare_domain::geometry::Size;

const SIZE: Size = Size {
    width: 440.0,
    height: 76.0,
};
const GAP: f32 = 8.0;
const FADE: Duration = Duration::from_millis(150);
const FRAME: Duration = Duration::from_nanos(16_666_667);

#[derive(Clone, Copy, Debug, PartialEq)]
pub(crate) struct PanelPosition {
    x: f32,
    y: f32,
    scale: f32,
}

/// Los rectángulos de los widgets ya vienen transformados a este monitor.
pub(crate) fn position(
    viewport: Viewport,
    obstacles: impl Iterator<Item = Placement> + Clone,
) -> Option<PanelPosition> {
    let Size {
        width: monitor_width,
        height: monitor_height,
    } = viewport.size;
    if monitor_width <= 0.0 || monitor_height <= 0.0 {
        return None;
    }
    // Al 60 % el título aún mide 12,6 px. Si el monitor exige menos,
    // se sigue reduciendo para que el aviso completo quepa.
    let scale = (monitor_width / SIZE.width)
        .min(monitor_height / SIZE.height)
        .min(1.0);
    let width = SIZE.width * scale;
    let height = SIZE.height * scale;
    // Redondeado: con ancho impar o escala <1 el borde caería en medio píxel.
    let x = ((monitor_width - width) * 0.5).round().max(0.0);
    let limit = (monitor_height - height).max(0.0);
    let base_y = (monitor_height * 0.13).round().min(limit);
    let find_gap = |mut y| {
        while y <= limit {
            let below = obstacles
                .clone()
                .filter(|p| {
                    p.opacity > 0.0
                        && x < p.x + p.size.width
                        && x + width > p.x
                        && y < p.y + p.size.height
                        && y + height > p.y
                })
                .map(|p| p.y + p.size.height + GAP)
                .reduce(f32::max);
            match below {
                Some(next) => y = next,
                None => return Some(y),
            }
        }
        None
    };
    let y = find_gap(base_y).or_else(|| find_gap(0.0)).unwrap_or(base_y);
    Some(PanelPosition { x, y, scale })
}

/// `faded_in_at`: instante en que el panel empezó a verse en el pintor; el
/// fundido de entrada cuenta desde ahí, no desde el origen del aviso.
fn timing(notice: Shown, reduced: bool, now: Instant, faded_in_at: Instant) -> (f32, Duration) {
    let remaining = notice.until.saturating_duration_since(now);
    let elapsed = now.saturating_duration_since(faded_in_at);
    if reduced {
        (1.0, remaining)
    } else {
        let opacity = elapsed.min(remaining).min(FADE).as_secs_f32() / FADE.as_secs_f32();
        let wake = if elapsed < FADE {
            FRAME.min(FADE - elapsed)
        } else if remaining <= FADE {
            FRAME.min(remaining)
        } else {
            remaining - FADE
        };
        (opacity, wake)
    }
}

pub(crate) struct Painter {
    panel: Option<(Kind, PanelPosition)>,
    /// Desde cuándo está visible el panel sin interrupción. El cambio A→B es
    /// instantáneo (no reinicia el fundido); volver tras ocultarse sí funde.
    visible_since: Option<Instant>,
    opacity: Live<f32>,
}

impl Default for Painter {
    fn default() -> Self {
        Self {
            panel: None,
            visible_since: None,
            opacity: Live::new(0.0),
        }
    }
}

impl Painter {
    pub fn update(
        &mut self,
        notice: Option<Shown>,
        reduced: bool,
        now: Instant,
        place: impl FnOnce() -> Option<PanelPosition>,
    ) -> (Update, Option<Duration>) {
        let (panel, opacity, wake) = if let Some(notice) = notice.filter(|n| now < n.until)
            && let Some(at) = place()
        {
            let faded_in_at = *self.visible_since.get_or_insert(now);
            let (opacity, wake) = timing(notice, reduced, now, faded_in_at);
            (Some((notice.kind, at)), opacity, Some(wake))
        } else {
            self.visible_since = None;
            (None, 0.0, None)
        };
        let build = self.panel != panel;
        self.panel = panel;
        let pixels = self.opacity.set(opacity);
        (Update { build, pixels }, wake)
    }

    #[cfg(test)]
    pub(crate) fn opacity(&self) -> f32 {
        self.opacity.get()
    }

    pub fn view(&self) -> Option<El> {
        let (kind, PanelPosition { x, y, scale }) = self.panel?;
        let style = Style::compiled();
        let neo = &style.styles.neo;
        let (accent, ink) = match kind {
            Kind::Degraded => (style.accents.amber, style.colors.yellow_text),
            Kind::Stopped | Kind::NotStarted => (style.accents.red, style.colors.loss),
        };
        let copy = kind.text();
        let label = text(copy.label.to_uppercase())
            .key("recording-notice-label")
            .font(font(&style, Face::Body, 11.0, 13.0, 1.4, 700.0))
            .color(ink)
            .pin(Some(74.0), Some(10.0), None, None);
        let title = text(copy.title)
            .key("recording-notice-title")
            .font(font(&style, Face::Display, 21.0, 25.0, 0.0, 600.0))
            .color(style.colors.text)
            .pin(
                Some(74.0),
                Some(25.0 + style.fonts.display_baseline),
                None,
                None,
            );
        let detail = text(copy.detail)
            .key("recording-notice-detail")
            .font(font(&style, Face::Body, 13.0, 16.0, 0.0, 500.0))
            .color(style.colors.header_em)
            .pin(Some(74.0), Some(51.0), None, None);
        Some(
            el().key("recording-notice")
                .size(SIZE.width, SIZE.height)
                .pin(Some(x), Some(y), None, None)
                .motion(Spring::NONE)
                .origin(0.0, 0.0)
                .scale(scale)
                .live_opacity(&self.opacity)
                .child(
                    el().size(SIZE.width, SIZE.height)
                        .radius(neo.radius)
                        .border(1.0, neo.border)
                        .linear_gradient(std::f32::consts::PI, [(0.0, neo.top), (1.0, neo.bottom)])
                        .shadow(
                            neo.shadow_y,
                            neo.shadow_blur,
                            alpha(
                                Color {
                                    a: 1.0,
                                    ..style.colors.shadow
                                },
                                neo.shadow_alpha,
                            ),
                        ),
                )
                .child(
                    el().size(4.0, SIZE.height - 4.0)
                        .pin(Some(0.0), Some(2.0), None, None)
                        .corners([4.0, 0.0, 0.0, 4.0])
                        .fill(accent),
                )
                .child(icon(kind, accent))
                .child(label)
                .child(title)
                .child(detail),
        )
    }
}

fn icon(kind: Kind, accent: Color) -> El {
    let stopped = kind.ended();
    let end = if stopped { 360.0_f32 } else { 300.0_f32 };
    let points: Vec<_> = (0..=32)
        .map(|i| {
            let angle = (end * i as f32 / 32.0 - 90.0).to_radians();
            [22.0 + 12.0 * angle.cos(), 22.0 + 12.0 * angle.sin()]
        })
        .collect();
    let (side, radius) = if stopped { (10.0, 1.5) } else { (11.2, 5.6) };
    canvas(rune::Shape::new().stroke(points, 2.6, accent))
        .size(44.0, 44.0)
        .pin(Some(16.0), Some(16.0), None, None)
        .radius(22.0)
        .fill(alpha(accent, 0.14))
        .child(
            el().size(side, side)
                .pin(Some(22.0 - side / 2.0), Some(22.0 - side / 2.0), None, None)
                .radius(radius)
                .fill(accent),
        )
}

#[cfg(test)]
mod tests {
    use super::*;

    fn at(x: f32, y: f32) -> Option<PanelPosition> {
        Some(PanelPosition { x, y, scale: 1.0 })
    }

    #[test]
    fn fade_takes_150_ms_on_each_side_of_either_notice_and_then_stops() {
        let start = Instant::now();
        let ms = Duration::from_millis;
        for (kind, ends_at) in [
            (Kind::Degraded, 6_000),
            (Kind::Stopped, 10_000),
            (Kind::NotStarted, 10_000),
        ] {
            let notice = Shown {
                kind,
                since: start,
                until: start + ms(ends_at),
            };
            for reduced in [false, true] {
                let mut painter = Painter::default();
                for (elapsed, expected, wake) in [
                    (0, 0.0, FRAME),
                    (75, 0.5, FRAME),
                    (150, 1.0, ms(ends_at - 300)),
                    (ends_at - 75, 0.5, FRAME),
                ] {
                    let (_, next) =
                        painter.update(Some(notice), reduced, start + ms(elapsed), || at(0.0, 0.0));
                    assert_eq!(painter.opacity.get(), if reduced { 1.0 } else { expected });
                    assert_eq!(
                        next,
                        Some(if reduced { ms(ends_at - elapsed) } else { wake })
                    );
                }
                let (update, next) =
                    painter.update(Some(notice), reduced, notice.until, || at(0.0, 0.0));
                assert!(update.build);
                assert!(painter.view().is_none());
                assert_eq!(next, None);
            }
        }
    }

    #[test]
    fn replacing_one_notice_by_another_keeps_full_opacity() {
        let start = Instant::now();
        let ms = Duration::from_millis;
        let a = Shown {
            kind: Kind::Degraded,
            since: start,
            until: start + ms(6_000),
        };
        let b = Shown {
            kind: Kind::Stopped,
            since: start + ms(2_000),
            until: start + ms(12_000),
        };
        let mut painter = Painter::default();
        painter.update(Some(a), false, start + ms(150), || at(0.0, 0.0));
        painter.update(Some(a), false, start + ms(2_000), || at(0.0, 0.0));
        assert_eq!(painter.opacity.get(), 1.0);
        let (update, _) = painter.update(Some(b), false, start + ms(2_000), || at(0.0, 0.0));
        assert!(update.build);
        assert_eq!(painter.opacity.get(), 1.0);
        assert_eq!(painter.panel.map(|(kind, _)| kind), Some(Kind::Stopped));
    }

    #[test]
    fn notice_reappearing_after_a_gap_fades_in_again() {
        let start = Instant::now();
        let ms = Duration::from_millis;
        let notice = Shown {
            kind: Kind::Stopped,
            since: start,
            until: start + ms(10_000),
        };
        let mut painter = Painter::default();
        painter.update(Some(notice), false, start, || at(0.0, 0.0));
        painter.update(Some(notice), false, start + ms(500), || at(0.0, 0.0));
        assert_eq!(painter.opacity.get(), 1.0);
        // Repetición: el aviso no se ve, pero sigue vivo.
        painter.update(None, false, start + ms(1_000), || at(0.0, 0.0));
        assert_eq!(painter.opacity.get(), 0.0);
        painter.update(Some(notice), false, start + ms(3_000), || at(0.0, 0.0));
        assert_eq!(painter.opacity.get(), 0.0);
        painter.update(Some(notice), false, start + ms(3_075), || at(0.0, 0.0));
        assert_eq!(painter.opacity.get(), 0.5);
        painter.update(Some(notice), false, start + ms(3_150), || at(0.0, 0.0));
        assert_eq!(painter.opacity.get(), 1.0);
    }

    #[test]
    fn horizontal_edge_lands_on_a_whole_pixel_with_odd_width_or_small_scale() {
        let viewport = |width, height| Viewport {
            origin: (0.0, 0.0),
            size: Size { width, height },
        };
        for (width, height) in [(1921.0, 1080.0), (321.0, 240.0), (801.0, 60.0)] {
            let at = position(viewport(width, height), [].into_iter()).unwrap();
            assert_eq!(at.x, at.x.round(), "{width}x{height}: x = {}", at.x);
        }
        assert_eq!(
            position(viewport(1921.0, 1080.0), [].into_iter())
                .unwrap()
                .x,
            741.0
        );
    }

    #[test]
    fn nominal_position_is_centred_at_thirteen_percent_of_the_monitor() {
        let viewport = |width, height| Viewport {
            origin: (-2500.0, -160.0),
            size: Size { width, height },
        };
        assert_eq!(
            position(viewport(1920.0, 1080.0), [].into_iter()),
            at(740.0, 140.0)
        );
        assert_eq!(
            position(viewport(2560.0, 1440.0), [].into_iter()),
            at(1060.0, 187.0)
        );
        let onboarding_flags = Placement {
            x: 580.0,
            y: 70.0,
            size: Size {
                width: 340.0,
                height: 88.0,
            },
            opacity: 1.0,
        };
        assert_eq!(
            position(viewport(1920.0, 1080.0), [onboarding_flags].into_iter()),
            at(740.0, 166.0)
        );
    }

    #[test]
    fn stacked_obstacles_use_base_position_when_there_is_no_gap() {
        let viewport = Viewport {
            origin: (0.0, 0.0),
            size: Size {
                width: 800.0,
                height: 240.0,
            },
        };
        let flags = Placement {
            x: 200.0,
            y: 0.0,
            size: Size {
                width: 380.0,
                height: 110.0,
            },
            opacity: 1.0,
        };
        let alerts = Placement {
            y: 115.0,
            size: Size {
                height: 125.0,
                ..flags.size
            },
            ..flags
        };
        assert_eq!(
            position(viewport, [flags, alerts].into_iter()),
            at(180.0, 31.0)
        );
    }

    #[test]
    fn a_fully_transparent_obstacle_does_not_move_the_notice() {
        let viewport = Viewport {
            origin: (0.0, 0.0),
            size: Size {
                width: 800.0,
                height: 600.0,
            },
        };
        let hidden = Placement {
            x: 200.0,
            y: 60.0,
            size: SIZE,
            opacity: 0.0,
        };
        assert_eq!(position(viewport, [hidden].into_iter()), at(180.0, 78.0));
    }
}
