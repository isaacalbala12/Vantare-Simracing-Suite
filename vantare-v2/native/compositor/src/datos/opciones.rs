//! Argumentos, con la misma conducta que `vantare-overlays`.
use std::path::PathBuf;

pub const USO: &str = "uso: vantare-relativo [--demo] [--fuente pipe[:<nombre>]] [--layout <layout.json>] [--nucleo <vantare-core.exe>] [--control-stdin] [--start-hidden] [--producto] [--version]";

#[allow(clippy::struct_excessive_bools)]
#[derive(Debug, Default, PartialEq)]
pub struct Opciones {
    pub demo: bool,
    /// `None`: el nombre por defecto del usuario.
    pub tuberia: Option<String>,
    pub layout: Option<PathBuf>,
    pub nucleo: Option<PathBuf>,
    pub control_stdin: bool,
    pub start_hidden: bool,
    pub producto: bool,
}

pub fn leer(args: impl IntoIterator<Item = String>) -> Result<Opciones, String> {
    let mut o = Opciones::default();
    let mut vistos = Vec::new();
    let mut args = args.into_iter();
    while let Some(a) = args.next() {
        if vistos.contains(&a) {
            return Err(format!("argumento repetido: {a}"));
        }
        let mut valor = || {
            args.next()
                .filter(|v| !v.is_empty())
                .ok_or_else(|| format!("falta el valor de {a}"))
        };
        match a.as_str() {
            "--demo" => o.demo = true,
            "--control-stdin" => o.control_stdin = true,
            "--start-hidden" => o.start_hidden = true,
            "--producto" => o.producto = true,
            "--layout" => o.layout = Some(valor()?.into()),
            "--nucleo" => o.nucleo = Some(valor()?.into()),
            "--fuente" => {
                let v = valor()?;
                o.tuberia = match v.strip_prefix("pipe:") {
                    Some(nombre) if !nombre.is_empty() => Some(nombre.into()),
                    None if v == "pipe" => None,
                    _ => return Err("fuente inválida; usa pipe o pipe:<nombre>".into()),
                };
            }
            _ => return Err(format!("argumento desconocido: {a}")),
        }
        vistos.push(a);
    }
    if o.producto && (o.demo || o.nucleo.is_none()) {
        return Err("--producto exige --nucleo y no admite --demo".into());
    }
    Ok(o)
}
