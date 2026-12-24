//! Lo que se mueve en el Delta, como `native/ui/src/delta/motion.rs`: el
//! relleno de la barra, los avisos de vuelta y el cruce del cero. Los tiempos
//! son segundos de `Momento::ahora`; no mira ningún reloj.
use vantare_domain::delta::{self, Board, Event, Status, Tone};

const RELLENO_S: f64 = 0.14;
const CRUCE_S: f64 = 0.7;

/// Extremo izquierdo y ancho del relleno, en partes de la pista entera.
pub type Relleno = [f32; 2];

#[derive(Clone, Copy)]
enum Tramo {
    /// Eficiencia: los dos extremos, en línea recta.
    Relleno { de: Relleno, a: Relleno },
    /// Vantare: el valor con signo (−1..1), con frenada cúbica.
    Barra { de: f32, a: f32, dura: f64 },
}

#[derive(Clone, Default)]
pub struct Movimiento {
    tramo: Option<(f64, Tramo)>,
    avisos: Vec<(f64, Event)>,
    cruce: Option<(f64, Tone)>,
    lado: Option<Tone>,
}

pub fn geometria(b: &Board) -> Relleno {
    let p = b.progress.unwrap_or(0.0);
    [0.5 + p.min(0.0) * 0.5, p.abs() * 0.5]
}

/// Nada de lo que enseña Vantare ha cambiado.
fn mismo_dibujo(a: &Board, b: &Board) -> bool {
    (a.source_state, a.player_present, a.banner, a.reference)
        == (b.source_state, b.player_present, b.banner, b.reference)
        && (a.reference_lap_s, a.delta_s, a.phase, a.predicted_s)
            == (b.reference_lap_s, b.delta_s, b.phase, b.predicted_s)
        && (a.lap, a.sector, &a.sectors, a.best_lap_s)
            == (b.lap, b.sector, &b.sectors, b.best_lap_s)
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
            self.tramo = Some((ahora, Tramo::Relleno { de, a }));
        }
    }

    /// Vantare: un tablero nuevo, con el valor de su barra. Sin tablero
    /// anterior, aparece ya en su sitio.
    pub fn vantare(&mut self, antes: Option<&Board>, b: &Board, (a, dura): (f32, f64), ahora: f64) {
        let mut de = a;
        if let Some(antes) = antes {
            de = self.barra(ahora);
            self.observar(antes, b, ahora);
            if mismo_dibujo(antes, b) {
                return;
            }
            if matches!((antes.best_lap_s, b.best_lap_s), (Some(x), Some(y)) if y < x - 1e-6) {
                self.avisar(ahora, Event::PersonalBest);
            }
        }
        self.tramo = Some((ahora, Tramo::Barra { de, a, dura }));
    }

    pub fn barra(&self, ahora: f64) -> f32 {
        match self.tramo {
            Some((t0, Tramo::Barra { de, a, dura })) => {
                let t = parte(ahora - t0, dura);
                mezcla(de, a, 1.0 - (1.0 - t).powi(3))
            }
            Some((t0, Tramo::Relleno { de, a })) => {
                let t = parte(ahora - t0, RELLENO_S);
                let ancho = mezcla(de[1], a[1], t);
                if mezcla(de[0], a[0], t) < 0.5 {
                    -2.0 * ancho
                } else {
                    2.0 * ancho
                }
            }
            None => 0.0,
        }
    }

    pub fn relleno(&self, b: &Board, ahora: f64) -> Relleno {
        match self.tramo {
            Some((t0, Tramo::Relleno { de, a })) => {
                let t = parte(ahora - t0, RELLENO_S);
                [mezcla(de[0], a[0], t), mezcla(de[1], a[1], t)]
            }
            Some((_, Tramo::Barra { .. })) => {
                let v = self.barra(ahora);
                [0.5 + v.min(0.0) * 0.5, v.abs() * 0.5]
            }
            None => geometria(b),
        }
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

    /// Movimiento reducido en Vantare: la barra en su sitio y sin destello.
    pub fn asentar(&mut self) {
        match &mut self.tramo {
            Some((_, Tramo::Relleno { de, a })) => *de = *a,
            Some((_, Tramo::Barra { de, a, .. })) => *de = *a,
            None => {}
        }
        self.avisos.retain(|a| a.1 != Event::PersonalBest);
    }

    /// La barra se está moviendo.
    pub fn mueve(&self, ahora: f64) -> bool {
        match self.tramo {
            Some((t, Tramo::Relleno { .. })) => ahora - t < RELLENO_S,
            Some((t, Tramo::Barra { de, a, dura })) => {
                de.to_bits() != a.to_bits() && ahora - t < dura
            }
            None => false,
        }
    }
}
