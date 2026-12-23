use std::path::{Path, PathBuf};
use vantare_compositor::{
    escena::capas::{
        CapaId, Dibujo, Efecto, Instante, Lote, Operacion, Parametro, ParametrosBrillo, Rect,
        Shader,
    },
    plataforma::CapturaSoftware,
};

fn main() -> Result<(), Box<dyn std::error::Error>> {
    let mut args = std::env::args_os().skip(1);
    let entrada = PathBuf::from(
        args.next()
            .ok_or("falta la ruta al lote inicial del Relative")?,
    );
    let salida = PathBuf::from(args.next().ok_or("falta la ruta del PNG")?);
    let brillo = match args.next() {
        None => false,
        Some(arg) if arg == "--brillo" => true,
        Some(_) => return Err("opción desconocida".into()),
    };
    let mut lote: Lote = serde_json::from_slice(&std::fs::read(entrada)?)?;
    let t = lote
        .operaciones
        .iter()
        .filter_map(|op| match op {
            Operacion::Animar { curva, .. } => Some(curva.inicio.0),
            _ => None,
        })
        .fold(0.0, f64::max)
        + 1.0;
    if brillo {
        let id = CapaId(u32::MAX);
        lote.operaciones.extend([
            Operacion::Crear {
                id,
                padre: None,
                orden: u32::MAX,
            },
            Operacion::Pintar {
                id,
                dibujos: vec![Dibujo::CapaD3d11 {
                    rect: Rect {
                        x: 8.0,
                        y: 105.0,
                        ancho: 402.0,
                        alto: 24.0,
                    },
                    efecto: Efecto {
                        shader: Shader::BrilloFila,
                        parametros: ParametrosBrillo {
                            intensidad: Parametro::Fijo(1.0),
                            centro: Parametro::Fijo(0.5),
                        },
                        entradas: Vec::new(),
                    },
                }],
            },
        ]);
    }
    let fuentes = Path::new(env!("CARGO_MANIFEST_DIR")).join("../ui/assets/fonts");
    CapturaSoftware::nueva(&fuentes)?.capturar(&lote, Instante(t), (420, 265), &salida)?;
    Ok(())
}
