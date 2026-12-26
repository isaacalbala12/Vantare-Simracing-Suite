//! El bucle del programa: de la tubería, los ficheros y Windows a la mesa.
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};
use std::thread::JoinHandle;
use std::time::{Duration, Instant};

use vantare_domain::motion_policy::MotionPolicy;
use vantare_ipc::layout::{Document, Layout, Presentation};
use vantare_ipc::relevo::EnlaceMotor;
use vantare_ipc::{Demand, Photo};
use windows::Win32::UI::HiDpi::{
    DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2, SetProcessDpiAwarenessContext,
};

use super::derechos::Derechos;
use super::lienzo::Taller;
use super::mesa::{Cesion, Mesa, Turno};
use super::opciones::Opciones;
use super::pantallas::{Ventanas, monitores};
use super::sonido::{Altavoz, Calendario};
use super::unica::Unica;
use crate::datos::conducta;
use crate::datos::demo::{self, Demo};
use crate::datos::disposicion::Monitor;
use crate::datos::fuente::Canal;
use crate::escena::capas::Instante;
use crate::plataforma::{Avisador, Bucle, Suceso, reloj};

/// Cada cuánto se miran disposición, mostrar/ocultar y derechos.
const REVISION: f64 = 0.25;
/// Cada cuánto se mira si el programa actual ya ha soltado lo cedido.
const ESPERA_ACUSE: f64 = 0.05;
/// Cada cuánto se mira una tecla elegida, como el programa actual.
const TECLA: f64 = 0.032;
/// Cada cuánto se repinta lo mismo para que la plataforma mire la gráfica.
const VIGILANCIA: f64 = 0.5;

/// Lo que comparten el bucle y el hilo que lee la tubería. Una sola lectura y
/// una sola descompresión por foto: los widgets reciben el mismo `Arc`.
#[derive(Default)]
pub(super) struct Buzon {
    pub(super) foto: Mutex<Option<Photo>>,
    demanda: Mutex<Option<Demand>>,
    pub(super) cerrar: AtomicBool,
    incompatible: AtomicBool,
}

impl Buzon {
    fn leer(&self, mut canal: Canal, aviso: &Avisador) {
        let mut avisado = false;
        while !self.cerrar.load(Ordering::Relaxed) {
            let distinta = canal.incompatible();
            self.incompatible.store(distinta, Ordering::Relaxed);
            if !avisado && distinta {
                eprintln!("Componentes incompatibles. Reinstala la misma versión de Vantare");
                avisado = true;
            }
            if let Some(nueva) = self.demanda.lock().ok().and_then(|mut d| d.take())
                && let Err(e) = canal.pedir(nueva)
            {
                eprintln!("demanda: {e}");
            }
            if let Some(foto) = canal.siguiente(Duration::from_millis(100)) {
                if let Ok(mut b) = self.foto.lock() {
                    *b = Some(foto);
                }
                if let Err(e) = aviso.avisar() {
                    eprintln!("aviso del lector: {e}");
                    return;
                }
            }
        }
    }
}

/// EOF del supervisor. El hilo muere con el proceso.
fn atender_cierre(buzon: Arc<Buzon>, aviso: Avisador) {
    std::thread::spawn(move || {
        match std::io::copy(&mut std::io::stdin().lock(), &mut std::io::sink()) {
            Ok(_) => {
                buzon.cerrar.store(true, Ordering::Relaxed);
                if let Err(e) = aviso.avisar() {
                    eprintln!("aviso de cierre: {e}");
                }
            }
            Err(e) => eprintln!("stdin falló: {e}"),
        }
    });
}

/// La disposición guardada; sin fichero, la de partida (nunca en producto).
fn disposicion_actual(
    documento: Option<&Document>,
    producto: bool,
    monitores: &[Monitor],
) -> Layout {
    let guardada = documento.filter(|d| d.exists()).map(Document::layout);
    conducta::disposicion_actual(guardada, producto, monitores)
}

/// La misma regla que `MotionPolicy` del host actual: manda la disposición y,
/// si no dice nada, la apariencia.
fn reducido(layout: &Layout, apariencia: Option<&Path>, ultimo_error: &mut String) -> bool {
    let legado = apariencia
        .map(vantare_ipc::motion_policy::load)
        .and_then(|carga| match carga {
            Ok(politica) => Some(politica),
            Err(e) => {
                if e != *ultimo_error {
                    eprintln!("{e}");
                    *ultimo_error = e;
                }
                None
            }
        })
        .unwrap_or_default();
    MotionPolicy::select(layout.reduced_motion, legado).0
}

/// La carrera sintética de `--demo`.
struct Rodaje {
    demo: Demo,
    indice: u32,
    siguiente: f64,
}

pub(super) struct Programa<T: Taller> {
    pub(super) mesa: Mesa<T>,
    documento: Option<Document>,
    presentacion: Option<Presentation>,
    apariencia: Option<PathBuf>,
    aviso_apariencia: String,
    derechos: Option<Derechos>,
    rodaje: Option<Rodaje>,
    calendario: Option<Calendario>,
    producto: bool,
    pub(super) buzon: Arc<Buzon>,
    pub(super) monitores: fn() -> Vec<Monitor>,
    pantallas_cambiadas: bool,
}

/// Lo que solo existe contra el núcleo de verdad: permisos, relevo y lector.
struct Conexion {
    derechos: Option<Derechos>,
    cesion: Option<Box<dyn Cesion>>,
    canal: Canal,
}

fn conectar(o: &Opciones) -> Result<Conexion, String> {
    let nombre = match &o.comunes.tuberia {
        Some(nombre) => nombre.clone(),
        None => vantare_ipc::default_pipe_name().map_err(|e| e.to_string())?,
    };
    // El aviso solo existe en esa compilación: el empaquetado lo busca en los bytes.
    #[cfg(feature = "desarrollo-sin-derechos")]
    println!("COMPILACIÓN DE DESARROLLO: sin comprobación de derechos");
    #[cfg(feature = "desarrollo-sin-derechos")]
    let derechos = None;
    #[cfg(not(feature = "desarrollo-sin-derechos"))]
    let derechos = Some(Derechos::nuevos(&nombre, o.comunes.nucleo.clone()));
    let mut cesion: Option<Box<dyn Cesion>> = None;
    if releva(o) {
        let actual = std::env::current_exe()
            .map_err(|e| e.to_string())?
            .with_file_name("vantare-overlays.exe");
        cesion = Some(Box::new(EnlaceMotor::nuevo(&nombre, actual)));
    }
    Ok(Conexion {
        derechos,
        cesion,
        canal: Canal::abrir(Some(&nombre))?,
    })
}

/// Solo en producto convive con el programa actual (#3048). La ventana de OBS
/// no le quita widgets a nadie ni espera cesiones: pinta junto a quien pinte.
pub(super) fn releva(o: &Opciones) -> bool {
    o.comunes.producto && !o.obs
}

/// # Errors
/// Lo que impide arrancar o seguir: disposición ilegible, tubería o gráfica.
pub fn ejecutar(o: &Opciones) -> Result<(), String> {
    // SAFETY: antes de crear ventanas o consultar monitores; si ya estaba fijado, se ignora.
    let _ya_fijado =
        unsafe { SetProcessDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2) };
    let mut ventanas = Ventanas::default();
    ventanas.obs = o.obs;
    if o.obs {
        montar(o, Unica::nueva(ventanas))
    } else {
        montar(o, ventanas)
    }
}

fn montar<T: Taller>(o: &Opciones, taller: T) -> Result<(), String> {
    // La demostración no lee la disposición del usuario salvo que se le dé.
    let ruta = match (&o.comunes.layout, o.comunes.demo) {
        (Some(ruta), _) => Some(ruta.clone()),
        (None, true) => None,
        (None, false) => Some(vantare_ipc::layout::default_path().map_err(|e| e.to_string())?),
    };
    let documento = ruta
        .clone()
        .map(Document::open)
        .transpose()
        .map_err(|e| format!("disposición: {e}"))?;
    let presentacion = ruta
        .as_deref()
        .map(Presentation::watch)
        .transpose()
        .map_err(|e| format!("disposición: {e}"))?;
    let bucle = Bucle::nuevo().map_err(|e| e.to_string())?;
    let buzon = Arc::<Buzon>::default();
    if o.comunes.control_stdin {
        atender_cierre(buzon.clone(), bucle.avisador());
    }
    let (derechos, cesion, canal) = if o.comunes.demo {
        (None, None, None)
    } else {
        let c = conectar(o)?;
        (c.derechos, c.cesion, Some(c.canal))
    };
    let rodaje = o
        .comunes
        .demo
        .then(Demo::nueva)
        .transpose()?
        .map(|demo| Rodaje {
            demo,
            indice: 0,
            siguiente: 0.0,
        });
    let mut mesa = Mesa::nueva(
        taller,
        &o.widgets,
        o.comunes.producto,
        derechos.is_some(),
        cesion,
    );
    mesa.oculto = o.comunes.start_hidden;
    let mut altavoz = Altavoz::default();
    mesa.altavoz = Box::new(move |s| altavoz.tocar(s));
    let pantallas = monitores();
    let layout = disposicion_actual(documento.as_ref(), o.comunes.producto, &pantallas);
    let ahora = reloj().map_err(|e| e.to_string())?.0;
    mesa.disponer(layout, pantallas, false, ahora);
    let lector = canal
        .map(|mut canal| {
            canal.pedir(mesa.demanda())?;
            let (buzon, aviso) = (buzon.clone(), bucle.avisador());
            Ok::<_, String>(std::thread::spawn(move || buzon.leer(canal, &aviso)))
        })
        .transpose()?;
    let mut programa = Programa {
        documento,
        presentacion,
        apariencia: std::env::var_os("VANTARE_APPEARANCE_FILE").map(PathBuf::from),
        derechos,
        rodaje,
        calendario: ruta.as_deref().map(Calendario::junto_a),
        producto: o.comunes.producto,
        ..Programa::nuevo(mesa, buzon)
    };
    programa.correr(&bucle, lector.as_ref())?;
    programa.buzon.cerrar.store(true, Ordering::Relaxed);
    programa.mesa.cerrar();
    if let Some(hilo) = lector
        && hilo.join().is_err()
    {
        eprintln!("el lector de la tubería terminó con pánico");
    }
    Ok(())
}

impl<T: Taller> Programa<T> {
    /// Sin ficheros, derechos ni calendario.
    pub(super) fn nuevo(mesa: Mesa<T>, buzon: Arc<Buzon>) -> Self {
        Self {
            mesa,
            documento: None,
            presentacion: None,
            apariencia: None,
            aviso_apariencia: String::new(),
            derechos: None,
            rodaje: None,
            calendario: None,
            producto: false,
            buzon,
            monitores,
            pantallas_cambiadas: false,
        }
    }

    pub(super) fn correr(
        &mut self,
        bucle: &Bucle,
        lector: Option<&JoinHandle<()>>,
    ) -> Result<(), String> {
        let mut siguiente_revision = 0.0;
        let mut siguiente_vigilancia = 0.0;
        let mut turno = Turno::default();
        while !self.buzon.cerrar.load(Ordering::Relaxed) {
            let ahora = reloj().map_err(|e| e.to_string())?.0;
            if let Some(foto) = self.recoger(ahora) {
                self.mesa.traer(&foto.demand);
                self.mesa.llega(&foto.snapshot, ahora, Instant::now());
            }
            if ahora >= siguiente_revision {
                siguiente_revision = ahora + REVISION;
                self.revisar(ahora);
            }
            let (documento, producto) = (self.documento.as_ref(), self.producto);
            let monitores = self.monitores;
            self.mesa.recuperar(ahora, || {
                let pantallas = monitores();
                let layout = disposicion_actual(documento, producto, &pantallas);
                (layout, pantallas)
            })?;
            if ahora >= siguiente_vigilancia {
                siguiente_vigilancia = ahora + VIGILANCIA;
                self.mesa.repasar();
                if let Some(c) = self.calendario.as_ref().filter(|_| self.mesa.con_agenda()) {
                    self.mesa.agenda(&c.carreras(ahora), ahora);
                }
            }
            let datos = !self.buzon.incompatible.load(Ordering::Relaxed)
                && lector.is_some_and(|hilo| !hilo.is_finished());
            let esperando = self.mesa.relevar(datos, ahora);
            let con_tecla = self
                .mesa
                .teclas(&vantare_ipc::shortcut::function_key_down, ahora);
            self.mesa.pintar(ahora);
            if self.mesa.hay_fallo() {
                continue;
            }
            let mut limite = siguiente_revision.min(siguiente_vigilancia);
            if esperando {
                limite = limite.min(ahora + ESPERA_ACUSE);
            }
            if con_tecla {
                limite = limite.min(ahora + TECLA);
            }
            if let Some(r) = &self.rodaje {
                limite = limite.min(r.siguiente);
            }
            let refresco = self.mesa.requiere_refresco();
            let suceso = if self.mesa.hay_ventana() {
                bucle.esperar_plazo(refresco, Some(Instante(limite)))
            } else {
                bucle.dormir((limite - ahora).max(0.01))
            };
            let suceso = match suceso {
                Ok(suceso) => suceso,
                Err(e) => {
                    eprintln!("espera: {e}");
                    self.mesa.perder_todas(&e.to_string());
                    std::thread::sleep(Duration::from_millis(10));
                    continue;
                }
            };
            match suceso {
                Suceso::Cerrar => break,
                Suceso::Fotograma(t) => {
                    turno.hecho(t.0);
                    self.mesa.avanzar(t);
                }
                Suceso::PantallasCambiadas => {
                    self.pantallas_cambiadas = true;
                    siguiente_revision = 0.0;
                }
                // La foto nueva se recoge al empezar la vuelta.
                Suceso::ModeloNuevo | Suceso::FicheroCambiado(_) => {
                    let t = reloj().map_err(|e| e.to_string())?;
                    if turno.vencido(t.0, refresco) {
                        turno.hecho(t.0);
                        self.mesa.avanzar(t);
                    }
                }
            }
        }
        Ok(())
    }

    fn recoger(&mut self, ahora: f64) -> Option<Photo> {
        if let Some(r) = self.rodaje.as_mut().filter(|r| ahora >= r.siguiente) {
            if f64::from(r.indice) * demo::PASO_S >= demo::DURACION_S {
                r.indice = 0;
                self.mesa.estrenar();
            }
            let foto = r.demo.foto(f64::from(r.indice) * demo::PASO_S);
            r.indice += 1;
            r.siguiente = ahora + demo::PASO_S;
            return Some(Photo::full(Arc::new(foto)));
        }
        self.buzon.foto.lock().ok().and_then(|mut b| b.take())
    }

    /// Cuatro veces por segundo: disposición, pantallas, movimiento reducido,
    /// mostrar u ocultar, permisos y lo que caduca solo.
    fn revisar(&mut self, ahora: f64) {
        let mut cambiada = false;
        if let Some(d) = &mut self.documento {
            match d.poll() {
                Ok(nueva) => cambiada = nueva,
                Err(e) => eprintln!("disposición no válida; se conserva la anterior: {e}"),
            }
        }
        let pantallas = std::mem::take(&mut self.pantallas_cambiadas);
        if cambiada || pantallas {
            let monitores = (self.monitores)();
            let layout = disposicion_actual(self.documento.as_ref(), self.producto, &monitores);
            self.mesa.disponer(layout, monitores, pantallas, ahora);
            if let Ok(mut pedida) = self.buzon.demanda.lock() {
                *pedida = Some(self.mesa.demanda());
            }
        }
        let reducido = reducido(
            &self.mesa.layout,
            self.apariencia.as_deref(),
            &mut self.aviso_apariencia,
        );
        self.mesa.reducir(reducido, ahora);
        if let Some(p) = &mut self.presentacion {
            match p.poll() {
                Ok(Some(mostrar)) => {
                    self.mesa.oculto = !mostrar;
                    self.mesa.repasar();
                }
                Ok(None) => {}
                Err(e) => eprintln!("mostrar/ocultar: {e}"),
            }
        }
        if let Some(d) = &mut self.derechos {
            d.revisar(self.mesa.tipos());
            self.mesa.completar(|tipo| d.completo(tipo), ahora);
            self.mesa.permisos(|tipo| d.permite(tipo), ahora);
        }
        self.mesa.caducar(ahora);
    }
}
