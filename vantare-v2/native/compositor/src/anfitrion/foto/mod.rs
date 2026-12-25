//! `--capture-scene`: la foto de un widget en un PNG, para Studio. Es la misma
//! orden que la de Rune (`overlays-rune/src/capture.rs`): los mismos argumentos,
//! topes, códigos de salida y primera palabra en la salida de errores.
//!
//! Por software, sin ventana, tubería, núcleo ni permisos: dibuja los datos que
//! le dan y nada más.
use std::ffi::OsString;
use std::path::Path;
use std::sync::Arc;

use serde_json::Value;
use vantare_domain::Snapshot;
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::Settings;

use crate::comun::obra::PAUSA;
use crate::datos::conducta::sin_movimiento;
use crate::escena::Escena;
use crate::escena::capas::{Instante, Lote};
use crate::plataforma::{CapturaSoftware, Fuentes};
use crate::receta::Carga;
use crate::widgets::{Momento, definicion};

mod pedido;
mod png;
#[cfg(test)]
mod pruebas;
use pedido::Pedido;

/// Lado máximo de la imagen, en píxeles.
const LADO: f32 = 4096.0;
/// Sin movimiento se dibuja lo que queda cuando todo se ha posado.
const POSADO_S: f64 = 30.0;

/// Por qué no hay foto. El Hub mira el código y la primera palabra; el detalle
/// es para quien lo lance a mano.
#[derive(Debug)]
pub struct Fallo {
    pub codigo: u8,
    palabra: &'static str,
    detalle: String,
}

impl Fallo {
    fn nuevo(codigo: u8, palabra: &'static str, detalle: impl std::fmt::Display) -> Self {
        Self {
            codigo,
            palabra,
            detalle: detalle.to_string(),
        }
    }
    fn entrada(detalle: impl std::fmt::Display) -> Self {
        Self::nuevo(2, "INVALID_INPUT", detalle)
    }
    fn captura(detalle: impl std::fmt::Display) -> Self {
        Self::nuevo(5, "CAPTURE_FAILED", detalle)
    }
    /// El motor no tiene ese widget: el único código que Rune no usa. Con él, el
    /// Hub sabe quién pinta cada tipo sin guardar ninguna lista.
    fn sin_widget() -> Self {
        Self::nuevo(7, "UNSUPPORTED_WIDGET", "el motor no tiene ese widget")
    }
}

impl std::fmt::Display for Fallo {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "{} {}", self.palabra, self.detalle)
    }
}

/// Los argumentos que van detrás de `--capture-scene`.
///
/// # Errors
/// Entrada que no vale, widget que el motor no tiene o captura imposible. No
/// deja ningún archivo a medias.
pub fn hacer(args: &[OsString]) -> Result<(), Fallo> {
    std::panic::catch_unwind(|| hacer_con(args))
        .unwrap_or_else(|_| Err(Fallo::captura("pánico al hacer la foto")))
}

fn hacer_con(args: &[OsString]) -> Result<(), Fallo> {
    let pedido = Pedido::leer(args)?;
    let disposicion = pedido.disposicion()?;
    let instancia = pedido.instancia(&disposicion)?;
    if definicion(instancia.settings.kind()).is_none() {
        return Err(Fallo::sin_widget());
    }
    let fotos = pedido.fotos()?;
    let cuadro = Cuadro::preparar(
        &instancia.settings,
        disposicion.preferences,
        &fotos,
        pedido.instante(&fotos)?,
        pedido.reducido,
        pedido.completo,
    )?;
    let tamano = cuadro.pixeles(pedido.escala)?;
    png::comprobar_salida(&pedido.salida)?;
    cuadro.guardar(tamano, pedido.escala, &pedido.salida)
}

/// Un widget con sus datos, a falta de dibujarlo.
struct Cuadro {
    carga: Carga,
    modelo: Value,
    /// En puntos, con el hueco del aviso de pausa solo si se ve.
    tamano: (f32, f32),
    /// Cuándo apareció y cuándo se mira.
    momento: (Instante, Instante),
    reducido: bool,
}

impl Cuadro {
    fn preparar(
        ajustes: &Settings,
        prefs: Preferences,
        fotos: &[(u64, Arc<Snapshot>)],
        hasta: f64,
        reducido: bool,
        completo: bool,
    ) -> Result<Self, Fallo> {
        let definicion = definicion(ajustes.kind()).ok_or_else(Fallo::sin_widget)?;
        let mut widget = (definicion.nuevo)();
        widget.ajustar(ajustes, prefs);
        // La foto enseña el widget entero, salvo que se pida lo que se ve sin pagar.
        widget.completar(completo);
        let mut visto = None;
        let en = |ahora| Momento {
            ahora,
            zoom: 1.0,
            reducido,
        };
        for (ms, foto) in fotos {
            let ahora = segundos(*ms);
            visto = Some((ahora, foto, widget.modelo(foto, en(ahora))));
        }
        let Some((ultima, foto, mut modelo)) = visto else {
            return Err(Fallo::entrada("sin fotos"));
        };
        if hasta > ultima {
            modelo = widget.modelo(foto, en(hasta));
        }
        let (ancho, alto) = widget.tamano();
        // Los 22 puntos del aviso están siempre en la ventana, aunque no se vea.
        let sobra = if modelo["pausa"] == true { 0.0 } else { PAUSA };
        let nace = fotos.first().map_or(0.0, |(ms, _)| segundos(*ms));
        Ok(Self {
            carga: widget.receta(1.0).map_err(Fallo::captura)?,
            modelo,
            tamano: (ancho, alto - sobra),
            momento: (Instante(nace), Instante(hasta)),
            reducido,
        })
    }

    #[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
    fn pixeles(&self, escala: f32) -> Result<(u32, u32), Fallo> {
        let lado = |puntos: f32| {
            let px = (puntos * escala).round();
            (px.is_finite() && (1.0..=LADO).contains(&px))
                .then_some(px as u32)
                .ok_or_else(|| Fallo::entrada("imagen fuera de 4096 x 4096"))
        };
        Ok((lado(self.tamano.0)?, lado(self.tamano.1)?))
    }

    fn guardar(self, tamano: (u32, u32), escala: f32, salida: &Path) -> Result<(), Fallo> {
        let lienzo = CapturaSoftware::nueva(Fuentes::Paquete)
            .map_err(|e| Fallo::nuevo(4, "GPU_UNAVAILABLE", e))?;
        let (lote, cuando) = self.lote(&lienzo)?;
        png::publicar(salida, tamano, |intermedia| {
            lienzo
                .capturar_a_escala(&lote, cuando, tamano, escala, intermedia)
                .map_err(Fallo::captura)
        })
    }

    fn lote(self, lienzo: &CapturaSoftware) -> Result<(Lote, Instante), Fallo> {
        let (nace, hasta) = self.momento;
        let lote = Escena::nueva(self.carga.receta)
            .actualizar(&self.modelo, nace, &lienzo.texto)
            .map_err(Fallo::captura)?;
        if let Some(e) = lienzo.texto.tomar_error_medicion() {
            return Err(Fallo::captura(e));
        }
        Ok(if self.reducido {
            (sin_movimiento(lote), Instante(nace.0 + POSADO_S))
        } else {
            (lote, hasta)
        })
    }
}

/// Como mucho 60 000: cabe exacto.
#[allow(clippy::cast_precision_loss)]
fn segundos(ms: u64) -> f64 {
    ms as f64 / 1000.0
}
