//! Figuras vectoriales, imágenes y trazas que avanzan. Puro: ni recetas ni Windows.
//! Lo que llega de fuera se comprueba en `valida` antes de llegar a la gráfica.
#![allow(clippy::many_single_char_names)] // Geometría: x, y, r, m…
use super::capas::{Color, Rect};
use serde::{Deserialize, Serialize};
use std::sync::Arc;

/// Puntos de una línea o muestras de una traza.
pub const TOPE_PUNTOS: usize = 4096;
/// Señales de una misma traza.
pub const TOPE_SENALES: usize = 4;
/// Grosor máximo de una línea y holgura de una traza, en DIP.
pub(crate) const TOPE_GROSOR: f32 = 256.0;
/// Distancia de control de un cuarto de círculo con una cúbica.
const KAPPA: f32 = 0.552_284_8;

/// `serde` no cubre `Arc` sin una opción aparte: se escribe su contenido.
pub(crate) mod arco {
    use serde::{Deserialize, Deserializer, Serialize, Serializer};
    use std::sync::Arc;
    pub fn serialize<T: Serialize + ?Sized, S: Serializer>(
        v: &Arc<T>,
        s: S,
    ) -> Result<S::Ok, S::Error> {
        v.as_ref().serialize(s)
    }
    pub fn deserialize<'de, T: ?Sized, D: Deserializer<'de>>(d: D) -> Result<Arc<T>, D::Error>
    where
        Box<T>: Deserialize<'de>,
    {
        Box::<T>::deserialize(d).map(Arc::from)
    }
}

fn mismos(a: [f32; 2], b: [f32; 2]) -> bool {
    a.map(f32::to_bits) == b.map(f32::to_bits)
}

#[derive(Clone, Copy, Debug, PartialEq, Serialize, Deserialize)]
pub enum Orden {
    Mover([f32; 2]),
    Linea([f32; 2]),
    /// Cúbica: los dos controles y el final.
    Curva([f32; 2], [f32; 2], [f32; 2]),
    Cerrar,
}

/// Contorno en las unidades de `vista`, que ocupa todo el rectángulo del dibujo.
#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct Figura {
    pub vista: [f32; 2],
    pub ordenes: Vec<Orden>,
    /// Regla de relleno par-impar; si no, la de vueltas distintas de cero.
    pub par_impar: bool,
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
pub enum Union {
    /// En pico, y en bisel si el pico pasa de cuatro veces el grosor (como SVG).
    #[default]
    Inglete,
    Redonda,
    Bisel,
}
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
pub enum Extremo {
    #[default]
    Recto,
    Redondo,
    Cuadrado,
}
/// Cómo se recorre un contorno. El grosor no se estira con la vista.
#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct Pluma {
    pub ancho: f32,
    pub union: Union,
    pub extremo: Extremo,
    /// Longitudes de raya y hueco; vacío = continua.
    pub guiones: Vec<f32>,
}
impl Pluma {
    /// Lo más que la tinta puede salirse del contorno.
    pub(crate) fn alcance(&self) -> f32 {
        self.ancho
            * if self.union == Union::Inglete {
                2.0
            } else {
                0.75
            }
    }
    pub(crate) fn valida(&self) -> bool {
        self.ancho.is_finite()
            && self.ancho > 0.0
            && self.ancho <= TOPE_GROSOR
            && self.guiones.len() <= 16
            && self.guiones.iter().all(|v| v.is_finite() && *v >= 0.0)
            && (self.guiones.is_empty() || self.guiones.iter().sum::<f32>() > 0.0)
    }
}

impl Figura {
    /// Línea por estos puntos; con menos de dos no hay figura.
    pub fn poligonal(vista: [f32; 2], puntos: &[[f32; 2]], cerrada: bool) -> Option<Self> {
        let (primero, resto) = puntos.split_first()?;
        if resto.is_empty() {
            return None;
        }
        let mut ordenes = Vec::with_capacity(puntos.len() + 1);
        ordenes.push(Orden::Mover(*primero));
        ordenes.extend(resto.iter().map(|p| Orden::Linea(*p)));
        if cerrada {
            ordenes.push(Orden::Cerrar);
        }
        Some(Self {
            vista,
            ordenes,
            par_impar: false,
        })
    }
    /// Arco de la elipse inscrita, en grados desde arriba y en sentido horario.
    /// Una vuelta entera es un círculo cerrado; un recorrido nulo no pinta.
    pub fn arco(desde: f32, hasta: f32) -> Option<Self> {
        let recorrido = (hasta - desde).clamp(-360.0, 360.0);
        if !recorrido.is_finite() || recorrido.abs() < 0.01 {
            return None;
        }
        let entera = recorrido.abs() >= 359.99;
        let tramos = [90.0, 180.0, 270.0].iter().fold(1.0, |n, tope| {
            if recorrido.abs() > *tope + 0.001 {
                n + 1.0
            } else {
                n
            }
        });
        let paso = (recorrido / tramos).to_radians();
        let control = if entera {
            KAPPA * paso.signum()
        } else {
            4.0 / 3.0 * (paso / 4.0).tan()
        };
        let mut angulo = (desde % 360.0 - 90.0).to_radians();
        let en = |a: f32| [0.5 + 0.5 * a.cos(), 0.5 + 0.5 * a.sin()];
        let mut ordenes = vec![Orden::Mover(en(angulo))];
        let mut hechos = 0.0;
        while hechos < tramos {
            let fin = angulo + paso;
            let (a, b) = (en(angulo), en(fin));
            let c = 0.5 * control;
            ordenes.push(Orden::Curva(
                [a[0] - c * angulo.sin(), a[1] + c * angulo.cos()],
                [b[0] + c * fin.sin(), b[1] - c * fin.cos()],
                b,
            ));
            angulo = fin;
            hechos += 1.0;
        }
        if entera {
            ordenes.push(Orden::Cerrar);
        }
        Some(Self {
            vista: [1.0, 1.0],
            ordenes,
            par_impar: false,
        })
    }
    pub(crate) fn punto(&self, r: Rect, p: [f32; 2]) -> [f32; 2] {
        [
            r.x + p[0] / self.vista[0] * r.ancho,
            r.y + p[1] / self.vista[1] * r.alto,
        ]
    }
    fn puntos(&self) -> impl Iterator<Item = [f32; 2]> + '_ {
        self.ordenes.iter().flat_map(|o| {
            let (lista, n) = match *o {
                Orden::Mover(p) | Orden::Linea(p) => ([p, p, p], 1),
                Orden::Curva(a, b, c) => ([a, b, c], 3),
                Orden::Cerrar => ([[0.0; 2]; 3], 0),
            };
            lista.into_iter().take(n)
        })
    }
    /// Caja que contiene la figura (con sus puntos de control).
    pub(crate) fn caja(&self, r: Rect) -> Option<Rect> {
        let mut puntos = self.puntos().map(|p| self.punto(r, p));
        let primero = puntos.next()?;
        let (min, max) = puntos.fold((primero, primero), |(a, b), p| {
            (
                [a[0].min(p[0]), a[1].min(p[1])],
                [b[0].max(p[0]), b[1].max(p[1])],
            )
        });
        Some(Rect {
            x: min[0],
            y: min[1],
            ancho: max[0] - min[0],
            alto: max[1] - min[1],
        })
    }
    /// Empieza por `Mover`, es finita y no se aleja de su vista más de su tamaño.
    pub(crate) fn valida(&self) -> bool {
        self.vista.iter().all(|v| v.is_finite() && *v > 0.0)
            && (2..=TOPE_PUNTOS + 1).contains(&self.ordenes.len())
            && matches!(self.ordenes.first(), Some(Orden::Mover(_)))
            && self.puntos().all(|p| {
                (0..2).all(|i| {
                    p[i].is_finite() && (-self.vista[i]..=2.0 * self.vista[i]).contains(&p[i])
                })
            })
    }
}

/// Una pieza de un SVG, ya sin transformaciones ni herencias.
#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct Pieza {
    pub figura: Figura,
    pub relleno: Option<Color>,
    pub borde: Option<(Pluma, Color)>,
}
#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub enum Imagen {
    /// SVG: las figuras comparten `vista`, y el grosor va en sus unidades.
    Vectorial {
        vista: [f32; 2],
        /// `width` y `height` del SVG, o los de su `viewBox`.
        tamano: [f32; 2],
        piezas: Vec<Pieza>,
    },
    /// Píxeles BGRA premultiplicados.
    Mapa {
        ancho: u32,
        alto: u32,
        bgra: Vec<u8>,
    },
}
impl Imagen {
    /// Píxeles de su mapa: un SVG se pinta al doble de su tamaño, como hoy.
    #[expect(
        clippy::cast_possible_truncation,
        clippy::cast_sign_loss,
        reason = "lados acotados a 2048"
    )]
    pub(crate) fn pixeles(&self) -> [u32; 2] {
        match self {
            Self::Vectorial { tamano, .. } => tamano.map(|v| (v * 2.0) as u32),
            Self::Mapa { ancho, alto, .. } => [*ancho, *alto],
        }
    }
    fn medidas(&self) -> [f32; 2] {
        match self {
            Self::Vectorial { vista, .. } => *vista,
            #[expect(clippy::cast_precision_loss, reason = "lados acotados a 2048")]
            Self::Mapa { ancho, alto, .. } => [*ancho as f32, *alto as f32],
        }
    }
    /// La imagen entera, centrada y sin deformar, dentro de `r`.
    pub(crate) fn encajar(&self, r: Rect) -> Rect {
        let [ancho, alto] = self.medidas();
        let escala = (r.ancho / ancho).min(r.alto / alto);
        Rect {
            x: r.x + (r.ancho - ancho * escala) / 2.0,
            y: r.y + (r.alto - alto * escala) / 2.0,
            ancho: ancho * escala,
            alto: alto * escala,
        }
    }
    /// Píxeles por DIP a los que se ve entera, sin pasar de una superficie razonable.
    #[expect(clippy::cast_precision_loss, reason = "lados acotados a 4096")]
    pub(crate) fn densidad(&self, r: Rect) -> f32 {
        let natural = self.pixeles()[0] as f32 / self.encajar(r).ancho;
        natural.clamp(0.01, (4096.0 / r.ancho.max(r.alto)).max(0.02))
    }
    pub(crate) fn valida(&self) -> bool {
        match self {
            Self::Vectorial {
                vista,
                tamano,
                piezas,
            } => {
                tamano.iter().all(|v| (1.0..=2048.0).contains(v))
                    && vista.iter().all(|v| v.is_finite() && *v > 0.0)
                    && piezas.len() <= 2048
                    && piezas.iter().all(|p| {
                        mismos(p.figura.vista, *vista)
                            && p.figura.valida()
                            && p.borde.as_ref().is_none_or(|(pluma, _)| pluma.valida())
                    })
            }
            Self::Mapa { ancho, alto, bgra } => {
                (1..=2048).contains(ancho)
                    && (1..=2048).contains(alto)
                    && bgra.len() == *ancho as usize * *alto as usize * 4
            }
        }
    }
}

/// Un instante (o una distancia) y el valor de cada señal; `None` es un hueco.
#[derive(Clone, Copy, Debug, PartialEq, Serialize, Deserialize)]
pub struct Muestra {
    pub x: f64,
    pub y: [Option<f32>; TOPE_SENALES],
}
#[derive(Clone, Copy, Debug, PartialEq, Serialize, Deserialize)]
pub struct Senal {
    pub color: Color,
    /// Color de los tramos que acaban por debajo de `base`.
    pub negativo: Option<Color>,
    pub ancho: f32,
    /// Opacidad del relleno hasta `base`; 0 = sin relleno.
    pub relleno: f32,
    /// `None`: cada tramo es un trazo suelto.
    pub union: Option<Union>,
}
/// Historia que se ve entre `fin - ventana` y `fin`. Es el contenido completo:
/// la plataforma compara con lo ya pintado y solo pinta las columnas nuevas.
#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct Traza {
    pub fin: f64,
    pub ventana: f64,
    /// Valores del borde de abajo y del de arriba.
    pub rango: [f32; 2],
    pub base: f32,
    /// DIP libres a cada lado, para que quepan los extremos.
    pub holgura: f32,
    pub senales: Vec<Senal>,
    /// En orden de `x`.
    pub muestras: Vec<Muestra>,
}
impl Traza {
    pub(crate) fn valida(&self) -> bool {
        self.fin.is_finite()
            && self.fin.abs() <= 1.0e12
            && (1.0e-6..=1.0e9).contains(&self.ventana)
            && self.rango.iter().all(|v| v.is_finite())
            && self.base.is_finite()
            && (self.rango[1] - self.rango[0]).abs() > 1.0e-6
            && (0.0..=TOPE_GROSOR).contains(&self.holgura)
            && (1..=TOPE_SENALES).contains(&self.senales.len())
            && self.senales.iter().all(|s| {
                s.ancho > 0.0 && s.ancho <= TOPE_GROSOR && (0.0..=1.0).contains(&s.relleno)
            })
            && self.muestras.len() <= TOPE_PUNTOS
            && self.muestras.iter().all(|m| {
                m.x.is_finite()
                    && m.x.abs() <= 1.0e12
                    && m.y.iter().flatten().all(|v| v.is_finite())
            })
            && self.muestras.windows(2).all(|p| p[0].x <= p[1].x)
    }
    /// Las mismas líneas a la misma escala: solo cambian el final y las muestras.
    pub(crate) fn mismo_aspecto(&self, otra: &Self) -> bool {
        self.ventana.to_bits() == otra.ventana.to_bits()
            && mismos(self.rango, otra.rango)
            && self.senales == otra.senales
            && self.base.to_bits() == otra.base.to_bits()
            && self.holgura.to_bits() == otra.holgura.to_bits()
    }
}

/// Una línea de una traza (seguida o en tramos sueltos), o el área hasta su base.
pub(crate) struct Tramo {
    pub linea: Vec<[f32; 2]>,
    pub color: Color,
    pub forma: Forma,
}
#[derive(Clone, Copy, Debug)]
pub(crate) enum Forma {
    /// Relleno hasta esta altura.
    Area(f32),
    /// Grosor y unión; sin ella, tramos sueltos.
    Linea(f32, Option<Union>),
}
type Triangulos = Vec<[[f32; 2]; 3]>;
/// La rejilla de subpíxel de la gráfica: 1/256. Con todo en ella las sumas son
/// exactas, y un trazo sale igual pintado entero que por columnas.
fn rejilla(v: f32) -> f32 {
    (v * 256.0).round() / 256.0
}
impl Tramo {
    /// Triángulos en las mismas unidades que `linea`, que son píxeles.
    pub fn teselar(&self) -> Triangulos {
        let mut t = Vec::with_capacity(self.linea.len() * 4);
        match self.forma {
            Forma::Area(base) => {
                for p in self.linea.windows(2) {
                    let ([ax, ay], [bx, by]) = (p[0], p[1]);
                    if (ay - base) * (by - base) < 0.0 {
                        // Cruza la base: un triángulo a cada lado.
                        let x = ax + rejilla((bx - ax) * (base - ay) / (by - ay));
                        t.push([p[0], [x, base], [ax, base]]);
                        t.push([p[1], [bx, base], [x, base]]);
                    } else {
                        t.push([p[0], p[1], [bx, base]]);
                        t.push([p[0], [bx, base], [ax, base]]);
                    }
                }
            }
            Forma::Linea(ancho, union) => {
                let mitad = ancho / 2.0;
                let mut anterior: Option<[f32; 2]> = None;
                for p in self.linea.windows(2) {
                    let d = [p[1][0] - p[0][0], p[1][1] - p[0][1]];
                    let largo = d[0].hypot(d[1]);
                    if largo < 1.0e-4 {
                        continue;
                    }
                    let n = [
                        rejilla(-d[1] / largo * mitad),
                        rejilla(d[0] / largo * mitad),
                    ];
                    if let (Some(union), Some(m)) = (union, anterior) {
                        unir(p[0], m, n, mitad, union, &mut t);
                    }
                    let mas = |a: [f32; 2]| [a[0] + n[0], a[1] + n[1]];
                    let menos = |a: [f32; 2]| [a[0] - n[0], a[1] - n[1]];
                    t.push([mas(p[0]), mas(p[1]), menos(p[1])]);
                    t.push([mas(p[0]), menos(p[1]), menos(p[0])]);
                    anterior = Some(n);
                }
            }
        }
        t
    }
}
/// Cubre el hueco exterior entre dos tramos de normales `m` y `n` (de largo `mitad`).
fn unir(c: [f32; 2], m: [f32; 2], n: [f32; 2], mitad: f32, union: Union, t: &mut Triangulos) {
    let giro = m[0] * n[1] - m[1] * n[0];
    if giro.abs() < 1.0e-6 * mitad * mitad {
        return;
    }
    // El hueco queda en el lado contrario al giro.
    let s = if giro > 0.0 { -1.0 } else { 1.0 };
    let en = |v: [f32; 2]| [c[0] + s * rejilla(v[0]), c[1] + s * rejilla(v[1])];
    let (a, b) = (en(m), en(n));
    t.push([c, a, b]);
    // Bisectriz: su largo al cuadrado entre 2·mitad² es 1 + cos del giro.
    let suma = [m[0] + n[0], m[1] + n[1]];
    let cuadrado = suma[0] * suma[0] + suma[1] * suma[1];
    match union {
        Union::Bisel => {}
        Union::Inglete => {
            // Pico hasta cuatro veces el grosor: |suma| >= mitad / 2.
            if cuadrado >= mitad * mitad / 4.0 {
                let k = 2.0 * mitad * mitad / cuadrado;
                t.push([a, en([suma[0] * k, suma[1] * k]), b]);
            }
        }
        Union::Redonda => {
            if cuadrado < 1.0e-6 * mitad * mitad {
                return;
            }
            // Tres cuerdas más por mitad: de sobra para grosores de pocos píxeles.
            let largo = mitad / cuadrado.sqrt();
            let medio = [suma[0] * largo, suma[1] * largo];
            let cuarto = |u: [f32; 2]| {
                let v = [u[0] + medio[0], u[1] + medio[1]];
                let l = mitad / v[0].hypot(v[1]).max(1.0e-6);
                en([v[0] * l, v[1] * l])
            };
            let (q, r, e) = (cuarto(m), cuarto(n), en(medio));
            t.push([a, q, e]);
            t.push([a, e, r]);
            t.push([a, r, b]);
        }
    }
}
/// Paso de muestra a coordenada: `x = (muestra - origen) * escala + holgura`.
#[derive(Clone, Copy, Debug)]
pub(crate) struct Escalas {
    pub origen: f64,
    pub escala: f64,
    pub alto: f32,
    /// Unidades por DIP (grosores y holgura).
    pub densidad: f32,
}
impl Traza {
    pub(crate) fn x(&self, e: Escalas, x: f64) -> f64 {
        (x - e.origen) * e.escala + f64::from(self.holgura * e.densidad)
    }
    /// Trazos que tocan las columnas `[desde, hasta]`, con la `x` contada desde
    /// `desde`: en una carrera larga el recorrido no cabe con precisión en `f32`.
    #[expect(
        clippy::cast_possible_truncation,
        reason = "coordenadas dentro de la ventana más un margen"
    )]
    pub(crate) fn tramos(&self, e: Escalas, desde: f64, hasta: f64) -> Vec<Tramo> {
        let ancho = self.senales.iter().map(|s| s.ancho).fold(0.0, f32::max);
        let margen = f64::from(2.0 * ancho * e.densidad + 2.0);
        // Dos muestras más a la izquierda: la unión de la primera visible depende de ellas.
        let primera = self
            .muestras
            .partition_point(|m| self.x(e, m.x) < desde - margen)
            .saturating_sub(2);
        let ultima = (self
            .muestras
            .partition_point(|m| self.x(e, m.x) <= hasta + margen)
            + 2)
        .min(self.muestras.len());
        let visibles = &self.muestras[primera..ultima.max(primera)];
        let alto = |v: f32| {
            let v = v.clamp(
                self.rango[0].min(self.rango[1]),
                self.rango[0].max(self.rango[1]),
            );
            e.alto * (1.0 - (v - self.rango[0]) / (self.rango[1] - self.rango[0]))
        };
        let base = rejilla(alto(self.base));
        let mut salida = Vec::new();
        for (i, senal) in self.senales.iter().enumerate() {
            let punto = |m: &Muestra| {
                let x = (self.x(e, m.x) * 256.0).round() / 256.0 - desde;
                m.y[i].map(|v| ([x as f32, rejilla(alto(v))], v < self.base))
            };
            let mut resto = visibles;
            while let Some(inicio) = resto.iter().position(|m| m.y[i].is_some()) {
                resto = &resto[inicio..];
                let largo = resto
                    .iter()
                    .position(|m| m.y[i].is_none())
                    .unwrap_or(resto.len());
                let puntos: Vec<_> = resto[..largo].iter().filter_map(punto).collect();
                resto = &resto[largo..];
                // Cada tramo se colorea por donde acaba; se juntan los del mismo color.
                let mut a = 0;
                while a + 1 < puntos.len() {
                    let bajo = senal.negativo.is_some() && puntos[a + 1].1;
                    let mut b = a + 1;
                    while b + 1 < puntos.len()
                        && (senal.negativo.is_none() || puntos[b + 1].1 == bajo)
                    {
                        b += 1;
                    }
                    let color = senal.negativo.filter(|_| bajo).unwrap_or(senal.color);
                    let linea: Vec<_> = puntos[a..=b].iter().map(|p| p.0).collect();
                    senal.trazar(linea, base, color, e.densidad, &mut salida);
                    a = b;
                }
            }
        }
        salida
    }
}
impl Senal {
    fn trazar(
        &self,
        linea: Vec<[f32; 2]>,
        base: f32,
        color: Color,
        densidad: f32,
        salida: &mut Vec<Tramo>,
    ) {
        let area = (self.relleno > 0.0).then(|| Tramo {
            linea: linea.clone(),
            color: Color {
                a: color.a * self.relleno,
                ..color
            },
            forma: Forma::Area(base),
        });
        let trazo = Tramo {
            linea,
            color,
            forma: Forma::Linea(self.ancho * densidad, self.union),
        };
        // El orden de hoy: la línea seguida tapa su área; la suelta queda debajo.
        if self.union.is_some() {
            salida.extend(area);
            salida.push(trazo);
        } else {
            salida.push(trazo);
            salida.extend(area);
        }
    }
}

/// Lo que falta por pintar de una traza, en columnas de píxel del recorrido.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum Falta {
    Todo,
    /// Columnas `[desde, hasta)`; vacío si solo hay que mover la capa.
    Columnas(i64, i64),
}
/// Última pintada de una traza: con ella se decide qué columnas faltan.
#[derive(Clone, Debug)]
pub(crate) struct Recorrido {
    pub traza: Arc<Traza>,
    pub escalas: Escalas,
    /// Columna del recorrido que cae en el borde izquierdo de la capa.
    pub izquierda: i64,
    pub ancho: i64,
}
impl Recorrido {
    /// Empieza con la primera columna en el borde izquierdo, sin redondeos.
    pub fn nuevo(
        traza: Arc<Traza>,
        ancho_px: i64,
        alto_px: f32,
        ancho: f64,
        densidad: f32,
    ) -> Self {
        let util = (ancho - 2.0 * f64::from(traza.holgura * densidad)).max(1.0);
        Self {
            escalas: Escalas {
                origen: traza.fin - traza.ventana,
                escala: util / traza.ventana,
                alto: alto_px,
                densidad,
            },
            traza,
            izquierda: 0,
            ancho: ancho_px,
        }
    }
    /// Pasa a `nueva` y dice qué columnas hay que pintar.
    #[expect(
        clippy::cast_possible_truncation,
        clippy::cast_precision_loss,
        reason = "columnas de un recorrido: muy por debajo de 2^52"
    )]
    pub fn avanzar(&mut self, nueva: Arc<Traza>) -> Falta {
        let falta = (|| {
            if !self.traza.mismo_aspecto(&nueva) {
                return None;
            }
            let desplazada =
                ((nueva.fin - nueva.ventana - self.escalas.origen) * self.escalas.escala).round();
            let avance = desplazada - self.izquierda as f64;
            if !(0.0..self.ancho as f64).contains(&avance) {
                return None;
            }
            let izquierda = desplazada as i64;
            let (antes, ahora) = (&self.traza.muestras, &nueva.muestras);
            let borde = self.izquierda + self.ancho;
            let (Some(primera), false) = (ahora.first(), antes.is_empty()) else {
                return (antes.is_empty() && ahora.is_empty()).then_some((izquierda, borde));
            };
            // Las que se han ido tienen que haber salido por la izquierda.
            let quitadas = antes.partition_point(|m| m.x < primera.x);
            if quitadas > 0 && antes[quitadas - 1].x > nueva.fin - nueva.ventana {
                return None;
            }
            let iguales = antes[quitadas..]
                .iter()
                .zip(ahora)
                .take_while(|(a, b)| a == b)
                .count();
            if iguales == 0 {
                return None;
            }
            let desde = if quitadas + iguales < antes.len() || iguales < ahora.len() {
                let grosor = nueva.senales.iter().map(|s| s.ancho).fold(0.0, f32::max);
                let ultima = nueva.x(self.escalas, ahora[iguales - 1].x)
                    - f64::from(2.0 * grosor * self.escalas.densidad);
                (ultima.floor() as i64 - 1).min(borde)
            } else {
                borde
            };
            Some((izquierda, desde))
        })();
        self.traza = nueva;
        if let Some((izquierda, desde)) = falta {
            self.izquierda = izquierda;
            Falta::Columnas(desde.max(izquierda), izquierda + self.ancho)
        } else {
            self.escalas.origen = self.traza.fin - self.traza.ventana;
            self.izquierda = 0;
            Falta::Todo
        }
    }
}
