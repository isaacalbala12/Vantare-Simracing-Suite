//! `--capture-scene` como lo lanza el Hub: código y primera palabra de la salida
//! de errores. Dibuja por software: también con la gráfica prohibida.
#![cfg(windows)]
use std::path::Path;
use std::process::Command;

fn foto(carpeta: &Path, widget: &str, datos: bool) -> (Option<i32>, String) {
    let ejemplo = Path::new(env!("CARGO_MANIFEST_DIR")).join("../ui/fixtures/delta.snapshot.json");
    let mut orden = Command::new(env!("CARGO_BIN_EXE_vantare-motor-overlays"));
    orden
        .env("VANTARE_SIN_GRAFICOS", "1")
        .args(["--capture-scene", "--widget", widget, "--settings"])
        .arg(carpeta.join("ajustes.json"))
        .arg("--output")
        .arg(carpeta.join("foto.png"));
    if datos {
        orden.arg("--snapshot").arg(ejemplo);
    }
    let salida = orden.output().expect("programa");
    let texto = String::from_utf8_lossy(&salida.stderr).into_owned();
    (salida.status.code(), texto)
}

#[test]
fn contesta_como_espera_el_hub() {
    let carpeta = std::env::temp_dir().join(format!("vantare-orden-foto-{}", std::process::id()));
    std::fs::create_dir_all(&carpeta).expect("carpeta");
    std::fs::write(carpeta.join("ajustes.json"), "{}").expect("ajustes");

    let (codigo, texto) = foto(&carpeta, "delta", false);
    assert_eq!(
        (codigo, texto.split(' ').next()),
        (Some(3), Some("NO_DEMO"))
    );
    let (codigo, texto) = foto(&carpeta, "nada", true);
    assert_eq!(
        (codigo, texto.split(' ').next()),
        (Some(2), Some("INVALID_INPUT"))
    );
    assert_eq!(foto(&carpeta, "delta", true), (Some(0), "OK\n".into()));
    let (codigo, texto) = foto(&carpeta, "delta", true);
    assert_eq!(
        (codigo, texto.split(' ').next()),
        (Some(5), Some("CAPTURE_FAILED"))
    );
    assert_eq!(std::fs::read_dir(&carpeta).expect("carpeta").count(), 2);
    std::fs::remove_dir_all(&carpeta).expect("limpiar");
}
