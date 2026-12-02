//! Captura P5 de la capa de grabación, en un lienzo transparente de monitor.
use crate::{
    capture::{self, Failure},
    recording_notice::{Notices, event_of},
    recording_notice_painter::{Painter, position},
    scene::{Placement, Viewport},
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
            "--capture-notice degraded|stopped|not-started ancho alto salida.png",
        ));
    };
    let state = state
        .to_str()
        .and_then(state_of)
        .ok_or_else(|| Failure::input("estado: degraded/stopped/not-started"))?;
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
    if !is_png(&output) {
        return Err(Failure::input("salida .png requerida"));
    }
    capture::check_output(&output)?;
    let mut runtime = prepare(state, size, Instant::now())?;
    let image = capture::render_runtime(&mut runtime, pixels)?;
    capture::publish_png(&output, pixels, &image)
}

/// La extensión no distingue mayúsculas: `.PNG` y `.Png` valen.
fn is_png(path: &std::path::Path) -> bool {
    path.extension()
        .is_some_and(|value| value.eq_ignore_ascii_case("png"))
}

fn prepare(
    state: RecordingEventState,
    size: Size,
    start: Instant,
) -> Result<Runtime<Painter>, Failure> {
    prepare_with(state, size, start, &[])
}

fn state_of(name: &str) -> Option<RecordingEventState> {
    match name {
        "degraded" => Some(RecordingEventState::Degraded),
        "stopped" => Some(RecordingEventState::Stopped),
        "not-started" => Some(RecordingEventState::NotStarted),
        _ => None,
    }
}

/// `obstacles`: widgets (Banderas, Avisos de sesión) que empujan el aviso.
fn prepare_with(
    state: RecordingEventState,
    size: Size,
    start: Instant,
    obstacles: &[Placement],
) -> Result<Runtime<Painter>, Failure> {
    let viewport = Viewport {
        origin: (0.0, 0.0),
        size,
    };
    let at = position(viewport, obstacles.iter().copied())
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
    // El fundido de entrada cuenta desde la primera pintura: se empieza en `start`.
    painter.update(notices.visible(start), false, start, || Some(at));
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
    use rune::render::cpu_boot::{CpuPainter, Scene, Target};

    #[test]
    fn cpu_capture_paints_the_panel_and_status_accent_over_transparency() {
        let mut cpu = CpuPainter::new(1);
        for (state, (width, height), (left, top), accent) in [
            (
                RecordingEventState::Degraded,
                (1920, 1080),
                (740, 140),
                [0xf5_u8, 0x9e, 0x0b, 0xff],
            ),
            (
                RecordingEventState::Stopped,
                (2560, 1440),
                (1060, 187),
                [0xe1, 0x4a, 0x54, 0xff],
            ),
            (
                RecordingEventState::NotStarted,
                (1280, 720),
                (420, 94),
                [0xe1, 0x4a, 0x54, 0xff],
            ),
        ] {
            let size = Size {
                width: width as f32,
                height: height as f32,
            };
            let mut runtime = prepare(state, size, Instant::now()).unwrap();
            assert_eq!(
                runtime.find("recording-notice"),
                Some(((left + 220) as f32, (top + 38) as f32))
            );
            // Cada texto existe y cabe en una línea dentro del panel.
            for part in ["label", "title", "detail"] {
                let key = format!("recording-notice-{part}");
                let ([x, _, text_width, text_height], _) = runtime.presented(&key).unwrap();
                assert!(
                    x + text_width <= (left + 440 - 16) as f32 && text_height < 32.0,
                    "{state:?} {part}: {x}+{text_width}x{text_height}"
                );
            }

            // Rune consume las mismas instancias que Offscreen y escribe BGRA premultiplicado.
            cpu.fill_masks(&mut runtime.text.atlas);
            let scene = Scene::new(
                &runtime.instances,
                &runtime.text.atlas,
                &runtime.images,
                (width, height),
                runtime.clear_color(),
            )
            .srgb_blend(runtime.srgb_blend());
            let mut pixels = vec![0; (width * height * 4) as usize];
            cpu.paint(&scene, &mut Target::new(&mut pixels, width, height))
                .expect("pintura CPU del aviso");
            let pixel = |x, y| -> [u8; 4] {
                let i = ((y * width + x) * 4) as usize;
                let [b, g, r, a] = pixels[i..i + 4].try_into().unwrap();
                [r, g, b, a]
            };
            assert!(pixel(left + 220, top + 38)[3] > 230, "{state:?}: panel");
            assert_eq!(pixel(0, 0), [0; 4], "{state:?}: fondo");
            let edge = pixel(left + 2, top + 38);
            assert!(
                edge.iter()
                    .zip(accent)
                    .all(|(&got, want)| got.abs_diff(want) <= 2),
                "{state:?}: borde {edge:?}, esperado {accent:?}"
            );
        }
    }

    #[test]
    fn not_started_is_accepted_by_name_and_paints_the_same_accent_and_icon_as_stopped() {
        assert_eq!(
            state_of("not-started"),
            Some(RecordingEventState::NotStarted)
        );
        assert_eq!(state_of("notStarted"), None);
        let accent_and_icon = |state| {
            // Un pintor por imagen: reutilizado, solo repinta lo que cambia.
            let mut cpu = CpuPainter::new(1);
            let size = Size {
                width: 1920.0,
                height: 1080.0,
            };
            let mut runtime = prepare(state, size, Instant::now()).unwrap();
            cpu.fill_masks(&mut runtime.text.atlas);
            let scene = Scene::new(
                &runtime.instances,
                &runtime.text.atlas,
                &runtime.images,
                (1920, 1080),
                runtime.clear_color(),
            )
            .srgb_blend(runtime.srgb_blend());
            let mut pixels = vec![0; 1920 * 1080 * 4];
            cpu.paint(&scene, &mut Target::new(&mut pixels, 1920, 1080))
                .expect("pintura CPU del aviso");
            // Franja izquierda del panel (740, 140): borde de color e icono.
            (140..216)
                .flat_map(|y| pixels[(y * 1920 + 740) * 4..(y * 1920 + 806) * 4].to_vec())
                .collect::<Vec<u8>>()
        };
        assert_eq!(
            accent_and_icon(RecordingEventState::NotStarted),
            accent_and_icon(RecordingEventState::Stopped)
        );
    }

    #[test]
    fn cpu_capture_with_small_scale_moves_below_stacked_obstacles() {
        let size = Size {
            width: 320.0,
            height: 240.0,
        };
        let scale = 320.0 / 440.0;
        let obstacle = |y, height| Placement {
            x: 0.0,
            y,
            size: Size {
                width: 320.0,
                height,
            },
            opacity: 1.0,
        };
        let obstacles = [obstacle(0.0, 100.0), obstacle(108.0, 40.0)];
        for state in [
            RecordingEventState::Stopped,
            RecordingEventState::NotStarted,
        ] {
            let runtime = prepare_with(state, size, Instant::now(), &obstacles).unwrap();
            let ([x, y, width, height], _) = runtime.presented("recording-notice").unwrap();
            let close = |got: f32, expected: f32| {
                assert!((got - expected).abs() < 0.01, "{got} en vez de {expected}");
            };
            close(width, 440.0 * scale);
            close(height, 76.0 * scale);
            close(x, 0.0);
            // Debajo de la última pila de obstáculos más el hueco de 8 px.
            close(y, 148.0 + 8.0);
            assert!(y + height <= size.height);
        }
    }

    #[test]
    fn output_extension_png_ignores_case_and_rejects_others() {
        for ok in ["a.png", "a.PNG", "a.Png"] {
            assert!(is_png(std::path::Path::new(ok)), "{ok}");
        }
        for bad in ["a.jpg", "a.png.txt", "a", "a.pn", ".png"] {
            assert!(!is_png(std::path::Path::new(bad)), "{bad}");
        }
    }

    #[test]
    fn cpu_capture_scales_panel_and_text_to_fit_narrow_or_short_monitors() {
        for (size, scale) in [
            (
                Size {
                    width: 320.0,
                    height: 240.0,
                },
                320.0 / 440.0,
            ),
            (
                Size {
                    width: 800.0,
                    height: 60.0,
                },
                60.0 / 76.0,
            ),
        ] {
            let runtime = prepare(RecordingEventState::Stopped, size, Instant::now()).unwrap();
            let ([x, y, width, height], _) = runtime.presented("recording-notice").unwrap();
            let close = |got: f32, expected: f32| {
                assert!((got - expected).abs() < 0.01, "{got} en vez de {expected}");
            };
            close(width, 440.0 * scale);
            close(height, 76.0 * scale);
            // x se redondea a píxel entero: el centro cae a medio píxel como mucho.
            assert!((x + width * 0.5 - size.width * 0.5).abs() <= 0.5);
            assert_eq!(x, x.round());
            close(y, (size.height * 0.13).round().min(size.height - height));
            let elements = runtime.elements();
            for part in ["label", "title", "detail"] {
                let key = format!("recording-notice-{part}");
                let text = elements
                    .iter()
                    .find(|e| e.key.as_deref() == Some(&key))
                    .unwrap();
                close(text.scale, scale);
                assert!(text.rect[0] + text.rect[2] <= size.width);
            }
        }
    }

    /// Volcado de PNG con el render CPU (sin ventana ni GPU) para comparar
    /// antes/después a mano. Uso: VANTARE_DUMP_DIR=<carpeta> cargo test --lib
    /// dump_notice_pngs -- --ignored
    #[test]
    #[ignore = "genera PNG a mano; necesita VANTARE_DUMP_DIR"]
    #[allow(clippy::type_complexity)]
    fn dump_notice_pngs() {
        use RecordingEventState::{Degraded, NotStarted, Stopped};
        let Some(dir) = std::env::var_os("VANTARE_DUMP_DIR") else {
            return;
        };
        let dir = PathBuf::from(dir);
        std::fs::create_dir_all(&dir).unwrap();
        let obstacle = |y, height| Placement {
            x: 0.0,
            y,
            size: Size {
                width: 320.0,
                height,
            },
            opacity: 1.0,
        };
        let stacked = vec![obstacle(0.0, 100.0), obstacle(108.0, 40.0)];
        // (nombre, ancho, alto, obstáculos, pasos (ms, aviso que llega), foto en ms)
        type Step = (u64, Option<RecordingEventState>);
        let still = |name, w, h, obstacles, state| {
            (
                name,
                w,
                h,
                obstacles,
                vec![(0, Some(state)), (150, None)],
                150,
            )
        };
        let cases: Vec<(&str, f32, f32, Vec<Placement>, Vec<Step>, u64)> = vec![
            still("c-1920x1080-t150", 1920.0, 1080.0, vec![], NotStarted),
            still("c-1280x720-t150", 1280.0, 720.0, vec![], NotStarted),
            still("b-1280x720-t150", 1280.0, 720.0, vec![], Stopped),
            still(
                "c-320x240-obstaculos-t150",
                320.0,
                240.0,
                stacked.clone(),
                NotStarted,
            ),
            (
                "a-1920x1080-t75",
                1920.0,
                1080.0,
                vec![],
                vec![(0, Some(Degraded)), (75, None)],
                75,
            ),
            (
                "a-1920x1080-t150",
                1920.0,
                1080.0,
                vec![],
                vec![(0, Some(Degraded)), (150, None)],
                150,
            ),
            (
                "b-1920x1080-t150",
                1920.0,
                1080.0,
                vec![],
                vec![(0, Some(Stopped)), (150, None)],
                150,
            ),
            (
                "b-320x240-obstaculos-t150",
                320.0,
                240.0,
                stacked.clone(),
                vec![(0, Some(Stopped)), (150, None)],
                150,
            ),
            (
                "a-320x240-obstaculos-t150",
                320.0,
                240.0,
                stacked,
                vec![(0, Some(Degraded)), (150, None)],
                150,
            ),
            (
                "b-1921x1080-t150",
                1921.0,
                1080.0,
                vec![],
                vec![(0, Some(Stopped)), (150, None)],
                150,
            ),
            (
                "b-801x60-t150",
                801.0,
                60.0,
                vec![],
                vec![(0, Some(Stopped)), (150, None)],
                150,
            ),
            (
                "ab-1920x1080-t2075",
                1920.0,
                1080.0,
                vec![],
                vec![
                    (0, Some(Degraded)),
                    (150, None),
                    (2000, Some(Stopped)),
                    (2075, None),
                ],
                2075,
            ),
        ];
        for (name, w, h, obstacles, steps, _shot) in cases {
            // Un pintor por imagen: reutilizado, solo repinta lo que cambia.
            let mut cpu = CpuPainter::new(1);
            let size = Size {
                width: w,
                height: h,
            };
            let (width, height) = (w as u32, h as u32);
            let viewport = Viewport {
                origin: (0.0, 0.0),
                size,
            };
            let start = Instant::now();
            let mut notices = Notices::new(true);
            let mut painter = Painter::default();
            let recording = 1;
            for (ms, arrives) in steps {
                let now = start + Duration::from_millis(ms);
                if let Some(state) = arrives {
                    let mut snapshot = vantare_ipc::source::fixed();
                    snapshot.state.driving_situation = DrivingSituation::OnTrack;
                    let mut photo = Photo::full(Arc::new(snapshot));
                    photo.recording = Some(RecordingEvent {
                        state,
                        started_at_ms: recording,
                    });
                    notices.observe(event_of(&photo), &photo.snapshot, now);
                }
                painter.update(notices.visible(now), false, now, || {
                    position(viewport, obstacles.iter().copied())
                });
            }
            let fonts = rune::text::TextSystem::new(crate::vantare::FONTS, ("Inter", "Inter"));
            let _families = rune::text::with_families("Inter", "Inter");
            let mut runtime = Runtime::with_text(
                painter,
                |painter, _| {
                    el().w_full()
                        .h_full()
                        .child(painter.view().expect("aviso visible"))
                },
                (w, h),
                Env::new(true, 1.0),
                fonts,
            );
            runtime.transparent = true;
            runtime.set_srgb_blend(true);
            runtime.settle_all();
            runtime.frame(0.0);
            cpu.fill_masks(&mut runtime.text.atlas);
            let scene = Scene::new(
                &runtime.instances,
                &runtime.text.atlas,
                &runtime.images,
                (width, height),
                runtime.clear_color(),
            )
            .srgb_blend(runtime.srgb_blend());
            let mut pixels = vec![0; (width * height * 4) as usize];
            cpu.paint(&scene, &mut Target::new(&mut pixels, width, height))
                .unwrap();
            for px in pixels.as_chunks_mut::<4>().0 {
                px.swap(0, 2);
            }
            rune::render::write_png(&dir.join(format!("{name}.png")), width, height, &pixels)
                .unwrap();
        }
    }
}
