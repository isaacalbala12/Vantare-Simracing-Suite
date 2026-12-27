//! Programa cerrado: solo el cargador puede construirlo; no contiene JSON ejecutable.
use super::{Contrato, Diagnostico, Receta, Sistema};
use crate::escena::{
    ErrorModelo,
    capas::{Alineacion, Color, Fuente, Lado, Pintura, Propiedad},
    trazos::{Figura, Imagen, Muestra, Pluma, TOPE_PUNTOS, TOPE_SENALES, Traza},
};
use serde::Deserialize;
use serde_json::Value;
use std::{cell::Cell, rc::Rc, sync::Arc};

/// La carga es la única entrada: no se puede deserializar un programa sin validar.
/// ```compile_fail
/// let _: vantare_compositor::receta::Programa = serde_json::from_str("{}").unwrap();
/// ```
#[derive(Clone, Debug)]
pub struct Programa {
    pub(crate) datos: Rc<DatosPrograma>,
}
#[derive(Clone, Debug)]
pub(crate) struct DatosPrograma {
    pub raiz: NodoPrograma,
    pub visible: Option<Condicion>,
    pub cambio_sistema: Transicion,
    pub contrato: ContratoPrograma,
    pub fuente: Arc<Receta>,
    pub sistema: Sistema,
    pub contrato_fuente: Contrato,
    pub fuentes: Vec<String>,
    pub archivos: [String; 3],
    pub recursos: super::Recursos,
}
impl Programa {
    pub fn con_sistema(&self, sistema: Sistema) -> Result<Self, Vec<Diagnostico>> {
        let mut archivos = self.datos.archivos.clone();
        archivos[1] = match &sistema.origen {
            Some(f) => f.clone(),
            None => "<sistema en memoria>".into(),
        };
        super::validacion::recompilar(
            self.datos.fuente.as_ref().clone(),
            sistema,
            self.datos.contrato_fuente.clone(),
            &self.datos.fuentes,
            &archivos,
            self.datos.recursos.clone(),
        )
    }
    pub(crate) fn con_receta(&self, otra: Self) -> Result<Self, Vec<Diagnostico>> {
        let datos = otra.datos;
        super::validacion::recompilar(
            datos.fuente.as_ref().clone(),
            self.datos.sistema.clone(),
            datos.contrato_fuente.clone(),
            &self.datos.fuentes,
            &[
                datos.archivos[0].clone(),
                self.datos.archivos[1].clone(),
                datos.archivos[2].clone(),
            ],
            datos.recursos.clone(),
        )
    }
}
#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Transicion {
    Bezier {
        duracion: f32,
        retardo: f32,
        puntos: [f32; 4],
    },
    Muelle {
        rigidez: f32,
        amortiguacion: f32,
    },
}
impl Transicion {
    pub const PREDETERMINADA: Self = Self::Bezier {
        duracion: 0.18,
        retardo: 0.0,
        puntos: [0.0, 0.0, 0.58, 1.0],
    };
}
#[derive(Clone, Debug, PartialEq)]
pub(crate) struct Ruta {
    pub ambito: Option<usize>,
    pub segmentos: Arc<[String]>,
    pub enumerado: Arc<[String]>,
    /// El bit de su campo.
    pub campo: Campo,
}
/// Un conjunto de campos, un bit por nombre. Si dos comparten bit, se rehace de
/// más, nunca de menos.
pub(crate) type Campo = u128;
/// Los del modelo y los de los elementos de lista (todos los niveles juntos).
pub(crate) type Campos = [Campo; 2];
pub(crate) fn campo(nombre: &str) -> Campo {
    let mezcla = nombre
        .bytes()
        .fold(0_u32, |h, b| h.wrapping_mul(31).wrapping_add(b.into()));
    1 << (mezcla % Campo::BITS)
}
/// Los campos que no valen lo mismo en dos objetos.
pub(crate) fn cambios(antes: &Value, ahora: &Value) -> Campo {
    let (Some(a), Some(b)) = (antes.as_object(), ahora.as_object()) else {
        return Campo::MAX;
    };
    let mut cambian = if a.len() == b.len() { 0 } else { Campo::MAX };
    for ((k, a), (otra, b)) in a.iter().zip(b) {
        if k != otra {
            return Campo::MAX;
        }
        if a != b {
            cambian |= campo(k);
        }
    }
    cambian
}
/// Puntero de un dato: solo se escribe si hay error (son miles por foto).
pub(crate) trait Donde: std::fmt::Display + Copy {}
impl<T: std::fmt::Display + Copy> Donde for T {}
pub(crate) struct Contexto<'a> {
    pub raiz: &'a Value,
    pub ambitos: Vec<&'a Value>,
    /// Los campos leídos hasta ahora: `Ruta::leer` es la única que lee.
    pub leido: Cell<Campos>,
}
impl<'a> Contexto<'a> {
    pub fn nuevo(raiz: &'a Value) -> Self {
        Self {
            raiz,
            ambitos: Vec::new(),
            leido: Cell::default(),
        }
    }
    pub fn anotar(&self, mas: Campos) {
        let [raiz, filas] = self.leido.get();
        self.leido.set([raiz | mas[0], filas | mas[1]]);
    }
}
impl Ruta {
    pub fn leer<'a>(&self, c: &Contexto<'a>, p: impl Donde) -> Result<&'a Value, ErrorModelo> {
        let mut valor = if let Some(i) = self.ambito {
            c.anotar([0, self.campo]);
            *c.ambitos
                .get(i)
                .ok_or_else(|| ErrorModelo::enlace(&p.to_string()))?
        } else {
            c.anotar([self.campo, 0]);
            c.raiz
        };
        for segmento in self.segmentos.iter() {
            valor = valor
                .get(segmento)
                .ok_or_else(|| ErrorModelo::enlace(&p.to_string()))?;
        }
        Ok(valor)
    }
    pub fn indice(&self, c: &Contexto<'_>, p: impl Donde) -> Result<usize, ErrorModelo> {
        let s = self
            .leer(c, p)?
            .as_str()
            .ok_or_else(|| ErrorModelo::enlace(&p.to_string()))?;
        self.enumerado
            .iter()
            .position(|v| v == s)
            .ok_or_else(|| ErrorModelo::enlace(&p.to_string()))
    }
}
#[derive(Clone, Debug, PartialEq)]
pub(crate) enum Condicion {
    Verdadero(Ruta),
    Falso(Ruta),
    Igual(Ruta, usize),
}
impl Condicion {
    pub fn evaluar(&self, c: &Contexto<'_>, p: impl Donde) -> Result<bool, ErrorModelo> {
        match self {
            Self::Verdadero(r) => r
                .leer(c, p)?
                .as_bool()
                .ok_or_else(|| ErrorModelo::enlace(&p.to_string())),
            Self::Falso(r) => r
                .leer(c, p)?
                .as_bool()
                .map(|v| !v)
                .ok_or_else(|| ErrorModelo::enlace(&p.to_string())),
            Self::Igual(r, i) => Ok(r.indice(c, p)? == *i),
        }
    }
}
#[derive(Clone, Debug)]
pub(crate) enum Eleccion<T> {
    Fija(T),
    Enumerada { ruta: Ruta, valores: Arc<[T]> },
}
impl<T: Clone> Eleccion<T> {
    pub fn evaluar(&self, c: &Contexto<'_>, p: impl Donde) -> Result<T, ErrorModelo> {
        match self {
            Self::Fija(v) => Ok(v.clone()),
            Self::Enumerada { ruta, valores } => valores
                .get(ruta.indice(c, p)?)
                .cloned()
                .ok_or_else(|| ErrorModelo::enlace(&p.to_string())),
        }
    }
}
#[derive(Clone, Debug)]
pub(crate) enum Numero {
    Fijo(f32),
    Modelo(Ruta),
}
impl Numero {
    pub fn evaluar(&self, c: &Contexto<'_>, p: impl Donde) -> Result<f32, ErrorModelo> {
        match self {
            Self::Fijo(v) => Ok(*v),
            Self::Modelo(r) => numero_modelo(r.leer(c, p)?, p),
        }
    }
}
pub(crate) fn numero_modelo(v: &Value, p: impl Donde) -> Result<f32, ErrorModelo> {
    v.as_f64()
        .filter(|n| n.is_finite() && n.abs() <= 1_000_000.0)
        .ok_or_else(|| ErrorModelo::enlace(&p.to_string()))?;
    let convertido = f32::deserialize(v).map_err(|_| ErrorModelo::enlace(&p.to_string()))?;
    if convertido.is_finite() {
        Ok(convertido)
    } else {
        Err(ErrorModelo::enlace(&p.to_string()))
    }
}
#[derive(Clone, Debug)]
pub(crate) enum Fragmento {
    Literal(String),
    Campo(Ruta),
}
#[derive(Clone, Debug)]
pub(crate) struct Texto {
    pub fragmentos: Vec<Fragmento>,
    pub fuente: Eleccion<Fuente>,
    pub color: Eleccion<Color>,
}
impl Texto {
    pub fn evaluar(&self, c: &Contexto<'_>, p: impl Donde) -> Result<String, ErrorModelo> {
        let mut salida = String::new();
        for f in &self.fragmentos {
            match f {
                Fragmento::Literal(t) => salida.push_str(t),
                Fragmento::Campo(r) => match r.leer(c, p)? {
                    Value::String(s) => salida.push_str(s),
                    Value::Number(n) => salida.push_str(&n.to_string()),
                    Value::Bool(v) => salida.push_str(if *v { "true" } else { "false" }),
                    _ => return Err(ErrorModelo::enlace(&p.to_string())),
                },
            }
            if salida.chars().count() > 256 {
                return Err(ErrorModelo::limite(&p.to_string()));
            }
        }
        Ok(salida)
    }
}
#[derive(Clone, Copy, Debug)]
pub(crate) struct Sombra {
    pub color: Color,
    pub desenfoque: f32,
    pub desplazamiento: (f32, f32),
}
#[derive(Clone, Debug)]
pub(crate) struct EstiloBase {
    pub layout: taffy::Style,
    /// El ancho, si lo dice el modelo.
    pub ancho: Option<Ruta>,
    pub fondo: Option<Eleccion<Pintura>>,
    pub borde: Option<(f32, Eleccion<Color>)>,
    pub radios: [f32; 4],
    pub sombra: Option<Sombra>,
    pub valores: [Numero; PROPIEDADES.len()],
    pub fuente: Option<Eleccion<Fuente>>,
    pub color: Option<Eleccion<Color>>,
    pub alineacion: Alineacion,
}
impl Default for EstiloBase {
    fn default() -> Self {
        Self {
            // `Static`, la de taffy, mediría a los hijos absolutos con la caja de fuera.
            layout: taffy::Style {
                position: taffy::Position::Relative,
                flex_direction: taffy::FlexDirection::Column,
                align_items: taffy::AlignItems::STRETCH,
                ..taffy::Style::default()
            },
            ancho: None,
            fondo: None,
            borde: None,
            radios: [0.0; 4],
            sombra: None,
            valores: REPOSO.map(Numero::Fijo),
            fuente: None,
            color: None,
            alineacion: Alineacion::Inicio,
        }
    }
}
#[derive(Clone, Debug)]
pub(crate) enum Cambio {
    Ancho(taffy::Dimension),
    AnchoModelo(Ruta),
    Alto(taffy::Dimension),
    MinAncho(taffy::LengthPercentageAuto),
    MaxAncho(taffy::LengthPercentageAuto),
    Direccion(taffy::FlexDirection),
    Alinear(taffy::AlignItems),
    Justificar(taffy::JustifyContent),
    Hueco(f32),
    Relleno([f32; 4]),
    Crecer(f32),
    Encoger(f32),
    Posicion(taffy::Position),
    Inset(usize, taffy::LengthPercentageAuto),
    Fondo(Eleccion<Pintura>),
    Borde(f32, Eleccion<Color>),
    Radios([f32; 4]),
    Sombra(Sombra),
    Compuesta(usize, Numero),
    Fuente(Eleccion<Fuente>),
    Color(Eleccion<Color>),
    AlinearTexto(Alineacion),
}
impl Cambio {
    pub fn aplicar(&self, e: &mut EstiloBase) {
        use Cambio as C;
        match self {
            C::Ancho(v) => (e.layout.size.width, e.ancho) = (*v, None),
            C::AnchoModelo(r) => e.ancho = Some(r.clone()),
            C::Alto(v) => e.layout.size.height = *v,
            C::MinAncho(v) => e.layout.min_size.width = *v,
            C::MaxAncho(v) => e.layout.max_size.width = *v,
            C::Direccion(v) => e.layout.flex_direction = *v,
            C::Alinear(v) => e.layout.align_items = *v,
            C::Justificar(v) => e.layout.justify_content = *v,
            C::Hueco(v) => {
                e.layout.gap = taffy::Size {
                    width: taffy::LengthPercentage::length(*v),
                    height: taffy::LengthPercentage::length(*v),
                }
            }
            C::Relleno(v) => {
                e.layout.padding = taffy::Rect {
                    top: taffy::LengthPercentage::length(v[0]),
                    right: taffy::LengthPercentage::length(v[1]),
                    bottom: taffy::LengthPercentage::length(v[2]),
                    left: taffy::LengthPercentage::length(v[3]),
                }
            }
            C::Crecer(v) => e.layout.flex_grow = *v,
            C::Encoger(v) => e.layout.flex_shrink = *v,
            C::Posicion(v) => e.layout.position = *v,
            C::Inset(i, v) => match i {
                0 => e.layout.inset.top = *v,
                1 => e.layout.inset.right = *v,
                2 => e.layout.inset.bottom = *v,
                _ => e.layout.inset.left = *v,
            },
            C::Fondo(v) => e.fondo = Some(v.clone()),
            C::Borde(a, v) => e.borde = Some((*a, v.clone())),
            C::Radios(v) => e.radios = *v,
            C::Sombra(v) => e.sombra = Some(*v),
            C::Compuesta(i, v) => e.valores[*i] = v.clone(),
            C::Fuente(v) => e.fuente = Some(v.clone()),
            C::Color(v) => e.color = Some(v.clone()),
            C::AlinearTexto(v) => e.alineacion = *v,
        }
    }
}
#[derive(Clone, Debug)]
pub(crate) struct Estado {
    pub condicion: Condicion,
    pub cambios: Vec<Cambio>,
    pub bucle: Option<Arc<Bucle>>,
}
#[derive(Clone, Debug, PartialEq)]
pub(crate) struct Bucle {
    pub propiedad: usize,
    pub valores: Arc<[f32]>,
    pub duracion: f64,
    pub cuando: Option<Condicion>,
}
#[derive(Clone, Debug, PartialEq)]
pub(crate) struct Aparicion {
    pub valores: [Option<f32>; PROPIEDADES.len()],
    pub transicion: Transicion,
}
#[derive(Clone, Debug, Default, PartialEq)]
pub(crate) struct Pintadas {
    pub fondo: Option<Transicion>,
    pub color: Option<Transicion>,
    pub borde: Option<Transicion>,
}
#[derive(Clone, Debug, Default, PartialEq)]
pub(crate) struct Transiciones {
    pub compuestas: [Option<Transicion>; PROPIEDADES.len()],
    pub pintadas: Arc<Pintadas>,
}
#[derive(Clone, Debug)]
pub(crate) enum Contenido {
    Caja(Vec<NodoPrograma>),
    Texto(Texto),
    Trazo(Arc<[[f32; 2]]>),
    Barra(Lado),
    Figura(FiguraPrograma),
    Imagen(Arc<Imagen>),
    Traza(TrazaPrograma),
    Lista {
        de: Ruta,
        clave: String,
        plantilla: Box<NodoPrograma>,
    },
}
#[derive(Clone, Debug)]
pub(crate) enum Contorno {
    Fijo(Arc<Figura>),
    Puntos {
        ruta: Ruta,
        vista: [f32; 2],
        cerrada: bool,
    },
    Arco(Numero, Numero),
}
/// El grosor y los colores salen del estilo (`borde` y `fondo`).
#[derive(Clone, Debug)]
pub(crate) struct FiguraPrograma {
    pub contorno: Contorno,
    pub pluma: Pluma,
}
#[derive(Clone, Debug)]
pub(crate) enum Fin {
    Fijo(f64),
    Modelo(Ruta),
}
#[derive(Clone, Debug)]
pub(crate) struct TrazaPrograma {
    pub de: Ruta,
    pub fin: Fin,
    /// Todo lo demás; `fin` y `muestras` se rellenan en cada foto.
    pub aspecto: Traza,
}
impl FiguraPrograma {
    /// `None`: con estos datos no hay nada que pintar.
    pub fn evaluar(
        &self,
        c: &Contexto<'_>,
        p: impl Donde,
    ) -> Result<Option<Arc<Figura>>, ErrorModelo> {
        let figura = match &self.contorno {
            Contorno::Fijo(f) => return Ok(Some(f.clone())),
            Contorno::Arco(desde, hasta) => {
                Figura::arco(desde.evaluar(c, p)?, hasta.evaluar(c, p)?)
            }
            Contorno::Puntos {
                ruta,
                vista,
                cerrada,
            } => {
                let datos = ruta
                    .leer(c, p)?
                    .as_array()
                    .ok_or_else(|| ErrorModelo::enlace(&p.to_string()))?;
                let puntos = datos
                    .chunks(2)
                    .map(|par| match par {
                        [x, y] => Ok([numero_modelo(x, p)?, numero_modelo(y, p)?]),
                        _ => Err(ErrorModelo::enlace(&p.to_string())),
                    })
                    .collect::<Result<Vec<_>, _>>()?;
                Figura::poligonal(*vista, &puntos, *cerrada)
            }
        };
        match figura {
            Some(f) if !f.valida() => Err(ErrorModelo::enlace(&p.to_string())),
            otra => Ok(otra.map(Arc::new)),
        }
    }
}
impl TrazaPrograma {
    pub fn evaluar(&self, c: &Contexto<'_>, p: impl Donde) -> Result<Arc<Traza>, ErrorModelo> {
        let error = || ErrorModelo::enlace(&p.to_string());
        let fin = match &self.fin {
            Fin::Fijo(v) => *v,
            Fin::Modelo(r) => r.leer(c, p)?.as_f64().ok_or_else(error)?,
        };
        let datos = self.de.leer(c, p)?.as_array().ok_or_else(error)?;
        let paso = self.aspecto.senales.len() + 1;
        let mut muestras = Vec::with_capacity(datos.len() / paso);
        for fila in datos.chunks(paso) {
            if fila.len() != paso {
                return Err(error());
            }
            let mut y = [None; TOPE_SENALES];
            for (destino, v) in y.iter_mut().zip(&fila[1..]) {
                // JSON no tiene NaN: `serde_json` lo escribe como `null`, un hueco.
                *destino = if v.is_null() {
                    None
                } else {
                    Some(numero_modelo(v, p)?)
                };
            }
            muestras.push(Muestra {
                x: fila[0].as_f64().ok_or_else(error)?,
                y,
            });
        }
        let traza = Traza {
            fin,
            muestras,
            ..self.aspecto.clone()
        };
        if traza.valida() {
            Ok(Arc::new(traza))
        } else {
            Err(error())
        }
    }
}
#[derive(Clone, Debug)]
pub(crate) struct NodoPrograma {
    pub id: u16,
    pub puntero: Arc<str>,
    pub base: EstiloBase,
    pub estados: Vec<Estado>,
    pub contenido: Contenido,
    pub visible: Option<Condicion>,
    pub capa: bool,
    pub recorta: bool,
    pub transiciones: Arc<Transiciones>,
    pub bucle: Option<Arc<Bucle>>,
    pub entrada: Option<Arc<Aparicion>>,
    pub salida: Option<Arc<Aparicion>>,
    pub movimiento: Option<Transicion>,
}
#[derive(Clone, Debug)]
pub(crate) enum TipoModelo {
    Bool,
    Texto,
    Numero,
    Enum(Arc<[String]>),
    Lista(Vec<CampoPrograma>),
    /// Pares `x, y` seguidos.
    Puntos,
    /// Señales por muestra.
    Muestras(usize),
}
#[derive(Clone, Debug)]
pub(crate) struct ContratoPrograma {
    pub campos: Vec<CampoPrograma>,
}
/// Nombre, su bit y su tipo.
pub(crate) type CampoPrograma = (String, Campo, TipoModelo);
impl ContratoPrograma {
    /// `antes`, si lo hay, ya pasó por aquí: solo se mira lo que cambia.
    pub fn validar(&self, antes: Option<&Value>, m: &Value) -> Result<(), ErrorModelo> {
        validar_presupuesto(m, 0, &mut 0, &mut 0)?;
        validar_campos(antes, m, &self.campos, format_args!(""))
    }
}
fn validar_presupuesto(
    m: &Value,
    prof: usize,
    cuenta: &mut usize,
    bytes: &mut usize,
) -> Result<(), ErrorModelo> {
    *cuenta += 1;
    if prof > 32 || *cuenta > 65536 || *bytes > 1024 * 1024 {
        return Err(ErrorModelo::limite("/modelo"));
    }
    match m {
        Value::Object(o) => {
            for (k, v) in o {
                *bytes += k.len();
                validar_presupuesto(v, prof + 1, cuenta, bytes)?;
            }
        }
        Value::Array(a) => {
            for v in a {
                validar_presupuesto(v, prof + 1, cuenta, bytes)?;
            }
        }
        Value::String(s) => {
            *bytes += s.len();
            if *bytes > 1024 * 1024 {
                return Err(ErrorModelo::limite("/modelo"));
            }
        }
        _ => {}
    }
    Ok(())
}
/// Un campo dentro de otro, escapado como en un puntero JSON.
#[derive(Clone, Copy)]
struct Puntero<'a>(std::fmt::Arguments<'a>, &'a str);
impl std::fmt::Display for Puntero<'_> {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(
            f,
            "{}/{}",
            self.0,
            self.1.replace('~', "~0").replace('/', "~1")
        )
    }
}
fn validar_campos(
    antes: Option<&Value>,
    m: &Value,
    campos: &[CampoPrograma],
    p: std::fmt::Arguments<'_>,
) -> Result<(), ErrorModelo> {
    let cambian = antes.map_or(Campo::MAX, |a| cambios(a, m));
    if cambian == 0 {
        return Ok(());
    }
    for (k, _, tipo) in campos.iter().filter(|(_, bit, _)| bit & cambian != 0) {
        let p = Puntero(p, k);
        let error = || ErrorModelo::enlace(&p.to_string());
        let dato = m.get(k).ok_or_else(error)?;
        let correcto = match tipo {
            TipoModelo::Bool => dato.is_boolean(),
            TipoModelo::Texto => dato.is_string(),
            TipoModelo::Numero => numero_modelo(dato, p).is_ok(),
            TipoModelo::Enum(e) => dato.as_str().is_some_and(|s| e.iter().any(|x| x == s)),
            // Los números se comprueban al leerlos.
            TipoModelo::Puntos => lista_plana(dato, 2, p)?,
            TipoModelo::Muestras(n) => lista_plana(dato, n + 1, p)?,
            TipoModelo::Lista(c) => {
                let a = dato.as_array().ok_or_else(error)?;
                if a.len() > 128 {
                    return Err(ErrorModelo::limite(&p.to_string()));
                }
                for (i, f) in a.iter().enumerate() {
                    let antes = antes.and_then(|a| a.get(k)?.get(i));
                    validar_campos(antes, f, c, format_args!("{p}/{i}"))?;
                }
                true
            }
        };
        if !correcto {
            return Err(error());
        }
    }
    Ok(())
}
fn lista_plana(dato: &Value, paso: usize, p: impl Donde) -> Result<bool, ErrorModelo> {
    let largo = dato
        .as_array()
        .ok_or_else(|| ErrorModelo::enlace(&p.to_string()))?
        .len();
    if largo > paso * TOPE_PUNTOS {
        return Err(ErrorModelo::limite(&p.to_string()));
    }
    Ok(largo % paso == 0)
}
pub(crate) const PROPIEDADES: [Propiedad; 6] = [
    Propiedad::Opacidad,
    Propiedad::X,
    Propiedad::Y,
    Propiedad::Escala,
    Propiedad::Giro,
    Propiedad::Largo,
];
pub(crate) const REPOSO: [f32; PROPIEDADES.len()] = [1.0, 0.0, 0.0, 1.0, 0.0, 0.0];
/// Entre qué valores se queda cada una, también en marcha.
pub(crate) const TOPES: [(f32, f32); PROPIEDADES.len()] = {
    const LIBRE: (f32, f32) = (f32::MIN, f32::MAX);
    [(0.0, 1.0), LIBRE, LIBRE, LIBRE, LIBRE, (0.0, f32::MAX)]
};
pub(crate) const NOMBRES: [&str; PROPIEDADES.len()] =
    ["opacidad", "x", "y", "escala", "giro", "largo"];
pub(crate) fn indice_propiedad(p: Propiedad) -> usize {
    PROPIEDADES.iter().position(|q| *q == p).unwrap_or(0)
}
pub(crate) fn propiedad(s: &str) -> Option<usize> {
    NOMBRES.iter().position(|n| *n == s)
}
