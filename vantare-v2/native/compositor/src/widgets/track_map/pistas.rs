//! De dónde sale el trazado: los circuitos que trae el programa o, si el de ahora
//! no está, el que se aprende con una vuelta del coche propio (solo en memoria).
use vantare_domain::{CarId, Pose, Quality, Snapshot, SourceState};

/// Un trazado de LMU. El juego distingue recinto y trazado, y publica uno u otro:
/// valen los dos nombres, y la longitud dice cuál de los del recinto es.
struct Pista {
    recinto: &'static str,
    trazado: &'static str,
    /// El que cabe en la cabecera del mapa.
    corto: &'static str,
    /// La que declara el juego.
    largo_m: f64,
    /// Pares `i16` (x, y) en cuartos de metro, en el mundo del juego y repartidos
    /// por igual a lo largo de la vuelta desde la meta.
    datos: &'static [u8],
}

macro_rules! pistas {
    ($($recinto:literal, $trazado:literal, $corto:literal, $largo:literal, $fichero:literal;)*) => {
        &[$(Pista {
            recinto: $recinto,
            trazado: $trazado,
            corto: $corto,
            largo_m: $largo,
            datos: include_bytes!(concat!("pistas/", $fichero, ".bin")),
        }),*]
    };
}

/// Sacados de la telemetría que graba LMU. Spa Endurance es el mismo asfalto que
/// Spa: solo cambian los boxes.
#[rustfmt::skip]
static PISTAS: &[Pista] = pistas![
    "Algarve International Circuit", "Algarve International Circuit", "Portimão", 4635.3, "algarve-international-circuit";
    "Autodromo Enzo e Dino Ferrari", "Autodromo Enzo e Dino Ferrari", "Imola", 4900.7, "autodromo-enzo-e-dino-ferrari";
    "Autodromo Nazionale Monza", "Autodromo Nazionale Monza", "Monza", 5780.6, "autodromo-nazionale-monza";
    "Autodromo Nazionale Monza", "Monza Curva Grande Circuit", "Curva Grande", 5745.1, "monza-curva-grande-circuit";
    "Autódromo José Carlos Pace", "Autódromo José Carlos Pace", "Interlagos", 4273.2, "autodromo-jose-carlos-pace";
    "Bahrain International Circuit", "Bahrain International Circuit", "Bahrain", 5386.8, "bahrain-international-circuit";
    "Bahrain International Circuit", "Bahrain Outer Circuit", "Bahrain Outer", 3511.1, "bahrain-outer-circuit";
    "Circuit de Barcelona", "Circuit de Barcelona", "Barcelona", 4655.1, "circuit-de-barcelona";
    "Circuit de Spa-Francorchamps", "Circuit de Spa-Francorchamps", "Spa", 6981.6, "circuit-de-spa-francorchamps";
    "Circuit de Spa-Francorchamps", "Circuit de Spa-Francorchamps Endurance", "Spa Endurance", 6981.6, "circuit-de-spa-francorchamps";
    "Circuit de la Sarthe", "Circuit de la Sarthe", "Le Mans", 13624.0, "circuit-de-la-sarthe";
    "Circuit de la Sarthe", "Circuit de la Sarthe Mulsanne", "Mulsanne", 13560.9, "circuit-de-la-sarthe-mulsanne";
    "Circuit of the Americas", "Circuit of the Americas", "COTA", 5497.4, "circuit-of-the-americas";
    "Circuit of the Americas", "COTA National Circuit", "COTA National", 3707.0, "cota-national-circuit";
    "Daytona International Speedway", "Daytona International Speedway Road Course", "Daytona", 5733.8, "daytona-international-speedway-road-course";
    "Fuji Speedway", "Fuji Speedway", "Fuji", 4535.8, "fuji-speedway";
    "Fuji Speedway", "Fuji Speedway Classic", "Fuji Classic", 4502.0, "fuji-speedway-classic";
    "Lusail International Circuit", "Lusail Short Circuit", "Lusail Short", 3676.3, "lusail-short-circuit";
    "Paul Ricard Circuit", "Paul Ricard - 1A-V2", "Paul Ricard", 5758.3, "paul-ricard-1a-v2";
    "Sebring International Raceway", "Sebring International Raceway", "Sebring", 5820.3, "sebring-international-raceway";
    "Silverstone Circuit", "Silverstone International Circuit", "Silverstone Int.", 2962.1, "silverstone-international-circuit";
    "WeatherTech Raceway Laguna Seca", "WeatherTech Raceway Laguna Seca", "Laguna Seca", 3590.4, "weathertech-raceway-laguna-seca";
];

/// Dos trazados del mismo recinto se llevan 33 m o más.
const LARGO_M: f64 = 10.0;
/// Con el coche en pista a más de esto de donde debería, el trazado es otro.
const LEJOS_M: f64 = 150.0;
/// Cuánto tiene que durar para descartarlo del todo.
const LEJOS_S: f64 = 1.0;
/// Al aprender: un punto cada tanto.
const PASO_M: f64 = 5.0;
/// Entre dos fotos nadie avanza tanto: es un teletransporte o un atajo.
const SALTO_M: f64 = 80.0;
/// Lo que puede retroceder la distancia sin que la vuelta deje de valer.
const ATRAS_M: f64 = 20.0;
/// Lo que se puede desviar lo recorrido de la longitud del circuito: por la
/// trazada sale hasta un 2 % más corto.
const DESVIO: f64 = 0.04;

type Punto = (f64, f64);

fn hasta(a: Punto, b: Punto) -> f64 {
    (a.0 - b.0).hypot(a.1 - b.1)
}

/// Letras y cifras: ni tildes, que pueden llegar mal, ni signos ni mayúsculas.
fn mismo(a: &str, b: &str) -> bool {
    let limpio = |s: &'_ str| -> Vec<u8> {
        s.bytes()
            .filter(u8::is_ascii_alphanumeric)
            .map(|b| b.to_ascii_lowercase())
            .collect()
    };
    limpio(a) == limpio(b)
}

fn pista(nombre: &str, largo_m: f64) -> Option<&'static Pista> {
    PISTAS.iter().find(|p| {
        (p.largo_m - largo_m).abs() <= LARGO_M
            && (mismo(p.trazado, nombre) || mismo(p.recinto, nombre))
    })
}

/// El nombre corto de un circuito del programa; sin longitud, solo si el nombre
/// basta para saber cuál es.
pub fn corto(nombre: &str, largo_m: Option<f64>) -> Option<&'static str> {
    let por_nombre = || PISTAS.iter().find(|p| mismo(p.trazado, nombre));
    largo_m
        .and_then(|largo| pista(nombre, largo))
        .or_else(por_nombre)
        .map(|p| p.corto)
}

fn del_paquete(nombre: &str, largo_m: f64) -> Option<Vec<Punto>> {
    let pista = pista(nombre, largo_m)?;
    let metros = |a, b| f64::from(i16::from_le_bytes([a, b])) / 4.0;
    let (pares, _) = pista.datos.as_chunks::<4>();
    Some(
        pares
            .iter()
            .map(|&[a, b, c, d]| (metros(a, b), metros(c, d)))
            .collect(),
    )
}

/// Lo que hace falta del coche propio en marcha y fuera de boxes.
struct Paso {
    sesion: (u64, u64, CarId),
    sitio: Punto,
    distancia: f64,
}

enum Coche {
    EnPista(Paso),
    EnBoxes,
    /// Pausa, o una foto a la que le falta algo: ni suma ni resta.
    NoSeSabe,
}

fn coche(foto: &Snapshot) -> Coche {
    let Some(yo) = foto.state.player_car() else {
        return Coche::NoSeSabe;
    };
    match (yo.in_pits.current(), &yo.pose, &yo.lap_distance_m) {
        _ if foto.state.source_state != SourceState::Live => Coche::NoSeSabe,
        (Some(true), ..) => Coche::EnBoxes,
        (Some(false), Quality::Reliable(Pose { x_m, y_m, .. }), Quality::Reliable(d))
            if x_m.is_finite() && y_m.is_finite() && d.is_finite() =>
        {
            Coche::EnPista(Paso {
                sesion: (foto.epoch, foto.state.session.id.0, yo.id),
                sitio: (*x_m, *y_m),
                distancia: *d,
            })
        }
        _ => Coche::NoSeSabe,
    }
}

/// La vuelta que se está grabando, de meta a meta.
#[derive(Default)]
struct Vuelta {
    /// Vacía hasta pasar por meta.
    puntos: Vec<Punto>,
    recorrido: f64,
    antes: Option<Paso>,
}

impl Vuelta {
    /// El trazado, si con este paso se acaba una vuelta entera y limpia.
    fn sumar(&mut self, paso: Paso, largo_m: f64) -> Option<Vec<Punto>> {
        let antes = self.antes.take();
        let sigue = antes
            .as_ref()
            .filter(|a| a.sesion == paso.sesion && hasta(a.sitio, paso.sitio) <= SALTO_M);
        let mut hecha = None;
        let avance = sigue.map(|a| paso.distancia - a.distancia);
        match (sigue, avance) {
            (Some(a), _)
                if a.distancia > largo_m - 2.0 * SALTO_M && paso.distancia < 2.0 * SALTO_M =>
            {
                hecha = std::mem::take(self).cerrar(largo_m);
                self.puntos.push(paso.sitio);
            }
            (_, Some(avance)) if (-ATRAS_M..=SALTO_M).contains(&avance) => {
                if let Some(&ultimo) = self.puntos.last() {
                    let trecho = hasta(ultimo, paso.sitio);
                    if trecho >= PASO_M {
                        self.recorrido += trecho;
                        self.puntos.push(paso.sitio);
                    }
                }
                // Dando vueltas sobre sí mismo no se llena la memoria.
                if self.recorrido > largo_m * (1.0 + DESVIO) {
                    *self = Self::default();
                }
            }
            _ => *self = Self::default(),
        }
        self.antes = Some(paso);
        hecha
    }

    fn cerrar(mut self, largo_m: f64) -> Option<Vec<Punto>> {
        let primero = *self.puntos.first()?;
        // La distancia llega más tarde que la posición: puede haberse pasado de meta.
        while let [.., a, b] = self.puntos[..]
            && hasta(a, primero) <= hasta(b, primero)
        {
            self.puntos.pop();
            self.recorrido -= hasta(a, b);
        }
        let cierre = hasta(*self.puntos.last()?, primero);
        let entera = ((self.recorrido + cierre) / largo_m - 1.0).abs() <= DESVIO;
        let paso = self.puntos.len().div_ceil(super::modelo::MAX_PUNTOS);
        (entera && cierre <= SALTO_M && self.puntos.len() >= 3)
            .then(|| self.puntos.into_iter().step_by(paso).collect())
    }
}

/// Lo que dice el pie mientras no hay trazado.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub enum Espera {
    /// Falta el circuito, su longitud o el coche propio.
    #[default]
    Datos,
    /// Se aprende en cuanto pase por meta.
    Meta,
    /// Se está aprendiendo.
    EstaVuelta,
}

/// El circuito de ahora y su trazado. Se decide una vez por circuito.
#[derive(Default)]
pub struct Pistas {
    /// Vacío mientras no se sepa.
    nombre: String,
    largo_m: f64,
    puntos: Option<Vec<Punto>>,
    /// El trazado es del paquete y hay que comprobarlo con el coche propio.
    comprobar: bool,
    /// El coche ya ha estado donde tocaba.
    casa: bool,
    lejos_desde: Option<f64>,
    vuelta: Vuelta,
    espera: Espera,
}

impl Pistas {
    /// El trazado para esta foto, o `None` si no se sabe seguro, y qué falta.
    pub fn mirar(&mut self, foto: &Snapshot, ahora: f64) -> (Option<&[Punto]>, Espera) {
        let vale = self.decidir(foto, ahora);
        (self.puntos.as_deref().filter(|_| vale), self.espera)
    }

    fn decidir(&mut self, foto: &Snapshot, ahora: f64) -> bool {
        let sesion = &foto.state.session;
        let (Some(nombre), Some(&largo_m)) = (
            sesion.track_name.last_known(),
            sesion.track_length_m.last_known(),
        ) else {
            self.espera = Espera::Datos;
            return false;
        };
        if nombre.trim().is_empty() || !largo_m.is_finite() || largo_m < 3.0 * SALTO_M {
            self.espera = Espera::Datos;
            return false;
        }
        // La longitud es la misma en toda la sesión: se compara tal cual.
        if self.nombre != *nombre || (self.largo_m - largo_m).abs() > 0.5 {
            let puntos = del_paquete(nombre, largo_m);
            *self = Self {
                nombre: nombre.clone(),
                largo_m,
                comprobar: puntos.is_some(),
                puntos,
                ..Self::default()
            };
        }
        let coche = coche(foto);
        if self.comprobar && self.no_casa(&coche, ahora) {
            return false;
        }
        if self.puntos.is_none() {
            let datos = foto.state.player_car().is_some_and(|yo| {
                yo.in_pits.last_known().is_some() && yo.lap_distance_m.last_known().is_some()
            });
            self.aprender(coche, datos);
        }
        true
    }

    /// Si no hay que enseñar el trazado del paquete. En boxes no se mira: el garaje
    /// puede quedar lejos.
    fn no_casa(&mut self, coche: &Coche, ahora: f64) -> bool {
        let (Some(puntos), Coche::EnPista(paso)) = (&self.puntos, coche) else {
            return self.lejos_desde.is_some() && !self.casa;
        };
        // Un punto cada pocos metros: `n` cabe de sobra en un `f64`.
        #[allow(
            clippy::cast_possible_truncation,
            clippy::cast_precision_loss,
            clippy::cast_sign_loss
        )]
        let i = (paso.distancia.max(0.0) / self.largo_m * puntos.len() as f64) as usize;
        if hasta(puntos[i % puntos.len()], paso.sitio) <= LEJOS_M {
            self.casa = true;
            self.lejos_desde = None;
            return false;
        }
        let desde = *self.lejos_desde.get_or_insert(ahora);
        if ahora - desde >= LEJOS_S {
            // No es este: se aprende.
            self.puntos = None;
            self.comprobar = false;
            return false;
        }
        !self.casa
    }

    fn aprender(&mut self, coche: Coche, datos: bool) {
        match coche {
            Coche::EnPista(paso) => {
                self.puntos = self.vuelta.sumar(paso, self.largo_m);
                if self.puntos.is_some() {
                    self.vuelta = Vuelta::default();
                }
            }
            Coche::EnBoxes => self.vuelta = Vuelta::default(),
            Coche::NoSeSabe => {}
        }
        self.espera = match (datos, self.vuelta.puntos.is_empty()) {
            (false, _) => Espera::Datos,
            (true, true) => Espera::Meta,
            (true, false) => Espera::EstaVuelta,
        };
    }
}

/// Nombres, longitud y puntos de cada trazado, para las pruebas.
#[cfg(test)]
pub fn todas() -> impl Iterator<Item = (&'static str, &'static str, f64, Vec<Punto>)> {
    PISTAS.iter().map(|p| {
        let puntos = del_paquete(p.trazado, p.largo_m).expect("está en la tabla");
        (p.recinto, p.trazado, p.largo_m, puntos)
    })
}
