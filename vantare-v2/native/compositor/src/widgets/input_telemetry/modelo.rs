//! Lo que se enseña de cada foto: la traza en `[t, embrague, freno, gas, …]`, las
//! barras en píxeles y los textos (`native/ui/src/input_telemetry/mod.rs`).
// Porcentajes y píxeles pequeños.
#![allow(
    clippy::cast_possible_truncation,
    clippy::cast_precision_loss,
    clippy::cast_sign_loss
)]
use std::time::Duration;

use serde_json::{Map, Value, json};
use vantare_domain::format::{Language, Preferences};
use vantare_domain::input_telemetry::{Sample, SettingsPresentation, Trace, ViewModel};
use vantare_domain::widget_settings::input_telemetry::Settings;
use vantare_domain::{CarId, Snapshot, SourceState};

use super::Momento;
use crate::comun::pausa::{Foto, Pausa, Pintado};

/// Nombres de los campos del modelo, en el orden del dominio.
pub const PEDALES: [&str; 3] = ["embrague", "freno", "gas"];
/// La receta no admite un alto que venga del modelo: el relleno mide la suma de
/// estos bits (1, 2, 4… píxeles) que el modelo enciende. Caben 1023 píxeles.
pub const BITS: usize = 10;
/// Lo que tarda una barra en llegar a su nuevo valor.
const TRANSICION_S: f64 = 0.08;

#[derive(Clone, Debug, PartialEq)]
pub struct Ajustes {
    pub ajustes: Settings,
    pub prefs: Preferences,
}

impl Ajustes {
    pub fn de(ajustes: &Settings, prefs: Preferences) -> Self {
        Self {
            ajustes: ajustes.normalized(),
            prefs,
        }
    }

    pub fn segundos(&self) -> u8 {
        self.ajustes.history_seconds
    }

    fn es(&self) -> bool {
        self.prefs.language == Language::Es
    }
}

/// Bordes a píxel entero, mitades hacia arriba: `efficiency::rect`.
pub fn ajustado(v: f32, zoom: f32) -> f32 {
    (v * zoom + 0.5).floor()
}

/// Altura de un porcentaje en la traza, en puntos.
pub fn altura(porcentaje: f32) -> f32 {
    73.0 - 62.0 * porcentaje / 100.0
}

/// Fuente y núcleo, sesión y coche: con otros, nada de lo anterior vale.
type Identidad = (u64, u64, Option<CarId>);
type Pedales = [Option<f64>; 3];

/// Las barras van al nuevo valor en línea recta, como hoy.
#[derive(Clone, Copy, Debug, Default)]
struct Barras {
    desde: Pedales,
    hasta: Pedales,
    empieza: Option<f64>,
}

impl Barras {
    fn a(&self, ahora: f64) -> Pedales {
        let parte = self
            .empieza
            .map_or(1.0, |t| ((ahora - t) / TRANSICION_S).clamp(0.0, 1.0));
        std::array::from_fn(|i| {
            self.hasta[i].map(|fin| {
                // Solo es de dónde sale una barra que ya tiene dato.
                let origen = self.desde[i].unwrap_or(0.0);
                origen + (fin - origen) * parte
            })
        })
    }

    fn ir(&mut self, nuevos: Pedales, ahora: f64) {
        if nuevos != self.hasta {
            *self = Self {
                desde: self.a(ahora),
                hasta: nuevos,
                empieza: Some(ahora),
            };
        } else if self.empieza.is_some_and(|t| ahora - t >= TRANSICION_S) {
            self.empieza = None;
        }
    }
}

#[derive(Default)]
pub struct Memoria {
    identidad: Option<Identidad>,
    traza: Trace,
    /// El `t` cero de la traza: el de su primera muestra.
    cero: Duration,
    barras: Barras,
    pausa: Pausa<Ajustes, ViewModel>,
}

impl Memoria {
    pub fn en_movimiento(&self) -> bool {
        self.barras.empieza.is_some()
    }

    pub fn pintar(&mut self, foto: &dyn Foto, a: &Ajustes, momento: Momento) -> Value {
        let identidad = (
            foto.epoch,
            foto.state.session.id.0,
            foto.state.player.map(|p| p.car),
        );
        let otra = self.identidad.replace(identidad) != Some(identidad);
        let en_pausa = foto.state.source_state == SourceState::Paused;
        if !en_pausa {
            self.seguir_traza(foto, a);
        } else if otra {
            // Abierto ya en pausa (u otra carrera): lo que trae la foto, una vez.
            let mut viva = foto.ver().clone();
            viva.state.source_state = SourceState::Live;
            self.seguir_traza(&viva, a);
        }
        let calcular = |f: &Snapshot, a: &Ajustes| a.ajustes.project(f, a.prefs);
        let pintado = self.pausa.pintar(foto, a, momento.ahora, calcular, |vm| {
            vm.pedals.iter().any(Option::is_some)
                || [&vm.gear, &vm.speed, &vm.rpm]
                    .iter()
                    .any(|t| *t != vantare_domain::format::PLACEHOLDER)
        });
        let (vm, pausa) = match pintado {
            Pintado::EnMarcha(vm) => (vm, false),
            Pintado::EnPausa(vm) => (vm, true),
        };
        if otra || pausa || momento.reducido {
            self.barras = Barras {
                desde: vm.pedals,
                hasta: vm.pedals,
                empieza: None,
            };
        } else {
            self.barras.ir(vm.pedals, momento.ahora);
        }
        let mut m = modelo(&vm, self.barras.a(momento.ahora), momento.zoom);
        self.poner_traza(&mut m, &vm, a, momento.zoom);
        if pausa {
            m.insert("pausa".into(), json!(true));
            let dice = if a.es() { "EN PAUSA" } else { "PAUSED" };
            m.insert("pausa_texto".into(), json!(dice));
        }
        Value::Object(m)
    }

    fn seguir_traza(&mut self, foto: &Snapshot, a: &Ajustes) {
        let ventana = Duration::from_secs(u64::from(a.segundos()));
        self.traza.push_with_window(foto, ventana);
        if let (1, Some(primera)) = (self.traza.samples().len(), self.traza.samples().front()) {
            self.cero = primera.at;
        }
    }

    fn poner_traza(&self, m: &mut Map<String, Value>, vm: &ViewModel, a: &Ajustes, zoom: f32) {
        let muestras = self.traza.samples();
        let Some(ultima) = muestras.back() else {
            return;
        };
        let segundos = |t: Duration| t.saturating_sub(self.cero).as_secs_f64();
        // Al acortar la ventana en marcha sobran muestras hasta la siguiente foto.
        let desde = segundos(ultima.at) - f64::from(a.segundos());
        let visibles = muestras
            .iter()
            .map(|s| (segundos(s.at), s))
            .filter(|(t, _)| *t >= desde);
        m.insert("historia".into(), historia(visibles, vm.show_clutch));
        m.insert("ahora".into(), json!(segundos(ultima.at)));
        if let Some(gas) = ultima.throttle {
            let y = ajustado(altura(gas as f32) - 3.0, zoom);
            m.insert("punto_y".into(), json!(y));
            m.insert("punto_opacidad".into(), json!(1.0));
        }
    }
}

/// Las muestras seguidas. Un corte repite su instante sin dato: la línea acaba
/// antes y empieza después, sin unir los dos extremos.
fn historia<'a>(muestras: impl Iterator<Item = (f64, &'a Sample)>, con_embrague: bool) -> Value {
    let mut fila = Vec::with_capacity(4 * muestras.size_hint().0);
    let mut poner = |t: f64, valores: Pedales| {
        fila.push(json!(t));
        fila.extend(valores.map(|v| json!(v)));
    };
    for (t, s) in muestras {
        let valores = [s.clutch.filter(|_| con_embrague), s.brake, s.throttle];
        // El dominio los cuenta al revés: gas, freno y embrague.
        let [gas, freno, embrague] = s.break_pedals.map(|corte| corte || s.break_before);
        let cortes = [embrague, freno, gas];
        if cortes.contains(&true) {
            poner(
                t,
                std::array::from_fn(|i| valores[i].filter(|_| !cortes[i])),
            );
        }
        poner(t, valores);
    }
    Value::Array(fila)
}

fn modelo(vm: &ViewModel, barras: Pedales, zoom: f32) -> Map<String, Value> {
    let mut m = Map::new();
    for (pedal, valor) in PEDALES.iter().zip(barras) {
        let alto = valor.map_or(0.0, |v| {
            ajustado(74.0, zoom) - ajustado(74.0 - 64.0 * v as f32 / 100.0, zoom)
        });
        let alto = (alto as u32).min((1 << BITS) - 1);
        for i in 0..BITS {
            m.insert(format!("{pedal}_{i}"), json!(alto >> i & 1 == 1));
        }
    }
    m.extend(
        [
            ("en_garaje", json!(false)),
            ("pausa", json!(false)),
            ("pausa_texto", json!("")),
            ("historia", json!([])),
            ("ahora", json!(0.0)),
            ("punto_y", json!(0.0)),
            ("punto_opacidad", json!(0.0)),
            ("aviso", json!(vm.status_text.unwrap_or_default())),
            ("con_embrague", json!(vm.show_clutch)),
            ("revoluciones", json!(format!("{} rpm", vm.rpm))),
            ("marcha", json!(vm.gear)),
            ("velocidad", json!(vm.speed.replace("KPH", "km/h"))),
        ]
        .map(|(k, v)| (k.to_owned(), v)),
    );
    m
}

/// Sin datos o sin acceso: el texto, donde van los avisos.
pub fn modelo_de_texto(texto: &str, a: &Ajustes) -> Value {
    let vm = a.ajustes.project(&Snapshot::default(), a.prefs);
    let mut m = modelo(&vm, vm.pedals, 1.0);
    if !texto.is_empty() {
        m.insert("aviso".into(), json!(texto));
    }
    Value::Object(m)
}
