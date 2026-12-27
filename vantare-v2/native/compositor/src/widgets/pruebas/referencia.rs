//! Las mismas fotos que la captura del widget actual, con los mismos nombres,
//! para compararlas píxel a píxel. El lote es el que se le dio al programa
//! actual (`vantare-overlays --capture-batch`).
use std::collections::BTreeMap;
use std::path::{Path, PathBuf};

use serde::Deserialize;

use vantare_domain::widget_settings::Kind;

use super::*;

#[derive(Deserialize)]
struct Pedido {
    widget: String,
    scene: String,
    output: PathBuf,
    until: usize,
    settings: Option<Settings>,
}

/// Una escena, o una secuencia o foto suelta de `ui/fixtures`.
fn fotos_de(archivo: &str) -> Vec<Snapshot> {
    if let Some(nombre) = archivo.strip_suffix(".scene.json") {
        return escena(nombre);
    }
    let ruta = Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("../ui/fixtures")
        .join(archivo);
    let texto = std::fs::read_to_string(&ruta).unwrap_or_else(|e| panic!("{archivo}: {e}"));
    let foto: serde_json::Value =
        serde_json::from_str(&texto).unwrap_or_else(|e| panic!("{archivo}: {e}"));
    let fotos = match foto {
        serde_json::Value::Array(fotos) => fotos,
        una => vec![una],
    };
    let cuadros: Vec<_> = fotos
        .into_iter()
        .map(|foto| serde_json::json!({ "caption": "", "snapshot": foto }))
        .collect();
    let escena = serde_json::json!({
        "label": archivo, "watchFor": "", "frameMs": 100, "frames": cuadros,
    })
    .to_string();
    fuente::fotos_de_escena(&escena).unwrap_or_else(|e| panic!("{archivo}: {e}"))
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
    // Los que solo enseñan un aviso que caduca, con él a la vista.
    let espera = match tipo {
        Kind::FastestLap | Kind::SessionAlerts => 0.8,
        _ => 10.0,
    };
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
        let fotos = escenas
            .entry(archivo.to_string_lossy().into_owned())
            .or_insert_with_key(|archivo| fotos_de(archivo));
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
        let modelo = widget.modelo(ultima, en(espera, 1.0));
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
