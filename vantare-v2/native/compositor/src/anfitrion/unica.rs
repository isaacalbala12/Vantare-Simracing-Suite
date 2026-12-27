//! `--obs`: todos los widgets en una sola superficie, la ventana que captura
//! OBS. Cada uno cree tener la suya: sus capas cuelgan de una raíz propia,
//! colocada en su sitio, con sus números traducidos para que no choquen.
use std::cell::RefCell;
use std::collections::{BTreeMap, HashMap};
use std::rc::Rc;

use vantare_ipc::layout::Layout;

use super::lienzo::{Superficie, Taller};
use crate::datos::disposicion::{Monitor, Sitio};
use crate::escena::capas::{CapaId, Dibujo, Lote, Operacion, Propiedad, Rect};
use crate::plataforma::{Error, Resultado, Texto};

/// El monitor del juego, con la regla de Studio (`chooseMonitor`): el del
/// primer overlay visible que caiga en alguno; si no, el principal, que es el
/// primero de la lista.
pub fn monitor_del_juego(layout: &Layout, monitores: &[Monitor]) -> Option<Monitor> {
    let dentro = |x: f32, y: f32| {
        monitores.iter().find(|m| {
            let (x, y) = (x * m.escala, y * m.escala);
            x >= m.x as f32
                && y >= m.y as f32
                && x < (m.x + m.ancho) as f32
                && y < (m.y + m.alto) as f32
        })
    };
    layout
        .instances
        .iter()
        .filter(|i| i.visible)
        .find_map(|i| dentro(i.x, i.y))
        .or_else(|| monitores.first())
        .copied()
}

fn entera(m: Monitor) -> Sitio {
    Sitio {
        x: m.x,
        y: m.y,
        ancho: m.ancho,
        alto: m.alto,
        zoom: 1.0,
    }
}

/// Dónde va la raíz de un widget, en los DIP de la ventana común.
fn en_ventana(sitio: Sitio, monitor: Monitor) -> Rect {
    let dip = |v: i32| v as f32 / monitor.escala;
    Rect {
        x: dip(sitio.x - monitor.x),
        y: dip(sitio.y - monitor.y),
        ancho: dip(sitio.ancho),
        alto: dip(sitio.alto),
    }
}

struct Comun<T: Taller> {
    taller: T,
    ventana: Option<T::Superficie>,
    /// Cambia con cada ventana: las raíces de una anterior ya no existen.
    generacion: u64,
    monitor: Option<Monitor>,
    /// Las raíces vivas y el sitio de cada una.
    raices: BTreeMap<CapaId, Sitio>,
    ultima: u32,
}

impl<T: Taller> Comun<T> {
    fn numero(&mut self) -> CapaId {
        self.ultima += 1;
        CapaId(self.ultima)
    }

    /// La ventana que haya; sin ninguna, o inservible, otra.
    fn abrir_ventana(&mut self) -> Resultado<()> {
        if self.ventana.as_ref().is_some_and(|v| !v.invalida()) {
            return Ok(());
        }
        let monitor = self.monitor.ok_or(Error::Entrada("Sin monitores"))?;
        // Primero se cierra la vieja: OBS no debe ver dos.
        self.ventana = None;
        self.raices.clear();
        self.ventana = Some(self.taller.abrir(entera(monitor), true)?);
        self.generacion += 1;
        Ok(())
    }

    fn aplicar(&mut self, operaciones: Vec<Operacion>) -> Resultado<()> {
        self.ventana
            .as_mut()
            .ok_or(Error::PlataformaInvalida)?
            .aplicar(&Lote { operaciones })
    }
}

/// El taller de la ventana única.
pub struct Unica<T: Taller>(Rc<RefCell<Comun<T>>>);

impl<T: Taller> Unica<T> {
    pub fn nueva(taller: T) -> Self {
        Self(Rc::new(RefCell::new(Comun {
            taller,
            ventana: None,
            generacion: 0,
            monitor: None,
            raices: BTreeMap::new(),
            ultima: 0,
        })))
    }

    #[cfg(test)]
    pub fn con_taller<R>(&self, mirar: impl FnOnce(&mut T) -> R) -> R {
        mirar(&mut self.0.borrow_mut().taller)
    }
}

impl<T: Taller> Taller for Unica<T> {
    type Superficie = Hueco<T>;

    /// La ventana existe aunque no haya ningún widget: es la que se elige en OBS.
    fn disponer(&mut self, layout: &Layout, monitores: &[Monitor]) -> Resultado<()> {
        let comun = &mut *self.0.borrow_mut();
        let Some(monitor) = monitor_del_juego(layout, monitores) else {
            return Ok(());
        };
        let antes = comun.monitor.replace(monitor);
        if comun.ventana.is_none() || antes.is_none() {
            return comun.abrir_ventana();
        }
        if antes == Some(monitor) {
            return Ok(());
        }
        let raices: Vec<_> = comun
            .raices
            .iter()
            .map(|(&id, &sitio)| Operacion::Colocar {
                id,
                rect: en_ventana(sitio, monitor),
            })
            .collect();
        if let Some(v) = &mut comun.ventana {
            v.recolocar(entera(monitor))?;
            v.actualizar_dpi()?;
        }
        if raices.is_empty() {
            return Ok(());
        }
        comun.aplicar(raices)
    }

    fn abrir(&mut self, sitio: Sitio, a_la_vista: bool) -> Resultado<Hueco<T>> {
        let mut comun = self.0.borrow_mut();
        comun.abrir_ventana()?;
        let raiz = comun.numero();
        let monitor = comun.monitor.ok_or(Error::Entrada("Sin monitores"))?;
        comun.aplicar(vec![
            Operacion::Crear {
                id: raiz,
                padre: None,
                orden: u32::MAX,
            },
            Operacion::Colocar {
                id: raiz,
                rect: en_ventana(sitio, monitor),
            },
            // Como su ventana en el juego: nada sale de su sitio.
            Operacion::Recortar {
                id: raiz,
                radios: [0.0; 4],
            },
            Operacion::Fijar {
                id: raiz,
                propiedad: Propiedad::Opacidad,
                valor: if a_la_vista { 1.0 } else { 0.0 },
            },
        ])?;
        comun.raices.insert(raiz, sitio);
        let texto = comun
            .ventana
            .as_ref()
            .ok_or(Error::PlataformaInvalida)?
            .texto_compartido();
        Ok(Hueco {
            generacion: comun.generacion,
            comun: self.0.clone(),
            texto,
            raiz,
            capas: HashMap::new(),
            a_la_vista,
            opacidad: std::cell::Cell::new(1.0),
        })
    }

    fn caducar(&mut self) {
        self.0.borrow_mut().taller.caducar();
    }
}

/// Lo de un widget dentro de la ventana común.
pub struct Hueco<T: Taller> {
    comun: Rc<RefCell<Comun<T>>>,
    generacion: u64,
    texto: Rc<Texto>,
    raiz: CapaId,
    /// El número que da el widget y el que tiene en la ventana.
    capas: HashMap<CapaId, CapaId>,
    a_la_vista: bool,
    opacidad: std::cell::Cell<f32>,
}

impl<T: Taller> Hueco<T> {
    fn viva(&self, comun: &Comun<T>) -> bool {
        comun.generacion == self.generacion && comun.ventana.as_ref().is_some_and(|v| !v.invalida())
    }

    fn traducir(&mut self, comun: &mut Comun<T>, op: &Operacion) -> Resultado<Operacion> {
        let mut op = op.clone();
        if let Operacion::Crear { id, .. } = &op {
            self.capas.insert(*id, comun.numero());
        }
        let (raiz, capas) = (self.raiz, &self.capas);
        let de = |id: &mut CapaId| -> Resultado<()> {
            *id = *capas.get(id).ok_or(Error::Capa(*id))?;
            Ok(())
        };
        // Lo que iba en la raíz de su ventana va en la raíz de su hueco.
        let bajo = |padre: &mut Option<CapaId>| -> Resultado<()> {
            match padre {
                Some(id) => de(id)?,
                None => *padre = Some(raiz),
            }
            Ok(())
        };
        match &mut op {
            Operacion::Comprobar => {}
            Operacion::Crear { id, padre, .. } => {
                de(id)?;
                bajo(padre)?;
            }
            Operacion::Pintar { id, dibujos } => {
                de(id)?;
                for dibujo in dibujos {
                    if let Dibujo::CapaD3d11 { efecto, .. } = dibujo {
                        efecto.entradas.iter_mut().try_for_each(de)?;
                    }
                }
            }
            Operacion::Colocar { id, .. }
            | Operacion::Recortar { id, .. }
            | Operacion::Fijar { id, .. }
            | Operacion::Animar { id, .. }
            | Operacion::Quitar { id } => de(id)?,
            Operacion::Ordenar { padre, hijos } => {
                bajo(padre)?;
                hijos.iter_mut().try_for_each(de)?;
            }
        }
        Ok(op)
    }

    /// Ocultar y la opacidad del usuario son, aquí, la opacidad de la raíz.
    fn fundir(&self) -> Resultado<()> {
        let mut comun = self.comun.borrow_mut();
        if !self.viva(&comun) {
            return Ok(());
        }
        comun.aplicar(vec![Operacion::Fijar {
            id: self.raiz,
            propiedad: Propiedad::Opacidad,
            valor: if self.a_la_vista {
                self.opacidad.get()
            } else {
                0.0
            },
        }])
    }
}

impl<T: Taller> Superficie for Hueco<T> {
    fn texto(&self) -> &Texto {
        &self.texto
    }

    fn texto_compartido(&self) -> Rc<Texto> {
        self.texto.clone()
    }

    fn aplicar(&mut self, lote: &Lote) -> Resultado<()> {
        let comun = self.comun.clone();
        let mut comun = comun.borrow_mut();
        if !self.viva(&comun) {
            return Err(Error::PlataformaInvalida);
        }
        let operaciones = lote
            .operaciones
            .iter()
            .map(|op| self.traducir(&mut comun, op))
            .collect::<Resultado<Vec<_>>>()?;
        comun.aplicar(operaciones)
    }

    fn invalida(&self) -> bool {
        !self.viva(&self.comun.borrow())
    }

    fn recolocar(&mut self, sitio: Sitio) -> Resultado<()> {
        let mut comun = self.comun.borrow_mut();
        if !self.viva(&comun) {
            return Err(Error::PlataformaInvalida);
        }
        let monitor = comun.monitor.ok_or(Error::Entrada("Sin monitores"))?;
        comun.raices.insert(self.raiz, sitio);
        comun.aplicar(vec![Operacion::Colocar {
            id: self.raiz,
            rect: en_ventana(sitio, monitor),
        }])
    }

    fn sitio_real(&self) -> Option<Sitio> {
        self.comun.borrow().raices.get(&self.raiz).copied()
    }

    /// La escala es la de la ventana común: la atiende `Unica::disponer`.
    fn actualizar_dpi(&mut self) -> Resultado<()> {
        Ok(())
    }

    fn ensenar(&mut self, a_la_vista: bool) -> Resultado<()> {
        if self.a_la_vista == a_la_vista {
            return Ok(());
        }
        self.a_la_vista = a_la_vista;
        self.fundir()
    }

    fn opacidad(&self, opacidad: f32) {
        self.opacidad.set(opacidad.clamp(0.0, 1.0));
        if let Err(e) = self.fundir() {
            eprintln!("opacidad: {e}");
        }
    }
}

impl<T: Taller> Drop for Hueco<T> {
    fn drop(&mut self) {
        let mut comun = self.comun.borrow_mut();
        if !self.viva(&comun) {
            return;
        }
        comun.raices.remove(&self.raiz);
        if let Err(e) = comun.aplicar(vec![Operacion::Quitar { id: self.raiz }]) {
            eprintln!("quitar un widget de la ventana: {e}");
        }
    }
}
