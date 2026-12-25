//! El anfitrión entero sin ventanas: el registro hace de Windows y valida cada
//! lote como la plataforma. Los relojes se inyectan.
use std::cell::{Cell, RefCell};
use std::collections::BTreeMap;
use std::rc::Rc;
use std::sync::Arc;
use std::time::{Duration, Instant};

use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::geometry::Geometry;
use vantare_domain::widget_session::ShowIn;
use vantare_domain::widget_settings::{Kind, Settings, relative};
use vantare_domain::{DrivingSituation, Quality, Snapshot};
use vantare_ipc::Signal;
use vantare_ipc::layout::{Instance, Layout, OffTrack};
use vantare_ipc::relevo::{OrdenMotor, Tipos, bit};

use super::confianza;
use super::lienzo::{Superficie, Taller};
use super::mesa::{Cesion, Mesa, Turno};
use super::opciones;
use super::programa::releva;
use crate::datos::conducta::RENDIRSE_S;
use crate::datos::disposicion::{Monitor, Sitio};
use crate::datos::fuente;
use crate::escena::Escena;
use crate::escena::capas::{CapaId, Instante, Lote, Operacion, Propiedad, Rect};
use crate::plataforma::{Bucle, Error, Fuentes, Resultado, Suceso, Texto, reloj, validar_sobre};
use crate::receta::Carga;
use crate::widgets::{self, Definicion, Momento, Widget};

type Capas = BTreeMap<CapaId, (Option<CapaId>, Rect)>;

#[derive(Default)]
struct Ventana {
    capas: Capas,
    lotes: usize,
    visible: bool,
    cerrada: bool,
    sitio: Option<Sitio>,
    recolocada: usize,
    opacidad: Cell<f32>,
    /// La opacidad fijada en cada capa.
    fundidas: BTreeMap<CapaId, f32>,
    /// El próximo lote pierde la gráfica.
    perder: bool,
    /// El próximo lote entra en pánico.
    reventar: bool,
}

struct Lamina {
    texto: Rc<Texto>,
    ventana: Rc<RefCell<Ventana>>,
    invalida: bool,
}

impl Drop for Lamina {
    fn drop(&mut self) {
        let mut v = self.ventana.borrow_mut();
        (v.cerrada, v.visible) = (true, false);
    }
}

fn quitar(capas: &mut Capas, id: CapaId) {
    capas.remove(&id);
    let hijas: Vec<_> = capas
        .iter()
        .filter(|(_, (padre, _))| *padre == Some(id))
        .map(|(hija, _)| *hija)
        .collect();
    for hija in hijas {
        quitar(capas, hija);
    }
}

fn anotar(capas: &mut Capas, lote: &Lote) {
    for op in &lote.operaciones {
        match op {
            Operacion::Crear { id, padre, .. } => {
                let nada = Rect {
                    x: 0.0,
                    y: 0.0,
                    ancho: 1.0,
                    alto: 1.0,
                };
                capas.insert(*id, (*padre, nada));
            }
            Operacion::Colocar { id, rect } => {
                if let Some(c) = capas.get_mut(id) {
                    c.1 = *rect;
                }
            }
            Operacion::Quitar { id } => quitar(capas, *id),
            _ => {}
        }
    }
}

impl Superficie for Lamina {
    fn texto(&self) -> &Texto {
        &self.texto
    }
    fn texto_compartido(&self) -> Rc<Texto> {
        self.texto.clone()
    }
    fn aplicar(&mut self, lote: &Lote) -> Resultado<()> {
        let mut v = self.ventana.borrow_mut();
        assert!(!std::mem::take(&mut v.reventar), "reventón al pintar");
        if RECHAZA.take() {
            return Err(Error::Entrada("rechazado sin tocar nada"));
        }
        if self.invalida || std::mem::take(&mut v.perder) {
            self.invalida = true;
            return Err(Error::DispositivoPerdido);
        }
        validar_sobre(&self.texto, v.capas.clone(), lote)?;
        anotar(&mut v.capas, lote);
        for op in &lote.operaciones {
            if let Operacion::Fijar {
                id,
                propiedad: Propiedad::Opacidad,
                valor,
            } = op
            {
                v.fundidas.insert(*id, *valor);
            }
        }
        v.lotes += 1;
        Ok(())
    }
    fn invalida(&self) -> bool {
        self.invalida
    }
    fn recolocar(&mut self, sitio: Sitio) -> Resultado<()> {
        let mut v = self.ventana.borrow_mut();
        v.sitio = Some(sitio);
        v.recolocada += 1;
        Ok(())
    }
    fn sitio_real(&self) -> Option<Sitio> {
        self.ventana.borrow().sitio
    }
    fn actualizar_dpi(&mut self) -> Resultado<()> {
        Ok(())
    }
    fn ensenar(&mut self, a_la_vista: bool) -> Resultado<()> {
        self.ventana.borrow_mut().visible = a_la_vista;
        Ok(())
    }
    fn opacidad(&self, opacidad: f32) {
        self.ventana.borrow().opacidad.set(opacidad);
    }
}

struct Registro {
    texto: Rc<Texto>,
    abiertas: Vec<Rc<RefCell<Ventana>>>,
    caducadas: usize,
    sin_grafica: bool,
    nacen_rotas: bool,
}

impl Taller for Registro {
    type Superficie = Lamina;
    fn abrir(&mut self, sitio: Sitio, a_la_vista: bool) -> Resultado<Lamina> {
        if self.sin_grafica {
            return Err(Error::DispositivoPerdido);
        }
        let ventana = Rc::new(RefCell::new(Ventana {
            visible: a_la_vista,
            sitio: Some(sitio),
            perder: self.nacen_rotas,
            ..Ventana::default()
        }));
        self.abiertas.push(ventana.clone());
        Ok(Lamina {
            texto: self.texto.clone(),
            ventana,
            invalida: false,
        })
    }
    fn caducar(&mut self) {
        self.caducadas += 1;
    }
}

#[derive(Clone, Copy, PartialEq)]
enum Averia {
    Ninguna,
    Modelo,
    Tamano,
    Receta,
    RecetaMala,
    ModeloMalo,
}

thread_local! {
    /// Milisegundos que tarda el Delta en cada modelo.
    static TARDANZA: Cell<u64> = const { Cell::new(0) };
    /// El próximo lote se rechaza, venga de la ventana que venga.
    static RECHAZA: Cell<bool> = const { Cell::new(false) };
    /// Milisegundos que tarda Pedales en hacer su receta.
    static RECETA_LENTA: Cell<u64> = const { Cell::new(0) };
    static AVERIA: Cell<Averia> = const { Cell::new(Averia::Ninguna) };
    /// La versión de receta de Pedales y las veces que se le ha pedido.
    static VERSION: Cell<usize> = const { Cell::new(0) };
    static RECETAS: Cell<usize> = const { Cell::new(0) };
    /// Qué foto ha recibido cada widget en su última llamada.
    static VISTAS: RefCell<Vec<(Kind, usize)>> = const { RefCell::new(Vec::new()) };
}

/// Un Relative de fábrica con otro nombre. El de Delta se avería a la orden.
struct Doble {
    tipo: Kind,
    dentro: Box<dyn Widget>,
}

impl Doble {
    fn nuevo(tipo: Kind) -> Box<dyn Widget> {
        Box::new(Self {
            tipo,
            dentro: (widgets::relative::DEFINICION.nuevo)(),
        })
    }
    fn averia(&self, cual: Averia) -> bool {
        self.tipo == Kind::Delta && AVERIA.get() == cual
    }
}

impl Widget for Doble {
    fn ajustar(&mut self, _: &Settings, prefs: Preferences) {
        self.dentro
            .ajustar(&Settings::default_for(Kind::Relative), prefs);
    }
    fn tamano(&self) -> (f32, f32) {
        assert!(!self.averia(Averia::Tamano), "tamaño");
        self.dentro.tamano()
    }
    fn receta(&self, zoom: f32) -> Result<Carga, String> {
        assert!(!self.averia(Averia::Receta), "receta");
        if self.tipo == Kind::Pedals {
            RECETAS.set(RECETAS.get() + 1);
            confianza::trabajar(RECETA_LENTA.get());
        }
        if self.averia(Averia::RecetaMala) && zoom.to_bits() != 1.0_f32.to_bits() {
            return Err("receta mala".into());
        }
        self.dentro.receta(zoom)
    }
    fn version_de_receta(&self) -> usize {
        VERSION.get()
    }
    fn modelo(&mut self, foto: &dyn crate::comun::pausa::Foto, momento: Momento) -> Value {
        assert!(!self.averia(Averia::Modelo), "modelo");
        if self.tipo == Kind::Delta {
            confianza::trabajar(TARDANZA.get());
        }
        VISTAS.with_borrow_mut(|v| v.push((self.tipo, std::ptr::from_ref(foto.ver()) as usize)));
        let mut m = self.dentro.modelo(foto, momento);
        if self.averia(Averia::ModeloMalo) {
            m["filas"] = "no es una lista".into();
        }
        m
    }
    fn sin_datos(&self, texto: &str) -> Value {
        self.dentro.sin_datos(texto)
    }
}

fn catalogo(tipo: Kind) -> Option<&'static Definicion> {
    static DELTA: Definicion = Definicion {
        tipo: Kind::Delta,
        nuevo: || Doble::nuevo(Kind::Delta),
        escenas: &[],
    };
    static PEDALES: Definicion = Definicion {
        tipo: Kind::Pedals,
        nuevo: || Doble::nuevo(Kind::Pedals),
        escenas: &[],
    };
    match tipo {
        Kind::Delta => Some(&DELTA),
        Kind::Pedals => Some(&PEDALES),
        _ => widgets::definicion(tipo),
    }
}

const TIPOS: [Kind; 3] = [Kind::Relative, Kind::Delta, Kind::Pedals];

const PANTALLA: Monitor = Monitor {
    x: 0,
    y: 0,
    ancho: 1920,
    alto: 1080,
    escala: 1.0,
};

fn instancia(tipo: Kind) -> Instance {
    Instance {
        id: tipo.name().into(),
        x: 100.0,
        y: 50.0,
        visible: true,
        show_in: ShowIn::default(),
        opacity: 0.5,
        geometry: Geometry::default(),
        settings: Settings::default_for(tipo),
        off_track: OffTrack::default(),
    }
}

fn disposicion(tipos: &[Kind]) -> Layout {
    Layout {
        instances: tipos.iter().map(|t| instancia(*t)).collect(),
        ..Layout::default()
    }
}

fn foto() -> Arc<Snapshot> {
    let mut foto = fuente::fotos_de_escena(fuente::DEMO)
        .expect("demo")
        .remove(0);
    foto.state.driving_situation = DrivingSituation::OnTrack;
    Arc::new(foto)
}

/// Los mismos coches en otros puestos: siempre hay algo nuevo que pintar.
fn otra_foto(n: u32) -> Arc<Snapshot> {
    let mut otra = (*foto()).clone();
    for (puesto, coche) in (n * 100..).zip(&mut otra.state.cars) {
        coche.class_position = Quality::Reliable(puesto);
    }
    Arc::new(otra)
}

struct Prueba {
    mesa: Mesa<Registro>,
    ahora: f64,
    instante: Instant,
}

impl Prueba {
    fn con(
        tipos: &[Kind],
        producto: bool,
        derechos: bool,
        cesion: Option<Box<dyn Cesion>>,
    ) -> Self {
        Self::para(&TIPOS, tipos, producto, derechos, cesion)
    }

    /// Con `lanzados` en el programa y `tipos` en la disposición.
    fn para(
        lanzados: &[Kind],
        tipos: &[Kind],
        producto: bool,
        derechos: bool,
        cesion: Option<Box<dyn Cesion>>,
    ) -> Self {
        AVERIA.set(Averia::Ninguna);
        TARDANZA.set(0);
        VISTAS.with_borrow_mut(Vec::clear);
        let registro = Registro {
            texto: Rc::new(Texto::nuevo(Fuentes::Paquete).expect("DirectWrite")),
            abiertas: Vec::new(),
            caducadas: 0,
            sin_grafica: false,
            nacen_rotas: false,
        };
        let mut mesa = Mesa::nueva(registro, lanzados, producto, derechos, cesion);
        mesa.catalogo = catalogo;
        mesa.disponer(disposicion(tipos), vec![PANTALLA], false, 0.0);
        Self {
            mesa,
            ahora: 0.0,
            instante: Instant::now(),
        }
    }

    fn nueva(tipos: &[Kind]) -> Self {
        let mut p = Self::con(tipos, false, false, None);
        p.pasa(1.0, Some(&foto())).expect("arranca");
        p
    }

    /// Una vuelta del bucle, `segundos` después.
    fn pasa(&mut self, segundos: f64, foto: Option<&Arc<Snapshot>>) -> Result<(), String> {
        self.ahora += segundos;
        if let Some(foto) = foto {
            let instante = self.instante + Duration::from_secs_f64(self.ahora);
            self.mesa.llega(foto, self.ahora, instante);
        }
        let layout = self.mesa.layout.clone();
        self.mesa
            .recuperar(self.ahora, || (layout.clone(), vec![PANTALLA]))?;
        self.mesa.repasar();
        self.mesa.relevar(true, self.ahora);
        self.mesa.pintar(self.ahora);
        Ok(())
    }

    fn cambiar(&mut self, layout: Layout, pantallas: bool) {
        self.mesa
            .disponer(layout, vec![PANTALLA], pantallas, self.ahora);
    }

    /// La ventana de ahora de este widget.
    fn ventana(&self, tipo: Kind) -> Option<Rc<RefCell<Ventana>>> {
        let p = self.mesa.puestos.iter().find(|p| p.tipo() == tipo)?;
        p.lienzo.as_ref().map(|l| l.superficie.ventana.clone())
    }

    fn lotes(&self, tipo: Kind) -> usize {
        self.ventana(tipo).map_or(0, |v| v.borrow().lotes)
    }

    fn al_dia(&self, tipo: Kind) -> bool {
        let mut puestos = self.mesa.puestos.iter();
        puestos.any(|p| p.tipo() == tipo && p.puede_reclamar())
    }

    fn apagado(&self, tipo: Kind) -> bool {
        let mut puestos = self.mesa.puestos.iter();
        puestos.any(|p| p.tipo() == tipo && p.apagado())
    }
}

/// Primera duda del plan: cada escena numera sus capas desde 1, así que dos en
/// una misma plataforma chocan. Con una plataforma por ventana, no.
#[test]
fn dos_escenas_solo_caben_en_ventanas_con_sus_propias_capas() {
    let texto = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    let lote = || {
        let mut w = (widgets::relative::DEFINICION.nuevo)();
        let momento = Momento {
            ahora: 0.0,
            zoom: 1.0,
            reducido: false,
        };
        let m = w.modelo(&foto(), momento);
        Escena::nueva(w.receta(1.0).expect("receta").receta)
            .actualizar(&m, Instante(0.0), &texto)
            .expect("maquetación")
    };
    let (una, otra) = (lote(), lote());
    let mut capas = Capas::new();
    anotar(&mut capas, &una);
    assert!(matches!(
        validar_sobre(&texto, capas, &otra),
        Err(Error::CapaDuplicada(_))
    ));
    let p = Prueba::nueva(&TIPOS);
    for tipo in TIPOS {
        assert!(p.al_dia(tipo), "{tipo:?}");
        assert!(!p.ventana(tipo).expect("ventana").borrow().capas.is_empty());
    }
    assert_eq!(p.mesa.taller.abiertas.len(), 3);
}

/// Segunda duda: la espera es del hilo. Ni los mensajes de otras ventanas ni un
/// plazo esconden una foto, y el plazo se cumple.
#[test]
fn el_bucle_despierta_con_mensajes_fotos_y_plazos() -> Resultado<()> {
    use windows::Win32::Foundation::{LPARAM, WPARAM};
    use windows::Win32::System::Threading::GetCurrentThreadId;
    use windows::Win32::UI::WindowsAndMessaging::{PostThreadMessageW, WM_APP};
    let bucle = Bucle::nuevo()?;
    // SAFETY: mensajes sin punteros a este mismo hilo.
    let mensaje =
        || unsafe { PostThreadMessageW(GetCurrentThreadId(), WM_APP, WPARAM(0), LPARAM(0)) };
    for _ in 0..50 {
        // Uno por ventana, y la foto detrás.
        for _ in 0..6 {
            mensaje()?;
        }
        bucle.avisador().avisar()?;
        let limite = Some(Instante(reloj()?.0 + 5.0));
        assert!(matches!(
            bucle.esperar_plazo(false, limite)?,
            Suceso::ModeloNuevo
        ));
    }
    for _ in 0..6 {
        mensaje()?;
    }
    let comienzo = Instant::now();
    let limite = Some(Instante(reloj()?.0 + 0.05));
    assert!(matches!(
        bucle.esperar_plazo(false, limite)?,
        Suceso::Fotograma(_)
    ));
    assert!((0.045..1.0).contains(&comienzo.elapsed().as_secs_f64()));
    // Una foto que llega desde el lector durante la espera.
    let aviso = bucle.avisador();
    let lector = std::thread::spawn(move || {
        std::thread::sleep(Duration::from_millis(30));
        aviso.avisar()
    });
    let limite = Some(Instante(reloj()?.0 + 5.0));
    assert!(matches!(
        bucle.esperar_plazo(false, limite)?,
        Suceso::ModeloNuevo
    ));
    lector.join().expect("lector")?;
    Ok(())
}

/// Con un widget a 60 Hz cada despertar es una foto: sin turno propio, la
/// transición de otro widget no avanzaría nunca.
#[test]
fn las_transiciones_avanzan_aunque_no_paren_de_llegar_fotos() {
    let mut turno = Turno::default();
    let mut avances = 0;
    for i in 0..120 {
        let t = 10.0 + f64::from(i) / 60.0;
        if turno.vencido(t, true) {
            turno.hecho(t);
            avances += 1;
        }
    }
    assert!((40..=61).contains(&avances), "{avances} en dos segundos");
    assert!(!turno.vencido(100.0, false), "sin transición no hace falta");
}

#[test]
fn todos_leen_la_misma_foto() {
    let mut p = Prueba::nueva(&[Kind::Delta, Kind::Pedals]);
    VISTAS.with_borrow_mut(Vec::clear);
    let foto = foto();
    p.pasa(1.0, Some(&foto)).expect("vuelta");
    let direccion = Arc::as_ptr(&foto) as usize;
    let vistas = VISTAS.with_borrow(Clone::clone);
    assert_eq!(
        vistas,
        [(Kind::Delta, direccion), (Kind::Pedals, direccion)]
    );
}

#[test]
fn la_demanda_es_la_union_de_lo_que_se_ve() {
    let mut p = Prueba::nueva(&TIPOS);
    let demanda = p.mesa.demanda();
    assert!(demanda.contains(Signal::Relative) && demanda.contains(Signal::Pedals));
    let mut layout = p.mesa.layout.clone();
    layout.instances[2].visible = false;
    p.cambiar(layout, false);
    assert!(!p.mesa.demanda().contains(Signal::Pedals));
}

#[test]
fn un_panico_apaga_solo_a_ese_widget() {
    for averia in [Averia::Modelo, Averia::Tamano, Averia::Receta] {
        let mut p = Prueba::nueva(&TIPOS);
        let rota = p.ventana(Kind::Delta).expect("ventana");
        AVERIA.set(averia);
        // Otro tamaño: pide medida y receta además del modelo.
        let mut layout = p.mesa.layout.clone();
        for i in &mut layout.instances {
            i.geometry.size = Some(vantare_domain::geometry::Size {
                width: 700.0,
                height: 900.0,
            });
        }
        p.cambiar(layout.clone(), false);
        p.pasa(1.0, Some(&foto())).expect("sigue");
        assert!(p.apagado(Kind::Delta));
        assert!(rota.borrow().cerrada, "la ventana averiada sigue");
        for (n, tipo) in [(2, Kind::Relative), (3, Kind::Pedals)] {
            let antes = p.lotes(tipo);
            assert!(p.al_dia(tipo) && antes > 0);
            // Y siguen pintando fotos nuevas.
            let otra = otra_foto(n);
            p.pasa(1.0, Some(&otra)).expect("sigue");
            assert!(p.lotes(tipo) > antes, "{tipo:?} no pinta");
        }
        // Sigue apagado hasta que cambien sus ajustes.
        AVERIA.set(Averia::Ninguna);
        p.cambiar(layout.clone(), false);
        p.pasa(2.0, Some(&foto())).expect("sigue");
        assert!(p.apagado(Kind::Delta) && p.ventana(Kind::Delta).is_none());
        let Settings::Delta(delta) = &mut layout.instances[1].settings else {
            panic!("no es el Delta");
        };
        delta.accent = vantare_domain::widget_settings::look::Accent::Green;
        p.cambiar(layout, false);
        p.pasa(2.0, Some(&foto())).expect("sigue");
        assert!(p.al_dia(Kind::Delta), "no vuelve con otros ajustes");
    }
}

#[test]
fn un_panico_al_pintar_cambia_la_grafica_y_no_arrastra_a_nadie() {
    let mut p = Prueba::nueva(&TIPOS);
    p.ventana(Kind::Delta)
        .expect("ventana")
        .borrow_mut()
        .reventar = true;
    let otra = otra_foto(2);
    p.pasa(1.0, Some(&otra)).expect("sigue");
    assert!(p.apagado(Kind::Delta));
    assert_eq!(p.mesa.taller.caducadas, 1);
    assert!(p.al_dia(Kind::Relative) && p.al_dia(Kind::Pedals));
}

#[test]
fn un_modelo_malo_conserva_lo_anterior_y_se_recupera_solo() {
    let mut p = Prueba::nueva(&TIPOS);
    let antes = p.lotes(Kind::Delta);
    AVERIA.set(Averia::ModeloMalo);
    p.pasa(1.0, Some(&foto())).expect("sigue");
    assert_eq!(p.lotes(Kind::Delta), antes, "se pintó");
    assert!(!p.al_dia(Kind::Delta) && !p.apagado(Kind::Delta));
    assert!(p.al_dia(Kind::Relative) && p.al_dia(Kind::Pedals));
    AVERIA.set(Averia::Ninguna);
    p.pasa(1.0, Some(&foto())).expect("sigue");
    assert!(p.al_dia(Kind::Delta));
}

#[test]
fn una_receta_mala_no_deja_sin_ventana() {
    let mut p = Prueba::con(&TIPOS, false, false, None);
    AVERIA.set(Averia::RecetaMala);
    let mut layout = p.mesa.layout.clone();
    layout.instances[1].geometry.size = Some(vantare_domain::geometry::Size {
        width: 700.0,
        height: 900.0,
    });
    p.cambiar(layout, false);
    p.pasa(1.0, Some(&foto())).expect("arranca");
    assert!(p.ventana(Kind::Delta).is_some(), "sin ventana");
    assert!(!p.al_dia(Kind::Delta) && p.al_dia(Kind::Pedals));
}

#[test]
fn perder_una_ventana_no_toca_a_las_demas() {
    let mut p = Prueba::nueva(&TIPOS);
    let vecina = p.ventana(Kind::Pedals).expect("ventana");
    let perder = |p: &Prueba| {
        let v = p.ventana(Kind::Delta).expect("ventana");
        v.borrow_mut().perder = true;
    };
    let fotos = [foto(), otra_foto(2)];
    for vez in 1..=3 {
        perder(&p);
        p.pasa(1.0, Some(&fotos[vez % 2])).expect("sigue");
        assert!(p.mesa.hay_fallo());
        // Se atiende y se reabre en la vuelta siguiente; se vuelve a perder.
        p.ahora += 1.0;
        let layout = p.mesa.layout.clone();
        p.mesa
            .recuperar(p.ahora, || (layout.clone(), vec![PANTALLA]))
            .expect("sigue");
        assert_eq!(p.mesa.taller.caducadas, usize::from(vez == 3), "vez {vez}");
    }
    p.pasa(1.0, Some(&fotos[0])).expect("sigue");
    assert!(p.al_dia(Kind::Delta), "no se recupera");
    assert!(!vecina.borrow().cerrada, "ha cerrado la del vecino");
}

#[test]
fn sin_grafica_caen_todos_se_reintenta_y_al_final_se_sale() {
    let mut p = Prueba::nueva(&TIPOS);
    for tipo in TIPOS {
        p.ventana(tipo).expect("ventana").borrow_mut().perder = true;
    }
    p.mesa.taller.sin_grafica = true;
    let otra = otra_foto(2);
    p.pasa(1.0, Some(&otra)).expect("sigue");
    p.pasa(0.1, None).expect("se atiende");
    assert!(p.mesa.taller.caducadas >= 1);
    assert!(!p.mesa.hay_ventana());
    // Cada intento, con otra gráfica.
    let (perdida, antes) = (p.ahora, p.mesa.taller.caducadas);
    p.pasa(1.0, None).expect("dentro del plazo");
    p.pasa(1.0, None).expect("dentro del plazo");
    assert_eq!(p.mesa.taller.caducadas, antes + 2);
    while p.ahora < perdida + RENDIRSE_S - 2.0 {
        p.pasa(1.0, None).expect("dentro del plazo");
    }
    // Vuelve a tiempo: todos se recuperan.
    p.mesa.taller.sin_grafica = false;
    p.pasa(1.1, Some(&foto())).expect("vuelve");
    assert!(TIPOS.iter().all(|t| p.al_dia(*t)));
    p.mesa.perder_todas("otra vez");
    p.mesa.taller.sin_grafica = true;
    let mut salida = Ok(());
    for _ in 0..130 {
        salida = p.pasa(1.0, None);
        if salida.is_err() {
            break;
        }
    }
    assert!(salida.is_err(), "no se rinde");
}

#[test]
fn una_ventana_que_no_vuelve_se_apaga_sin_cerrar_el_programa() {
    let mut p = Prueba::nueva(&TIPOS);
    // Solo el Delta vuelve a abrir, y cada ventana nueva se pierde al pintar.
    p.mesa.taller.nacen_rotas = true;
    let rota = p.ventana(Kind::Delta).expect("ventana");
    rota.borrow_mut().perder = true;
    let otra = otra_foto(2);
    for _ in 0..125 {
        p.pasa(1.0, Some(&otra)).expect("sigue");
    }
    assert!(p.apagado(Kind::Delta), "sigue intentándolo");
    assert!(p.al_dia(Kind::Relative) && p.al_dia(Kind::Pedals));
}

#[test]
fn lo_que_no_se_ve_no_abre_ventana_ni_cuenta_como_roto() {
    let mut p = Prueba::con(&TIPOS, false, false, None);
    let mut layout = p.mesa.layout.clone();
    layout.instances[1].visible = false;
    // Fuera de todas las pantallas.
    layout.instances[2].x = 9000.0;
    p.cambiar(layout.clone(), false);
    for _ in 0..130 {
        p.pasa(1.0, Some(&foto())).expect("no es una avería");
    }
    assert_eq!(p.mesa.taller.abiertas.len(), 1);
    layout.instances[1].visible = true;
    layout.instances[2].x = 100.0;
    p.cambiar(layout.clone(), false);
    p.pasa(1.0, Some(&foto())).expect("sigue");
    assert!(TIPOS.iter().all(|t| p.al_dia(*t)));
    // Quitarlo de la disposición cierra su ventana.
    let rota = p.ventana(Kind::Delta).expect("ventana");
    layout.instances.remove(1);
    p.cambiar(layout, false);
    assert!(rota.borrow().cerrada);
}

#[test]
fn si_windows_mueve_la_ventana_vuelve_a_su_sitio() {
    let mut p = Prueba::nueva(&TIPOS);
    let v = p.ventana(Kind::Pedals).expect("ventana");
    let bueno = v.borrow().sitio.expect("sitio");
    v.borrow_mut().sitio = Some(Sitio { x: 0, ..bueno });
    p.cambiar(p.mesa.layout.clone(), true);
    assert_eq!(v.borrow().sitio, Some(bueno));
    assert_eq!(v.borrow().recolocada, 1);
    let otra = p.ventana(Kind::Relative).expect("ventana");
    assert_eq!(otra.borrow().recolocada, 0, "no hacía falta");
    // Mover no rehace, y cada ventana lleva su opacidad.
    let mut layout = p.mesa.layout.clone();
    layout.instances[2].x += 50.0;
    layout.instances[2].opacity = 0.25;
    p.cambiar(layout, false);
    assert_eq!(v.borrow().sitio.map(|s| s.x), Some(bueno.x + 50));
    assert_eq!(v.borrow().opacidad.get().to_bits(), 0.25_f32.to_bits());
    assert_eq!(otra.borrow().opacidad.get().to_bits(), 0.5_f32.to_bits());
}

#[test]
fn los_permisos_son_de_cada_widget_y_nada_viejo_vuelve() {
    let mut p = Prueba::con(&TIPOS, false, true, None);
    let todo = |_: Kind| true;
    p.pasa(1.0, Some(&foto())).expect("sin permisos");
    assert!(TIPOS.iter().all(|t| !p.al_dia(*t)), "datos sin permiso");
    p.mesa.permisos(todo, p.ahora);
    p.pasa(1.0, Some(&foto())).expect("con permisos");
    assert!(TIPOS.iter().all(|t| p.al_dia(*t)));
    p.mesa.permisos(|t| t != Kind::Delta, p.ahora);
    p.pasa(1.0, None).expect("sigue");
    assert!(!p.al_dia(Kind::Delta) && p.al_dia(Kind::Pedals));
    // Al recuperarlo, sin foto nueva no hay nada que enseñar.
    p.mesa.permisos(todo, p.ahora);
    p.pasa(1.0, None).expect("sigue");
    assert!(!p.al_dia(Kind::Delta), "ha vuelto la tabla de antes");
    p.pasa(1.0, Some(&foto())).expect("sigue");
    assert!(p.al_dia(Kind::Delta));
}

/// Un programa actual que da el acuse en el paso siguiente.
#[derive(Default)]
struct Acuerdo {
    /// Lo que se pidió en cada paso.
    pasos: Vec<Tipos>,
    oculto: bool,
    /// Ventanas que tienen que estar escondidas al soltar su tipo.
    ventanas: Vec<(Tipos, Rc<RefCell<Ventana>>)>,
}

#[derive(Default)]
struct Enlace {
    acuerdo: Rc<RefCell<Acuerdo>>,
    pedidos: Tipos,
}

impl Cesion for Enlace {
    fn paso(&mut self, puede: Tipos, esconder: &mut dyn FnMut(Tipos)) -> OrdenMotor {
        let mostrar = puede & self.pedidos;
        esconder(!mostrar);
        self.pedidos = puede;
        let mut a = self.acuerdo.borrow_mut();
        for (tipo, v) in &a.ventanas {
            assert!(
                mostrar & tipo != 0 || !v.borrow().visible,
                "suelta a la vista"
            );
        }
        a.pasos.push(puede);
        OrdenMotor {
            tipos: puede,
            edicion: 0,
            mostrar,
            oculto: Some(a.oculto),
        }
    }
}

const REL: Tipos = bit(Kind::Relative);
const DEL: Tipos = bit(Kind::Delta);
const PED: Tipos = bit(Kind::Pedals);

impl Prueba {
    /// En producto, con todo cedido y a la vista.
    fn cedida(tipos: &[Kind], derechos: bool) -> (Self, Rc<RefCell<Acuerdo>>) {
        let acuerdo = Rc::<RefCell<Acuerdo>>::default();
        let enlace = Enlace {
            acuerdo: acuerdo.clone(),
            pedidos: 0,
        };
        let mut p = Self::con(tipos, true, derechos, Some(Box::new(enlace)));
        if derechos {
            p.mesa.permisos(|_| true, 0.0);
        }
        p.pasa(1.0, Some(&foto())).expect("pinta escondido");
        for puesto in &p.mesa.puestos {
            let v = &puesto.lienzo.as_ref().expect("ventana").superficie.ventana;
            assert!(!v.borrow().visible && v.borrow().lotes > 0);
            let suya = (bit(puesto.tipo()), v.clone());
            acuerdo.borrow_mut().ventanas.push(suya);
        }
        p.pasa(0.1, None).expect("reclama");
        p.pasa(0.1, None).expect("acuse");
        (p, acuerdo)
    }

    /// Qué tipos tienen todas sus ventanas a la vista. Nunca a medias.
    fn a_la_vista(&self) -> Tipos {
        let (mut si, mut no) = (0, 0);
        for p in &self.mesa.puestos {
            let ve = p
                .lienzo
                .as_ref()
                .is_some_and(|l| l.superficie.ventana.borrow().visible);
            *(if ve { &mut si } else { &mut no }) |= bit(p.tipo());
        }
        assert_eq!(si & no, 0, "un tipo a medias");
        si
    }
}

#[test]
fn en_producto_se_ensena_lo_cedido_y_cada_tipo_se_suelta_solo() {
    let (mut p, acuerdo) = Prueba::cedida(&TIPOS, false);
    assert_eq!(p.a_la_vista(), REL | DEL | PED);
    // Un paso por vuelta: es el latido.
    let antes = acuerdo.borrow().pasos.len();
    p.pasa(0.1, None).expect("late");
    assert_eq!(acuerdo.borrow().pasos.len(), antes + 1);
    // El Delta falla: solo se suelta el suyo.
    AVERIA.set(Averia::Modelo);
    p.pasa(0.1, Some(&otra_foto(1))).expect("sigue");
    assert_eq!(p.a_la_vista(), REL | PED);
    assert_eq!(acuerdo.borrow().pasos.last(), Some(&(REL | PED)));
    // La tubería se cae: se esconde y se suelta todo; al volver, vuelve.
    p.mesa.relevar(false, p.ahora);
    assert_eq!(p.a_la_vista(), 0);
    assert_eq!(acuerdo.borrow().pasos.last(), Some(&0));
    p.pasa(0.1, None).expect("vuelve");
    p.pasa(0.1, None).expect("vuelve");
    assert_eq!(p.a_la_vista(), REL | PED);
    // Se pierde una ventana: se suelta en esa misma vuelta, y solo ese tipo.
    let v = p.ventana(Kind::Pedals).expect("ventana");
    v.borrow_mut().perder = true;
    p.pasa(1.0, Some(&otra_foto(2))).expect("pierde");
    assert_eq!(p.a_la_vista(), REL);
    assert_eq!(acuerdo.borrow().pasos.last(), Some(&REL));
}

#[test]
fn un_modelo_malo_suelta_su_tipo_y_vuelve_al_arreglarse() {
    let (mut p, _) = Prueba::cedida(&TIPOS, false);
    AVERIA.set(Averia::ModeloMalo);
    p.pasa(1.0, Some(&otra_foto(1))).expect("sigue");
    assert_eq!(p.a_la_vista(), REL | PED);
    AVERIA.set(Averia::Ninguna);
    for n in 2..5 {
        p.pasa(1.0, Some(&otra_foto(n))).expect("sigue");
    }
    assert_eq!(p.a_la_vista(), REL | DEL | PED);
}

#[test]
fn perder_un_permiso_suelta_solo_ese_tipo() {
    let (mut p, _) = Prueba::cedida(&TIPOS, true);
    p.mesa.permisos(|t| t != Kind::Pedals, p.ahora);
    p.pasa(0.1, None).expect("sigue");
    assert_eq!(p.a_la_vista(), REL | DEL);
    p.mesa.permisos(|_| true, p.ahora);
    for n in 1..4 {
        p.pasa(0.1, Some(&otra_foto(n))).expect("sigue");
    }
    assert_eq!(p.a_la_vista(), REL | DEL | PED);
}

/// Varios del mismo tipo los pinta todos el mismo programa.
#[test]
fn con_uno_averiado_se_sueltan_todos_los_de_su_tipo() {
    let (mut p, acuerdo) = Prueba::cedida(&[Kind::Pedals, Kind::Delta, Kind::Pedals], true);
    assert_eq!(p.a_la_vista(), DEL | PED);
    let segunda = |p: &Prueba| {
        let l = p.mesa.puestos.last().and_then(|p| p.lienzo.as_ref());
        l.expect("ventana").superficie.ventana.clone()
    };
    segunda(&p).borrow_mut().perder = true;
    p.pasa(0.1, Some(&otra_foto(1))).expect("sigue");
    assert_eq!(p.a_la_vista(), DEL, "la otra se queda sola");
    // Se recupera y vuelven las dos juntas.
    for n in 2..6 {
        p.pasa(1.0, Some(&otra_foto(n))).expect("sigue");
    }
    assert_eq!(p.a_la_vista(), DEL | PED);
    // Una más del mismo tipo no suelta las que ya hay.
    let mut layout = p.mesa.layout.clone();
    let mut tercera = instancia(Kind::Pedals);
    tercera.id = "tercera".into();
    layout.instances.push(tercera);
    let antes = acuerdo.borrow().pasos.len();
    p.cambiar(layout.clone(), false);
    p.pasa(0.1, Some(&foto())).expect("sigue");
    assert_eq!(p.a_la_vista(), DEL | PED);
    assert!(acuerdo.borrow().pasos[antes..].iter().all(|t| t & PED != 0));
    // Fuera de las pantallas no la pinta nadie: no cuenta.
    layout.instances[3].x = 9000.0;
    p.cambiar(layout.clone(), false);
    p.pasa(1.0, Some(&foto())).expect("sigue");
    assert!(acuerdo.borrow().pasos.last().is_some_and(|t| t & PED != 0));
    // Al quitarlas todas se suelta el tipo.
    layout
        .instances
        .retain(|i| i.settings.kind() != Kind::Pedals);
    p.cambiar(layout, false);
    assert_eq!(acuerdo.borrow().pasos.last(), Some(&DEL));
}

/// Una instancia nueva que no llega a pintarse no deja su tipo a medias.
#[test]
fn una_instancia_nueva_que_no_arranca_suelta_su_tipo() {
    let (mut p, _) = Prueba::cedida(&[Kind::Pedals], false);
    p.mesa.taller.sin_grafica = true;
    let mut layout = p.mesa.layout.clone();
    let mut segunda = instancia(Kind::Pedals);
    segunda.id = "segunda".into();
    layout.instances.push(segunda);
    p.cambiar(layout, false);
    for _ in 0..6 {
        p.pasa(0.1, Some(&foto())).expect("sigue");
    }
    let v = p.ventana(Kind::Pedals).expect("ventana");
    assert!(!v.borrow().visible, "se queda a medias");
}

#[test]
fn la_bandeja_del_programa_actual_esconde_todo() {
    let (mut p, acuerdo) = Prueba::cedida(&[Kind::Relative], false);
    let antes = p.lotes(Kind::Relative);
    acuerdo.borrow_mut().oculto = true;
    p.pasa(1.0, None).expect("vuelta");
    assert!(p.lotes(Kind::Relative) > antes, "no se desvanece");
}

#[test]
fn argumentos_y_widgets() {
    let leer = |a: &[&str]| opciones::leer(a.iter().map(ToString::to_string));
    let o = leer(&["--widgets", "relative", "--start-hidden"]).expect("ok");
    assert_eq!(o.widgets, [Kind::Relative]);
    assert!(o.comunes.start_hidden);
    // Tal como lo arranca `core-go/internal/supervisor/run_windows.go`.
    let mut lanzador = vec!["--fuente", "pipe:foto", "--control-stdin"];
    lanzador.extend(["--nucleo", "C:/v/vantare-core.exe", "--producto"]);
    assert!(leer(&lanzador).expect("todos").comunes.producto);
    lanzador.extend(["--widgets", "relative"]);
    assert_eq!(leer(&lanzador).expect("lista").widgets, [Kind::Relative]);
    let todos: Vec<Kind> = widgets::todos().iter().map(|d| d.tipo).collect();
    assert_eq!(leer(&[]).expect("ok").widgets, todos);
    for malo in [
        &["--widgets"][..],
        &["--widgets", ""],
        &["--widgets", "nada"],
        &["--widgets", "relative,relative"],
        &["--widgets", "relative", "--widgets", "relative"],
        &["--widgets", "relative", "--producto"],
    ] {
        assert!(leer(malo).is_err(), "{malo:?}");
    }
}

/// La característica de desarrollo nunca entra en el paquete de usuarios, y el
/// programa no escribe en la carpeta temporal.
#[test]
fn el_programa_nuevo_cumple_lo_del_paquete() {
    let programa = include_str!("../bin/vantare-motor-overlays.rs");
    assert!(programa.contains(
        "#[cfg(all(feature = \"paquete\", feature = \"desarrollo-sin-derechos\"))]\ncompile_error!"
    ));
    for fuente in [
        programa,
        include_str!("programa.rs"),
        include_str!("pantallas.rs"),
    ] {
        assert!(!fuente.contains("temp_dir"));
    }
}

#[test]
fn ajustes_del_relative_llegan_a_su_puesto() {
    let mut p = Prueba::nueva(&[Kind::Relative]);
    let v = p.ventana(Kind::Relative).expect("ventana");
    let antes = v.borrow().capas.len();
    let mut layout = p.mesa.layout.clone();
    layout.instances[0].settings = Settings::Relative(relative::Settings {
        range_ahead: 1,
        range_behind: 1,
        ..relative::Settings::default()
    });
    p.cambiar(layout, false);
    p.pasa(1.0, Some(&foto())).expect("sigue");
    assert!(v.borrow().capas.len() < antes && !v.borrow().cerrada);
    assert!(p.al_dia(Kind::Relative));
}

/// Con otra versión se pide la receta una vez, sobre la misma ventana.
#[test]
fn un_widget_puede_pedir_que_se_rehaga_su_receta() {
    let mut p = Prueba::nueva(&[Kind::Pedals]);
    let v = p.ventana(Kind::Pedals).expect("ventana");
    let antes = RECETAS.get();
    p.pasa(1.0, Some(&otra_foto(1))).expect("sigue");
    assert_eq!(RECETAS.get(), antes);
    VERSION.set(1);
    for n in 2..5 {
        p.pasa(1.0, Some(&otra_foto(n))).expect("sigue");
        assert_eq!(RECETAS.get(), antes + 1);
    }
    assert!(!v.borrow().cerrada && p.al_dia(Kind::Pedals));
}

/// Dos del mismo tipo: cada uno con su sitio, escala, opacidad, frecuencia y
/// sesiones.
#[test]
fn cada_instancia_va_por_su_cuenta() {
    let mut p = Prueba::con(&[Kind::Relative, Kind::Relative], false, false, None);
    let mut layout = p.mesa.layout.clone();
    let segunda = &mut layout.instances[1];
    segunda.id = "segunda".into();
    (segunda.x, segunda.opacity) = (900.0, 0.25);
    segunda.geometry.size = Some(vantare_domain::geometry::Size {
        width: 840.0,
        height: 900.0,
    });
    layout.performance.widgets.insert("segunda".into(), 1);
    layout.performance.widgets.insert("relative".into(), 0);
    p.cambiar(layout.clone(), false);
    p.pasa(1.0, Some(&foto())).expect("arranca");
    let ventanas: Vec<_> = p
        .mesa
        .puestos
        .iter()
        .filter_map(|p| p.lienzo.as_ref())
        .map(|l| l.superficie.ventana.clone())
        .collect();
    assert_eq!(ventanas.len(), 2);
    let sitio = |i: usize| ventanas[i].borrow().sitio.expect("sitio");
    assert_eq!((sitio(0).x, sitio(1).x), (100, 900));
    assert_eq!((sitio(0).ancho, sitio(1).ancho), (420, 840));
    assert_eq!(
        ventanas[1].borrow().opacidad.get().to_bits(),
        0.25_f32.to_bits()
    );
    // Diez fotos distintas en medio segundo: una las pinta todas y la otra espera.
    let pintados = |v: &Rc<RefCell<Ventana>>| v.borrow().lotes;
    let antes = [pintados(&ventanas[0]), pintados(&ventanas[1])];
    for n in 1..=10 {
        p.pasa(0.05, Some(&otra_foto(n))).expect("sigue");
    }
    assert_eq!(pintados(&ventanas[0]) - antes[0], 10);
    assert_eq!(pintados(&ventanas[1]), antes[1]);
    // La segunda solo en carrera: en entrenamientos se desvanece ella sola.
    layout.instances[1].show_in = ShowIn {
        practice: false,
        ..ShowIn::default()
    };
    p.cambiar(layout.clone(), false);
    let mut practica = (*foto()).clone();
    practica.state.session.kind = Quality::Reliable(vantare_domain::SessionKind::Practice);
    p.pasa(1.0, Some(&Arc::new(practica))).expect("sigue");
    let estado = |p: &Prueba, i: usize| p.mesa.puestos[i].estado();
    assert_eq!(estado(&p, 0), "mostrando");
    assert!(estado(&p, 1).starts_with("oculto"));
    // Quitar la primera no toca a la segunda, y cambiarlas de orden tampoco.
    layout.instances.reverse();
    p.cambiar(layout.clone(), false);
    assert!(ventanas.iter().all(|v| !v.borrow().cerrada));
    layout.instances.pop();
    p.cambiar(layout, false);
    assert!(ventanas[0].borrow().cerrada && !ventanas[1].borrow().cerrada);
    assert_eq!(p.mesa.taller.abiertas.len(), 2);
}

#[test]
fn la_demanda_cuenta_todas_las_instancias_visibles() {
    let mut layout = disposicion(&[Kind::Pedals, Kind::Pedals]);
    layout.instances[0].visible = false;
    let pide = |l: &Layout| {
        let instancias = crate::datos::disposicion::instancias(l, &TIPOS);
        crate::datos::conducta::demanda_de(&instancias)
    };
    assert!(pide(&layout).contains(Signal::Pedals));
    layout.instances[1].visible = false;
    assert_eq!(pide(&layout), vantare_ipc::Demand::default());
}

/// Uno que falla a ratos acaba con el programa actual, sin que se le siga
/// calculando; con otra sesión u otros ajustes se le vuelve a dar.
#[test]
fn el_que_falla_a_ratos_se_retira_hasta_que_cambie_algo() {
    let (mut p, _) = Prueba::cedida(&TIPOS, false);
    let mut n = 0;
    let mut pasa = |p: &mut Prueba, epoca: u64| {
        n += 1;
        let mut otra = (*otra_foto(n)).clone();
        otra.epoch = epoca;
        p.pasa(1.0, Some(&Arc::new(otra))).expect("sigue");
    };
    let falla = |p: &mut Prueba, pasa: &mut dyn FnMut(&mut Prueba, u64)| {
        for _ in 0..3 {
            AVERIA.set(Averia::ModeloMalo);
            pasa(p, 3);
            AVERIA.set(Averia::Ninguna);
            for _ in 0..13 {
                pasa(p, 3);
            }
        }
    };
    let epoca = foto().epoch;
    assert_eq!(epoca, 3);
    falla(&mut p, &mut pasa);
    assert_eq!(p.a_la_vista(), REL | PED, "se le sigue dando");
    VISTAS.with_borrow_mut(Vec::clear);
    pasa(&mut p, 3);
    let calculados = VISTAS.with_borrow(|v| v.iter().any(|(t, _)| *t == Kind::Delta));
    assert!(!calculados, "se calcula para nadie");
    for _ in 0..3 {
        pasa(&mut p, 4);
    }
    assert_eq!(p.a_la_vista(), REL | DEL | PED, "otra sesión");
}

/// El lento se apaga en dos fotos y lo suyo vuelve; los demás, como si nada.
#[test]
fn el_lento_se_apaga_y_su_tipo_vuelve_al_programa_actual() {
    let (mut p, acuerdo) = Prueba::cedida(&TIPOS, false);
    TARDANZA.set(300);
    for n in 1..5 {
        p.pasa(0.1, Some(&otra_foto(n))).expect("sigue");
    }
    assert!(p.apagado(Kind::Delta));
    assert_eq!(p.a_la_vista(), REL | PED);
    assert_eq!(acuerdo.borrow().pasos.last(), Some(&(REL | PED)));
    let reloj = Instant::now();
    p.pasa(0.1, Some(&otra_foto(9))).expect("sigue");
    assert!(reloj.elapsed() < Duration::from_millis(250));
    // Uno que se atasca de verdad, a la primera.
    let (mut p, _) = Prueba::cedida(&TIPOS, false);
    TARDANZA.set(1050);
    p.pasa(0.1, Some(&otra_foto(1))).expect("sigue");
    assert!(p.apagado(Kind::Delta) && p.a_la_vista() == REL | PED);
}

/// Oculto mientras se corre y en pausa al volver: la tabla es la de la pausa, no
/// la de antes de ocultarse.
#[test]
fn al_volver_de_estar_oculto_se_ensena_lo_ultimo() {
    let mut p = Prueba::nueva(&[Kind::Relative]);
    p.mesa.oculto = true;
    for n in 1..4 {
        p.pasa(1.0, Some(&otra_foto(n))).expect("sigue");
    }
    let mut pausa = (*otra_foto(3)).clone();
    pausa.state.source_state = vantare_domain::SourceState::Paused;
    p.pasa(1.0, Some(&Arc::new(pausa.clone()))).expect("pausa");
    p.mesa.oculto = false;
    p.pasa(1.0, None).expect("vuelve");
    let ensena = p.mesa.puestos[0].tabla().expect("tabla").clone();
    let mut w = (widgets::relative::DEFINICION.nuevo)();
    let momento = |ahora| Momento {
        ahora,
        zoom: 1.0,
        reducido: false,
    };
    w.modelo(&otra_foto(3), momento(0.0));
    let debe = w.modelo(&pausa, momento(5.0));
    assert_eq!(ensena["filas"], debe["filas"]);
    assert_eq!(ensena["pausa"], true);
}

/// Perder la gráfica con muchas ventanas: se late al abrir cada una.
#[test]
fn rehacer_muchas_ventanas_sigue_latiendo() {
    let muchas = [[Kind::Pedals; 6], [Kind::Delta; 6]].concat();
    let (mut p, acuerdo) = Prueba::cedida(&muchas, false);
    p.mesa.perder_todas("prueba");
    let antes = acuerdo.borrow().pasos.len();
    p.pasa(1.0, Some(&otra_foto(1))).expect("se rehacen");
    let pasos = acuerdo.borrow().pasos.len() - antes;
    assert!(pasos > 12, "{pasos} latidos para 12 ventanas");
    // No ha sido culpa de ningún widget: vuelven sin castigo.
    for n in 2..4 {
        p.pasa(0.1, Some(&otra_foto(n))).expect("sigue");
    }
    assert_eq!(p.a_la_vista(), DEL | PED);
}

mod averias;
mod revision3_anfitrion;
mod revision4_anfitrion;
mod unica_obs;

/// Un programa actual que ya ha tocado algunos pitidos.
struct Vecino {
    tocados: Vec<&'static str>,
}

impl Cesion for Vecino {
    fn paso(&mut self, puede: Tipos, _: &mut dyn FnMut(Tipos)) -> OrdenMotor {
        OrdenMotor {
            tipos: puede,
            edicion: 0,
            mostrar: puede,
            oculto: None,
        }
    }
    fn toca_sonar(&self, clave: &str) -> bool {
        !self.tocados.contains(&clave)
    }
}

/// Una mesa solo con los avisos de sesión y su ventana de cuentas atrás, con un
/// altavoz que apunta en vez de sonar.
fn mesa_de_avisos(
    cesion: Option<Box<dyn Cesion>>,
    guardado: &str,
) -> (Mesa<Registro>, Rc<RefCell<Vec<String>>>) {
    let registro = Registro {
        texto: Rc::new(Texto::nuevo(Fuentes::Paquete).expect("DirectWrite")),
        abiertas: Vec::new(),
        caducadas: 0,
        sin_grafica: false,
        nacen_rotas: false,
    };
    let mut mesa = Mesa::nueva(registro, &[Kind::SessionAlerts], true, false, cesion);
    let oidos = Rc::<RefCell<Vec<String>>>::default();
    let apunta = oidos.clone();
    mesa.altavoz = Box::new(move |s| {
        let linea = format!("{} {}", s.clave, s.volumen);
        apunta.borrow_mut().push(linea);
    });
    let mut layout = disposicion(&[Kind::SessionAlerts, Kind::SessionAlerts]);
    for (i, companera) in ["", r#","companionFor":"session-alerts""#]
        .into_iter()
        .enumerate()
    {
        let texto = format!(r#"{{"durationSeconds":4{guardado}{companera}}}"#);
        layout.instances[i].settings =
            Settings::SessionAlerts(serde_json::from_str(&texto).expect("ajustes"));
        layout.instances[i].id = format!("avisos-{i}");
    }
    mesa.disponer(layout, vec![PANTALLA], false, 0.0);
    (mesa, oidos)
}

/// Diez segundos con tres carreras en el calendario: dos ya avisan y otra no.
fn escuchar(mesa: &mut Mesa<Registro>) {
    let mut foto = fuente::fotos_de_escena(include_str!(
        "../../../ui/fixtures/session-alerts-default.scene.json"
    ))
    .expect("escena")
    .remove(4);
    foto.origin.source.kind = vantare_domain::SourceKind::Live;
    let foto = Arc::new(foto);
    let instante = Instant::now();
    let carreras = [("a", 200_000), ("b", 250_000), ("c", 3_000_000)].map(|(id, starts_at_ms)| {
        vantare_domain::session_alerts::CalendarInput {
            id: id.into(),
            label: "Spa".into(),
            starts_at_ms,
        }
    });
    assert!(mesa.con_agenda());
    for i in 0..40_u32 {
        let ahora = 1.0 + f64::from(i) / 4.0;
        if i == 0 {
            mesa.llega(&foto, ahora, instante);
        }
        if i % 2 == 0 {
            mesa.agenda(&carreras, ahora);
        }
        mesa.caducar(ahora);
        mesa.relevar(true, ahora);
        mesa.pintar(ahora);
    }
}

/// Cada aviso suena una vez, solo el de la ventana grande y con su volumen; el
/// que ya ha tocado el programa actual, ninguna.
#[test]
fn los_pitidos_pasan_por_el_acuerdo() {
    let con = |tocados: Vec<&'static str>, guardado: &str, oculto: bool| {
        let (mut mesa, oidos) = mesa_de_avisos(Some(Box::new(Vecino { tocados })), guardado);
        mesa.oculto = oculto;
        escuchar(&mut mesa);
        oidos.take()
    };
    assert_eq!(
        con(vec![], r#","volume":35"#, false),
        ["calendar:a/Spa/5 35", "calendar:b/Spa/5 35"]
    );
    assert_eq!(
        con(vec!["calendar:a/Spa/5"], "", false),
        ["calendar:b/Spa/5 70"]
    );
    for (guardado, oculto) in [
        (r#","sound":false"#, false),
        (r#","volume":0"#, false),
        ("", true),
    ] {
        assert_eq!(con(vec![], guardado, oculto).len(), 0, "{guardado}");
    }
    // Sin acuerdo no se sabe si lo toca el otro: calla.
    let (mut mesa, oidos) = mesa_de_avisos(None, "");
    escuchar(&mut mesa);
    assert_eq!(oidos.borrow().len(), 0);
}

/// Un corte del núcleo quita los permisos un segundo y los devuelve: nace otro
/// widget y, con el núcleo reiniciado, otra época y otro número de sesión. El
/// aviso ya dado no vuelve a sonar ni a verse; el siguiente, sí.
#[test]
fn un_corte_de_permisos_no_repite_el_aviso() {
    let base = fuente::fotos_de_escena(include_str!(
        "../../../ui/fixtures/session-alerts-default.scene.json"
    ))
    .expect("escena")
    .remove(0);
    let inicio = Instant::now();
    let (mut mesa, oidos) = mesa_de_avisos(Some(Box::new(Vecino { tocados: vec![] })), "");
    // El reloj de la sesión no se para con el corte.
    let mut vuelta = |ahora: f64, epoca: u64| {
        let mut f = base.clone();
        f.origin.source.kind = vantare_domain::SourceKind::Live;
        (f.epoch, f.sequence) = (epoca, (ahora * 1000.0) as u64);
        f.state.session.id.0 = epoca;
        f.state.session.elapsed_s = Quality::Reliable(1000.0 + ahora);
        f.state.session.timing.scheduled_end_s = Quality::Reliable(1200.0);
        let instante = inicio + Duration::from_secs_f64(ahora);
        mesa.llega(&Arc::new(f), ahora, instante);
        mesa.caducar(ahora);
        mesa.relevar(true, ahora);
        // Un segundo sin permisos, a los siete.
        mesa.permisos(|_| !(7.0..8.0).contains(&ahora), ahora);
        mesa.pintar(ahora);
        let grande = mesa.puestos[0].tabla();
        grande.is_some_and(|m| m["a_la_vista"] == true)
    };
    let mut despues = Vec::new();
    for i in 0..600_u32 {
        let ahora = 1.0 + f64::from(i) / 4.0;
        let se_ve = vuelta(ahora, if ahora < 7.0 { 1 } else { 2 });
        if se_ve && ahora >= 7.0 {
            despues.push(ahora);
        }
    }
    let oidos: Vec<String> = oidos.take();
    assert_eq!(
        oidos,
        ["session:1:1/PRÁCTICAS/5 70", "session:2:2/PRÁCTICAS/1 70"]
    );
    // Lo único que se ve después del corte es el del último minuto.
    assert!(despues[0] >= 139.0, "{despues:?}");
}

/// «Llego o no llego»: lo de pago lo dan los derechos, sin reiniciar nada.
#[test]
fn lo_de_pago_llega_y_se_va_sin_reiniciar() {
    const FUEL: [Kind; 1] = [Kind::FuelStrategy];
    let mut carrera =
        fuente::fotos_de_escena(include_str!("../widgets/fuel_strategy/llego.scene.json"))
            .expect("escena")
            .remove(0);
    carrera.state.driving_situation = DrivingSituation::OnTrack;
    let carrera = Arc::new(carrera);
    let mut p = Prueba::para(&FUEL, &FUEL, false, true, None);
    let linea = |p: &Prueba| {
        let tabla = p.mesa.puestos[0].tabla().expect("tabla").clone();
        (tabla["talla"].clone(), tabla["linea_izq"].clone())
    };
    // Permitido y sin saber nada de lo de pago: lo mínimo.
    p.mesa.permisos(|_| true, 0.0);
    p.pasa(1.0, Some(&carrera)).expect("arranca");
    assert_eq!(linea(&p), ("gratis".into(), "".into()));
    let gratis = p.ventana(Kind::FuelStrategy).expect("ventana");
    // Gana Pro.
    p.mesa.completar(|_| true, p.ahora);
    p.pasa(1.0, None).expect("Pro");
    let (talla, izq) = linea(&p);
    assert_eq!(talla, "completa");
    assert_ne!(izq, "", "con Pro se dice cuándo parar");
    let pro = p.ventana(Kind::FuelStrategy).expect("ventana");
    assert!(!Rc::ptr_eq(&gratis, &pro), "ventana nueva");
    // Caduca: fuera al momento, sin esperar otra foto ni conservar la ventana.
    p.mesa.completar(|_| false, p.ahora);
    assert_eq!(linea(&p), ("gratis".into(), "".into()));
    assert!(p.ventana(Kind::FuelStrategy).is_none());
    p.pasa(1.0, None).expect("Free");
    assert!(!Rc::ptr_eq(
        &pro,
        &p.ventana(Kind::FuelStrategy).expect("ventana")
    ));
    // Perderlo todo y volver con Pro de golpe: nace ya entero.
    p.mesa.permisos(|_| false, p.ahora);
    p.mesa.completar(|_| true, p.ahora);
    p.mesa.permisos(|_| true, p.ahora);
    p.pasa(1.0, Some(&carrera)).expect("vuelve");
    assert_eq!(linea(&p).0, "completa");
}
