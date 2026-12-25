//! Argumentos: los de `vantare-relativo` y `--widgets`.
use vantare_domain::widget_settings::Kind;

use crate::datos::opciones::{self, Opciones as Comunes};
use crate::widgets;

pub const USO: &str = "uso: vantare-motor-overlays [--widgets <a,b,c>] [--demo] [--fuente pipe[:<nombre>]] [--layout <layout.json>] [--nucleo <vantare-core.exe>] [--control-stdin] [--start-hidden] [--producto] [--obs] [--version] | --capture-scene --widget <tipo> --settings <ajustes.json> --snapshot <foto.json> --output <foto.png> [--scale 1|1.25|1.5] [--completo true|false]";

#[derive(Debug, PartialEq)]
pub struct Opciones {
    pub comunes: Comunes,
    /// Los que pinta este programa; sin `--widgets`, todos los que hay.
    pub widgets: Vec<Kind>,
    /// Todos en una sola ventana, la que captura OBS.
    pub obs: bool,
}

pub fn leer(args: impl IntoIterator<Item = String>) -> Result<Opciones, String> {
    let mut elegidos: Option<Vec<Kind>> = None;
    let mut resto = Vec::new();
    let mut obs = false;
    let mut args = args.into_iter();
    while let Some(a) = args.next() {
        if a == "--obs" {
            if std::mem::replace(&mut obs, true) {
                return Err("argumento repetido: --obs".into());
            }
            continue;
        }
        if a != "--widgets" {
            resto.push(a);
            continue;
        }
        if elegidos.is_some() {
            return Err("argumento repetido: --widgets".into());
        }
        let lista = args.next().ok_or("falta el valor de --widgets")?;
        let mut tipos = Vec::new();
        for nombre in lista.split(',').map(str::trim) {
            let tipo: Kind = nombre
                .parse()
                .map_err(|()| format!("no existe el widget «{nombre}»"))?;
            if widgets::definicion(tipo).is_none() {
                return Err(format!("el motor todavía no tiene el widget «{nombre}»"));
            }
            if tipos.contains(&tipo) {
                return Err(format!("widget repetido: {nombre}"));
            }
            tipos.push(tipo);
        }
        elegidos = Some(tipos);
    }
    Ok(Opciones {
        comunes: opciones::leer(resto)?,
        widgets: elegidos.unwrap_or_else(|| widgets::todos().iter().map(|d| d.tipo).collect()),
        obs,
    })
}
