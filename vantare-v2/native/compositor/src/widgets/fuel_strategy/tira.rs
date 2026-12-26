//! La tira del stint: un cuadrado por vuelta. Aquí solo se decide qué
//! cuadrados hay, de qué color y dónde; el resultado son puntos para `linea`.
//!
//! Las vueltas van en absoluto: la vuelta `n` ocupa el tramo `[n - 1, n]` desde
//! la salida, así que cruzar meta no mueve ningún cuadrado.

// Unas decenas de cuadrados y vueltas acotadas: ninguna conversión pierde nada.
#![allow(
    clippy::cast_possible_truncation,
    clippy::cast_possible_wrap,
    clippy::cast_precision_loss
)]

/// Ancho útil de la tira, en puntos.
pub const ANCHO: f64 = 238.0;
pub const ALTO: f64 = 9.0;
/// Margen alrededor para el borde de la vuelta en curso.
pub const BORDE: f64 = 2.0;
pub const BANDERA: f64 = 13.0;
/// Lo que la tira deja libre por la izquierda para «S12» y su separación.
pub const NUMERO: f64 = 23.0;
const HUECO: f64 = 2.0;
const HUECO_BANDERA: f64 = 4.0;
/// Menos que esto, un cuadrado no se ve.
const MINIMO: f64 = 3.0;
/// Por debajo de esta parte de vuelta no hay relleno que ver.
const PIZCA: f64 = 0.05;

#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Meta {
    /// «No llegas»: la ventana de parada y, si se sabe, dónde se acaba.
    Parada {
        primera: u32,
        ultima: u32,
        /// Punto en vueltas desde la salida.
        se_acaba: Option<f64>,
    },
    /// «Llegas»: la última vuelta de carrera y las que sobran.
    Llegada { ultima: u32, sobran: f64 },
}

#[derive(Clone, Copy, Debug)]
pub struct Tira {
    /// Vuelta en curso.
    pub vuelta: u32,
    /// Ya completadas en este stint; 0 si no se sabe.
    pub hechas: u32,
    pub meta: Meta,
    /// Lleva el número de stint delante: empieza más a la derecha.
    pub numero: bool,
}

/// Cada color es un camino aparte: `x, y` seguidos.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Puntos {
    /// Hechas en «No llegas» y el fondo de los cuadrados a medio llenar.
    pub apagadas: Vec<f32>,
    pub quedan: Vec<f32>,
    pub ventana: Vec<f32>,
    pub sin_gasolina: Vec<f32>,
    pub verdes_hechas: Vec<f32>,
    pub verdes: Vec<f32>,
    pub verdes_sobran: Vec<f32>,
    /// El contorno de la vuelta en curso.
    pub ahora: Vec<f32>,
    pub bandera: Option<f32>,
    /// Cuántos cuadrados hay y cuánto mide cada uno (lo miran las pruebas).
    pub cuadrados: u32,
    pub ancho: f64,
}

/// Un cuadrado de vueltas `[desde, hasta]`, ambas incluidas.
#[derive(Clone, Copy)]
struct Grupo {
    desde: i64,
    hasta: i64,
}

/// Grupos de `k` vueltas que cubren `[desde, hasta]`, cortando siempre por
/// `ancla`: al pasar las vueltas los cortes no se mueven.
fn grupos(desde: i64, hasta: i64, ancla: i64, k: i64) -> Vec<Grupo> {
    let mut salida = Vec::new();
    let mut a = desde;
    while a <= hasta {
        // El primer corte en `ancla + j·k` a partir de `a`.
        let corte = ancla + (a - ancla + k - 1).div_euclid(k) * k;
        let b = corte.min(hasta);
        salida.push(Grupo { desde: a, hasta: b });
        a = b + 1;
    }
    salida
}

/// Contorno de un rectángulo de esquinas redondas que empieza y acaba en su
/// borde de arriba: varios seguidos se unen por esa línea, sin área.
fn redondeado(puntos: &mut Vec<f32>, x: f64, y: f64, ancho: f64, alto: f64, radio: f64) {
    const PASOS: u8 = 3;
    let r = radio.min(ancho / 2.0).min(alto / 2.0);
    let inicio = puntos.len();
    for (cx, cy, desde) in [
        (x + ancho - r, y + r, -90.0_f64),
        (x + ancho - r, y + alto - r, 0.0),
        (x + r, y + alto - r, 90.0),
        (x + r, y + r, 180.0),
    ] {
        for paso in 0..=PASOS {
            let grados = desde + 90.0 * f64::from(paso) / f64::from(PASOS);
            let (seno, coseno) = grados.to_radians().sin_cos();
            puntos.push((cx + r * coseno) as f32);
            puntos.push((cy + r * seno) as f32);
        }
    }
    let primero = [puntos[inicio], puntos[inicio + 1]];
    puntos.extend(primero);
}

fn cuadrado(puntos: &mut Vec<f32>, x: f64, ancho: f64) {
    redondeado(puntos, x, BORDE, ancho, ALTO, 2.0);
}

fn contorno(x: f64, ancho: f64) -> Vec<f32> {
    let mut puntos = Vec::new();
    redondeado(
        &mut puntos,
        x - 0.75,
        BORDE - 0.75,
        ancho + 1.5,
        ALTO + 1.5,
        2.75,
    );
    puntos
}

impl Tira {
    #[allow(clippy::too_many_lines)] // Un solo reparto, de izquierda a derecha.
    pub fn puntos(&self) -> Puntos {
        let vuelta = i64::from(self.vuelta.max(1));
        let (ultima, fin, sobran, llegada) = match self.meta {
            Meta::Parada {
                ultima, se_acaba, ..
            } => {
                let ultima = i64::from(ultima).max(vuelta);
                // Hasta la vuelta en la que se acaba, si cae detrás de la parada.
                let fin = se_acaba
                    .filter(|p| p.is_finite() && *p < 100_000.0)
                    .map_or(ultima, |p| ((p - PIZCA).ceil() as i64).max(ultima));
                (ultima, fin, 0.0, false)
            }
            Meta::Llegada { ultima, sobran } => {
                let ultima = i64::from(ultima).max(vuelta);
                let sobran = if sobran.is_finite() {
                    sobran.clamp(0.0, 10_000.0)
                } else {
                    0.0
                };
                (ultima, ultima, sobran, true)
            }
        };
        let cuantas_sobran = |k: i64| ((sobran - PIZCA) / k as f64).ceil().max(0.0) as i64;
        let margen = if self.numero { NUMERO } else { 0.0 };
        let util = ANCHO - margen;
        // Lo que ocupa la bandera sale de la cuenta de cuadrados.
        let bloque = |con_sobra: bool| {
            if llegada {
                BANDERA + HUECO_BANDERA + if con_sobra { HUECO_BANDERA } else { -HUECO }
            } else {
                0.0
            }
        };
        let caben =
            ((util - bloque(cuantas_sobran(1) > 0) + HUECO) / (MINIMO + HUECO)).floor() as i64;
        let mut hechas = i64::from(self.hechas).min(vuelta - 1);
        let por_venir = fin - vuelta + 1;
        // Primero se recortan las hechas; si aún no caben, cada cuadrado vale
        // varias vueltas.
        hechas = hechas.min((caben - por_venir - cuantas_sobran(1)).max(0));
        let mut k = 1;
        let principales = loop {
            let lista = grupos(vuelta - hechas, fin, ultima, k);
            if lista.len() as i64 + cuantas_sobran(k) <= caben {
                break lista;
            }
            k += 1;
        };
        let de_sobra = cuantas_sobran(k);
        let total = principales.len() as i64 + de_sobra;
        // Huecos entre cuadrados de un mismo bloque.
        let huecos = if llegada {
            (principales.len() as i64 - 1).max(0) + (de_sobra - 1).max(0)
        } else {
            total - 1
        };
        let ancho = (util
            - bloque(de_sobra > 0)
            - HUECO * huecos as f64
            - if llegada { HUECO } else { 0.0 } * f64::from(u8::from(de_sobra == 0)))
            / total.max(1) as f64;
        let mut p = Puntos {
            cuadrados: u32::try_from(total).unwrap_or(0),
            ancho,
            ..Puntos::default()
        };
        let mut x = BORDE + margen;
        for g in principales {
            let en_curso = g.desde <= vuelta && vuelta <= g.hasta;
            let pasada = g.hasta < vuelta;
            match self.meta {
                Meta::Llegada { .. } => {
                    let color = if pasada {
                        &mut p.verdes_hechas
                    } else {
                        &mut p.verdes
                    };
                    cuadrado(color, x, ancho);
                }
                Meta::Parada {
                    primera, se_acaba, ..
                } => {
                    if pasada {
                        cuadrado(&mut p.apagadas, x, ancho);
                    } else if g.desde > ultima {
                        cuadrado(&mut p.apagadas, x, ancho);
                        let laps = (g.hasta - g.desde + 1) as f64;
                        let lleno = se_acaba
                            .map_or(0.0, |s| ((s - (g.desde - 1) as f64) / laps).clamp(0.0, 1.0));
                        if lleno >= PIZCA {
                            cuadrado(&mut p.sin_gasolina, x, ancho * lleno);
                        }
                    } else if g.hasta >= i64::from(primera.max(1)) {
                        cuadrado(&mut p.ventana, x, ancho);
                    } else {
                        cuadrado(&mut p.quedan, x, ancho);
                    }
                }
            }
            if en_curso {
                p.ahora = contorno(x, ancho);
            }
            x += ancho + HUECO;
        }
        if llegada {
            x += HUECO_BANDERA - HUECO;
            p.bandera = Some(x as f32);
            x += BANDERA + HUECO_BANDERA;
            for i in 0..de_sobra {
                let lleno = ((sobran - (i * k) as f64) / k as f64).clamp(0.0, 1.0);
                if lleno >= 1.0 - PIZCA {
                    cuadrado(&mut p.verdes_sobran, x, ancho);
                } else {
                    cuadrado(&mut p.apagadas, x, ancho);
                    cuadrado(&mut p.verdes_sobran, x, ancho * lleno);
                }
                x += ancho + HUECO;
            }
        }
        p
    }
}
