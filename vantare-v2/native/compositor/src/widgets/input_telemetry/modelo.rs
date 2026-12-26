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
use vantare_domain::format::Preferences;
use vantare_domain::input_telemetry::{Sample, SettingsPresentation, Trace, ViewModel};
use vantare_domain::widget_settings::input_telemetry::Settings;
use vantare_domain::{CarId, Snapshot, SourceState};

use super::Momento;
use crate::comun::obra::ajustado;
use crate::comun::pausa::{Foto, Pausa, en_pausa};

/// Nombres de los campos del modelo, en el orden del dominio.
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

    pub fn segundos(&self) -> u8 {
        self.ajustes.history_seconds
    }
}

/// Altura de un porcentaje en la traza, en puntos.
pub fn altura(porcentaje: f32) -> f32 {
    73.0 - 62.0 * porcentaje / 100.0
}

/// Fuente y núcleo, sesión y coche: con otros, nada de lo anterior vale.
type Identidad = (u64, u64, Option<CarId>);
type Pedales = [Option<f64>; 3];

#[derive(Default)]
pub struct Memoria {
    identidad: Option<Identidad>,
    traza: Trace,
    /// El `t` cero de la traza: el de su primera muestra.
    cero: Duration,
    pausa: Pausa<Ajustes, ViewModel>,
}

impl Memoria {
    pub fn pintar(&mut self, foto: &dyn Foto, a: &Ajustes, momento: Momento) -> Value {
        let identidad = (
            foto.epoch,
            foto.state.session.id.0,
            foto.state.player.map(|p| p.car),
        );
        let otra = self.identidad.replace(identidad) != Some(identidad);
        let parada = foto.state.source_state == SourceState::Paused;
        if !parada {
            self.seguir_traza(foto, a);
        } else if otra {
            // Abierto ya en pausa (u otra carrera): lo que trae la foto, una vez.
            let mut viva = foto.ver().clone();
            viva.state.source_state = SourceState::Live;
            self.seguir_traza(&viva, a);
        }
        let calcular = |f: &Snapshot, a: &Ajustes| a.ajustes.project(f, a.prefs);
        let (vm, pausa) = self.pausa.pintar(foto, a, momento.ahora, calcular);
        let mut m = modelo(&vm, momento.zoom);
        self.poner_traza(&mut m, &vm, a, momento.zoom);
        let mut m = Value::Object(m);
        if pausa {
            en_pausa(&mut m, a.prefs);
        }
        m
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

fn modelo(vm: &ViewModel, zoom: f32) -> Map<String, Value> {
    let mut m = Map::new();
    for (pedal, valor) in PEDALES.iter().zip(vm.pedals) {
        let alto = valor.map_or(0.0, |v| {
            ajustado(74.0, zoom) - ajustado(74.0 - 64.0 * v as f32 / 100.0, zoom)
        });
        m.insert(format!("{pedal}_largo"), json!(alto));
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
    let mut m = modelo(&vm, 1.0);
    if !texto.is_empty() {
        m.insert("aviso".into(), json!(texto));
    }
    Value::Object(m)
}
