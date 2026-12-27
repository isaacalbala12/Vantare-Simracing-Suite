//! Trazas que avanzan: una superficie en anillo del ancho de la capa. En cada
//! foto se pintan solo las columnas nuevas y se mueven los dos visuales que la
//! enseñan, uno a continuación del otro.
// Columnas y tamaños de una capa acotada a 4096 DIP.
#![allow(
    clippy::cast_possible_truncation,
    clippy::cast_precision_loss,
    clippy::cast_sign_loss
)]
use super::{
    CapaId, Error, Plataforma, Resultado,
    figuras::{self, CacheTaller, IDENTIDAD, Malla},
    pintar,
};
use crate::escena::{
    capas::{Dibujo, Rect},
    trazos::{Falta, Recorrido, Traza},
};
use std::sync::Arc;
use windows::Win32::{
    Foundation::{POINT, RECT},
    Graphics::{
        Direct2D::{Common::D2D1_COLOR_F, D2D1_ANTIALIAS_MODE_ALIASED, ID2D1DeviceContext},
        DirectComposition::{IDCompositionSurface, IDCompositionVisual2},
        Dxgi::Common::{DXGI_ALPHA_MODE_PREMULTIPLIED, DXGI_FORMAT_B8G8R8A8_UNORM},
    },
};

/// Donde se pinta el anillo: una superficie de `DComp` o un mapa de bits en las pruebas.
pub(super) trait Anillo {
    /// Da un contexto dentro de `BeginDraw` y dónde cae en él la esquina de `region`.
    fn pintar(
        &mut self,
        region: RECT,
        f: &mut dyn FnMut(&ID2D1DeviceContext, POINT) -> Resultado<()>,
    ) -> Resultado<()>;
}

/// Pinta en `anillo` las columnas que faltan. Devuelve cuántas.
pub(super) fn poner_al_dia(
    recorrido: &Recorrido,
    falta: Falta,
    alto: i32,
    taller: &CacheTaller,
    anillo: &mut dyn Anillo,
) -> Resultado<i64> {
    let (mut desde, hasta) = match falta {
        Falta::Todo => (recorrido.izquierda, recorrido.izquierda + recorrido.ancho),
        Falta::Columnas(a, b) => (a, b),
    };
    let total = hasta - desde;
    while desde < hasta {
        // Al dar la vuelta, el tramo se parte en el borde de la superficie.
        let columna = desde.rem_euclid(recorrido.ancho);
        let largo = (hasta - desde).min(recorrido.ancho - columna);
        let tramos =
            recorrido
                .traza
                .tramos(recorrido.escalas, desde as f64, (desde + largo) as f64);
        let region = RECT {
            left: columna as i32,
            top: 0,
            right: (columna + largo) as i32,
            bottom: alto,
        };
        anillo.pintar(region, &mut |ctx, origen| {
            // SAFETY: contexto dentro de BeginDraw; el recorte se retira siempre.
            unsafe {
                ctx.SetDpi(96.0, 96.0);
                figuras::poner_matriz(ctx, IDENTIDAD);
                ctx.PushAxisAlignedClip(
                    &pintar::rect(Rect {
                        x: origen.x as f32,
                        y: origen.y as f32,
                        ancho: largo as f32,
                        alto: alto as f32,
                    }),
                    D2D1_ANTIALIAS_MODE_ALIASED,
                );
                ctx.Clear(Some(&D2D1_COLOR_F::default()));
            }
            let mallas: Vec<_> = tramos
                .iter()
                .map(|t| Malla::de_tramo(t, origen.x as f32, origen.y as f32))
                .collect();
            let hecho = figuras::pintar_mallas(
                ctx,
                taller,
                &mallas,
                Some([origen.x, origen.y, largo as i32, alto]),
            );
            // SAFETY: empareja el recorte de arriba.
            unsafe { ctx.PopAxisAlignedClip() };
            hecho
        })?;
        desde += largo;
    }
    Ok(total)
}

/// Dibuja la traza entera donde esté el contexto (capturas y reparaciones).
/// La matriz solo puede llevar traslación: una traza no gira ni se escala.
pub(super) fn completa(
    ctx: &ID2D1DeviceContext,
    taller: &CacheTaller,
    r: Rect,
    traza: &Arc<Traza>,
) -> Resultado<()> {
    let m = figuras::en_pixeles(ctx);
    let densidad = m[0];
    let ancho = f64::from(r.ancho * densidad);
    let recorrido = Recorrido::nuevo(traza.clone(), 1, r.alto * densidad, ancho, densidad);
    let (x, y) = (r.x * densidad + m[4], r.y * densidad + m[5]);
    let tramos = traza.tramos(recorrido.escalas, 0.0, ancho);
    let mallas: Vec<_> = tramos.iter().map(|t| Malla::de_tramo(t, x, y)).collect();
    figuras::pintar_mallas(
        ctx,
        taller,
        &mallas,
        Some([
            x.floor() as i32,
            y.floor() as i32,
            ancho.ceil() as i32,
            (r.alto * densidad).ceil() as i32,
        ]),
    )
}

/// Lo que guarda una capa mientras su contenido es una traza.
pub(super) struct Cinta {
    recorrido: Recorrido,
    /// Tamaño DIP de la capa y densidad con los que se creó.
    medidas: [u32; 3],
    alto: i32,
    superficie: IDCompositionSurface,
    visuales: [IDCompositionVisual2; 2],
}
impl Anillo for IDCompositionSurface {
    fn pintar(
        &mut self,
        region: RECT,
        f: &mut dyn FnMut(&ID2D1DeviceContext, POINT) -> Resultado<()>,
    ) -> Resultado<()> {
        let mut origen = POINT::default();
        // SAFETY: región dentro de la superficie; EndDraw cierra aun si `f` falla.
        unsafe {
            let ctx: ID2D1DeviceContext =
                self.BeginDraw(Some(&raw const region), &raw mut origen)?;
            let hecho = f(&ctx, origen);
            let fin = self.EndDraw();
            hecho?;
            fin?;
        }
        Ok(())
    }
}

/// La traza, si es lo único que pinta la capa.
pub(super) fn sola(dibujos: &[Dibujo]) -> Option<&Arc<Traza>> {
    match dibujos {
        [Dibujo::Traza { traza, .. }] => Some(traza),
        _ => None,
    }
}

impl Plataforma {
    /// La capa deja de enseñar su cinta: se ha plegado o ya no es una traza.
    pub(super) fn soltar_traza(&mut self, id: CapaId) -> Resultado<()> {
        let c = self.capas.get_mut(&id).ok_or(Error::Capa(id))?;
        if c.cinta.take().is_some() {
            // SAFETY: visual vivo del mismo hilo.
            unsafe {
                c.contenido.RemoveAllVisuals()?;
                c.contenido.SetClip(None)?;
            }
        }
        Ok(())
    }
    /// Pone al día la capa de una traza. `false`: no lo es, píntala entera.
    pub(super) fn repintar_traza(&mut self, id: CapaId, dpi: f32) -> Resultado<bool> {
        let dispositivo = self.dispositivo.clone();
        let taller = &self.texto.figuras;
        let c = self.capas.get_mut(&id).ok_or(Error::Capa(id))?;
        let Some(traza) = sola(&c.dibujos).cloned() else {
            return Ok(false);
        };
        let densidad = dpi / 96.0;
        let medidas = [
            c.rect.ancho.to_bits(),
            c.rect.alto.to_bits(),
            densidad.to_bits(),
        ];
        let falta = if let Some(cinta) = c.cinta.as_mut().filter(|c| c.medidas == medidas) {
            cinta.recorrido.avanzar(traza)
        } else {
            let ancho = super::entero((c.rect.ancho * densidad).ceil())?.max(1);
            let alto = super::entero((c.rect.alto * densidad).ceil())?.max(1);
            // SAFETY: visuales y superficie del dispositivo vivo, en su hilo.
            let (superficie, visuales) = unsafe {
                let superficie = dispositivo.CreateSurface(
                    ancho as u32,
                    alto as u32,
                    DXGI_FORMAT_B8G8R8A8_UNORM,
                    DXGI_ALPHA_MODE_PREMULTIPLIED,
                )?;
                c.contenido.SetContent(None)?;
                c.contenido.RemoveAllVisuals()?;
                let visuales = [dispositivo.CreateVisual()?, dispositivo.CreateVisual()?];
                for v in &visuales {
                    v.SetContent(&superficie)?;
                    c.contenido.AddVisual(v, false, None)?;
                }
                // El contenido va en píxeles: la raíz ya multiplica por la densidad.
                let escala = dispositivo.CreateScaleTransform()?;
                escala.SetScaleX2(1.0 / densidad)?;
                escala.SetScaleY2(1.0 / densidad)?;
                c.contenido.SetTransform(&escala)?;
                c.contenido.SetOffsetX2(0.0)?;
                c.contenido.SetOffsetY2(0.0)?;
                c.contenido.SetClip2(&pintar::rect(Rect {
                    x: 0.0,
                    y: 0.0,
                    ancho: ancho as f32,
                    alto: alto as f32,
                }))?;
                (superficie, visuales)
            };
            self.superficies_creadas += 1;
            c.superficie = None;
            c.efecto_en = None;
            c.cinta = Some(Cinta {
                recorrido: Recorrido::nuevo(
                    traza,
                    i64::from(ancho),
                    c.rect.alto * densidad,
                    f64::from(c.rect.ancho * densidad),
                    densidad,
                ),
                medidas,
                alto,
                superficie,
                visuales,
            });
            Falta::Todo
        };
        let cinta = c.cinta.as_mut().ok_or(Error::Capa(id))?;
        let columnas = poner_al_dia(
            &cinta.recorrido,
            falta,
            cinta.alto,
            taller,
            &mut cinta.superficie,
        )?;
        self.pintados += u64::from(columnas > 0);
        let ancho = cinta.recorrido.ancho;
        let x = -cinta.recorrido.izquierda.rem_euclid(ancho);
        for (v, x) in cinta.visuales.iter().zip([x, x + ancho]) {
            // SAFETY: visuales vivos del mismo hilo.
            unsafe { v.SetOffsetX2(x as f32)? };
        }
        Ok(true)
    }
}
