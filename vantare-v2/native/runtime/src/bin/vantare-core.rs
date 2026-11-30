#![cfg_attr(windows, windows_subsystem = "windows")]
//! Núcleo de Vantare sin UI: lee un simulador (o reproduce una captura) y sirve
//! la foto actual a los overlays por un named pipe.
//!
//! Termina ordenadamente con Ctrl+C, Ctrl+Break, cerrar la consola o al llegar
//! su stdin a EOF (así lo pide el launcher `vantare`). Con stdin cerrado o nulo
//! desde el principio, termina nada más arrancar.
//!
//! `vantare-core (--replay <fixture.bin|corpus.tar.gz> [--build <versión>] [--velocidad 1.0] | --live) [--simulator lmu|acc] [--pipe <nombre>]`

const USAGE: &str = "uso: vantare-core (--replay <fixture.bin|corpus.tar.gz> [--build <versión de LMU>] \
                     [--velocidad 1.0] | --live) [--simulator lmu|acc] [--pipe <nombre>] [--recording <JSONL>] [--series-dir <DIR>] [--engineer-image <EXE>]";

#[derive(Debug, PartialEq)]
enum Input {
    Replay {
        path: String,
        build: Option<String>,
        speed: f64,
    },
    Live,
}

#[derive(Debug, PartialEq)]
struct Args {
    input: Input,
    pipe: Option<String>,
    simulator: String,
    recording: Option<std::path::PathBuf>,
    series_dir: Option<std::path::PathBuf>,
    engineer_image: Option<std::path::PathBuf>,
    managed_rights: bool,
}

fn parse(args: &[String]) -> Result<Args, String> {
    let (mut replay, mut live) = (None, false);
    let (mut build, mut speed, mut pipe) = (None, None, None);
    let mut simulator = "lmu".to_owned();
    let (mut recording, mut engineer_image) = (None, None);
    let mut series_dir = None;
    let mut managed_rights = false;
    let mut args = args.iter();
    while let Some(flag) = args.next() {
        let mut value = || {
            args.next()
                .cloned()
                .ok_or_else(|| format!("{flag} necesita un valor"))
        };
        match flag.as_str() {
            "--replay" => replay = Some(value()?),
            "--live" => live = true,
            "--build" => build = Some(value()?),
            "--velocidad" => {
                let text = value()?;
                speed = Some(
                    text.parse::<f64>()
                        .ok()
                        .filter(|speed| speed.is_finite() && *speed > 0.0 && *speed <= 1000.0)
                        .ok_or_else(|| format!("velocidad no válida: {text}"))?,
                );
            }
            "--pipe" => pipe = Some(value()?),
            "--series-dir" if series_dir.is_none() => {
                let dir = value()?;
                if dir.is_empty() || dir.starts_with("--") {
                    return Err("--series-dir necesita un directorio".into());
                }
                series_dir = Some(dir.into());
            }
            "--recording" => recording = Some(value()?.into()),
            "--engineer-image" => engineer_image = Some(value()?.into()),
            "--managed-rights" if !managed_rights => managed_rights = true,
            "--simulator" => simulator = value()?,
            other => return Err(format!("argumento desconocido: {other}")),
        }
    }
    if !matches!(simulator.as_str(), "lmu" | "acc") {
        return Err("--simulator debe ser lmu o acc".into());
    }
    if simulator == "acc" && build.is_some() {
        return Err("ACC obtiene la versión de la captura; --build es solo de LMU".into());
    }
    let input = match (replay, live) {
        (Some(path), false) => Input::Replay {
            path,
            build,
            speed: speed.unwrap_or(1.0),
        },
        (None, true) if build.is_none() && speed.is_none() => Input::Live,
        (None, true) => return Err("--build y --velocidad son de --replay".into()),
        _ => return Err("indica exactamente uno de --replay o --live".into()),
    };
    Ok(Args {
        input,
        pipe,
        simulator,
        recording,
        series_dir,
        engineer_image,
        managed_rights,
    })
}

use std::io::Write;
use vantare_ipc::product;

#[cfg(all(any(windows, unix), not(feature = "paint-stats")))]
fn main() -> std::process::ExitCode {
    application_main()
}

#[cfg(all(any(windows, unix), feature = "paint-stats"))]
fn main() -> std::process::ExitCode {
    #[cfg(feature = "paint-stats")]
    {
        if std::env::args().skip(1).eq(["--measurement-info"]) {
            let features: Vec<_> = env!("VANTARE_MEASUREMENT_FEATURES")
                .split(',')
                .filter(|v| !v.is_empty())
                .collect();
            println!(
                "{}",
                serde_json::json!({"sha":env!("VANTARE_MEASUREMENT_SHA"), "dirty":env!("VANTARE_MEASUREMENT_DIRTY")=="true", "profile":env!("VANTARE_MEASUREMENT_PROFILE"),
                "opt_level":env!("VANTARE_MEASUREMENT_OPT_LEVEL"), "debug":env!("VANTARE_MEASUREMENT_DEBUG"), "features":features,
                "release_options":"Cargo distribution defaults: opt-level=3, lto=false, codegen-units=16; no measurement override"})
            );
            return std::process::ExitCode::SUCCESS;
        }
        vantare_runtime::profiling::initialize_trace();
    }
    let result = application_main();
    #[cfg(feature = "paint-stats")]
    if let Err(error) = vantare_runtime::profiling::flush() {
        let _written = writeln!(std::io::stderr(), "measurement trace: {error}");
        return std::process::ExitCode::FAILURE;
    }
    result
}

#[cfg(any(windows, unix))]
fn application_main() -> std::process::ExitCode {
    use std::process::ExitCode;
    #[cfg(feature = "qa-e2e")]
    match vantare_ipc::qa::startup() {
        Ok(true) => return ExitCode::SUCCESS,
        Err(_) => return ExitCode::FAILURE,
        Ok(false) => {}
    }
    vantare_services::diagnostics::install_panic_hook("vantare-core");

    if product::print_version() {
        return ExitCode::SUCCESS;
    }

    let args: Vec<String> = std::env::args().skip(1).collect();
    match parse(&args) {
        Err(message) => {
            let _written = writeln!(std::io::stderr(), "{message}\n{USAGE}");
            ExitCode::from(2)
        }
        Ok(args) => match run(args) {
            Ok(()) => ExitCode::SUCCESS,
            Err(error) => {
                let _written = writeln!(std::io::stderr(), "vantare-core: {error}");
                ExitCode::FAILURE
            }
        },
    }
}

#[cfg(windows)]
fn run(args: Args) -> Result<(), Box<dyn std::error::Error>> {
    use std::path::Path;
    use std::time::{SystemTime, UNIX_EPOCH};

    use vantare_domain::Adapter;
    use vantare_runtime::adapter::{Acc, Lmu, open_acc_replay, open_replay};
    use vantare_runtime::{service, shutdown};

    let stop = shutdown::install()?;
    let rights_nonce = if args.managed_rights {
        let bootstrap: vantare_ipc::control::Bootstrap =
            vantare_ipc::control::read(&mut std::io::stdin().lock())?;
        if bootstrap.nonce.len() != 64
            || !bootstrap
                .nonce
                .bytes()
                .all(|byte| byte.is_ascii_hexdigit() && !byte.is_ascii_uppercase())
        {
            return Err("bootstrap de derechos inválido".into());
        }
        Some(bootstrap.nonce)
    } else {
        None
    };
    // Contrato con el launcher: pide el cierre cerrando el stdin del núcleo, que
    // debe terminar al llegar a EOF. Lanzado a mano en una terminal, no llega EOF.
    std::thread::spawn(|| {
        let _ = std::io::copy(&mut std::io::stdin(), &mut std::io::sink());
        shutdown::request();
    });
    let pipe = match args.pipe {
        Some(pipe) => pipe,
        None => vantare_ipc::default_pipe_name()?,
    };
    // Época nueva en cada arranque: los milisegundos de reloj de pared crecen
    // entre arranques, y los overlays reconstruyen su estado al verla cambiar.
    let epoch = u64::try_from(SystemTime::now().duration_since(UNIX_EPOCH)?.as_millis())?;
    let (mut adapter, speed): (Box<dyn Adapter>, f64) = match args.input {
        Input::Live => {
            let live: Box<dyn Adapter> = if args.simulator == "acc" {
                Box::new(Acc::new())
            } else {
                Box::new(Lmu::new())
            };
            (live, 1.0)
        }
        Input::Replay { path, build, speed } => {
            let replay: Box<dyn Adapter> = if args.simulator == "acc" {
                Box::new(open_acc_replay(Path::new(&path))?)
            } else {
                Box::new(open_replay(Path::new(&path), build.as_deref())?)
            };
            (replay, speed)
        }
    };
    #[cfg(feature = "qa-e2e")]
    {
        adapter = Box::new(vantare_runtime::qa::Fixture::wrap(adapter));
    }
    let image = args
        .engineer_image
        .unwrap_or(std::env::current_exe()?.with_file_name("vantare-engineer.exe"));
    service::run_controlled(
        adapter.as_mut(),
        &pipe,
        epoch,
        speed,
        stop,
        service::Options {
            recording: args.recording.as_deref(),
            series_dir: args.series_dir.as_deref(),
            engineer_image: image,
            rights_nonce,
        },
    )?;
    Ok(())
}

#[cfg(unix)]
fn run(args: Args) -> Result<(), Box<dyn std::error::Error>> {
    use std::path::Path;
    use std::sync::Arc;
    use std::sync::atomic::{AtomicBool, Ordering};
    use std::thread;
    use std::time::{SystemTime, UNIX_EPOCH};

    use vantare_domain::Adapter;
    use vantare_ipc::Publisher;
    use vantare_runtime::adapter::{open_acc_replay, open_replay};
    use vantare_runtime::core::Core;
    use vantare_runtime::flows::host::{EventHost, pipe_name as events_pipe_name};

    if args.managed_rights {
        return Err("--managed-rights solo está disponible en Windows".into());
    }
    let Input::Replay { path, build, speed } = args.input else {
        return Err("la telemetría live solo está disponible en Windows".into());
    };
    let mut adapter: Box<dyn Adapter> = if args.simulator == "acc" {
        Box::new(open_acc_replay(Path::new(&path))?)
    } else {
        Box::new(open_replay(Path::new(&path), build.as_deref())?)
    };
    let pipe = match args.pipe {
        Some(pipe) => pipe,
        None => vantare_ipc::default_pipe_name()?,
    };
    let epoch = u64::try_from(SystemTime::now().duration_since(UNIX_EPOCH)?.as_millis())?;
    let image = args
        .engineer_image
        .unwrap_or(std::env::current_exe()?.with_file_name("vantare-engineer"));
    let mut events = EventHost::start(
        &events_pipe_name(&pipe),
        epoch,
        args.recording.as_deref(),
        move |peer| peer.is_image(&image),
    )?;
    let mut core = Core::with_event_base(events.base())?;
    let mut publisher = Publisher::new(&pipe, |_| true)?;
    let demand = publisher.demand_source();
    let stop = Arc::new(AtomicBool::new(false));
    let stop_on_eof = Arc::clone(&stop);
    thread::spawn(move || {
        let _ = std::io::copy(&mut std::io::stdin(), &mut std::io::sink());
        stop_on_eof.store(true, Ordering::Release);
    });

    let recording = vantare_runtime::service::SeriesRecording::start(
        &mut core,
        args.series_dir.as_deref(),
        epoch,
        vantare_runtime::service::storage_helper_path,
    );
    vantare_runtime::service::drive_core_recorded(
        &mut core,
        adapter.as_mut(),
        speed,
        &stop,
        Some(&demand),
        recording,
        |core, notice| {
            let snapshot = core.snapshot();
            events.publish(Arc::clone(&snapshot), core.events());
            publisher.set_recording_event(notice);
            publisher.publish(snapshot)
        },
    )?;
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    fn parsed(list: &[&str]) -> Result<Args, String> {
        let args: Vec<String> = list.iter().map(|s| (*s).into()).collect();
        parse(&args)
    }

    #[test]
    fn replay_and_live_are_exclusive_and_options_belong_to_their_mode() {
        assert_eq!(
            parsed(&["--replay", "c.tar.gz"]).unwrap().input,
            Input::Replay {
                path: "c.tar.gz".into(),
                build: None,
                speed: 1.0
            }
        );
        let full = parsed(&[
            "--pipe",
            "p",
            "--replay",
            "f.bin",
            "--build",
            "1.3.0.0",
            "--velocidad",
            "2.5",
        ])
        .unwrap();
        assert_eq!(full.pipe.as_deref(), Some("p"));
        assert_eq!(
            full.input,
            Input::Replay {
                path: "f.bin".into(),
                build: Some("1.3.0.0".into()),
                speed: 2.5
            }
        );
        assert_eq!(parsed(&["--live"]).unwrap().input, Input::Live);
        for bad in [
            &[][..],
            &["--live", "--replay", "x"],
            &["--live", "--velocidad", "2"],
            &["--live", "--build", "1.3.0.0"],
            &["--replay"],
            &["--replay", "x", "--velocidad", "0"],
            &["--replay", "x", "--velocidad", "-1"],
            &["--replay", "x", "--velocidad", "nan"],
            &["--replay", "x", "--velocidad", "mucho"],
            &["--replay", "x", "--rapido"],
        ] {
            assert!(parsed(bad).is_err(), "{bad:?}");
        }
    }

    #[test]
    fn simulator_selection_preserves_lmu_default_and_acc_reads_its_own_version() {
        assert_eq!(parsed(&["--live"]).expect("LMU").simulator, "lmu");
        for mode in [&["--live"][..], &["--replay", "acc.tar.gz"]] {
            let mut args = vec!["--simulator", "acc"];
            args.extend(mode);
            assert_eq!(parsed(&args).expect("ACC").simulator, "acc");
        }
        assert!(parsed(&["--live", "--simulator", "unknown"]).is_err());
        assert!(
            parsed(&[
                "--replay",
                "acc.tar.gz",
                "--simulator",
                "acc",
                "--build",
                "1.7"
            ])
            .is_err()
        );
    }
}

#[cfg(test)]
mod series_args_tests {
    use super::*;
    #[test]
    fn series_directory_is_optional_and_valid_for_both_sources() {
        for source in [vec!["--live"], vec!["--replay", "fixture.bin"]] {
            let args: Vec<String> = source.iter().map(|v| (*v).into()).collect();
            assert!(parse(&args).unwrap().series_dir.is_none());
            let mut args = args;
            args.extend(["--series-dir".into(), "recordings".into()]);
            assert_eq!(parse(&args).unwrap().series_dir, Some("recordings".into()));
            args.push("--series-dir".into());
            assert!(parse(&args).is_err());
            args.push("other".into());
            assert!(parse(&args).is_err());
        }
        assert!(parse(&["--live".into(), "--series-dir".into()]).is_err());
        assert!(
            parse(&[
                "--live".into(),
                "--series-dir".into(),
                "--pipe".into(),
                "p".into()
            ])
            .is_err()
        );
    }
}
