//! Todos los puestos y las reglas comunes: a quién le toca cada cosa que llega,
//! quién se queda sin ventana, qué se le quita al programa actual y cuándo se
//! enseña. Sin tubería, ficheros ni esperas: eso es de `programa`.
use std::sync::Arc;
use std::time::Instant;

use vantare_domain::Snapshot;
use vantare_domain::session_alerts::CalendarInput;
use vantare_domain::widget_settings::Kind;
use vantare_ipc::Demand;
use vantare_ipc::layout::Layout;
use vantare_ipc::relevo::{EnlaceMotor, OrdenMotor, Tipos, bit};

use super::lienzo::{Superficie, Taller};
use super::puesto::{Escaparate, Pintado, Puesto};
use crate::datos::conducta::{self, Salud};
use crate::datos::disposicion::{self, Monitor};
use crate::escena::capas::Instante;
use crate::widgets::{self, Definicion, Sonido};

/// El acuerdo con el programa actual, tipo a tipo. `esconder` recibe los que no
/// toca enseñar y se llama antes de soltar ninguno.
pub trait Cesion {
    fn paso(&mut self, puede: Tipos, esconder: &mut dyn FnMut(Tipos)) -> OrdenMotor;
    /// Si toca este pitido aquí: el programa actual no lo ha tocado ya.
    fn toca_sonar(&self, _clave: &str) -> bool {
        false
    }
}

impl Cesion for EnlaceMotor {
    fn paso(&mut self, puede: Tipos, esconder: &mut dyn FnMut(Tipos)) -> OrdenMotor {
        EnlaceMotor::paso(self, puede, esconder)
    }
    fn toca_sonar(&self, clave: &str) -> bool {
        EnlaceMotor::toca_sonar(self, clave)
    }
}

pub struct Mesa<T: Taller> {
    pub taller: T,
    tipos: Vec<Kind>,
    /// De dónde salen los widgets: el registro, salvo en las pruebas.
    pub(super) catalogo: fn(Kind) -> Option<&'static Definicion>,
    pub puestos: Vec<Puesto<T::Superficie>>,
    pub layout: Layout,
    monitores: Vec<Monitor>,
    producto: bool,
    /// Los tipos con permiso.
    permitidos: Tipos,
    /// Los tipos con lo de pago.
    completos: Tipos,
    cesion: Option<Box<dyn Cesion>>,
    orden: OrdenMotor,
    /// La tubería sigue viva y habla la misma versión.
    datos: bool,
    latido: Instant,
    /// Lo que dice la bandeja del programa actual; manda sobre `oculto`.
    oculto_actual: Option<bool>,
    pub oculto: bool,
    reducido: bool,
    ultima: Option<Arc<Snapshot>>,
    /// Las señales que trae: recién cambiada la disposición, pueden faltar.
    traida: Demand,
    /// Quien toca los pitidos. Mudo mientras no se ponga otro.
    pub altavoz: Box<dyn FnMut(&Sonido)>,
}

/// Más que esto sin latir dentro de una vuelta, y se late entre widgets.
const LATIDO_S: f64 = 0.25;

fn esconder<S: Superficie>(puestos: &mut [Puesto<S>], tipos: Tipos) {
    for p in puestos.iter_mut().filter(|p| tipos & bit(p.tipo()) != 0) {
        p.ensenar(false);
    }
}

impl<T: Taller> Mesa<T> {
    /// Con `cesion`, las ventanas nacen escondidas: las enseña el acuse del
    /// programa actual, tipo a tipo.
    pub fn nueva(
        taller: T,
        tipos: &[Kind],
        producto: bool,
        con_derechos: bool,
        cesion: Option<Box<dyn Cesion>>,
    ) -> Self {
        Self {
            taller,
            tipos: tipos.to_vec(),
            catalogo: widgets::definicion,
            puestos: Vec::new(),
            layout: Layout::default(),
            monitores: Vec::new(),
            producto,
            // Con derechos, ninguno hasta que se diga otra cosa.
            permitidos: if con_derechos { 0 } else { Tipos::MAX },
            completos: if con_derechos { 0 } else { Tipos::MAX },
            cesion,
            orden: OrdenMotor::default(),
            datos: false,
            latido: Instant::now(),
            oculto_actual: None,
            oculto: false,
            reducido: false,
            ultima: None,
            traida: Demand::all(),
            altavoz: Box::new(|_| {}),
        }
    }

    pub fn tipos(&self) -> &[Kind] {
        &self.tipos
    }

    /// Lo que se pide al núcleo, una sola vez para todos.
    pub fn demanda(&self) -> Demand {
        conducta::demanda_de(&disposicion::instancias(&self.layout, &self.tipos))
    }

    /// Otra disposición u otras pantallas: cada puesto sigue con su instancia,
    /// las nuevas estrenan uno y las que ya no están cierran su ventana.
    pub fn disponer(
        &mut self,
        layout: Layout,
        monitores: Vec<Monitor>,
        pantallas: bool,
        ahora: f64,
    ) {
        (self.layout, self.monitores) = (layout, monitores);
        if let Err(e) = self.taller.disponer(&self.layout, &self.monitores) {
            eprintln!("ventana de OBS: {e}");
        }
        let mut antes = std::mem::take(&mut self.puestos);
        let prefs = self.layout.preferences;
        for instancia in disposicion::instancias(&self.layout, &self.tipos) {
            let tipo = instancia.settings.kind();
            let suyo = antes
                .iter()
                .position(|p| p.instancia.id == instancia.id && p.tipo() == tipo);
            if let Some(i) = suyo {
                let mut p = antes.remove(i);
                p.cubrir(&self.traida, instancia);
                p.disponer(instancia, prefs, &self.monitores, pantallas, ahora);
                self.puestos.push(p);
            } else if let Some(definicion) = (self.catalogo)(tipo) {
                let mut p = Puesto::nuevo(
                    definicion,
                    instancia,
                    prefs,
                    &self.monitores,
                    self.reducido,
                    (
                        self.permitidos & bit(tipo) != 0,
                        self.completos & bit(tipo) != 0,
                    ),
                    ahora,
                );
                p.cubrir(&self.traida, instancia);
                p.heredar(self.ultima.as_ref(), ahora);
                self.puestos.push(p);
            }
        }
        // Los que ya no están cierran su ventana antes de soltar nada.
        drop(antes);
        self.relevar(self.datos, ahora);
    }

    /// Qué señales trae lo próximo que llegue. Sin decirlo, todas.
    pub fn traer(&mut self, demanda: &Demand) {
        if self.traida != *demanda {
            self.traida.clone_from(demanda);
            for p in &mut self.puestos {
                let instancia = p.instancia.clone();
                p.cubrir(demanda, &instancia);
            }
        }
    }

    /// Las teclas de función de los widgets que pinta este programa. Dice si hay
    /// alguna que mirar; sin ninguna elegida no se mira nada.
    pub fn teclas(&mut self, pulsada: &dyn Fn(&str) -> bool, ahora: f64) -> bool {
        let (sola, mostrar) = (self.cesion.is_none(), self.orden.mostrar);
        let mut hay = false;
        for p in &mut self.puestos {
            if sola || mostrar & bit(p.tipo()) != 0 {
                hay |= p.tecla(pulsada, ahora);
            }
        }
        hay
    }

    pub fn llega(&mut self, foto: &Arc<Snapshot>, ahora: f64, instante: Instant) {
        self.ultima = Some(foto.clone());
        let e = Escaparate {
            layout: &self.layout,
            producto: self.producto,
            oculto: self.oculto_actual.unwrap_or(self.oculto),
        };
        let mut ocupada = false;
        for p in &mut self.puestos {
            p.llega(foto, e, ahora, instante, &mut ocupada);
        }
    }

    pub fn reducir(&mut self, reducido: bool, ahora: f64) {
        if reducido != self.reducido {
            self.reducido = reducido;
            for p in &mut self.puestos {
                p.reducir(reducido, ahora);
            }
        }
    }

    pub fn permisos(&mut self, permite: impl Fn(Kind) -> bool, ahora: f64) {
        self.permitidos = self
            .tipos
            .iter()
            .filter(|t| permite(**t))
            .fold(0, |t, k| t | bit(*k));
        for p in &mut self.puestos {
            if p.permitir(self.permitidos & bit(p.tipo()) != 0, ahora) {
                self.ultima = None;
            }
        }
    }

    /// Qué tipos incluyen lo de pago. Antes que `permisos`, para que un widget
    /// recién permitido nazca ya con lo suyo.
    pub fn completar(&mut self, completo: impl Fn(Kind) -> bool, ahora: f64) {
        self.completos = self
            .tipos
            .iter()
            .filter(|t| completo(**t))
            .fold(0, |t, k| t | bit(*k));
        for p in &mut self.puestos {
            p.completar(self.completos & bit(p.tipo()) != 0, &self.monitores, ahora);
        }
    }

    pub fn caducar(&mut self, ahora: f64) {
        for p in &mut self.puestos {
            p.caducar(ahora);
        }
    }

    /// Hay algún widget que mira el calendario.
    pub fn con_agenda(&self) -> bool {
        self.puestos.iter().any(|p| p.tipo() == Kind::SessionAlerts)
    }

    pub fn agenda(&mut self, carreras: &[CalendarInput], ahora: f64) {
        for p in &mut self.puestos {
            p.agenda(carreras, ahora);
        }
    }

    /// Toca lo que hayan pedido los widgets, si no lo ha tocado ya el programa
    /// actual. Sin acuerdo con él no se puede saber: se calla.
    fn sonar(&mut self) {
        for p in &mut self.puestos {
            for s in p.sonidos() {
                if self.cesion.as_ref().is_some_and(|c| c.toca_sonar(&s.clave)) {
                    (self.altavoz)(&s);
                }
            }
        }
    }

    /// La demostración vuelve a empezar: no hay adelantamientos que destellar.
    pub fn estrenar(&mut self) {
        for p in self.puestos.iter_mut().filter(|p| !p.apagado()) {
            p.estrenar();
        }
    }

    pub fn repasar(&mut self) {
        for p in &mut self.puestos {
            p.pendiente = true;
        }
    }

    /// La espera ha fallado: no se sabe qué ventana sigue bien.
    pub fn perder_todas(&mut self, motivo: &str) {
        for p in self.puestos.iter_mut().filter(|p| p.lienzo.is_some()) {
            p.fallo = Some(motivo.to_owned());
        }
    }

    pub fn hay_fallo(&self) -> bool {
        self.puestos.iter().any(|p| p.fallo.is_some())
    }

    /// Ventanas perdidas y ventanas que faltan. `mirar` da la disposición y las
    /// pantallas de ahora: sin ventana no llegan avisos de pantalla.
    ///
    /// # Errors
    /// Ninguna ventana vuelve: que decida el lanzador.
    pub fn recuperar(
        &mut self,
        ahora: f64,
        mut mirar: impl FnMut() -> (Layout, Vec<Monitor>),
    ) -> Result<(), String> {
        // Si caen todas a la vez es la gráfica, no ellos.
        let es_suya = self
            .puestos
            .iter()
            .any(|p| p.lienzo.is_some() && p.fallo.is_none());
        for i in 0..self.puestos.len() {
            let Some(e) = self.puestos[i].fallo.take() else {
                continue;
            };
            eprintln!("{}: ventana perdida: {e}", self.puestos[i].instancia.id);
            if es_suya {
                self.puestos[i].tropezar(ahora);
            }
            // Primero se suelta, con la ventana escondida, y después se cierra.
            self.puestos[i].salud.perdida(ahora);
            self.relevar(self.datos, ahora);
            let sospecha = self.puestos[i].perder(ahora);
            // Si no queda otra en pie, no es cosa de un widget.
            if sospecha || self.puestos.iter().all(|p| p.lienzo.is_none()) {
                self.taller.caducar();
            }
        }
        if self.puestos.iter().any(|p| p.quiere_ventana(ahora)) {
            (self.layout, self.monitores) = mirar();
            let prefs = self.layout.preferences;
            let a_la_vista = self.cesion.is_none();
            for i in 0..self.puestos.len() {
                let p = &mut self.puestos[i];
                if !p.quiere_ventana(ahora) {
                    continue;
                }
                let ahora_es = self
                    .layout
                    .instances
                    .iter()
                    .find(|i| i.id == p.instancia.id && i.settings.kind() == p.tipo());
                if let Some(instancia) = ahora_es {
                    p.cubrir(&self.traida, instancia);
                    p.disponer(instancia, prefs, &self.monitores, false, ahora);
                }
                p.abrir(&mut self.taller, ahora, a_la_vista);
                // Con muchas, abrirlas todas puede pasar del plazo del latido.
                self.relevar(self.datos, ahora);
            }
            // Ninguna se abre: el siguiente intento, con otra gráfica.
            if !self.hay_ventana() {
                self.taller.caducar();
            }
        }
        // La que ya no se ve no cuenta como perdida.
        for p in &mut self.puestos {
            if p.lienzo.is_none() && !p.instancia.visible {
                p.salud = Salud::default();
            }
        }
        for i in 0..self.puestos.len() {
            if !self.puestos[i].salud.rendirse(ahora) {
                continue;
            }
            // Los demás pintan: es cosa de este widget y se queda sin ventana.
            if self.puestos.iter().any(|p| p.salud.puede_reclamar()) {
                self.puestos[i].apagar("su ventana no vuelve");
            } else {
                self.relevar(false, ahora);
                return Err("la gráfica no vuelve".into());
            }
        }
        Ok(())
    }

    /// Los tipos que este programa puede pintar enteros: todas sus ventanas que
    /// caen en alguna pantalla están al día. Con una sola averiada, los pinta
    /// todos el programa actual.
    fn puede(&self, ahora: f64) -> Tipos {
        let puede = |tipo: &&Kind| {
            let mut alguna = false;
            let cedido = self.orden.mostrar & bit(**tipo) != 0;
            let visibles = self
                .puestos
                .iter()
                .filter(|p| p.tipo() == **tipo && p.instancia.visible);
            for p in visibles {
                let bien = p.puede_reclamar() && p.de_fiar(ahora);
                alguna |= bien;
                // Una instancia más de un tipo ya cedido: su ventana llega ahora.
                if !(bien || p.sin_pantalla() || cedido && p.estrenandose(ahora)) {
                    return false;
                }
            }
            alguna
        };
        self.tipos.iter().filter(puede).fold(0, |t, k| t | bit(*k))
    }

    /// Un paso del relevo: cada vuelta del bucle que pinta es un latido; si el
    /// pintado se cuelga, deja de latir. Devuelve si se espera algún acuse.
    /// `datos`: la tubería sigue viva y habla la misma versión.
    pub fn relevar(&mut self, datos: bool, ahora: f64) -> bool {
        self.datos = datos;
        self.latido = Instant::now();
        let puede = if datos { self.puede(ahora) } else { 0 };
        let Some(cesion) = &mut self.cesion else {
            return false;
        };
        let puestos = &mut self.puestos;
        let orden = cesion.paso(puede, &mut |tipos| esconder(puestos, tipos));
        self.orden = orden;
        if orden.oculto != self.oculto_actual {
            self.oculto_actual = orden.oculto;
            self.repasar();
        }
        orden.tipos != orden.mostrar && orden.oculto.is_some()
    }

    /// Late entre un widget y otro si la vuelta se alarga: rehacer muchas
    /// ventanas a la vez no es estar colgado.
    fn latir(&mut self, ahora: f64) {
        if self.latido.elapsed().as_secs_f64() > LATIDO_S {
            self.relevar(self.datos, ahora);
        }
    }

    /// Pinta lo pendiente y, después, enseña: nunca sale contenido viejo.
    pub fn pintar(&mut self, ahora: f64) {
        self.sonar();
        let mut atrasado = false;
        for i in 0..self.puestos.len() {
            let e = Escaparate {
                layout: &self.layout,
                producto: self.producto,
                oculto: self.oculto_actual.unwrap_or(self.oculto),
            };
            let p = &mut self.puestos[i];
            let vivia = !p.apagado();
            atrasado |= p.pintar(e, &mut self.taller, ahora) == Pintado::Atrasado;
            p.cronometrar();
            atrasado |= vivia && p.apagado();
            self.latir(ahora);
        }
        if atrasado {
            self.relevar(self.datos, ahora);
        }
        let mostrar = self.orden.mostrar;
        for p in &mut self.puestos {
            if mostrar & bit(p.tipo()) != 0 && p.puede_reclamar() {
                p.ensenar(true);
            }
        }
    }

    pub fn avanzar(&mut self, t: Instante) {
        let mut atrasado = false;
        for p in &mut self.puestos {
            atrasado |= p.avanzar(t, &mut self.taller) == Pintado::Atrasado;
        }
        if atrasado {
            self.relevar(self.datos, t.0);
        }
    }

    pub fn hay_ventana(&self) -> bool {
        self.puestos.iter().any(|p| p.lienzo.is_some())
    }

    /// Algún widget tiene una transición pintada a medias.
    pub fn requiere_refresco(&self) -> bool {
        self.puestos
            .iter()
            .filter_map(|p| p.lienzo.as_ref())
            .any(super::lienzo::Lienzo::requiere_refresco)
    }

    /// Fuera de pantalla antes de que se suelte lo cedido.
    pub fn cerrar(&mut self) {
        for p in &mut self.puestos {
            p.ensenar(false);
        }
    }
}

/// Reparto de fotogramas cuando llegan fotos sin parar: con un widget a 60 Hz,
/// el bucle siempre despierta por una foto y la transición de otro no avanzaría.
#[derive(Default)]
pub struct Turno(f64);

impl Turno {
    pub const PASO: f64 = 1.0 / 30.0;

    pub fn hecho(&mut self, t: f64) {
        self.0 = t;
    }

    pub fn vencido(&self, ahora: f64, refresco: bool) -> bool {
        refresco && ahora - self.0 >= Self::PASO
    }
}
