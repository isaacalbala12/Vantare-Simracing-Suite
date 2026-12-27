//! Datos del programa `vantare-relativo` (#3048): de la foto del núcleo y la
//! disposición guardada al modelo que pinta la receta. Sin Windows ni gráficos.
// Geometría y tiempos: conversiones entre enteros pequeños y coma flotante.
#![allow(
    clippy::cast_possible_truncation,
    clippy::cast_precision_loss,
    clippy::cast_sign_loss,
    // Un diseño declarativo se lee mejor entero que troceado.
    clippy::too_many_lines
)]
pub mod conducta;
pub mod demo;
pub mod diseno;
pub mod disposicion;
pub mod eficiencia;
pub mod fuente;
pub mod modelo;
pub mod opciones;
#[cfg(test)]
mod pruebas;
pub mod recursos;
