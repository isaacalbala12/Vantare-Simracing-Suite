//! La foto cenital del coche que llevas, leída de la instalación de LMU del
//! usuario (`Bin/UI.zip`). Nunca se copia a disco: queda en memoria. Todo lo que
//! falle aquí (sin juego, zip roto o cambiado, Windows sin webp) deja la silueta.
use std::fs::File;
use std::io::{Read, Seek, SeekFrom};
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::sync::mpsc::{Receiver, TryRecvError, channel};

use vantare_domain::VehicleFile;

/// Lo que puede medir el índice del zip y una entrada, comprimida o no.
const TOPE_INDICE: u64 = 16 * 1024 * 1024;
const TOPE_ENTRADA: usize = 4 * 1024 * 1024;
const TOPE_LADO: u32 = 2048;
/// El lienzo de la maqueta: la foto recortada va centrada en él sin ampliarse,
/// así cada coche guarda su tamaño respecto a los demás.
const LIENZO: (f32, f32) = (400.0, 956.0);
/// Más allá no se amplía: no cabría en el tope de una imagen de la receta.
const TOPE_AMPLIACION: f32 = 3.5;

/// La foto ya recortada a lo que se ve, en BGRA premultiplicado.
#[derive(Debug, PartialEq, Eq)]
pub struct Foto {
    pub ancho: u32,
    pub alto: u32,
    pub bgra: Vec<u8>,
}

/// Quién consigue la foto de un coche.
pub type Lector = fn(VehicleFile) -> Option<Foto>;

/// Lee una foto por coche, fuera del hilo que pinta.
pub struct Cargador {
    lector: Lector,
    de: Option<VehicleFile>,
    foto: Option<Arc<Foto>>,
    espera: Option<Receiver<Option<Foto>>>,
    /// Sube cada vez que cambia lo que hay que pintar.
    pub version: usize,
}

impl Cargador {
    pub fn nuevo(lector: Lector) -> Self {
        Self {
            lector,
            de: None,
            foto: None,
            espera: None,
            version: 0,
        }
    }

    pub fn foto(&self) -> Option<&Arc<Foto>> {
        self.foto.as_ref()
    }

    pub fn cargando(&self) -> bool {
        self.espera.is_some()
    }

    /// Con otro coche u otra sesión, la que había ya no es la suya.
    pub fn olvidar(&mut self) {
        (self.de, self.espera) = (None, None);
        if self.foto.take().is_some() {
            self.version += 1;
        }
    }

    /// El coche de ahora. Sin dato se conserva la que hay.
    pub fn pedir(&mut self, fichero: Option<VehicleFile>) {
        if let Some(fichero) = fichero
            && self.de != Some(fichero)
        {
            self.de = Some(fichero);
            if self.foto.take().is_some() {
                self.version += 1;
            }
            self.espera = Some(lanzar(self.lector, fichero));
        }
        self.recoger();
    }

    fn recoger(&mut self) {
        let Some(espera) = &self.espera else { return };
        match espera.try_recv() {
            Err(TryRecvError::Empty) => return,
            Ok(Some(foto)) => {
                self.foto = Some(Arc::new(foto));
                self.version += 1;
            }
            Ok(None) | Err(TryRecvError::Disconnected) => {}
        }
        self.espera = None;
    }
}

fn lanzar(lector: Lector, fichero: VehicleFile) -> Receiver<Option<Foto>> {
    let (manda, recibe) = channel();
    let tarea = move || {
        // Quien ya no la quiere ha soltado el canal.
        let _ = manda.send(lector(fichero));
    };
    // En las pruebas, en el acto: el resultado no depende de quién llegue antes.
    #[cfg(test)]
    tarea();
    #[cfg(not(test))]
    if let Err(e) = std::thread::Builder::new()
        .name("foto-del-coche".into())
        .spawn(tarea)
    {
        eprintln!("foto del coche: {e}");
    }
    recibe
}

/// La foto del juego instalado.
pub fn del_juego(fichero: VehicleFile) -> Option<Foto> {
    let zip = bibliotecas_de_steam()
        .into_iter()
        .map(|b| b.join(r"steamapps\common\Le Mans Ultimate\Bin\UI.zip"))
        .find(|ruta| ruta.is_file())?;
    decodificar(&entrada(&zip, &nombre_en_el_zip(fichero))?)
}

pub fn nombre_en_el_zip(fichero: VehicleFile) -> String {
    format!(
        "start/images/cars/topDownRotated/{}_topDown.webp",
        fichero.as_str()
    )
}

/// Las bibliotecas de Steam, como las busca el lanzador
/// (`native/launcher/src/discovery.rs`), sin traer sus dependencias al motor.
fn bibliotecas_de_steam() -> Vec<PathBuf> {
    let mut raices: Vec<PathBuf> = ruta_de_steam().into_iter().collect();
    for variable in ["ProgramFiles(x86)", "ProgramFiles"] {
        raices.extend(std::env::var_os(variable).map(|v| PathBuf::from(v).join("Steam")));
    }
    let mut bibliotecas = raices.clone();
    for raiz in raices {
        let mut texto = String::new();
        let leido = File::open(raiz.join(r"steamapps\libraryfolders.vdf"))
            .and_then(|f| f.take(1024 * 1024).read_to_string(&mut texto));
        if leido.is_ok() {
            bibliotecas.extend(rutas_del_vdf(&texto).into_iter().filter(|r| local(r)));
        }
    }
    bibliotecas
}

/// Solo discos con letra: una ruta de red no se toca desde un overlay.
fn local(ruta: &Path) -> bool {
    matches!(
        ruta.components().next(),
        Some(std::path::Component::Prefix(p))
            if matches!(p.kind(), std::path::Prefix::Disk(_))
    )
}

/// Los valores de `"path"` de un `libraryfolders.vdf`.
pub fn rutas_del_vdf(texto: &str) -> Vec<PathBuf> {
    texto
        .lines()
        .filter_map(|linea| {
            let mut trozos = linea.split('"');
            let clave = trozos.nth(1)?;
            let valor = trozos.nth(1)?;
            clave
                .eq_ignore_ascii_case("path")
                .then(|| PathBuf::from(valor.replace(r"\\", r"\")))
        })
        .collect()
}

#[cfg(windows)]
fn ruta_de_steam() -> Option<PathBuf> {
    use windows::Win32::System::Registry::{HKEY_CURRENT_USER, RRF_RT_REG_SZ, RegGetValueW};
    use windows::core::w;

    let mut letras = [0_u16; 1024];
    let mut bytes = 2048_u32;
    // SAFETY: el búfer mide `bytes` y la API lo deja terminado en nulo.
    let fallo = unsafe {
        RegGetValueW(
            HKEY_CURRENT_USER,
            w!(r"Software\Valve\Steam"),
            w!("SteamPath"),
            RRF_RT_REG_SZ,
            None,
            Some(letras.as_mut_ptr().cast()),
            Some(&raw mut bytes),
        )
    };
    if fallo.is_err() {
        return None;
    }
    let fin = letras.iter().position(|c| *c == 0)?;
    let ruta = PathBuf::from(String::from_utf16_lossy(&letras[..fin]).replace('/', r"\"));
    local(&ruta).then_some(ruta)
}

#[cfg(not(windows))]
fn ruta_de_steam() -> Option<PathBuf> {
    None
}

fn u16_en(b: &[u8], en: usize) -> Option<usize> {
    let v = b.get(en..en + 2)?;
    Some(usize::from(u16::from_le_bytes([v[0], v[1]])))
}

fn u32_en(b: &[u8], en: usize) -> Option<u32> {
    let v = b.get(en..en + 4)?;
    Some(u32::from_le_bytes([v[0], v[1], v[2], v[3]]))
}

fn tramo(f: &mut File, desde: u64, largo: usize) -> Option<Vec<u8>> {
    let mut bytes = vec![0; largo];
    f.seek(SeekFrom::Start(desde)).ok()?;
    f.read_exact(&mut bytes).ok()?;
    Some(bytes)
}

/// Una sola entrada de un zip: lee el índice del final y solo lo suyo. Sin
/// ZIP64 (el de LMU no llega a sus límites); las barras valen en los dos sentidos.
pub fn entrada(zip: &Path, nombre: &str) -> Option<Vec<u8>> {
    let mut f = File::open(zip).ok()?;
    let total = f.metadata().ok()?.len();
    let largo_cola = usize::try_from(total.min(22 + 65_535)).ok()?;
    let cola = tramo(&mut f, total - largo_cola as u64, largo_cola)?;
    let fin = (0..=cola.len().checked_sub(22)?)
        .rev()
        .find(|&i| u32_en(&cola, i) == Some(0x0605_4b50))?;
    let cuantas = u16_en(&cola, fin + 10)?;
    let mide = u64::from(u32_en(&cola, fin + 12)?);
    let empieza = u64::from(u32_en(&cola, fin + 16)?);
    if mide > TOPE_INDICE || empieza.checked_add(mide)? > total {
        return None;
    }
    let indice = tramo(&mut f, empieza, usize::try_from(mide).ok()?)?;
    let mut en = 0;
    for _ in 0..cuantas {
        if u32_en(&indice, en)? != 0x0201_4b50 {
            return None;
        }
        let largo = u16_en(&indice, en + 28)?;
        let suyo = indice.get(en + 46..en + 46 + largo)?;
        let es = suyo.len() == nombre.len()
            && suyo.iter().zip(nombre.bytes()).all(|(&a, b)| {
                let a = if a == b'\\' { b'/' } else { a };
                a.eq_ignore_ascii_case(&b)
            });
        if es {
            let metodo = u16_en(&indice, en + 10)?;
            let suma = u32_en(&indice, en + 16)?;
            let comprimido = usize::try_from(u32_en(&indice, en + 20)?).ok()?;
            let entero = usize::try_from(u32_en(&indice, en + 24)?).ok()?;
            let local = u64::from(u32_en(&indice, en + 42)?);
            return sacar(&mut f, local, metodo, suma, (comprimido, entero));
        }
        en += 46 + largo + u16_en(&indice, en + 30)? + u16_en(&indice, en + 32)?;
    }
    None
}

fn sacar(
    f: &mut File,
    local: u64,
    metodo: usize,
    suma: u32,
    (comprimido, entero): (usize, usize),
) -> Option<Vec<u8>> {
    if comprimido > TOPE_ENTRADA || entero > TOPE_ENTRADA {
        return None;
    }
    let cabecera = tramo(f, local, 30)?;
    if u32_en(&cabecera, 0)? != 0x0403_4b50 {
        return None;
    }
    let salto = 30 + u16_en(&cabecera, 26)? + u16_en(&cabecera, 28)?;
    let crudo = tramo(f, local + salto as u64, comprimido)?;
    let bytes = match metodo {
        0 => crudo,
        8 => {
            let mut bytes = Vec::with_capacity(entero);
            flate2::read::DeflateDecoder::new(crudo.as_slice())
                .take(entero as u64 + 1)
                .read_to_end(&mut bytes)
                .ok()?;
            bytes
        }
        _ => return None,
    };
    let mut crc = flate2::Crc::new();
    crc.update(&bytes);
    (bytes.len() == entero && crc.sum() == suma).then_some(bytes)
}

/// El webp a BGRA premultiplicado con el códec de Windows, recortado a lo que se
/// ve.
#[cfg(windows)]
pub fn decodificar(webp: &[u8]) -> Option<Foto> {
    use windows::Win32::System::Com::{COINIT_MULTITHREADED, CoInitializeEx, CoUninitialize};

    // SAFETY: se equilibra abajo, después de soltar los objetos COM.
    let com = unsafe { CoInitializeEx(None, COINIT_MULTITHREADED) };
    let foto = wic(webp).ok().flatten();
    if com.is_ok() {
        // SAFETY: pareja del `CoInitializeEx` que ha ido bien.
        unsafe { CoUninitialize() };
    }
    foto
}

#[cfg(windows)]
fn wic(webp: &[u8]) -> windows::core::Result<Option<Foto>> {
    use windows::Win32::Graphics::Imaging::{
        CLSID_WICImagingFactory, GUID_WICPixelFormat32bppPBGRA, IWICImagingFactory,
        WICBitmapDitherTypeNone, WICBitmapPaletteTypeCustom, WICDecodeMetadataCacheOnDemand,
    };
    use windows::Win32::System::Com::{CLSCTX_INPROC_SERVER, CoCreateInstance};

    // SAFETY: llamadas COM con punteros a locales que viven toda la función; el
    // búfer de salida mide justo `ancho * alto * 4`.
    unsafe {
        let fabrica: IWICImagingFactory =
            CoCreateInstance(&CLSID_WICImagingFactory, None, CLSCTX_INPROC_SERVER)?;
        let flujo = fabrica.CreateStream()?;
        flujo.InitializeFromMemory(webp)?;
        let lector = fabrica.CreateDecoderFromStream(
            &flujo,
            std::ptr::null(),
            WICDecodeMetadataCacheOnDemand,
        )?;
        let cuadro = lector.GetFrame(0)?;
        let conversor = fabrica.CreateFormatConverter()?;
        conversor.Initialize(
            &cuadro,
            &GUID_WICPixelFormat32bppPBGRA,
            WICBitmapDitherTypeNone,
            None,
            0.0,
            WICBitmapPaletteTypeCustom,
        )?;
        let (mut ancho, mut alto) = (0, 0);
        conversor.GetSize(&raw mut ancho, &raw mut alto)?;
        if !(1..=TOPE_LADO).contains(&ancho) || !(1..=TOPE_LADO).contains(&alto) {
            return Ok(None);
        }
        let mut bgra = vec![0_u8; ancho as usize * alto as usize * 4];
        conversor.CopyPixels(std::ptr::null(), ancho * 4, &mut bgra)?;
        Ok(recortar(&Foto { ancho, alto, bgra }))
    }
}

#[cfg(not(windows))]
pub fn decodificar(_webp: &[u8]) -> Option<Foto> {
    None
}

/// Al rectángulo de lo que no es transparente; sin nada que ver, `None`.
pub fn recortar(foto: &Foto) -> Option<Foto> {
    let ancho = foto.ancho as usize;
    let (mut x0, mut y0, mut x1, mut y1) = (usize::MAX, usize::MAX, 0, 0);
    for (i, p) in foto.bgra.as_chunks::<4>().0.iter().enumerate() {
        if p[3] > 8 {
            let (x, y) = (i % ancho, i / ancho);
            (x0, y0) = (x0.min(x), y0.min(y));
            (x1, y1) = (x1.max(x + 1), y1.max(y + 1));
        }
    }
    if x1 == 0 {
        return None;
    }
    let mut bgra = Vec::with_capacity((x1 - x0) * (y1 - y0) * 4);
    for y in y0..y1 {
        bgra.extend_from_slice(&foto.bgra[(y * ancho + x0) * 4..(y * ancho + x1) * 4]);
    }
    Some(Foto {
        ancho: u32::try_from(x1 - x0).ok()?,
        alto: u32::try_from(y1 - y0).ok()?,
        bgra,
    })
}

/// Un PNG de `ancho` × `alto` puntos a `zoom` con la foto centrada: reducida
/// promediando áreas, para que no salgan dientes.
#[allow(clippy::cast_precision_loss)] // Imágenes de 2048 de lado como mucho.
pub fn png(foto: &Foto, (ancho, alto): (f32, f32), zoom: f32) -> Vec<u8> {
    let zoom = zoom.min(TOPE_AMPLIACION);
    #[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
    let pixeles = |v: f32| (v * zoom).round().clamp(1.0, 2048.0) as usize;
    let (sale_ancho, sale_alto) = (pixeles(ancho), pixeles(alto));
    let (w, h) = (foto.ancho as f32, foto.alto as f32);
    let escala = (sale_ancho as f32 / LIENZO.0)
        .min(sale_alto as f32 / LIENZO.1)
        .min(sale_ancho as f32 / w)
        .min(sale_alto as f32 / h);
    let origen = (
        (sale_ancho as f32 - w * escala) / 2.0,
        (sale_alto as f32 - h * escala) / 2.0,
    );
    let mut filas = Vec::with_capacity((sale_ancho * 4 + 1) * sale_alto);
    for y in 0..sale_alto {
        filas.push(0); // sin filtro
        for x in 0..sale_ancho {
            filas.extend(muestra(foto, (x, y), origen, escala));
        }
    }
    cerrar_png(sale_ancho, sale_alto, &filas)
}

/// El píxel de salida: la media de lo que cae en él, en RGBA sin premultiplicar.
#[allow(
    clippy::cast_possible_truncation,
    clippy::cast_precision_loss,
    clippy::cast_sign_loss,
    clippy::many_single_char_names
)]
fn muestra(foto: &Foto, (x, y): (usize, usize), origen: (f32, f32), escala: f32) -> [u8; 4] {
    let tramo = |en: usize, origen: f32| {
        let desde = (en as f32 - origen) / escala;
        (desde, desde + 1.0 / escala)
    };
    let (izq, der) = tramo(x, origen.0);
    let (arr, aba) = tramo(y, origen.1);
    let parte = |i: usize, a: f32, b: f32| (b.min(i as f32 + 1.0) - a.max(i as f32)).max(0.0);
    let rango = |a: f32, b: f32, tope: u32| {
        (a.floor().max(0.0) as usize)..(b.ceil().max(0.0) as usize).min(tope as usize)
    };
    let mut suma = [0.0_f32; 4];
    for j in rango(arr, aba, foto.alto) {
        for i in rango(izq, der, foto.ancho) {
            let peso = parte(i, izq, der) * parte(j, arr, aba);
            let p = (j * foto.ancho as usize + i) * 4;
            for (s, v) in suma.iter_mut().zip(&foto.bgra[p..p + 4]) {
                *s += f32::from(*v) * peso;
            }
        }
    }
    // Lo que cae fuera de la foto es transparente: divide el área entera.
    let area = (der - izq) * (aba - arr);
    let [b, g, r, a] = suma.map(|s| s / area);
    let color = |v: f32| {
        if a > 0.0 {
            (v * 255.0 / a).round().clamp(0.0, 255.0) as u8
        } else {
            0
        }
    };
    [
        color(r),
        color(g),
        color(b),
        a.round().clamp(0.0, 255.0) as u8,
    ]
}

fn cerrar_png(ancho: usize, alto: usize, filas: &[u8]) -> Vec<u8> {
    use std::io::Write;

    let mut png = b"\x89PNG\r\n\x1a\n".to_vec();
    let mut trozo = |tipo: &[u8; 4], cuerpo: &[u8]| {
        png.extend(u32::try_from(cuerpo.len()).unwrap_or(0).to_be_bytes());
        png.extend(tipo);
        png.extend(cuerpo);
        let mut crc = flate2::Crc::new();
        crc.update(tipo);
        crc.update(cuerpo);
        png.extend(crc.sum().to_be_bytes());
    };
    let lado = |v: usize| u32::try_from(v).unwrap_or(0).to_be_bytes();
    let mut cabecera = [lado(ancho), lado(alto)].concat();
    cabecera.extend([8, 6, 0, 0, 0]);
    trozo(b"IHDR", &cabecera);
    let mut z = flate2::write::ZlibEncoder::new(Vec::new(), flate2::Compression::fast());
    let datos = z
        .write_all(filas)
        .and_then(|()| z.finish())
        .unwrap_or_default();
    trozo(b"IDAT", &datos);
    trozo(b"IEND", &[]);
    png
}
