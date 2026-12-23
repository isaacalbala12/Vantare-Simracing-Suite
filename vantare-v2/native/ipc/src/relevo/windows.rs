//! Los avisos del relevo sobre Windows: una sección de memoria por tubería y
//! lado, solo para el usuario actual, que desaparece al cerrarla su dueño. Quien
//! lee la abre, copia y cierra en cada consulta, para no mantenerla viva.
//!
//! El aviso lleva el PID de su dueño y solo cuenta si ese proceso vive y es el
//! ejecutable esperado: un proceso ajeno que ocupe el nombre no puede quitarle
//! el Relative a nadie.

#![allow(unsafe_code)]

use std::io;
use std::os::windows::io::{AsRawHandle, FromRawHandle, OwnedHandle};
use std::path::PathBuf;
use std::sync::atomic::{AtomicU64, Ordering};
use std::time::Instant;

use windows_sys::Win32::Foundation::{
    ERROR_ALREADY_EXISTS, GetLastError, INVALID_HANDLE_VALUE, WAIT_TIMEOUT,
};
use windows_sys::Win32::Security::SECURITY_ATTRIBUTES;
use windows_sys::Win32::System::Memory::{
    CreateFileMappingW, FILE_MAP_READ, FILE_MAP_WRITE, MEMORY_MAPPED_VIEW_ADDRESS, MapViewOfFile,
    OpenFileMappingW, PAGE_READWRITE, UnmapViewOfFile,
};
use windows_sys::Win32::System::Threading::{
    OpenProcess, PROCESS_QUERY_LIMITED_INFORMATION, PROCESS_SYNCHRONIZE, PROCESS_TERMINATE,
    TerminateProcess, WaitForSingleObject,
};

use super::{OrdenSuplente, Principal, Reclamacion, Suplente, VistoPrincipal};
use crate::pipe::{Acl, peer, wide};

/// Formato del aviso. Otro número es otra versión: no se entiende.
const VERSION: u64 = 0x5652_4c56_0000_0001;
/// Versión, PID del dueño y dos datos.
const CAMPOS: usize = 4;
const BYTES: usize = CAMPOS * size_of::<u64>();
#[allow(clippy::cast_possible_truncation)] // cuatro campos
const MEDIDA: u32 = BYTES as u32;

fn nombre(tuberia: &str, lado: &str) -> Vec<u16> {
    wide(&format!(
        r"Local\vantare-relevo-{}-{lado}",
        tuberia.replace('\\', "_")
    ))
}

/// Vista de una sección; se desmonta al soltarla.
struct Vista(MEMORY_MAPPED_VIEW_ADDRESS);

impl Vista {
    fn de(seccion: &OwnedHandle, acceso: u32) -> io::Result<Self> {
        // SAFETY: sección viva; se piden `BYTES` desde el principio.
        let vista = unsafe { MapViewOfFile(seccion.as_raw_handle(), acceso, 0, 0, BYTES) };
        if vista.Value.is_null() {
            return Err(io::Error::last_os_error());
        }
        Ok(Self(vista))
    }

    fn campos(&self) -> &[AtomicU64; CAMPOS] {
        // SAFETY: la vista mide al menos `BYTES`, está alineada a página y vive
        // lo que `self`; solo se accede por atómicos.
        unsafe { &*self.0.Value.cast::<[AtomicU64; CAMPOS]>() }
    }
}

impl Drop for Vista {
    fn drop(&mut self) {
        // SAFETY: dirección devuelta por `MapViewOfFile`, desmontada una vez.
        unsafe { UnmapViewOfFile(self.0) };
    }
}

/// Aviso propio. Al soltarlo desaparece (quien lee no conserva referencias).
struct Aviso {
    vista: Vista,
    /// Mientras esté abierto, el aviso existe.
    #[allow(dead_code)]
    seccion: OwnedHandle,
}

impl Aviso {
    /// Falla si el nombre ya existe: nunca se adopta un aviso de otro.
    fn crear(nombre: &[u16], datos: [u64; 2]) -> io::Result<Self> {
        let acl = Acl::current_user_only()?;
        let seguridad = SECURITY_ATTRIBUTES {
            #[allow(clippy::cast_possible_truncation)] // struct fijo y pequeño
            nLength: size_of::<SECURITY_ATTRIBUTES>() as u32,
            lpSecurityDescriptor: acl.0,
            bInheritHandle: 0,
        };
        // SAFETY: nombre terminado en NUL; `seguridad` y su ACL viven aquí.
        let (seccion, error) = unsafe {
            let seccion = CreateFileMappingW(
                INVALID_HANDLE_VALUE,
                &raw const seguridad,
                PAGE_READWRITE,
                0,
                MEDIDA,
                nombre.as_ptr(),
            );
            (seccion, GetLastError())
        };
        if seccion.is_null() {
            return Err(io::Error::last_os_error());
        }
        // SAFETY: HANDLE recién devuelto y único dueño.
        let seccion = unsafe { OwnedHandle::from_raw_handle(seccion) };
        if error == ERROR_ALREADY_EXISTS {
            return Err(io::ErrorKind::AlreadyExists.into());
        }
        let vista = Vista::de(&seccion, FILE_MAP_WRITE)?;
        let campos = vista.campos();
        campos[1].store(std::process::id().into(), Ordering::Relaxed);
        campos[2].store(datos[0], Ordering::Relaxed);
        campos[3].store(datos[1], Ordering::Relaxed);
        // La versión, al final: hasta entonces el aviso no se entiende.
        campos[0].store(VERSION, Ordering::Release);
        Ok(Self { vista, seccion })
    }

    fn poner(&self, campo: usize, valor: u64) {
        self.vista.campos()[campo].store(valor, Ordering::Release);
    }
}

/// Lo que hay bajo un nombre.
enum Leido {
    Nada,
    /// PID y los dos datos.
    Aviso([u64; 3]),
    /// Existe pero no se entiende.
    Ilegible,
}

fn leer(nombre: &[u16]) -> Leido {
    // SAFETY: nombre terminado en NUL; no se hereda.
    let seccion = unsafe { OpenFileMappingW(FILE_MAP_READ, 0, nombre.as_ptr()) };
    if seccion.is_null() {
        return Leido::Nada;
    }
    // SAFETY: HANDLE recién abierto y único dueño.
    let seccion = unsafe { OwnedHandle::from_raw_handle(seccion) };
    let Ok(vista) = Vista::de(&seccion, FILE_MAP_READ) else {
        return Leido::Ilegible;
    };
    let campos = vista.campos();
    if campos[0].load(Ordering::Acquire) != VERSION {
        return Leido::Ilegible;
    }
    Leido::Aviso([1, 2, 3].map(|i| campos[i].load(Ordering::Acquire)))
}

/// El proceso que dice ser dueño de un aviso, recordado mientras no cambie: la
/// imagen se comprueba una vez y un PID no se reutiliza con el HANDLE abierto.
struct Dueno {
    pid: u64,
    proceso: OwnedHandle,
}

struct Duenos {
    esperado: PathBuf,
    acceso: u32,
    ultimo: Option<Dueno>,
}

impl Duenos {
    fn nuevo(esperado: PathBuf, acceso: u32) -> Self {
        Self {
            esperado,
            acceso: acceso | PROCESS_QUERY_LIMITED_INFORMATION | PROCESS_SYNCHRONIZE,
            ultimo: None,
        }
    }

    /// Vive y es el ejecutable esperado.
    fn legitimo(&mut self, pid: u64) -> bool {
        if self.ultimo.as_ref().is_none_or(|d| d.pid != pid) {
            self.ultimo = self.abrir(pid);
        }
        self.ultimo.as_ref().is_some_and(|d| {
            // SAFETY: HANDLE vivo con permiso de sincronización.
            unsafe { WaitForSingleObject(d.proceso.as_raw_handle(), 0) == WAIT_TIMEOUT }
        })
    }

    fn abrir(&self, pid: u64) -> Option<Dueno> {
        let id = u32::try_from(pid).ok()?;
        // SAFETY: sin punteros; el resultado se comprueba y se envuelve.
        let proceso = unsafe { OpenProcess(self.acceso, 0, id) };
        if proceso.is_null() {
            return None;
        }
        // SAFETY: HANDLE válido que solo nosotros poseemos.
        let proceso = unsafe { OwnedHandle::from_raw_handle(proceso) };
        peer(id)
            .ok()?
            .is_image(&self.esperado)
            .then_some(Dueno { pid, proceso })
    }

    /// Cierra al dueño ya comprobado y espera a que desaparezca su ventana.
    fn terminar(&self) {
        let Some(dueno) = &self.ultimo else { return };
        // SAFETY: HANDLE vivo con permiso para terminar.
        unsafe {
            if TerminateProcess(dueno.proceso.as_raw_handle(), 1) == 0 {
                eprintln!(
                    "relevo: no se pudo cerrar el Relative colgado: {}",
                    io::Error::last_os_error()
                );
                return;
            }
            WaitForSingleObject(dueno.proceso.as_raw_handle(), 200);
        }
    }
}

/// Lado de GPUI: lee la reclamación, decide y publica su acuse.
pub struct EnlacePrincipal {
    propio: Vec<u16>,
    ajeno: Vec<u16>,
    duenos: Duenos,
    logica: Principal,
    aviso: Option<Aviso>,
    acuse: u64,
    oculto: bool,
    pinta: bool,
    origen: Instant,
}

impl EnlacePrincipal {
    /// `suplente` es el ejecutable que puede reclamar; `oculto`, cómo arranca
    /// la bandeja.
    pub fn arrancar(tuberia: &str, suplente: PathBuf, oculto: bool) -> Self {
        let ajeno = nombre(tuberia, "suplente");
        let mut duenos = Duenos::nuevo(suplente, PROCESS_TERMINATE);
        let visto = reclamacion(&ajeno, &mut duenos);
        let (logica, orden) = Principal::arrancar(0, visto);
        let mut enlace = Self {
            propio: nombre(tuberia, "principal"),
            ajeno,
            duenos,
            logica,
            aviso: None,
            acuse: orden.acuse,
            oculto,
            pinta: orden.pintar,
            origen: Instant::now(),
        };
        enlace.publicar();
        enlace
    }

    /// Si el Relative es de este proceso.
    pub fn pinta(&self) -> bool {
        self.pinta
    }

    /// Ocultar o mostrar desde la bandeja o Studio.
    pub fn oculto(&mut self, oculto: bool) {
        self.oculto = oculto;
        self.publicar();
    }

    /// Un paso. Devuelve si hay que pintar el Relative.
    pub fn paso(&mut self) -> bool {
        let ahora = u64::try_from(self.origen.elapsed().as_millis()).unwrap_or(u64::MAX);
        let visto = reclamacion(&self.ajeno, &mut self.duenos);
        let orden = self.logica.paso(ahora, visto);
        if orden.matar {
            eprintln!("relevo: el Relative nuevo no responde; se cierra");
            self.duenos.terminar();
        }
        self.acuse = orden.acuse;
        self.publicar();
        self.pinta = orden.pintar;
        self.pinta
    }

    fn publicar(&mut self) {
        let datos = [self.acuse, self.oculto.into()];
        match &self.aviso {
            Some(aviso) => {
                aviso.poner(2, datos[0]);
                aviso.poner(3, datos[1]);
            }
            // El nombre puede seguir abierto un instante; se reintenta.
            None => self.aviso = Aviso::crear(&self.propio, datos).ok(),
        }
    }
}

fn reclamacion(nombre: &[u16], duenos: &mut Duenos) -> Option<Reclamacion> {
    match leer(nombre) {
        Leido::Aviso([pid, id, latido]) if duenos.legitimo(pid) => Some(Reclamacion { id, latido }),
        _ => None,
    }
}

/// Lado del programa nuevo: reclama, late y obedece al acuse.
pub struct EnlaceSuplente {
    propio: Vec<u16>,
    ajeno: Vec<u16>,
    duenos: Duenos,
    logica: Suplente,
    reclamacion: Option<(Aviso, u64, u64)>,
    contador: u64,
}

impl EnlaceSuplente {
    /// `principal` es el ejecutable cuyo acuse vale.
    pub fn nuevo(tuberia: &str, principal: PathBuf) -> Self {
        Self {
            propio: nombre(tuberia, "suplente"),
            ajeno: nombre(tuberia, "principal"),
            duenos: Duenos::nuevo(principal, 0),
            logica: Suplente::default(),
            reclamacion: None,
            contador: 0,
        }
    }

    /// Un paso, desde el bucle que pinta: cada llamada es un latido. Si no toca
    /// enseñar la ventana se llama a `esconder` **antes** de soltar nada.
    pub fn paso(&mut self, puede: bool, esconder: impl FnOnce()) -> OrdenSuplente {
        let mut id = 0;
        if let Some((aviso, suyo, latido)) = &mut self.reclamacion {
            *latido += 1;
            aviso.poner(3, *latido);
            id = *suyo;
        }
        let principal = match leer(&self.ajeno) {
            Leido::Nada => VistoPrincipal::Ausente,
            Leido::Aviso([pid, acuse, oculto]) if self.duenos.legitimo(pid) => {
                VistoPrincipal::Presente {
                    acuse,
                    oculto: oculto != 0,
                }
            }
            _ => VistoPrincipal::Ajeno,
        };
        let orden = self.logica.paso(puede, id, principal);
        if !orden.mostrar {
            esconder();
        }
        if !orden.reclamar {
            self.reclamacion = None;
        } else if self.reclamacion.is_none() {
            self.contador += 1;
            let id = u64::from(std::process::id()) << 32 | self.contador;
            self.reclamacion = Aviso::crear(&self.propio, [id, 0])
                .ok()
                .map(|aviso| (aviso, id, 0));
        }
        orden
    }
}

#[cfg(test)]
mod tests {
    use windows_sys::Win32::Security::Authorization::{
        ConvertSecurityDescriptorToStringSecurityDescriptorW, ConvertSidToStringSidW,
        ConvertStringSidToSidW, GetSecurityInfo, SDDL_REVISION_1, SE_KERNEL_OBJECT,
    };
    use windows_sys::Win32::Security::DACL_SECURITY_INFORMATION;

    use super::*;

    fn sid_completo(texto: &str) -> String {
        let texto = wide(texto);
        let mut sid = std::ptr::null_mut();
        let mut salida = std::ptr::null_mut();
        // SAFETY: cadena terminada en NUL y salidas válidas; el sistema reserva
        // ambos con LocalAlloc.
        unsafe {
            assert_ne!(ConvertStringSidToSidW(texto.as_ptr(), &raw mut sid), 0);
            assert_ne!(ConvertSidToStringSidW(sid, &raw mut salida), 0);
            let largo = (0..256).take_while(|i| *salida.add(*i) != 0).count();
            let completo = String::from_utf16_lossy(std::slice::from_raw_parts(salida, largo));
            windows_sys::Win32::Foundation::LocalFree(salida.cast());
            windows_sys::Win32::Foundation::LocalFree(sid);
            completo
        }
    }

    fn propio(tag: &str) -> Vec<u16> {
        nombre(&format!("vantare-test-{tag}-{}", std::process::id()), "x")
    }

    #[test]
    fn el_aviso_no_se_adopta_se_lee_y_desaparece_al_soltarlo() {
        let n = propio("aviso");
        assert!(matches!(leer(&n), Leido::Nada));
        let aviso = Aviso::crear(&n, [3, 4]).expect("crear");
        let yo = u64::from(std::process::id());
        assert!(matches!(leer(&n), Leido::Aviso([pid, 3, 4]) if pid == yo));
        aviso.poner(3, 9);
        assert!(matches!(leer(&n), Leido::Aviso([_, 3, 9])));
        let segundo = Aviso::crear(&n, [1, 1]).map(drop).expect_err("ocupado");
        assert_eq!(segundo.kind(), io::ErrorKind::AlreadyExists);
        assert!(matches!(leer(&n), Leido::Aviso([_, 3, 9])), "lo pisó");
        // Otra versión del formato no se entiende.
        aviso.poner(0, VERSION + 1);
        assert!(matches!(leer(&n), Leido::Ilegible));
        drop(aviso);
        assert!(matches!(leer(&n), Leido::Nada), "quien lee lo mantuvo vivo");
    }

    #[test]
    fn solo_el_usuario_actual_tiene_acceso() {
        let aviso = Aviso::crear(&propio("acl"), [0, 0]).expect("crear");
        let mut dacl = std::ptr::null_mut();
        let mut descriptor = std::ptr::null_mut();
        // SAFETY: sección viva; punteros de salida válidos.
        let error = unsafe {
            GetSecurityInfo(
                aviso.seccion.as_raw_handle(),
                SE_KERNEL_OBJECT,
                DACL_SECURITY_INFORMATION,
                std::ptr::null_mut(),
                std::ptr::null_mut(),
                &raw mut dacl,
                std::ptr::null_mut(),
                &raw mut descriptor,
            )
        };
        assert_eq!(error, 0);
        let mut texto = std::ptr::null_mut();
        let mut largo = 0;
        // SAFETY: descriptor recién devuelto; salidas válidas.
        let bien = unsafe {
            ConvertSecurityDescriptorToStringSecurityDescriptorW(
                descriptor,
                SDDL_REVISION_1,
                DACL_SECURITY_INFORMATION,
                &raw mut texto,
                &raw mut largo,
            )
        };
        assert_ne!(bien, 0);
        // SAFETY: `largo` unidades escritas por la llamada anterior.
        let sddl =
            String::from_utf16_lossy(unsafe { std::slice::from_raw_parts(texto, largo as usize) });
        let sddl = sddl.trim_end_matches('\0');
        assert!(sddl.starts_with("D:P(A;;"), "{sddl}");
        assert_eq!(sddl.matches('(').count(), 1, "{sddl}");
        // El titular puede salir abreviado (`LA`): se compara como SID.
        let (_, titular) = sddl.rsplit_once(";;;").expect("titular");
        let yo = crate::default_pipe_name().expect("sid");
        let yo = yo.trim_start_matches("vantare-core-");
        assert_eq!(
            sid_completo(titular.trim_end_matches(')')),
            sid_completo(yo),
            "{sddl}"
        );
        // SAFETY: ambos reservados por el sistema con LocalAlloc.
        unsafe {
            windows_sys::Win32::Foundation::LocalFree(texto.cast());
            windows_sys::Win32::Foundation::LocalFree(descriptor);
        }
    }
}
