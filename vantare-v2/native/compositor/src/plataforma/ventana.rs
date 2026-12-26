use super::{Error, Resultado};
use std::{ffi::OsStr, os::windows::ffi::OsStrExt};
use windows::{
    Win32::{
        Foundation::{COLORREF, HWND, LPARAM, LRESULT, WPARAM},
        System::LibraryLoader::GetModuleHandleW,
        UI::{
            HiDpi::{
                DPI_AWARENESS_CONTEXT, DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2, GetDpiForWindow,
                SetThreadDpiAwarenessContext,
            },
            WindowsAndMessaging::{
                CreateWindowExW, DefWindowProcW, DestroyWindow, HWND_BOTTOM, HWND_TOPMOST,
                IsWindowVisible, LWA_ALPHA, PostQuitMessage, RegisterClassW, SW_HIDE,
                SWP_NOACTIVATE, SWP_NOMOVE, SWP_NOSIZE, SWP_NOZORDER, SWP_SHOWWINDOW,
                SetLayeredWindowAttributes, SetWindowPos, ShowWindow, WINDOW_EX_STYLE, WINDOWPOS,
                WM_CLOSE, WM_DISPLAYCHANGE, WM_DPICHANGED, WM_MOUSEACTIVATE, WM_NCHITTEST,
                WM_WINDOWPOSCHANGING, WNDCLASSW, WS_EX_LAYERED, WS_EX_NOACTIVATE,
                WS_EX_NOREDIRECTIONBITMAP, WS_EX_TOOLWINDOW, WS_EX_TOPMOST, WS_EX_TRANSPARENT,
                WS_POPUP,
            },
        },
    },
    core::{PCWSTR, w},
};

thread_local! {
    static PANTALLAS_CAMBIADAS: std::cell::Cell<bool> = const { std::cell::Cell::new(false) };
}

pub(super) fn tomar_cambio_pantallas() -> bool {
    PANTALLAS_CAMBIADAS.with(|cambio| cambio.replace(false))
}

pub(super) fn ancho(texto: &OsStr) -> Vec<u16> {
    texto.encode_wide().chain(Some(0)).collect()
}

pub(super) struct ContextoDpi(DPI_AWARENESS_CONTEXT);
impl ContextoDpi {
    pub fn nuevo() -> Resultado<Self> {
        // SAFETY: cambia solo el contexto DPI de este hilo y conserva el anterior.
        let previo =
            unsafe { SetThreadDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2) };
        if previo.0.is_null() {
            return Err(windows::core::Error::from_thread().into());
        }
        Ok(Self(previo))
    }
}
impl Drop for ContextoDpi {
    fn drop(&mut self) {
        // SAFETY: restaura el contexto guardado en este mismo hilo.
        let anterior = unsafe { SetThreadDpiAwarenessContext(self.0) };
        if anterior.0.is_null() {
            eprintln!(
                "No se pudo restaurar DPI: {}",
                windows::core::Error::from_thread()
            );
        }
    }
}

/// Cómo es cada clase de ventana y dónde queda en el orden de ventanas. Lo de
/// la colocación está todo aquí.
struct Estilo {
    clase: PCWSTR,
    titulo: PCWSTR,
    extendido: WINDOW_EX_STYLE,
    plano: HWND,
    procedimiento: unsafe extern "system" fn(HWND, u32, WPARAM, LPARAM) -> LRESULT,
}

fn estilo(obs: bool) -> Estilo {
    // Atraviesa el ratón, no coge el foco (ni sale así en la barra de tareas ni
    // en Alt+Tab) y la compone DirectComposition con transparencia.
    let comun = WS_EX_NOREDIRECTIONBITMAP | WS_EX_NOACTIVATE | WS_EX_TRANSPARENT | WS_EX_LAYERED;
    if obs {
        // OBS no lista ventanas `WS_EX_TOOLWINDOW` ni invisibles, y en
        // automático solo usa la captura moderna, la única que conserva la
        // transparencia, si la clase contiene «Chrome»
        // (`wgc_partial_match_classes`); con la otra saldría en negro.
        // Va al fondo: el piloto no la ve por encima de nada.
        Estilo {
            clase: w!("VantareObsChrome"),
            titulo: w!("Vantare OBS"),
            extendido: comun,
            plano: HWND_BOTTOM,
            procedimiento: al_fondo,
        }
    } else {
        Estilo {
            clase: w!("VantareCompositor2022"),
            titulo: w!("VANTA-140 compositor"),
            extendido: comun | WS_EX_TOPMOST | WS_EX_TOOLWINDOW,
            plano: HWND_TOPMOST,
            procedimiento,
        }
    }
}

pub(super) struct Ventana {
    obs: bool,
    pub hwnd: HWND,
    pub dpi: f32,
}

impl Ventana {
    pub fn nueva(
        x: i32,
        y: i32,
        ancho: i32,
        alto: i32,
        a_la_vista: bool,
        obs: bool,
    ) -> Resultado<Self> {
        let _dpi = ContextoDpi::nuevo()?;
        // SAFETY: clase sin estado compartido, HWND usado exclusivamente en este hilo.
        let ventana = unsafe { Self::crear(x, y, ancho, alto, obs) }?;
        ventana.ensenar(a_la_vista)?;
        Ok(ventana)
    }

    /// Enseña o esconde; ni la mueve ni la activa.
    pub fn ensenar(&self, a_la_vista: bool) -> Resultado<()> {
        // SAFETY: ventana viva de este hilo.
        unsafe {
            if IsWindowVisible(self.hwnd).as_bool() == a_la_vista {
                return Ok(());
            }
            if a_la_vista {
                SetWindowPos(
                    self.hwnd,
                    Some(estilo(self.obs).plano),
                    0,
                    0,
                    0,
                    0,
                    SWP_NOMOVE | SWP_NOSIZE | SWP_NOACTIVATE | SWP_SHOWWINDOW,
                )?;
            } else {
                let _estaba = ShowWindow(self.hwnd, SW_HIDE);
            }
        }
        Ok(())
    }

    unsafe fn crear(x: i32, y: i32, ancho: i32, alto: i32, obs: bool) -> Resultado<Self> {
        unsafe {
            let instancia = GetModuleHandleW(None)?;
            let estilo = estilo(obs);
            let clase = WNDCLASSW {
                hInstance: instancia.into(),
                lpszClassName: estilo.clase,
                lpfnWndProc: Some(estilo.procedimiento),
                ..Default::default()
            };
            if RegisterClassW(&raw const clase) == 0 {
                let error = windows::core::Error::from_thread();
                if error.code() != windows::core::HRESULT::from_win32(1410) {
                    return Err(error.into());
                }
            }
            let hwnd = CreateWindowExW(
                estilo.extendido,
                estilo.clase,
                estilo.titulo,
                WS_POPUP,
                x,
                y,
                ancho,
                alto,
                None,
                None,
                Some(instancia.into()),
                None,
            )?;
            let ventana = Self {
                obs,
                hwnd,
                dpi: f32::from(
                    u16::try_from(GetDpiForWindow(hwnd))
                        .map_err(|_| Error::Entrada("DPI fuera de rango"))?,
                ),
            };
            SetLayeredWindowAttributes(hwnd, COLORREF(0), 255, LWA_ALPHA)?;
            SetWindowPos(hwnd, Some(estilo.plano), x, y, ancho, alto, SWP_NOACTIVATE)?;
            Ok(ventana)
        }
    }
}

impl Drop for Ventana {
    fn drop(&mut self) {
        // SAFETY: esta instancia posee el HWND y se destruye en el hilo creador.
        if let Err(error) = unsafe { DestroyWindow(self.hwnd) } {
            eprintln!("Cerrar ventana compositor: {error}");
        }
    }
}

unsafe extern "system" fn procedimiento(
    hwnd: HWND,
    mensaje: u32,
    wparam: WPARAM,
    lparam: LPARAM,
) -> LRESULT {
    match mensaje {
        WM_NCHITTEST => LRESULT(-1), // HTTRANSPARENT; layered + transparent cruza también procesos.
        WM_MOUSEACTIVATE => LRESULT(3), // MA_NOACTIVATE.
        WM_DISPLAYCHANGE => {
            PANTALLAS_CAMBIADAS.with(|cambio| cambio.set(true));
            LRESULT(0)
        }
        WM_DPICHANGED => {
            PANTALLAS_CAMBIADAS.with(|cambio| cambio.set(true));
            // SAFETY: Win32 garantiza un RECT válido durante WM_DPICHANGED.
            let rect = unsafe { *(lparam.0 as *const windows::Win32::Foundation::RECT) };
            // SAFETY: HWND receptor y rect sugerido válidos durante el mensaje.
            if let Err(error) = unsafe {
                SetWindowPos(
                    hwnd,
                    None,
                    rect.left,
                    rect.top,
                    rect.right - rect.left,
                    rect.bottom - rect.top,
                    SWP_NOACTIVATE | SWP_NOZORDER,
                )
            } {
                eprintln!("WM_DPICHANGED: {error}");
            }
            LRESULT(0)
        }
        WM_CLOSE => {
            unsafe {
                PostQuitMessage(0);
            }
            LRESULT(0)
        }
        _ => unsafe { DefWindowProcW(hwnd, mensaje, wparam, lparam) },
    }
}

/// La de OBS se queda al fondo pida lo que pida quien la mueva.
unsafe extern "system" fn al_fondo(
    hwnd: HWND,
    mensaje: u32,
    wparam: WPARAM,
    lparam: LPARAM,
) -> LRESULT {
    if mensaje == WM_WINDOWPOSCHANGING {
        // SAFETY: Win32 pasa un WINDOWPOS válido y modificable en este mensaje.
        let posicion = unsafe { &mut *(lparam.0 as *mut WINDOWPOS) };
        posicion.hwndInsertAfter = HWND_BOTTOM;
        posicion.flags &= !SWP_NOZORDER;
    }
    // SAFETY: los mismos argumentos que ha dado Windows.
    unsafe { procedimiento(hwnd, mensaje, wparam, lparam) }
}

#[cfg(test)]
#[test]
fn las_ventanas_de_los_overlays_no_cambian_y_la_de_obs_se_puede_capturar() {
    // Sin crear ninguna ventana: los mismos bits que había antes de `--obs`.
    let overlay = estilo(false);
    assert_eq!(
        overlay.extendido,
        WS_EX_NOREDIRECTIONBITMAP
            | WS_EX_TOPMOST
            | WS_EX_TOOLWINDOW
            | WS_EX_NOACTIVATE
            | WS_EX_TRANSPARENT
            | WS_EX_LAYERED
    );
    assert_eq!(overlay.extendido.0, 0x0828_00A8);
    assert_eq!(overlay.plano, HWND_TOPMOST);
    // SAFETY: literales terminados en nulo.
    unsafe {
        assert_eq!(overlay.clase.to_string().unwrap(), "VantareCompositor2022");
        assert_eq!(overlay.titulo.to_string().unwrap(), "VANTA-140 compositor");
    }

    let obs = estilo(true);
    assert_eq!(
        obs.extendido,
        WS_EX_NOREDIRECTIONBITMAP | WS_EX_NOACTIVATE | WS_EX_TRANSPARENT | WS_EX_LAYERED
    );
    assert_eq!(obs.plano, HWND_BOTTOM);
    // SAFETY: literales terminados en nulo.
    unsafe {
        assert!(obs.clase.to_string().unwrap().contains("Chrome"));
        assert_eq!(obs.titulo.to_string().unwrap(), "Vantare OBS");
    }
}

#[cfg(test)]
#[test]
fn la_de_obs_vuelve_al_fondo_aunque_la_suban() {
    let mut posicion = WINDOWPOS {
        hwndInsertAfter: HWND_TOPMOST,
        flags: SWP_NOZORDER,
        ..WINDOWPOS::default()
    };
    // Llamada directa al procedimiento: no crea ninguna ventana.
    // SAFETY: `posicion` vive durante la llamada; con un HWND nulo no hay ventana que tocar.
    unsafe {
        al_fondo(
            HWND::default(),
            WM_WINDOWPOSCHANGING,
            WPARAM(0),
            LPARAM((&raw mut posicion) as isize),
        )
    };
    assert_eq!(posicion.hwndInsertAfter, HWND_BOTTOM);
    assert!(!posicion.flags.contains(SWP_NOZORDER));
}

#[cfg(test)]
#[test]
fn un_cambio_de_pantallas_enviado_a_la_ventana_queda_anotado_una_vez() {
    // Llamada directa al procedimiento: no crea ninguna ventana.
    // SAFETY: WM_DISPLAYCHANGE no usa el HWND ni los parámetros.
    unsafe { procedimiento(HWND::default(), WM_DISPLAYCHANGE, WPARAM(0), LPARAM(0)) };
    assert!(tomar_cambio_pantallas());
    assert!(!tomar_cambio_pantallas());
}
