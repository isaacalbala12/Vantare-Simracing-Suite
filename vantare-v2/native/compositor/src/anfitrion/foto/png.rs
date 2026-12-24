//! Del PNG del motor al que espera Studio. El motor guarda el color ya
//! multiplicado por la transparencia; un PNG corriente lo lleva sin multiplicar.
use std::io::Write;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicU32, Ordering};

use windows::Win32::Foundation::{GENERIC_READ, GENERIC_WRITE};
use windows::Win32::Graphics::Imaging::{
    CLSID_WICImagingFactory, GUID_ContainerFormatPng, GUID_WICPixelFormat32bppBGRA,
    IWICImagingFactory, WICBitmapEncoderNoCache, WICDecodeMetadataCacheOnDemand,
};
use windows::Win32::System::Com::{CLSCTX_INPROC_SERVER, CoCreateInstance};
use windows::core::HSTRING;

use super::Fallo;

/// Antes de dibujar nada: que se pueda escribir ahí y sin pisar otra foto.
pub fn comprobar_salida(salida: &Path) -> Result<(), Fallo> {
    let carpeta = carpeta_de(salida);
    if !std::fs::metadata(carpeta).map_err(Fallo::captura)?.is_dir() {
        return Err(Fallo::captura("la salida no está en una carpeta"));
    }
    if salida.try_exists().map_err(Fallo::captura)? {
        return Err(Fallo::captura("la salida ya existe y se conserva"));
    }
    Ok(())
}

fn carpeta_de(salida: &Path) -> &Path {
    salida
        .parent()
        .filter(|p| !p.as_os_str().is_empty())
        .unwrap_or(Path::new("."))
}

/// Carpeta de paso, junto a la salida. Se borra al soltarla.
struct Paso(PathBuf);

impl Paso {
    fn nuevo(junto_a: &Path) -> std::io::Result<Self> {
        static SIGUIENTE: AtomicU32 = AtomicU32::new(0);
        let n = SIGUIENTE.fetch_add(1, Ordering::Relaxed);
        let ruta = junto_a.join(format!(".vantare-foto-{}-{n}", std::process::id()));
        std::fs::create_dir(&ruta)?;
        Ok(Self(ruta))
    }
}

impl Drop for Paso {
    fn drop(&mut self) {
        // Es nuestra y acaba de crearse; si no se puede, la barre el Hub.
        let _barrida = std::fs::remove_dir_all(&self.0);
    }
}

/// `dibujar` deja el PNG del motor en la ruta que recibe; en `salida` aparece el
/// corriente, entero o nada.
pub fn publicar(
    salida: &Path,
    tamano: (u32, u32),
    dibujar: impl FnOnce(&Path) -> Result<(), Fallo>,
) -> Result<(), Fallo> {
    let paso = Paso::nuevo(carpeta_de(salida)).map_err(Fallo::captura)?;
    let (del_motor, corriente) = (paso.0.join("motor.png"), paso.0.join("image.png"));
    dibujar(&del_motor)?;
    let mut pixeles = leer(&del_motor, tamano).map_err(Fallo::captura)?;
    sin_multiplicar(&mut pixeles);
    escribir(&corriente, tamano, &pixeles).map_err(Fallo::captura)?;
    let png = std::fs::read(&corriente).map_err(Fallo::captura)?;
    let mut archivo = std::fs::OpenOptions::new()
        .write(true)
        .create_new(true)
        .open(salida)
        .map_err(Fallo::captura)?;
    if let Err(e) = archivo.write_all(&png) {
        drop(archivo);
        let _a_medias = std::fs::remove_file(salida);
        return Err(Fallo::captura(e));
    }
    Ok(())
}

/// El color de verdad de cada píxel BGRA. Lo transparente queda a cero.
#[allow(clippy::cast_possible_truncation)]
fn sin_multiplicar(bgra: &mut [u8]) {
    for pixel in bgra.as_chunks_mut::<4>().0 {
        let alfa = u32::from(pixel[3]);
        for canal in &mut pixel[..3] {
            *canal = (u32::from(*canal) * 255 + alfa / 2)
                .checked_div(alfa)
                .unwrap_or(0)
                .min(255) as u8;
        }
    }
}

fn fabrica() -> windows::core::Result<IWICImagingFactory> {
    // SAFETY: COM lo abre `CapturaSoftware`, que vive mientras se publica.
    unsafe { CoCreateInstance(&CLSID_WICImagingFactory, None, CLSCTX_INPROC_SERVER) }
}

pub(super) fn leer(ruta: &Path, (ancho, alto): (u32, u32)) -> Result<Vec<u8>, String> {
    let mut bytes = vec![0; ancho as usize * alto as usize * 4];
    // SAFETY: `CopyPixels` recibe el largo del destino y no escribe más allá.
    unsafe {
        let imagen = fabrica()
            .and_then(|f| {
                f.CreateDecoderFromFilename(
                    &HSTRING::from(ruta.as_os_str()),
                    None,
                    GENERIC_READ,
                    WICDecodeMetadataCacheOnDemand,
                )
            })
            .and_then(|d| d.GetFrame(0))
            .map_err(|e| e.to_string())?;
        let (mut w, mut h) = (0, 0);
        imagen
            .GetSize(&raw mut w, &raw mut h)
            .map_err(|e| e.to_string())?;
        let formato = imagen.GetPixelFormat().map_err(|e| e.to_string())?;
        if (w, h) != (ancho, alto) || formato != GUID_WICPixelFormat32bppBGRA {
            return Err("la captura no es la pedida".into());
        }
        imagen
            .CopyPixels(std::ptr::null(), ancho * 4, &mut bytes)
            .map_err(|e| e.to_string())?;
    }
    Ok(bytes)
}

fn escribir(ruta: &Path, (ancho, alto): (u32, u32), bgra: &[u8]) -> Result<(), String> {
    let hecho = || -> windows::core::Result<bool> {
        // SAFETY: WIC copia los píxeles antes de volver de `WritePixels`.
        unsafe {
            let fabrica = fabrica()?;
            let archivo = fabrica.CreateStream()?;
            archivo.InitializeFromFilename(&HSTRING::from(ruta.as_os_str()), GENERIC_WRITE.0)?;
            let png = fabrica.CreateEncoder(&GUID_ContainerFormatPng, std::ptr::null())?;
            png.Initialize(&archivo, WICBitmapEncoderNoCache)?;
            let mut cuadro = None;
            png.CreateNewFrame(&raw mut cuadro, std::ptr::null_mut())?;
            let Some(cuadro) = cuadro else {
                return Ok(false);
            };
            cuadro.Initialize(None)?;
            cuadro.SetSize(ancho, alto)?;
            let mut formato = GUID_WICPixelFormat32bppBGRA;
            cuadro.SetPixelFormat(&raw mut formato)?;
            if formato != GUID_WICPixelFormat32bppBGRA {
                return Ok(false);
            }
            cuadro.WritePixels(alto, ancho * 4, bgra)?;
            cuadro.Commit()?;
            png.Commit()?;
        }
        Ok(true)
    };
    match hecho() {
        Ok(true) => Ok(()),
        Ok(false) => Err("Windows no admite PNG con transparencia".into()),
        Err(e) => Err(e.to_string()),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn un_borde_a_medias_recupera_su_color() {
        // Naranja opaco, el mismo al 50 % y al 10 %, ya multiplicados, y nada.
        let mut bgra = [
            20, 120, 240, 255, 10, 60, 120, 128, 2, 12, 24, 26, 0, 0, 0, 0,
        ];
        sin_multiplicar(&mut bgra);
        assert_eq!(bgra[..4], [20, 120, 240, 255]);
        assert_eq!(bgra[4..8], [20, 120, 239, 128]);
        assert_eq!(bgra[8..12], [20, 118, 235, 26]);
        assert_eq!(bgra[12..], [0; 4]);
    }

    #[test]
    fn un_color_mayor_que_su_transparencia_no_da_la_vuelta() {
        let mut bgra = [200, 0, 0, 100, 7, 7, 7, 0];
        sin_multiplicar(&mut bgra);
        assert_eq!(bgra, [255, 0, 0, 100, 0, 0, 0, 0]);
    }
}
