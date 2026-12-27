#![deny(unsafe_code)]
//! Shared installation reads and in-process mutations; GPUI only presents them.
pub mod args;
#[cfg(all(windows, feature = "parity-capture"))]
#[path = "../tooling/batch.rs"]
mod batch;
#[cfg(windows)]
mod command_line;
#[cfg(all(windows, feature = "ui"))]
mod controls;
pub mod engine;
#[cfg(all(windows, feature = "ui"))]
mod foreground;
pub mod model;
pub mod motion;
#[cfg(all(windows, feature = "write-engine"))]
pub mod motor;
#[cfg(all(windows, feature = "write-engine"))]
pub mod payload;
#[cfg(all(windows, feature = "ui"))]
mod screens;
#[cfg(all(windows, feature = "ui"))]
mod style;
#[cfg(all(windows, feature = "ui"))]
mod view;
#[cfg(all(windows, feature = "ui"))]
mod work;

pub const VERSION: &str = env!("VANTARE_INSTALLER_VERSION");
/// Canal del paquete que lleva este Setup/Uninstall; vacío sin build de canal.
pub const CHANNEL: &str = env!("VANTARE_INSTALLER_CHANNEL");
/// Etiqueta del canal en la ventana del Setup; una build sin canal no instala.
pub fn channel_label() -> &'static str {
    engine::product::for_channel(CHANNEL).map_or("sin canal", |product| product.label)
}
pub const QA: bool = cfg!(feature = "test-installer");

#[cfg(all(windows, feature = "write-engine"))]
pub fn entry(uninstall: bool) -> u8 {
    let mut args = match args::Args::from_process(uninstall) {
        Ok(args) => args,
        Err(error) => {
            eprintln!("{error}");
            return 1;
        }
    };
    if args.version {
        println!("Vantare Installer {VERSION}");
        return 0;
    }
    if uninstall && args.root.is_none() {
        args.root = std::env::current_exe()
            .ok()
            .and_then(|path| path.parent().map(std::path::Path::to_path_buf));
    }
    #[cfg(all(windows, feature = "parity-capture"))]
    if let Some(manifest) = &args.capture_batch {
        return match batch::run(manifest) {
            Ok(()) => 0,
            Err(error) => {
                eprintln!("{error}");
                1
            }
        };
    }
    #[cfg(all(windows, feature = "ui"))]
    if !args.silent {
        return match view::run(args) {
            Ok(code) => code,
            Err(error) => {
                eprintln!("{error}");
                1
            }
        };
    }
    match engine::headless(&args) {
        Ok(code) => code,
        Err(error) => {
            eprintln!("{error}");
            1
        }
    }
}
