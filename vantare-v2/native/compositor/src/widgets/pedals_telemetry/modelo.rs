//! Lo que se enseña de cada foto, con las barras y el giro ya medidos
//! (`native/ui/src/pedals_telemetry/mod.rs`).
// Porcentajes y píxeles pequeños.
#![allow(
    clippy::cast_possible_truncation,
    clippy::cast_precision_loss,
    clippy::cast_sign_loss
)]
use serde_json::{Map, Value, json};
use vantare_domain::format::{Language, PLACEHOLDER, Preferences};
use vantare_domain::pedals_telemetry::{SettingsPresentation, Status, ViewModel};
use vantare_domain::widget_settings::pedals_telemetry::Settings;
use vantare_domain::{CarId, Snapshot, SourceState};

use super::Momento;
use crate::comun::pausa::{Foto, Pausa, Pintado};

/// Nombres de los campos del modelo, de arriba abajo.
pub const PEDALES: [&str; 3] = ["embrague", "freno", "gas"];
/// La receta no admite un ancho que venga del modelo: el relleno mide la suma de
/// estos bits (1, 2, 4… píxeles) que el modelo enciende. Caben 1023 píxeles.
pub const BITS: usize = 10;
/// Lo que tarda una barra en llegar a su nuevo valor.
const TRANSICION_S: f64 = 0.06;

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

    pub fn volante(&self) -> &str {
        &self.ajustes.steering_wheel
    }

    pub fn es(&self) -> bool {
        self.prefs.language == Language::Es
    }
}

/// Bordes a píxel entero, mitades hacia arriba: `efficiency::rect`.
pub fn ajustado(v: f32, zoom: f32) -> f32 {
    (v * zoom + 0.5).floor()
}

type Pedales = [Option<f64>; 3];

/// Las barras van al nuevo valor en línea recta, como hoy; de una ausencia a un
/// dato, o al revés, saltan.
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
        std::array::from_fn(|i| match (self.desde[i], self.hasta[i]) {
            (Some(desde), Some(hasta)) => Some(desde + (hasta - desde) * parte),
            (_, hasta) => hasta,
        })
    }

    fn quieta(en: Pedales) -> Self {
        Self {
            desde: en,
            hasta: en,
            empieza: None,
        }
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

/// Fuente y núcleo, sesión y coche: de otros no se sale en movimiento.
type Identidad = (u64, u64, Option<CarId>);

#[derive(Default)]
pub struct Memoria {
    identidad: Option<Identidad>,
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
        let calcular = |f: &Snapshot, a: &Ajustes| a.ajustes.project(f, a.prefs);
        let pintado = self.pausa.pintar(foto, a, momento.ahora, calcular, |vm| {
            vm.pedals.iter().any(Option::is_some)
                || vm.steering.is_some()
                || vm.gear != PLACEHOLDER
                || vm.speed != PLACEHOLDER
        });
        let (vm, pausa) = match pintado {
            Pintado::EnMarcha(vm) => (vm, false),
            Pintado::EnPausa(vm) => (vm, true),
        };
        if otra || pausa || momento.reducido || foto.state.source_state == SourceState::Lost {
            self.barras = Barras::quieta(vm.pedals);
        } else {
            self.barras.ir(vm.pedals, momento.ahora);
        }
        let mut m = modelo(&vm, self.barras.a(momento.ahora), momento.zoom);
        if pausa {
            m.insert("pausa".into(), json!(true));
            let dice = if a.es() { "EN PAUSA" } else { "PAUSED" };
            m.insert("pausa_texto".into(), json!(dice));
        }
        Value::Object(m)
    }
}

/// Medio grado por paso, como hoy: menos no se distingue.
fn giro(direccion: Option<f64>) -> f64 {
    (direccion.unwrap_or(0.0) * 900.0).round() / 2.0
}

fn modelo(vm: &ViewModel, barras: Pedales, zoom: f32) -> Map<String, Value> {
    let mut m = Map::new();
    for (pedal, valor) in PEDALES.iter().zip(barras) {
        let ancho = valor.map_or(0.0, |v| {
            ajustado(90.0 + 188.0 * v as f32, zoom) - ajustado(90.0, zoom)
        });
        let ancho = (ancho as u32).min((1 << BITS) - 1);
        for i in 0..BITS {
            m.insert(format!("{pedal}_{i}"), json!(ancho >> i & 1 == 1));
        }
        let texto = valor.map_or_else(|| PLACEHOLDER.into(), |v| format!("{:.0}", v * 100.0));
        m.insert(format!("{pedal}_texto"), json!(texto));
    }
    let angulo = vm
        .steering
        .map_or_else(|| PLACEHOLDER.into(), |v| format!("{:+.0}°", v * 450.0));
    m.extend(
        [
            ("en_garaje", json!(false)),
            ("pausa", json!(false)),
            ("pausa_texto", json!("")),
            ("aviso", json!(vm.status_text)),
            ("antiguos", json!(vm.status == Status::Stale)),
            ("marcha", json!(vm.gear)),
            (
                "velocidad",
                json!(format!("{} {}", vm.speed, vm.speed_unit)),
            ),
            ("giro", json!(giro(vm.steering))),
            ("angulo", json!(angulo)),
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
