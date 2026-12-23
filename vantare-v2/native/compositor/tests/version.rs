//! `--version` responde como los demás programas, sin abrir nada.
#![cfg(windows)]

use vantare_ipc::product::{CHANNEL, VERSION};

#[test]
fn version_con_el_texto_comun() {
    let salida = std::process::Command::new(env!("CARGO_BIN_EXE_vantare-relativo"))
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
