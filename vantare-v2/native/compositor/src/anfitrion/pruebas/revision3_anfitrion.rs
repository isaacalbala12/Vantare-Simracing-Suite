//! Tercera revisión (#3048): el anfitrión con un widget lento, uno que falla a
//! ratos, y lo que trabaja cuando no se ve nada.
use vantare_ipc::relevo::{Motor, OrdenPrincipal, PRISA, Principal, Reclamacion, VistoDesdeMotor};

use super::*;

/// Los dos programas con la lógica de verdad y un reloj de mentira. El actual
/// mira cada 200 ms (con fotos) o en `PRISA` con una cesión a medias.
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
        let espera = if self.orden.a_medias() { PRISA } else { 200 };
        self.proximo = self.ms + espera;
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
}

/// Un minuto con una foto cada 100 ms en la que el Delta falla una vez cada
/// `cada` fotos. Cuántas veces cambia de programa y los ms sin que lo pinte nadie.
fn un_minuto(cada: u32) -> (u32, u64) {
    let mundo = Rc::new(RefCell::new(Mundo::nuevo()));
    let mut p = Prueba::con(
        &[Kind::Delta],
        true,
        false,
        Some(Box::new(Vivo(mundo.clone()))),
    );
    let (mut cambios, mut nadie, mut cedido) = (0, 0, false);
    for n in 0..600_u32 {
        mundo.borrow_mut().ms = u64::from(n) * 100;
        mundo.borrow_mut().turno_del_actual();
        AVERIA.set(if cada != 0 && n % cada == cada - 1 {
            Averia::ModeloMalo
        } else {
            Averia::Ninguna
        });
        p.pasa(0.1, Some(&otra_foto(n))).expect("sigue");
        let ahora = mundo.borrow().orden.cedidos & DEL != 0;
        cambios += u32::from(ahora != cedido);
        cedido = ahora;
        let visible = p.ventana(Kind::Delta).is_some_and(|v| v.borrow().visible);
        nadie += u64::from(cedido && !visible) * 100;
        assert!(cedido || !visible, "los dos a la vez");
    }
    AVERIA.set(Averia::Ninguna);
    (cambios, nadie)
}

/// Un dato que falta de vez en cuando hace que el widget vaya y venga entre los
/// dos programas toda la carrera: nadie se cansa de pedirlo.
#[test]
fn revision3_un_widget_que_falla_a_ratos_no_parpadea_toda_la_carrera() {
    let (sano, _) = un_minuto(0);
    assert_eq!(sano, 1, "sano: se cede una vez y ya");
    let (cambios, nadie) = un_minuto(30);
    println!("falla 1 foto de cada 30: {cambios} cambios de manos, {nadie} ms sin nadie");
    assert!(
        cambios <= 8,
        "en un minuto cambia de programa {cambios} veces y pasa {nadie} ms sin pintarlo nadie"
    );
}

thread_local! {
    static TARDA: Cell<u64> = const { Cell::new(0) };
    static MODELOS: Cell<usize> = const { Cell::new(0) };
    static NACIDOS: Cell<u32> = const { Cell::new(0) };
}

/// Un Relative que tarda `TARDA` ms en el Delta y cuenta sus modelos.
struct Lento(Kind, Box<dyn Widget>);

impl Widget for Lento {
    fn ajustar(&mut self, _: &Settings, prefs: Preferences) {
        self.1
            .ajustar(&Settings::default_for(Kind::Relative), prefs);
    }
    fn tamano(&self) -> (f32, f32) {
        self.1.tamano()
    }
    fn receta(&self, zoom: f32) -> Result<Carga, String> {
        self.1.receta(zoom)
    }
    fn modelo(&mut self, foto: &dyn crate::comun::pausa::Foto, momento: Momento) -> Value {
        MODELOS.set(MODELOS.get() + 1);
        if self.0 == Kind::Delta {
            confianza::trabajar(TARDA.get());
        }
        self.1.modelo(foto, momento)
    }
    fn sin_datos(&self, texto: &str) -> Value {
        self.1.sin_datos(texto)
    }
}

#[allow(clippy::unnecessary_wraps)] // La firma es la del catálogo.
fn catalogo_lento(tipo: Kind) -> Option<&'static Definicion> {
    fn nuevo(tipo: Kind) -> Box<dyn Widget> {
        NACIDOS.set(NACIDOS.get() + 1);
        Box::new(Lento(tipo, (widgets::relative::DEFINICION.nuevo)()))
    }
    static DELTA: Definicion = Definicion {
        tipo: Kind::Delta,
        nuevo: || nuevo(Kind::Delta),
        escenas: &[],
    };
    static PEDALES: Definicion = Definicion {
        tipo: Kind::Pedals,
        nuevo: || nuevo(Kind::Pedals),
        escenas: &[],
    };
    match tipo {
        Kind::Delta => Some(&DELTA),
        _ => Some(&PEDALES),
    }
}

fn con_lentos(tarda: u64) -> Prueba {
    TARDA.set(0);
    let mut p = Prueba::con(&[], false, false, None);
    p.mesa.catalogo = catalogo_lento;
    p.cambiar(disposicion(&[Kind::Delta, Kind::Pedals]), false);
    for n in 0..5 {
        p.pasa(1.0, Some(&otra_foto(n))).expect("arranca");
    }
    TARDA.set(tarda);
    p
}

/// Todo va en un hilo y en orden: lo que tarda uno lo pagan los demás. Las dos
/// primeras fotos lentas no se pueden evitar: con la segunda se le apaga.
#[test]
fn revision3_un_widget_lento_no_frena_a_los_demas() {
    let mut p = con_lentos(0);
    let vuelta = |p: &mut Prueba, fotos: std::ops::Range<u32>| {
        let mut peor = Duration::ZERO;
        for n in fotos {
            let reloj = Instant::now();
            p.pasa(1.0, Some(&otra_foto(n))).expect("sigue");
            peor = peor.max(reloj.elapsed());
        }
        peor
    };
    let sano = vuelta(&mut p, 10..15);
    TARDA.set(400);
    vuelta(&mut p, 15..17);
    let lento = vuelta(&mut p, 17..22);
    TARDA.set(0);
    assert!(p.al_dia(Kind::Pedals));
    assert!(
        lento < sano + Duration::from_millis(200),
        "los pedales esperan a que el Delta acabe: {sano:?} sin él, {lento:?} con él"
    );
}

/// Con los overlays ocultos (bandeja, garaje) no hay nada que pintar.
#[test]
fn revision3_oculto_no_sigue_pintando() {
    let mut p = Prueba::nueva(&[Kind::Pedals]);
    p.mesa.oculto = true;
    // De sobra para que se desvanezca.
    for n in 1..5 {
        p.pasa(1.0, Some(&otra_foto(n))).expect("sigue");
    }
    let antes = p.lotes(Kind::Pedals);
    for n in 10..20 {
        p.pasa(0.1, Some(&otra_foto(n))).expect("sigue");
    }
    let de_mas = p.lotes(Kind::Pedals) - antes;
    assert_eq!(de_mas, 0, "{de_mas} pintadas en 10 fotos con todo oculto");
}

/// Un widget apagado en Studio no tiene ventana: calcularlo no sirve a nadie.
#[test]
fn revision3_un_widget_quitado_de_la_vista_no_se_calcula() {
    let mut p = con_lentos(0);
    let mut layout = p.mesa.layout.clone();
    for i in &mut layout.instances {
        i.visible = false;
    }
    p.cambiar(layout, false);
    for n in 1..4 {
        p.pasa(1.0, Some(&otra_foto(n))).expect("sigue");
    }
    let antes = MODELOS.get();
    for n in 10..20 {
        p.pasa(0.1, Some(&otra_foto(n))).expect("sigue");
    }
    let de_mas = MODELOS.get() - antes;
    assert_eq!(de_mas, 0, "{de_mas} cálculos en 10 fotos sin nada visible");
}

/// Abrir, mover, cambiar de escala y cerrar cientos de veces no deja nada vivo.
#[test]
fn revision3_cientos_de_altas_y_bajas_no_dejan_nada() {
    let mut p = Prueba::nueva(&[Kind::Pedals]);
    let mut azar = 0x9e37_79b9_u64;
    let mut tira = |n: u64| {
        azar ^= azar << 13;
        azar ^= azar >> 7;
        azar ^= azar << 17;
        azar % n
    };
    let foto = foto();
    for _ in 0..400 {
        let mut layout = Layout::default();
        for i in 0..tira(6) {
            let mut nueva = instancia(TIPOS[usize::try_from(tira(3)).expect("tipo")]);
            nueva.id = format!("w{i}");
            nueva.visible = tira(4) != 0;
            nueva.x = [100.0, 1900.0, 5000.0][usize::try_from(tira(3)).expect("x")];
            if tira(2) == 0 {
                nueva.geometry.size = Some(vantare_domain::geometry::Size {
                    width: 300.0 + 100.0 * f32::from(u8::try_from(tira(5)).expect("ancho")),
                    height: 200.0,
                });
            }
            layout.instances.push(nueva);
        }
        let pantallas = tira(3) == 0;
        p.cambiar(layout.clone(), pantallas);
        p.pasa(1.0, (tira(2) == 0).then_some(&foto)).expect("sigue");
        assert_eq!(p.mesa.puestos.len(), layout.instances.len());
        let abiertas = p.mesa.taller.abiertas.iter();
        let vivas = abiertas.filter(|v| !v.borrow().cerrada).count();
        let suyas = p.mesa.puestos.iter().filter(|p| p.lienzo.is_some()).count();
        assert_eq!(vivas, suyas, "ventanas sin dueño");
        for puesto in p.mesa.puestos.iter().filter(|p| p.instancia.visible) {
            assert!(puesto.sin_pantalla() || puesto.puede_reclamar());
        }
    }
}
