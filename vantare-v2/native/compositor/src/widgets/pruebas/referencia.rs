//! Las mismas fotos que la captura del widget actual, con los mismos nombres,
//! para compararlas píxel a píxel. El lote es el que se le dio al programa
//! actual (`vantare-overlays --capture-batch`).
use std::collections::BTreeMap;
use std::path::{Path, PathBuf};

use serde::Deserialize;

use super::*;

#[derive(Deserialize)]
struct Pedido {
    widget: String,
    scene: String,
    output: PathBuf,
    until: usize,
    settings: Option<Settings>,
}

/// Solo si `VANTARE_FOTOS_WIDGET` es `<widget>=<lote.json>=<carpeta>`: deja cada
/// foto en `<carpeta>/<aspecto>/<foto>.png`. Con `VANTARE_SOLO`, solo las que
/// lleven ese texto en la ruta (`var-vantare-ampliado`, `delta-new-best`).
#[test]
#[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
fn referencia_en_png() {
    let Ok(pedido) = std::env::var("VANTARE_FOTOS_WIDGET") else {
        return;
    };
    let mut partes = pedido.splitn(3, '=');
    let (Some(nombre), Some(lote), Some(carpeta)) = (partes.next(), partes.next(), partes.next())
    else {
        panic!("VANTARE_FOTOS_WIDGET=<widget>=<lote.json>=<carpeta>");
    };
    let solo = std::env::var("VANTARE_SOLO").unwrap_or_default();
    let tipo = nombre.parse().expect("widget");
    let d = crate::widgets::definicion(tipo).expect("registrado");
    let pedidos: Vec<Pedido> =
        serde_json::from_slice(&std::fs::read(lote).expect("lote")).expect("lote");
    let lienzo = CapturaSoftware::nueva(Fuentes::Paquete).expect("WARP");
    let mut escenas: BTreeMap<String, Vec<Snapshot>> = BTreeMap::new();
    let mut hechas = 0;
    for p in pedidos.iter().filter(|p| p.widget == nombre) {
        if !p.output.to_string_lossy().contains(&solo) {
            continue;
        }
        let foto = p.output.file_name().expect("nombre");
        let aspecto = p
            .output
            .parent()
            .and_then(Path::file_name)
            .expect("aspecto");
        let archivo = Path::new(&p.scene).file_name().expect("escena");
        let clave = archivo.to_string_lossy().replace(".scene.json", "");
        let fotos = escenas
            .entry(clave)
            .or_insert_with_key(|clave| escena(clave));
        let ajustes = p
            .settings
            .clone()
            .unwrap_or_else(|| Settings::default_for(tipo));
        let mut widget = estrenar(d, &ajustes, Preferences::default());
        // Como el programa actual: el widget ve toda la secuencia en el mismo
        // instante y se captura cuando está quieto, sin destellos ni avisos. La
        // captura no sabe quitar capas: se dibuja solo lo último.
        let (ultima, antes) = fotos[..p.until].split_last().expect("al menos una foto");
        for foto in antes.iter().chain([ultima]) {
            widget.modelo(foto, en(0.0, 1.0));
        }
        let modelo = widget.modelo(ultima, en(10.0, 1.0));
        let lote = Escena::nueva(widget.receta(1.0).expect("receta").receta)
            .actualizar(&modelo, Instante(0.0), &lienzo.texto)
            .expect("maquetación");
        let (ancho, alto) = widget.tamano();
        let destino = Path::new(carpeta).join(aspecto);
        std::fs::create_dir_all(&destino).expect("carpeta");
        lienzo
            .capturar(
                &lote,
                Instante(30.0),
                (ancho.ceil() as u32, alto.ceil() as u32),
                &destino.join(foto),
            )
            .expect("captura");
        hechas += 1;
    }
    assert!(hechas > 0, "ninguna foto de {nombre} en el lote");
}
