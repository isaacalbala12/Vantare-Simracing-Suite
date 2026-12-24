use super::{Error, Resultado, ventana::ancho};
use crate::escena::{
    Medidor,
    capas::{Alineacion, Fuente},
};
use std::{borrow::Cow, path::Path, sync::Arc};
use windows::{
    Win32::Graphics::DirectWrite::{
        DWRITE_FACTORY_TYPE_SHARED, DWRITE_FONT_FEATURE,
        DWRITE_FONT_FEATURE_TAG_CONTEXTUAL_ALTERNATES,
        DWRITE_FONT_FEATURE_TAG_CONTEXTUAL_LIGATURES, DWRITE_FONT_FEATURE_TAG_KERNING,
        DWRITE_FONT_FEATURE_TAG_STANDARD_LIGATURES, DWRITE_FONT_FEATURE_TAG_TABULAR_FIGURES,
        DWRITE_FONT_SIMULATIONS_NONE, DWRITE_FONT_STRETCH_NORMAL, DWRITE_FONT_STYLE_NORMAL,
        DWRITE_LINE_SPACING_METHOD_UNIFORM, DWRITE_TEXT_ALIGNMENT_CENTER,
        DWRITE_TEXT_ALIGNMENT_LEADING, DWRITE_TEXT_ALIGNMENT_TRAILING, DWRITE_TEXT_METRICS,
        DWRITE_TEXT_RANGE, DWRITE_WORD_WRAPPING_NO_WRAP, DWriteCreateFactory, IDWriteFactory3,
        IDWriteFactory5, IDWriteFontCollection1, IDWriteFontSetBuilder1,
        IDWriteInMemoryFontFileLoader, IDWriteRenderingParams, IDWriteTextFormat,
        IDWriteTextLayout1, IDWriteTypography,
    },
    core::{Interface, PCWSTR, w},
};

/// Una maqueta ocupa unos 13 KB (512 ≈ 7 MB); en pantalla hay un centenar.
const TOPE_MAQUETAS: usize = 256;
/// Medidas: ocho bytes cada una, y las diferencias repiten valores.
const TOPE_MEDIDAS: usize = 2048;
/// Letras distintas: unas decenas por widget.
const TOPE_FORMATOS: usize = 256;
const TOPE_GLIFOS: usize = 4096;

/// Caché con tope: al llenarse expulsa la cuarta parte que hace más que no se usa.
pub(super) struct Cache<K, V> {
    mapa: std::collections::HashMap<K, (V, u64)>,
    reloj: u64,
    tope: usize,
}

impl<K: std::hash::Hash + Eq, V: Clone> Cache<K, V> {
    pub(super) fn nueva(tope: usize) -> Self {
        Self {
            mapa: std::collections::HashMap::new(),
            reloj: 0,
            tope,
        }
    }

    #[cfg(test)]
    pub(super) fn cuantos(&self) -> usize {
        self.mapa.len()
    }

    pub(super) fn buscar(&mut self, clave: &K) -> Option<V> {
        self.reloj += 1;
        let (valor, uso) = self.mapa.get_mut(clave)?;
        *uso = self.reloj;
        Some(valor.clone())
    }

    pub(super) fn guardar(&mut self, clave: K, valor: V) {
        if self.mapa.len() >= self.tope {
            let mut usos: Vec<u64> = self.mapa.values().map(|(_, uso)| *uso).collect();
            // El tope puede haber bajado: se vacía hasta tres cuartas partes de él.
            let sobran = (usos.len() - self.tope * 3 / 4).min(usos.len() - 1);
            let corte = *usos.select_nth_unstable(sobran).1;
            self.mapa.retain(|_, (_, uso)| *uso > corte);
        }
        self.reloj += 1;
        self.mapa.insert(clave, (valor, self.reloj));
    }
}

/// Texto, fuente (con sus medidas en bits), caja y alineación.
type ClaveMaqueta = (String, Arc<str>, u16, [u32; 5], [bool; 2], u8);

/// Fuente (con sus medidas en bits) y alineación.
type ClaveFormato = (Arc<str>, u16, [u32; 3], bool, u8);
/// Letra, si va en mayúsculas y texto.
type ClaveMedida = (ClaveFormato, bool, String);

/// De dónde salen los TTF.
#[derive(Clone, Copy, Debug)]
pub enum Fuentes<'a> {
    /// Los que van dentro del ejecutable, desde memoria: nada en disco.
    Paquete,
    /// Los `.ttf` de una carpeta (ejemplos y pruebas).
    Carpeta(&'a Path),
}

impl<'a> From<&'a Path> for Fuentes<'a> {
    fn from(carpeta: &'a Path) -> Self {
        Self::Carpeta(carpeta)
    }
}

impl<'a> From<&'a std::path::PathBuf> for Fuentes<'a> {
    fn from(carpeta: &'a std::path::PathBuf) -> Self {
        Self::Carpeta(carpeta)
    }
}

/// Cargador de fuentes en memoria, registrado mientras viva el texto.
struct Cargador(IDWriteFactory5, IDWriteInMemoryFontFileLoader);

impl Drop for Cargador {
    fn drop(&mut self) {
        // SAFETY: registrado en esta misma factoría.
        if let Err(e) = unsafe { self.0.UnregisterFontFileLoader(&self.1) } {
            eprintln!("Soltar el cargador de fuentes: {e}");
        }
    }
}

fn de_carpeta(
    factory: &IDWriteFactory5,
    builder: &IDWriteFontSetBuilder1,
    carpeta: &Path,
) -> Resultado<usize> {
    let mut cantidad = 0;
    for entrada in std::fs::read_dir(carpeta)? {
        let ruta = entrada?.path();
        if ruta
            .extension()
            .is_some_and(|e| e.eq_ignore_ascii_case("ttf"))
        {
            let ruta = ancho(ruta.as_os_str());
            // SAFETY: ruta terminada en nulo, viva durante la llamada.
            unsafe {
                builder
                    .AddFontFile(&factory.CreateFontFileReference(PCWSTR(ruta.as_ptr()), None)?)?;
            }
            cantidad += 1;
        }
    }
    Ok(cantidad)
}

fn de_memoria(factory: &IDWriteFactory5, builder: &IDWriteFontSetBuilder1) -> Resultado<Cargador> {
    // SAFETY: cargador registrado antes de usarlo; sin dueño, DirectWrite copia los bytes.
    unsafe {
        let cargador = factory.CreateInMemoryFontFileLoader()?;
        factory.RegisterFontFileLoader(&cargador)?;
        let cargador = Cargador(factory.clone(), cargador);
        for (_, bytes) in crate::datos::recursos::FUENTES {
            let largo = u32::try_from(bytes.len())
                .map_err(|_| Error::Entrada("Fuente demasiado grande"))?;
            let fichero = cargador.1.CreateInMemoryFontFileReference(
                factory,
                bytes.as_ptr().cast(),
                largo,
                None,
            )?;
            builder.AddFontFile(&fichero)?;
        }
        Ok(cargador)
    }
}

/// Colección privada de todos los TTF del paquete, sin sustitución por fuentes del sistema.
pub struct Texto {
    pub(super) factory: IDWriteFactory3,
    error_medicion: std::cell::RefCell<Option<Error>>,
    fuentes: IDWriteFontCollection1,
    pub(super) parametros: IDWriteRenderingParams,
    /// La escena mide todos los textos en cada foto: sin esto, `DirectWrite`
    /// recorre la familia y crea formato y maqueta cada vez.
    maquetas: std::cell::RefCell<Cache<ClaveMaqueta, IDWriteTextLayout1>>,
    /// Lo que mide cada texto suelto: guardar su maqueta echaría a las que se pintan.
    medidas: std::cell::RefCell<Cache<ClaveMedida, (f32, f32)>>,
    /// Buscar la cara y crear el formato cuesta más que maquetar una cifra.
    formatos: std::cell::RefCell<Cache<ClaveFormato, (IDWriteTextFormat, IDWriteTypography)>>,
    pub(super) glifos: std::cell::RefCell<super::glifos::CacheGlifos>,
    pub(super) figuras: super::figuras::CacheTaller,
    pub(super) colores: super::pintar::CacheColores,
    #[cfg(test)]
    pub(super) creadas: std::cell::Cell<usize>,
    /// Mapas de bits de glifo creados en la gráfica.
    #[cfg(test)]
    pub(super) mapas: std::cell::Cell<usize>,
    /// El último campo: se suelta después de todo lo que usa sus fuentes.
    _cargador: Option<Cargador>,
}

fn fuente_ausente(fuente: &Fuente) -> Error {
    Error::FuenteNoDisponible {
        familia: fuente.familia.to_string(),
        peso: fuente.peso,
    }
}

/// Lo que puede acompañar a las cifras sin que el ancho dependa de cuáles son.
const SIGNOS: &str = "+-−.,: smVL";

/// Con cifras tabulares, «+1.234» mide lo mismo que «+0.000»: así, un número que
/// cambia en cada foto no se vuelve a medir. Rajdhani no las tiene. La prueba
/// `las_cifras_tabulares_miden_igual` recorre todas las combinaciones.
fn con_ceros<'a>(contenido: &'a str, fuente: &Fuente) -> Cow<'a, str> {
    let numero = contenido
        .chars()
        .all(|c| c.is_ascii_digit() || SIGNOS.contains(c));
    if numero && fuente.tabulares && matches!(&*fuente.familia, "Inter" | "Space Mono") {
        contenido.replace(|c: char| c.is_ascii_digit(), "0").into()
    } else {
        contenido.into()
    }
}

fn clave_de_formato(fuente: &Fuente, alineacion: Alineacion) -> ClaveFormato {
    (
        fuente.familia.clone(),
        fuente.peso,
        [fuente.tamano, fuente.interletra, fuente.interlinea].map(f32::to_bits),
        fuente.tabulares,
        alineacion as u8,
    )
}

// Misma referencia Inter y redondeo que efficiency/text.rs. El desplazamiento
// Display (+1 DIP en Vantare) es estilo: el productor lo incorpora en caja.y.
fn linea_base(fuente: &Fuente) -> (f32, f32) {
    let ascenso = (fuente.tamano * 1984.0 / 2048.0).round();
    let descenso = (fuente.tamano * 494.0 / 2048.0).round();
    let altura = if fuente.interlinea > 0.0 {
        fuente.interlinea
    } else {
        ascenso + descenso
    };
    (
        altura,
        ascenso + ((altura - ascenso - descenso) / 2.0).floor(),
    )
}

impl Texto {
    pub fn nuevo<'a>(origen: impl Into<Fuentes<'a>>) -> Resultado<Self> {
        unsafe {
            let factory: IDWriteFactory5 = DWriteCreateFactory(DWRITE_FACTORY_TYPE_SHARED)?;
            let builder = factory.CreateFontSetBuilder()?;
            let cargador = match origen.into() {
                Fuentes::Paquete => Some(de_memoria(&factory, &builder)?),
                Fuentes::Carpeta(carpeta) => {
                    if de_carpeta(&factory, &builder, carpeta)? == 0 {
                        return Err(Error::Entrada(
                            "No hay fuentes TTF en la carpeta configurada",
                        ));
                    }
                    None
                }
            };
            let fuentes = factory
                .cast::<IDWriteFactory3>()?
                .CreateFontCollectionFromFontSet(&builder.CreateFontSet()?)?;
            Ok(Self {
                factory: factory.cast()?,
                error_medicion: std::cell::RefCell::new(None),
                fuentes,
                parametros: factory.CreateRenderingParams()?,
                maquetas: Cache::nueva(TOPE_MAQUETAS).into(),
                medidas: Cache::nueva(TOPE_MEDIDAS).into(),
                formatos: Cache::nueva(TOPE_FORMATOS).into(),
                glifos: Cache::nueva(TOPE_GLIFOS).into(),
                figuras: std::cell::RefCell::default(),
                colores: std::cell::RefCell::default(),
                #[cfg(test)]
                creadas: std::cell::Cell::default(),
                #[cfg(test)]
                mapas: std::cell::Cell::default(),
                _cargador: cargador,
            })
        }
    }

    /// Cada ventana tiene su centenar de textos: el tope es por ventana.
    pub(super) fn repartir(&self, ventanas: usize) {
        self.maquetas.borrow_mut().tope = TOPE_MAQUETAS * ventanas.max(1);
    }

    /// Tras cambiar de dispositivo gráfico: nada de lo suyo vale ya.
    pub(super) fn olvidar_glifos(&self) {
        *self.glifos.borrow_mut() = Cache::nueva(TOPE_GLIFOS);
        *self.figuras.borrow_mut() = None;
        *self.colores.borrow_mut() = None;
    }

    pub fn tomar_error_medicion(&self) -> Option<Error> {
        self.error_medicion.borrow_mut().take()
    }
    fn formato(
        &self,
        fuente: &Fuente,
        alineacion: Alineacion,
    ) -> Resultado<(IDWriteTextFormat, IDWriteTypography)> {
        let clave = clave_de_formato(fuente, alineacion);
        if let Some(formato) = self.formatos.borrow_mut().buscar(&clave) {
            return Ok(formato);
        }
        let formato = (
            self.crear_formato(fuente, alineacion)?,
            self.crear_tipografia(fuente)?,
        );
        self.formatos.borrow_mut().guardar(clave, formato.clone());
        Ok(formato)
    }

    fn crear_formato(
        &self,
        fuente: &Fuente,
        alineacion: Alineacion,
    ) -> Resultado<IDWriteTextFormat> {
        if ![fuente.tamano, fuente.interletra, fuente.interlinea]
            .iter()
            .all(|v| v.is_finite())
            || fuente.tamano <= 0.0
            || fuente.interlinea < 0.0
        {
            return Err(Error::TextoInvalido);
        }
        let (nombre, peso) = if &*fuente.familia == "Inter" {
            (format!("Inter W{}", fuente.peso), 400)
        } else {
            (fuente.familia.to_string(), fuente.peso)
        };
        let mut nombre: Vec<u16> = nombre.encode_utf16().chain(Some(0)).collect();
        unsafe {
            let mut indice = 0;
            let mut existe = windows::core::BOOL::default();
            self.fuentes.FindFamilyName(
                PCWSTR(nombre.as_ptr()),
                &raw mut indice,
                &raw mut existe,
            )?;
            if !existe.as_bool() && &*fuente.familia == "Rajdhani" {
                nombre = "Rajdhani SemiBold".encode_utf16().chain(Some(0)).collect();
                self.fuentes.FindFamilyName(
                    PCWSTR(nombre.as_ptr()),
                    &raw mut indice,
                    &raw mut existe,
                )?;
            }
            if !existe.as_bool() {
                return Err(fuente_ausente(fuente));
            }
            let familia = self.fuentes.GetFontFamily(indice)?;
            // Enumerar caras reales: GetFirstMatchingFont puede devolver una cara
            // sintetizada cuyo GetWeight ya coincide con el peso inexistente.
            let mut elegida = None;
            for indice in 0..familia.GetFontCount() {
                let cara = familia.GetFont(indice)?;
                if (&*fuente.familia == "Inter" || cara.GetWeight().0 == i32::from(peso))
                    && cara.GetStyle() == DWRITE_FONT_STYLE_NORMAL
                    && cara.GetStretch() == DWRITE_FONT_STRETCH_NORMAL
                    && cara.GetSimulations() == DWRITE_FONT_SIMULATIONS_NONE
                {
                    elegida = Some(cara);
                    break;
                }
            }
            let cara = elegida.ok_or_else(|| fuente_ausente(fuente))?;
            let peso_real = cara.GetWeight();
            let formato = self.factory.CreateTextFormat(
                PCWSTR(nombre.as_ptr()),
                &self.fuentes,
                peso_real,
                DWRITE_FONT_STYLE_NORMAL,
                DWRITE_FONT_STRETCH_NORMAL,
                fuente.tamano,
                w!("es-ES"),
            )?;
            formato.SetWordWrapping(DWRITE_WORD_WRAPPING_NO_WRAP)?;
            formato.SetTextAlignment(match alineacion {
                Alineacion::Inicio => DWRITE_TEXT_ALIGNMENT_LEADING,
                Alineacion::Centro => DWRITE_TEXT_ALIGNMENT_CENTER,
                Alineacion::Fin => DWRITE_TEXT_ALIGNMENT_TRAILING,
            })?;
            let (altura, base) = linea_base(fuente);
            formato.SetLineSpacing(DWRITE_LINE_SPACING_METHOD_UNIFORM, altura, base)?;
            Ok(formato)
        }
    }

    fn crear_tipografia(&self, fuente: &Fuente) -> Resultado<IDWriteTypography> {
        unsafe {
            let tipografia = self.factory.CreateTypography()?;
            // Fijar una tipografía apaga las variantes por defecto; GPUI las
            // mantiene (`calt` sube «+», «−» y «:» entre cifras en Inter).
            for etiqueta in [
                DWRITE_FONT_FEATURE_TAG_CONTEXTUAL_ALTERNATES,
                DWRITE_FONT_FEATURE_TAG_STANDARD_LIGATURES,
                DWRITE_FONT_FEATURE_TAG_CONTEXTUAL_LIGATURES,
            ] {
                tipografia.AddFontFeature(DWRITE_FONT_FEATURE {
                    nameTag: etiqueta,
                    parameter: 1,
                })?;
            }
            tipografia.AddFontFeature(DWRITE_FONT_FEATURE {
                nameTag: DWRITE_FONT_FEATURE_TAG_KERNING,
                parameter: 1,
            })?;
            tipografia.AddFontFeature(DWRITE_FONT_FEATURE {
                nameTag: DWRITE_FONT_FEATURE_TAG_TABULAR_FIGURES,
                parameter: u32::from(fuente.tabulares),
            })?;
            Ok(tipografia)
        }
    }

    fn crear_layout(
        &self,
        contenido: &str,
        fuente: &Fuente,
        (formato, tipografia): &(IDWriteTextFormat, IDWriteTypography),
        ancho: f32,
        alto: f32,
    ) -> Resultado<IDWriteTextLayout1> {
        let caracteres: Vec<u16> = contenido.encode_utf16().collect();
        unsafe {
            let layout: IDWriteTextLayout1 = self
                .factory
                .CreateTextLayout(&caracteres, formato, ancho, alto)?
                .cast()?;
            let rango = DWRITE_TEXT_RANGE {
                startPosition: 0,
                length: u32::try_from(caracteres.len())
                    .map_err(|_| Error::Entrada("Texto demasiado largo"))?,
            };
            // GPUI desplaza i*tracking y cuenta también el espacio tras el último carácter.
            layout.SetCharacterSpacing(0.0, fuente.interletra, 0.0, rango)?;
            layout.SetTypography(tipografia, rango)?;
            Ok(layout)
        }
    }

    pub(super) fn layout(
        &self,
        contenido: &str,
        fuente: &Fuente,
        ancho: f32,
        alto: f32,
        alineacion: Alineacion,
    ) -> Resultado<IDWriteTextLayout1> {
        let clave = (
            contenido.to_owned(),
            fuente.familia.clone(),
            fuente.peso,
            [
                fuente.tamano,
                fuente.interletra,
                fuente.interlinea,
                ancho,
                alto,
            ]
            .map(f32::to_bits),
            [fuente.tabulares, fuente.mayusculas],
            alineacion as u8,
        );
        if let Some(layout) = self.maquetas.borrow_mut().buscar(&clave) {
            return Ok(layout);
        }
        let layout = self.maquetar(contenido, fuente, ancho, alto, alineacion)?;
        #[cfg(test)]
        self.creadas.set(self.creadas.get() + 1);
        self.maquetas.borrow_mut().guardar(clave, layout.clone());
        Ok(layout)
    }

    fn maquetar(
        &self,
        contenido: &str,
        fuente: &Fuente,
        ancho: f32,
        alto: f32,
        alineacion: Alineacion,
    ) -> Resultado<IDWriteTextLayout1> {
        let contenido = if fuente.mayusculas {
            contenido.to_uppercase()
        } else {
            contenido.to_owned()
        };
        let caracteres: Vec<char> = contenido.chars().collect();
        if caracteres.len() > 256 {
            return Err(Error::Entrada("Texto de capa: máximo 256 caracteres"));
        }
        let formato = self.formato(fuente, alineacion)?;
        let layout = self.crear_layout(&contenido, fuente, &formato, ancho, alto)?;
        if medidas(&layout)?.widthIncludingTrailingWhitespace <= ancho + 0.01 {
            return Ok(layout);
        }
        // Mismo ajuste por caracteres y tolerancia que fit_measured de GPUI.
        for cuantos in (0..caracteres.len()).rev() {
            let candidato = caracteres[..cuantos].iter().collect::<String>() + "…";
            let layout = self.crear_layout(&candidato, fuente, &formato, ancho, alto)?;
            if medidas(&layout)?.widthIncludingTrailingWhitespace <= ancho + 0.01 {
                return Ok(layout);
            }
        }
        self.crear_layout("", fuente, &formato, ancho, alto)
    }

    pub fn medir_resultado(&self, contenido: &str, fuente: &Fuente) -> Resultado<(f32, f32)> {
        let contenido = &*con_ceros(contenido, fuente);
        let clave = (
            clave_de_formato(fuente, Alineacion::Inicio),
            fuente.mayusculas,
            contenido.to_owned(),
        );
        if let Some(medido) = self.medidas.borrow_mut().buscar(&clave) {
            return Ok(medido);
        }
        let sin_tope = 1_000_000.0;
        let layout = self.maquetar(contenido, fuente, sin_tope, sin_tope, Alineacion::Inicio)?;
        #[cfg(test)]
        self.creadas.set(self.creadas.get() + 1);
        let medidas = medidas(&layout)?;
        let medido = (medidas.widthIncludingTrailingWhitespace, medidas.height);
        self.medidas.borrow_mut().guardar(clave, medido);
        Ok(medido)
    }
}
fn medidas(layout: &IDWriteTextLayout1) -> Resultado<DWRITE_TEXT_METRICS> {
    let mut medidas = DWRITE_TEXT_METRICS::default();
    unsafe {
        layout.GetMetrics(&raw mut medidas)?;
    }
    Ok(medidas)
}
/// El texto compartido entre ventanas.
impl Medidor for std::rc::Rc<Texto> {
    fn medir(&self, contenido: &str, fuente: &Fuente) -> (f32, f32) {
        self.as_ref().medir(contenido, fuente)
    }
}

impl Medidor for Texto {
    fn medir(&self, contenido: &str, fuente: &Fuente) -> (f32, f32) {
        match self.medir_resultado(contenido, fuente) {
            Ok(m) => m,
            Err(e) => {
                let mut error = self.error_medicion.borrow_mut();
                if error.is_none() {
                    *error = Some(e);
                }
                // No propaga NaN/infinito a la maquetación; aplicar devuelve el error tipado.
                (0.0, 0.0)
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    fn fuente(familia: &str, peso: u16) -> Fuente {
        Fuente {
            familia: familia.into(),
            peso,
            tamano: 16.0,
            interletra: 0.0,
            interlinea: 24.0,
            tabulares: true,
            mayusculas: false,
        }
    }
    #[test]
    fn medir_otra_vez_el_mismo_texto_no_crea_otra_maqueta() -> Resultado<()> {
        let texto = Texto::nuevo(Path::new(concat!(
            env!("CARGO_MANIFEST_DIR"),
            "/../ui/assets/fonts"
        )))?;
        let fuente = fuente("Inter", 400);
        let primera = texto.medir_resultado("+1,3", &fuente)?;
        for _ in 0..100 {
            assert_eq!(texto.medir_resultado("+1,3", &fuente)?, primera);
        }
        assert_eq!(texto.creadas.get(), 1);
        // Lo que se sigue usando no se expulsa aunque pasen miles de textos.
        for n in 0..TOPE_MEDIDAS * 2 {
            texto.medir_resultado(&format!("x{n}"), &fuente)?;
            texto.medir_resultado("+1,3", &fuente)?;
        }
        assert!(texto.medidas.borrow().mapa.len() <= TOPE_MEDIDAS);
        assert_eq!(texto.creadas.replace(0), 1 + TOPE_MEDIDAS * 2);
        // Medir no guarda maquetas; las que se pintan tienen su propio tope.
        assert!(texto.maquetas.borrow().mapa.is_empty());
        let pintar = |t: &str| texto.layout(t, &fuente, 80.0, 20.0, Alineacion::Inicio);
        for n in 0..TOPE_MAQUETAS * 3 {
            pintar(&format!("x{n}"))?;
            pintar("+1,3")?;
        }
        assert!(texto.maquetas.borrow().mapa.len() <= TOPE_MAQUETAS);
        assert_eq!(texto.creadas.get(), 1 + TOPE_MAQUETAS * 3);
        Ok(())
    }
    #[test]
    fn las_cifras_tabulares_miden_igual() -> Resultado<()> {
        let texto = Texto::nuevo(Fuentes::Paquete)?;
        let letras: Vec<char> = ('0'..='9').chain(SIGNOS.chars()).collect();
        let mut fuentes: Vec<_> = [400, 500, 600, 650, 700, 750, 800]
            .map(|peso| fuente("Inter", peso))
            .into();
        fuentes.push(fuente("Space Mono", 400));
        for f in &mut fuentes {
            f.tabulares = true;
            f.interletra = -0.35;
            let mide = |t: &str| -> Resultado<u32> {
                let layout = texto.maquetar(t, f, 1.0e6, 1.0e6, Alineacion::Inicio)?;
                Ok(medidas(&layout)?.widthIncludingTrailingWhitespace.to_bits())
            };
            let mut ceros = std::collections::HashMap::new();
            // El ancho solo depende de las vecinas; y alguna larga, por la suma.
            let ternas = letras.iter().flat_map(|a| {
                let letras = &letras;
                letras
                    .iter()
                    .flat_map(move |b| letras.iter().map(move |c| String::from_iter([a, b, c])))
            });
            let largas = [
                "+12.345s",
                "−1:23.456",
                "1:59:07.891",
                "+98 V",
                "123.4, 567.8 m",
            ];
            for t in ternas.chain(largas.map(String::from)) {
                let con_ceros = con_ceros(&t, f).into_owned();
                if t == con_ceros {
                    continue;
                }
                let cero = match ceros.get(&con_ceros) {
                    Some(ancho) => *ancho,
                    None => mide(&con_ceros)?,
                };
                assert_eq!(mide(&t)?, cero, "{} {}: {t}", f.familia, f.peso);
                ceros.insert(con_ceros, cero);
            }
        }
        // Y donde no es verdad, no se hace.
        assert_eq!(con_ceros("+1.234", &fuente("Rajdhani", 600)), "+1.234");
        Ok(())
    }
    #[test]
    fn mide_las_tres_familias_del_paquete_y_rechaza_pesos_inexistentes() -> Resultado<()> {
        let texto = Texto::nuevo(Path::new(concat!(
            env!("CARGO_MANIFEST_DIR"),
            "/../ui/assets/fonts"
        )))?;
        for (familia, peso) in [
            ("Inter", 400),
            ("Inter", 500),
            ("Inter", 650),
            ("Inter", 800),
            ("Rajdhani", 600),
            ("Space Mono", 400),
        ] {
            let fuente = fuente(familia, peso);
            let formato = texto.formato(&fuente, Alineacion::Inicio)?;
            eprintln!("Fuente {familia} {peso}: peso nativo {}", unsafe {
                formato.0.GetFontWeight().0
            });
            let (unos, alto) = texto.medir_resultado("1111", &fuente)?;
            let (ochos, _) = texto.medir_resultado("8888", &fuente)?;
            assert!(unos > 0.0 && alto > 0.0);
            if familia == "Rajdhani" {
                // El TTF incluido no tiene tnum: GPUI y DirectWrite conservan
                // sus cifras proporcionales aunque se solicite esa característica.
                assert!((unos - ochos).abs() > 1.0);
            } else {
                assert!(
                    (unos - ochos).abs() < 0.01,
                    "familia {familia} peso {peso}: {unos} frente a {ochos}"
                );
            }
        }
        for (familia, peso) in [
            ("Inter", 900),
            ("Rajdhani", 400),
            ("Space Mono", 700),
            ("NoExiste", 400),
        ] {
            assert!(matches!(
                texto.medir_resultado("texto", &fuente(familia, peso)),
                Err(Error::FuenteNoDisponible { .. })
            ));
        }
        let normal = fuente("Inter", 400);
        let mut espaciada = normal.clone();
        espaciada.interletra = 1.0;
        let ancho = texto.medir_resultado("ABCD", &normal)?.0;
        let ancho_espaciado = texto.medir_resultado("ABCD", &espaciada)?.0;
        assert!((ancho_espaciado - ancho - 4.0).abs() < 0.01);
        Ok(())
    }
}
