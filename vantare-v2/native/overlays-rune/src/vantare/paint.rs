//! Vantare Rune primitives shared by its widgets; no source, persistence or window creation.
use super::Style;
use rune::{Align, Color, El, Family, LiveText, TextStyle, text};
pub const WHITE: Color = Color {
    r: 1.0,
    g: 1.0,
    b: 1.0,
    a: 1.0,
};
#[derive(Clone, Copy)]
pub enum Face {
    Body,
    Display,
    Mono,
}
pub fn font(
    s: &Style,
    face: Face,
    size: f32,
    height: f32,
    tracking: f32,
    weight: f32,
) -> TextStyle {
    // Nombres reales de los archivos incluidos: con otro nombre Rune cae a una
    // fuente del sistema. Las instancias de Inter ya llevan su peso (interno 400).
    let (family, weight) = match face {
        Face::Body => (
            crate::eficiencia::inter_family(weight.round() as u16),
            400.0,
        ),
        Face::Display => (super::DISPLAY_FAMILY, weight),
        Face::Mono => (s.fonts.mono_family, weight),
    };
    TextStyle {
        family: Family::Named(family),
        features: "'tnum' 1",
        line_height: height,
        tracking,
        ..TextStyle::new(size, weight)
    }
}
#[allow(clippy::too_many_arguments)] // A single text primitive mirrors the canonical painter.
pub fn label(
    s: &Style,
    value: &LiveText,
    key: impl Into<String>,
    width: f32,
    height: f32,
    face: Face,
    size: f32,
    weight: f32,
    ink: Color,
    align: Align,
) -> El {
    text(value.get().to_string())
        .key(key)
        .live_text(value)
        .font(font(s, face, size, height, 0.0, weight))
        .color(ink)
        .size(width, height)
        .align(align)
        .truncate_fade_width(0.0)
}
pub fn fixed(s: &Style, value: &str, height: f32, size: f32, ink: Color) -> El {
    text(value)
        .font(font(
            s,
            Face::Body,
            size,
            height,
            0.0,
            s.fonts.regular_weight,
        ))
        .color(ink)
        .h(height)
}
pub fn pill(s: &Style, value: &LiveText, key: impl Into<String>, fill: Color, ink: Color) -> El {
    text(value.get().to_string())
        .key(key)
        .live_text(value)
        .font(font(
            s,
            Face::Body,
            s.fonts.pill,
            s.geometry.pill_height,
            s.fonts.pill_tracking,
            s.fonts.pill_weight,
        ))
        .color(ink)
        .h(s.geometry.pill_height)
        .pl(s.geometry.pill_padding)
        .pr(s.geometry.pill_padding)
        .fill(fill)
        .radius(s.geometry.chip_radius)
}

#[cfg(test)]
mod tests {
    use super::*;

    /// Archivo de `FONTS` con el que Rune da forma al texto; `None` si es otro.
    fn resolved(style: TextStyle) -> Vec<Option<usize>> {
        let mut text = rune::text::TextSystem::new(super::super::FONTS, ("Inter", "Inter"));
        let layout = text.layout_rich("CARRERA LOT HAN 01:59", &[], style, 1.0, None);
        layout
            .lines()
            .flat_map(|line| {
                line.runs()
                    .map(|run| {
                        let data = run.font().data.data();
                        super::super::FONTS.iter().position(|font| *font == data)
                    })
                    .collect::<Vec<_>>()
            })
            .collect()
    }

    fn file(bytes: &[u8]) -> Option<usize> {
        super::super::FONTS.iter().position(|font| *font == bytes)
    }

    #[test]
    fn titles_are_shaped_with_the_bundled_rajdhani_never_a_fallback() {
        let s = Style::compiled();
        // El estilo canónico sigue nombrando la misma fuente que se incluye.
        assert!(super::super::DISPLAY_FAMILY.starts_with(s.fonts.display_family));
        let rajdhani = file(include_bytes!("../../../ui/assets/fonts/Rajdhani.ttf"));
        assert!(rajdhani.is_some());
        let title = font(&s, Face::Display, 12.0, 16.0, 1.6, 600.0);
        assert_eq!(resolved(title), vec![rajdhani], "títulos en Rajdhani");
    }

    #[test]
    fn body_and_mono_text_use_the_bundled_files_at_every_style_weight() {
        let s = Style::compiled();
        for (weight, bytes) in [
            (
                400.0,
                &include_bytes!("../../../ui/assets/fonts/Inter-400.ttf")[..],
            ),
            (
                600.0,
                &include_bytes!("../../../ui/assets/fonts/Inter-600.ttf")[..],
            ),
            (
                700.0,
                &include_bytes!("../../../ui/assets/fonts/Inter-700.ttf")[..],
            ),
            (
                750.0,
                &include_bytes!("../../../ui/assets/fonts/Inter-750.ttf")[..],
            ),
        ] {
            let body = font(&s, Face::Body, 12.0, 16.0, 0.0, weight);
            assert_eq!(resolved(body), vec![file(bytes)], "Inter {weight}");
        }
        for weight in [
            s.fonts.regular_weight,
            s.fonts.bold_weight,
            s.fonts.pill_weight,
        ] {
            let body = font(&s, Face::Body, 12.0, 16.0, 0.0, weight);
            assert!(resolved(body).iter().all(Option::is_some), "peso {weight}");
        }
        let mono = font(&s, Face::Mono, 12.0, 16.0, 0.0, 400.0);
        let space = file(include_bytes!("../../../ui/assets/fonts/SpaceMono.ttf"));
        assert_eq!(resolved(mono), vec![space]);
    }
}
