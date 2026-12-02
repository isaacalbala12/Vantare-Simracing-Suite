use serde::{Deserialize, Serialize};
use std::path::PathBuf;

#[derive(Clone, Copy, Debug, Deserialize, Serialize, PartialEq, Eq)]
#[serde(rename_all = "lowercase")]
pub enum Mode {
    Install,
    Update,
    Repair,
    Remove,
    Auto,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Screen {
    Welcome,
    Installing,
    Done,
    Error,
    Installed,
    Uninstall,
    Uninstalled,
}

#[derive(Clone, Debug, Deserialize, Serialize)]
#[serde(deny_unknown_fields)]
pub struct Info {
    pub root: PathBuf,
    pub version: String,
    pub installed_version: Option<String>,
    pub data_path: PathBuf,
    pub desktop: bool,
    pub autostart: bool,
    pub size: u64,
    #[serde(default)]
    pub reduced_motion: bool,
}

#[derive(Clone, Debug, Deserialize, Serialize)]
#[serde(deny_unknown_fields)]
pub struct Progress {
    pub step: String,
    pub percent: u8,
    pub done: u64,
    pub total: u64,
    pub can_cancel: bool,
}

impl Progress {
    pub fn step(step: &str, percent: u8, can_cancel: bool) -> Self {
        Self {
            step: step.into(),
            percent,
            done: 0,
            total: 0,
            can_cancel,
        }
    }
}

pub use crate::engine::validation::version;

impl Info {
    pub fn allows(&self, mode: Mode) -> bool {
        match (
            version(&self.version),
            self.installed_version.as_deref().map(version),
        ) {
            (Ok(next), Some(Ok(current))) => match mode {
                Mode::Update => next > current,
                Mode::Repair => next == current,
                _ => false,
            },
            (Ok(_), None) => mode == Mode::Install,
            _ => false,
        }
    }
}

pub fn error_text(code: u8) -> (&'static str, &'static str) {
    match code {
        2 => (
            "Cierra Vantare para continuar",
            "Vantare sigue abierto y no se pueden cambiar sus archivos mientras se usa. Si estás en carrera, termina primero.",
        ),
        3 => (
            "Necesitas un Setup más reciente",
            "Ya tienes una versión más reciente de Vantare o de tus datos. No se ha borrado nada. Usa el Setup más reciente o instala en otra carpeta.",
        ),
        4 => (
            "Comprueba el arranque anterior",
            "Abre Vantare y ciérralo antes de volver a instalar. Hay un arranque pendiente de comprobar. Tus datos se conservan.",
        ),
        _ => (
            "No se pudo completar",
            "Consulta los detalles y vuelve a intentarlo. Tus datos se conservan.",
        ),
    }
}
