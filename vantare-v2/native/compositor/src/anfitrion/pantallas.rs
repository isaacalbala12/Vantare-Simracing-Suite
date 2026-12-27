//! Los monitores y la ventana de verdad de cada widget.
use std::mem::size_of;

use windows::Win32::Foundation::{COLORREF, LPARAM, RECT};
use windows::Win32::Graphics::Gdi::{
    EnumDisplayMonitors, GetMonitorInfoW, HDC, HMONITOR, MONITORINFO,
};
use windows::Win32::UI::HiDpi::{GetDpiForMonitor, MDT_EFFECTIVE_DPI};
use windows::Win32::UI::WindowsAndMessaging::{LWA_ALPHA, SetLayeredWindowAttributes};
use windows::core::BOOL;

use super::lienzo::{Superficie, Taller};
use crate::datos::disposicion::{Monitor, Sitio};
use crate::escena::capas::Lote;
use crate::plataforma::{Fuentes, Grafica, Modo, Opciones, Plataforma, Resultado, Texto};

/// Los monitores, el principal primero.
pub fn monitores() -> Vec<Monitor> {
    unsafe extern "system" fn anotar(m: HMONITOR, _: HDC, _: *mut RECT, lista: LPARAM) -> BOOL {
        // SAFETY: `lista` es el Vec vivo que pasa `monitores` a la enumeración síncrona.
        let lista = unsafe { &mut *(lista.0 as *mut Vec<(bool, Monitor)>) };
        let mut info = MONITORINFO {
            cbSize: size_of::<MONITORINFO>() as u32,
            ..Default::default()
        };
        let (mut dpi, mut dpi_y) = (96, 96);
        // SAFETY: monitor de la enumeración y punteros locales válidos.
        unsafe {
            if GetMonitorInfoW(m, &raw mut info).as_bool()
                && GetDpiForMonitor(m, MDT_EFFECTIVE_DPI, &raw mut dpi, &raw mut dpi_y).is_ok()
            {
                let r = info.rcMonitor;
                lista.push((
                    info.dwFlags & 1 != 0,
                    Monitor {
                        x: r.left,
                        y: r.top,
                        ancho: r.right - r.left,
                        alto: r.bottom - r.top,
                        escala: dpi as f32 / 96.0,
                    },
                ));
            }
        }
        true.into()
    }
    let mut lista: Vec<(bool, Monitor)> = Vec::new();
    // SAFETY: enumeración síncrona; el puntero no sobrevive a la llamada.
    let bien =
        unsafe { EnumDisplayMonitors(None, None, Some(anotar), LPARAM((&raw mut lista) as isize)) };
    if !bien.as_bool() {
        eprintln!("no se pudieron enumerar los monitores");
    }
    lista.sort_by_key(|(principal, _)| !principal);
    lista.into_iter().map(|(_, m)| m).collect()
}

fn region(sitio: Sitio) -> RECT {
    RECT {
        left: sitio.x,
        top: sitio.y,
        right: sitio.x + sitio.ancho,
        bottom: sitio.y + sitio.alto,
    }
}

/// Una ventana de Windows por widget, todas con el mismo dispositivo y las
/// mismas letras.
#[derive(Default)]
pub struct Ventanas {
    grafica: Option<Grafica>,
    /// La que captura OBS, en vez de las de los overlays.
    pub obs: bool,
}

impl Taller for Ventanas {
    type Superficie = Plataforma;

    fn abrir(&mut self, sitio: Sitio, a_la_vista: bool) -> Resultado<Plataforma> {
        let grafica = match &self.grafica {
            Some(g) => g.clone(),
            None => self
                .grafica
                .insert(Grafica::nueva(Fuentes::Paquete, false)?)
                .clone(),
        };
        let opciones = Opciones {
            oculta: !a_la_vista,
            obs: self.obs,
            ..Opciones::default()
        };
        Plataforma::en(&grafica, Modo::Monitor, region(sitio), opciones)
    }

    fn caducar(&mut self) {
        if let Some(g) = &self.grafica {
            g.caducar();
        }
    }
}

impl Superficie for Plataforma {
    fn texto(&self) -> &Texto {
        &self.texto
    }

    fn texto_compartido(&self) -> std::rc::Rc<Texto> {
        self.texto.clone()
    }

    fn aplicar(&mut self, lote: &Lote) -> Resultado<()> {
        Plataforma::aplicar(self, lote)
    }

    fn invalida(&self) -> bool {
        Plataforma::invalida(self)
    }

    fn recolocar(&mut self, sitio: Sitio) -> Resultado<()> {
        Plataforma::recolocar(self, region(sitio))
    }

    fn sitio_real(&self) -> Option<Sitio> {
        self.posicion().map(|r| Sitio {
            x: r.left,
            y: r.top,
            ancho: r.right - r.left,
            alto: r.bottom - r.top,
            zoom: 1.0,
        })
    }

    fn actualizar_dpi(&mut self) -> Resultado<()> {
        Plataforma::actualizar_dpi(self)
    }

    fn ensenar(&mut self, a_la_vista: bool) -> Resultado<()> {
        Plataforma::ensenar(self, a_la_vista)
    }

    fn opacidad(&self, opacidad: f32) {
        for hwnd in self.ventanas() {
            // SAFETY: ventanas vivas de este hilo, ya creadas como `WS_EX_LAYERED`.
            let puesta = unsafe {
                SetLayeredWindowAttributes(
                    hwnd,
                    COLORREF(0),
                    (opacidad.clamp(0.0, 1.0) * 255.0) as u8,
                    LWA_ALPHA,
                )
            };
            if let Err(e) = puesta {
                eprintln!("opacidad: {e}");
            }
        }
    }
}
