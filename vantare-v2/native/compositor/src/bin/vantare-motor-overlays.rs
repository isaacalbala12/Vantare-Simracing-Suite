//! `vantare-motor-overlays` (#3048): los widgets sobre el motor propio, una
//! ventana por widget. Todo está en `vantare_compositor::anfitrion`.
#![cfg_attr(windows, windows_subsystem = "windows")]

#[cfg(all(feature = "paquete", feature = "desarrollo-sin-derechos"))]
compile_error!("el paquete para usuarios no puede compilarse sin comprobación de derechos");

#[cfg(not(windows))]
fn main() {
    if vantare_ipc::product::print_version() {
        return;
    }
    eprintln!("vantare-motor-overlays requiere Windows");
}

#[cfg(windows)]
fn main() -> std::process::ExitCode {
    use vantare_compositor::anfitrion::{self, opciones};
    if vantare_ipc::product::print_version() {
        return std::process::ExitCode::SUCCESS;
    }
    let args: Vec<_> = std::env::args_os().skip(1).collect();
    // Antes que `VANTARE_SIN_GRAFICOS`: dibuja por software, sin tocar la gráfica.
    if args.first().is_some_and(|a| a == "--capture-scene") {
        return match anfitrion::foto::hacer(&args[1..]) {
            Ok(()) => {
                eprintln!("OK");
                std::process::ExitCode::SUCCESS
            }
            Err(fallo) => {
                eprintln!("{fallo}");
                fallo.codigo.into()
            }
        };
    }
    let opciones = match opciones::leer(std::env::args().skip(1)) {
        Ok(o) => o,
        Err(error) => {
            eprintln!("vantare-motor-overlays: {error}\n{}", opciones::USO);
            return 2.into();
        }
    };
    if std::env::var_os("VANTARE_SIN_GRAFICOS").is_some() {
        eprintln!("vantare-motor-overlays: VANTARE_SIN_GRAFICOS está activo; no se abre nada");
        return 3.into();
    }
    match anfitrion::ejecutar(&opciones) {
        Ok(()) => std::process::ExitCode::SUCCESS,
        Err(error) => {
            eprintln!("vantare-motor-overlays: {error}");
            std::process::ExitCode::FAILURE
        }
    }
}
