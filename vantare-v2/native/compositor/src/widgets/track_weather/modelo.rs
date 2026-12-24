//! Los textos de cada foto (`native/ui/src/track_weather/mod.rs`).
use serde_json::{Value, json};
use vantare_domain::Snapshot;
use vantare_domain::format::{Language, PLACEHOLDER, Preferences};
use vantare_domain::track_weather::{self, Status, ViewModel};
use vantare_domain::widget_settings::track_weather::Settings;

use super::Momento;
use super::diseno::{ALTO_BARRA, ancho_barra};
use crate::comun::pausa::{Foto, Pausa, Pintado};

/// Los ajustes del usuario. `showAmbient`, `showTrack`, `showRain` y `showWind`
/// se guardan, pero no hacen nada, como en el programa actual
/// (`Settings::UNSUPPORTED`).
#[derive(Clone, Debug, PartialEq)]
pub struct Ajustes {
    pub vertical: bool,
    pub prefs: Preferences,
}

impl Ajustes {
    pub fn de(ajustes: &Settings, prefs: Preferences) -> Self {
        Self {
            vertical: ajustes.normalized().vertical,
            prefs,
        }
    }

    pub fn es(&self) -> bool {
        self.prefs.language == Language::Es
    }

    fn dice(&self, es: &'static str, en: &'static str) -> &'static str {
        if self.es() { es } else { en }
    }
}

/// Lo que se congela con la pausa.
#[derive(Clone, Debug, PartialEq)]
struct Contenido {
    vm: ViewModel,
    sesion: String,
    /// Hacia dónde apunta la flecha, en radianes.
    rumbo: Option<f32>,
}

fn calcular(foto: &Snapshot, a: &Ajustes) -> Contenido {
    let vm = track_weather::project(foto, a.prefs);
    // Con el tiempo viejo no se sabe de dónde sopla.
    let rumbo = (vm.status == Status::Ready)
        .then(|| track_weather::wind_heading(foto))
        .flatten();
    Contenido {
        sesion: track_weather::session_label(foto, a.prefs),
        rumbo,
        vm,
    }
}

#[derive(Default)]
pub struct Memoria {
    pausa: Pausa<Ajustes, Contenido>,
}

impl Memoria {
    pub fn pintar(&mut self, foto: &dyn Foto, a: &Ajustes, momento: Momento) -> Value {
        let pintado = self.pausa.pintar(foto, a, momento.ahora, calcular, |c| {
            c.vm.status == Status::Ready
        });
        match pintado {
            Pintado::EnMarcha(c) => modelo(&c, false, a, momento.zoom),
            Pintado::EnPausa(c) => modelo(&c, true, a, momento.zoom),
        }
    }
}

/// La flecha girada, en una caja de 20 × 20, a décimas de punto: una variación
/// que no se distingue no la repinta.
fn flecha(rumbo: f32) -> Vec<f32> {
    let (sen, cos) = rumbo.sin_cos();
    [
        (0.0, -7.0),
        (4.0, 3.0),
        (1.0, 2.0),
        (1.0, 7.0),
        (-1.0, 7.0),
        (-1.0, 2.0),
        (-4.0, 3.0_f32),
    ]
    .into_iter()
    .flat_map(|(x, y)| [10.0 + x * cos - y * sen, 10.0 + x * sen + y * cos])
    .map(|v| (v * 10.0).round() / 10.0)
    .collect()
}

/// El relleno de la barra del agua, de esquinas redondas; seca no pinta nada.
fn relleno(parte: f32, a: &Ajustes, zoom: f32) -> Vec<f32> {
    const PASOS: u8 = 6;
    let largo = (ancho_barra(a.vertical) * parte.clamp(0.0, 1.0) * zoom).round() / zoom;
    if largo <= 0.0 {
        return Vec::new();
    }
    let r = (ALTO_BARRA / 2.0).min(largo / 2.0);
    [
        (largo - r, r, -90.0_f32),
        (largo - r, ALTO_BARRA - r, 0.0),
        (r, ALTO_BARRA - r, 90.0),
        (r, r, 180.0),
    ]
    .iter()
    .flat_map(|&(cx, cy, desde)| {
        (0..=PASOS).flat_map(move |paso| {
            let grados = desde + 90.0 * f32::from(paso) / f32::from(PASOS);
            let (sen, cos) = grados.to_radians().sin_cos();
            [cx + r * cos, cy + r * sen]
        })
    })
    .collect()
}

/// Una cifra de la proyección, o «—».
fn cifra(vm: &ViewModel, cual: usize) -> &str {
    vm.metrics
        .get(cual)
        .map_or(PLACEHOLDER, |m| m.value.as_str())
}

fn modelo(c: &Contenido, pausa: bool, a: &Ajustes, zoom: f32) -> Value {
    let vm = &c.vm;
    let agua = vm.wet_percent;
    let mojada = agua.is_some_and(|v| v > 0);
    let estado = if vm.status != Status::Ready {
        vm.status_text
    } else if mojada {
        a.dice("PISTA MOJADA", "WET TRACK")
    } else if agua.is_some() {
        a.dice("SECO", "DRY")
    } else {
        // Hoy dice «SECO» también sin saberlo.
        a.dice("PISTA SIN DATOS", "NO TRACK DATA")
    };
    let pista = cifra(vm, 0)
        .split_whitespace()
        .next()
        .filter(|v| *v != PLACEHOLDER)
        .map_or_else(|| "--°".into(), |v| format!("{v}°"));
    let viento = cifra(vm, 2);
    // En la tarjeta la dirección la da la flecha; en la columna, el texto.
    let con_flecha = !a.vertical && c.rumbo.is_some();
    let viento = if con_flecha {
        viento.rsplit_once(' ').map_or(viento, |(cuanto, _)| cuanto)
    } else {
        viento
    };
    let esperando = !a.vertical && matches!(vm.status, Status::Missing | Status::Disconnected);
    let espera = if esperando {
        a.dice("Esperando a LMU", "Waiting for LMU")
    } else {
        ""
    };
    json!({
        "en_garaje": false,
        "pausa": pausa,
        "pausa_texto": if pausa { a.dice("EN PAUSA", "PAUSED") } else { "" },
        "esperando": esperando,
        "espera_1": espera,
        "espera_2": "",
        "espera_3": "",
        "espera_4": "",
        "mojada": mojada,
        "estado": estado,
        "sesion": c.sesion,
        "pista": pista,
        "aire": cifra(vm, 1).replace(" °C", "°").replace(" °F", "°"),
        "viento": viento,
        "con_flecha": con_flecha,
        "flecha": c.rumbo.filter(|_| con_flecha).map(flecha).unwrap_or_default(),
        "agua": if agua == Some(0) && !a.vertical {
            a.dice("Seca", "Dry")
        } else {
            cifra(vm, 4)
        },
        "agua_puntos": agua.map(|v| relleno(f32::from(v) / 100.0, a, zoom)).unwrap_or_default(),
        "lluvia": cifra(vm, 3),
    })
}

/// El aviso en hasta cuatro líneas: la columna es estrecha.
fn en_lineas(texto: &str, letras: usize) -> [String; 4] {
    let mut lineas: [String; 4] = Default::default();
    let mut cual = 0;
    for palabra in texto.split_whitespace() {
        let largo = lineas[cual].chars().count();
        if largo > 0 && largo + 1 + palabra.chars().count() > letras && cual < 3 {
            cual += 1;
        }
        if !lineas[cual].is_empty() {
            lineas[cual].push(' ');
        }
        lineas[cual].push_str(palabra);
    }
    lineas
}

/// Sin datos o sin acceso: solo el texto, donde se espera al simulador.
pub fn modelo_de_texto(texto: &str, a: &Ajustes) -> Value {
    let mut m = modelo(&calcular(&Snapshot::default(), a), false, a, 1.0);
    if !texto.is_empty() {
        m["esperando"] = json!(true);
        let lineas = en_lineas(texto, if a.vertical { 17 } else { 36 });
        for (i, linea) in lineas.iter().enumerate() {
            m[format!("espera_{}", i + 1)] = json!(linea);
        }
    }
    m
}
