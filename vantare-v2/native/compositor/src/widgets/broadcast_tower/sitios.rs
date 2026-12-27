//! Dónde va cada cosa de la tira. Todo cae en píxel entero, como en el programa
//! actual (`efficiency::rect`); lo que falta hasta su sitio exacto va en `parte`
//! (octavos) y `resto` (octavos de octavo) y solo mueve la letra: hoy cada una se
//! coloca a cuartos de píxel, y con menos detalle alguna caería en otro.
#![allow(clippy::cast_precision_loss)] // Pocas filas y pocos coches.
use serde_json::{Value, json};

/// Donde empieza la tira, tras el rótulo de la sesión.
pub const INICIO: f32 = 160.0;
/// Por delante de cada grupo, la pastilla de su clase.
pub const GRUPO: f32 = 40.0;
/// La tira se ve de aquí al final.
pub const VISIBLE: f32 = 156.0;

/// Hasta dónde llega la tira.
pub fn fin(con_tiempo: bool) -> f32 {
    1400.0 - if con_tiempo { 50.0 } else { 8.0 }
}

/// Lo que mide cada tarjeta para que quepan `n` y sus `grupos`.
pub fn ancho(n: usize, grupos: usize, con_tiempo: bool) -> f32 {
    let libre = fin(con_tiempo) - INICIO - grupos as f32 * GRUPO;
    (libre / n.max(1) as f32).clamp(1.0, 118.0)
}

const PARTES: [&str; 8] = ["p0", "p1", "p2", "p3", "p4", "p5", "p6", "p7"];

/// El píxel entero de `x` (en puntos) y lo que le falta.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Sitio {
    pub px: f32,
    pub parte: &'static str,
    pub resto: &'static str,
    /// Lo que se ajusta a píxel empieza en el siguiente.
    pub siguiente: bool,
    zoom: f32,
}

impl Sitio {
    pub fn de(x: f32, zoom: f32) -> Self {
        let exacto = x * zoom;
        let px = exacto.floor();
        let falta = exacto - px;
        #[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)] // De 0 a 63.
        let partes = ((falta * 64.0) as usize).min(63);
        let nombre = |i: usize| PARTES.get(i).copied().unwrap_or("p0");
        Self {
            px,
            parte: nombre(partes / 8),
            resto: if falta < 0.001 {
                "nada"
            } else {
                nombre(partes % 8)
            },
            siguiente: falta >= 0.5,
            zoom,
        }
    }

    /// De aquí a `x`, con el borde ajustado a píxel y otra vez en puntos.
    fn hasta(&self, x: f32) -> f32 {
        ((x * self.zoom + 0.5).floor() - self.px).max(0.0) / self.zoom
    }

    /// Un rectángulo de esquinas redondas, como línea cerrada.
    pub fn rectangulo(&self, x: (f32, f32), y: (f32, f32), radio: f32) -> Value {
        let (x0, x1) = (self.hasta(x.0), self.hasta(x.1));
        let radio = radio.min((x1 - x0) / 2.0).max(0.0);
        if x1 <= x0 {
            return json!([]);
        }
        let mut puntos = Vec::new();
        for (cx, cy, desde) in [
            (x0 + radio, y.0 + radio, 180.0_f32),
            (x1 - radio, y.0 + radio, 270.0),
            (x1 - radio, y.1 - radio, 0.0),
            (x0 + radio, y.1 - radio, 90.0),
        ] {
            for paso in 0_u8..=6 {
                let (seno, coseno) = (desde + f32::from(paso) * 15.0).to_radians().sin_cos();
                puntos.extend([cx + radio * coseno, cy + radio * seno]);
            }
        }
        json!(puntos)
    }

    /// Un marco de un punto de grueso, por el centro de su línea.
    pub fn marco(&self, x: (f32, f32), y: (f32, f32)) -> Value {
        let medio = 0.5;
        let (x0, x1) = (self.hasta(x.0) + medio, self.hasta(x.1) - medio);
        if x1 <= x0 {
            return json!([]);
        }
        let (y0, y1) = (y.0 + medio, y.1 - medio);
        json!([x0, y0, x1, y0, x1, y1, x0, y1])
    }
}
