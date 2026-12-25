//! `vantare-motor-overlays` (#3048): todos los widgets en un programa, con una
//! ventana por widget y un solo dispositivo gráfico.
//!
//! - [`programa`]: tubería, ficheros, pantallas y la espera. Lo único que
//!   necesita Windows de verdad.
//! - [`mesa`]: qué se hace con cada cosa que llega. Aquí están las reglas.
//! - [`puesto`]: un widget con su ventana; si falla, cae él solo.
//! - [`lienzo`]: una escena sobre una superficie.
//! - [`unica`]: con `--obs`, todos en la ventana que captura OBS.
//! - [`foto`]: la foto de un widget para Studio, sin nada de lo anterior.
//! - [`sonido`]: los pitidos que piden los widgets y el calendario que los da.
// Geometría y tiempos: conversiones entre enteros pequeños y coma flotante.
#![allow(
    clippy::cast_possible_truncation,
    clippy::cast_precision_loss,
    clippy::cast_sign_loss,
    // Estados independientes entre sí, no una máquina de estados.
    clippy::struct_excessive_bools
)]
mod confianza;
// Esa variante no comprueba derechos.
#[cfg_attr(feature = "desarrollo-sin-derechos", allow(dead_code))]
mod derechos;
pub mod foto;
mod lienzo;
mod mesa;
pub mod opciones;
mod pantallas;
mod programa;
#[cfg(test)]
mod pruebas;
mod puesto;
mod sonido;
mod unica;

pub use programa::ejecutar;
