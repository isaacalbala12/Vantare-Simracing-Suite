//! La receta validada y las fuentes, dentro del ejecutable.
use std::path::Path;

use super::diseno::diseno;
use super::modelo::Ajustes;
use crate::receta::{self, Carga};
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::relative::Settings;

pub(crate) const FUENTES: [(&str, &[u8]); 9] = [
    (
        "Inter-400.ttf",
        include_bytes!("../../../ui/assets/fonts/Inter-400.ttf"),
    ),
    (
        "Inter-500.ttf",
        include_bytes!("../../../ui/assets/fonts/Inter-500.ttf"),
    ),
    (
        "Inter-600.ttf",
        include_bytes!("../../../ui/assets/fonts/Inter-600.ttf"),
    ),
    (
        "Inter-650.ttf",
        include_bytes!("../../../ui/assets/fonts/Inter-650.ttf"),
    ),
    (
        "Inter-700.ttf",
        include_bytes!("../../../ui/assets/fonts/Inter-700.ttf"),
    ),
    (
        "Inter-750.ttf",
        include_bytes!("../../../ui/assets/fonts/Inter-750.ttf"),
    ),
    (
        "Inter-800.ttf",
        include_bytes!("../../../ui/assets/fonts/Inter-800.ttf"),
    ),
    (
        "Rajdhani.ttf",
        include_bytes!("../../../ui/assets/fonts/Rajdhani.ttf"),
    ),
    (
        "SpaceMono.ttf",
        include_bytes!("../../../ui/assets/fonts/SpaceMono.ttf"),
    ),
];

/// Receta con los ajustes de fábrica y tamaño natural.
pub fn receta() -> Result<Carga, String> {
    let fabrica = Ajustes::de(&Settings::default(), Preferences::default());
    receta_de(&fabrica, 1.0)
}

/// Receta del Relative para estos ajustes y este zoom, validada.
pub fn receta_de(ajustes: &Ajustes, zoom: f32) -> Result<Carga, String> {
    let d = diseno(ajustes, zoom);
    receta::cargar_con_fuentes(
        ("relativo.receta.json", &d.receta),
        ("vantare.sistema.json", &d.sistema),
        ("relativo.modelo.json", d.contrato),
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
