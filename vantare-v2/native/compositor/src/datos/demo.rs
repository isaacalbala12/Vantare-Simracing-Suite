//! Carrera sintética de la demostración: 50 s en bucle sobre los coches de la
//! escena incluida. Cada coche tiene una curva de distancia al jugador; de ella
//! salen las diferencias, la tendencia y las posiciones, así que concuerdan.
//!
//! Qué se ve: adelantas al #51, un doblado al que pasas, amarilla en el sector 2,
//! el #6 entra en boxes y el #51 te devuelve el adelantamiento.

use vantare_domain::{Flag, FlagKind, FlagScope, Quality, Snapshot};

pub const DURACION_S: f64 = 50.0;
pub const PASO_S: f64 = 0.1;
/// Vuelta de referencia de la escena.
const VUELTA_S: f64 = 216.0;
pub const AMARILLA: (f64, f64) = (18.0, 25.0);
pub const BOXES: (f64, f64) = (28.0, 44.0);

type Curva = &'static [(f64, f64)];

/// (dorsal, segundos respecto al jugador —positivo delante—, vueltas).
const COCHES: [(&str, Curva, i32); 8] = [
    (
        "6",
        &[
            (0.0, 4.4),
            (18.0, 3.7),
            (28.0, 3.4),
            (33.0, -0.4),
            (38.0, -8.0),
            (50.0, -9.5),
        ],
        0,
    ),
    (
        "51",
        &[
            (0.0, 1.3),
            (7.0, 0.5),
            (11.0, -0.6),
            (20.0, -1.6),
            (32.0, -2.2),
            (40.0, -0.7),
            (45.0, 0.6),
            (50.0, 1.3),
        ],
        0,
    ),
    ("50", &[(0.0, 0.0), (50.0, 0.0)], 0),
    (
        "93",
        &[
            (0.0, 7.6),
            (18.0, 3.0),
            (25.0, 2.6),
            (34.0, -1.2),
            (50.0, -5.0),
        ],
        -1,
    ),
    (
        "8",
        &[(0.0, -3.1), (18.0, -2.6), (30.0, -2.8), (50.0, -1.8)],
        0,
    ),
    ("20", &[(0.0, -6.0), (25.0, -5.3), (50.0, -5.6)], 0),
    ("46", &[(0.0, 9.0), (50.0, -9.0)], 0),
    ("77", &[(0.0, -8.0), (50.0, -13.0)], 0),
];

fn en(curva: Curva, t: f64) -> f64 {
    let mut anterior = curva[0];
    for &(ti, x) in curva {
        if t <= ti {
            let (t0, x0) = anterior;
            return if ti > t0 {
                x0 + (x - x0) * (t - t0) / (ti - t0)
            } else {
                x
            };
        }
        anterior = (ti, x);
    }
    anterior.1
}

pub struct Demo {
    base: Snapshot,
}

impl Demo {
    pub fn nueva() -> Result<Self, String> {
        let mut base = super::fuente::fotos_de_escena(super::fuente::DEMO)?
            .into_iter()
            .next()
            .ok_or("la escena de demostración está vacía")?;
        let jugador = base
            .state
            .player_car()
            .ok_or("la escena no tiene jugador")?
            .clone();
        let cars = &mut base.state.cars;
        cars.retain(|c| COCHES.iter().any(|(d, ..)| *d == c.number));
        // Los coches del guion que la escena no trae se copian del jugador.
        for (n, (dorsal, ..)) in COCHES.iter().enumerate() {
            if cars.iter().any(|c| c.number == *dorsal) {
                continue;
            }
            let mut coche = jugador.clone();
            coche.id = vantare_domain::CarId(100 + n as u32);
            (*dorsal).clone_into(&mut coche.number);
            let (nombre, vehiculo) = match *dorsal {
                "93" => ("M. Jensen", "Peugeot 9X8"),
                "77" => ("B. Barker", "Ford Mustang GT3"),
                _ => ("P. Invitado", "Porsche 963"),
            };
            nombre.clone_into(&mut coche.driver.name);
            vehiculo.clone_into(&mut coche.vehicle);
            cars.push(coche);
        }
        Ok(Self { base })
    }

    /// Foto del segundo `t` del bucle.
    pub fn foto(&self, t: f64) -> Snapshot {
        let t = t.rem_euclid(DURACION_S);
        let mut foto = self.base.clone();
        foto.sequence = (t / PASO_S) as u64 + 1;
        let amarilla = (AMARILLA.0..AMARILLA.1).contains(&t);
        foto.state.flags = Quality::Reliable(vec![if amarilla {
            Flag {
                kind: FlagKind::Yellow,
                scope: FlagScope::Sector(1),
            }
        } else {
            Flag {
                kind: FlagKind::Green,
                scope: FlagScope::Session,
            }
        }]);
        // Distancia recorrida respecto al jugador, para ordenar la carrera.
        let mut orden = Vec::new();
        for coche in &mut foto.state.cars {
            let Some(&(dorsal, curva, vueltas)) = COCHES.iter().find(|(d, ..)| *d == coche.number)
            else {
                continue;
            };
            let x = en(curva, t);
            // Cero no dice de qué lado está: el coche saldría de la tabla una foto.
            let visto = (x * 100.0).round() / 100.0;
            coche.relative_s = Quality::Reliable(if visto == 0.0 && dorsal != "50" {
                0.01
            } else {
                visto
            });
            coche.relative_laps = Quality::Reliable(vueltas);
            // Segundos por vuelta: negativo, se acerca.
            let cambio = (en(curva, t + 1.0).abs() - x.abs()) * 3.0;
            coche.relative_trend_s_per_lap = Quality::Estimated(cambio.clamp(-2.5, 2.5));
            coche.in_pits = Quality::Reliable(dorsal == "6" && (BOXES.0..BOXES.1).contains(&t));
            orden.push((coche.id, x + f64::from(vueltas) * VUELTA_S));
        }
        orden.sort_by(|a, b| b.1.total_cmp(&a.1));
        let mut por_clase = std::collections::HashMap::new();
        for (general, (id, _)) in orden.iter().enumerate() {
            if let Some(coche) = foto.state.cars.iter_mut().find(|c| c.id == *id) {
                coche.position = Quality::Reliable(general as u32 + 1);
                let puesto = por_clase
                    .entry(coche.class.as_ref().map(|c| c.id))
                    .or_insert(0);
                *puesto += 1;
                coche.class_position = Quality::Reliable(*puesto);
            }
        }
        foto
    }
}
