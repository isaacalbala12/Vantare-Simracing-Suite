//! El dispositivo gráfico y el texto que comparten todas las ventanas del
//! programa. Quien nota que se ha perdido lo rehace una vez; las demás ventanas
//! ven que su versión es vieja y se pasan al nuevo por el mismo camino.
use super::{Com, Error, Fuentes, Resultado, Texto, crear_dispositivos};
use std::{
    cell::{Cell, RefCell},
    rc::Rc,
};
use windows::Win32::{
    Graphics::{
        Direct2D::ID2D1Device,
        DirectComposition::{IDCompositionDesktopDevice, IDCompositionDevice},
    },
    System::Com::{COINIT_APARTMENTTHREADED, CoInitializeEx},
};
use windows::core::Interface;

type Dispositivos = (ID2D1Device, IDCompositionDesktopDevice);

/// Un valor con número de versión: solo se rehace la vigente.
struct Versionado<T> {
    valor: RefCell<T>,
    version: Cell<u64>,
    /// Ya no vale: el siguiente que lo pida lo rehace.
    caducado: Cell<bool>,
}

impl<T: Clone> Versionado<T> {
    fn nuevo(valor: T) -> Self {
        Self {
            valor: RefCell::new(valor),
            version: Cell::new(1),
            caducado: Cell::new(false),
        }
    }

    fn al_dia(&self, version: u64) -> bool {
        !self.caducado.get() && self.version.get() == version
    }

    fn vigente(&self) -> (T, u64) {
        (self.valor.borrow().clone(), self.version.get())
    }

    /// El que sustituye a `vieja`: el que ya ha hecho otro o uno nuevo.
    fn renovar(&self, vieja: u64, crear: impl FnOnce() -> Resultado<T>) -> Resultado<(T, u64)> {
        if self.caducado.get() || self.version.get() == vieja {
            // Si no se puede, sigue caducado y lo intenta el siguiente.
            self.caducado.set(true);
            let nuevo = crear()?;
            *self.valor.borrow_mut() = nuevo;
            self.version.set(self.version.get() + 1);
            self.caducado.set(false);
        }
        Ok(self.vigente())
    }
}

struct Comun {
    dispositivos: Versionado<Dispositivos>,
    texto: Rc<Texto>,
    ventanas: Cell<usize>,
    warp: bool,
    _com: Com,
}

/// Se clona barato: todas las copias son la misma gráfica.
#[derive(Clone)]
pub struct Grafica(Rc<Comun>);

/// Una ventana más usando el texto común, mientras viva.
pub(super) struct Plaza(Rc<Comun>);

impl Drop for Plaza {
    fn drop(&mut self) {
        self.0.ventanas.set(self.0.ventanas.get().saturating_sub(1));
        self.0.texto.repartir(self.0.ventanas.get());
    }
}

impl Grafica {
    pub fn nueva<'a>(fuentes: impl Into<Fuentes<'a>>, warp: bool) -> Resultado<Self> {
        if std::env::var_os("VANTARE_SIN_GRAFICOS").is_some() {
            return Err(Error::Entrada("Presentación gráfica desactivada"));
        }
        // SAFETY: COM STA se inicializa en el hilo creador; Com lo equilibra al cerrar.
        unsafe {
            CoInitializeEx(None, COINIT_APARTMENTTHREADED).ok()?;
        }
        let com = Com;
        let dispositivos = crear_dispositivos(warp).inspect_err(|_e| {
            eprintln!("No se pudo iniciar la gráfica (Direct3D 11 / DirectComposition)");
        })?;
        Ok(Self::con(dispositivos, Texto::nuevo(fuentes)?, warp, com))
    }

    pub(super) fn con(dispositivos: Dispositivos, texto: Texto, warp: bool, com: Com) -> Self {
        Self(Rc::new(Comun {
            dispositivos: Versionado::nuevo(dispositivos),
            texto: Rc::new(texto),
            ventanas: Cell::new(0),
            warp,
            _com: com,
        }))
    }

    pub(super) fn texto(&self) -> Rc<Texto> {
        self.0.texto.clone()
    }

    pub(super) fn ocupar(&self) -> Plaza {
        self.0.ventanas.set(self.0.ventanas.get() + 1);
        self.0.texto.repartir(self.0.ventanas.get());
        Plaza(self.0.clone())
    }

    /// Los dispositivos para una ventana nueva; si los de ahora ya no
    /// responden, otros.
    pub(super) fn vigente(&self) -> Resultado<(Dispositivos, u64)> {
        let comun = &self.0.dispositivos;
        let ((d2d, dispositivo), version) = comun.vigente();
        if comun.al_dia(version) && responde(&dispositivo)? {
            return Ok(((d2d, dispositivo), version));
        }
        drop((d2d, dispositivo));
        self.renovar(version)
    }

    pub(super) fn al_dia(&self, version: u64) -> bool {
        self.0.dispositivos.al_dia(version)
    }

    pub(super) fn renovar(&self, vieja: u64) -> Resultado<(Dispositivos, u64)> {
        self.0.dispositivos.renovar(vieja, || {
            self.0.texto.olvidar_glifos();
            crear_dispositivos(self.0.warp)
        })
    }

    /// Ya no se confía en el dispositivo: cada ventana pasará a uno nuevo.
    pub fn caducar(&self) {
        self.0.dispositivos.caducado.set(true);
    }
}

pub(super) fn responde(dispositivo: &IDCompositionDesktopDevice) -> Resultado<bool> {
    // SAFETY: interfaz COM viva del dispositivo creador.
    Ok(unsafe {
        dispositivo
            .cast::<IDCompositionDevice>()?
            .CheckDeviceState()?
    }
    .as_bool())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn seis_ventanas_rehacen_un_solo_dispositivo() -> Resultado<()> {
        let comun = Versionado::nuevo("primero");
        let creados = Cell::new(0);
        let crear = || {
            creados.set(creados.get() + 1);
            Ok("segundo")
        };
        let mut ventanas = [1_u64; 6];
        for version in &mut ventanas {
            let (valor, nueva) = comun.renovar(*version, crear)?;
            assert_eq!(valor, "segundo");
            *version = nueva;
        }
        assert_eq!(creados.get(), 1);
        assert!(ventanas.iter().all(|v| comun.al_dia(*v)));
        Ok(())
    }

    #[test]
    fn si_no_se_puede_rehacer_lo_intenta_el_siguiente() -> Resultado<()> {
        let comun = Versionado::nuevo(1);
        assert!(comun.renovar(1, || Err(Error::DispositivoPerdido)).is_err());
        assert!(!comun.al_dia(1), "el roto no se reparte");
        assert_eq!(comun.renovar(1, || Ok(2))?, (2, 2));
        // Caducado a propósito: también lo rehace quien ya estaba al día.
        comun.caducado.set(true);
        assert!(!comun.al_dia(2));
        assert_eq!(comun.renovar(2, || Ok(3))?, (3, 3));
        Ok(())
    }
}
