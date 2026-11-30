//! Captura P5 de la capa de grabación, en un lienzo transparente de monitor.
use crate::{
    capture::{self, Failure},
    recording_notice::{Notices, event_of},
    recording_notice_painter::{Painter, position},
    scene::Viewport,
};
use rune::{Env, Runtime, el};
use std::{
    ffi::OsString,
    path::PathBuf,
    sync::Arc,
    time::{Duration, Instant},
};
use vantare_domain::{DrivingSituation, geometry::Size};
use vantare_ipc::{Photo, RecordingEvent, RecordingEventState};

/// Se llama desde main después del mismo cinturón gráfico que --capture-scene.
pub fn run(args: &[OsString]) -> Result<(), Failure> {
    std::panic::catch_unwind(|| execute(args))
        .unwrap_or_else(|_| Err(Failure::capture("pánico al capturar el aviso")))
}

fn execute(args: &[OsString]) -> Result<(), Failure> {
    let [state, width, height, output] = args else {
        return Err(Failure::input(
            "--capture-notice degraded|stopped ancho alto salida.png",
        ));
    };
    let state = match state.to_str() {
        Some("degraded") => RecordingEventState::Degraded,
        Some("stopped") => RecordingEventState::Stopped,
        _ => return Err(Failure::input("estado: degraded/stopped")),
    };
    let side = |value: &OsString| {
        value
            .to_str()
            .and_then(|s| s.parse::<u32>().ok())
            .map(|px| px as f32)
            .ok_or_else(|| Failure::input("la resolución debe estar en píxeles enteros"))
    };
    let size = Size {
        width: side(width)?,
        height: side(height)?,
    };
    let pixels = capture::dimensions(size, 1.0)?;
    let output = PathBuf::from(output);
    if output.extension().is_none_or(|value| value != "png") {
        return Err(Failure::input("salida .png requerida"));
    }
    capture::check_output(&output)?;
    let mut runtime = prepare(state, size, Instant::now())?;
    let image = capture::render_runtime(&mut runtime, pixels)?;
    capture::publish_png(&output, pixels, &image)
}

fn prepare(
    state: RecordingEventState,
    size: Size,
    start: Instant,
) -> Result<Runtime<Painter>, Failure> {
    let viewport = Viewport {
        origin: (0.0, 0.0),
        size,
    };
    let at = position(viewport, std::iter::empty())
        .ok_or_else(|| Failure::input("el aviso no cabe en el lienzo"))?;
    let mut snapshot = vantare_ipc::source::fixed();
    snapshot.state.driving_situation = DrivingSituation::OnTrack;
    let mut photo = Photo::full(Arc::new(snapshot));
    photo.recording = Some(RecordingEvent {
        state,
        started_at_ms: 1,
    });
    let mut notices = Notices::new(true);
    notices.observe(event_of(&photo), &photo.snapshot, start);
    let now = start + Duration::from_millis(150);
    let mut painter = Painter::default();
    painter.update(notices.visible(now), false, now, || Some(at));
    let fonts = rune::text::TextSystem::new(crate::vantare::FONTS, ("Inter", "Inter"));
    let _families = rune::text::with_families("Inter", "Inter");
    let mut runtime = Runtime::with_text(
        painter,
        |painter, _| {
            el().w_full()
                .h_full()
                .child(painter.view().expect("aviso visible"))
        },
        (size.width, size.height),
        Env::new(true, 1.0),
        fonts,
    );
    runtime.transparent = true;
    runtime.set_srgb_blend(true);
    runtime.settle_all();
    runtime.frame(0.0);
    Ok(runtime)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn cpu_capture_contains_both_notice_variants_and_all_three_text_lines() {
        for (state, size, center) in [
            (
                RecordingEventState::Degraded,
                Size {
                    width: 1920.0,
                    height: 1080.0,
                },
                (960.0, 178.0),
            ),
            (
                RecordingEventState::Stopped,
                Size {
                    width: 2560.0,
                    height: 1440.0,
                },
                (1280.0, 225.0),
            ),
        ] {
            let runtime = prepare(state, size, Instant::now()).unwrap();
            assert_eq!(runtime.find("recording-notice"), Some(center));
            for part in ["label", "title", "detail"] {
                assert!(runtime.find(&format!("recording-notice-{part}")).is_some());
            }
            assert!(!runtime.instances.is_empty());
        }
    }
}
