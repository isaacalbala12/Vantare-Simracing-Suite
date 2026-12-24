//! Los avisos del relevo sobre Windows: una sección de memoria por tubería y
//! lado, solo para el usuario actual, que desaparece al cerrarla su dueño. Quien
//! lee la abre, copia y cierra en cada consulta, para no mantenerla viva.
//!
//! El aviso lleva el PID de su dueño y solo cuenta si ese proceso vive y es el
//! ejecutable esperado: un proceso ajeno que ocupe el nombre no puede quitarle
//! nada a nadie.
//!
//! Hay dos formatos: el 1 es el de `vantare-relativo` (el acuse es de todo el
//! Relative) y el 2 el del motor, por tipos. El principal publica los dos; quien
//! no entiende el que lee, no cede ni enseña nada.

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

use super::sonido::{HUECOS, anotar, identidad};
use super::{
    AGONIA, Motor, OrdenMotor, OrdenPrincipal, OrdenSuplente, Principal, Reclamacion, Suplente,
    Tipos, VistoDesdeMotor, VistoPrincipal, bit,
};
use crate::pipe::{Acl, peer, wide};
use vantare_domain::widget_settings::Kind;

/// Formato del aviso. Otro número es otra versión: no se entiende.
const VERSION: u64 = 0x5652_4c56_0000_0001;
/// El del motor: lleva además la edición y los tipos.
const VERSION_MOTOR: u64 = 0x5652_4c56_0000_0002;
/// Versión, PID del dueño y tres datos; el formato 1 no usa el último.
const CAMPOS: usize = 5;
const BYTES: usize = CAMPOS * size_of::<u64>();
#[allow(clippy::cast_possible_truncation)] // cinco campos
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
        // SAFETY: sección viva; con 0 se mapea entera, y Windows da páginas enteras.
        let vista = unsafe { MapViewOfFile(seccion.as_raw_handle(), acceso, 0, 0, 0) };
        if vista.Value.is_null() {
            return Err(io::Error::last_os_error());
        }
        Ok(Self(vista))
    }

    fn campos(&self) -> &[AtomicU64; CAMPOS] {
        // SAFETY: la vista mide al menos una página, está alineada a página y vive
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

/// Abre o crea una sección solo para el usuario actual, y dice si ya existía.
fn seccion(nombre: &[u16], medida: u32) -> io::Result<(OwnedHandle, bool)> {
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
            medida,
            nombre.as_ptr(),
        );
        (seccion, GetLastError())
    };
    if seccion.is_null() {
        return Err(io::Error::last_os_error());
    }
    // SAFETY: HANDLE recién devuelto y único dueño.
    let seccion = unsafe { OwnedHandle::from_raw_handle(seccion) };
    Ok((seccion, error == ERROR_ALREADY_EXISTS))
}

fn ahora() -> std::time::Duration {
    std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .unwrap_or_default()
}

/// La tabla común de avisos ya tocados.
pub struct Sonidos {
    /// Marca de este proceso: no la comparte ni con él mismo reiniciado.
    proceso: u32,
    vista: Vista,
    /// Mientras uno de los dos la tenga abierta, la tabla existe.
    #[allow(dead_code)]
    seccion: OwnedHandle,
}

// SAFETY: la vista es memoria compartida a la que solo se accede por atómicos y
// se desmonta una vez, desde cualquier hilo.
unsafe impl Send for Sonidos {}
// SAFETY: igual.
unsafe impl Sync for Sonidos {}

impl Sonidos {
    pub fn abrir(tuberia: &str) -> io::Result<Self> {
        #[allow(clippy::cast_possible_truncation)] // 2 KB
        let medida = (HUECOS * size_of::<u64>()) as u32;
        let (seccion, _) = seccion(&nombre(tuberia, "sonidos"), medida)?;
        Ok(Self {
            proceso: identidad(&format!("{}/{}", std::process::id(), ahora().as_nanos())),
            vista: Vista::de(&seccion, FILE_MAP_WRITE | FILE_MAP_READ)?,
            seccion,
        })
    }

    /// Anota que se va a tocar y dice si toca: si ya sonó en el otro programa, no.
    pub fn toca(&self, clave: &str) -> bool {
        // SAFETY: la sección mide `HUECOS` y vive lo que `self`; solo atómicos.
        let tabla =
            unsafe { std::slice::from_raw_parts(self.vista.0.Value.cast::<AtomicU64>(), HUECOS) };
        anotar(
            tabla,
            self.proceso,
            identidad(clave),
            ahora().as_secs() / 60,
        )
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
    fn crear(nombre: &[u16], version: u64, datos: [u64; 3]) -> io::Result<Self> {
        let (seccion, ya_existia) = seccion(nombre, MEDIDA)?;
        if ya_existia {
            return Err(io::ErrorKind::AlreadyExists.into());
        }
        let vista = Vista::de(&seccion, FILE_MAP_WRITE)?;
        let campos = vista.campos();
        campos[1].store(std::process::id().into(), Ordering::Relaxed);
        campos[2].store(datos[0], Ordering::Relaxed);
        campos[3].store(datos[1], Ordering::Relaxed);
        campos[4].store(datos[2], Ordering::Relaxed);
        // La versión, al final: hasta entonces el aviso no se entiende.
        campos[0].store(version, Ordering::Release);
        Ok(Self { vista, seccion })
    }

    fn ver(&self, campo: usize) -> u64 {
        self.vista.campos()[campo].load(Ordering::Acquire)
    }

    fn poner(&self, campo: usize, valor: u64) {
        self.vista.campos()[campo].store(valor, Ordering::Release);
    }
}

/// Lo que hay bajo un nombre.
enum Leido {
    Nada,
    /// PID y los tres datos.
    Aviso([u64; 4]),
    /// Lo mismo, en el formato del motor.
    Motor([u64; 4]),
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
    let version = campos[0].load(Ordering::Acquire);
    let datos = || [1, 2, 3, 4].map(|i| campos[i].load(Ordering::Acquire));
    match version {
        VERSION => Leido::Aviso(datos()),
        VERSION_MOTOR => {
            // El acuse cambia de reclamación en varios pasos: se lee dos veces.
            let leido = datos();
            if campos[2].load(Ordering::Acquire) == leido[1] {
                Leido::Motor(leido)
            } else {
                Leido::Motor([leido[0], 0, leido[2], 0])
            }
        }
        _ => Leido::Ilegible,
    }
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

    /// Cierra al dueño ya comprobado; devuelve su proceso para saber cuándo muere.
    fn terminar(&mut self) -> Option<OwnedHandle> {
        let dueno = self.ultimo.take()?;
        // SAFETY: HANDLE vivo con permiso para terminar.
        if unsafe { TerminateProcess(dueno.proceso.as_raw_handle(), 1) } == 0 {
            eprintln!(
                "relevo: no se pudo cerrar el programa colgado: {}",
                io::Error::last_os_error()
            );
            return None;
        }
        Some(dueno.proceso)
    }
}

/// Un colgado al que se ha ordenado cerrar y lo que tiene en pantalla.
struct Moribundo {
    proceso: OwnedHandle,
    tipos: Tipos,
    desde: u64,
}

impl Moribundo {
    /// Espera un poco y dice si ya no está.
    fn ha_muerto(&self, espera: u32) -> bool {
        // SAFETY: HANDLE vivo con permiso de sincronización.
        unsafe { WaitForSingleObject(self.proceso.as_raw_handle(), espera) != WAIT_TIMEOUT }
    }
}

/// Edición y tipos, en un solo dato para leerlos a la vez.
fn juntar(edicion: u32, tipos: Tipos) -> u64 {
    u64::from(edicion) << 32 | u64::from(tipos)
}

#[allow(clippy::cast_possible_truncation)] // cada mitad cabe en 32 bits
fn separar(dato: u64) -> (u32, Tipos) {
    ((dato >> 32) as u32, dato as u32)
}

/// Los ejecutables que pueden reclamar, cada uno en su formato.
pub struct Suplentes {
    pub relativo: PathBuf,
    pub motor: PathBuf,
}

struct Reclamantes {
    relativo: Duenos,
    motor: Duenos,
    /// La última reclamación vista es del motor.
    es_motor: bool,
}

impl Reclamantes {
    fn leer(&mut self, nombre: &[u16]) -> Option<Reclamacion> {
        match leer(nombre) {
            Leido::Aviso([pid, id, latido, _]) if self.relativo.legitimo(pid) => {
                self.es_motor = false;
                Some(Reclamacion {
                    id,
                    latido,
                    edicion: 0,
                    tipos: bit(Kind::Relative),
                })
            }
            Leido::Motor([pid, id, latido, pedido]) if self.motor.legitimo(pid) => {
                self.es_motor = true;
                let (edicion, tipos) = separar(pedido);
                Some(Reclamacion {
                    id,
                    latido,
                    edicion,
                    tipos,
                })
            }
            _ => None,
        }
    }

    fn terminar(&mut self) -> Option<OwnedHandle> {
        if self.es_motor {
            self.motor.terminar()
        } else {
            self.relativo.terminar()
        }
    }
}

/// Lado del programa actual: lee la reclamación, decide y publica su acuse.
pub struct EnlacePrincipal {
    /// En el formato de `vantare-relativo` y en el del motor.
    propios: [Vec<u16>; 2],
    avisos: [Option<Aviso>; 2],
    ajeno: Vec<u16>,
    reclamantes: Reclamantes,
    logica: Principal,
    orden: OrdenPrincipal,
    moribundo: Option<Moribundo>,
    oculto: bool,
    origen: Instant,
}

impl EnlacePrincipal {
    /// `oculto`: cómo arranca la bandeja.
    pub fn arrancar(tuberia: &str, suplentes: Suplentes, oculto: bool) -> Self {
        let ajeno = nombre(tuberia, "suplente");
        let mut reclamantes = Reclamantes {
            relativo: Duenos::nuevo(suplentes.relativo, PROCESS_TERMINATE),
            motor: Duenos::nuevo(suplentes.motor, PROCESS_TERMINATE),
            es_motor: false,
        };
        let visto = reclamantes.leer(&ajeno);
        let (logica, orden) = Principal::arrancar(0, visto);
        let mut enlace = Self {
            propios: [
                nombre(tuberia, "principal"),
                nombre(tuberia, "principal-motor"),
            ],
            avisos: [None, None],
            ajeno,
            reclamantes,
            logica,
            orden,
            moribundo: None,
            oculto,
            origen: Instant::now(),
        };
        enlace.publicar();
        enlace
    }

    /// Los tipos que pinta otro.
    pub fn cedidos(&self) -> Tipos {
        self.orden.cedidos
    }

    /// Cuánto lleva sin ver avanzar el latido, según su último paso (ms).
    #[cfg(test)]
    pub(super) fn sin_latir(&self) -> u64 {
        let avance = self.logica.vista.map_or(0, |v| v.avance);
        self.logica.ultimo_paso.saturating_sub(avance)
    }

    /// Ver [`OrdenPrincipal::a_medias`].
    pub fn a_medias(&self) -> bool {
        self.orden.a_medias()
    }

    /// Ocultar o mostrar desde la bandeja o Studio.
    pub fn oculto(&mut self, oculto: bool) {
        self.oculto = oculto;
        self.publicar();
    }

    /// Un paso. Devuelve los tipos que no hay que pintar.
    pub fn paso(&mut self) -> Tipos {
        let ahora = u64::try_from(self.origen.elapsed().as_millis()).unwrap_or(u64::MAX);
        let visto = self.reclamantes.leer(&self.ajeno);
        let suyos = self.orden.cedidos;
        self.orden = self.logica.paso(ahora, visto);
        let mut espera = 0;
        if self.orden.matar {
            eprintln!("relevo: el programa nuevo no responde; se cierra");
            self.moribundo = self.reclamantes.terminar().map(|proceso| Moribundo {
                proceso,
                tipos: suyos,
                desde: ahora,
            });
            // Lo normal es que muera enseguida.
            espera = 200;
        }
        // Cargado, Windows puede tardar: hasta entonces, nada encima.
        self.moribundo = self
            .moribundo
            .take()
            .filter(|m| !m.ha_muerto(espera) && ahora.saturating_sub(m.desde) < AGONIA);
        if let Some(m) = &self.moribundo {
            self.orden = self.orden.mientras_muere(m.tipos);
        }
        self.publicar();
        self.orden.cedidos
    }

    fn publicar(&mut self) {
        let (o, oculto) = (self.orden, u64::from(self.oculto));
        let motor = self.reclamantes.es_motor;
        let acuse = |suyo: bool| if suyo { o.acuse } else { 0 };
        let datos = [
            (VERSION, [acuse(!motor), oculto, 0]),
            (
                VERSION_MOTOR,
                [acuse(motor), oculto, juntar(o.edicion, o.acusados)],
            ),
        ];
        for ((aviso, nombre), (version, datos)) in
            self.avisos.iter_mut().zip(&self.propios).zip(datos)
        {
            let Some(aviso) = aviso else {
                // El nombre puede seguir abierto un instante; se reintenta.
                *aviso = Aviso::crear(nombre, version, datos).ok();
                continue;
            };
            // Los tipos son del acuse que los acompaña: al cambiar de
            // reclamación, entre medias no hay ninguno.
            if aviso.ver(2) != datos[0] {
                aviso.poner(2, 0);
            }
            aviso.poner(4, datos[2]);
            aviso.poner(2, datos[0]);
            aviso.poner(3, datos[1]);
        }
    }
}

/// Lado de `vantare-relativo`: reclama, late y obedece al acuse.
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
            Leido::Aviso([pid, acuse, oculto, _]) if self.duenos.legitimo(pid) => {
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
            self.reclamacion = Aviso::crear(&self.propio, VERSION, [id, 0, 0])
                .ok()
                .map(|aviso| (aviso, id, 0));
        }
        orden
    }
}

/// Lado de `vantare-motor-overlays`: lo mismo, con los tipos que puede pintar.
pub struct EnlaceMotor {
    propio: Vec<u16>,
    ajeno: Vec<u16>,
    duenos: Duenos,
    logica: Motor,
    origen: Instant,
    /// El aviso, su identificador y su latido.
    reclamacion: Option<(Aviso, u64, u64)>,
    contador: u64,
    /// Abierta desde el principio: lo que toque este programa no se olvida con él.
    sonidos: Option<Sonidos>,
}

impl EnlaceMotor {
    /// `principal` es el ejecutable cuyo acuse vale.
    pub fn nuevo(tuberia: &str, principal: PathBuf) -> Self {
        Self {
            propio: nombre(tuberia, "suplente"),
            sonidos: Sonidos::abrir(tuberia).ok(),
            ajeno: nombre(tuberia, "principal-motor"),
            duenos: Duenos::nuevo(principal, 0),
            logica: Motor::default(),
            origen: Instant::now(),
            reclamacion: None,
            contador: 0,
        }
    }

    /// Si toca tocar este aviso: el programa actual no lo ha tocado ya.
    pub fn toca_sonar(&self, clave: &str) -> bool {
        self.sonidos.as_ref().is_none_or(|s| s.toca(clave))
    }

    /// Un paso, desde el bucle que pinta: cada llamada es un latido. `esconder`
    /// recibe los tipos que no toca enseñar, **antes** de soltar ninguno.
    pub fn paso(&mut self, puede: Tipos, esconder: impl FnOnce(Tipos)) -> OrdenMotor {
        let mut id = 0;
        if let Some((aviso, suyo, latido)) = &mut self.reclamacion {
            *latido += 1;
            aviso.poner(3, *latido);
            id = *suyo;
        }
        let principal = match leer(&self.ajeno) {
            Leido::Nada => VistoDesdeMotor::Ausente,
            Leido::Motor([pid, acuse, oculto, cesion]) if self.duenos.legitimo(pid) => {
                let (edicion, acusados) = separar(cesion);
                VistoDesdeMotor::Presente {
                    acuse,
                    edicion,
                    acusados,
                    oculto: oculto != 0,
                }
            }
            _ => VistoDesdeMotor::Ajeno,
        };
        let ahora = u64::try_from(self.origen.elapsed().as_millis()).unwrap_or(u64::MAX);
        let orden = self.logica.paso(ahora, puede, id, principal);
        esconder(!orden.mostrar);
        let pedido = juntar(orden.edicion, orden.tipos);
        if orden.tipos == 0 {
            self.reclamacion = None;
        } else if let Some((aviso, _, _)) = &self.reclamacion {
            aviso.poner(4, pedido);
        } else {
            self.contador += 1;
            let id = u64::from(std::process::id()) << 32 | self.contador;
            // Si la tiene `vantare-relativo`, falla y se reintenta.
            self.reclamacion = Aviso::crear(&self.propio, VERSION_MOTOR, [id, 0, pedido])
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
        let aviso = Aviso::crear(&n, VERSION, [3, 4, 5]).expect("crear");
        let yo = u64::from(std::process::id());
        assert!(matches!(leer(&n), Leido::Aviso([pid, 3, 4, 5]) if pid == yo));
        aviso.poner(3, 9);
        assert!(matches!(leer(&n), Leido::Aviso([_, 3, 9, 5])));
        let segundo = Aviso::crear(&n, VERSION, [1, 1, 1])
            .map(drop)
            .expect_err("ocupado");
        assert_eq!(segundo.kind(), io::ErrorKind::AlreadyExists);
        assert!(matches!(leer(&n), Leido::Aviso([_, 3, 9, 5])), "lo pisó");
        // Otra versión del formato no se entiende.
        aviso.poner(0, VERSION + 2);
        assert!(matches!(leer(&n), Leido::Ilegible));
        drop(aviso);
        assert!(matches!(leer(&n), Leido::Nada), "quien lee lo mantuvo vivo");
    }

    /// Cerrar un proceso no es inmediato: mientras viva, su ventana puede seguir
    /// en pantalla.
    #[test]
    fn no_se_pinta_encima_de_un_colgado_que_aun_no_ha_muerto() {
        let tuberia = format!("vantare-test-agonia-{}", std::process::id());
        let exe = std::env::current_exe().expect("exe");
        let suplentes = Suplentes {
            relativo: exe.clone(),
            motor: exe,
        };
        let mut gpui = EnlacePrincipal::arrancar(&tuberia, suplentes, false);
        // Un proceso cualquiera que espera a que le cierren la entrada.
        let mut lento = std::process::Command::new("cmd")
            .args(["/d", "/c", "pause"])
            .stdin(std::process::Stdio::piped())
            .stdout(std::process::Stdio::null())
            .spawn()
            .expect("proceso");
        let suyos = bit(Kind::Relative) | bit(Kind::Delta);
        let agoniza = |desde, proceso: &std::process::Child| {
            Some(Moribundo {
                proceso: std::os::windows::io::AsHandle::as_handle(proceso)
                    .try_clone_to_owned()
                    .expect("handle"),
                tipos: suyos,
                desde,
            })
        };
        gpui.moribundo = agoniza(0, &lento);
        assert_eq!(gpui.paso(), suyos, "pintaría encima");
        assert!(gpui.a_medias());
        lento.kill().expect("matar");
        lento.wait().expect("muerto");
        assert_eq!(gpui.paso(), 0);
        // Uno que no muere nunca no deja sin widgets para siempre.
        gpui.origen = Instant::now()
            .checked_sub(std::time::Duration::from_millis(AGONIA + 1))
            .expect("reloj");
        let yo = std::process::Command::new("cmd")
            .args(["/d", "/c", "pause"])
            .stdin(std::process::Stdio::piped())
            .stdout(std::process::Stdio::null())
            .spawn();
        let mut eterno = yo.expect("proceso");
        gpui.moribundo = agoniza(0, &eterno);
        assert_eq!(gpui.paso(), 0);
        eterno.kill().expect("matar");
        eterno.wait().expect("muerto");
    }

    #[test]
    fn solo_el_usuario_actual_tiene_acceso() {
        let aviso = Aviso::crear(&propio("acl"), VERSION, [0, 0, 0]).expect("crear");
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
