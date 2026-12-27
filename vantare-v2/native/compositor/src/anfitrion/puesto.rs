//! Un widget de la disposición con su ventana. Todo lo que ejecuta código del
//! widget o lo pinta va protegido: un pánico apaga este puesto y ningún otro.
use std::panic::{AssertUnwindSafe, catch_unwind};
use std::rc::Rc;
use std::sync::Arc;

use serde_json::{Value, json};
use vantare_domain::format::{Language, Preferences, waiting_text};
use vantare_domain::session_alerts::CalendarInput;
use vantare_domain::widget_settings::{Kind, Settings};
use vantare_domain::{Snapshot, SourceState};
use vantare_ipc::Demand;
use vantare_ipc::layout::{Instance, Layout};

use super::confianza::{Confianza, Gasto, Lentitud, Paso};
use super::lienzo::{Fallo, Lienzo, Superficie, Taller, grafica};
use crate::datos::conducta::{self, Cambio, Contenido, REINTENTO_S, Ritmo, Salud};
use crate::datos::disposicion::{self, Monitor, Sitio};
use crate::escena::Escena;
use crate::escena::capas::Instante;
use crate::widgets::{Dado, Definicion, Momento, Sonido, Widget};

/// Lo que puede tardar en pintarse por primera vez una instancia nueva sin que
/// su tipo se dé por averiado.
const ESTRENO_S: f64 = 0.4;
/// A la tercera ventana perdida seguida se sospecha de la gráfica común.
const SOSPECHA: u32 = 3;
/// Avisos ya dados que se recuerdan de cada widget.
const DADOS: usize = 64;

const SIN_SITIO: Sitio = Sitio {
    x: 0,
    y: 0,
    ancho: 1,
    alto: 1,
    zoom: 1.0,
};

/// Lo que es igual para todos los puestos al pintar.
#[derive(Clone, Copy)]
pub struct Escaparate<'a> {
    pub layout: &'a Layout,
    pub producto: bool,
    pub oculto: bool,
}

/// Cómo ha ido el pintado de un puesto.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Pintado {
    Bien,
    /// Lo que se ve no está al día: quien lo tenga cedido debe recuperarlo.
    Atrasado,
}

pub struct Puesto<S> {
    pub instancia: Instance,
    prefs: Preferences,
    definicion: &'static Definicion,
    /// `None`: apagado por un pánico.
    widget: Option<Box<dyn Widget>>,
    pub lienzo: Option<Lienzo<S>>,
    pub salud: Salud,
    sitio: Sitio,
    /// Su desplegable cuelga a la izquierda.
    izquierda: bool,
    /// Cae en algún monitor.
    dentro: bool,
    ritmo: Ritmo,
    /// La última foto recibida manda en la visibilidad; la pintada, en la
    /// tabla, a la frecuencia elegida para el widget.
    ultima: Option<Arc<Snapshot>>,
    /// La última en marcha: sin ella, al volver de estar oculto en pausa se
    /// vería la tabla de antes de ocultarse.
    viva: Option<Arc<Snapshot>>,
    foto: Option<Arc<Snapshot>>,
    /// Lo que llega trae todo lo que pide este widget.
    cubre: bool,
    /// Lo último calculado no lo traía todo: el widget no puede recordar nada de ello.
    a_medias: bool,
    tabla: Option<Rc<Value>>,
    /// Lo que ha pedido que suene y todavía no ha recogido la mesa.
    sonidos: Vec<Sonido>,
    /// Los avisos que ya ha dado: sobreviven al widget.
    dados: Vec<Dado>,
    /// Se ve algo de este widget; si no, ni se calcula ni se pinta.
    visible: bool,
    /// Hay foto o ajustes que la tabla todavía no recoge.
    sin_calcular: bool,
    /// Cuándo se calculó por última vez.
    calculado: f64,
    /// Ya se ha pintado oculto: no hay más que hacer hasta que se vea.
    escondido: bool,
    confianza: Confianza,
    /// Época y sesión: en otra se le vuelve a dar confianza.
    sesion: Option<(u64, u64)>,
    lentitud: Lentitud,
    /// Lo que ha gastado de procesador en esta vuelta.
    tarda: f64,
    permitido: bool,
    /// El derecho incluye lo de pago de este tipo.
    completo: bool,
    reducido: bool,
    pub pendiente: bool,
    rehacer: bool,
    /// La `version_de_receta` de la última tabla.
    version: usize,
    /// La ventana se ha perdido y todavía no se ha atendido.
    pub fallo: Option<String>,
    perdidas: u32,
    proximo_intento: f64,
    /// Desde cuándo se ve en la disposición.
    desde: f64,
    estado: &'static str,
}

fn mensaje(panico: &(dyn std::any::Any + Send)) -> &str {
    panico
        .downcast_ref::<&str>()
        .copied()
        .or_else(|| panico.downcast_ref::<String>().map(String::as_str))
        .unwrap_or("sin mensaje")
}

fn sin_acceso(idioma: Language) -> &'static str {
    match idioma {
        Language::Es => "Inicia sesión en Vantare para ver tus overlays",
        Language::En => "Sign in to Vantare to see your overlays",
    }
}

impl<S: Superficie> Puesto<S> {
    pub fn nuevo(
        definicion: &'static Definicion,
        instancia: &Instance,
        prefs: Preferences,
        monitores: &[Monitor],
        reducido: bool,
        (permitido, completo): (bool, bool),
        ahora: f64,
    ) -> Self {
        let mut puesto = Self {
            instancia: instancia.clone(),
            prefs,
            definicion,
            widget: None,
            lienzo: None,
            salud: Salud::default(),
            sitio: SIN_SITIO,
            izquierda: false,
            dentro: false,
            ritmo: Ritmo::default(),
            ultima: None,
            viva: None,
            foto: None,
            cubre: true,
            a_medias: false,
            tabla: None,
            sonidos: Vec::new(),
            dados: Vec::new(),
            visible: false,
            sin_calcular: false,
            calculado: f64::MIN,
            escondido: false,
            confianza: Confianza::default(),
            sesion: None,
            lentitud: Lentitud::default(),
            tarda: 0.0,
            permitido,
            completo,
            reducido,
            pendiente: true,
            rehacer: false,
            version: 0,
            fallo: None,
            perdidas: 0,
            proximo_intento: 0.0,
            desde: ahora,
            estado: "",
        };
        puesto.estrenar();
        (puesto.sitio, puesto.dentro) = puesto.colocar(monitores);
        puesto
    }

    pub fn tipo(&self) -> Kind {
        self.definicion.tipo
    }

    /// Lo que está haciendo, como se anota en la salida.
    #[cfg(test)]
    pub fn estado(&self) -> &'static str {
        self.estado
    }

    #[cfg(test)]
    pub fn tabla(&self) -> Option<&Value> {
        self.tabla.as_deref()
    }

    pub fn apagado(&self) -> bool {
        self.widget.is_none()
    }

    /// Un widget sin recuerdos, con los ajustes de ahora.
    pub fn estrenar(&mut self) {
        let nuevo = catch_unwind(AssertUnwindSafe(|| {
            let mut widget = (self.definicion.nuevo)();
            widget.ajustar(&self.instancia.settings, self.prefs);
            widget.completar(self.completo);
            widget.lado(self.izquierda);
            widget.recordar(&self.dados);
            widget
        }));
        match nuevo {
            Ok(widget) => self.widget = Some(widget),
            Err(p) => self.apagar(mensaje(&*p)),
        }
    }

    /// Fuera de pantalla hasta que cambien sus ajustes.
    pub fn apagar(&mut self, motivo: &str) {
        eprintln!(
            "{}: el widget ha fallado y se apaga; los demás siguen: {motivo}",
            self.instancia.id
        );
        (self.widget, self.lienzo) = (None, None);
        self.olvidar();
        self.fallo = None;
        self.salud = Salud::default();
    }

    fn olvidar(&mut self) {
        (self.tabla, self.foto, self.ultima, self.viva) = (None, None, None, None);
        self.sin_calcular = false;
    }

    fn con_widget<R>(&mut self, usar: impl FnOnce(&mut dyn Widget) -> R) -> Option<R> {
        let widget = self.widget.as_deref_mut()?;
        match catch_unwind(AssertUnwindSafe(|| usar(widget))) {
            Ok(r) => Some(r),
            Err(p) => {
                self.apagar(mensaje(&*p));
                None
            }
        }
    }

    /// Sitio de la ventana y si la instancia cae en algún monitor. De paso el
    /// widget sabe hacia qué lado cuelga su desplegable.
    fn colocar(&mut self, monitores: &[Monitor]) -> (Sitio, bool) {
        let medidas = self.con_widget(|w| (w.tamano(), w.colgante(), w.caja_del_hub()));
        let sitio = medidas.and_then(|(tamano, colgante, caja)| {
            disposicion::sitio_colgante(&self.instancia, tamano, colgante, caja, monitores)
        });
        if let Some((_, izquierda)) = sitio {
            self.izquierda = izquierda;
            self.con_widget(|w| w.lado(izquierda));
        }
        (sitio.map_or(SIN_SITIO, |(s, _)| s), sitio.is_some())
    }

    fn calcular(&mut self, ahora: f64) {
        let Some(foto) = self.foto.clone() else {
            self.tabla = None;
            return;
        };
        self.pendiente = true;
        self.sin_calcular = !self.visible;
        if !self.visible {
            return;
        }
        // Añadido en pausa, lo congelaría sin sus datos hasta reanudar.
        if std::mem::replace(&mut self.a_medias, !self.cubre) && self.cubre {
            self.estrenar();
        }
        let momento = Momento {
            ahora,
            zoom: self.sitio.zoom,
            reducido: self.reducido,
        };
        let gasto = Gasto::empezar();
        let hecho = self.con_widget(|w| (w.modelo(&foto, momento), w.version_de_receta()));
        if let Some((_, version)) = hecho {
            self.rehacer |= std::mem::replace(&mut self.version, version) != version;
        }
        self.tabla = hecho.map(|(m, _)| Rc::new(m));
        let pedidos = self.con_widget(|w| w.sonidos()).unwrap_or_default();
        self.sonidos.extend(pedidos);
        let dados = self.con_widget(|w| w.dados()).unwrap_or_default();
        self.dados.extend(dados);
        let sobran = self.dados.len().saturating_sub(DADOS);
        self.dados.drain(..sobran);
        self.calculado = ahora;
        self.tarda += gasto.segundos();
    }

    /// Si se ve ahora mismo. Al volver a verse se pone al día: primero con la
    /// última foto en marcha, un segundo atrás para que no destelle lo que pasó
    /// mientras no se veía.
    fn mirar(&mut self, e: Escaparate<'_>, ahora: f64) {
        let visible = !e.oculto
            && self.dentro
            && conducta::contenido(e.producto, self.permitido) != Contenido::Nada
            && disposicion::se_ve(&self.instancia, e.layout, self.ultima.as_deref());
        let vuelve = visible && !self.visible;
        self.visible = visible;
        if vuelve && self.sin_calcular {
            if let Some(viva) = self.viva.clone().filter(|_| self.permitido) {
                let momento = Momento {
                    ahora: (ahora - 1.0).max(self.calculado),
                    zoom: self.sitio.zoom,
                    reducido: self.reducido,
                };
                self.con_widget(|w| w.modelo(&viva, momento));
            }
            self.calcular(ahora);
        }
    }

    /// Lo tiene el programa actual para el resto de la sesión.
    pub fn retirado(&self) -> bool {
        self.confianza.agotada()
    }

    /// Se puede pedir: no acaba de fallar.
    pub fn de_fiar(&self, ahora: f64) -> bool {
        self.confianza.hay(ahora)
    }

    /// Ha dejado de pintar bien, y no por culpa de la gráfica de todos.
    pub fn tropezar(&mut self, ahora: f64) {
        if self.confianza.tropezar(ahora) {
            eprintln!(
                "{}: falla una y otra vez; se queda con el programa actual hasta que cambien \
                 sus ajustes o la sesión",
                self.instancia.id
            );
        }
    }

    /// Lo que ha tardado en esta vuelta: si frena a los demás, se apaga.
    pub fn cronometrar(&mut self) {
        let tarda = std::mem::take(&mut self.tarda);
        if tarda == 0.0 || self.apagado() {
            return;
        }
        match self.lentitud.anotar(tarda) {
            Paso::Bien => {}
            Paso::Aviso => eprintln!(
                "{}: va lento ({:.0} ms en una foto) y frena a los demás",
                self.instancia.id,
                tarda * 1000.0
            ),
            Paso::Apagar => {
                self.apagar(&format!("va lento: {:.0} ms en una foto", tarda * 1000.0));
            }
        }
    }

    pub fn llega(
        &mut self,
        nueva: &Arc<Snapshot>,
        e: Escaparate<'_>,
        ahora: f64,
        instante: std::time::Instant,
        ocupada: &mut bool,
    ) {
        let layout = e.layout;
        let sesion = (nueva.epoch, nueva.state.session.id.0);
        if self.sesion.replace(sesion).is_some_and(|s| s != sesion) {
            self.confianza = Confianza::default();
        }
        if self.apagado() || self.retirado() && e.producto {
            return;
        }
        let cambia = disposicion::se_ve(&self.instancia, layout, Some(nueva))
            != disposicion::se_ve(&self.instancia, layout, self.ultima.as_deref());
        self.ultima = Some(nueva.clone());
        if nueva.state.source_state == SourceState::Live && self.cubre {
            self.viva = Some(nueva.clone());
        }
        self.mirar(e, ahora);
        if self.permitido
            && self
                .ritmo
                .toca_repartido(layout, &self.instancia, nueva, cambia, instante, ocupada)
        {
            self.foto = Some(nueva.clone());
            self.calcular(ahora);
        }
    }

    /// Si lo que llega trae todo lo que pide con estos ajustes.
    pub fn cubrir(&mut self, traida: &Demand, instancia: &Instance) {
        self.cubre = traida.covers(&conducta::demanda_de(&[instancia]));
        if !self.cubre {
            self.viva = None;
        }
    }

    /// Mira su tecla, si se ve y la tiene. Dice si la tiene.
    pub fn tecla(&mut self, pulsada: &dyn Fn(&str) -> bool, ahora: f64) -> bool {
        if !self.visible {
            return false;
        }
        let cambia = self.con_widget(|w| w.tecla(pulsada)).flatten();
        if cambia == Some(true) {
            self.calcular(ahora);
        }
        cambia.is_some()
    }

    /// Otra disposición u otras pantallas.
    pub fn disponer(
        &mut self,
        instancia: &Instance,
        prefs: Preferences,
        monitores: &[Monitor],
        pantallas: bool,
        ahora: f64,
    ) {
        let otros = self.instancia.settings != instancia.settings || self.prefs != prefs;
        let zoom = self.sitio.zoom;
        if instancia.visible && !self.instancia.visible {
            self.desde = ahora;
        }
        self.instancia.clone_from(instancia);
        self.prefs = prefs;
        if otros {
            self.confianza = Confianza::default();
            self.lentitud = Lentitud::default();
        }
        if self.apagado() {
            if !otros {
                return;
            }
            self.estrenar();
        } else {
            self.con_widget(|w| w.ajustar(&instancia.settings, prefs));
        }
        let (nuevo, dentro) = self.colocar(monitores);
        // Con otra disposición, lo rechazado merece otro intento.
        self.salud.olvidar_rechazo();
        let otros = otros || zoom.to_bits() != nuevo.zoom.to_bits();
        let mut cambio = conducta::cambio((self.sitio, &false), (nuevo, &otros));
        if pantallas {
            // Windows puede haber movido la ventana por su cuenta.
            let real = self.lienzo.as_ref().and_then(|l| l.superficie.sitio_real());
            cambio = conducta::tras_pantallas(cambio, real, nuevo);
        }
        let version = self
            .con_widget(|w| w.version_de_receta())
            .unwrap_or_default();
        self.rehacer |= cambio == Cambio::Rehacer || self.version != version;
        self.version = version;
        if let Some(l) = &mut self.lienzo {
            let movido = match cambio {
                Cambio::Mover => l.mover(nuevo),
                Cambio::Nada | Cambio::Rehacer => Ok(()),
            };
            let movido = movido.and_then(|()| if pantallas { l.pantallas() } else { Ok(()) });
            if let Err(Fallo::Grafica(e) | Fallo::Modelo(e)) = movido {
                self.fallo = Some(e);
            }
            l.superficie.opacidad(instancia.opacity);
        }
        (self.sitio, self.dentro) = (nuevo, dentro);
        if self.permitido {
            self.foto.clone_from(&self.ultima);
        }
        self.calcular(ahora);
        self.pendiente = true;
    }

    pub fn reducir(&mut self, reducido: bool, ahora: f64) {
        self.reducido = reducido;
        if let Some(l) = &mut self.lienzo {
            l.reducido = reducido;
        }
        self.calcular(ahora);
        self.pendiente = true;
    }

    /// Los permisos de ahora. Devuelve si los acaba de perder.
    pub fn permitir(&mut self, permitido: bool, ahora: f64) -> bool {
        if self.permitido == permitido {
            return false;
        }
        self.permitido = permitido;
        self.pendiente = true;
        if permitido {
            self.foto.clone_from(&self.ultima);
            self.calcular(ahora);
        } else {
            // Nada de antes vuelve a verse al recuperarlos.
            self.olvidar();
            if !self.apagado() {
                self.estrenar();
            }
        }
        !permitido
    }

    /// Lo de pago, ganado o perdido en marcha. Si cambia lo que se ve, la tabla
    /// y la ventana de antes se tiran: se rehacen sin reiniciar.
    pub fn completar(&mut self, completo: bool, monitores: &[Monitor], ahora: f64) {
        if self.completo == completo {
            return;
        }
        self.completo = completo;
        if self.con_widget(|w| w.completar(completo)) != Some(true) {
            return;
        }
        (self.tabla, self.foto, self.lienzo) = (None, None, None);
        self.proximo_intento = ahora;
        self.escondido = false;
        (self.sitio, self.dentro) = self.colocar(monitores);
        self.version = self
            .con_widget(|w| w.version_de_receta())
            .unwrap_or_default();
        self.pendiente = true;
        if self.permitido {
            self.foto.clone_from(&self.ultima);
            self.calcular(ahora);
        }
    }

    /// Una foto que llegó antes de que existiera este puesto.
    pub fn heredar(&mut self, foto: Option<&Arc<Snapshot>>, ahora: f64) {
        self.ultima = foto.cloned();
        if self.permitido {
            self.foto.clone_from(&self.ultima);
            self.calcular(ahora);
        }
    }

    /// Destellos y pulso caducan sin foto nueva.
    pub fn caducar(&mut self, ahora: f64) {
        if self.con_widget(|w| w.activo()) == Some(true) {
            self.calcular(ahora);
        }
    }

    /// Las carreras del calendario, a quien le interesen.
    pub fn agenda(&mut self, carreras: &[CalendarInput], ahora: f64) {
        if self.permitido && self.con_widget(|w| w.agenda(carreras, ahora)) == Some(true) {
            self.calcular(ahora);
        }
    }

    pub fn sonidos(&mut self) -> Vec<Sonido> {
        std::mem::take(&mut self.sonidos)
    }

    /// Le hace falta una ventana: la que nunca se ha visto no se abre.
    pub fn quiere_ventana(&self, ahora: f64) -> bool {
        self.lienzo.is_none()
            && !self.apagado()
            && self.instancia.visible
            && ahora >= self.proximo_intento
    }

    /// La ventana se ha perdido. Devuelve si hay que sospechar de la gráfica.
    pub fn perder(&mut self, ahora: f64) -> bool {
        self.lienzo = None;
        self.escondido = false;
        self.salud.perdida(ahora);
        self.perdidas += 1;
        self.perdidas == SOSPECHA
    }

    /// Abre la ventana, si cae en alguna pantalla.
    pub fn abrir<T: Taller<Superficie = S>>(
        &mut self,
        taller: &mut T,
        ahora: f64,
        a_la_vista: bool,
    ) {
        self.proximo_intento = ahora + REINTENTO_S;
        if !self.dentro {
            // No hay nada roto: se vuelve a mirar por si aparece la pantalla.
            self.salud = Salud::default();
            return;
        }
        self.salud.perdida(ahora);
        match self.abierto(taller, a_la_vista) {
            Some(Ok((lienzo, propia))) => {
                lienzo.superficie.opacidad(self.instancia.opacity);
                self.lienzo = Some(lienzo);
                (self.pendiente, self.rehacer) = (true, !propia);
                self.escondido = false;
            }
            Some(Err(Fallo::Grafica(e) | Fallo::Modelo(e))) => {
                eprintln!("{}: sin ventana: {e}", self.instancia.id);
            }
            None => {}
        }
    }

    /// Con una receta que no vale nace con la de fábrica y avisa (`false`),
    /// para que se intente rehacer: una receta nunca deja sin ventana.
    fn abierto<T: Taller<Superficie = S>>(
        &mut self,
        taller: &mut T,
        a_la_vista: bool,
    ) -> Option<Result<(Lienzo<S>, bool), Fallo>> {
        let (definicion, sitio, reducido) = (self.definicion, self.sitio, self.reducido);
        self.con_widget(|w| {
            let pedida = w.receta(sitio.zoom);
            let propia = pedida.is_ok();
            let carga = pedida
                .or_else(|_| {
                    let mut fabrica = (definicion.nuevo)();
                    fabrica.ajustar(
                        &Settings::default_for(definicion.tipo),
                        Preferences::default(),
                    );
                    fabrica.receta(1.0)
                })
                .map_err(Fallo::Modelo)?;
            let superficie = taller.abrir(sitio, a_la_vista).map_err(grafica)?;
            let escena = Escena::nueva(carga.receta);
            Ok((Lienzo::nuevo(superficie, escena, reducido), propia))
        })
    }

    /// No cae en ninguna pantalla: no la pinta nadie.
    pub fn sin_pantalla(&self) -> bool {
        !self.dentro && !self.apagado()
    }

    /// Acaba de aparecer y todavía no ha fallado nada.
    pub fn estrenandose(&self, ahora: f64) -> bool {
        ahora - self.desde < ESTRENO_S
            && self.permitido
            && !self.apagado()
            && self.fallo.is_none()
            && self.perdidas == 0
            && !self.salud.hay_rechazo()
    }

    /// Todo en orden para quitárselo al programa actual.
    pub fn puede_reclamar(&self) -> bool {
        self.permitido
            && self.fallo.is_none()
            && self.foto.is_some()
            && self.dentro
            && !self.apagado()
            && self.salud.puede_reclamar()
    }

    pub fn ensenar(&mut self, a_la_vista: bool) {
        if let Some(l) = &mut self.lienzo
            && let Err(e) = l.superficie.ensenar(a_la_vista)
        {
            eprintln!("{}: enseñar la ventana: {e}", self.instancia.id);
        }
    }

    /// Lo que toca enseñar ahora mismo.
    fn escaparate(&mut self, e: Escaparate<'_>) -> Option<Rc<Value>> {
        let idioma = self.prefs.language;
        let contenido = conducta::contenido(e.producto, self.permitido);
        let visible = self.visible;
        let estado = match (self.permitido, visible) {
            (false, _) => "sin acceso: abre Vantare e inicia sesión",
            (true, false) => "oculto (disposición, sesión, fuera de pista o sin mostrar)",
            (true, true) if self.foto.is_none() => "esperando al núcleo de Vantare",
            (true, true) => "mostrando",
        };
        if estado != self.estado {
            println!("{}: {estado}", self.instancia.id);
            self.estado = estado;
        }
        let tabla = self.tabla.clone();
        self.con_widget(|w| {
            let mut m = if contenido == Contenido::AvisoSinAcceso {
                Rc::new(w.sin_datos(sin_acceso(idioma)))
            } else {
                tabla.unwrap_or_else(|| Rc::new(w.sin_datos(waiting_text(idioma, false))))
            };
            if m["en_garaje"] != !visible {
                Rc::make_mut(&mut m)["en_garaje"] = json!(!visible);
            }
            m
        })
    }

    /// Pinta si hay algo pendiente. Un pánico al pintar puede haber dejado una
    /// superficie a medias en la gráfica común: se cambia.
    pub fn pintar(&mut self, e: Escaparate<'_>, taller: &mut impl Taller, ahora: f64) -> Pintado {
        if self.lienzo.is_none() || self.retirado() && e.producto {
            return Pintado::Bien;
        }
        self.mirar(e, ahora);
        if !std::mem::take(&mut self.pendiente) || self.escondido && !self.visible {
            return Pintado::Bien;
        }
        let Some(m) = self.escaparate(e) else {
            return Pintado::Atrasado;
        };
        if self.salud.repetido(&m) {
            return Pintado::Bien;
        }
        let (bien, estreno) = (self.salud.puede_reclamar(), self.rehacer);
        let gasto = Gasto::empezar();
        let hecho = catch_unwind(AssertUnwindSafe(|| {
            let (Some(l), Some(w)) = (&mut self.lienzo, &self.widget) else {
                return Ok(());
            };
            if self.rehacer {
                let carga = w.receta(self.sitio.zoom).map_err(Fallo::Modelo)?;
                l.rehacer(self.sitio, Escena::nueva(carga.receta), &m)
            } else {
                l.pintar(&m)
            }
        }));
        // Rehacerlo entero o estrenarlo cuesta más, y no se repite.
        if bien && !estreno {
            self.tarda += gasto.segundos();
        }
        match hecho {
            Ok(Ok(())) => {
                self.rehacer = false;
                self.escondido = !self.visible;
                self.perdidas = 0;
                self.salud.pintado();
                return Pintado::Bien;
            }
            // Se conserva lo último bueno, que ya no está al día.
            Ok(Err(Fallo::Modelo(e))) => {
                if bien {
                    self.tropezar(ahora);
                }
                if self.salud.rechazado(&m) {
                    eprintln!(
                        "{}: modelo rechazado; se conserva lo anterior: {e}",
                        self.instancia.id
                    );
                }
            }
            Ok(Err(Fallo::Grafica(e))) => self.fallo = Some(e),
            Err(p) => {
                self.apagar(mensaje(&*p));
                taller.caducar();
            }
        }
        Pintado::Atrasado
    }

    /// Un fotograma de las transiciones pintadas.
    pub fn avanzar(&mut self, t: Instante, taller: &mut impl Taller) -> Pintado {
        let Some(l) = &mut self.lienzo else {
            return Pintado::Bien;
        };
        let bien = self.salud.puede_reclamar();
        match catch_unwind(AssertUnwindSafe(|| l.avanzar(t))) {
            Ok(Ok(())) => return Pintado::Bien,
            Ok(Err(Fallo::Modelo(e))) => {
                if bien {
                    self.tropezar(t.0);
                }
                if self.salud.rechazado(&Value::Null) {
                    eprintln!(
                        "{}: fotograma rechazado; se conserva lo anterior: {e}",
                        self.instancia.id
                    );
                }
            }
            Ok(Err(Fallo::Grafica(e))) => self.fallo = Some(e),
            Err(p) => {
                self.apagar(mensaje(&*p));
                taller.caducar();
            }
        }
        Pintado::Atrasado
    }
}
