// Tamaños y banderas de Direct3D, ya validados como positivos y pequeños.
#![allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
use super::{Error, Resultado, pintar, tiempo};
use crate::escena::capas::{Efecto, Instante, Parametro, Rect, Shader};
use std::sync::OnceLock;
use windows::{
    Win32::Graphics::{
        Direct2D::{
            Common::{D2D1_ALPHA_MODE_PREMULTIPLIED, D2D1_PIXEL_FORMAT},
            D2D1_BITMAP_PROPERTIES1, D2D1_INTERPOLATION_MODE_LINEAR, ID2D1Device2,
            ID2D1DeviceContext,
        },
        Direct3D::{D3D_PRIMITIVE_TOPOLOGY_TRIANGLELIST, Fxc::D3DCompile},
        Direct3D11::{
            D3D11_BIND_CONSTANT_BUFFER, D3D11_BIND_RENDER_TARGET, D3D11_BIND_SHADER_RESOURCE,
            D3D11_BUFFER_DESC, D3D11_SUBRESOURCE_DATA, D3D11_TEXTURE2D_DESC, D3D11_USAGE_IMMUTABLE,
            D3D11_VIEWPORT, ID3D11DepthStencilView, ID3D11Device,
        },
        Dxgi::{
            Common::{DXGI_FORMAT_B8G8R8A8_UNORM, DXGI_SAMPLE_DESC},
            IDXGISurface,
        },
    },
    core::{Interface, PCSTR, s},
};

pub(super) fn validar(efecto: &Efecto) -> Resultado<()> {
    if !efecto.entradas.is_empty() {
        return Err(Error::Entrada("BrilloFila no recibe entradas de imagen"));
    }
    for parametro in [&efecto.parametros.intensidad, &efecto.parametros.centro] {
        let (min, max) = match parametro {
            Parametro::Fijo(v) => (*v, *v),
            Parametro::Animado(curva) if curva.repetir.is_none() => tiempo::rango(curva)?,
            Parametro::Animado(_) => return Err(Error::CurvaInvalida),
        };
        if !(0.0..=1.0).contains(&min) || !(0.0..=1.0).contains(&max) {
            return Err(Error::PropiedadInvalida);
        }
    }
    Ok(())
}

pub(super) fn parametros(efecto: &Efecto, instante: Instante) -> Resultado<[f32; 2]> {
    let valor = |p: &Parametro| match p {
        Parametro::Fijo(v) => Ok(*v),
        Parametro::Animado(curva) => tiempo::evaluar(curva, instante),
    };
    Ok([
        valor(&efecto.parametros.intensidad)?,
        valor(&efecto.parametros.centro)?,
    ])
}

pub(super) fn compilar(fuente: &[u8], entrada: PCSTR, perfil: PCSTR) -> Resultado<Vec<u8>> {
    let mut blob = None;
    // SAFETY: el origen y los parámetros de salida se conservan durante D3DCompile.
    unsafe {
        D3DCompile(
            fuente.as_ptr().cast(),
            fuente.len(),
            s!("overlay.hlsl"),
            None,
            None,
            entrada,
            perfil,
            0,
            0,
            &raw mut blob,
            None,
        )?;
        let blob = blob.ok_or(Error::Entrada("D3DCompile no devolvió bytecode"))?;
        Ok(
            std::slice::from_raw_parts(blob.GetBufferPointer().cast(), blob.GetBufferSize())
                .to_vec(),
        )
    }
}

fn shaders(shader: Shader) -> Resultado<&'static (Vec<u8>, Vec<u8>)> {
    static BRILLO: OnceLock<(Vec<u8>, Vec<u8>)> = OnceLock::new();
    match shader {
        Shader::BrilloFila => {
            if let Some(shaders) = BRILLO.get() {
                return Ok(shaders);
            }
            let fuente = include_bytes!("brillo.hlsl");
            let bytecode = (
                compilar(fuente, s!("vs"), s!("vs_4_0"))?,
                compilar(fuente, s!("ps"), s!("ps_4_0"))?,
            );
            Ok(BRILLO.get_or_init(|| bytecode))
        }
    }
}

pub(super) fn dibujar(
    ctx: &ID2D1DeviceContext,
    rect: Rect,
    efecto: &Efecto,
    instante: Instante,
) -> Resultado<()> {
    let [intensidad, centro] = parametros(efecto, instante)?;
    if intensidad == 0.0 {
        return Ok(());
    }
    let bytecode = shaders(efecto.shader)?;
    let constantes = [intensidad, centro, 0.0, 0.0];
    // SAFETY: textura y contexto D2D comparten dispositivo DXGI. Todos los descriptores
    // y datos están vivos durante las llamadas; D3D copia los datos iniciales del buffer.
    unsafe {
        let d2d: ID2D1Device2 = ctx.GetDevice()?.cast()?;
        let d3d: ID3D11Device = d2d.GetDxgiDevice()?.cast()?;
        let mut dpi_x = 96.0;
        let mut dpi_y = 96.0;
        ctx.GetDpi(&raw mut dpi_x, &raw mut dpi_y);
        let ancho = (rect.ancho * dpi_x / 96.0).ceil().clamp(1.0, 4096.0);
        let alto = (rect.alto * dpi_y / 96.0).ceil().clamp(1.0, 4096.0);
        let mut textura = None;
        d3d.CreateTexture2D(
            &D3D11_TEXTURE2D_DESC {
                Width: ancho as u32,
                Height: alto as u32,
                MipLevels: 1,
                ArraySize: 1,
                Format: DXGI_FORMAT_B8G8R8A8_UNORM,
                SampleDesc: DXGI_SAMPLE_DESC {
                    Count: 1,
                    Quality: 0,
                },
                BindFlags: (D3D11_BIND_RENDER_TARGET | D3D11_BIND_SHADER_RESOURCE).0 as u32,
                ..Default::default()
            },
            None,
            Some(&raw mut textura),
        )?;
        let textura = textura.ok_or(Error::Entrada("Textura del efecto ausente"))?;
        let mut salida = None;
        d3d.CreateRenderTargetView(&textura, None, Some(&raw mut salida))?;
        let mut vertice = None;
        d3d.CreateVertexShader(&bytecode.0, None, Some(&raw mut vertice))?;
        let mut pixel = None;
        d3d.CreatePixelShader(&bytecode.1, None, Some(&raw mut pixel))?;
        let mut buffer = None;
        d3d.CreateBuffer(
            &D3D11_BUFFER_DESC {
                ByteWidth: 16,
                Usage: D3D11_USAGE_IMMUTABLE,
                BindFlags: D3D11_BIND_CONSTANT_BUFFER.0 as u32,
                ..Default::default()
            },
            Some(&D3D11_SUBRESOURCE_DATA {
                pSysMem: constantes.as_ptr().cast(),
                ..Default::default()
            }),
            Some(&raw mut buffer),
        )?;
        let gpu = d3d.GetImmediateContext()?;
        gpu.IASetPrimitiveTopology(D3D_PRIMITIVE_TOPOLOGY_TRIANGLELIST);
        gpu.VSSetShader(vertice.as_ref(), None);
        gpu.PSSetShader(pixel.as_ref(), None);
        gpu.PSSetConstantBuffers(0, Some(&[buffer]));
        gpu.RSSetViewports(Some(&[D3D11_VIEWPORT {
            Width: ancho,
            Height: alto,
            MaxDepth: 1.0,
            ..Default::default()
        }]));
        gpu.OMSetRenderTargets(Some(&[salida]), None::<&ID3D11DepthStencilView>);
        gpu.Draw(3, 0);
        gpu.OMSetRenderTargets(None, None::<&ID3D11DepthStencilView>);
        let superficie: IDXGISurface = textura.cast()?;
        let bitmap = ctx.CreateBitmapFromDxgiSurface(
            &superficie,
            Some(&D2D1_BITMAP_PROPERTIES1 {
                pixelFormat: D2D1_PIXEL_FORMAT {
                    format: DXGI_FORMAT_B8G8R8A8_UNORM,
                    alphaMode: D2D1_ALPHA_MODE_PREMULTIPLIED,
                },
                dpiX: dpi_x,
                dpiY: dpi_y,
                ..Default::default()
            }),
        )?;
        ctx.DrawBitmap(
            &bitmap,
            Some(&pintar::rect(rect)),
            1.0,
            D2D1_INTERPOLATION_MODE_LINEAR,
            None,
            None,
        );
    }
    Ok(())
}

fn curvas(
    dibujo: &crate::escena::capas::Dibujo,
) -> impl Iterator<Item = &crate::escena::capas::Curva> {
    let parametros = match dibujo {
        crate::escena::capas::Dibujo::CapaD3d11 { efecto, .. } => Some(&efecto.parametros),
        _ => None,
    };
    parametros
        .into_iter()
        .flat_map(|p| [&p.intensidad, &p.centro])
        .filter_map(|p| match p {
            Parametro::Animado(curva) => Some(curva),
            Parametro::Fijo(_) => None,
        })
}

impl super::Plataforma {
    /// Inicio del primer intervalo de efecto pendiente de rasterizar.
    pub fn proximo_efecto(&self) -> Option<Instante> {
        self.capas
            .values()
            .filter_map(|c| c.efecto_en.map(|t| (c, t)))
            .flat_map(|(c, t)| {
                c.dibujos.iter().flat_map(curvas).filter_map(move |curva| {
                    (t.0 < curva.inicio.0 + curva.fin).then_some(Instante(t.0.max(curva.inicio.0)))
                })
            })
            .min_by(|a, b| a.0.total_cmp(&b.0))
    }

    /// Solo actualiza las superficies cuyos parámetros cambiaron.
    #[allow(clippy::float_cmp)] // Solo interesa si el parámetro cambió, bit a bit.
    pub fn avanzar_efectos(&mut self, instante: Instante) -> Resultado<()> {
        use crate::escena::capas::Dibujo;
        let mut repintar = Vec::new();
        for (id, capa) in &mut self.capas {
            let Some(anterior) = capa.efecto_en else {
                continue;
            };
            if instante.0 <= anterior.0 {
                continue;
            }
            for dibujo in &capa.dibujos {
                if let Dibujo::CapaD3d11 { efecto, .. } = dibujo
                    && parametros(efecto, anterior)? != parametros(efecto, instante)?
                {
                    repintar.push(*id);
                    break;
                }
            }
            capa.efecto_en = Some(instante);
        }
        if repintar.is_empty() {
            return Ok(());
        }
        let resultado = (|| {
            for id in repintar {
                self.repintar_en(id, instante)?;
            }
            self.confirmar()
        })();
        self.finalizar_lote(resultado)
    }
}

#[cfg(test)]
#[test]
fn brillo_compila_y_su_parametro_animado_termina() -> Resultado<()> {
    use crate::escena::capas::{Curva, ParametrosBrillo, Tramo};
    let efecto = Efecto {
        shader: Shader::BrilloFila,
        parametros: ParametrosBrillo {
            intensidad: Parametro::Animado(Curva {
                inicio: Instante(10.0),
                fin: 1.0,
                final_: 0.75,
                repetir: None,
                tramos: vec![Tramo {
                    desde: 0.0,
                    a: 0.25,
                    b: 0.5,
                    c: 0.0,
                    d: 0.0,
                }],
            }),
            centro: Parametro::Fijo(0.5),
        },
        entradas: Vec::new(),
    };
    validar(&efecto)?;
    assert_eq!(parametros(&efecto, Instante(10.5))?, [0.5, 0.5]);
    assert_eq!(parametros(&efecto, Instante(12.0))?, [0.75, 0.5]);
    assert_ne!(shaders(efecto.shader)?.1, [] as [u8; 0]);
    Ok(())
}
