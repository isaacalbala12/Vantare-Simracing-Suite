//! `--version` responde como los demás programas, sin abrir nada.
#![cfg(windows)]

use vantare_ipc::product::{CHANNEL, VERSION};

fn version(programa: &str) {
    let salida = std::process::Command::new(programa)
        .arg("--version")
        .env("VANTARE_SIN_GRAFICOS", "1")
        .output()
        .expect("programa");
    assert!(salida.status.success(), "{salida:?}");
    assert_eq!(
        String::from_utf8_lossy(&salida.stdout),
        format!("Vantare Native {VERSION} ({CHANNEL})\n")
    );
}

#[test]
fn version_con_el_texto_comun() {
    version(env!("CARGO_BIN_EXE_vantare-relativo"));
}

#[test]
fn version_del_motor_de_overlays() {
    version(env!("CARGO_BIN_EXE_vantare-motor-overlays"));
}
