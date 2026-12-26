use super::{CapaId, Error, Plataforma, Resultado};
use windows::Win32::{
    Foundation::{POINT, RECT},
    Graphics::Gdi::{GetMonitorInfoW, MONITOR_DEFAULTTONEAREST, MONITORINFO, MonitorFromPoint},
    UI::{
        HiDpi::GetDpiForWindow,
        WindowsAndMessaging::{GetWindowRect, SWP_NOACTIVATE, SWP_NOZORDER, SetWindowPos},
    },
};

impl Plataforma {
    pub(super) fn dpi_capa(&self, mut id: CapaId) -> Resultado<f32> {
        while let Some(padre) = self.capa(id)?.padre {
            id = padre;
        }
        let clave = if self.modo == super::Modo::Monitor {
            None
        } else {
            Some(id)
        };
        self.salidas
            .get(&clave)
            .map(|s| s.ventana.dpi)
            .ok_or(Error::Entrada("Salida de capa ausente"))
    }
    /// Dónde está de verdad la ventana del monitor.
    pub fn posicion(&self) -> Option<RECT> {
        let salida = self.salidas.get(&None)?;
        let mut rect = RECT::default();
        // SAFETY: HWND vivo de este hilo y salida local.
        unsafe { GetWindowRect(salida.ventana.hwnd, &raw mut rect) }
            .ok()
            .map(|()| rect)
    }

    /// Mueve y redimensiona la ventana del monitor sin reconstruir nada.
    pub fn recolocar(&mut self, region: RECT) -> Resultado<()> {
        if self.modo != super::Modo::Monitor {
            return Err(Error::Entrada("Solo la ventana de monitor se recoloca"));
        }
        let salida = self
            .salidas
            .get_mut(&None)
            .ok_or(Error::Entrada("Sin salida monitor"))?;
        // Dos veces: al pasar a un monitor de otra escala, `WM_DPICHANGED`
        // impone su tamaño durante la primera.
        for _ in 0..2 {
            // SAFETY: HWND vivo de este hilo.
            unsafe {
                SetWindowPos(
                    salida.ventana.hwnd,
                    None,
                    region.left,
                    region.top,
                    region.right - region.left,
                    region.bottom - region.top,
                    SWP_NOACTIVATE | SWP_NOZORDER,
                )?;
            }
        }
        salida.region = region;
        self.region = region;
        let resultado = self.ejecutar_recuperable(|p| {
            if p.sincronizar_dpi()? {
                p.confirmar()?;
            }
            Ok(())
        });
        self.finalizar_lote(resultado)
    }

    /// Reubica y escala las salidas cuando Windows notifica un cambio de pantalla.
    pub fn actualizar_dpi(&mut self) -> Resultado<()> {
        let resultado = self.ejecutar_recuperable(|p| {
            let movida = p.reubicar_pantalla()?;
            let dpi = p.sincronizar_dpi()?;
            if !movida && !dpi {
                return Ok(());
            }
            p.ajustar_salidas(p.preparar_salidas()?)?;
            p.confirmar()
        });
        self.finalizar_lote(resultado)
    }

    fn reubicar_pantalla(&mut self) -> Resultado<bool> {
        let posicion = POINT {
            x: self.region.left,
            y: self.region.top,
        };
        let mut info = MONITORINFO {
            #[allow(clippy::cast_possible_truncation)]
            cbSize: std::mem::size_of::<MONITORINFO>() as u32,
            ..Default::default()
        };
        // SAFETY: el monitor se obtiene para el punto de anclaje; el búfer es local.
        unsafe {
            let monitor = MonitorFromPoint(posicion, MONITOR_DEFAULTTONEAREST);
            if !GetMonitorInfoW(monitor, &raw mut info).as_bool() {
                return Err(windows::core::Error::from_thread().into());
            }
        }
        let nueva = reubicar_region(self.region, info.rcMonitor);
        if nueva == self.region {
            return Ok(false);
        }
        self.region = nueva;
        if let Some(salida) = self.salidas.get_mut(&None) {
            unsafe {
                SetWindowPos(
                    salida.ventana.hwnd,
                    None,
                    nueva.left,
                    nueva.top,
                    nueva.right - nueva.left,
                    nueva.bottom - nueva.top,
                    SWP_NOACTIVATE | SWP_NOZORDER,
                )?;
            }
            salida.region = nueva;
        }
        Ok(true)
    }

    pub(super) fn sincronizar_dpi(&mut self) -> Resultado<bool> {
        let mut cambios = false;
        for salida in self.salidas.values_mut() {
            // SAFETY: HWND vivo, creado en este hilo PMv2.
            let dpi = unsafe { GetDpiForWindow(salida.ventana.hwnd) };
            let dpi = f32::from(u16::try_from(dpi).map_err(|_| Error::RectInvalido)?);
            if dpi == 0.0 {
                return Err(windows::core::Error::from_thread().into());
            }
            if (dpi - salida.ventana.dpi).abs() > f32::EPSILON {
                salida.ventana.dpi = dpi;
                cambios = true;
                // SAFETY: objetos COM vivos del hilo creador.
                unsafe {
                    GetWindowRect(salida.ventana.hwnd, &raw mut salida.region)?;
                    let escala = self.dispositivo.CreateScaleTransform()?;
                    escala.SetScaleX2(dpi / 96.0)?;
                    escala.SetScaleY2(dpi / 96.0)?;
                    salida.raiz.SetTransform(&escala)?;
                }
            }
        }
        if cambios {
            let ids: Vec<_> = self.capas.keys().copied().collect();
            for id in ids {
                self.repintar(id)?;
            }
        }
        Ok(cambios)
    }
}

fn reubicar_region(region: RECT, monitor: RECT) -> RECT {
    let (ancho, alto) = (region.right - region.left, region.bottom - region.top);
    // `max` al final: si no cabe, manda la esquina superior izquierda.
    let left = region.left.min(monitor.right - ancho).max(monitor.left);
    let top = region.top.min(monitor.bottom - alto).max(monitor.top);
    RECT {
        left,
        top,
        right: left + ancho,
        bottom: top + alto,
    }
}

#[cfg(test)]
#[test]
fn al_desconectar_un_monitor_se_conserva_el_tamano_y_el_ancla_visible() {
    let area = RECT {
        left: 0,
        top: 0,
        right: 1920,
        bottom: 1080,
    };
    let previo = RECT {
        left: -1800,
        top: 150,
        right: -1380,
        bottom: 415,
    };
    let nueva = reubicar_region(previo, area);
    assert_eq!(
        nueva,
        RECT {
            left: 0,
            top: 150,
            right: 420,
            bottom: 415
        }
    );
    assert_eq!(reubicar_region(nueva, area), nueva);
}
