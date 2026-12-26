//! Ejecutor de un programa compilado. El único JSON leído en carrera es el modelo.
pub mod animacion;
pub mod capas;
mod maquetacion;
mod pintura;
pub mod trazos;
use crate::receta::{
    Diagnostico, Programa, Sistema, Transicion,
    programa::{PROPIEDADES, REPOSO, TOPES, indice_propiedad},
};
use capas::{CapaId, Curva, Fuente, Instante, Lote, Operacion, Propiedad};
use maquetacion::{Clave, Maqueta, Plano};
use serde_json::Value;
use std::{
    collections::{BTreeMap, BTreeSet},
    rc::Rc,
    sync::Arc,
};

pub trait Medidor {
    fn medir(&self, texto: &str, fuente: &Fuente) -> (f32, f32);
}
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum CausaModelo {
    Enlace,
    Identidad,
    Limite,
    Maquetacion,
    Instante,
    Diseno,
    Animacion,
    Jerarquia,
    Capa,
}
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct ErrorModelo {
    pub puntero: String,
    pub causa: CausaModelo,
    pub detalle: String,
}
impl ErrorModelo {
    fn nueva(p: &str, causa: CausaModelo, detalle: &str) -> Self {
        Self {
            puntero: p.into(),
            causa,
            detalle: detalle.into(),
        }
    }
    pub(crate) fn enlace(p: &str) -> Self {
        Self::nueva(
            p,
            CausaModelo::Enlace,
            "Corrige el modelo según el campo y tipo declarados en el contrato; los números están acotados a ±1000000.",
        )
    }
    pub(crate) fn identidad(p: &str) -> Self {
        Self::nueva(
            p,
            CausaModelo::Identidad,
            "Usa una clave escalar única por elemento de lista.",
        )
    }
    pub(crate) fn limite(p: &str) -> Self {
        Self::nueva(
            p,
            CausaModelo::Limite,
            "Reduce el modelo: 128 elementos por lista, 512 capas y 4096 nodos expandidos.",
        )
    }
    pub(crate) fn layout(p: &str) -> Self {
        Self::nueva(
            p,
            CausaModelo::Maquetacion,
            "Revisa tamaños y medición: deben ser finitos y estar entre 0 y 1000000.",
        )
    }
    fn animacion(p: &str, e: animacion::ErrorAnimacion) -> Self {
        Self::nueva(p, CausaModelo::Animacion, &e.to_string())
    }
    fn diseno(errores: &[Diagnostico]) -> Self {
        let puntero = errores.first().map_or("", |e| e.puntero.as_str());
        Self::nueva(
            puntero,
            CausaModelo::Diseno,
            &errores
                .iter()
                .map(ToString::to_string)
                .collect::<Vec<_>>()
                .join("\n"),
        )
    }
}
impl std::fmt::Display for ErrorModelo {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "{}: {:?}: {}", self.puntero, self.causa, self.detalle)
    }
}
impl std::error::Error for ErrorModelo {}
fn instante(ahora: Instante) -> Result<(), ErrorModelo> {
    if ahora.0.is_finite() && ahora.0.abs() <= 1.0e12 {
        Ok(())
    } else {
        Err(ErrorModelo::nueva(
            "/ahora",
            CausaModelo::Instante,
            "Usa un instante finito y representable del reloj del compositor (±1e12 segundos).",
        ))
    }
}
/// Capas vivas, con las que se están yendo.
const MAX_CAPAS: usize = 512;
const COMPROBAR_S: f64 = 2.0;
#[derive(Clone)]
struct Viva {
    id: CapaId,
    padre: Option<CapaId>,
    plano: Rc<Plano>,
    curvas: [Option<Curva>; PROPIEDADES.len()],
    pintada: Option<pintura::TransicionPintada>,
}
impl Viva {
    fn muestra(&self, i: usize, t: Instante) -> (f32, f32) {
        match &self.curvas[i] {
            Some(c) => animacion::muestra(c, t),
            None => (self.plano.valores[i], 0.0),
        }
    }
    fn animar(
        &mut self,
        i: usize,
        config: &Transicion,
        ahora: Instante,
        extremos: (f32, f32),
        velocidad: Option<f32>,
        lote: &mut Lote,
    ) -> Result<(), ErrorModelo> {
        let topes = TOPES[i];
        let desde = extremos.0.clamp(topes.0, topes.1);
        let hasta = extremos.1.clamp(topes.0, topes.1);
        let mut curva = animacion::transicion(config, ahora, desde, hasta, velocidad)
            .map_err(|e| ErrorModelo::animacion(&self.plano.puntero, e))?;
        // Empalmar la velocidad puede sacar una opacidad de 0..1 o dejar un largo
        // negativo: sin ella.
        if !animacion::cabe(&curva, topes) {
            curva = animacion::transicion(config, ahora, desde, hasta, None)
                .map_err(|e| ErrorModelo::animacion(&self.plano.puntero, e))?;
        }
        self.curva(i, curva, lote);
        Ok(())
    }
    /// Un bucle que arranca desde donde está la capa.
    fn repetir(
        &mut self,
        i: usize,
        valores: &[f32],
        duracion: f64,
        ahora: Instante,
        lote: &mut Lote,
    ) -> Result<(), ErrorModelo> {
        let (actual, velocidad) = self.muestra(i, ahora);
        let error = |p: &str, e| ErrorModelo::animacion(p, e);
        let mut curva = animacion::bucle_desde(valores, duracion, ahora, actual, velocidad)
            .map_err(|e| error(&self.plano.puntero, e))?;
        let topes = TOPES[i];
        if !animacion::cabe(&curva, topes) {
            let actual = actual.clamp(topes.0, topes.1);
            curva = animacion::bucle_desde(valores, duracion, ahora, actual, 0.0)
                .map_err(|e| error(&self.plano.puntero, e))?;
        }
        self.curva(i, curva, lote);
        Ok(())
    }
    fn curva(&mut self, i: usize, curva: Curva, lote: &mut Lote) {
        self.curvas[i] = Some(curva.clone());
        lote.operaciones.push(Operacion::Animar {
            id: self.id,
            propiedad: PROPIEDADES[i],
            curva,
        });
    }
    fn modificar(
        &mut self,
        plano: &Rc<Plano>,
        ahora: Instante,
        lote: &mut Lote,
    ) -> Result<(), ErrorModelo> {
        let movimiento = self.plano.rect.y.partial_cmp(&plano.rect.y)
            != Some(std::cmp::Ordering::Equal)
            && plano.movimiento.is_some();
        if self.plano.rect != plano.rect {
            lote.operaciones.push(Operacion::Colocar {
                id: self.id,
                rect: plano.rect,
            });
        }
        if let Some(radios) = plano
            .recorte
            .filter(|_| self.plano.recorte != plano.recorte)
        {
            let id = self.id;
            lote.operaciones.push(Operacion::Recortar { id, radios });
        }
        if movimiento && let Some(t) = &plano.movimiento {
            let (actual, velocidad) = self.muestra(2, ahora);
            let desde = actual + self.plano.rect.y - plano.rect.y;
            self.animar(
                2,
                t,
                ahora,
                (desde, plano.valores[2]),
                Some(velocidad),
                lote,
            )?;
        }
        if !Arc::ptr_eq(&self.plano.dibujos, &plano.dibujos) && self.plano.dibujos != plano.dibujos
        {
            self.pintada =
                pintura::TransicionPintada::nueva(&self.plano, plano, ahora, self.pintada.as_ref())
                    .map_err(|e| ErrorModelo::animacion(&plano.puntero, e))?;
            if self.pintada.is_none() {
                lote.operaciones.push(Operacion::Pintar {
                    id: self.id,
                    dibujos: plano.dibujos.to_vec(),
                });
            }
        }
        self.propiedades(plano, ahora, movimiento, lote)?;
        self.plano = plano.clone();
        Ok(())
    }
    fn visibilidad(
        &mut self,
        plano: &Plano,
        ahora: Instante,
        lote: &mut Lote,
    ) -> Result<[bool; PROPIEDADES.len()], ErrorModelo> {
        let mut tocadas = [false; PROPIEDADES.len()];
        if self.plano.visible == plano.visible {
            return Ok(tocadas);
        }
        let entrada = plano.entrada.as_deref();
        let salida = plano.salida.as_deref();
        let aparicion = if plano.visible { entrada } else { salida };
        for (i, tocada) in tocadas.iter_mut().enumerate() {
            let por_salida = salida.is_some_and(|a| a.valores[i].is_some());
            let por_entrada = entrada.is_some_and(|a| a.valores[i].is_some());
            if i != 0 && !por_salida && (!plano.visible || !por_entrada) {
                continue;
            }
            let config = aparicion.map_or(Transicion::PREDETERMINADA, |a| a.transicion);
            let (actual, velocidad) = self.muestra(i, ahora);
            let destino = if plano.visible {
                plano.valores[i]
            } else {
                salida
                    .and_then(|a| a.valores[i])
                    .unwrap_or(plano.valores[i])
            };
            // En reposo (salida terminada o capa creada oculta) la entrada parte de
            // `entrada.desde`; si una salida sigue en marcha, del valor real.
            let en_reposo = !self.activa(i, ahora);
            let desde = if plano.visible && en_reposo {
                entrada.and_then(|a| a.valores[i]).unwrap_or(actual)
            } else {
                actual
            };
            // Solo se empalma la velocidad de una animación en marcha: desde el reposo,
            // forzar velocidad 0 deforma la curva (la opacidad bajaba de 0).
            let velocidad = (!en_reposo).then_some(velocidad);
            if plano.visible
                && let Some(b) = plano.bucle.as_ref().filter(|b| b.propiedad == i)
            {
                let con = |desde, velocidad| {
                    animacion::bucle_con_entrada(
                        &config, &b.valores, b.duracion, ahora, desde, velocidad,
                    )
                    .map_err(|e| ErrorModelo::animacion(&plano.puntero, e))
                };
                let mut curva = con(desde, velocidad.unwrap_or(0.0))?;
                let topes = TOPES[i];
                if !animacion::cabe(&curva, topes) {
                    curva = con(desde.clamp(topes.0, topes.1), 0.0)?;
                }
                self.curva(i, curva, lote);
            } else {
                self.animar(i, &config, ahora, (desde, destino), velocidad, lote)?;
            }
            *tocada = true;
        }
        Ok(tocadas)
    }
    fn propiedades(
        &mut self,
        plano: &Plano,
        ahora: Instante,
        movimiento: bool,
        lote: &mut Lote,
    ) -> Result<(), ErrorModelo> {
        let tocadas = self.visibilidad(plano, ahora, lote)?;
        for (i, tocada) in tocadas.iter().enumerate() {
            if *tocada || (i == 2 && movimiento) {
                continue;
            }
            let antes = self.plano.bucle.as_ref().filter(|b| b.propiedad == i);
            let despues = plano.bucle.as_ref().filter(|b| b.propiedad == i);
            let cambio = antes != despues;
            if self.plano.valores[i].partial_cmp(&plano.valores[i])
                == Some(std::cmp::Ordering::Equal)
                && !cambio
            {
                continue;
            }
            let (actual, velocidad) = self.muestra(i, ahora);
            if let Some(b) = despues {
                self.repetir(i, &b.valores, b.duracion, ahora, lote)?;
            } else if let Some(t) =
                plano.transiciones.compuestas[i].or(if cambio || self.activa(i, ahora) {
                    Some(Transicion::PREDETERMINADA)
                } else {
                    None
                })
            {
                let velocidad = self.activa(i, ahora).then_some(velocidad);
                self.animar(i, &t, ahora, (actual, plano.valores[i]), velocidad, lote)?;
            } else {
                self.curvas[i] = None;
                lote.operaciones.push(Operacion::Fijar {
                    id: self.id,
                    propiedad: PROPIEDADES[i],
                    valor: plano.valores[i],
                });
            }
        }
        Ok(())
    }
    fn activa(&self, i: usize, t: Instante) -> bool {
        self.curvas[i]
            .as_ref()
            .is_some_and(|c| c.repetir.is_some() || t.0 < c.inicio.0 + c.fin)
    }
}
#[derive(Clone)]
struct Fantasma {
    vivas: Vec<Viva>,
    raiz: CapaId,
    fin: Instante,
    recuperable: bool,
}
/// No se copia con la escena: la copia la rehace si le hace falta.
#[derive(Default)]
struct Maquetada(Option<Maqueta>);
impl Clone for Maquetada {
    fn clone(&self) -> Self {
        Self(None)
    }
}
#[derive(Clone)]
pub struct Escena {
    programa: Programa,
    /// El último modelo aplicado.
    modelo: Option<Rc<Value>>,
    /// El árbol de `modelo`. Sin él (tras un error o al cambiar de receta o de
    /// sistema) la siguiente foto se hace de cero.
    maqueta: Maquetada,
    /// Los planos aplicados, de abajo arriba.
    planos: Vec<Rc<Plano>>,
    vivas: BTreeMap<Clave, Rc<Viva>>,
    fantasmas: Vec<Fantasma>,
    siguiente: u32,
    ultimo: Instante,
    /// Última vez que un lote llegó a la gráfica.
    comprobada: f64,
    ordenes: BTreeMap<Option<CapaId>, Vec<CapaId>>,
}
impl Escena {
    /// Solo acepta programas opacos producidos por `receta::cargar`.
    pub fn nueva(programa: Programa) -> Self {
        Self {
            programa,
            modelo: None,
            maqueta: Maquetada(None),
            planos: Vec::new(),
            vivas: BTreeMap::new(),
            fantasmas: Vec::new(),
            siguiente: 1,
            ultimo: Instante(0.0),
            comprobada: 0.0,
            ordenes: BTreeMap::new(),
        }
    }
    /// Quita todo lo vivo: para cambiar de receta sin cambiar de ventana.
    pub fn quitar_todo(&self) -> Lote {
        let salientes = self.fantasmas.iter().flat_map(|f| &f.vivas);
        Lote {
            operaciones: self
                .vivas
                .values()
                .map(Rc::as_ref)
                .chain(salientes)
                .filter(|v| v.padre.is_none())
                .map(|v| Operacion::Quitar { id: v.id })
                .collect(),
        }
    }
    pub fn actualizar(
        &mut self,
        modelo: &Value,
        ahora: Instante,
        medidor: &dyn Medidor,
    ) -> Result<Lote, ErrorModelo> {
        instante(ahora)?;
        if self.modelo.as_deref() == Some(modelo) {
            let mut lote = self.avanzar(ahora)?;
            self.vigilar(ahora, &mut lote);
            return Ok(lote);
        }
        let previa = self.maqueta.0.take().zip(self.modelo.as_deref());
        let maqueta = Maqueta::al_dia(previa, &self.programa, modelo, medidor)?;
        // La copia transaccional comparte programa, modelo y capas mediante referencias contadas.
        let mut siguiente = self.clone();
        let mut lote = Lote::default();
        siguiente.purgar(ahora, &mut lote);
        if siguiente.mismas_capas(&maqueta.planos) {
            siguiente.modificar_capas(&maqueta.planos, ahora, &mut lote)?;
        } else {
            siguiente.hacer_sitio(&maqueta.planos, &mut lote)?;
            siguiente.aplicar(&maqueta.planos, ahora, &mut lote)?;
        }
        siguiente.pintar(ahora, &mut lote)?;
        if !lote.operaciones.is_empty() {
            siguiente.comprobada = ahora.0;
        }
        siguiente.ultimo = ahora;
        siguiente.maqueta.0 = Some(maqueta);
        *self = siguiente;
        match &mut self.modelo {
            Some(viejo) => copiar_cambios(Rc::make_mut(viejo), modelo),
            nada => *nada = Some(Rc::new(modelo.clone())),
        }
        Ok(lote)
    }
    /// Las mismas capas, en el mismo orden y sin ninguna que pueda volver.
    fn mismas_capas(&self, planos: &[Rc<Plano>]) -> bool {
        self.planos.len() == planos.len()
            && self.fantasmas.iter().all(|f| !f.recuperable)
            && self
                .planos
                .iter()
                .zip(planos)
                .all(|(a, b)| a.clave == b.clave)
    }
    /// Solo toca las que han cambiado.
    fn modificar_capas(
        &mut self,
        planos: &[Rc<Plano>],
        ahora: Instante,
        lote: &mut Lote,
    ) -> Result<(), ErrorModelo> {
        for (antes, plano) in self.planos.iter_mut().zip(planos) {
            if !Rc::ptr_eq(antes, plano)
                && let Some(viva) = self.vivas.get_mut(&plano.clave)
            {
                Rc::make_mut(viva).modificar(plano, ahora, lote)?;
                *antes = plano.clone();
            }
        }
        Ok(())
    }
    fn hacer_sitio(&mut self, planos: &[Rc<Plano>], lote: &mut Lote) -> Result<(), ErrorModelo> {
        let nuevas = planos
            .iter()
            .filter(|p| {
                !self.vivas.contains_key(&p.clave)
                    && !self
                        .fantasmas
                        .iter()
                        .any(|f| f.recuperable && f.vivas.iter().any(|v| v.plano.clave == p.clave))
            })
            .count();
        // En el tope, lo que se está yendo se va ya.
        if self.limite(nuevas).is_err() {
            for grupo in std::mem::take(&mut self.fantasmas) {
                self.destruir(&grupo, lote);
            }
        }
        self.limite(
            planos
                .iter()
                .filter(|p| !self.vivas.contains_key(&p.clave))
                .count(),
        )
    }
    fn limite(&self, nuevas: usize) -> Result<(), ErrorModelo> {
        let existentes =
            self.vivas.len() + self.fantasmas.iter().map(|f| f.vivas.len()).sum::<usize>();
        if existentes + nuevas > MAX_CAPAS
            || u32::try_from(nuevas)
                .ok()
                .and_then(|n| self.siguiente.checked_add(n))
                .is_none()
        {
            Err(ErrorModelo::limite("/capas"))
        } else {
            Ok(())
        }
    }
    fn aplicar(
        &mut self,
        planos: &[Rc<Plano>],
        ahora: Instante,
        lote: &mut Lote,
    ) -> Result<(), ErrorModelo> {
        let mut anteriores = std::mem::take(&mut self.vivas);
        self.recuperar(planos, &mut anteriores)?;
        let mut deseadas = BTreeMap::<Option<CapaId>, Vec<CapaId>>::new();
        for plano in planos {
            let clave = plano.clave.clone();
            let viva = if let Some(mut v) = anteriores.remove(&clave) {
                if !Rc::ptr_eq(&v.plano, plano) {
                    Rc::make_mut(&mut v).modificar(plano, ahora, lote)?;
                }
                v
            } else {
                Rc::new(self.crear(plano, ahora, lote)?)
            };
            deseadas.entry(viva.padre).or_default().push(viva.id);
            self.vivas.insert(clave, viva);
        }
        let sobran = anteriores.into_values().map(Rc::unwrap_or_clone).collect();
        self.retirar(sobran, ahora, lote)?;
        self.ordenar(&deseadas, lote);
        self.planos = planos.to_vec();
        Ok(())
    }
    fn crear(
        &mut self,
        plano: &Rc<Plano>,
        ahora: Instante,
        lote: &mut Lote,
    ) -> Result<Viva, ErrorModelo> {
        let padre = match &plano.padre {
            None => None,
            Some(p) => Some(
                self.vivas
                    .get(p)
                    .ok_or_else(|| {
                        ErrorModelo::nueva(
                            &plano.puntero,
                            CausaModelo::Jerarquia,
                            "Falta la capa padre del programa compilado.",
                        )
                    })?
                    .id,
            ),
        };
        let hermanas = self.ordenes.entry(padre).or_default();
        let orden =
            u32::try_from(hermanas.len()).map_err(|_| ErrorModelo::limite(&plano.puntero))?;
        let id = CapaId(self.siguiente);
        self.siguiente = self
            .siguiente
            .checked_add(1)
            .ok_or_else(|| ErrorModelo::limite("/capas"))?;
        hermanas.push(id);
        lote.operaciones.push(Operacion::Crear { id, padre, orden });
        lote.operaciones.push(Operacion::Colocar {
            id,
            rect: plano.rect,
        });
        if let Some(radios) = plano.recorte {
            lote.operaciones.push(Operacion::Recortar { id, radios });
        }
        if !plano.dibujos.is_empty() {
            lote.operaciones.push(Operacion::Pintar {
                id,
                dibujos: plano.dibujos.to_vec(),
            });
        }
        let mut viva = Viva {
            id,
            padre,
            plano: plano.clone(),
            curvas: std::array::from_fn(|_| None),
            pintada: None,
        };
        for (i, defecto) in REPOSO.iter().enumerate() {
            if viva.plano.valores[i].partial_cmp(defecto) != Some(std::cmp::Ordering::Equal) {
                lote.operaciones.push(Operacion::Fijar {
                    id,
                    propiedad: PROPIEDADES[i],
                    valor: viva.plano.valores[i],
                });
            }
        }
        if viva.plano.visible
            && let Some(a) = viva.plano.entrada.clone()
        {
            for (i, desde) in a.valores.iter().enumerate() {
                if let Some(desde) = desde {
                    let hasta = viva.plano.valores[i];
                    viva.animar(i, &a.transicion, ahora, (*desde, hasta), None, lote)?;
                }
            }
        }
        if let Some(b) = viva.plano.bucle.clone() {
            viva.repetir(b.propiedad, &b.valores, b.duracion, ahora, lote)?;
        }
        Ok(viva)
    }
    fn recuperar(
        &mut self,
        planos: &[Rc<Plano>],
        anteriores: &mut BTreeMap<Clave, Rc<Viva>>,
    ) -> Result<(), ErrorModelo> {
        let mut padres = anteriores.values().map(|v| v.id).collect::<BTreeSet<_>>();
        for grupo in std::mem::take(&mut self.fantasmas) {
            if !grupo.recuperable {
                self.fantasmas.push(grupo);
                continue;
            }
            let mut resto = Vec::new();
            for mut viva in grupo.vivas {
                if planos.iter().any(|p| p.clave == viva.plano.clave)
                    && viva.padre.is_none_or(|p| padres.contains(&p))
                {
                    let plano = Rc::make_mut(&mut viva.plano);
                    plano.visible = false;
                    for (i, c) in viva.curvas.iter().enumerate() {
                        if let Some(c) = c {
                            plano.valores[i] = c.final_;
                        }
                    }
                    padres.insert(viva.id);
                    anteriores.insert(viva.plano.clave.clone(), Rc::new(viva));
                } else {
                    resto.push(viva);
                }
            }
            for mut nuevo in agrupar(resto, grupo.fin, true)? {
                nuevo.fin = grupo.fin;
                self.fantasmas.push(nuevo);
            }
        }
        Ok(())
    }
    fn retirar(
        &mut self,
        vivas: Vec<Viva>,
        ahora: Instante,
        lote: &mut Lote,
    ) -> Result<(), ErrorModelo> {
        for mut grupo in agrupar(vivas, ahora, true)? {
            for viva in &mut grupo.vivas {
                if let Some(salida) = viva.plano.salida.clone() {
                    for (i, hasta) in salida.valores.iter().enumerate() {
                        if let Some(hasta) = hasta {
                            let (desde, velocidad) = viva.muestra(i, ahora);
                            viva.animar(
                                i,
                                &salida.transicion,
                                ahora,
                                (desde, *hasta),
                                Some(velocidad),
                                lote,
                            )?;
                            if let Some(c) = &viva.curvas[i] {
                                grupo.fin.0 = grupo.fin.0.max(ahora.0 + c.fin);
                            }
                        }
                    }
                }
            }
            if grupo.fin > ahora {
                self.fantasmas.push(grupo);
            } else {
                self.destruir(&grupo, lote);
            }
        }
        Ok(())
    }
    fn destruir(&mut self, grupo: &Fantasma, lote: &mut Lote) {
        lote.operaciones.push(Operacion::Quitar { id: grupo.raiz });
        let ids = grupo.vivas.iter().map(|v| v.id).collect::<BTreeSet<_>>();
        self.ordenes.retain(|p, hijos| {
            if p.is_some_and(|p| ids.contains(&p)) {
                return false;
            }
            hijos.retain(|id| !ids.contains(id));
            !hijos.is_empty()
        });
    }
    fn purgar(&mut self, ahora: Instante, lote: &mut Lote) {
        for grupo in std::mem::take(&mut self.fantasmas) {
            if grupo.fin <= ahora {
                self.destruir(&grupo, lote);
            } else {
                self.fantasmas.push(grupo);
            }
        }
    }
    fn pintar(&mut self, ahora: Instante, lote: &mut Lote) -> Result<(), ErrorModelo> {
        for viva in self.vivas.values_mut() {
            if viva.pintada.is_none() {
                continue;
            }
            let viva = Rc::make_mut(viva);
            if let Some(p) = &viva.pintada {
                let dibujos = p
                    .dibujos(ahora)
                    .map_err(|e| ErrorModelo::animacion(&viva.plano.puntero, e))?;
                lote.operaciones.push(Operacion::Pintar {
                    id: viva.id,
                    dibujos,
                });
                if p.fin() <= ahora {
                    viva.pintada = None;
                }
            }
        }
        Ok(())
    }
    pub fn avanzar(&mut self, ahora: Instante) -> Result<Lote, ErrorModelo> {
        instante(ahora)?;
        let maqueta = self.maqueta.0.take();
        let mut siguiente = self.clone();
        siguiente.maqueta.0 = maqueta;
        let mut lote = Lote::default();
        siguiente.purgar(ahora, &mut lote);
        siguiente.pintar(ahora, &mut lote)?;
        if !lote.operaciones.is_empty() {
            siguiente.comprobada = ahora.0;
        }
        siguiente.ultimo = ahora;
        *self = siguiente;
        Ok(lote)
    }
    /// Con la tabla quieta nadie toca la gráfica: si hace tiempo del último
    /// lote, el mismo modelo pide mirarla.
    fn vigilar(&mut self, ahora: Instante, lote: &mut Lote) {
        if lote.operaciones.is_empty() && ahora.0 - self.comprobada > COMPROBAR_S {
            lote.operaciones.push(Operacion::Comprobar);
        }
        if !lote.operaciones.is_empty() {
            self.comprobada = ahora.0;
        }
    }
    /// Solo las transiciones pintadas requieren un reloj de refresco.
    pub fn requiere_refresco(&self) -> bool {
        self.vivas.values().any(|v| v.pintada.is_some())
    }
    /// El anfitrión sincroniza este trabajo con SU siguiente fotograma; no hay frecuencia fija.
    pub fn proximo_fotograma(&self) -> Option<Instante> {
        if self.requiere_refresco() {
            Some(self.ultimo)
        } else {
            self.fantasmas
                .iter()
                .map(|f| f.fin)
                .min_by(|a, b| a.0.total_cmp(&b.0))
        }
    }
    pub fn cambiar_receta(
        &mut self,
        programa: Programa,
        ahora: Instante,
        medidor: &dyn Medidor,
    ) -> Result<Lote, ErrorModelo> {
        instante(ahora)?;
        let programa = self
            .programa
            .con_receta(programa)
            .map_err(|e| ErrorModelo::diseno(&e))?;
        self.cambiar(programa, ahora, medidor)
    }
    pub fn cambiar_sistema(
        &mut self,
        sistema: Sistema,
        ahora: Instante,
        medidor: &dyn Medidor,
    ) -> Result<Lote, ErrorModelo> {
        instante(ahora)?;
        let programa = self
            .programa
            .con_sistema(sistema)
            .map_err(|e| ErrorModelo::diseno(&e))?;
        self.cambiar(programa, ahora, medidor)
    }
    fn cambiar(
        &mut self,
        programa: Programa,
        ahora: Instante,
        medidor: &dyn Medidor,
    ) -> Result<Lote, ErrorModelo> {
        let Some(modelo) = &self.modelo else {
            self.programa = programa;
            self.ultimo = ahora;
            return Ok(Lote::default());
        };
        let maqueta = Maqueta::al_dia(None, &programa, modelo, medidor)?;
        let mut siguiente = self.clone();
        let mut lote = Lote::default();
        siguiente.purgar(ahora, &mut lote);
        siguiente.limite(maqueta.planos.len())?;
        siguiente.programa = programa;
        siguiente.fundir(&maqueta.planos, ahora, &mut lote)?;
        siguiente.maqueta.0 = Some(maqueta);
        siguiente.pintar(ahora, &mut lote)?;
        if !lote.operaciones.is_empty() {
            siguiente.comprobada = ahora.0;
        }
        siguiente.ultimo = ahora;
        *self = siguiente;
        Ok(lote)
    }
    fn fundir(
        &mut self,
        planos: &[Rc<Plano>],
        ahora: Instante,
        lote: &mut Lote,
    ) -> Result<(), ErrorModelo> {
        let mut anteriores = std::mem::take(&mut self.vivas)
            .into_values()
            .map(Rc::unwrap_or_clone)
            .collect::<Vec<_>>();
        for grupo in std::mem::take(&mut self.fantasmas) {
            anteriores.extend(grupo.vivas);
        }
        for mut grupo in agrupar(anteriores, ahora, false)? {
            let raiz = grupo.vivas.first_mut().ok_or_else(|| {
                ErrorModelo::nueva("/raiz", CausaModelo::Jerarquia, "Grupo fantasma sin raíz.")
            })?;
            let (desde, velocidad) = raiz.muestra(0, ahora);
            raiz.animar(
                0,
                &self.programa.datos.cambio_sistema,
                ahora,
                (desde, 0.0),
                Some(velocidad),
                lote,
            )?;
            grupo.fin = match &raiz.curvas[0] {
                Some(c) => Instante(ahora.0 + c.fin),
                None => {
                    return Err(ErrorModelo::nueva(
                        "/raiz",
                        CausaModelo::Jerarquia,
                        "Fundido sin curva de raíz.",
                    ));
                }
            };
            self.fantasmas.push(grupo);
        }
        self.aplicar(planos, ahora, lote)?;
        for viva in self.vivas.values_mut().filter(|v| v.padre.is_none()) {
            let destino = viva.plano.valores[0];
            Rc::make_mut(viva).animar(
                0,
                &self.programa.datos.cambio_sistema,
                ahora,
                (0.0, destino),
                None,
                lote,
            )?;
        }
        Ok(())
    }
    fn ordenar(&mut self, deseadas: &BTreeMap<Option<CapaId>, Vec<CapaId>>, lote: &mut Lote) {
        let fantasmas = self
            .fantasmas
            .iter()
            .flat_map(|f| f.vivas.iter().map(|v| v.id))
            .collect::<BTreeSet<_>>();
        for (padre, actuales) in &mut self.ordenes {
            let vivas = deseadas.get(padre).map_or(&[][..], Vec::as_slice);
            let mut iterador = vivas.iter();
            let mut orden = Vec::new();
            for id in actuales.iter() {
                if fantasmas.contains(id) {
                    orden.push(*id);
                } else if let Some(nuevo) = iterador.next() {
                    orden.push(*nuevo);
                }
            }
            orden.extend(iterador.copied());
            if *actuales != orden {
                lote.operaciones.push(Operacion::Ordenar {
                    padre: *padre,
                    hijos: orden.clone(),
                });
                *actuales = orden;
            }
        }
    }
    pub fn valor(
        &self,
        capa: CapaId,
        propiedad: Propiedad,
        ahora: Instante,
    ) -> Result<f32, ErrorModelo> {
        instante(ahora)?;
        let viva = self
            .vivas
            .values()
            .map(Rc::as_ref)
            .chain(self.fantasmas.iter().flat_map(|f| f.vivas.iter()))
            .find(|v| v.id == capa)
            .ok_or_else(|| {
                ErrorModelo::nueva("/capas", CausaModelo::Capa, "La capa ya no existe.")
            })?;
        Ok(viva.muestra(indice_propiedad(propiedad), ahora).0)
    }
}
#[cfg(test)]
impl Escena {
    /// Lo que se conserva de una foto a otra tiene que ser lo mismo que sale de
    /// hacer la última de cero.
    pub(crate) fn comprobar(&self, modelo: &Value, medidor: &dyn Medidor) {
        assert_eq!(self.modelo.as_deref(), Some(modelo), "el modelo guardado");
        let conservada = self.maqueta.0.as_ref().expect("maqueta");
        let cero = Maqueta::al_dia(None, &self.programa, modelo, medidor).expect("de cero");
        for (a, b) in conservada.planos.iter().zip(&cero.planos) {
            assert_eq!(a, b, "{}: dato viejo", b.puntero);
        }
        assert_eq!(conservada.planos.len(), cero.planos.len(), "capas");
        assert_eq!(conservada.nodos(), cero.nodos(), "nodos sin soltar");
        assert_eq!(self.planos, cero.planos, "lo aplicado");
        assert_eq!(self.vivas.len(), cero.planos.len(), "capas vivas");
        for p in &cero.planos {
            assert_eq!(self.vivas[&p.clave].plano, *p, "{}", p.puntero);
        }
    }
}
/// Deja `viejo` igual que `nuevo` copiando solo lo que cambia.
fn copiar_cambios(viejo: &mut Value, nuevo: &Value) {
    match (viejo, nuevo) {
        (Value::Object(a), Value::Object(b)) if a.len() == b.len() => {
            let mismas = a.iter_mut().zip(b).all(|((k, a), (otra, b))| {
                copiar_cambios(a, b);
                k == otra
            });
            if !mismas {
                a.clone_from(b);
            }
        }
        (Value::Array(a), Value::Array(b)) => {
            a.truncate(b.len());
            for (a, b) in a.iter_mut().zip(b) {
                copiar_cambios(a, b);
            }
            a.extend_from_slice(&b[a.len()..]);
        }
        (viejo, nuevo) => {
            if viejo != nuevo {
                viejo.clone_from(nuevo);
            }
        }
    }
}
fn agrupar(
    vivas: Vec<Viva>,
    fin: Instante,
    recuperable: bool,
) -> Result<Vec<Fantasma>, ErrorModelo> {
    let mut por_id = vivas
        .into_iter()
        .map(|v| (v.id, v))
        .collect::<BTreeMap<_, _>>();
    let raices = por_id
        .values()
        .filter(|v| v.padre.is_none_or(|p| !por_id.contains_key(&p)))
        .map(|v| v.id)
        .collect::<Vec<_>>();
    let mut grupos = Vec::new();
    for raiz in raices {
        let mut pendientes = vec![raiz];
        let mut vivas = Vec::new();
        while let Some(id) = pendientes.pop() {
            let viva = por_id.remove(&id).ok_or_else(|| {
                ErrorModelo::nueva(
                    "/capas",
                    CausaModelo::Jerarquia,
                    "Capa duplicada al formar un árbol.",
                )
            })?;
            let hijos = por_id
                .values()
                .filter(|v| v.padre == Some(id))
                .map(|v| v.id)
                .collect::<Vec<_>>();
            pendientes.extend(hijos.into_iter().rev());
            vivas.push(viva);
        }
        grupos.push(Fantasma {
            vivas,
            raiz,
            fin,
            recuperable,
        });
    }
    if !por_id.is_empty() {
        return Err(ErrorModelo::nueva(
            "/capas",
            CausaModelo::Jerarquia,
            "La jerarquía contiene un ciclo.",
        ));
    }
    Ok(grupos)
}
