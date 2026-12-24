//! Los textos y los sitios de la tira (`native/ui/src/broadcast_tower/mod.rs`), y
//! quién acaba de ganar o perder puesto (`motion.rs`).
#![allow(clippy::many_single_char_names)] // Modelo, contenido, ajustes, sitio y su x.
#![allow(clippy::cast_precision_loss)] // Pocas filas y pocos coches.
use serde_json::{Value, json};
use vantare_domain::broadcast_tower::{Accent, Row, Status, ViewModel, project_rows, status_text};
use vantare_domain::format::{Language, PLACEHOLDER, Preferences};
use vantare_domain::widget_settings::broadcast_tower::Settings;
use vantare_domain::{CarId, Snapshot};

use super::carrusel::Carrusel;
use super::sitios::{self, GRUPO, INICIO, Sitio};
use crate::comun::pausa::{Foto, Pausa, Pintado};
use crate::widgets::Momento;

/// Lo que se ve entera la marca de un adelantamiento; luego se apaga.
const MARCA_S: f64 = 0.25;
/// Avance de una letra de Space Mono a 10 puntos.
const LETRA_GAP: f32 = 6.12;

/// Los ajustes del usuario, normalizados.
#[derive(Clone, Debug, PartialEq)]
pub struct Ajustes {
    pub filas: usize,
    pub tiempo: bool,
    pub carrusel: bool,
    pub prefs: Preferences,
}

impl Ajustes {
    pub fn de(ajustes: &Settings, prefs: Preferences) -> Self {
        let s = ajustes.normalized();
        Self {
            filas: s.row_count,
            tiempo: s.show_weather,
            carrusel: s.driver_carousel,
            prefs,
        }
    }

    fn dice(&self, es: &'static str, en: &'static str) -> &'static str {
        if self.prefs.language == Language::Es {
            es
        } else {
            en
        }
    }
}

/// Lo que se congela con la pausa.
#[derive(Clone, Debug, PartialEq)]
struct Contenido {
    vm: ViewModel,
    /// Época y sesión.
    carrera: (u64, u64),
}

fn calcular(foto: &Snapshot, a: &Ajustes) -> Contenido {
    Contenido {
        vm: project_rows(foto, a.prefs, a.filas),
        carrera: (foto.epoch, foto.state.session.id.0),
    }
}

/// Quién ha cambiado de puesto desde la foto anterior.
#[derive(Default)]
struct Adelantamientos {
    carrera: Option<(u64, u64)>,
    antes: Vec<CarId>,
    /// Coche, si gana, y hasta cuándo.
    marcas: Vec<(CarId, bool, f64)>,
}

impl Adelantamientos {
    fn mirar(&mut self, c: &Contenido, ahora: f64, reducido: bool) {
        self.marcas.retain(|(.., fin)| !reducido && ahora < *fin);
        let ids: Vec<CarId> = c.vm.rows.iter().map(|r| r.id).collect();
        let claro = c.vm.status == Status::Ready && c.vm.rows.iter().all(|r| r.place.is_some());
        if !claro {
            // Sin puestos seguros no hay adelantamientos, ni con lo de antes.
            self.antes.clear();
            self.marcas.clear();
            return;
        }
        if self.carrera != Some(c.carrera) {
            *self = Self {
                carrera: Some(c.carrera),
                ..Self::default()
            };
        }
        if self.antes != ids {
            if !reducido {
                let comunes = |a: &[CarId], b: &[CarId]| -> Vec<CarId> {
                    a.iter().filter(|id| b.contains(id)).copied().collect()
                };
                // Solo cuentan los que ya estaban: entrar en la tira no es adelantar.
                let (viejo, nuevo) = (comunes(&self.antes, &ids), comunes(&ids, &self.antes));
                self.marcas.clear();
                for (i, id) in nuevo.iter().enumerate() {
                    if let Some(era) = viejo.iter().position(|v| v == id).filter(|era| *era != i) {
                        self.marcas.push((*id, i < era, ahora + MARCA_S));
                    }
                }
            }
            self.antes = ids;
        }
    }

    fn de(&self, id: CarId) -> Option<bool> {
        self.marcas
            .iter()
            .find(|(otro, ..)| *otro == id)
            .map(|(_, gana, _)| *gana)
    }
}

#[derive(Default)]
pub struct Memoria {
    pausa: Pausa<Ajustes, Contenido>,
    adelantamientos: Adelantamientos,
    carrusel: Carrusel,
    carrera: (u64, u64),
    zoom: f32,
    girando: bool,
}

impl Memoria {
    /// Queda una marca por apagar o el carrusel gira.
    pub fn activa(&self) -> bool {
        self.girando || !self.adelantamientos.marcas.is_empty()
    }

    /// Se va a pintar en otra escena.
    pub fn recolocar(&mut self) {
        self.carrusel.recolocar();
    }

    pub fn pintar(&mut self, foto: &dyn Foto, a: &Ajustes, momento: Momento) -> Value {
        if self.zoom.to_bits() != momento.zoom.to_bits() {
            self.zoom = momento.zoom;
            self.recolocar();
        }
        let pintado = self
            .pausa
            .pintar(foto, a, momento.ahora, calcular, |c| !c.vm.rows.is_empty());
        let (c, pausa) = match pintado {
            Pintado::EnMarcha(c) => (c, false),
            Pintado::EnPausa(c) => (c, true),
        };
        if self.carrera != c.carrera {
            self.carrera = c.carrera;
            self.carrusel = Carrusel::default();
        }
        if pausa {
            self.adelantamientos.marcas.clear();
        } else {
            self.adelantamientos
                .mirar(&c, momento.ahora, momento.reducido);
        }
        self.girando = a.carrusel && !pausa && !momento.reducido && !c.vm.rows.is_empty();
        let mut m = modelo(&c, pausa, a);
        self.colocar(&mut m, &c, a, momento, pausa);
        m
    }

    /// Las tarjetas, las pastillas de clase y los marcos de quien va pegado.
    fn colocar(
        &mut self,
        m: &mut Value,
        c: &Contenido,
        a: &Ajustes,
        momento: Momento,
        pausa: bool,
    ) {
        let filas = &c.vm.rows;
        let zoom = momento.zoom;
        let nuevo_grupo = |i: usize| {
            i == 0
                || filas.get(i.wrapping_sub(1)).map(|r| &r.class) != filas.get(i).map(|r| &r.class)
        };
        let grupos = (0..filas.len()).filter(|i| nuevo_grupo(*i)).count();
        let ancho = sitios::ancho(filas.len(), grupos, a.tiempo);
        let fin = sitios::fin(a.tiempo);
        // En pausa el carrusel se queda donde estaba.
        let gira = a.carrusel && !momento.reducido && !filas.is_empty();
        if gira {
            let largo = filas.len() as f32 * ancho + grupos as f32 * GRUPO;
            let periodo = f64::from(largo.max(fin - INICIO));
            self.carrusel.avanzar(momento.ahora, periodo, pausa);
        } else {
            self.carrusel.parar();
        }
        let mut vivas = Vec::new();
        let mut sitio = |id: String, x: f32, w: f32| -> Option<(String, f32)> {
            if !gira {
                return Some((id, x));
            }
            let (id, x) = self.carrusel.pieza(&id, x, w, fin)?;
            vivas.push(id.clone());
            Some((id, x))
        };
        let intervalos = intervalos(filas);
        let (mut fijos, mut tarjetas) = (Vec::new(), Vec::new());
        let mut grupo = 0_u8;
        for (i, fila) in filas.iter().enumerate() {
            if nuevo_grupo(i) {
                let x = INICIO + i as f32 * ancho + f32::from(grupo) * GRUPO;
                if let Some((id, x)) = sitio(format!("clase-{grupo}"), x, 36.0) {
                    fijos.push(fijo(
                        &id,
                        Sitio::de(x, zoom),
                        &json!({
                            "clase": clase_corta(&fila.class),
                            "acento": acento(fila.accent),
                        }),
                    ));
                }
                grupo += 1;
            }
            let x = INICIO + i as f32 * ancho + f32::from(grupo) * GRUPO;
            if let Some(Some(intervalo)) = intervalos.get(i) {
                let largo = 2.0 * ancho - 4.0;
                if let Some((id, en)) = sitio(format!("marco-{i}"), x, largo) {
                    let s = Sitio::de(en, zoom);
                    let marco = s.marco((en, en + largo), (10.0, 46.0));
                    fijos.push(fijo(&id, s, &json!({ "marco": marco })));
                    // Sin su marco, el número no diría entre quiénes es.
                    if let Some((id, x)) = sitio(format!("intervalo-{i}"), x + ancho - 14.0, 28.0) {
                        fijos.push(fijo(
                            &id,
                            Sitio::de(x, zoom),
                            &json!({
                                "intervalo": intervalo, "con_intervalo": true,
                            }),
                        ));
                    }
                }
            }
            if let Some((id, x)) = sitio(coche(c.carrera, fila.id), x, ancho) {
                let marca = self.adelantamientos.de(fila.id);
                tarjetas.push(tarjeta(&id, Sitio::de(x, zoom), (x, ancho), fila, marca, a));
            }
        }
        if gira {
            self.carrusel.limpiar(&vivas);
        }
        m["fijos"] = fijos.into();
        m["tarjetas"] = tarjetas.into();
    }
}

/// Con otra carrera, el mismo número es otro coche: no se desliza.
fn coche((epoca, sesion): (u64, u64), id: CarId) -> String {
    format!("coche-{epoca}-{sesion}-{}", id.0)
}

fn fijo(id: &str, s: Sitio, propio: &Value) -> Value {
    let mut f = json!({
        "id": id, "x": s.px, "parte": s.parte, "resto": s.resto, "siguiente": s.siguiente,
        "clase": "", "acento": "ninguno", "marco": [],
        "intervalo": "", "con_intervalo": false,
    });
    for (clave, valor) in propio.as_object().into_iter().flatten() {
        f[clave] = valor.clone();
    }
    f
}

fn tarjeta(
    id: &str,
    s: Sitio,
    (x, ancho): (f32, f32),
    fila: &Row,
    marca: Option<bool>,
    a: &Ajustes,
) -> Value {
    let gap = if fila.in_pits {
        "BOX"
    } else if matches!(fila.gap.as_str(), "LÍDER" | "LEADER") {
        a.dice("Líder", "Leader")
    } else {
        &fila.gap
    };
    json!({
        "id": id,
        "x": s.px,
        "parte": s.parte, "resto": s.resto,
        "propia": if fila.is_player {
            s.rectangulo((x, x + ancho - 4.0), (10.0, 46.0), 6.0)
        } else {
            json!([])
        },
        "marca": s.rectangulo((x + 4.0, x + ancho - 4.0), (44.0, 46.0), 1.0),
        "marca_viva": marca.is_some(),
        "marca_tono": if marca == Some(false) { "pierde" } else { "gana" },
        "puesto": fila.place.map_or_else(|| PLACEHOLDER.into(), |p| p.to_string()),
        "piloto": codigo(&fila.name),
        "gap": que_quepa(gap, ancho - 69.0),
    })
}

/// Lo que cabe en `ancho`, con «…» si se corta: la letra es de paso fijo.
fn que_quepa(texto: &str, ancho: f32) -> String {
    #[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)] // Pocas letras.
    let caben = ((ancho + 0.01) / LETRA_GAP).max(0.0) as usize;
    if texto.chars().count() <= caben {
        return texto.to_owned();
    }
    match caben {
        0 => String::new(),
        n => texto.chars().take(n - 1).chain(['…']).collect(),
    }
}

/// Las tres primeras letras del apellido.
fn codigo(nombre: &str) -> String {
    nombre
        .rsplit_once(". ")
        .map_or(nombre, |(_, apellido)| apellido)
        .chars()
        .take(3)
        .collect::<String>()
        .to_uppercase()
}

fn clase_corta(clase: &str) -> &str {
    match clase {
        "HYP" => "HY",
        "LMG" => "GT3",
        "" => PLACEHOLDER,
        otra => otra,
    }
}

fn acento(a: Accent) -> &'static str {
    match a {
        Accent::Red => "rojo",
        Accent::Blue => "azul",
        // Así lo llama el dominio; se pinta verde.
        Accent::Amber => "verde",
        Accent::Neutral => "gris",
    }
}

/// Entre cada coche y el siguiente de su clase, si van a menos de un segundo.
fn intervalos(filas: &[Row]) -> Vec<Option<String>> {
    let segundos = |gap: &str| match gap {
        "LÍDER" | "LEADER" => Some(0.0),
        gap => gap.parse::<f32>().ok(),
    };
    filas
        .windows(2)
        .map(|par| match par {
            [a, b] if a.class == b.class => {
                let (a, b) = segundos(&a.gap).zip(segundos(&b.gap))?;
                let intervalo = b - a;
                (intervalo > 0.0 && intervalo < 1.0).then(|| format!("{intervalo:.1}"))
            }
            _ => None,
        })
        .collect()
}

/// Lo que no depende de los sitios.
fn modelo(c: &Contenido, pausa: bool, a: &Ajustes) -> Value {
    let vm = &c.vm;
    // Entrenamientos y clasificación van por reloj: no hay vuelta que contar.
    let sesion = vm.session.to_lowercase();
    let por_tiempo = ["clasi", "qual", "pr"]
        .iter()
        .any(|p| sesion.starts_with(p));
    let vuelta = if por_tiempo {
        vm.remaining.clone()
    } else {
        format!(
            "{} {}{} · {}",
            a.dice("V", "L"),
            vm.lap,
            vm.total_laps.map_or_else(String::new, |n| format!("/{n}")),
            vm.remaining
        )
    };
    json!({
        "en_garaje": false,
        "pausa": pausa,
        "pausa_texto": if pausa { a.dice("EN PAUSA", "PAUSED") } else { "" },
        "sesion": vm.session,
        "vuelta": vuelta,
        "temperatura": if a.tiempo && vm.status == Status::Ready { vm.weather.as_str() } else { "" },
        "estado": status_text(vm.status, a.prefs.language),
        "fijos": [],
        "tarjetas": [],
    })
}

/// Sin datos o sin acceso: el texto donde irían los coches.
pub fn modelo_de_texto(texto: &str, a: &Ajustes) -> Value {
    let mut m = modelo(&calcular(&Snapshot::default(), a), false, a);
    if !texto.is_empty() {
        m["estado"] = json!(texto);
    }
    m
}
