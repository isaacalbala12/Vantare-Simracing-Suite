//! Cuándo sale el aviso, cuánto dura y qué dice
//! (`native/ui/src/fastest_lap/mod.rs`).
use serde_json::{Value, json};
use vantare_domain::fastest_lap::{self, Kind, Records, Timing, Update, ViewModel};
use vantare_domain::format::{self, Language, PLACEHOLDER, Preferences};
use vantare_domain::widget_session::Session as Sesion;
use vantare_domain::widget_settings::fastest_lap::Settings;
use vantare_domain::{Car, Snapshot, SourceKind, SourceState};

use super::Momento;
use crate::comun::pausa::Foto;

/// Lo que tarda en apagarse (y en aparecer).
pub const TRANSICION_S: f64 = 0.22;
/// Más que esto sin que nos llamen es que no se nos veía: lo que cayó mientras
/// tanto no se anuncia al volver, solo se apunta.
const SIN_VERSE_S: f64 = 1.5;

#[derive(Clone, Debug, PartialEq)]
pub struct Ajustes {
    personal: bool,
    clase: bool,
    piloto: bool,
    dura: f64,
    prefs: Preferences,
}

impl Ajustes {
    pub fn de(ajustes: &Settings, prefs: Preferences) -> Self {
        let s = ajustes.normalized();
        Self {
            personal: s.show_personal,
            clase: s.show_class,
            piloto: s.show_driver,
            dura: f64::from(s.duration_seconds),
            prefs,
        }
    }

    fn dice(&self, es: &'static str, en: &'static str) -> &'static str {
        match self.prefs.language {
            Language::Es => es,
            Language::En => en,
        }
    }
}

/// Un sector de la vuelta: el mejor de la clase, uno normal o sin saberlo.
#[derive(Clone, Copy, Debug, PartialEq)]
enum Sector {
    Nada,
    Mejor,
    Bien,
}

/// Lo que se sabe de la vuelta que se anuncia.
#[derive(Clone, Debug, PartialEq)]
struct Vuelta {
    tipo: Kind,
    tiempo: Timing,
    coche: String,
    dorsal: String,
    sectores: [Sector; 3],
    sesion: Option<Sesion>,
    /// Lo que queda de clasificación.
    reloj: Option<f64>,
    clase: Option<String>,
    mejora: Option<f64>,
}

fn sector(foto: &Snapshot, coche: &Car, i: usize) -> Sector {
    let bueno = |v: &&f64| v.is_finite() && **v > 0.0;
    let suyo = coche.last_sectors_s.get(i).and_then(|s| s.current());
    // Los sectores son de la última vuelta: solo valen si es la que se anuncia.
    let (Some(suyo), true) = (
        suyo.filter(bueno),
        coche.last_lap_s.current() == coche.best_lap_s.current(),
    ) else {
        return Sector::Nada;
    };
    let mejor = foto
        .state
        .cars
        .iter()
        .filter(|c| c.class == coche.class)
        .filter_map(|c| c.best_sectors_s.get(i)?.current())
        .filter(bueno)
        .min_by(|a, b| a.total_cmp(b));
    match mejor {
        None => Sector::Nada,
        Some(mejor) if suyo <= mejor => Sector::Mejor,
        Some(_) => Sector::Bien,
    }
}

impl Vuelta {
    fn de(
        foto: &Snapshot,
        vm: &ViewModel,
        tipo: Kind,
        tiempo: Timing,
        mejora: Option<f64>,
    ) -> Self {
        let coche = foto.state.cars.iter().find(|c| c.id == tiempo.car);
        let sesion = Sesion::of(&foto.state.session.kind);
        Self {
            coche: coche.map_or_default(|c| c.vehicle.as_str().trim().to_owned()),
            dorsal: coche.map_or_default(|c| c.number.trim().to_owned()),
            sectores: std::array::from_fn(|i| coche.map_or(Sector::Nada, |c| sector(foto, c, i))),
            sesion,
            reloj: reloj(foto),
            clase: vm.active_class.clone(),
            tipo,
            tiempo,
            mejora,
        }
    }
}

fn reloj(foto: &Snapshot) -> Option<f64> {
    (Sesion::of(&foto.state.session.kind) == Some(Sesion::Qualifying))
        .then(|| foto.state.session.remaining_s.current().copied())
        .flatten()
}

/// Lo que se ha bajado de una foto a la siguiente; sin tiempo antes, no se sabe.
fn bajada(antes: Option<&Timing>, ahora: Option<&Timing>, sigue: Option<f64>) -> Option<f64> {
    let ms = |t: Option<&Timing>| t.and_then(|t| t.best_ms);
    match (ms(antes), ms(ahora)) {
        #[allow(clippy::cast_precision_loss)] // Tiempos de vuelta en milésimas.
        (Some(antes), Some(ahora)) if ahora < antes => Some((ahora as f64 - antes as f64) / 1000.0),
        (None, Some(_)) => None,
        _ => sigue,
    }
}

struct Aviso {
    desde: f64,
}

#[derive(Default)]
pub struct Memoria {
    records: Records,
    /// Lo proyectado de la última foto en marcha.
    vm: Option<ViewModel>,
    mejora_clase: Option<f64>,
    mejora_personal: Option<f64>,
    aviso: Option<Aviso>,
    /// Lo último que se enseñó: sigue puesto mientras se apaga.
    vuelta: Option<Vuelta>,
    llamado: Option<f64>,
}

impl Memoria {
    pub fn queda_algo(&self) -> bool {
        self.aviso.is_some()
    }

    fn mirar(&mut self, foto: &Snapshot, a: &Ajustes, ahora: f64, salto: bool) {
        let vm = fastest_lap::project(foto, a.prefs);
        let antes = self.vm.take().filter(|v| v.scope == vm.scope);
        if let Some(antes) = &antes {
            self.mejora_clase = bajada(
                antes.candidate.as_ref(),
                vm.candidate.as_ref(),
                self.mejora_clase,
            );
            self.mejora_personal = bajada(
                antes.personal.as_ref(),
                vm.personal.as_ref(),
                self.mejora_personal,
            );
        } else {
            (self.mejora_clase, self.mejora_personal) = (None, None);
        }
        if salto {
            self.records = Records::default();
        }
        match self.records.accept_visible(vm.clone(), a.clase, a.personal) {
            Update::Unchanged => {}
            // Tras no verse, la primera foto solo pone la referencia: lo que
            // siga en pantalla acaba su tiempo.
            Update::Clear if salto && antes.is_some() && vm.ready => {}
            Update::Clear => self.aviso = None,
            Update::Notice(tipo, tiempo) => {
                let mejora = match tipo {
                    Kind::Class => self.mejora_clase,
                    Kind::Personal => self.mejora_personal,
                };
                self.vuelta = Some(Vuelta::de(foto, &vm, tipo, tiempo, mejora));
                self.aviso = Some(Aviso { desde: ahora });
            }
        }
        if self.aviso.is_some()
            && let Some(v) = &mut self.vuelta
        {
            v.reloj = reloj(foto);
        }
        self.vm = Some(vm);
    }

    /// Una grabación no es una carrera: se enseña su mejor vuelta, quieta. Es lo
    /// que sale en Studio.
    fn muestra(&mut self, foto: &Snapshot, a: &Ajustes) -> bool {
        self.aviso = None;
        let Some(vm) = self.vm.as_ref().filter(|vm| vm.ready) else {
            return false;
        };
        let clase = vm.candidate.as_ref().filter(|_| a.clase);
        let personal = vm.personal.as_ref().filter(|_| a.personal);
        let Some(tiempo) = clase.or(personal).filter(|t| t.best_ms.is_some()) else {
            return false;
        };
        let (tipo, mejora) = if clase.is_some() {
            (Kind::Class, self.mejora_clase)
        } else {
            (Kind::Personal, self.mejora_personal)
        };
        self.vuelta = Some(Vuelta::de(foto, vm, tipo, tiempo.clone(), mejora));
        true
    }

    pub fn pintar(&mut self, foto: &dyn Foto, a: &Ajustes, momento: Momento) -> Value {
        let ahora = momento.ahora;
        let salto = self
            .llamado
            .replace(ahora)
            .is_some_and(|t| ahora - t > SIN_VERSE_S);
        let pausa = foto.state.source_state == SourceState::Paused;
        // En pausa no cae ninguna vuelta: el aviso que hubiera acaba su tiempo.
        if !pausa {
            self.mirar(foto, a, ahora, salto);
        } else if self.vm.is_none() {
            let mut viva = foto.ver().clone();
            viva.state.source_state = SourceState::Live;
            self.mirar(&viva, a, ahora, salto);
        }
        let a_la_vista = if foto.origin.source.kind == SourceKind::Live {
            // Sin movimiento no hay fundido: se ve hasta el final.
            let fundido = if momento.reducido { 0.0 } else { TRANSICION_S };
            self.aviso.take_if(|v| ahora - v.desde >= a.dura - fundido);
            self.aviso.is_some()
        } else {
            self.muestra(foto, a)
        };
        modelo(self.vuelta.as_ref(), a_la_vista, pausa, a)
    }
}

/// Coche y dorsal, los que haya.
fn piloto(v: &Vuelta) -> String {
    let nombre = v.tiempo.driver.trim();
    let mut texto = if nombre.is_empty() {
        PLACEHOLDER.to_owned()
    } else {
        nombre.to_owned()
    };
    if !v.coche.is_empty() || !v.dorsal.is_empty() {
        texto.push_str(" ·");
    }
    if !v.coche.is_empty() {
        texto.push(' ');
        texto.push_str(&v.coche);
    }
    if !v.dorsal.is_empty() {
        texto.push_str(" #");
        texto.push_str(&v.dorsal);
    }
    texto
}

fn modelo(vuelta: Option<&Vuelta>, a_la_vista: bool, pausa: bool, a: &Ajustes) -> Value {
    let sector = |i: usize| match vuelta.map(|v| v.sectores[i]) {
        None | Some(Sector::Nada) => "nada",
        Some(Sector::Mejor) => "mejor",
        Some(Sector::Bien) => "bien",
    };
    let personal = vuelta.is_some_and(|v| v.tipo == Kind::Personal);
    let titulo = match vuelta.and_then(|v| v.sesion) {
        _ if personal => a.dice("TU MEJOR VUELTA", "PERSONAL BEST"),
        Some(Sesion::Qualifying) => a.dice("POLE PROVISIONAL", "PROVISIONAL POLE"),
        Some(Sesion::Practice) => a.dice("MEJOR DE LA PRÁCTICA", "PRACTICE BEST"),
        _ => a.dice("VUELTA RÁPIDA", "FASTEST LAP"),
    };
    let clase = vuelta.and_then(|v| v.clase.as_deref());
    // En clasificación, lo que queda de sesión.
    let numero = vuelta.map_or_else(
        || PLACEHOLDER.to_owned(),
        |v| match (v.reloj, v.tiempo.laps) {
            (Some(reloj), _) => format::clock(Some(reloj)),
            (None, Some(n)) => format!("{} {n}", a.dice("V", "L")),
            (None, None) => PLACEHOLDER.to_owned(),
        },
    );
    json!({
        "en_garaje": false,
        "pausa": pausa,
        "pausa_texto": if pausa { a.dice("EN PAUSA", "PAUSED") } else { "" },
        "a_la_vista": a_la_vista,
        "con_aviso": false,
        "aviso": "",
        "tono": if personal { "personal" } else { "clase" },
        "titulo": titulo,
        "con_clase": clase.is_some(),
        "clase": clase.map_or("ninguna", clase_de),
        "clase_texto": clase.unwrap_or_default(),
        "tiempo": vuelta.map_or_else(|| PLACEHOLDER.to_owned(), |v| v.tiempo.text()),
        "piloto": vuelta.filter(|_| a.piloto).map(piloto).unwrap_or_default(),
        "mejora": vuelta
            .and_then(|v| v.mejora)
            .map_or_else(|| PLACEHOLDER.to_owned(), |v| format!("{v:.3}")),
        "sector_1": sector(0),
        "sector_2": sector(1),
        "sector_3": sector(2),
        "anterior": a.dice("vs anterior", "vs previous"),
        "vuelta": numero,
    })
}

fn clase_de(nombre: &str) -> &'static str {
    let nombre = nombre.to_lowercase();
    ["hyper", "lmp", "gt"]
        .into_iter()
        .find(|c| nombre.contains(c))
        .unwrap_or("otra")
}

/// Sin datos o sin acceso: solo el texto, en el panel.
pub fn modelo_de_texto(texto: &str) -> Value {
    let a = Ajustes::de(&Settings::default(), Preferences::default());
    let mut m = modelo(None, !texto.is_empty(), false, &a);
    m["con_aviso"] = json!(!texto.is_empty());
    m["aviso"] = json!(texto);
    m
}
