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

/// Los rectángulos de los widgets ya vienen transformados a este monitor.
pub(crate) fn position(
    viewport: Viewport,
    obstacles: impl Iterator<Item = Placement> + Clone,
) -> Option<(f32, f32)> {
    let x = ((viewport.size.width - SIZE.width) * 0.5).round();
    let limit = viewport.size.height - SIZE.height;
    if viewport.size.width < SIZE.width || limit < 0.0 {
        return None;
    }
    let find_gap = |mut y| {
        while y <= limit {
            let below = obstacles
                .clone()
                .filter(|p| {
                    p.opacity > 0.0
                        && x < p.x + p.size.width
                        && x + SIZE.width > p.x
                        && y < p.y + p.size.height
                        && y + SIZE.height > p.y
                })
                .map(|p| p.y + p.size.height + GAP)
                .reduce(f32::max);
            match below {
                Some(next) => y = next,
                None => return Some((x, y)),
            }
        }
        None
    };
    find_gap((viewport.size.height * 0.13).round()).or_else(|| find_gap(0.0))
}

fn timing(notice: Shown, reduced: bool, now: Instant) -> (f32, Duration) {
    let remaining = notice.until.saturating_duration_since(now);
    let elapsed = now.saturating_duration_since(notice.since);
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
    panel: Option<(Kind, (f32, f32))>,
    opacity: Live<f32>,
}

impl Default for Painter {
    fn default() -> Self {
        Self {
            panel: None,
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
        place: impl FnOnce() -> Option<(f32, f32)>,
    ) -> (Update, Option<Duration>) {
        let (panel, opacity, wake) = if let Some(notice) = notice.filter(|n| now < n.until)
            && let Some(at) = place()
        {
            let (opacity, wake) = timing(notice, reduced, now);
            (Some((notice.kind, at)), opacity, Some(wake))
        } else {
            (None, 0.0, None)
        };
        let build = self.panel != panel;
        self.panel = panel;
        let pixels = self.opacity.set(opacity);
        (Update { build, pixels }, wake)
    }

    pub fn view(&self) -> Option<El> {
        let (kind, (x, y)) = self.panel?;
        let style = Style::compiled();
        let neo = &style.styles.neo;
        let (accent, ink) = match kind {
            Kind::Degraded => (style.accents.amber, style.colors.yellow_text),
            Kind::Stopped => (style.accents.red, style.colors.loss),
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
    let stopped = kind == Kind::Stopped;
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

    #[test]
    fn fade_takes_150_ms_on_each_side_of_either_notice_and_then_stops() {
        let start = Instant::now();
        let ms = Duration::from_millis;
        for (kind, ends_at) in [(Kind::Degraded, 6_000), (Kind::Stopped, 10_000)] {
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
                        painter.update(Some(notice), reduced, start + ms(elapsed), || {
                            Some((0.0, 0.0))
                        });
                    assert_eq!(painter.opacity.get(), if reduced { 1.0 } else { expected });
                    assert_eq!(
                        next,
                        Some(if reduced { ms(ends_at - elapsed) } else { wake })
                    );
                }
                let (update, next) =
                    painter.update(Some(notice), reduced, notice.until, || Some((0.0, 0.0)));
                assert!(update.build);
                assert!(painter.view().is_none());
                assert_eq!(next, None);
            }
        }
    }

    #[test]
    fn nominal_position_is_centred_at_thirteen_percent_of_the_monitor() {
        let viewport = |width, height| Viewport {
            origin: (-2500.0, -160.0),
            size: Size { width, height },
        };
        assert_eq!(
            position(viewport(1920.0, 1080.0), [].into_iter()),
            Some((740.0, 140.0))
        );
        assert_eq!(
            position(viewport(2560.0, 1440.0), [].into_iter()),
            Some((1060.0, 187.0))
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
            Some((740.0, 166.0))
        );
    }
}
