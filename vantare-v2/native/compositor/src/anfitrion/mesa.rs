//! Todos los puestos y las reglas comunes: a quién le toca cada cosa que llega,
//! quién se queda sin ventana, qué se le quita al programa actual y cuándo se
//! enseña. Sin tubería, ficheros ni esperas: eso es de `programa`.
use std::sync::Arc;
use std::time::Instant;

use vantare_domain::Snapshot;
use vantare_domain::widget_settings::Kind;
use vantare_ipc::Demand;
use vantare_ipc::layout::Layout;
use vantare_ipc::relevo::OrdenSuplente;

use super::lienzo::{Superficie, Taller};
use super::puesto::{Escaparate, Pintado, Puesto};
use crate::datos::conducta::{self, Salud};
use crate::datos::disposicion::{self, Monitor};
use crate::escena::capas::Instante;
use crate::widgets::{self, Definicion};

/// Lo único que hoy sabe ceder el programa actual (B3 lo hará por widget).
const CEDIBLE: Kind = Kind::Relative;

/// El acuerdo con el programa actual. `esconder` se llama antes de soltar nada.
pub trait Cesion {
    fn paso(&mut self, puede: bool, esconder: &mut dyn FnMut()) -> OrdenSuplente;
}

impl Cesion for vantare_ipc::relevo::EnlaceSuplente {
    fn paso(&mut self, puede: bool, esconder: &mut dyn FnMut()) -> OrdenSuplente {
        vantare_ipc::relevo::EnlaceSuplente::paso(self, puede, esconder)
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
    /// Sin permisos hasta que se diga otra cosa.
    con_derechos: bool,
    cesion: Option<Box<dyn Cesion>>,
    orden: Option<OrdenSuplente>,
    /// Lo que dice la bandeja del programa actual; manda sobre `oculto`.
    oculto_actual: Option<bool>,
    pub oculto: bool,
    reducido: bool,
    ultima: Option<Arc<Snapshot>>,
}

fn esconder<S: Superficie>(puestos: &mut [Puesto<S>]) {
    for p in puestos.iter_mut().filter(|p| p.tipo() == CEDIBLE) {
        p.ensenar(false);
    }
}

impl<T: Taller> Mesa<T> {
    /// Con `cesion`, las ventanas nacen escondidas: las enseña el acuse del
    /// programa actual. En producto, lo que este no sabe ceder no se pinta: se
    /// vería dos veces.
    pub fn nueva(
        taller: T,
        tipos: &[Kind],
        producto: bool,
        con_derechos: bool,
        cesion: Option<Box<dyn Cesion>>,
    ) -> Self {
        let tipos: Vec<Kind> = tipos
            .iter()
            .copied()
            .filter(|t| !producto || *t == CEDIBLE)
            .collect();
        Self {
            taller,
            tipos,
            catalogo: widgets::definicion,
            puestos: Vec::new(),
            layout: Layout::default(),
            monitores: Vec::new(),
            producto,
            con_derechos,
            cesion,
            orden: None,
            oculto_actual: None,
            oculto: false,
            reducido: false,
            ultima: None,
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
        let mut antes = std::mem::take(&mut self.puestos);
        let prefs = self.layout.preferences;
        for instancia in disposicion::instancias(&self.layout, &self.tipos) {
            let tipo = instancia.settings.kind();
            let suyo = antes
                .iter()
                .position(|p| p.instancia.id == instancia.id && p.tipo() == tipo);
            if let Some(i) = suyo {
                let mut p = antes.remove(i);
                p.disponer(instancia, prefs, &self.monitores, pantallas, ahora);
                self.puestos.push(p);
            } else if let Some(definicion) = (self.catalogo)(tipo) {
                let mut p = Puesto::nuevo(
                    definicion,
                    instancia,
                    prefs,
                    &self.monitores,
                    self.reducido,
                    !self.con_derechos,
                );
                p.heredar(self.ultima.as_ref(), ahora);
                self.puestos.push(p);
            }
        }
        if antes.iter().any(|p| p.tipo() == CEDIBLE) {
            esconder(&mut antes);
            self.soltar();
        }
    }

    pub fn llega(&mut self, foto: &Arc<Snapshot>, ahora: f64, instante: Instant) {
        self.ultima = Some(foto.clone());
        for p in &mut self.puestos {
            p.llega(foto, &self.layout, ahora, instante);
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
        for p in &mut self.puestos {
            if p.permitir(permite(p.tipo()), ahora) {
                self.ultima = None;
            }
        }
    }

    pub fn caducar(&mut self, ahora: f64) {
        for p in &mut self.puestos {
            p.caducar(ahora);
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

    /// Esconde y deja lo cedido al programa actual, en ese orden.
    pub fn soltar(&mut self) {
        if let Some(cesion) = &mut self.cesion {
            let puestos = &mut self.puestos;
            cesion.paso(false, &mut || esconder(puestos));
            self.orden = None;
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
        for i in 0..self.puestos.len() {
            let Some(e) = self.puestos[i].fallo.take() else {
                continue;
            };
            eprintln!("{}: ventana perdida: {e}", self.puestos[i].instancia.id);
            if self.puestos[i].tipo() == CEDIBLE {
                self.soltar();
            }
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
            for p in &mut self.puestos {
                if !p.quiere_ventana(ahora) {
                    continue;
                }
                let ahora_es = self
                    .layout
                    .instances
                    .iter()
                    .find(|i| i.id == p.instancia.id && i.settings.kind() == p.tipo());
                if let Some(instancia) = ahora_es {
                    p.disponer(instancia, prefs, &self.monitores, false, ahora);
                }
                p.abrir(&mut self.taller, ahora, a_la_vista);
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
                self.soltar();
                return Err("la gráfica no vuelve".into());
            }
        }
        Ok(())
    }

    /// Un paso del relevo: cada vuelta del bucle que pinta es un latido; si el
    /// pintado se cuelga, deja de latir. Devuelve si se espera el acuse.
    /// `datos`: la tubería sigue viva y habla la misma versión.
    pub fn relevar(&mut self, datos: bool) -> bool {
        let puede = datos
            && conducta::relevable_tipo(&self.layout, CEDIBLE)
            && self
                .puestos
                .iter()
                .any(|p| p.tipo() == CEDIBLE && p.instancia.visible && p.puede_reclamar());
        let Some(cesion) = &mut self.cesion else {
            return false;
        };
        let puestos = &mut self.puestos;
        let orden = cesion.paso(puede, &mut || esconder(puestos));
        self.orden = Some(orden);
        if orden.oculto != self.oculto_actual {
            self.oculto_actual = orden.oculto;
            self.repasar();
        }
        orden.reclamar && !orden.mostrar && orden.oculto.is_some()
    }

    /// Pinta lo pendiente y, después, enseña: nunca sale contenido viejo.
    pub fn pintar(&mut self) {
        let e = Escaparate {
            layout: &self.layout,
            producto: self.producto,
            oculto: self.oculto_actual.unwrap_or(self.oculto),
        };
        let mut atrasado = false;
        for p in &mut self.puestos {
            let hecho = p.pintar(e, &mut self.taller);
            atrasado |= hecho == Pintado::Atrasado && p.tipo() == CEDIBLE;
        }
        if atrasado {
            self.soltar();
        }
        if self.orden.is_some_and(|o| o.mostrar) {
            for p in self.puestos.iter_mut().filter(|p| p.tipo() == CEDIBLE) {
                p.ensenar(true);
            }
        }
    }

    pub fn avanzar(&mut self, t: Instante) {
        let mut atrasado = false;
        for p in &mut self.puestos {
            let hecho = p.avanzar(t, &mut self.taller);
            atrasado |= hecho == Pintado::Atrasado && p.tipo() == CEDIBLE;
        }
        if atrasado {
            self.soltar();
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
