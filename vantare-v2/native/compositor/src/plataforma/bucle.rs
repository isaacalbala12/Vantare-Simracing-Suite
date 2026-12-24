use super::{Instante, Plataforma, Resultado, ventana::ancho};
use std::{
    path::{Path, PathBuf},
    sync::Arc,
};
use windows::{
    Win32::{
        Foundation::{CloseHandle, FreeLibrary, HANDLE, HMODULE, WAIT_FAILED, WAIT_TIMEOUT},
        Graphics::Dwm::DwmFlush,
        Storage::FileSystem::{
            FILE_NOTIFY_CHANGE_FILE_NAME, FILE_NOTIFY_CHANGE_LAST_WRITE,
            FindCloseChangeNotification, FindFirstChangeNotificationW, FindNextChangeNotification,
        },
        System::{
            LibraryLoader::{GetProcAddress, LoadLibraryW},
            Threading::{CreateEventW, INFINITE, ResetEvent, SetEvent},
        },
        UI::WindowsAndMessaging::{
            DispatchMessageW, MSG, MWMO_INPUTAVAILABLE, MsgWaitForMultipleObjectsEx, PM_REMOVE,
            PeekMessageW, QS_ALLINPUT, TranslateMessage, WM_QUIT,
        },
    },
    core::{PCWSTR, s},
};

struct Evento(HANDLE);
// HANDLE de evento kernel: SetEvent es seguro desde el lector del pipe.
unsafe impl Send for Evento {}
unsafe impl Sync for Evento {}
impl Drop for Evento {
    fn drop(&mut self) {
        if let Err(e) = unsafe { CloseHandle(self.0) } {
            eprintln!("Cerrar evento: {e}");
        }
    }
}
#[derive(Clone)]
pub struct Avisador(Arc<Evento>);
impl Avisador {
    pub fn avisar(&self) -> Resultado<()> {
        unsafe {
            SetEvent(self.0.0)?;
        }
        Ok(())
    }
}
struct Vigilancia {
    handle: HANDLE,
    ruta: PathBuf,
}
impl Drop for Vigilancia {
    fn drop(&mut self) {
        if let Err(e) = unsafe { FindCloseChangeNotification(self.handle) } {
            eprintln!("Cerrar vigilancia: {e}");
        }
    }
}

#[derive(Debug)]
pub enum Suceso {
    ModeloNuevo,
    FicheroCambiado(PathBuf),
    Fotograma(Instante),
    Cerrar,
    PantallasCambiadas,
}

#[derive(Clone, Copy, PartialEq)]
enum Espera {
    Eventos,
    Plazo(Instante),
    Refresco,
}

/// Las transiciones pintadas son de color: a 30 Hz se ven igual y repintan una
/// cuarta parte que al ritmo de un monitor de 144 Hz.
pub(super) const PASO_PINTADO: f64 = 1.0 / 30.0;

fn tipo_espera(
    transiciones_pintadas: bool,
    limite: Option<Instante>,
    ahora: f64,
    ultimo_fotograma: f64,
) -> Espera {
    let turno = ultimo_fotograma + PASO_PINTADO;
    if !transiciones_pintadas {
        limite.map_or(Espera::Eventos, Espera::Plazo)
    } else if ahora >= turno {
        Espera::Refresco
    } else {
        // Antes del turno se duerme hasta él, sin despertar en cada refresco.
        Espera::Plazo(Instante(limite.map_or(turno, |l| l.0.min(turno))))
    }
}

#[cfg(test)]
#[test]
fn reposo_no_solicita_refrescos() {
    let refrescos = (0..120)
        .filter(|_| tipo_espera(false, None, 10.0, 0.0) == Espera::Refresco)
        .count();
    assert_eq!(refrescos, 0);
    assert!(matches!(
        tipo_espera(false, Some(Instante(1.0)), 0.0, 0.0),
        Espera::Plazo(_)
    ));
    assert!(tipo_espera(true, None, 10.0, 0.0) == Espera::Refresco);
}

#[cfg(test)]
#[test]
fn una_transicion_pintada_no_despierta_en_cada_refresco_del_monitor() {
    // Un segundo de transición en un monitor de 144 Hz.
    let (mut ultimo, mut fotogramas, mut ahora) = (0.0, 0, 10.0);
    while ahora < 11.0 {
        match tipo_espera(true, None, ahora, ultimo) {
            Espera::Refresco => {
                ahora += 1.0 / 144.0;
                ultimo = ahora;
                fotogramas += 1;
            }
            Espera::Plazo(turno) => ahora = turno.0,
            Espera::Eventos => unreachable!(),
        }
    }
    assert!(fotogramas <= 31, "{fotogramas} fotogramas en un segundo");
}

/// Espera sin crear hilos. El lector conserva un Avisador y debe cerrarse antes del bucle.
pub struct Bucle {
    evento: Avisador,
    vigilancias: Vec<Vigilancia>,
    reloj: Option<unsafe extern "system" fn(u32, *const HANDLE, u32) -> u32>,
    biblioteca: HMODULE,
    reloj_fallido: std::cell::Cell<bool>,
    estado_reloj: std::cell::Cell<Option<u32>>,
    ultimo_fotograma: std::cell::Cell<f64>,
}
impl Bucle {
    pub fn nuevo() -> Resultado<Self> {
        unsafe {
            let evento = Avisador(Arc::new(Evento(CreateEventW(None, true, false, None)?)));
            let biblioteca = LoadLibraryW(windows::core::w!("dcomp.dll"))?;
            let reloj =
                GetProcAddress(biblioteca, s!("DCompositionWaitForCompositorClock")).map(|p| {
                    std::mem::transmute::<
                        unsafe extern "system" fn() -> isize,
                        unsafe extern "system" fn(u32, *const HANDLE, u32) -> u32,
                    >(p)
                });
            Ok(Self {
                evento,
                vigilancias: Vec::new(),
                reloj,
                biblioteca,
                reloj_fallido: std::cell::Cell::new(false),
                estado_reloj: std::cell::Cell::new(None),
                ultimo_fotograma: std::cell::Cell::new(0.0),
            })
        }
    }
    /// Reloj de prueba.
    #[cfg(test)]
    pub(super) fn poner_reloj(
        &mut self,
        reloj: unsafe extern "system" fn(u32, *const HANDLE, u32) -> u32,
    ) {
        self.reloj = Some(reloj);
    }
    /// Estado nativo observado; None indica que se usa la alternativa DWM.
    pub fn estado_reloj(&self) -> Option<u32> {
        self.estado_reloj.get()
    }
    pub fn avisador(&self) -> Avisador {
        self.evento.clone()
    }
    pub fn vigilar(&mut self, ruta: &Path) -> Resultado<()> {
        if self.vigilancias.len() >= 30 {
            return Err(super::Error::Entrada("Máximo 30 carpetas vigiladas"));
        }
        let texto = ancho(ruta.as_os_str());
        let handle = unsafe {
            FindFirstChangeNotificationW(
                PCWSTR(texto.as_ptr()),
                true,
                FILE_NOTIFY_CHANGE_LAST_WRITE | FILE_NOTIFY_CHANGE_FILE_NAME,
            )?
        };
        self.vigilancias.push(Vigilancia {
            handle,
            ruta: ruta.to_owned(),
        });
        Ok(())
    }
    fn suceso_handle(
        &self,
        resultado: windows::Win32::Foundation::WAIT_EVENT,
    ) -> Resultado<Option<Suceso>> {
        if resultado == WAIT_FAILED {
            return Err(windows::core::Error::from_thread().into());
        }
        if resultado.0 == 0 {
            // SAFETY: evento manual vivo; consumimos el aviso después de cualquier espera.
            unsafe {
                ResetEvent(self.evento.0.0)?;
            }
            return Ok(Some(Suceso::ModeloNuevo));
        }
        if let Some(v) = resultado
            .0
            .checked_sub(1)
            .and_then(|i| usize::try_from(i).ok())
            .and_then(|i| self.vigilancias.get(i))
        {
            unsafe {
                FindNextChangeNotification(v.handle)?;
            }
            return Ok(Some(Suceso::FicheroCambiado(v.ruta.clone())));
        }
        Ok(None)
    }
    fn pendiente(&self, handles: &[HANDLE]) -> Resultado<Option<Suceso>> {
        let resultado =
            unsafe { windows::Win32::System::Threading::WaitForMultipleObjects(handles, false, 0) };
        self.suceso_handle(resultado)
    }
    pub fn esperar(
        &self,
        plataforma: &Plataforma,
        transiciones_pintadas: bool,
    ) -> Resultado<Suceso> {
        self.esperar_hasta(plataforma, transiciones_pintadas, None)
    }
    /// `limite` es un despertar puntual explícito del guion, no un reloj periódico.
    pub fn esperar_hasta(
        &self,
        _plataforma: &Plataforma,
        transiciones_pintadas: bool,
        limite: Option<Instante>,
    ) -> Resultado<Suceso> {
        self.esperar_plazo(transiciones_pintadas, limite)
    }
    /// La espera es del hilo, no de una ventana: atiende los mensajes de todas.
    pub fn esperar_plazo(
        &self,
        transiciones_pintadas: bool,
        limite: Option<Instante>,
    ) -> Resultado<Suceso> {
        if super::ventana::tomar_cambio_pantallas() {
            return Ok(Suceso::PantallasCambiadas);
        }
        let handles: Vec<_> = std::iter::once(self.evento.0.0)
            .chain(self.vigilancias.iter().map(|v| v.handle))
            .collect();
        let tipo = tipo_espera(
            transiciones_pintadas,
            limite,
            super::reloj()?.0,
            self.ultimo_fotograma.get(),
        );
        loop {
            let espera = match tipo {
                Espera::Eventos => INFINITE,
                Espera::Plazo(limite) => {
                    let restante = (limite.0 - super::reloj()?.0).max(0.0);
                    let nanos = std::time::Duration::try_from_secs_f64(restante)
                        .map_err(|_| super::Error::Entrada("Plazo inválido"))?
                        .as_nanos();
                    u32::try_from(nanos.div_ceil(1_000_000)).unwrap_or(INFINITE - 1)
                }
                Espera::Refresco => {
                    if self.estado_reloj.get() == Some(0xc01e_0006) || self.reloj_fallido.get() {
                        16
                    } else {
                        0
                    }
                }
            };
            unsafe {
                let resultado = MsgWaitForMultipleObjectsEx(
                    Some(&handles),
                    espera,
                    QS_ALLINPUT,
                    MWMO_INPUTAVAILABLE,
                );
                if resultado == WAIT_TIMEOUT && matches!(tipo, Espera::Plazo(_)) {
                    return self.fotograma();
                }
                if let Some(suceso) = self.suceso_handle(resultado)? {
                    return Ok(suceso);
                }
                let mut mensaje = MSG::default();
                while PeekMessageW(&raw mut mensaje, None, 0, 0, PM_REMOVE).as_bool() {
                    if mensaje.message == WM_QUIT {
                        return Ok(Suceso::Cerrar);
                    }
                    // FALSE significa que el mensaje no generó WM_CHAR; no es un error.
                    let _traducido = TranslateMessage(&raw const mensaje);
                    DispatchMessageW(&raw const mensaje);
                }
                if super::ventana::tomar_cambio_pantallas() {
                    return Ok(Suceso::PantallasCambiadas);
                }
                // Un despertar de mensajes puede adelantarse a un handle señalado.
                // Priorizar los datos pendientes antes de producir un fotograma.
                if let Some(suceso) = self.pendiente(&handles)? {
                    return Ok(suceso);
                }
                if tipo == Espera::Refresco {
                    if let Some(reloj) = self.reloj.filter(|_| !self.reloj_fallido.get()) {
                        // SAFETY: handles vivos, el modelo es manual-reset para que el
                        // reloj no consuma un aviso antes de identificarlo en pendiente.
                        let cantidad = u32::try_from(handles.len())
                            .map_err(|_| super::Error::Entrada("Demasiados handles"))?;
                        // Nunca más allá del plazo, dé tics el reloj o no.
                        let vencido = || -> Resultado<bool> {
                            Ok(match limite {
                                Some(l) => super::reloj()?.0 >= l.0,
                                None => false,
                            })
                        };
                        let plazo = match limite {
                            Some(l) => std::time::Duration::try_from_secs_f64(
                                (l.0 - super::reloj()?.0).clamp(0.0, 0.016),
                            )
                            .map_or(16, |d| u32::try_from(d.as_millis()).unwrap_or(16).max(1)),
                            None => 16,
                        };
                        let estado = reloj(cantidad, handles.as_ptr(), plazo);
                        self.estado_reloj.set(Some(estado));
                        if let Some(suceso) = self.pendiente(&handles)? {
                            return Ok(suceso);
                        }
                        match estado {
                            258 if vencido()? => return self.fotograma(),
                            258 => continue,
                            0xc01e_0006 => DwmFlush()?,
                            otro if otro <= cantidad => {}
                            otro => {
                                self.reloj_fallido.set(true);
                                eprintln!("Reloj DComp 0x{otro:08x}; se usa DwmFlush");
                                DwmFlush()?;
                            }
                        }
                    } else {
                        DwmFlush()?;
                    }
                    if let Some(suceso) = self.pendiente(&handles)? {
                        return Ok(suceso);
                    }
                    return self.fotograma();
                }
            }
        }
    }
    /// Espera sin gráfica, mientras se recupera: atiende avisos y mensajes.
    pub fn dormir(&self, segundos: f64) -> Resultado<Suceso> {
        let handles: Vec<_> = std::iter::once(self.evento.0.0)
            .chain(self.vigilancias.iter().map(|v| v.handle))
            .collect();
        let plazo = std::time::Duration::try_from_secs_f64(segundos.max(0.0))
            .map_or(0, |d| u32::try_from(d.as_millis()).unwrap_or(INFINITE - 1));
        // SAFETY: handles vivos; mensajes de este hilo.
        unsafe {
            let resultado = MsgWaitForMultipleObjectsEx(
                Some(&handles),
                plazo,
                QS_ALLINPUT,
                MWMO_INPUTAVAILABLE,
            );
            if resultado != WAIT_TIMEOUT
                && let Some(suceso) = self.suceso_handle(resultado)?
            {
                return Ok(suceso);
            }
            let mut mensaje = MSG::default();
            while PeekMessageW(&raw mut mensaje, None, 0, 0, PM_REMOVE).as_bool() {
                if mensaje.message == WM_QUIT {
                    return Ok(Suceso::Cerrar);
                }
                let _traducido = TranslateMessage(&raw const mensaje);
                DispatchMessageW(&raw const mensaje);
            }
        }
        if super::ventana::tomar_cambio_pantallas() {
            return Ok(Suceso::PantallasCambiadas);
        }
        Ok(Suceso::Fotograma(super::reloj()?))
    }
    fn fotograma(&self) -> Resultado<Suceso> {
        let ahora = super::reloj()?;
        self.ultimo_fotograma.set(ahora.0);
        Ok(Suceso::Fotograma(ahora))
    }
}
impl Drop for Bucle {
    fn drop(&mut self) {
        if let Err(e) = unsafe { FreeLibrary(self.biblioteca) } {
            eprintln!("Liberar dcomp.dll: {e}");
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    unsafe extern "system" fn fotograma(
        _cantidad: u32,
        _handles: *const HANDLE,
        _plazo: u32,
    ) -> u32 {
        0
    }
    unsafe extern "system" fn avisar_durante_reloj(
        cantidad: u32,
        handles: *const HANDLE,
        _plazo: u32,
    ) -> u32 {
        if cantidad == 0 || handles.is_null() {
            return u32::MAX;
        }
        // SAFETY: el bucle suministra un array vivo con cantidad>0.
        let handle = unsafe { *handles };
        // SAFETY: es el evento manual válido del modelo, primero del array.
        if unsafe { SetEvent(handle) }.is_ok() {
            0
        } else {
            u32::MAX
        }
    }
    unsafe extern "system" fn reloj_desconocido(
        _cantidad: u32,
        _handles: *const HANDLE,
        _plazo: u32,
    ) -> u32 {
        u32::MAX
    }
    #[test]
    #[ignore = "abre ventana: solo en el PC de juego"]
    fn reloj_recibe_handles_y_no_pierde_un_modelo_que_llega_durante_la_espera() -> Resultado<()> {
        let p = Plataforma::nueva(
            super::super::Modo::Monitor,
            windows::Win32::Foundation::RECT {
                left: 0,
                top: 0,
                right: 20,
                bottom: 20,
            },
            Path::new(concat!(env!("CARGO_MANIFEST_DIR"), "/../ui/assets/fonts")),
        )?;
        let mut bucle = Bucle::nuevo()?;
        bucle.reloj = Some(avisar_durante_reloj);
        assert!(matches!(bucle.esperar(&p, true)?, Suceso::ModeloNuevo));
        assert_eq!(bucle.estado_reloj(), Some(0));
        bucle.reloj = Some(reloj_desconocido);
        assert!(matches!(bucle.esperar(&p, true)?, Suceso::Fotograma(_)));
        assert_eq!(bucle.estado_reloj(), Some(u32::MAX));
        assert!(bucle.reloj_fallido.get());
        Ok(())
    }
    #[test]
    #[ignore = "abre ventana: solo en el PC de juego"]
    fn modelo_reloj_y_vigilancia_entregan_sucesos_distintos() -> Resultado<()> {
        let plataforma = Plataforma::nueva(
            super::super::Modo::Monitor,
            windows::Win32::Foundation::RECT {
                left: 0,
                top: 0,
                right: 20,
                bottom: 20,
            },
            Path::new(concat!(env!("CARGO_MANIFEST_DIR"), "/../ui/assets/fonts")),
        )?;
        let mut bucle = Bucle::nuevo()?;
        bucle.reloj = Some(fotograma);
        bucle.avisador().avisar()?;
        let modelo = bucle.esperar(&plataforma, true)?;
        assert!(
            matches!(modelo, Suceso::ModeloNuevo),
            "suceso obtenido: {modelo:?}"
        );
        assert!(matches!(
            bucle.esperar(&plataforma, true)?,
            Suceso::Fotograma(_)
        ));
        let carpeta = std::env::var_os("VANTARE_COMPOSITOR_TEST_TMP")
            .map_or_else(std::env::temp_dir, PathBuf::from)
            .join(format!("compositor-vigilancia-{}", std::process::id()));
        std::fs::create_dir(&carpeta)?;
        let archivo = carpeta.join("sistema.json");
        let cambio: Resultado<Suceso> = (|| {
            bucle.vigilar(&carpeta)?;
            std::fs::write(&archivo, b"{}")?;
            // Sin sleeps: espera de sincronización del kernel. El plazo solo evita
            // colgar la suite si falla una notificación real del sistema de ficheros.
            let limite = Instante(plataforma.ahora()?.0 + 3.0);
            bucle.esperar_hasta(&plataforma, false, Some(limite))
        })();
        drop(bucle);
        if archivo.try_exists()? {
            std::fs::remove_file(&archivo)?;
        }
        std::fs::remove_dir(&carpeta)?;
        assert!(matches!(cambio?,Suceso::FicheroCambiado(ruta) if ruta==carpeta));
        Ok(())
    }
}
