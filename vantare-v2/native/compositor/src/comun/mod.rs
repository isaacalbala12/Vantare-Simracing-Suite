//! Lo que comparten los diseños de los widgets. Sin Windows ni gráficos.
//!
//! - [`obra`]: tokens, medidas con zoom y constructores de nodos.
//! - [`vantare`]: panel, cabecera, marca, franja, filas, pie y pausa Vantare.
//! - [`eficiencia`]: las mismas piezas del aspecto Eficiencia.
//! - [`pausa`]: qué se enseña con el juego en pausa.
// Geometría: conversiones entre enteros pequeños y coma flotante.
#![allow(
    clippy::cast_possible_truncation,
    clippy::cast_precision_loss,
    clippy::cast_sign_loss,
    // Las dos `Obra` se pasan igual, midan lo que midan.
    clippy::trivially_copy_pass_by_ref
)]
pub mod eficiencia;
pub mod obra;
pub mod pausa;
pub mod vantare;
