//! Lo que se enseña de los daños y cuándo se abre el desplegable. En el núcleo la
//! integridad va de 0 a 1 (1 = intacto); en pantalla se enseña lo perdido.
use serde_json::{Value, json};
use vantare_domain::format::{PLACEHOLDER, Preferences};
use vantare_domain::widget_settings::car_damage_visual::Settings;
use vantare_domain::{Capability, Quality, Snapshot, SourceState, VehicleFile};

use crate::comun::obra::partir;
use crate::comun::pausa::{Foto, Pausa, letrero};

/// Letras del aviso que caben en una línea de los 104 puntos.
const CABEN: usize = 14;
/// Un hueco más corto que este no borra nada ni cuenta como dato nuevo.
const HUECO_S: f64 = 3.0;
/// Lo que dura abierto solo.
pub const ABIERTO_S: f64 = 6.0;
/// Desde cuánto perdido (%) se pinta ámbar y rojo.
const TOCADO: u8 = 10;
const GRAVE: u8 = 40;

/// Las filas y columnas de la tabla, con el campo del modelo de cada celda.
pub const CELDAS: [&str; 6] = ["di", "dd", "ti", "td", "aero", "carroceria"];

/// Los ajustes del usuario, normalizados.
#[derive(Clone, Debug, PartialEq)]
pub struct Ajustes {
    pub desplegable: bool,
    pub prefs: Preferences,
}

impl Ajustes {
    pub fn de(ajustes: &Settings, prefs: Preferences) -> Self {
        Self {
            desplegable: ajustes.popup_on_hit,
            prefs,
        }
    }
}

/// Los daños de una foto; `None` es que no hay dato.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Lectura {
    /// Perdido, en %.
    pub aero: Option<u8>,
    pub carroceria: Option<u8>,
    /// DI, DD, TI, TD.
    pub suspension: [Option<u8>; 4],
    pub zonas: Option<[u8; 8]>,
    pub pieza: Option<bool>,
    pub sueltas: Option<[bool; 4]>,
    pub reparacion: Option<f64>,
    pub fichero: Option<VehicleFile>,
    /// Fuente, sesión y coche: con otro se empieza de cero.
    pub coche: Option<(u64, u64, u32)>,
}

fn perdido(integridad: f64) -> Option<u8> {
    #[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
    (integridad.is_finite() && (0.0..=1.0).contains(&integridad))
        .then(|| ((1.0 - integridad) * 100.0).round() as u8)
}

fn dato<T: Copy>(q: Quality<T>) -> Option<T> {
    q.current().copied()
}

pub fn leer(foto: &Snapshot) -> Lectura {
    let estado = &foto.state;
    let vivo = matches!(estado.source_state, SourceState::Live | SourceState::Paused);
    // Sin fuente o sin jugador no hay coche: nada se retiene a la vista.
    let Some(jugador) = estado.player.filter(|_| vivo) else {
        return Lectura::default();
    };
    // Con la fuente viva, un daño que no llega es un hueco del servicio local.
    let d = if estado.capabilities.damage == Capability::Fresh {
        jugador.damage
    } else {
        vantare_domain::Damage::default()
    };
    Lectura {
        aero: dato(d.aero).and_then(perdido),
        carroceria: dato(d.body).and_then(perdido),
        suspension: dato(d.suspension_wheels).map_or([None; 4], |ruedas| ruedas.map(perdido)),
        zonas: dato(d.zones),
        pieza: dato(d.part_detached),
        sueltas: dato(d.wheels_detached),
        reparacion: dato(d.repair_s).filter(|s| s.is_finite() && *s >= 0.0),
        fichero: dato(d.vehicle_file),
        coche: Some((foto.epoch, estado.session.id.0, jugador.car.0)),
    }
}

/// Un dato que aguanta los huecos cortos.
#[derive(Clone, Copy)]
struct Retenido<T> {
    valor: Option<T>,
    falta_desde: Option<f64>,
}

impl<T> Default for Retenido<T> {
    fn default() -> Self {
        Self {
            valor: None,
            falta_desde: None,
        }
    }
}

impl<T: Copy> Retenido<T> {
    /// Pone el dato de ahora y deja en `dato` el que se enseña. Devuelve con
    /// cuál compararlo: ninguno si es el primero o vuelve tras un hueco largo.
    fn poner(&mut self, dato: &mut Option<T>, ahora: f64) -> Option<T> {
        let Some(nuevo) = *dato else {
            let desde = *self.falta_desde.get_or_insert(ahora);
            if ahora - desde >= HUECO_S {
                self.valor = None;
            }
            *dato = self.valor;
            return None;
        };
        let largo = self
            .falta_desde
            .take()
            .is_some_and(|desde| ahora - desde >= HUECO_S);
        let antes = self.valor.replace(nuevo);
        antes.filter(|_| !largo)
    }

    fn pendiente(&self) -> bool {
        self.valor.is_some() && self.falta_desde.is_some()
    }
}

#[derive(Default)]
struct Retenidos {
    aero: Retenido<u8>,
    carroceria: Retenido<u8>,
    suspension: [Retenido<u8>; 4],
    zonas: Retenido<[u8; 8]>,
    pieza: Retenido<bool>,
    sueltas: Retenido<[bool; 4]>,
    reparacion: Retenido<f64>,
}

impl Retenidos {
    /// Rellena los huecos cortos de `l` y dice si algún daño ha empeorado.
    fn poner(&mut self, l: &mut Lectura, ahora: f64) -> bool {
        let sube =
            |antes: Option<u8>, ahora: Option<u8>| antes.zip(ahora).is_some_and(|(a, b)| b > a);
        let antes = self.aero.poner(&mut l.aero, ahora);
        let mut peor = sube(antes, l.aero);
        let antes = self.carroceria.poner(&mut l.carroceria, ahora);
        peor |= sube(antes, l.carroceria);
        for (retenido, dato) in self.suspension.iter_mut().zip(&mut l.suspension) {
            let antes = retenido.poner(dato, ahora);
            peor |= sube(antes, *dato);
        }
        let antes = self.zonas.poner(&mut l.zonas, ahora);
        peor |= antes
            .zip(l.zonas)
            .is_some_and(|(a, b)| a.iter().zip(b).any(|(a, b)| b > *a));
        let antes = self.pieza.poner(&mut l.pieza, ahora);
        peor |= antes.zip(l.pieza).is_some_and(|(a, b)| b && !a);
        let antes = self.sueltas.poner(&mut l.sueltas, ahora);
        peor |= antes
            .zip(l.sueltas)
            .is_some_and(|(a, b)| a.iter().zip(b).any(|(a, b)| b && !*a));
        self.reparacion.poner(&mut l.reparacion, ahora);
        peor
    }

    fn pendiente(&self) -> bool {
        self.aero.pendiente()
            || self.carroceria.pendiente()
            || self.suspension.iter().any(Retenido::pendiente)
            || self.zonas.pendiente()
            || self.pieza.pendiente()
            || self.sueltas.pendiente()
            || self.reparacion.pendiente()
    }
}

#[derive(Clone, Copy, Debug, Default, PartialEq)]
enum Abierto {
    #[default]
    No,
    /// Por un golpe, hasta esa hora.
    Golpe(f64),
    /// Con la tecla: hasta que se vuelva a pulsar.
    Tecla,
}

/// Lo que se ha visto.
pub struct Visto {
    pub lectura: Lectura,
    pub pausa: bool,
    /// Otro coche u otra sesión: lo de antes no vale.
    pub otro: bool,
}

#[derive(Default)]
pub struct Memoria {
    pausa: Pausa<(), Lectura>,
    retenidos: Retenidos,
    coche: Option<(u64, u64, u32)>,
    abierto: Abierto,
    ultima: Option<f64>,
}

impl Memoria {
    pub fn ver(&mut self, foto: &dyn Foto, a: &Ajustes, ahora: f64) -> Visto {
        let (mut lectura, pausa) = self.pausa.pintar(foto, &(), ahora, |f, ()| leer(f));
        if matches!(self.abierto, Abierto::Golpe(hasta) if ahora >= hasta) {
            self.abierto = Abierto::No;
        }
        let mut otro = false;
        if !pausa {
            if lectura.coche.is_some() && lectura.coche != self.coche {
                otro = self.coche.is_some();
                self.coche = lectura.coche;
                self.retenidos = Retenidos::default();
                self.abierto = Abierto::No;
            }
            // Sin que nadie haya mirado en un rato, lo recordado no se compara.
            if self
                .ultima
                .replace(ahora)
                .is_some_and(|t| ahora - t > HUECO_S)
            {
                self.retenidos = Retenidos::default();
            }
            let peor = self.retenidos.poner(&mut lectura, ahora);
            // Sin fuente no queda nada de antes a la vista; lo retenido solo
            // sirve para comparar si vuelve enseguida.
            if lectura.coche.is_none() {
                lectura = Lectura::default();
            }
            if peor && a.desplegable && self.abierto != Abierto::Tecla {
                self.abierto = Abierto::Golpe(ahora + ABIERTO_S);
            }
        }
        Visto {
            lectura,
            pausa,
            otro,
        }
    }

    /// La tecla: lo abre o lo cierra.
    pub fn alternar(&mut self) {
        self.abierto = if self.abierto == Abierto::No {
            Abierto::Tecla
        } else {
            Abierto::No
        };
    }

    /// Algo caduca aunque no llegue otra foto.
    pub fn activo(&self) -> bool {
        matches!(self.abierto, Abierto::Golpe(_)) || self.retenidos.pendiente()
    }

    pub fn abierto(&self) -> bool {
        self.abierto != Abierto::No
    }
}

fn tono(perdido: Option<u8>) -> &'static str {
    match perdido {
        Some(GRAVE..) => "grave",
        Some(TOCADO..) => "tocado",
        Some(_) => "bien",
        None => "sin",
    }
}

/// Lo que va debajo del coche: los segundos, o qué hay si no se saben. Sin
/// daños, nada.
fn abajo(l: &Lectura, prefs: Preferences) -> String {
    let perdidos = [l.aero, l.carroceria]
        .into_iter()
        .chain(l.suspension)
        .flatten()
        .max()
        .unwrap_or(0);
    let zona = l.zonas.map_or(0, |z| z.into_iter().max().unwrap_or(0));
    let suelto = l.pieza == Some(true) || l.sueltas.is_some_and(|s| s.contains(&true));
    if perdidos == 0 && zona == 0 && !suelto {
        return String::new();
    }
    match l.reparacion {
        #[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
        Some(s) if s > 0.0 => format!("{} s", s.ceil() as u32),
        _ if suelto || zona >= 2 || perdidos >= GRAVE => prefs.dice("Grave", "Severe").into(),
        _ => prefs.dice("Tocado", "Damaged").into(),
    }
}

/// El modelo de lo leído. `abierto`, el desplegable; `con_foto`, si hay dibujo
/// del coche.
pub fn modelo(v: &Visto, abierto: bool, con_foto: bool, a: &Ajustes) -> Value {
    let l = &v.lectura;
    let debajo = abajo(l, a.prefs);
    let mut m = json!({
        "en_garaje": false,
        "pausa": v.pausa,
        "pausa_texto": letrero(v.pausa, a.prefs),
        "con_aviso": false,
        "sin_aviso": true,
        "aviso": [],
        "con_foto": con_foto,
        "sin_foto": !con_foto,
        "abierto": abierto,
        "cerrado": !abierto,
        "con_abajo": !debajo.is_empty(),
        "abajo": debajo,
    });
    for i in 0..8 {
        let nivel = l.zonas.map_or(0, |z| z[i]);
        m[format!("z{i}")] = json!(match nivel {
            0 => "nada",
            1 => "toque",
            _ => "fuerte",
        });
    }
    for i in 0..4 {
        let suelta = l.sueltas.is_some_and(|s| s[i]);
        let barra = if suelta {
            "grave"
        } else {
            match tono(l.suspension[i]) {
                "grave" => "grave",
                "tocado" => "tocado",
                _ => "bien",
            }
        };
        m[format!("b{i}")] = json!(barra != "bien");
        m[format!("s{i}")] = json!(barra);
    }
    let valores = [
        l.suspension[0],
        l.suspension[1],
        l.suspension[2],
        l.suspension[3],
        l.aero,
        l.carroceria,
    ];
    for (celda, valor) in CELDAS.iter().zip(valores) {
        m[*celda] = json!(valor.map_or_else(|| PLACEHOLDER.into(), |v| format!("{v}%")));
        m[format!("{celda}_tono")] = json!(tono(valor));
    }
    m
}

/// Sin datos o sin acceso: el texto, partido en líneas, en vez del coche.
pub fn modelo_de_texto(texto: &str, a: &Ajustes) -> Value {
    let nada = Visto {
        lectura: Lectura::default(),
        pausa: false,
        otro: false,
    };
    let mut m = modelo(&nada, false, false, a);
    if !texto.is_empty() {
        m["con_aviso"] = json!(true);
        m["sin_aviso"] = json!(false);
        m["sin_foto"] = json!(false);
        m["aviso"] = partir(texto, CABEN, 9);
    }
    m
}
