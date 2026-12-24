//! Lo que se enseña de cada foto, ya medido en píxeles de la ventana.
// Geometría: píxeles pequeños entre enteros y coma flotante.
#![allow(
    clippy::cast_possible_truncation,
    clippy::cast_precision_loss,
    clippy::cast_sign_loss
)]
use serde_json::{Map, Value, json};
use vantare_domain::format::{Language, Preferences};
use vantare_domain::pedals::{ViewModel, project};
use vantare_domain::widget_settings::look::{Accent, Look, Tone};
use vantare_domain::widget_settings::pedals::Settings;
use vantare_domain::{CarId, Session, Snapshot, SourceState, State};

use crate::comun::pausa::{Pausa, Pintado};

/// `pedals::SIZE.1`, sin el aviso de pausa.
pub const ALTO: f32 = 160.0;
/// Nombres de los campos del modelo, de izquierda a derecha.
pub const PEDALES: [&str; 3] = ["embrague", "freno", "gas"];
/// La receta no admite un alto que venga del modelo: el relleno mide la suma de
/// estos bits (1, 2, 4… píxeles) que el modelo enciende. Caben 1023 píxeles.
pub const BITS: usize = 10;
/// Letra del texto que sustituye a las barras (`sin_datos`).
pub const MENSAJE: f32 = 11.0;

/// Los ajustes del usuario, normalizados. El acento no cambia nada, como hoy:
/// solo teñiría el borde del panel y ningún tono lo pide.
#[derive(Clone, Debug, PartialEq)]
pub struct Ajustes {
    pub aspecto: Look,
    pub tono: Tone,
    pub acento: Accent,
    pub separacion: f32,
    pub transparente: bool,
    pub pico: bool,
    pub prefs: Preferences,
}

impl Ajustes {
    pub fn de(ajustes: &Settings, prefs: Preferences) -> Self {
        let s = ajustes.normalized();
        Self {
            aspecto: s.design_system,
            tono: s.style,
            acento: s.accent,
            separacion: s.gap,
            transparente: s.transparent_background,
            pico: s.show_brake_peak && s.supports_brake_peak(),
            prefs,
        }
    }

    /// `width_for_gap` de cada aspecto.
    pub fn ancho(&self) -> f32 {
        let columna = match self.aspecto {
            Look::Vantare => 24.0,
            Look::Eficiencia => 28.0,
        };
        20.0 + 3.0 * columna + 2.0 * self.separacion
    }

    pub fn es(&self) -> bool {
        self.prefs.language == Language::Es
    }
}

/// La franja sobre las barras.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Aviso {
    Ninguno,
    /// Solo en Vantare.
    Limitador,
    Desconectado,
    Antiguos,
    SinDatos,
}

impl Aviso {
    /// Los que ocupan sitio.
    pub const TODOS: [Self; 4] = [
        Self::Limitador,
        Self::Desconectado,
        Self::Antiguos,
        Self::SinDatos,
    ];

    fn de(vm: &ViewModel, limitador: bool, aspecto: Look) -> Self {
        if limitador && aspecto == Look::Vantare {
            return Self::Limitador;
        }
        match vm.status_text {
            None => Self::Ninguno,
            Some("DESCONECTADO" | "DISCONNECTED") => Self::Desconectado,
            Some("DATOS ANTIGUOS" | "DATA OUT OF DATE") => Self::Antiguos,
            Some(_) => Self::SinDatos,
        }
    }

    pub fn nombre(self) -> &'static str {
        match self {
            Self::Ninguno => "ninguno",
            Self::Limitador => "limitador",
            Self::Desconectado => "desconectado",
            Self::Antiguos => "antiguos",
            Self::SinDatos => "sin_datos",
        }
    }

    /// Sus dos líneas; en Vantare va entero en la primera.
    pub fn lineas(self, aspecto: Look, es: bool) -> [&'static str; 2] {
        match (self, aspecto, es) {
            (Self::Ninguno, ..) => ["", ""],
            (Self::Limitador, _, true) => ["LIMITADOR", ""],
            (Self::Limitador, _, false) => ["LIMITER", ""],
            (Self::Desconectado, _, true) => ["DESCONECTADO", ""],
            (Self::Desconectado, _, false) => ["DISCONNECTED", ""],
            (Self::Antiguos, Look::Vantare, true) => ["DATOS ANTIGUOS", ""],
            (Self::Antiguos, Look::Vantare, false) => ["DATA OUT OF DATE", ""],
            (Self::Antiguos, Look::Eficiencia, true) => ["DATOS", "ANTIGUOS"],
            (Self::Antiguos, Look::Eficiencia, false) => ["DATA OUT OF", "DATE"],
            (Self::SinDatos, _, true) => ["SIN DATOS", ""],
            (Self::SinDatos, _, false) => ["NO DATA", ""],
        }
    }

    /// Lo que baja las barras (`paint_status_band` y `status_height`).
    pub fn alto(self, aspecto: Look) -> f32 {
        match (self, aspecto) {
            (Self::Ninguno, _) => 0.0,
            (Self::Limitador, _) => 20.0,
            (_, Look::Vantare) => 22.0,
            (Self::Antiguos, Look::Eficiencia) => 56.0,
            (_, Look::Eficiencia) => 38.0,
        }
    }
}

/// Bordes a píxel entero, mitades hacia arriba: `efficiency::rect`.
pub fn ajustado(v: f32, zoom: f32) -> f32 {
    (v * zoom + 0.5).floor()
}

/// Arriba y abajo del hueco del relleno, en puntos. Lo de abajo no se mueve.
pub fn hueco(aspecto: Look, aviso: Aviso) -> (f32, f32) {
    let baja = aviso.alto(aspecto);
    match aspecto {
        Look::Vantare => (31.0 + baja, 149.0),
        // Por dentro del borde de la pista.
        Look::Eficiencia => (24.0 + baja, 134.0),
    }
}

/// Alto del relleno en píxeles, con el porcentaje redondeado como su texto.
pub fn relleno(valor: Option<f64>, (arriba, abajo): (f32, f32), zoom: f32) -> u32 {
    let parte = valor.map_or(0.0, |v| (v.clamp(0.0, 1.0) * 100.0).round() as f32 / 100.0);
    let alto = parte * (abajo - arriba);
    (ajustado(abajo, zoom) - ajustado(abajo - alto, zoom)) as u32
}

/// Máximo de la última frenada; empieza de nuevo al volver a pisar.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Pico {
    pub valor: Option<f64>,
    anterior: Option<f64>,
}

impl Pico {
    pub fn tomar(&mut self, freno: Option<f64>) {
        match freno {
            None => self.valor = None,
            Some(v) if v > 0.0 => {
                let sigue = self.anterior.is_some_and(|a| a > 0.0);
                self.valor = Some(self.valor.filter(|_| sigue).unwrap_or(v).max(v));
            }
            Some(_) => {}
        }
        self.anterior = freno;
    }
}

/// Lo que se congela con la pausa.
#[derive(Clone, Debug, PartialEq)]
struct Contenido {
    vm: ViewModel,
    limitador: bool,
}

/// Fuente y núcleo, sesión y coche: con otros, el pico no vale.
type Identidad = (u64, u64, Option<CarId>);

#[derive(Default)]
pub struct Memoria {
    pico: Pico,
    identidad: Option<Identidad>,
    pausa: Pausa<Ajustes, Contenido>,
}

/// Solo lo que mira este widget: la pausa la copia 60 veces por segundo y con
/// 100 coches no sale gratis.
fn recortada(foto: &Snapshot) -> Snapshot {
    Snapshot {
        epoch: foto.epoch,
        state: State {
            source_state: foto.state.source_state,
            capabilities: foto.state.capabilities,
            session: Session {
                id: foto.state.session.id,
                ..Session::default()
            },
            player: foto.state.player,
            ..State::default()
        },
        ..Snapshot::default()
    }
}

fn calcular(foto: &Snapshot, a: &Ajustes) -> Contenido {
    Contenido {
        vm: project(foto, a.prefs),
        limitador: foto.state.source_state == SourceState::Live
            && foto
                .state
                .player
                .is_some_and(|p| p.pit_limiter_active.current() == Some(&true)),
    }
}

impl Memoria {
    pub fn pintar(&mut self, foto: &Snapshot, a: &Ajustes, ahora: f64, zoom: f32) -> Value {
        let foto = recortada(foto);
        self.seguir_pico(&foto, a);
        let pintado = self.pausa.pintar(&foto, a, ahora, calcular, |c| {
            [c.vm.throttle, c.vm.brake, c.vm.clutch]
                .iter()
                .any(Option::is_some)
        });
        match pintado {
            Pintado::EnMarcha(c) => modelo(&c, self.pico.valor, false, a, zoom),
            Pintado::EnPausa(c) => modelo(&c, self.pico.valor, true, a, zoom),
        }
    }

    /// En pausa se queda como estaba, salvo que sea otra carrera.
    fn seguir_pico(&mut self, foto: &Snapshot, a: &Ajustes) {
        let identidad = (
            foto.epoch,
            foto.state.session.id.0,
            foto.state.player.map(|p| p.car),
        );
        if self.identidad != Some(identidad) {
            self.identidad = Some(identidad);
            self.pico = Pico::default();
        } else if foto.state.source_state == SourceState::Paused {
            return;
        }
        self.pico.tomar(project(foto, a.prefs).brake);
    }
}

fn modelo(c: &Contenido, pico: Option<f64>, pausa: bool, a: &Ajustes, zoom: f32) -> Value {
    let aviso = Aviso::de(&c.vm, c.limitador, a.aspecto);
    let hueco = hueco(a.aspecto, aviso);
    let [aviso_1, aviso_2] = aviso.lineas(a.aspecto, a.es());
    let mut m = Map::new();
    let vm = &c.vm;
    let valores = [
        (vm.clutch, &vm.clutch_text),
        (vm.brake, &vm.brake_text),
        (vm.throttle, &vm.throttle_text),
    ];
    for (pedal, (valor, texto)) in PEDALES.iter().zip(valores) {
        let alto = relleno(valor, hueco, zoom).min((1 << BITS) - 1);
        m.insert(format!("{pedal}_texto"), json!(texto));
        for i in 0..BITS {
            m.insert(format!("{pedal}_{i}"), json!(alto >> i & 1 == 1));
        }
    }
    let pico = pico.filter(|_| a.pico);
    let y = pico.map_or(0.0, |p| {
        let (arriba, abajo) = hueco;
        let y = arriba + (abajo - arriba) * (1.0 - p.clamp(0.0, 1.0) as f32) - 1.0;
        ajustado(y, zoom) - pico_en_reposo(a.aspecto, zoom)
    });
    let pausa_texto = match (pausa, a.es()) {
        (false, _) => "",
        (true, true) => "EN PAUSA",
        (true, false) => "PAUSED",
    };
    m.extend([
        ("en_garaje".to_owned(), json!(false)),
        ("pausa".to_owned(), json!(pausa)),
        ("pausa_texto".to_owned(), json!(pausa_texto)),
        ("aviso".to_owned(), json!(aviso.nombre())),
        ("aviso_1".to_owned(), json!(aviso_1)),
        ("aviso_2".to_owned(), json!(aviso_2)),
        ("sin_mensaje".to_owned(), json!(true)),
        ("mensaje".to_owned(), json!([])),
        ("pico".to_owned(), json!(y)),
        (
            "pico_opacidad".to_owned(),
            json!(if pico.is_some() { 1.0 } else { 0.0 }),
        ),
    ]);
    Value::Object(m)
}

/// Dónde está la marca del pico, en píxeles, sin mover: freno a fondo y sin aviso.
pub fn pico_en_reposo(aspecto: Look, zoom: f32) -> f32 {
    ajustado(hueco(aspecto, Aviso::Ninguno).0 - 1.0, zoom)
}

/// Sin datos o sin acceso: el texto, partido en líneas, en vez de las barras.
pub fn modelo_de_texto(texto: &str, a: &Ajustes) -> Value {
    let vacio = Contenido {
        vm: project(&Snapshot::default(), a.prefs),
        limitador: false,
    };
    let mut m = modelo(&vacio, None, false, a, 1.0);
    let lineas: Vec<Value> = partir(texto, a.ancho() - 12.0)
        .into_iter()
        .enumerate()
        .map(|(i, linea)| json!({ "id": i.to_string(), "texto": linea }))
        .collect();
    m["sin_mensaje"] = json!(lineas.is_empty());
    m["mensaje"] = Value::Array(lineas);
    if !texto.is_empty() {
        m["aviso"] = json!(Aviso::Ninguno.nombre());
        (m["aviso_1"], m["aviso_2"]) = (json!(""), json!(""));
    }
    m
}

/// Por palabras, a ojo de lo que mide Inter: el widget no puede medir texto.
fn partir(texto: &str, ancho: f32) -> Vec<String> {
    let caben = ((ancho / (MENSAJE * 0.58)) as usize).max(1);
    let mut lineas: Vec<String> = Vec::new();
    for palabra in texto.split_whitespace() {
        match lineas.last_mut() {
            Some(l) if l.chars().count() + 1 + palabra.chars().count() <= caben => {
                l.push(' ');
                l.push_str(palabra);
            }
            _ => lineas.push(palabra.to_owned()),
        }
    }
    // Las que caben en el panel.
    lineas.truncate(10);
    lineas
}
