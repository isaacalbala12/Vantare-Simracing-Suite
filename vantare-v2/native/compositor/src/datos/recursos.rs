//! Receta, sistema de diseño, contrato y fuentes, dentro del ejecutable.
use std::path::Path;

use crate::receta::{self, Carga};

const RECETA: &str = include_str!("relativo.receta.json");
const SISTEMA: &str = include_str!("../../sistemas/vantare.sistema.json");
const CONTRATO: &str = include_str!("../../modelos/relativo.modelo.json");
const FUENTES: [(&str, &[u8]); 9] = [
    ("Inter-400.ttf", include_bytes!("../../../ui/assets/fonts/Inter-400.ttf")),
    ("Inter-500.ttf", include_bytes!("../../../ui/assets/fonts/Inter-500.ttf")),
    ("Inter-600.ttf", include_bytes!("../../../ui/assets/fonts/Inter-600.ttf")),
    ("Inter-650.ttf", include_bytes!("../../../ui/assets/fonts/Inter-650.ttf")),
    ("Inter-700.ttf", include_bytes!("../../../ui/assets/fonts/Inter-700.ttf")),
    ("Inter-750.ttf", include_bytes!("../../../ui/assets/fonts/Inter-750.ttf")),
    ("Inter-800.ttf", include_bytes!("../../../ui/assets/fonts/Inter-800.ttf")),
    ("Rajdhani.ttf", include_bytes!("../../../ui/assets/fonts/Rajdhani.ttf")),
    ("SpaceMono.ttf", include_bytes!("../../../ui/assets/fonts/SpaceMono.ttf")),
];

pub fn receta() -> Result<Carga, String> {
    receta::cargar_con_fuentes(
        ("relativo.receta.json", RECETA),
        ("vantare.sistema.json", SISTEMA),
        ("relativo.modelo.json", CONTRATO),
        &["Inter", "Rajdhani", "Space Mono"],
    )
    .map_err(|errores| {
        errores
            .iter()
            .map(ToString::to_string)
            .collect::<Vec<_>>()
            .join("\n")
    })
}

/// `DirectWrite` del motor carga las fuentes de una carpeta: se vuelcan allí.
pub fn volcar_fuentes(carpeta: &Path) -> std::io::Result<()> {
    std::fs::create_dir_all(carpeta)?;
    for (nombre, bytes) in FUENTES {
        let destino = carpeta.join(nombre);
        if std::fs::metadata(&destino).map(|m| m.len()).ok() != Some(bytes.len() as u64) {
            std::fs::write(destino, bytes)?;
        }
    }
    Ok(())
}
