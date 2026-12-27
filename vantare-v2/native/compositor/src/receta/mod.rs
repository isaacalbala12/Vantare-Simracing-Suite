//! Formato de receta y sistema de diseño. Especificación: `RECETA.md`.
mod tipos;
mod validacion;
pub use tipos::*;
pub use validacion::{
    Carga, Causa, Diagnostico, Recursos, cargar, cargar_con_fuentes, cargar_con_recursos,
};

mod compilar;
mod imagen;
mod lectura;
#[cfg(test)]
pub(crate) use imagen::leer as leer_imagen;
pub(crate) mod programa;
pub use compilar::leer_transicion;
pub use programa::{Programa, Transicion};
