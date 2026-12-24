//! Lo que se mueve en el Delta, como `native/ui/src/delta/motion.rs`: el
//! relleno de la barra, los avisos de vuelta y el cruce del cero. Los tiempos
//! son segundos de `Momento::ahora`; no mira ningún reloj.
use vantare_domain::delta::{self, Board, Event, Status, Tone};

const RELLENO_S: f64 = 0.14;
const CRUCE_S: f64 = 0.7;

/// Extremo izquierdo y ancho del relleno, en partes de la pista entera.
pub type Relleno = [f32; 2];

#[derive(Clone, Default)]
pub struct Movimiento {
    /// Eficiencia: cuándo empezó el relleno a moverse, de dónde y a dónde. El de
    /// Vantare lo desliza la compositora.
    tramo: Option<(f64, Relleno, Relleno)>,
    avisos: Vec<(f64, Event)>,
    cruce: Option<(f64, Tone)>,
    lado: Option<Tone>,
}

pub fn geometria(b: &Board) -> Relleno {
    let p = b.progress.unwrap_or(0.0);
    [0.5 + p.min(0.0) * 0.5, p.abs() * 0.5]
}

fn lado(tono: Tone) -> Option<Tone> {
    (tono != Tone::Neutral).then_some(tono)
}

fn vida(aviso: Event) -> f64 {
    if aviso == Event::PersonalBest {
        4.0
    } else {
        2.6
    }
}

#[allow(clippy::cast_possible_truncation)] // Acotado a 0..1.
fn parte(pasado: f64, dura: f64) -> f32 {
    if dura > 0.0 {
        (pasado / dura).clamp(0.0, 1.0) as f32
    } else {
        1.0
    }
}

fn mezcla(de: f32, a: f32, t: f32) -> f32 {
    de + (a - de) * t
}

impl Movimiento {
    fn avisar(&mut self, ahora: f64, aviso: Event) {
        self.avisos.retain(|a| a.1 != aviso);
        self.avisos.push((ahora, aviso));
    }

    /// Avisos y cruce. `false` si se empieza de cero (otra sesión, otro coche,
    /// otra referencia, sin dato fiable).
    fn observar(&mut self, antes: &Board, b: &Board, ahora: f64) -> bool {
        if antes.identity != b.identity
            || antes.reference != b.reference
            || antes.status != Status::Ready
            || b.status != Status::Ready
        {
            self.avisos.clear();
            self.cruce = None;
            self.lado = lado(b.tone);
            return false;
        }
        self.lado = lado(antes.tone).or(self.lado);
        if let Some(a) = lado(b.tone) {
            if self.lado.is_some_and(|de| de != a) {
                self.cruce = Some((ahora, a));
            }
            self.lado = Some(a);
        }
        if let Some(aviso) = delta::event(antes, b) {
            self.avisar(ahora, aviso);
        }
        true
    }

    /// Eficiencia: un tablero nuevo.
    pub fn eficiencia(&mut self, antes: &Board, b: &Board, ahora: f64) {
        let de = self.relleno(antes, ahora);
        if !self.observar(antes, b, ahora) {
            self.tramo = None;
        } else if antes.progress != b.progress {
            let a = geometria(b);
            self.tramo = Some((ahora, de, a));
        }
    }

    /// Vantare: un tablero nuevo.
    pub fn vantare(&mut self, antes: Option<&Board>, b: &Board, ahora: f64) {
        self.tramo = None;
        let Some(antes) = antes else { return };
        self.observar(antes, b, ahora);
        if matches!((antes.best_lap_s, b.best_lap_s), (Some(x), Some(y)) if y < x - 1e-6) {
            self.avisar(ahora, Event::PersonalBest);
        }
    }

    pub fn relleno(&self, b: &Board, ahora: f64) -> Relleno {
        self.tramo.map_or_else(
            || geometria(b),
            |(t0, de, a)| {
                let t = parte(ahora - t0, RELLENO_S);
                [mezcla(de[0], a[0], t), mezcla(de[1], a[1], t)]
            },
        )
    }

    /// El aviso a la vista; el fundido de salida lo pone el diseño.
    pub fn aviso(&self, ahora: f64) -> Option<Event> {
        self.avisos
            .iter()
            .max_by(|a, b| a.0.total_cmp(&b.0))
            .filter(|(t, e)| ahora - t < vida(*e))
            .map(|(_, e)| *e)
    }

    /// Si se ve el cruce y su color, que se conserva mientras se apaga.
    pub fn cruce(&self, ahora: f64) -> (bool, Option<Tone>) {
        (
            self.cruce.is_some_and(|(t, _)| ahora - t < CRUCE_S),
            self.cruce.map(|c| c.1),
        )
    }

    /// Fuerza (1..0) del destello morado de una vuelta récord.
    pub fn destello(&self, ahora: f64, dura: f64) -> f32 {
        self.avisos
            .iter()
            .find(|a| a.1 == Event::PersonalBest)
            .map_or(0.0, |(t, _)| 1.0 - parte(ahora - t, dura))
    }

    /// Movimiento reducido en Vantare: sin destello.
    pub fn asentar(&mut self) {
        self.avisos.retain(|a| a.1 != Event::PersonalBest);
    }

    /// La barra se está moviendo.
    pub fn mueve(&self, ahora: f64) -> bool {
        self.tramo.is_some_and(|(t, ..)| ahora - t < RELLENO_S)
    }
}
