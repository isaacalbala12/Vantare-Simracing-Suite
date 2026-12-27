//! Una escena sobre una superficie: lo que no se puede pintar deja lo anterior.
use std::rc::Rc;

use serde_json::Value;
use vantare_ipc::layout::Layout;

use crate::datos::conducta::sin_movimiento;
use crate::datos::disposicion::{Monitor, Sitio};
use crate::escena::Escena;
use crate::escena::capas::{Instante, Lote};
use crate::plataforma::{Resultado, Texto, reloj};

/// La ventana de un widget. En las pruebas, un registro sin ventana.
pub trait Superficie {
    fn texto(&self) -> &Texto;
    /// El mismo, para quien reparte esta superficie entre varios.
    fn texto_compartido(&self) -> Rc<Texto>;
    fn aplicar(&mut self, lote: &Lote) -> Resultado<()>;
    /// Un fallo la dejó inservible: hay que abrir otra.
    fn invalida(&self) -> bool;
    fn recolocar(&mut self, sitio: Sitio) -> Resultado<()>;
    /// Dónde está de verdad.
    fn sitio_real(&self) -> Option<Sitio>;
    fn actualizar_dpi(&mut self) -> Resultado<()>;
    fn ensenar(&mut self, a_la_vista: bool) -> Resultado<()>;
    fn opacidad(&self, opacidad: f32);
}

/// Quien abre ventanas, todas sobre la misma gráfica.
pub trait Taller {
    type Superficie: Superficie;
    fn abrir(&mut self, sitio: Sitio, a_la_vista: bool) -> Resultado<Self::Superficie>;
    /// Ya no se confía en la gráfica: todos pasarán a otra.
    fn caducar(&mut self);
    /// Antes de colocar los puestos. Solo le importa a la ventana única.
    fn disponer(&mut self, _layout: &Layout, _monitores: &[Monitor]) -> Resultado<()> {
        Ok(())
    }
}

/// El modelo no se puede pintar (se conserva lo anterior) o la ventana se ha
/// perdido (se abre otra).
#[derive(Debug)]
pub enum Fallo {
    Modelo(String),
    Grafica(String),
}

pub fn grafica(e: impl std::fmt::Display) -> Fallo {
    Fallo::Grafica(e.to_string())
}

fn modelo_malo(e: impl std::fmt::Display) -> Fallo {
    Fallo::Modelo(e.to_string())
}

pub struct Lienzo<S> {
    pub superficie: S,
    escena: Escena,
    /// Movimiento reducido.
    pub reducido: bool,
}

impl<S: Superficie> Lienzo<S> {
    pub fn nuevo(superficie: S, escena: Escena, reducido: bool) -> Self {
        Self {
            superficie,
            escena,
            reducido,
        }
    }

    /// Solo cambia la ventana: nada se reconstruye.
    pub fn mover(&mut self, sitio: Sitio) -> Result<(), Fallo> {
        self.superficie.recolocar(sitio).map_err(grafica)
    }

    pub fn pantallas(&mut self) -> Result<(), Fallo> {
        self.superficie.actualizar_dpi().map_err(grafica)
    }

    /// Otros ajustes o tamaño: la escena nueva sustituye a la vieja en un solo
    /// lote, sobre la misma ventana. Si no se puede, sigue la vieja.
    pub fn rehacer(&mut self, sitio: Sitio, nueva: Escena, modelo: &Value) -> Result<(), Fallo> {
        let mut lote = self.escena.quitar_todo();
        let mut nueva = nueva;
        // Como si llevara un rato en pantalla: nada vuelve a «entrar».
        let antes = Instante(reloj().map_err(grafica)?.0 - 60.0);
        let entrante = nueva.actualizar(modelo, antes, self.superficie.texto());
        let entrante = entrante.map_err(|e| self.rechazo(e))?;
        lote.operaciones
            .extend(sin_movimiento(entrante).operaciones);
        self.mover(sitio)?;
        self.aplicar(lote)?;
        self.escena = nueva;
        Ok(())
    }

    pub fn pintar(&mut self, modelo: &Value) -> Result<(), Fallo> {
        let ahora = reloj().map_err(grafica)?;
        let antes = self.escena.clone();
        let lote = self
            .escena
            .actualizar(modelo, ahora, self.superficie.texto())
            .map_err(|e| self.rechazo(e))?;
        self.aplicar(lote).inspect_err(|_| self.escena = antes)
    }

    pub fn avanzar(&mut self, t: Instante) -> Result<(), Fallo> {
        let antes = self.escena.clone();
        let lote = self.escena.avanzar(t).map_err(|e| self.rechazo(e))?;
        self.aplicar(lote).inspect_err(|_| self.escena = antes)
    }

    pub fn requiere_refresco(&self) -> bool {
        self.escena.requiere_refresco()
    }

    /// El texto es de todos: un error de medida que se quedara dentro se lo
    /// llevaría el siguiente widget que pintara.
    fn rechazo(&self, e: impl std::fmt::Display) -> Fallo {
        match self.superficie.texto().tomar_error_medicion() {
            Some(medida) => modelo_malo(format!("{e}; {medida}")),
            None => modelo_malo(e),
        }
    }

    /// Un lote que la plataforma rechaza sin tocar nada es un modelo malo; si la
    /// deja inservible, es la gráfica.
    fn aplicar(&mut self, mut lote: Lote) -> Result<(), Fallo> {
        if let Some(e) = self.superficie.texto().tomar_error_medicion() {
            return Err(modelo_malo(e));
        }
        if self.reducido {
            lote = sin_movimiento(lote);
        }
        if lote.operaciones.is_empty() {
            return Ok(());
        }
        self.superficie.aplicar(&lote).map_err(|e| {
            if self.superficie.invalida() {
                grafica(e)
            } else {
                modelo_malo(e)
            }
        })
    }
}
