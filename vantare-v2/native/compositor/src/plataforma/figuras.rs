//! Figuras como las pinta hoy GPUI: triángulos con cuatro muestras por píxel
//! (MSAA 4x, patrón estándar) en una textura aparte, que luego se mezcla.
// Píxeles de superficies acotadas a 16384.
#![allow(
    clippy::cast_possible_truncation,
    clippy::cast_precision_loss,
    clippy::cast_sign_loss,
    clippy::many_single_char_names
)]
use super::{Error, Resultado, efecto, pintar};
use crate::escena::{
    capas::{Color, Pintura, Rect},
    trazos::{Extremo, Figura, Imagen, Orden, Pluma, Tramo, Union},
};
use std::{cell::RefCell, rc::Rc, sync::OnceLock};
use windows::{
    Win32::Graphics::{
        Direct2D::{
            Common::{
                D2D_SIZE_U, D2D1_ALPHA_MODE_PREMULTIPLIED, D2D1_BEZIER_SEGMENT, D2D1_COLOR_F,
                D2D1_FIGURE_BEGIN_FILLED, D2D1_FIGURE_END_CLOSED, D2D1_FIGURE_END_OPEN,
                D2D1_FILL_MODE_ALTERNATE, D2D1_FILL_MODE_WINDING, D2D1_PIXEL_FORMAT,
            },
            D2D1_ANTIALIAS_MODE_ALIASED, D2D1_ANTIALIAS_MODE_PER_PRIMITIVE,
            D2D1_BITMAP_OPTIONS_TARGET, D2D1_BITMAP_PROPERTIES1, D2D1_CAP_STYLE_FLAT,
            D2D1_CAP_STYLE_ROUND, D2D1_CAP_STYLE_SQUARE, D2D1_DASH_STYLE_CUSTOM,
            D2D1_DASH_STYLE_SOLID, D2D1_DEVICE_CONTEXT_OPTIONS_NONE,
            D2D1_INTERPOLATION_MODE_LINEAR, D2D1_INTERPOLATION_MODE_NEAREST_NEIGHBOR,
            D2D1_LAYER_PARAMETERS1, D2D1_LINE_JOIN_BEVEL, D2D1_LINE_JOIN_MITER_OR_BEVEL,
            D2D1_LINE_JOIN_ROUND, D2D1_STROKE_STYLE_PROPERTIES, ID2D1Bitmap1, ID2D1Device,
            ID2D1Device2, ID2D1DeviceContext, ID2D1PathGeometry, ID2D1StrokeStyle,
            ID2D1TessellationSink,
        },
        Direct3D::D3D_PRIMITIVE_TOPOLOGY_TRIANGLELIST,
        Direct3D11::{
            D3D11_BIND_RENDER_TARGET, D3D11_BIND_SHADER_RESOURCE, D3D11_BIND_VERTEX_BUFFER,
            D3D11_BLEND_DESC, D3D11_BLEND_INV_SRC_ALPHA, D3D11_BLEND_ONE, D3D11_BLEND_OP_ADD,
            D3D11_BUFFER_DESC, D3D11_COLOR_WRITE_ENABLE_ALL, D3D11_CPU_ACCESS_WRITE,
            D3D11_CULL_NONE, D3D11_FILL_SOLID, D3D11_INPUT_ELEMENT_DESC,
            D3D11_INPUT_PER_VERTEX_DATA, D3D11_MAP_WRITE_DISCARD, D3D11_RASTERIZER_DESC,
            D3D11_RENDER_TARGET_BLEND_DESC, D3D11_STANDARD_MULTISAMPLE_PATTERN,
            D3D11_TEXTURE2D_DESC, D3D11_USAGE_DYNAMIC, D3D11_VIEWPORT, ID3D11BlendState,
            ID3D11Buffer, ID3D11DepthStencilView, ID3D11Device, ID3D11InputLayout,
            ID3D11PixelShader, ID3D11RasterizerState, ID3D11RenderTargetView, ID3D11Texture2D,
            ID3D11VertexShader,
        },
        Dxgi::{
            Common::{
                DXGI_FORMAT_B8G8R8A8_UNORM, DXGI_FORMAT_R32G32_FLOAT,
                DXGI_FORMAT_R32G32B32A32_FLOAT, DXGI_SAMPLE_DESC,
            },
            IDXGISurface,
        },
    },
    core::{ComObject, Interface, s},
};

/// Lado máximo de un grupo, en píxeles; lo mayor va con el suavizado de Direct2D.
const TOPE_LADO: i32 = 4096;
/// Píxeles que se conservan para el grupo siguiente; lo grande se suelta.
const TOPE_GUARDADO: u32 = 64 * 1024;
/// Error admitido al convertir curvas en segmentos, en píxeles.
const TOLERANCIA: f32 = 0.1;

pub(super) struct Pieza<'a> {
    pub figura: &'a Figura,
    pub rect: Rect,
    pub relleno: Option<&'a Pintura>,
    pub borde: Option<(&'a Pluma, &'a Pintura)>,
}

type Matriz = [f32; 6];
pub(super) const IDENTIDAD: Matriz = [1.0, 0.0, 0.0, 1.0, 0.0, 0.0];
macro_rules! matriz {
    ($m:expr) => {{
        let mut t = D2D1_LAYER_PARAMETERS1::default().maskTransform;
        [t.M11, t.M12, t.M21, t.M22, t.M31, t.M32] = $m;
        t
    }};
}
fn leer_matriz(ctx: &ID2D1DeviceContext) -> Matriz {
    let mut m = matriz!(IDENTIDAD);
    // SAFETY: salida local del tamaño declarado.
    unsafe { ctx.GetTransform(&raw mut m) };
    [m.M11, m.M12, m.M21, m.M22, m.M31, m.M32]
}
pub(super) fn poner_matriz(ctx: &ID2D1DeviceContext, m: Matriz) {
    // SAFETY: matriz local viva durante la llamada.
    unsafe { ctx.SetTransform(std::ptr::from_ref(&matriz!(m))) };
}
/// La matriz del contexto, de DIP a píxeles de su destino.
pub(super) fn en_pixeles(ctx: &ID2D1DeviceContext) -> Matriz {
    let (mut dpi, mut dpi_y) = (96.0, 96.0);
    // SAFETY: salidas locales.
    unsafe { ctx.GetDpi(&raw mut dpi, &raw mut dpi_y) };
    leer_matriz(ctx).map(|v| v * dpi / 96.0)
}

// ---------------------------------------------------------------- triángulos

type Triangulos = Vec<[[f32; 2]; 3]>;
#[allow(
    clippy::allow_attributes,
    clippy::inline_always,
    clippy::ref_as_ptr,
    clippy::unused_self,
    clippy::zero_sized_map_values,
    reason = "Código generado por windows-implement"
)]
mod recogida {
    use super::{ID2D1TessellationSink, Rc, RefCell, Triangulos};
    use windows::core::implement;
    #[implement(ID2D1TessellationSink)]
    pub(super) struct Recogida(pub(super) Rc<RefCell<Triangulos>>);
}
use recogida::{Recogida, Recogida_Impl};
impl windows::Win32::Graphics::Direct2D::ID2D1TessellationSink_Impl for Recogida_Impl {
    fn AddTriangles(
        &self,
        triangulos: *const windows::Win32::Graphics::Direct2D::D2D1_TRIANGLE,
        cantidad: u32,
    ) {
        if triangulos.is_null() {
            return;
        }
        // SAFETY: Direct2D entrega `cantidad` triángulos válidos durante la llamada.
        let lista = unsafe { std::slice::from_raw_parts(triangulos, cantidad as usize) };
        self.0.borrow_mut().extend(
            lista
                .iter()
                .map(|t| [&t.point1, &t.point2, &t.point3].map(|p| [p.X, p.Y])),
        );
    }
    fn Close(&self) -> windows::core::Result<()> {
        Ok(())
    }
}

fn geometria(ctx: &ID2D1DeviceContext, figura: &Figura, r: Rect) -> Resultado<ID2D1PathGeometry> {
    // SAFETY: objetos COM del mismo hilo; el sumidero se cierra antes de usarla.
    unsafe {
        let geometria = ctx.GetFactory()?.CreatePathGeometry()?;
        let sink = geometria.Open()?;
        sink.SetFillMode(if figura.par_impar {
            D2D1_FILL_MODE_ALTERNATE
        } else {
            D2D1_FILL_MODE_WINDING
        });
        let p = |p| {
            let [x, y] = figura.punto(r, p);
            pintar::punto!(x, y)
        };
        let mut abierta = false;
        for orden in &figura.ordenes {
            match *orden {
                Orden::Mover(a) => {
                    if abierta {
                        sink.EndFigure(D2D1_FIGURE_END_OPEN);
                    }
                    sink.BeginFigure(p(a), D2D1_FIGURE_BEGIN_FILLED);
                    abierta = true;
                }
                Orden::Linea(a) if abierta => sink.AddLine(p(a)),
                Orden::Curva(a, b, c) if abierta => sink.AddBezier(&D2D1_BEZIER_SEGMENT {
                    point1: p(a),
                    point2: p(b),
                    point3: p(c),
                }),
                Orden::Cerrar if abierta => {
                    sink.EndFigure(D2D1_FIGURE_END_CLOSED);
                    abierta = false;
                }
                _ => {}
            }
        }
        if abierta {
            sink.EndFigure(D2D1_FIGURE_END_OPEN);
        }
        sink.Close()?;
        Ok(geometria)
    }
}
fn estilo(ctx: &ID2D1DeviceContext, pluma: &Pluma) -> Resultado<ID2D1StrokeStyle> {
    let extremo = match pluma.extremo {
        Extremo::Recto => D2D1_CAP_STYLE_FLAT,
        Extremo::Redondo => D2D1_CAP_STYLE_ROUND,
        Extremo::Cuadrado => D2D1_CAP_STYLE_SQUARE,
    };
    // Direct2D mide los guiones en grosores y exige una cantidad par.
    let mut guiones: Vec<f32> = pluma.guiones.iter().map(|g| g / pluma.ancho).collect();
    if guiones.len() % 2 == 1 {
        guiones.extend_from_within(..);
    }
    let propiedades = D2D1_STROKE_STYLE_PROPERTIES {
        startCap: extremo,
        endCap: extremo,
        dashCap: extremo,
        lineJoin: match pluma.union {
            Union::Inglete => D2D1_LINE_JOIN_MITER_OR_BEVEL,
            Union::Redonda => D2D1_LINE_JOIN_ROUND,
            Union::Bisel => D2D1_LINE_JOIN_BEVEL,
        },
        miterLimit: 4.0,
        dashStyle: if guiones.is_empty() {
            D2D1_DASH_STYLE_SOLID
        } else {
            D2D1_DASH_STYLE_CUSTOM
        },
        dashOffset: 0.0,
    };
    // SAFETY: propiedades y guiones locales, vivos durante la llamada.
    unsafe {
        Ok(ctx.GetFactory()?.CreateStrokeStyle(
            &raw const propiedades,
            (!guiones.is_empty()).then_some(guiones.as_slice()),
        )?)
    }
}

/// Triángulos de un color (premultiplicado), o cobertura para un degradado.
pub(super) struct Malla<'a> {
    triangulos: Triangulos,
    color: [f32; 4],
    degradado: Option<(&'a Pintura, Rect)>,
}
fn premultiplicar(c: Color) -> [f32; 4] {
    [c.r * c.a, c.g * c.a, c.b * c.a, c.a]
}
impl<'a> Malla<'a> {
    fn nueva(triangulos: Triangulos, pintura: &'a Pintura, r: Rect) -> Self {
        let (color, degradado) = match pintura {
            Pintura::Solido(c) => (premultiplicar(*c), None),
            otra => ([1.0; 4], Some((otra, r))),
        };
        Self {
            triangulos,
            color,
            degradado,
        }
    }
    /// Un tramo de traza, desplazado `(x, y)`.
    pub fn de_tramo(tramo: &Tramo, x: f32, y: f32) -> Self {
        let mut triangulos = tramo.teselar();
        for p in triangulos.iter_mut().flatten() {
            *p = [p[0] + x, p[1] + y];
        }
        Self {
            triangulos,
            color: premultiplicar(tramo.color),
            degradado: None,
        }
    }
}
/// Relleno y borde de una pieza, en píxeles del destino.
fn mallas<'a>(ctx: &ID2D1DeviceContext, pieza: &Pieza<'a>, m: Matriz) -> Resultado<Vec<Malla<'a>>> {
    let geometria = geometria(ctx, pieza.figura, pieza.rect)?;
    let mut salida = Vec::new();
    // Las curvas se dividen ya en píxeles: sirve para cualquier densidad.
    let escala = (m[0] * m[3] - m[1] * m[2]).abs().sqrt().max(1.0e-3);
    let teselar = |g: &ID2D1PathGeometry| -> Resultado<Triangulos> {
        let recogidos = Rc::new(RefCell::new(Vec::new()));
        let sumidero = ComObject::new(Recogida(recogidos.clone())).to_interface();
        let sumidero: ID2D1TessellationSink = sumidero;
        // SAFETY: matriz local; el sumidero vive hasta el final de la llamada.
        unsafe {
            g.Tessellate(Some(std::ptr::from_ref(&matriz!(m))), TOLERANCIA, &sumidero)?;
        }
        Ok(recogidos.take())
    };
    if let Some(p) = pieza.relleno {
        salida.push(Malla::nueva(teselar(&geometria)?, p, pieza.rect));
    }
    if let Some((pluma, p)) = pieza.borde {
        // SAFETY: geometría y sumidero vivos; se cierra antes de teselar.
        let ancha = unsafe {
            let ancha = ctx.GetFactory()?.CreatePathGeometry()?;
            let sink = ancha.Open()?;
            sink.SetFillMode(D2D1_FILL_MODE_WINDING);
            geometria.Widen(
                pluma.ancho,
                &estilo(ctx, pluma)?,
                None,
                TOLERANCIA / escala,
                &sink,
            )?;
            sink.Close()?;
            ancha
        };
        salida.push(Malla::nueva(teselar(&ancha)?, p, pieza.rect));
    }
    Ok(salida)
}

// -------------------------------------------------------------------- taller

/// Texturas de un tamaño: la de cuatro muestras, su media y la vista de Direct2D.
struct Texturas {
    muestras: ID3D11Texture2D,
    vista: Option<ID3D11RenderTargetView>,
    media: ID3D11Texture2D,
    mapa: ID2D1Bitmap1,
    tamano: [u32; 2],
}
/// Lo que hace falta para pintar triángulos, de un dispositivo.
pub(super) struct Taller {
    /// Retenido: así su dirección no puede pasar a ser la de otro.
    dispositivo: ID2D1Device,
    d3d: ID3D11Device,
    vertice: Option<ID3D11VertexShader>,
    pixel: Option<ID3D11PixelShader>,
    entrada: Option<ID3D11InputLayout>,
    mezcla: Option<ID3D11BlendState>,
    trama: Option<ID3D11RasterizerState>,
    vertices: Option<(ID3D11Buffer, u32)>,
    texturas: Option<Texturas>,
    /// Contexto que aún puede no haber leído `texturas`.
    pendiente: bool,
    /// Reutilizado entre fotos: posición y color de cada vértice.
    lista: Vec<[f32; 6]>,
}
pub(super) type CacheTaller = RefCell<Option<Taller>>;
#[cfg(test)]
thread_local! {
    static CREADOS: std::cell::Cell<usize> = const { std::cell::Cell::new(0) };
}
#[cfg(test)]
pub(super) fn mapas_creados() -> usize {
    CREADOS.get()
}

impl Taller {
    fn nuevo(ctx: &ID2D1DeviceContext) -> Resultado<Self> {
        static BYTECODE: OnceLock<(Vec<u8>, Vec<u8>)> = OnceLock::new();
        let (vs, ps) = if let Some(b) = BYTECODE.get() {
            b
        } else {
            let fuente = include_bytes!("figuras.hlsl");
            let b = (
                efecto::compilar(fuente, s!("vs"), s!("vs_4_0"))?,
                efecto::compilar(fuente, s!("ps"), s!("ps_4_0"))?,
            );
            BYTECODE.get_or_init(|| b)
        };
        let elemento = |nombre, formato, desde| D3D11_INPUT_ELEMENT_DESC {
            SemanticName: nombre,
            SemanticIndex: 0,
            Format: formato,
            InputSlot: 0,
            AlignedByteOffset: desde,
            InputSlotClass: D3D11_INPUT_PER_VERTEX_DATA,
            InstanceDataStepRate: 0,
        };
        // SAFETY: descriptores y salidas locales; dispositivo vivo de este hilo.
        unsafe {
            let dispositivo = ctx.GetDevice()?;
            let d3d: ID3D11Device = dispositivo
                .cast::<ID2D1Device2>()?
                .GetDxgiDevice()?
                .cast()?;
            let (mut vertice, mut pixel, mut entrada) = (None, None, None);
            d3d.CreateVertexShader(vs, None, Some(&raw mut vertice))?;
            d3d.CreatePixelShader(ps, None, Some(&raw mut pixel))?;
            d3d.CreateInputLayout(
                &[
                    elemento(s!("POSITION"), DXGI_FORMAT_R32G32_FLOAT, 0),
                    elemento(s!("COLOR"), DXGI_FORMAT_R32G32B32A32_FLOAT, 8),
                ],
                vs,
                Some(&raw mut entrada),
            )?;
            let mut desc = D3D11_BLEND_DESC::default();
            desc.RenderTarget[0] = D3D11_RENDER_TARGET_BLEND_DESC {
                BlendEnable: true.into(),
                SrcBlend: D3D11_BLEND_ONE,
                DestBlend: D3D11_BLEND_INV_SRC_ALPHA,
                BlendOp: D3D11_BLEND_OP_ADD,
                SrcBlendAlpha: D3D11_BLEND_ONE,
                DestBlendAlpha: D3D11_BLEND_INV_SRC_ALPHA,
                BlendOpAlpha: D3D11_BLEND_OP_ADD,
                RenderTargetWriteMask: D3D11_COLOR_WRITE_ENABLE_ALL.0 as u8,
            };
            let mut mezcla = None;
            d3d.CreateBlendState(&raw const desc, Some(&raw mut mezcla))?;
            let mut trama = None;
            d3d.CreateRasterizerState(
                &D3D11_RASTERIZER_DESC {
                    FillMode: D3D11_FILL_SOLID,
                    CullMode: D3D11_CULL_NONE,
                    DepthClipEnable: true.into(),
                    MultisampleEnable: true.into(),
                    ..Default::default()
                },
                Some(&raw mut trama),
            )?;
            Ok(Self {
                dispositivo,
                d3d,
                vertice,
                pixel,
                entrada,
                mezcla,
                trama,
                vertices: None,
                texturas: None,
                pendiente: false,
                lista: Vec::new(),
            })
        }
    }
    fn texturas(&mut self, ctx: &ID2D1DeviceContext, ancho: u32, alto: u32) -> Resultado<()> {
        let actual = self.texturas.as_ref().map_or([0, 0], |t| t.tamano);
        if actual[0] >= ancho && actual[1] >= alto {
            return Ok(());
        }
        // En pasos de 16: un pico más alto no crea texturas en cada foto.
        let mut tamano = [
            actual[0].max(ancho.next_multiple_of(16)),
            actual[1].max(alto.next_multiple_of(16)),
        ];
        if tamano[0] * tamano[1] > TOPE_GUARDADO {
            tamano = [ancho, alto];
        }
        #[cfg(test)]
        CREADOS.with(|c| c.set(c.get() + 1));
        let crear = |muestras: u32, calidad: u32, usos: u32| -> Resultado<ID3D11Texture2D> {
            let mut textura = None;
            // SAFETY: descriptor y salida locales.
            unsafe {
                self.d3d.CreateTexture2D(
                    &D3D11_TEXTURE2D_DESC {
                        Width: tamano[0],
                        Height: tamano[1],
                        MipLevels: 1,
                        ArraySize: 1,
                        Format: DXGI_FORMAT_B8G8R8A8_UNORM,
                        SampleDesc: DXGI_SAMPLE_DESC {
                            Count: muestras,
                            Quality: calidad,
                        },
                        BindFlags: usos,
                        ..Default::default()
                    },
                    None,
                    Some(&raw mut textura),
                )?;
            }
            textura.ok_or(Error::Entrada("Textura de figuras ausente"))
        };
        let destino = D3D11_BIND_RENDER_TARGET.0 as u32;
        let muestras = crear(4, D3D11_STANDARD_MULTISAMPLE_PATTERN.0 as u32, destino)?;
        let media = crear(1, 0, destino | D3D11_BIND_SHADER_RESOURCE.0 as u32)?;
        let mut vista = None;
        // SAFETY: texturas recién creadas del mismo dispositivo que `ctx`.
        let mapa = unsafe {
            self.d3d
                .CreateRenderTargetView(&muestras, None, Some(&raw mut vista))?;
            let superficie: IDXGISurface = media.cast()?;
            ctx.CreateBitmapFromDxgiSurface(&superficie, Some(&propiedades(false)))?
        };
        self.texturas = Some(Texturas {
            muestras,
            vista,
            media,
            mapa,
            tamano,
        });
        Ok(())
    }
    fn vertices(&mut self) -> Resultado<ID3D11Buffer> {
        let bytes = size_of_val(self.lista.as_slice()) as u32;
        if self.vertices.as_ref().is_none_or(|(_, t)| *t < bytes) {
            let tamano = bytes.next_power_of_two().max(16 * 1024);
            let mut buffer = None;
            // SAFETY: descriptor y salida locales.
            unsafe {
                self.d3d.CreateBuffer(
                    &D3D11_BUFFER_DESC {
                        ByteWidth: tamano,
                        Usage: D3D11_USAGE_DYNAMIC,
                        BindFlags: D3D11_BIND_VERTEX_BUFFER.0 as u32,
                        CPUAccessFlags: D3D11_CPU_ACCESS_WRITE.0 as u32,
                        ..Default::default()
                    },
                    None,
                    Some(&raw mut buffer),
                )?;
            }
            self.vertices = Some((buffer.ok_or(Error::Entrada("Vértices ausentes"))?, tamano));
        }
        let (buffer, _) = self
            .vertices
            .as_ref()
            .ok_or(Error::Entrada("Vértices ausentes"))?;
        // SAFETY: el búfer dinámico tiene al menos `bytes`; se desmapea tras copiar.
        unsafe {
            let gpu = self.d3d.GetImmediateContext()?;
            let mut mapa =
                windows::Win32::Graphics::Direct3D11::D3D11_MAPPED_SUBRESOURCE::default();
            gpu.Map(buffer, 0, D3D11_MAP_WRITE_DISCARD, 0, Some(&raw mut mapa))?;
            std::ptr::copy_nonoverlapping(
                self.lista.as_ptr().cast::<u8>(),
                mapa.pData.cast(),
                bytes as usize,
            );
            gpu.Unmap(buffer, 0);
        }
        Ok(buffer.clone())
    }
    /// Pinta `mallas` con su esquina en `(x, y)` y deja la media en `texturas`.
    fn componer(
        &mut self,
        ctx: &ID2D1DeviceContext,
        mallas: &[Malla<'_>],
        [x, y, ancho, alto]: [i32; 4],
    ) -> Resultado<()> {
        if self.pendiente {
            // SAFETY: contexto en BeginDraw: lee la textura antes de reescribirla.
            unsafe { ctx.Flush(None, None)? };
            self.pendiente = false;
        }
        self.texturas(ctx, ancho as u32, alto as u32)?;
        self.lista.clear();
        for malla in mallas {
            let [r, g, b, a] = malla.color;
            // La gráfica redondea a 1/256 de píxel. Hacerlo antes de pasar a la
            // región evita que un mismo vértice caiga distinto en dos regiones; el
            // cuarto de más, que el error de la conversión lo pase al anterior.
            let ajustar =
                |v: f32, desde: i32| (((v - desde as f32) * 256.0).round() + 0.25) / 256.0;
            for p in malla.triangulos.iter().flatten() {
                self.lista.push([
                    ajustar(p[0], x) / ancho as f32 * 2.0 - 1.0,
                    1.0 - ajustar(p[1], y) / alto as f32 * 2.0,
                    r,
                    g,
                    b,
                    a,
                ]);
            }
        }
        let vertices = if self.lista.is_empty() {
            None
        } else {
            Some(self.vertices()?)
        };
        let t = self
            .texturas
            .as_ref()
            .ok_or(Error::Entrada("Texturas ausentes"))?;
        // SAFETY: recursos vivos del mismo dispositivo; se devuelve el estado que se toca.
        unsafe {
            let gpu = self.d3d.GetImmediateContext()?;
            if let Some(vista) = &t.vista {
                gpu.ClearRenderTargetView(vista, &[0.0; 4]);
            }
            if vertices.is_some() {
                gpu.IASetPrimitiveTopology(D3D_PRIMITIVE_TOPOLOGY_TRIANGLELIST);
                gpu.IASetInputLayout(self.entrada.as_ref());
                let (paso, desde) = (size_of::<[f32; 6]>() as u32, 0);
                gpu.IASetVertexBuffers(
                    0,
                    1,
                    Some(&raw const vertices),
                    Some(&raw const paso),
                    Some(&raw const desde),
                );
                gpu.VSSetShader(self.vertice.as_ref(), None);
                gpu.PSSetShader(self.pixel.as_ref(), None);
                gpu.RSSetState(self.trama.as_ref());
                gpu.RSSetViewports(Some(&[D3D11_VIEWPORT {
                    Width: ancho as f32,
                    Height: alto as f32,
                    MaxDepth: 1.0,
                    ..Default::default()
                }]));
                gpu.OMSetBlendState(self.mezcla.as_ref(), None, u32::MAX);
                gpu.OMSetRenderTargets(
                    Some(std::slice::from_ref(&t.vista)),
                    None::<&ID3D11DepthStencilView>,
                );
                gpu.Draw(self.lista.len() as u32, 0);
                gpu.OMSetRenderTargets(None, None::<&ID3D11DepthStencilView>);
                gpu.OMSetBlendState(None, None, u32::MAX);
                gpu.RSSetState(None);
                gpu.IASetInputLayout(None);
            }
            gpu.ResolveSubresource(&t.media, 0, &t.muestras, 0, DXGI_FORMAT_B8G8R8A8_UNORM);
        }
        Ok(())
    }
}
fn propiedades(destino: bool) -> D2D1_BITMAP_PROPERTIES1 {
    D2D1_BITMAP_PROPERTIES1 {
        pixelFormat: D2D1_PIXEL_FORMAT {
            format: DXGI_FORMAT_B8G8R8A8_UNORM,
            alphaMode: D2D1_ALPHA_MODE_PREMULTIPLIED,
        },
        dpiX: 96.0,
        dpiY: 96.0,
        bitmapOptions: if destino {
            D2D1_BITMAP_OPTIONS_TARGET
        } else {
            windows::Win32::Graphics::Direct2D::D2D1_BITMAP_OPTIONS::default()
        },
        ..Default::default()
    }
}

/// Píxeles que tocan las mallas: `[x, y, ancho, alto]`.
fn region(mallas: &[Malla<'_>], recorte: Option<[i32; 4]>) -> Option<[i32; 4]> {
    let mut c = [f32::MAX, f32::MAX, f32::MIN, f32::MIN];
    for p in mallas.iter().flat_map(|m| m.triangulos.iter().flatten()) {
        c = [
            c[0].min(p[0]),
            c[1].min(p[1]),
            c[2].max(p[0]),
            c[3].max(p[1]),
        ];
    }
    let mut r = [
        c[0].floor() as i32,
        c[1].floor() as i32,
        c[2].ceil() as i32,
        c[3].ceil() as i32,
    ];
    if let Some([x, y, ancho, alto]) = recorte {
        r = [
            r[0].max(x),
            r[1].max(y),
            r[2].min(x + ancho),
            r[3].min(y + alto),
        ];
    }
    (r[2] > r[0] && r[3] > r[1]).then(|| [r[0], r[1], r[2] - r[0], r[3] - r[1]])
}

/// Mezcla un grupo de mallas (en píxeles) sobre lo que haya en `ctx`, dentro de
/// `BeginDraw`. `recorte`: únicos píxeles del destino que se tocan.
pub(super) fn pintar_mallas(
    ctx: &ID2D1DeviceContext,
    taller: &CacheTaller,
    mallas: &[Malla<'_>],
    recorte: Option<[i32; 4]>,
) -> Resultado<()> {
    let Some(r) = region(mallas, recorte) else {
        return Ok(());
    };
    let mut guardado = taller.borrow_mut();
    // SAFETY: consulta del dispositivo propio.
    let dispositivo = unsafe { ctx.GetDevice()? };
    if guardado
        .as_ref()
        .is_none_or(|t| t.dispositivo != dispositivo)
    {
        *guardado = Some(Taller::nuevo(ctx)?);
    }
    let taller = guardado
        .as_mut()
        .ok_or(Error::Entrada("Sin taller de figuras"))?;
    taller.componer(ctx, mallas, r)?;
    let t = taller
        .texturas
        .as_ref()
        .ok_or(Error::Entrada("Texturas ausentes"))?;
    let original = leer_matriz(ctx);
    let (mut dpi, mut dpi_y) = (96.0, 96.0);
    let caja = |x: i32, y: i32, por: f32| {
        pintar::rect(Rect {
            x: x as f32 * por,
            y: y as f32 * por,
            ancho: r[2] as f32 * por,
            alto: r[3] as f32 * por,
        })
    };
    // SAFETY: mapa del mismo dispositivo; se repone la matriz del contexto.
    unsafe {
        ctx.GetDpi(&raw mut dpi, &raw mut dpi_y);
        let destino = caja(r[0], r[1], 96.0 / dpi);
        let origen = caja(0, 0, 1.0);
        poner_matriz(ctx, IDENTIDAD);
        if let [
            Malla {
                degradado: Some((pintura, rect)),
                ..
            },
        ] = mallas
        {
            let pincel = pintar::pincel(ctx, &RefCell::default(), pintura, *rect)?;
            pincel.SetTransform(&matriz!(original));
            let modo = ctx.GetAntialiasMode();
            // Lo exige FillOpacityMask; la máscara ya viene suavizada.
            ctx.SetAntialiasMode(D2D1_ANTIALIAS_MODE_ALIASED);
            ctx.FillOpacityMask(
                &t.mapa,
                &pincel,
                Some(&raw const destino),
                Some(&raw const origen),
            );
            ctx.SetAntialiasMode(modo);
        } else {
            ctx.DrawBitmap(
                &t.mapa,
                Some(&raw const destino),
                1.0,
                D2D1_INTERPOLATION_MODE_NEAREST_NEIGHBOR,
                Some(&raw const origen),
                None,
            );
        }
        poner_matriz(ctx, original);
    }
    taller.pendiente = true;
    if t.tamano[0] * t.tamano[1] > TOPE_GUARDADO {
        taller.texturas = None;
        taller.pendiente = false;
    }
    Ok(())
}

/// Un grupo de figuras seguidas. Los degradados van de uno en uno.
pub(super) fn pintar(
    ctx: &ID2D1DeviceContext,
    taller: &CacheTaller,
    piezas: &[Pieza<'_>],
) -> Resultado<()> {
    let m = en_pixeles(ctx);
    let mut grupo: Vec<Malla<'_>> = Vec::new();
    for pieza in piezas {
        for malla in mallas(ctx, pieza, m)? {
            if region(std::slice::from_ref(&malla), None)
                .is_some_and(|r| r[2] > TOPE_LADO || r[3] > TOPE_LADO)
            {
                pintar_mallas(ctx, taller, &grupo, None)?;
                grupo.clear();
                suavizada(ctx, pieza)?;
                break;
            }
            if malla.degradado.is_some() {
                pintar_mallas(ctx, taller, &grupo, None)?;
                grupo.clear();
                pintar_mallas(ctx, taller, &[malla], None)?;
            } else {
                grupo.push(malla);
            }
        }
    }
    pintar_mallas(ctx, taller, &grupo, None)
}

/// Con el suavizado de Direct2D: SVG y figuras enormes.
fn suavizada(ctx: &ID2D1DeviceContext, pieza: &Pieza<'_>) -> Resultado<()> {
    let g = geometria(ctx, pieza.figura, pieza.rect)?;
    // SAFETY: recursos del mismo dispositivo, dentro de BeginDraw.
    unsafe {
        if let Some(p) = pieza.relleno {
            ctx.FillGeometry(
                &g,
                &pintar::pincel(ctx, &RefCell::default(), p, pieza.rect)?,
                None,
            );
        }
        if let Some((pluma, p)) = pieza.borde {
            ctx.DrawGeometry(
                &g,
                &pintar::pincel(ctx, &RefCell::default(), p, pieza.rect)?,
                pluma.ancho,
                &estilo(ctx, pluma)?,
            );
        }
    }
    Ok(())
}

/// Una imagen embebida. El SVG se pinta como hoy: al doble de su tamaño
/// propio, y de ahí se reduce, gira o mueve ese mapa.
pub(super) fn imagen(ctx: &ID2D1DeviceContext, imagen: &Imagen, r: Rect) -> Resultado<()> {
    let r = imagen.encajar(r);
    let [ancho, alto] = imagen.pixeles();
    let tamano = D2D_SIZE_U {
        width: ancho,
        height: alto,
    };
    // SAFETY: mapas del mismo dispositivo; BeginDraw/EndDraw emparejados en el
    // contexto auxiliar; `valida` comprobó que hay ancho × alto × 4 bytes.
    let mapa = unsafe {
        match imagen {
            Imagen::Mapa { bgra, .. } => ctx.CreateBitmap(
                tamano,
                Some(bgra.as_ptr().cast()),
                ancho * 4,
                &propiedades(false),
            )?,
            Imagen::Vectorial { vista, piezas, .. } => {
                let auxiliar = ctx
                    .GetDevice()?
                    .CreateDeviceContext(D2D1_DEVICE_CONTEXT_OPTIONS_NONE)?;
                // `resvg` toma 4 × 4 muestras por píxel: se pinta sin suavizar a
                // cuatro veces el tamaño y se reduce a la mitad dos veces.
                let veces = if ancho.max(alto) <= 1024 { 4 } else { 1 };
                let crear = |veces: u32| {
                    let tamano = D2D_SIZE_U {
                        width: ancho * veces,
                        height: alto * veces,
                    };
                    auxiliar.CreateBitmap(tamano, None, 0, &propiedades(true))
                };
                let mut mapa = crear(veces)?;
                auxiliar.SetTarget(&mapa);
                auxiliar.SetAntialiasMode(if veces == 1 {
                    D2D1_ANTIALIAS_MODE_PER_PRIMITIVE
                } else {
                    D2D1_ANTIALIAS_MODE_ALIASED
                });
                auxiliar.BeginDraw();
                auxiliar.Clear(Some(&D2D1_COLOR_F::default()));
                let todo = imagen.encajar(Rect {
                    x: 0.0,
                    y: 0.0,
                    ancho: (ancho * veces) as f32,
                    alto: (alto * veces) as f32,
                });
                let hecho = piezas
                    .iter()
                    .try_for_each(|p| pieza_svg(&auxiliar, p, todo, todo.ancho / vista[0]));
                for veces in [2, 1].into_iter().filter(|v| *v < veces) {
                    let menor = crear(veces)?;
                    auxiliar.SetTarget(&menor);
                    auxiliar.Clear(Some(&D2D1_COLOR_F::default()));
                    auxiliar.DrawBitmap(
                        &mapa,
                        Some(std::ptr::from_ref(&pintar::rect(Rect {
                            x: 0.0,
                            y: 0.0,
                            ancho: (ancho * veces) as f32,
                            alto: (alto * veces) as f32,
                        }))),
                        1.0,
                        D2D1_INTERPOLATION_MODE_LINEAR,
                        None,
                        None,
                    );
                    mapa = menor;
                }
                let fin = auxiliar.EndDraw(None, None);
                auxiliar.SetTarget(None);
                hecho?;
                fin?;
                mapa
            }
        }
    };
    // SAFETY: rectángulo local; el contexto retiene el mapa hasta usarlo.
    unsafe {
        ctx.DrawBitmap(
            &mapa,
            Some(std::ptr::from_ref(&pintar::rect(r))),
            1.0,
            D2D1_INTERPOLATION_MODE_LINEAR,
            None,
            None,
        );
    }
    Ok(())
}
fn pieza_svg(
    ctx: &ID2D1DeviceContext,
    pieza: &crate::escena::trazos::Pieza,
    r: Rect,
    escala: f32,
) -> Resultado<()> {
    let relleno = pieza.relleno.map(Pintura::Solido);
    let borde = pieza.borde.as_ref().map(|(pluma, c)| {
        let mut pluma = pluma.clone();
        pluma.ancho *= escala;
        for g in &mut pluma.guiones {
            *g *= escala;
        }
        (pluma, Pintura::Solido(*c))
    });
    suavizada(
        ctx,
        &Pieza {
            figura: &pieza.figura,
            rect: r,
            relleno: relleno.as_ref(),
            borde: borde.as_ref().map(|(a, b)| (a, b)),
        },
    )
}
