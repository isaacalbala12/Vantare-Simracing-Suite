use super::{
    Error, Resultado,
    texto::{Cache, Texto},
};
use crate::escena::capas::{Color, Dibujo, Parada, Pintura, Rect};
use std::cell::RefCell;
use windows::{
    Win32::Graphics::Direct2D::{
        CLSID_D2D1GaussianBlur,
        Common::{
            D2D_RECT_F, D2D1_COLOR_F, D2D1_COMPOSITE_MODE_SOURCE_OVER, D2D1_FIGURE_BEGIN_FILLED,
            D2D1_FIGURE_END_CLOSED, D2D1_GRADIENT_STOP,
        },
        D2D1_ANTIALIAS_MODE_PER_PRIMITIVE, D2D1_DEVICE_CONTEXT_OPTIONS_NONE,
        D2D1_EXTEND_MODE_CLAMP, D2D1_GAMMA_2_2, D2D1_GAUSSIANBLUR_PROP_STANDARD_DEVIATION,
        D2D1_INTERPOLATION_MODE_LINEAR, D2D1_LAYER_PARAMETERS1,
        D2D1_LINEAR_GRADIENT_BRUSH_PROPERTIES, D2D1_PROPERTY_TYPE_FLOAT,
        D2D1_RADIAL_GRADIENT_BRUSH_PROPERTIES, D2D1_TEXT_ANTIALIAS_MODE_GRAYSCALE, ID2D1Brush,
        ID2D1Device, ID2D1DeviceContext, ID2D1GradientStopCollection, ID2D1PathGeometry,
        ID2D1RenderTarget,
    },
    core::Interface,
};

pub(super) fn color(c: Color) -> D2D1_COLOR_F {
    D2D1_COLOR_F {
        r: c.r,
        g: c.g,
        b: c.b,
        a: c.a,
    }
}
pub(super) fn rect(r: Rect) -> D2D_RECT_F {
    D2D_RECT_F {
        left: r.x,
        top: r.y,
        right: r.x + r.ancho,
        bottom: r.y + r.alto,
    }
}

/// Un punto de Direct2D: su tipo no se puede nombrar sin otra dependencia.
macro_rules! punto {
    ($x:expr, $y:expr) => {{
        let mut p =
            windows::Win32::Graphics::Direct2D::D2D1_LINEAR_GRADIENT_BRUSH_PROPERTIES::default()
                .startPoint;
        p.X = $x;
        p.Y = $y;
        p
    }};
}
pub(super) use punto;

/// Rectas por esquina: con 24, menos de 0,02 px de error hasta radio 30.
const PASOS: u8 = 24;

/// Los radios, encogidos por igual hasta que quepan en sus lados, como en CSS.
pub(super) fn radios_que_caben(r: Rect, radios: [f32; 4]) -> [f32; 4] {
    let radios = radios.map(|radio| radio.max(0.0));
    let factor = [
        (r.ancho, radios[0] + radios[1]),
        (r.ancho, radios[3] + radios[2]),
        (r.alto, radios[0] + radios[3]),
        (r.alto, radios[1] + radios[2]),
    ]
    .into_iter()
    .filter_map(|(lado, suma)| (suma > 0.0).then_some(lado / suma))
    .fold(1.0_f32, f32::min);
    radios.map(|radio| radio * factor)
}

pub(super) fn geometria(
    ctx: &ID2D1DeviceContext,
    r: Rect,
    radios: [f32; 4],
) -> Resultado<ID2D1PathGeometry> {
    unsafe {
        let geometria = ctx.GetFactory()?.CreatePathGeometry()?;
        let sink = geometria.Open()?;
        let punto = |x, y| {
            let mut p = D2D1_LINEAR_GRADIENT_BRUSH_PROPERTIES::default().startPoint;
            p.X = x;
            p.Y = y;
            p
        };
        let [
            superior_izquierda,
            superior_derecha,
            inferior_derecha,
            inferior_izquierda,
        ] = radios_que_caben(r, radios);
        let (x, y, ancho, alto) = (r.x, r.y, r.ancho, r.alto);
        sink.BeginFigure(punto(x + superior_izquierda, y), D2D1_FIGURE_BEGIN_FILLED);
        for (linea, esquina, radio) in [
            (
                (x + ancho - superior_derecha, y),
                (x + ancho, y + superior_derecha),
                superior_derecha,
            ),
            (
                (x + ancho, y + alto - inferior_derecha),
                (x + ancho - inferior_derecha, y + alto),
                inferior_derecha,
            ),
            (
                (x + inferior_izquierda, y + alto),
                (x, y + alto - inferior_izquierda),
                inferior_izquierda,
            ),
            (
                (x, y + superior_izquierda),
                (x + superior_izquierda, y),
                superior_izquierda,
            ),
        ] {
            sink.AddLine(punto(linea.0, linea.1));
            if radio > 0.0 {
                // `AddArc` y `FillRoundedRectangle` lo dejan en unas cuatro cuerdas y se nota.
                let (dx, dy) = (esquina.0 - linea.0, esquina.1 - linea.1);
                // La tangente al llegar es el lado; la normal, el otro.
                let horizontal = (dx > 0.0) == (dy > 0.0);
                for paso in 1..=PASOS {
                    let angulo = f32::from(paso) / f32::from(PASOS) * std::f32::consts::FRAC_PI_2;
                    let (seno, coseno) = angulo.sin_cos();
                    let (avance, caida) = if horizontal {
                        (seno, 1.0 - coseno)
                    } else {
                        (1.0 - coseno, seno)
                    };
                    sink.AddLine(punto(linea.0 + dx * avance, linea.1 + dy * caida));
                }
            } else {
                sink.AddLine(punto(esquina.0, esquina.1));
            }
        }
        sink.EndFigure(D2D1_FIGURE_END_CLOSED);
        sink.Close()?;
        Ok(geometria)
    }
}

/// Los colores de los degradados de un dispositivo, de una foto a otra: crearlos
/// cuesta más que pintar con ellos.
pub(super) type CacheColores = RefCell<Option<Colores>>;
pub(super) struct Colores {
    /// Retenido: así su dirección no puede pasar a ser la de otro.
    dispositivo: ID2D1Device,
    guardados: Cache<Vec<u32>, ID2D1GradientStopCollection>,
}
/// De sobra para lo que hay en pantalla; un fundido gasta uno por fotograma.
const TOPE_COLORES: usize = 128;

fn colores(
    ctx: &ID2D1DeviceContext,
    cache: &CacheColores,
    paradas: &[Parada],
) -> Resultado<ID2D1GradientStopCollection> {
    let clave = paradas
        .iter()
        .flat_map(|p| [p.posicion, p.color.r, p.color.g, p.color.b, p.color.a])
        .map(f32::to_bits)
        .collect();
    let mut cache = cache.borrow_mut();
    // SAFETY: consulta y recursos del dispositivo de este contexto, en su hilo.
    unsafe {
        let dispositivo = ctx.GetDevice()?;
        if cache.as_ref().is_none_or(|c| c.dispositivo != dispositivo) {
            *cache = None;
        }
        let cache = cache.get_or_insert_with(|| Colores {
            dispositivo,
            guardados: Cache::nueva(TOPE_COLORES),
        });
        if let Some(c) = cache.guardados.buscar(&clave) {
            return Ok(c);
        }
        let paradas: Vec<_> = paradas
            .iter()
            .map(|p| D2D1_GRADIENT_STOP {
                position: p.posicion,
                color: color(p.color),
            })
            .collect();
        let base: ID2D1RenderTarget = ctx.cast()?;
        let c =
            base.CreateGradientStopCollection(&paradas, D2D1_GAMMA_2_2, D2D1_EXTEND_MODE_CLAMP)?;
        cache.guardados.guardar(clave, c.clone());
        Ok(c)
    }
}

pub(super) fn pincel(
    ctx: &ID2D1DeviceContext,
    cache: &CacheColores,
    pintura: &Pintura,
    r: Rect,
) -> Resultado<ID2D1Brush> {
    unsafe {
        if let Pintura::Solido(c) = pintura {
            return Ok(ctx.CreateSolidColorBrush(&color(*c), None)?.cast()?);
        }
        let paradas = match pintura {
            Pintura::Lineal { paradas, .. } | Pintura::Radial { paradas, .. } => paradas,
            Pintura::Solido(_) => return Err(Error::PropiedadInvalida),
        };
        let stops = colores(ctx, cache, paradas)?;
        let punto = |x, y| {
            let mut p = D2D1_LINEAR_GRADIENT_BRUSH_PROPERTIES::default().startPoint;
            p.X = r.x + x * r.ancho;
            p.Y = r.y + y * r.alto;
            p
        };
        Ok(match pintura {
            Pintura::Lineal { desde, hasta, .. } => ctx
                .CreateLinearGradientBrush(
                    &D2D1_LINEAR_GRADIENT_BRUSH_PROPERTIES {
                        startPoint: punto(desde.0, desde.1),
                        endPoint: punto(hasta.0, hasta.1),
                    },
                    None,
                    &stops,
                )?
                .cast()?,
            Pintura::Radial { centro, radio, .. } => ctx
                .CreateRadialGradientBrush(
                    &D2D1_RADIAL_GRADIENT_BRUSH_PROPERTIES {
                        center: punto(centro.0, centro.1),
                        gradientOriginOffset: D2D1_LINEAR_GRADIENT_BRUSH_PROPERTIES::default()
                            .startPoint,
                        radiusX: radio.0 * r.ancho,
                        radiusY: radio.1 * r.alto,
                    },
                    None,
                    &stops,
                )?
                .cast()?,
            Pintura::Solido(_) => return Err(Error::PropiedadInvalida),
        })
    }
}

/// Dibuja en un contexto que ya tiene target, `BeginDraw` y transformación.
#[allow(clippy::too_many_lines)]
pub(super) fn dibujar(
    ctx: &ID2D1DeviceContext,
    texto: &Texto,
    dibujos: &[Dibujo],
    instante: crate::escena::capas::Instante,
) -> Resultado<()> {
    let mut recortes = 0_u32;
    let mut grupo: Vec<super::figuras::Pieza> = Vec::new();
    let resultado = (|| {
        unsafe {
            ctx.SetTextRenderingParams(&texto.parametros);
            ctx.SetTextAntialiasMode(D2D1_TEXT_ANTIALIAS_MODE_GRAYSCALE);
            for dibujo in dibujos {
                if !matches!(dibujo, Dibujo::Figura { .. }) && !grupo.is_empty() {
                    super::figuras::pintar(ctx, &texto.figuras, &grupo)?;
                    grupo.clear();
                }
                match dibujo {
                    Dibujo::Figura {
                        rect,
                        figura,
                        relleno,
                        borde,
                    } => grupo.push(super::figuras::Pieza {
                        figura,
                        rect: *rect,
                        relleno: relleno.as_ref(),
                        borde: borde.as_ref().map(|(a, b)| (a, b)),
                    }),
                    Dibujo::Imagen { rect, imagen } => {
                        super::figuras::imagen(ctx, imagen, *rect)?;
                    }
                    Dibujo::Traza { rect, traza } => {
                        super::traza::completa(ctx, &texto.figuras, *rect, traza)?;
                    }
                    Dibujo::CapaD3d11 { rect, efecto } => {
                        super::efecto::dibujar(ctx, *rect, efecto, instante)?;
                    }

                    Dibujo::Rect {
                        rect: r,
                        radios,
                        relleno,
                        borde,
                    } => {
                        if let Some(p) = relleno {
                            let g = geometria(ctx, *r, *radios)?;
                            ctx.FillGeometry(&g, &pincel(ctx, &texto.colores, p, *r)?, None);
                        }
                        if let Some((ancho, p)) = borde {
                            let ancho = ancho.min(r.ancho.min(r.alto));
                            let mitad = ancho / 2.0;
                            let interior = Rect {
                                x: r.x + mitad,
                                y: r.y + mitad,
                                ancho: (r.ancho - ancho).max(0.0),
                                alto: (r.alto - ancho).max(0.0),
                            };
                            let borde =
                                geometria(ctx, interior, radios.map(|v| (v - mitad).max(0.0)))?;
                            ctx.DrawGeometry(
                                &borde,
                                &pincel(ctx, &texto.colores, p, *r)?,
                                ancho,
                                None,
                            );
                        }
                    }
                    // Lisa y entera: su largo y sus esquinas los pone la compositora.
                    Dibujo::Barra {
                        rect: r, relleno, ..
                    } => ctx.FillRectangle(&rect(*r), &pincel(ctx, &texto.colores, relleno, *r)?),
                    Dibujo::Trazo {
                        rect: r,
                        puntos,
                        relleno,
                    } => {
                        let g = ctx.GetFactory()?.CreatePathGeometry()?;
                        let sink = g.Open()?;
                        let punto = |[x, y]: [f32; 2]| {
                            let mut p = D2D1_LINEAR_GRADIENT_BRUSH_PROPERTIES::default().startPoint;
                            p.X = r.x + x * r.ancho;
                            p.Y = r.y + y * r.alto;
                            p
                        };
                        let (primero, resto) =
                            puntos.split_first().ok_or(Error::PropiedadInvalida)?;
                        sink.BeginFigure(punto(*primero), D2D1_FIGURE_BEGIN_FILLED);
                        for p in resto {
                            sink.AddLine(punto(*p));
                        }
                        sink.EndFigure(D2D1_FIGURE_END_CLOSED);
                        sink.Close()?;
                        ctx.FillGeometry(&g, &pincel(ctx, &texto.colores, relleno, *r)?, None);
                    }
                    Dibujo::Texto {
                        caja,
                        texto: contenido,
                        fuente,
                        color: c,
                        alineacion,
                    } => {
                        texto.dibujar(ctx, contenido, fuente, *caja, *alineacion, *c)?;
                    }
                    Dibujo::Recorte { rect: r, radios } => {
                        let g = geometria(ctx, *r, *radios)?;
                        let mut parametros = D2D1_LAYER_PARAMETERS1 {
                            contentBounds: rect(*r),
                            geometricMask: std::mem::ManuallyDrop::new(Some(g.cast()?)),
                            maskAntialiasMode: D2D1_ANTIALIAS_MODE_PER_PRIMITIVE,
                            opacity: 1.0,
                            ..Default::default()
                        };
                        parametros.maskTransform.M11 = 1.0;
                        parametros.maskTransform.M22 = 1.0;
                        ctx.PushLayer(&raw const parametros, None);
                        // El binding usa ManuallyDrop para el parámetro COM; liberar nuestra referencia.
                        std::mem::ManuallyDrop::drop(&mut parametros.geometricMask);
                        recortes += 1;
                    }
                    Dibujo::FinRecorte => {
                        if recortes == 0 {
                            return Err(Error::Entrada("FinRecorte sin Recorte"));
                        }
                        ctx.PopLayer();
                        recortes -= 1;
                    }
                    Dibujo::Sombra {
                        rect: r,
                        radios,
                        color: c,
                        desenfoque,
                        desplazamiento,
                    } => {
                        dibujar_sombra(ctx, *r, *radios, *c, *desenfoque, *desplazamiento)?;
                    }
                }
            }
        }
        if !grupo.is_empty() {
            super::figuras::pintar(ctx, &texto.figuras, &grupo)?;
        }
        if recortes != 0 {
            return Err(Error::Entrada("Recorte sin FinRecorte"));
        }
        Ok(())
    })();
    for _ in 0..recortes {
        unsafe {
            ctx.PopLayer();
        }
    }
    resultado
}

fn dibujar_sombra(
    ctx: &ID2D1DeviceContext,
    r: Rect,
    radios: [f32; 4],
    sombra_color: Color,
    desenfoque: f32,
    desplazamiento: (f32, f32),
) -> Resultado<()> {
    unsafe {
        let grabador = ctx
            .GetDevice()?
            .CreateDeviceContext(D2D1_DEVICE_CONTEXT_OPTIONS_NONE)?;
        let comando = grabador.CreateCommandList()?;
        grabador.SetTarget(&comando);
        grabador.BeginDraw();
        let g = geometria(&grabador, r, radios)?;
        grabador.FillGeometry(
            &g,
            &grabador.CreateSolidColorBrush(&color(sombra_color), None)?,
            None,
        );
        grabador.EndDraw(None, None)?;
        grabador.SetTarget(None);
        comando.Close()?;
        let sombra = ctx.CreateEffect(&CLSID_D2D1GaussianBlur)?;
        sombra.SetInput(0, &comando, true);
        sombra.SetValue(
            D2D1_GAUSSIANBLUR_PROP_STANDARD_DEVIATION
                .0
                .try_into()
                .map_err(|_| Error::Entrada("Índice del efecto"))?,
            D2D1_PROPERTY_TYPE_FLOAT,
            &desenfoque.to_ne_bytes(),
        )?;
        let mut origen = D2D1_LINEAR_GRADIENT_BRUSH_PROPERTIES::default().startPoint;
        origen.X = desplazamiento.0;
        origen.Y = desplazamiento.1;
        ctx.DrawImage(
            &sombra.GetOutput()?,
            Some(&raw const origen),
            None,
            D2D1_INTERPOLATION_MODE_LINEAR,
            D2D1_COMPOSITE_MODE_SOURCE_OVER,
        );
    }
    Ok(())
}

#[cfg(test)]
mod pruebas {
    use super::*;
    use crate::plataforma::{Fuentes, crear_dxgi, vaciar_cola};
    use windows::Win32::Graphics::Direct2D::D2D1CreateDevice;
    use windows::Win32::System::Com::{COINIT_APARTMENTTHREADED, CoInitializeEx};

    /// Un degradado repetido no se vuelve a crear, los guardados no pasan del
    /// tope y con otro dispositivo se empieza de nuevo.
    #[test]
    fn los_colores_de_un_degradado_se_guardan_con_tope() -> Resultado<()> {
        // SAFETY: COM STA del hilo de la prueba.
        unsafe { CoInitializeEx(None, COINIT_APARTMENTTHREADED).ok()? };
        let texto = Texto::nuevo(Fuentes::Paquete)?;
        let contexto = || -> Resultado<_> {
            // SAFETY: dispositivo WARP del mismo hilo.
            unsafe {
                let d2d = D2D1CreateDevice(&crear_dxgi(true)?, None)?;
                let ctx = d2d.CreateDeviceContext(D2D1_DEVICE_CONTEXT_OPTIONS_NONE)?;
                Ok((d2d, ctx))
            }
        };
        let de = |rojo: f32| {
            [(0.0, rojo), (1.0, 1.0)].map(|(posicion, r)| Parada {
                posicion,
                color: Color {
                    r,
                    g: 0.0,
                    b: 0.0,
                    a: 1.0,
                },
            })
        };
        let cuantos = || {
            texto
                .colores
                .borrow()
                .as_ref()
                .map_or(0, |c| c.guardados.cuantos())
        };
        let (d2d, ctx) = contexto()?;
        let uno = colores(&ctx, &texto.colores, &de(0.5))?;
        assert_eq!(uno, colores(&ctx, &texto.colores, &de(0.5))?);
        assert_eq!(cuantos(), 1);
        for i in 0..1000_u16 {
            colores(&ctx, &texto.colores, &de(f32::from(i) / 1000.0))?;
            assert!(cuantos() <= TOPE_COLORES);
        }
        vaciar_cola(&d2d)?;
        let (_otro, ctx) = contexto()?;
        assert_ne!(uno, colores(&ctx, &texto.colores, &de(0.5))?);
        assert_eq!(cuantos(), 1, "nada del dispositivo perdido");
        texto.olvidar_glifos();
        assert_eq!(cuantos(), 0);
        Ok(())
    }
}
