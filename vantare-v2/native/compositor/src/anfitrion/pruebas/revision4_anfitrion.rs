//! Cuarta revisión (#3048): los 18 widgets a la vez con el programa actual al
//! lado, un núcleo que se muere, y las señales que aún no se habían pedido. Las
//! que hoy fallan llevan `falla_` y están ignoradas.
use std::sync::atomic::AtomicU64;

use vantare_domain::{SourceKind, SourceState};
use vantare_ipc::Photo;
use vantare_ipc::relevo::{
    Motor, OrdenPrincipal, PRISA, Principal, Reclamacion, VistoDesdeMotor, sonido,
};

use super::*;
use crate::anfitrion::puesto::Puesto;
use crate::datos::fuente::Canal;

fn tuberia(cual: &str) -> String {
    format!("vantare-revision4-{cual}-{}", std::process::id())
}

pub(super) fn escena_de(nombre: &str) -> Snapshot {
    let ruta = format!(
        "{}/../ui/fixtures/{nombre}.scene.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let mut foto = fuente::fotos_de_escena(&std::fs::read_to_string(ruta).expect("escena"))
        .expect("fotos")
        .remove(0);
    foto.origin.source.kind = SourceKind::Live;
    foto
}

fn todos() -> Vec<Kind> {
    widgets::todos().iter().map(|d| d.tipo).collect()
}

/// Una mesa con los widgets de verdad.
pub(super) fn mesa(tipos: &[Kind], cesion: Option<Box<dyn Cesion>>) -> Mesa<Registro> {
    let registro = Registro {
        texto: Rc::new(Texto::nuevo(Fuentes::Paquete).expect("DirectWrite")),
        abiertas: Vec::new(),
        caducadas: 0,
        sin_grafica: false,
        nacen_rotas: false,
    };
    Mesa::nueva(registro, tipos, cesion.is_some(), false, cesion)
}

pub(super) fn vuelta(m: &mut Mesa<Registro>, foto: Option<&Arc<Snapshot>>, t: f64, cero: Instant) {
    if let Some(f) = foto {
        m.llega(f, t, cero + Duration::from_secs_f64(t));
    }
    let layout = m.layout.clone();
    m.recuperar(t, || (layout.clone(), vec![PANTALLA]))
        .expect("sigue");
    m.caducar(t);
    m.repasar();
    m.relevar(true, t);
    m.pintar(t);
}

// ------------------------------------------------------------ núcleo muerto

/// Lo que llega por la tubería en los `segundos` siguientes a morir el núcleo.
fn tras_morir(mut siguiente: impl FnMut() -> Option<Photo>) -> Option<SourceState> {
    let desde = Instant::now();
    let mut ultimo = None;
    while desde.elapsed() < Duration::from_secs(8) {
        if let Some(f) = siguiente() {
            ultimo = Some(f.snapshot.state.source_state);
        }
    }
    ultimo
}

/// El núcleo se muere con el coche en marcha. El programa actual, a los cinco
/// segundos sin oírlo, pasa a «desconectado» (`ipc/src/source.rs`, `PipeHealth`);
/// el motor no. En producto lo tapa el permiso, que caduca a los dos segundos sin
/// núcleo y lo esconde todo; sin permisos de por medio (desarrollo), no.
#[test]
fn revision4_falla_si_muere_el_nucleo_se_dice() {
    let nombre = tuberia("muere");
    let mut nucleo = vantare_ipc::Publisher::new(&nombre, |_| true).expect("tubería");
    let mut foto = escena_de("delta-vantare");
    foto.state.source_state = SourceState::Live;
    let demanda = conducta_de(&[Kind::Delta]);
    let actual = vantare_ipc::source::layout_feed(
        &nombre,
        vantare_ipc::source::DemandHandle::new(demanda.clone()),
    )
    .expect("actual");
    let mut canal = Canal::abrir(Some(&nombre)).expect("motor");
    canal.pedir(demanda).expect("demanda");
    let (mut del_motor, mut del_actual) = (None, None);
    for i in 0..60 {
        foto.sequence += 1;
        nucleo.publish(Arc::new(foto.clone())).expect("publica");
        del_motor = canal.siguiente(Duration::from_millis(50)).or(del_motor);
        del_actual = actual.try_recv().ok().or(del_actual);
        if i > 5 && del_motor.is_some() && del_actual.is_some() {
            break;
        }
    }
    assert!(del_motor.is_some() && del_actual.is_some(), "no llega nada");
    drop(nucleo);
    let (motor, actual) = std::thread::scope(|s| {
        let m = s.spawn(move || tras_morir(|| canal.siguiente(Duration::from_millis(50))));
        let a = s.spawn(|| tras_morir(|| actual.recv_timeout(Duration::from_millis(50)).ok()));
        (m.join().expect("motor"), a.join().expect("actual"))
    });
    assert_eq!(
        actual,
        Some(SourceState::Lost),
        "control: el actual lo dice"
    );
    assert_eq!(
        motor,
        Some(SourceState::Lost),
        "el motor se queda con lo último"
    );
}

fn conducta_de(tipos: &[Kind]) -> vantare_ipc::Demand {
    let layout = disposicion(tipos);
    crate::datos::conducta::demanda_de(&layout.instances.iter().collect::<Vec<_>>())
}

/// El núcleo sigue vivo (late y renueva los permisos) pero deja de dar fotos: se
/// ha quedado atascado leyendo el juego. En marcha manda una foto nueva al menos
/// cada medio segundo, aunque sea para decir que está caducada. Los dos programas
/// se quedan con la última como si fuera de ahora.
#[test]
fn revision4_falla_un_nucleo_atascado_se_dice() {
    let nombre = tuberia("atascado");
    let mut nucleo = vantare_ipc::Publisher::new(&nombre, |_| true).expect("tubería");
    let mut foto = escena_de("delta-vantare");
    foto.state.source_state = SourceState::Live;
    let demanda = conducta_de(&[Kind::Delta]);
    let actual = vantare_ipc::source::layout_feed(
        &nombre,
        vantare_ipc::source::DemandHandle::new(demanda.clone()),
    )
    .expect("actual");
    let mut canal = Canal::abrir(Some(&nombre)).expect("motor");
    canal.pedir(demanda).expect("demanda");
    for _ in 0..40 {
        foto.sequence += 1;
        nucleo.publish(Arc::new(foto.clone())).expect("publica");
        canal.siguiente(Duration::from_millis(50));
        while actual.try_recv().is_ok() {}
    }
    // Vivo, pero callado.
    let (motor, actual) = std::thread::scope(|s| {
        let m = s.spawn(move || tras_morir(|| canal.siguiente(Duration::from_millis(50))));
        let a = s.spawn(|| tras_morir(|| actual.recv_timeout(Duration::from_millis(50)).ok()));
        (m.join().expect("motor"), a.join().expect("actual"))
    });
    drop(nucleo);
    // `Live` es la última que quedaba por leer.
    let lo_dice = |e: Option<SourceState>| e.is_some_and(|e| e != SourceState::Live);
    assert!(
        lo_dice(motor) && lo_dice(actual),
        "ocho segundos sin fotos y nadie lo dice: motor {motor:?}, actual {actual:?}"
    );
}

/// Un núcleo que late pero no manda fotos, en todos y por la tubería de verdad:
/// lo que se veía en marcha no puede seguir ahí como si fuera de ahora.
#[test]
fn revision4_falla_un_minuto_sin_nucleo_no_deja_datos_vivos() {
    let igual = |tipo: Kind| {
        let d = widgets::definicion(tipo).expect("registrado");
        let nombre = tuberia(&format!("callado-{}", tipo.name()));
        let mut nucleo = vantare_ipc::Publisher::new(&nombre, |_| true).expect("tubería");
        let mut m = mesa(&[tipo], Some(Box::new(Vecino { tocados: vec![] })));
        m.disponer(disposicion(&[tipo]), vec![PANTALLA], false, 0.0);
        let mut canal = Canal::abrir(Some(&nombre)).expect("motor");
        canal.pedir(m.demanda()).expect("demanda");
        let (cero, mut foto) = (Instant::now(), escena_de(d.escenas[0]));
        foto.state.source_state = SourceState::Live;
        // Su escena no trae daños y sin ellos no enseña nada que pueda caducar.
        if tipo == Kind::CarDamageVisual
            && let Some(j) = &mut foto.state.player
        {
            j.damage.zones = vantare_domain::Quality::Reliable([2; 8]);
        }
        let mut correr = |m: &mut Mesa<Registro>, segundos: f64, publica: bool| {
            let desde = Instant::now();
            while desde.elapsed().as_secs_f64() < segundos {
                if publica {
                    foto.sequence += 1;
                    nucleo.publish(Arc::new(foto.clone())).expect("publica");
                }
                let f = canal.siguiente(Duration::from_millis(50));
                let t = 1.0 + cero.elapsed().as_secs_f64();
                vuelta(m, f.as_ref().map(|f| &f.snapshot), t, cero);
            }
        };
        correr(&mut m, 1.5, true);
        let antes = m.puestos[0].tabla().cloned().expect("llega");
        correr(&mut m, 4.0, false);
        m.puestos[0].tabla() == Some(&antes) && m.puestos[0].puede_reclamar()
    };
    let malos: Vec<&str> = std::thread::scope(|s| {
        // Vuelta rápida anuncia a propósito algo que ya ha pasado.
        let hilos: Vec<_> = todos()
            .into_iter()
            .filter(|tipo| *tipo != Kind::FastestLap)
            .map(|tipo| (tipo, s.spawn(move || igual(tipo))))
            .collect();
        hilos
            .into_iter()
            .filter_map(|(tipo, h)| h.join().expect("hilo").then_some(tipo.name()))
            .collect()
    });
    assert!(malos.is_empty(), "{} de 17 igual: {malos:?}", malos.len());
}

// ------------------------------------------------ señales sin pedir, en pausa

/// En pausa se añade un widget (o una opción) que necesita señales que aún no se
/// pedían. El núcleo manda la foto con ellas enseguida: tienen que verse.
#[test]
fn revision4_falla_anadir_un_widget_en_pausa_ensena_sus_datos() {
    let mut malos = Vec::new();
    for tipo in todos() {
        let d = widgets::definicion(tipo).expect("registrado");
        if tipo == Kind::SessionAlerts || tipo == Kind::FastestLap {
            continue;
        }
        let nombre = tuberia(tipo.name());
        let mut nucleo = vantare_ipc::Publisher::new(&nombre, |_| true).expect("tubería");
        let mut foto = escena_de(d.escenas[0]);
        foto.state.source_state = SourceState::Paused;
        // Uno que pide otra cosa: el Radar, o el Tiempo si el nuevo es el Radar.
        let otro = if tipo == Kind::Radar {
            Kind::TrackWeather
        } else {
            Kind::Radar
        };
        let mut m = mesa(&todos(), None);
        m.disponer(disposicion(&[otro]), vec![PANTALLA], false, 0.0);
        let mut canal = Canal::abrir(Some(&nombre)).expect("motor");
        canal.pedir(m.demanda()).expect("demanda");
        let cero = Instant::now();
        let mut correr = |m: &mut Mesa<Registro>, canal: &mut Canal, desde: f64| -> usize {
            let mut llegan = 0;
            for i in 0..60 {
                foto.sequence += 1;
                nucleo.publish(Arc::new(foto.clone())).expect("publica");
                let f = canal.siguiente(Duration::from_millis(100));
                // Solo cuentan las que ya traen lo pedido: con el equipo cargado
                // llegan antes varias de las de antes.
                let pedida = m.demanda().mask();
                llegan += usize::from(
                    f.as_ref()
                        .is_some_and(|f| f.demand.mask() & pedida == pedida),
                );
                if let Some(f) = &f {
                    m.traer(&f.demand);
                }
                vuelta(
                    m,
                    f.as_ref().map(|f| &f.snapshot),
                    desde + f64::from(i) * 0.1,
                    cero,
                );
                if llegan > 4 {
                    break;
                }
            }
            llegan
        };
        assert!(correr(&mut m, &mut canal, 1.0) > 4, "{tipo:?}: no llega");
        m.disponer(disposicion(&[otro, tipo]), vec![PANTALLA], false, 20.0);
        canal.pedir(m.demanda()).expect("demanda");
        assert!(correr(&mut m, &mut canal, 21.0) > 4, "{tipo:?}: no llega");
        let visto = m.puestos[1].tabla().cloned().expect("tabla");
        // Lo mismo con todo pedido desde el principio.
        let mut b = mesa(&todos(), None);
        b.disponer(disposicion(&[otro, tipo]), vec![PANTALLA], false, 0.0);
        canal.pedir(b.demanda()).expect("demanda");
        assert!(correr(&mut b, &mut canal, 41.0) > 4, "{tipo:?}: no llega");
        let debe = b.puestos[1].tabla().cloned().expect("tabla");
        if visto != debe {
            let distintos: Vec<String> = debe
                .as_object()
                .into_iter()
                .flatten()
                .filter(|(k, v)| visto[k.as_str()] != **v)
                .take(4)
                .map(|(k, v)| {
                    let corto = |v: &Value| v.to_string().chars().take(40).collect::<String>();
                    format!("{k}: {} → {}", corto(&visto[k.as_str()]), corto(v))
                })
                .collect();
            println!("{}: {}", tipo.name(), distintos.join(" | "));
            malos.push(tipo.name());
        }
    }
    assert!(
        malos.is_empty(),
        "{} con datos que faltan: {malos:?}",
        malos.len()
    );
}

// ------------------------------------------------------------------- trazas

/// Con el rendimiento de fábrica (40 por segundo) y el núcleo a 60, el dominio
/// cortaba la traza en cada foto saltada y no quedaba línea.
#[test]
fn revision4_falla_la_traza_se_ve_con_el_rendimiento_de_fabrica() {
    let mut malos = Vec::new();
    for (tipo, nombre) in [
        (Kind::InputTelemetry, "input-telemetry-default"),
        (Kind::DeltaTrace, "delta-trace-default"),
    ] {
        for nivel in [
            vantare_domain::performance::Level::Maximum,
            vantare_domain::performance::Level::Balanced,
        ] {
            let mut foto = escena_de(nombre);
            foto.state.source_state = SourceState::Live;
            let mut m = mesa(&[tipo], None);
            let mut layout = disposicion(&[tipo]);
            layout.performance.level = nivel;
            m.disponer(layout, vec![PANTALLA], false, 0.0);
            let cero = Instant::now();
            for i in 0..600_u32 {
                let t = f64::from(i) / 60.0;
                foto.sequence += 1;
                foto.origin.received_at = Duration::from_secs_f64(100.0 + t);
                if let Some(p) = &mut foto.state.player {
                    let v = 0.5 + 0.5 * (t * 2.0).sin();
                    p.telemetry.throttle = Quality::Reliable(v);
                    p.telemetry.brake = Quality::Reliable(1.0 - v);
                    p.delta_best_s = Quality::Reliable(v - 0.5);
                }
                let (mio, largo) = (
                    foto.state.player.map(|p| p.car),
                    foto.state.session.track_length_m.current().copied(),
                );
                for c in foto.state.cars.iter_mut().filter(|c| Some(c.id) == mio) {
                    if let Some(largo) = largo {
                        c.lap_distance_m = Quality::Reliable(largo * (0.1 + t / 60.0));
                    }
                }
                vuelta(&mut m, Some(&Arc::new(foto.clone())), 1.0 + t, cero);
            }
            let tabla = m.puestos[0].tabla().expect("tabla");
            // Muestras seguidas con dato: solo entre ellas hay línea.
            let (campo, ancho) = if tipo == Kind::InputTelemetry {
                ("historia", 4)
            } else if tabla["vuelta"].as_array().is_some_and(|v| !v.is_empty()) {
                ("vuelta", 3)
            } else {
                ("reciente", 3)
            };
            let v = tabla[campo].as_array().expect("traza");
            let con: Vec<bool> = v
                .chunks(ancho)
                .map(|c| c[1..].iter().any(|x| !x.is_null()))
                .collect();
            let tramos = con.windows(2).filter(|p| p[0] && p[1]).count();
            println!(
                "{} · {nivel:?}: {} muestras, {tramos} tramos de línea",
                tipo.name(),
                con.iter().filter(|c| **c).count()
            );
            if tramos < 50 {
                malos.push(format!("{} {nivel:?}: {tramos} tramos", tipo.name()));
            }
        }
    }
    assert!(malos.is_empty(), "sin línea: {malos:?}");
}

// ---------------------------------------------------------- los 18, cedidos

/// Los dos programas con la lógica de verdad y un reloj de mentira.
struct Mundo {
    ms: u64,
    motor: Motor,
    id: u64,
    ultimo_id: u64,
    latido: u64,
    pedido: (u32, Tipos),
    actual: Principal,
    orden: OrdenPrincipal,
    proximo: u64,
    tabla: Vec<AtomicU64>,
}

impl Mundo {
    fn nuevo() -> Self {
        let (actual, orden) = Principal::arrancar(0, None);
        Self {
            ms: 0,
            motor: Motor::default(),
            id: 0,
            ultimo_id: 0,
            latido: 0,
            pedido: (0, 0),
            actual,
            orden,
            proximo: 0,
            tabla: (0..sonido::HUECOS).map(|_| AtomicU64::new(0)).collect(),
        }
    }
    fn turno_del_actual(&mut self) {
        if self.ms < self.proximo {
            return;
        }
        let visto = (self.id != 0).then_some(Reclamacion {
            id: self.id,
            latido: self.latido,
            edicion: self.pedido.0,
            tipos: self.pedido.1,
        });
        self.orden = self.actual.paso(self.ms, visto);
        self.proximo = self.ms + if self.orden.a_medias() { PRISA } else { 200 };
    }
}

struct Vivo(Rc<RefCell<Mundo>>);

impl Cesion for Vivo {
    fn paso(&mut self, puede: Tipos, esconder: &mut dyn FnMut(Tipos)) -> OrdenMotor {
        let m = &mut *self.0.borrow_mut();
        m.latido += u64::from(m.id != 0);
        let visto = VistoDesdeMotor::Presente {
            acuse: m.orden.acuse,
            edicion: m.orden.edicion,
            acusados: m.orden.acusados,
            oculto: false,
        };
        let orden = m.motor.paso(m.ms, puede, m.id, visto);
        esconder(!orden.mostrar);
        if orden.tipos == 0 {
            m.id = 0;
        } else if m.id == 0 {
            m.ultimo_id += 1;
            (m.id, m.latido) = (m.ultimo_id, 0);
        }
        m.pedido = (orden.edicion, orden.tipos);
        orden
    }
    fn toca_sonar(&self, clave: &str) -> bool {
        let m = self.0.borrow();
        sonido::anotar(&m.tabla, 7, sonido::identidad(clave), 1000)
    }
}

/// Los 18 cedidos; cada uno se suelta (se quita su permiso) y se vuelve a ceder
/// dos veces. Nunca los dos a la vez; sin nadie, solo mientras dura el relevo.
#[test]
fn revision4_los_dieciocho_van_y_vuelven_sin_verse_dobles() {
    let mundo = Rc::new(RefCell::new(Mundo::nuevo()));
    let tipos = todos();
    let registro = Registro {
        texto: Rc::new(Texto::nuevo(Fuentes::Paquete).expect("DirectWrite")),
        abiertas: Vec::new(),
        caducadas: 0,
        sin_grafica: false,
        nacen_rotas: false,
    };
    let mut m = Mesa::nueva(
        registro,
        &tipos,
        true,
        true,
        Some(Box::new(Vivo(mundo.clone()))),
    );
    m.permisos(|_| true, 0.0);
    m.disponer(disposicion(&tipos), vec![PANTALLA], false, 0.0);
    let base = escena_de("standings-default");
    let (cero, mut t, mut n) = (Instant::now(), 1.0, 0_u64);
    let mut sin_nadie = vec![0_u64; tipos.len()];
    let mut peor = vec![0_u64; tipos.len()];
    let mut paso = |m: &mut Mesa<Registro>, quitado: Option<Kind>| {
        n += 1;
        t += 0.02;
        mundo.borrow_mut().ms = n * 20;
        mundo.borrow_mut().turno_del_actual();
        m.permisos(|k| Some(k) != quitado, t);
        let mut f = base.clone();
        f.sequence += n;
        vuelta(m, Some(&Arc::new(f)), t, cero);
        let orden = mundo.borrow().orden;
        for (i, k) in tipos.iter().enumerate() {
            let visible = m.puestos.iter().any(|p| {
                p.tipo() == *k
                    && p.lienzo
                        .as_ref()
                        .is_some_and(|l| l.superficie.ventana.borrow().visible)
            });
            let cedido = orden.cedidos & bit(*k) != 0;
            assert!(cedido || !visible, "{k:?}: los dos a la vez, vuelta {n}");
            sin_nadie[i] = if cedido && !visible {
                sin_nadie[i] + 20
            } else {
                0
            };
            peor[i] = peor[i].max(sin_nadie[i]);
        }
        orden.cedidos
    };
    let mut cedidos = 0;
    for _ in 0..100 {
        cedidos = paso(&mut m, None);
    }
    let todos_bits = tipos.iter().fold(0, |a, k| a | bit(*k));
    assert_eq!(cedidos, todos_bits, "no se ceden todos");
    for k in &tipos {
        for _ in 0..2 {
            for _ in 0..40 {
                cedidos = paso(&mut m, Some(*k));
            }
            assert_eq!(cedidos, todos_bits & !bit(*k), "{k:?} no vuelve solo");
            for _ in 0..90 {
                cedidos = paso(&mut m, None);
            }
            assert_eq!(cedidos, todos_bits, "{k:?} no se vuelve a ceder");
        }
    }
    println!("peor rato sin nadie, por tipo: {peor:?} ms");
    assert!(peor.iter().all(|ms| *ms <= 500), "sin nadie: {peor:?}");
}

/// El mismo aviso visto por los dos programas durante varios relevos: suena una
/// vez entre los dos, y al cortarse los permisos no se repite.
#[test]
fn revision4_un_aviso_suena_una_vez_entre_los_dos() {
    let mundo = Rc::new(RefCell::new(Mundo::nuevo()));
    let (mut motor, oidos) = mesa_de_avisos(Some(Box::new(Vivo(mundo.clone()))), "");
    // El programa actual: el mismo widget con su propia marca en la tabla.
    let mut actual = (widgets::session_alerts::DEFINICION.nuevo)();
    actual.ajustar(
        &Settings::default_for(Kind::SessionAlerts),
        Preferences::default(),
    );
    let base = escena_de("session-alerts-default");
    let cero = Instant::now();
    let mut suena_actual = Vec::new();
    for n in 0..1300_u64 {
        let t = 1.0 + n as f64 * 0.25;
        mundo.borrow_mut().ms = n * 250;
        mundo.borrow_mut().turno_del_actual();
        let mut f = base.clone();
        f.sequence = n + 1;
        f.state.session.elapsed_s = Quality::Reliable(1000.0 + t);
        f.state.session.timing.scheduled_end_s = Quality::Reliable(1320.0);
        let f = Arc::new(f);
        vuelta(&mut motor, Some(&f), t, cero);
        // Va y viene cada diez segundos.
        motor.relevar((n / 40) % 2 == 0, t);
        let momento = Momento {
            ahora: t,
            zoom: 1.0,
            reducido: false,
        };
        actual.modelo(&f, momento);
        for s in actual.sonidos() {
            let m = mundo.borrow();
            if sonido::anotar(&m.tabla, 8, sonido::identidad(&s.clave), 1000) {
                suena_actual.push(s.clave);
            }
        }
    }
    let total = oidos.borrow().len() + suena_actual.len();
    println!("motor {:?}; actual {suena_actual:?}", oidos.borrow());
    assert_eq!(total, 2, "cinco minutos y último minuto, una vez cada uno");
}

// ------------------------------------------------------------- aislamiento

thread_local! {
    static ROTO: Cell<Option<(Kind, u8)>> = const { Cell::new(None) };
}

/// El widget de verdad, con una avería a la orden: 0, pánico; 1, modelo malo; 2,
/// receta mala; 3, lento.
struct Averiado(Kind, Box<dyn Widget>);

impl Averiado {
    fn es(&self, como: u8) -> bool {
        ROTO.get() == Some((self.0, como))
    }
}

impl Widget for Averiado {
    fn ajustar(&mut self, a: &Settings, p: Preferences) {
        self.1.ajustar(a, p);
    }
    fn tamano(&self) -> (f32, f32) {
        self.1.tamano()
    }
    fn receta(&self, z: f32) -> Result<Carga, String> {
        if self.es(2) {
            return Err("mala".into());
        }
        self.1.receta(z)
    }
    fn version_de_receta(&self) -> usize {
        self.1.version_de_receta() + usize::from(self.es(2)) * 1000
    }
    fn modelo(&mut self, f: &dyn crate::comun::pausa::Foto, m: Momento) -> Value {
        assert!(!self.es(0), "avería");
        if self.es(3) {
            confianza::trabajar(400);
        }
        let mut v = self.1.modelo(f, m);
        if self.es(1) {
            v["pausa_texto"] = serde_json::json!([1, 2]);
        }
        v
    }
    fn sin_datos(&self, t: &str) -> Value {
        self.1.sin_datos(t)
    }
    fn activo(&self) -> bool {
        self.1.activo()
    }
}

fn averiables(tipo: Kind) -> Option<&'static Definicion> {
    macro_rules! uno {
        ($($k:ident),*) => {
            match tipo {
                $(Kind::$k => {
                    static D: Definicion = Definicion {
                        tipo: Kind::$k,
                        nuevo: || Box::new(Averiado(Kind::$k,
                            (widgets::definicion(Kind::$k).expect("registrado").nuevo)())),
                        escenas: &[],
                    };
                    Some(&D)
                })*
                _ => None,
            }
        };
    }
    uno!(
        BroadcastTower,
        CarDamageVisual,
        Delta,
        DeltaTrace,
        FastestLap,
        FuelStrategy,
        HeadToHead,
        InputTelemetry,
        MulticlassRelative,
        Pedals,
        PedalsTelemetry,
        RacingFlags,
        Radar,
        Relative,
        SessionAlerts,
        Standings,
        TrackMap,
        TrackWeather
    )
}

/// Dos de cada tipo, con la avería en uno: los otros 17 siguen al día y pintando.
#[test]
fn revision4_ninguno_de_los_dieciocho_arrastra_a_los_demas() {
    let tipos = todos();
    let base = escena_de("standings-default");
    for (cual, roto) in tipos.iter().enumerate() {
        for como in 0..4_u8 {
            // El lento gasta procesador de verdad: con tres basta.
            if como == 3 && cual % 6 != 0 {
                continue;
            }
            ROTO.set(None);
            let mut m = mesa(&tipos, None);
            m.catalogo = averiables;
            let mut layout = disposicion(&tipos);
            for (i, k) in tipos.iter().enumerate() {
                let mut otra = instancia(*k);
                otra.id = format!("otra-{i}");
                otra.x = 900.0;
                layout.instances.push(otra);
            }
            m.disponer(layout, vec![PANTALLA], false, 0.0);
            let cero = Instant::now();
            let foto = |m: &mut Mesa<Registro>, n: u32| {
                let mut f = base.clone();
                f.sequence += u64::from(n);
                f.origin.received_at += Duration::from_millis(u64::from(n) * 200);
                for (i, c) in (0_u32..).zip(&mut f.state.cars) {
                    c.class_position = Quality::Reliable((i + n) % 60 + 1);
                    c.position = Quality::Reliable((i + n) % 60 + 1);
                }
                vuelta(m, Some(&Arc::new(f)), 1.0 + f64::from(n) * 0.2, cero);
            };
            for n in 0..4 {
                foto(&mut m, n);
            }
            let sanos = |m: &Mesa<Registro>| {
                m.puestos
                    .iter()
                    .filter(|p| p.tipo() != *roto && !p.puede_reclamar())
                    .map(Puesto::tipo)
                    .collect::<Vec<_>>()
            };
            assert_eq!(sanos(&m), [], "antes de nada");
            ROTO.set(Some((*roto, como)));
            for n in 4..12 {
                foto(&mut m, n);
            }
            assert_eq!(sanos(&m), [], "{roto:?}, avería {como}: arrastra");
            assert!(
                m.puestos
                    .iter()
                    .filter(|p| p.apagado())
                    .all(|p| p.tipo() == *roto),
                "{roto:?}, avería {como}: apaga a otro"
            );
            ROTO.set(None);
        }
    }
}

/// Se pierde la gráfica a mitad, vuelve; el equipo se suspende ocho horas; se
/// quita el monitor y se vuelve a poner. Todos acaban al día.
#[test]
fn revision4_grafica_suspension_y_monitores_con_los_dieciocho() {
    let tipos = todos();
    let mut m = mesa(&tipos, None);
    m.disponer(disposicion(&tipos), vec![PANTALLA], false, 0.0);
    let base = escena_de("standings-default");
    let (cero, mut t, mut n) = (Instant::now(), 1.0, 0_u64);
    let mut correr = |m: &mut Mesa<Registro>, salto: f64, vueltas: u32| {
        t += salto;
        for _ in 0..vueltas {
            (n, t) = (n + 1, t + 0.25);
            let mut f = base.clone();
            f.sequence += n;
            vuelta(m, Some(&Arc::new(f)), t, cero);
        }
        t
    };
    let faltan = |m: &Mesa<Registro>| {
        m.puestos
            .iter()
            .filter(|p| !p.puede_reclamar())
            .map(Puesto::tipo)
            .collect::<Vec<_>>()
    };
    correr(&mut m, 0.0, 6);
    assert_eq!(faltan(&m), [], "arranca");
    // Gráfica: caen todas a la vez y tarda diez segundos en volver.
    m.taller.sin_grafica = true;
    m.perder_todas("prueba");
    correr(&mut m, 0.0, 40);
    assert_eq!(faltan(&m).len(), tipos.len());
    m.taller.sin_grafica = false;
    correr(&mut m, 0.0, 12);
    assert_eq!(faltan(&m), [], "tras la gráfica");
    // Suspensión.
    correr(&mut m, 8.0 * 3600.0, 8);
    assert_eq!(faltan(&m), [], "tras la suspensión");
    // Sin monitor, y otra vez con él.
    let ahora = correr(&mut m, 0.0, 1);
    let layout = m.layout.clone();
    m.disponer(layout.clone(), Vec::new(), true, ahora);
    correr(&mut m, 0.0, 1);
    let ahora = correr(&mut m, 0.0, 4);
    m.disponer(layout, vec![PANTALLA], true, ahora);
    correr(&mut m, 0.0, 12);
    assert_eq!(faltan(&m), [], "tras volver el monitor");
}

/// Se cambia el aspecto del Relative justo cuando un coche acaba de entrar en
/// boxes: lo que recuerda del aspecto de antes no puede tumbar el nuevo.
#[test]
fn revision4_falla_cambiar_de_aspecto_con_un_coche_entrando_en_boxes() {
    let mut m = mesa(&[Kind::Relative], None);
    let mut layout = disposicion(&[Kind::Relative]);
    m.disponer(layout.clone(), vec![PANTALLA], false, 0.0);
    let cero = Instant::now();
    let mut foto = escena_de("relative-vantare");
    let mio = foto.state.player.map(|p| p.car);
    for c in &mut foto.state.cars {
        c.in_pits = Quality::Reliable(false);
    }
    vuelta(&mut m, Some(&Arc::new(foto.clone())), 1.0, cero);
    for c in foto.state.cars.iter_mut().filter(|c| Some(c.id) != mio) {
        c.in_pits = Quality::Reliable(true);
    }
    foto.sequence += 1;
    vuelta(&mut m, Some(&Arc::new(foto.clone())), 1.2, cero);
    assert!(m.puestos[0].puede_reclamar(), "en Vantare");
    layout.instances[0].settings = Settings::Relative(relative::Settings::eficiencia());
    m.disponer(layout, vec![PANTALLA], false, 1.4);
    foto.sequence += 1;
    vuelta(&mut m, Some(&Arc::new(foto)), 1.4, cero);
    assert!(m.puestos[0].puede_reclamar(), "en Eficiencia: rechazado");
}
