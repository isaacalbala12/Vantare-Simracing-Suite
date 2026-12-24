//! Lo que se enseña de cada foto, con las barras y el giro ya medidos
//! (`native/ui/src/pedals_telemetry/mod.rs`).
// Porcentajes y píxeles pequeños.
#![allow(
    clippy::cast_possible_truncation,
    clippy::cast_precision_loss,
    clippy::cast_sign_loss
)]
use serde_json::{Map, Value, json};
use vantare_domain::Snapshot;
use vantare_domain::format::{PLACEHOLDER, Preferences};
use vantare_domain::pedals_telemetry::{SettingsPresentation, Status, ViewModel};
use vantare_domain::widget_settings::pedals_telemetry::Settings;

use super::Momento;
use crate::comun::obra::ajustado;
use crate::comun::pausa::{Foto, Pausa, en_pausa};

/// Nombres de los campos del modelo, de arriba abajo.
pub const PEDALES: [&str; 3] = ["embrague", "freno", "gas"];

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
}

#[derive(Default)]
pub struct Memoria {
    pausa: Pausa<Ajustes, ViewModel>,
}

impl Memoria {
    pub fn pintar(&mut self, foto: &dyn Foto, a: &Ajustes, momento: Momento) -> Value {
        let calcular = |f: &Snapshot, a: &Ajustes| a.ajustes.project(f, a.prefs);
        let (vm, pausa) = self.pausa.pintar(foto, a, momento.ahora, calcular);
        let mut m = Value::Object(modelo(&vm, momento.zoom));
        if pausa {
            en_pausa(&mut m, a.prefs);
        }
        m
    }
}

/// Medio grado por paso, como hoy: menos no se distingue.
fn giro(direccion: Option<f64>) -> f64 {
    (direccion.unwrap_or(0.0) * 900.0).round() / 2.0
}

fn modelo(vm: &ViewModel, zoom: f32) -> Map<String, Value> {
    let mut m = Map::new();
    for (pedal, valor) in PEDALES.iter().zip(vm.pedals) {
        let ancho = valor.map_or(0.0, |v| {
            ajustado(90.0 + 188.0 * v as f32, zoom) - ajustado(90.0, zoom)
        });
        m.insert(format!("{pedal}_largo"), json!(ancho));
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
    let mut m = modelo(&vm, 1.0);
    if !texto.is_empty() {
        m.insert("aviso".into(), json!(texto));
    }
    Value::Object(m)
}
