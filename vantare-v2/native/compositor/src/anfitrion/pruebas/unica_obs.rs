//! `--obs`: el taller de la ventana única, sobre la ventana de mentira.
use super::*;
use crate::anfitrion::unica::{Hueco, Unica, monitor_del_juego};

const FHD: Monitor = PANTALLA;
/// Un QHD al 125 % y, a su derecha, un FHD al 150 %.
const QHD: Monitor = Monitor {
    x: 0,
    y: 0,
    ancho: 2560,
    alto: 1440,
    escala: 1.25,
};
const DERECHA: Monitor = Monitor {
    x: 2560,
    y: 0,
    ancho: 1920,
    alto: 1080,
    escala: 1.5,
};

fn registro() -> Registro {
    Registro {
        texto: Rc::new(Texto::nuevo(Fuentes::Paquete).expect("DirectWrite")),
        abiertas: Vec::new(),
        caducadas: 0,
        sin_grafica: false,
        nacen_rotas: false,
    }
}

fn unica(monitores: &[Monitor]) -> Unica<Registro> {
    let mut unica = Unica::nueva(registro());
    unica
        .disponer(&Layout::default(), monitores)
        .expect("ventana");
    unica
}

fn sitio(x: i32, y: i32, ancho: i32, alto: i32) -> Sitio {
    Sitio {
        x,
        y,
        ancho,
        alto,
        zoom: 1.0,
    }
}

fn rect(x: f32, y: f32, ancho: f32, alto: f32) -> Rect {
    Rect { x, y, ancho, alto }
}

/// La única ventana de verdad.
fn ventana(unica: &Unica<Registro>) -> Rc<RefCell<Ventana>> {
    unica.con_taller(|t| {
        assert_eq!(t.abiertas.len(), 1, "una sola ventana");
        t.abiertas[0].clone()
    })
}

/// Las raíces de los widgets, en el orden en que se abrieron.
fn raices(v: &Ventana) -> Vec<(CapaId, Rect)> {
    v.capas
        .iter()
        .filter(|(_, (padre, _))| padre.is_none())
        .map(|(id, (_, r))| (*id, *r))
        .collect()
}

/// Lo que manda cualquier escena: una capa en su raíz y otra dentro, con los
/// mismos números en todos los widgets.
fn escena(hueco: &mut Hueco<Registro>) {
    let lote = Lote {
        operaciones: vec![
            Operacion::Crear {
                id: CapaId(0),
                padre: None,
                orden: 0,
            },
            Operacion::Crear {
                id: CapaId(1),
                padre: Some(CapaId(0)),
                orden: 0,
            },
            Operacion::Colocar {
                id: CapaId(1),
                rect: rect(1.0, 2.0, 3.0, 4.0),
            },
            Operacion::Ordenar {
                padre: None,
                hijos: vec![CapaId(0)],
            },
        ],
    };
    hueco.aplicar(&lote).expect("cabe junto a las demás");
}

#[test]
fn la_ventana_existe_sin_ningun_widget_y_en_el_monitor_del_juego() {
    let u = unica(&[FHD]);
    let v = ventana(&u);
    assert!(v.borrow().visible);
    assert_eq!(v.borrow().sitio, Some(sitio(0, 0, 1920, 1080)));
    assert!(v.borrow().capas.is_empty());
}

#[test]
fn dos_widgets_con_los_mismos_numeros_no_chocan_y_quitar_uno_no_toca_al_otro() {
    let mut u = unica(&[FHD]);
    let mut a = u.abrir(sitio(10, 20, 200, 100), true).expect("a");
    let mut b = u.abrir(sitio(300, 40, 200, 100), true).expect("b");
    escena(&mut a);
    escena(&mut b);
    let v = ventana(&u);
    assert_eq!(v.borrow().capas.len(), 6, "dos raíces y dos capas cada uno");
    assert_eq!(
        raices(&v.borrow())
            .iter()
            .map(|(_, r)| *r)
            .collect::<Vec<_>>(),
        [
            rect(10.0, 20.0, 200.0, 100.0),
            rect(300.0, 40.0, 200.0, 100.0)
        ]
    );
    // Una capa que ese widget no ha creado no se confunde con la de otro.
    let ajena = Lote {
        operaciones: vec![Operacion::Quitar { id: CapaId(7) }],
    };
    assert!(a.aplicar(&ajena).is_err());
    assert_eq!(v.borrow().capas.len(), 6);

    drop(a);
    assert_eq!(v.borrow().capas.len(), 3);
    assert!(!v.borrow().cerrada, "la ventana sigue");
    let quitar = Lote {
        operaciones: vec![Operacion::Quitar { id: CapaId(0) }],
    };
    b.aplicar(&quitar).expect("b sigue con lo suyo");
    assert_eq!(v.borrow().capas.len(), 1);
}

#[test]
fn ocultar_y_la_opacidad_son_de_la_raiz_y_nunca_de_la_ventana() {
    let mut u = unica(&[FHD]);
    let mut a = u.abrir(sitio(0, 0, 100, 100), false).expect("a");
    let _b = u.abrir(sitio(200, 0, 100, 100), true).expect("b");
    let v = ventana(&u);
    let ids: Vec<_> = raices(&v.borrow()).iter().map(|(id, _)| *id).collect();
    let fundida = |i: usize| v.borrow().fundidas[&ids[i]];
    assert_eq!((fundida(0), fundida(1)), (0.0, 1.0));
    a.opacidad(0.4);
    assert_eq!(fundida(0), 0.0, "sigue escondido");
    a.ensenar(true).expect("enseñar");
    assert_eq!(fundida(0), 0.4);
    a.ensenar(false).expect("esconder");
    assert_eq!((fundida(0), fundida(1)), (0.0, 1.0));
    assert!(v.borrow().visible, "la ventana nunca se esconde");
    assert_eq!(v.borrow().opacidad.get(), 0.0, "ni se toca su opacidad");
}

#[test]
fn cada_sitio_fisico_se_pone_en_los_dip_de_la_ventana_a_125_y_150() {
    for (monitor, fisico, esperado) in [
        (
            QHD,
            sitio(250, 125, 500, 250),
            rect(200.0, 100.0, 400.0, 200.0),
        ),
        (
            DERECHA,
            sitio(2710, 150, 300, 150),
            rect(100.0, 100.0, 200.0, 100.0),
        ),
    ] {
        let mut u = unica(&[monitor]);
        let hueco = u.abrir(fisico, true).expect("hueco");
        let v = ventana(&u);
        assert_eq!(raices(&v.borrow())[0].1, esperado);
        assert_eq!(hueco.sitio_real(), Some(fisico));
    }
}

#[test]
fn si_cambia_el_monitor_se_recoloca_la_ventana_y_lo_que_lleva_dentro() {
    let mut u = unica(&[FHD]);
    let mut hueco = u.abrir(sitio(150, 150, 300, 150), true).expect("hueco");
    escena(&mut hueco);
    // La misma pantalla, ahora al 150 %.
    let nuevo = Monitor { escala: 1.5, ..FHD };
    u.disponer(&Layout::default(), &[nuevo]).expect("monitor");
    let v = ventana(&u);
    assert_eq!(raices(&v.borrow())[0].1, rect(100.0, 100.0, 200.0, 100.0));
    assert_eq!(v.borrow().capas.len(), 3, "nada se reconstruye");
    // Otro tamaño de monitor mueve la ventana.
    u.disponer(&Layout::default(), &[QHD]).expect("monitor");
    assert_eq!(v.borrow().sitio, Some(sitio(0, 0, 2560, 1440)));
}

#[test]
fn el_monitor_del_juego_es_el_del_primer_overlay_visible_como_en_studio() {
    let monitores = [QHD, DERECHA];
    let en = |x: f32, visible: bool| Instance {
        x,
        y: 10.0,
        visible,
        ..instancia(Kind::Delta)
    };
    // 2100 × 1,25 ya no cabe en el primero; 2100 × 1,5 cae en el segundo.
    let layout = |instances| Layout {
        instances,
        ..Layout::default()
    };
    let elegido = |l: &Layout| monitor_del_juego(l, &monitores);
    assert_eq!(elegido(&layout(vec![en(2100.0, true)])), Some(DERECHA));
    assert_eq!(
        elegido(&layout(vec![en(2100.0, false), en(100.0, true)])),
        Some(QHD)
    );
    assert_eq!(elegido(&layout(Vec::new())), Some(QHD), "el principal");
    assert_eq!(monitor_del_juego(&Layout::default(), &[]), None);
}

#[test]
fn una_ventana_inservible_se_cambia_por_otra_y_no_quedan_dos() {
    let mut u = unica(&[FHD]);
    let mut a = u.abrir(sitio(0, 0, 100, 100), true).expect("a");
    let primera = ventana(&u);
    primera.borrow_mut().perder = true;
    let lote = Lote {
        operaciones: vec![Operacion::Comprobar],
    };
    assert!(a.aplicar(&lote).is_err());
    assert!(a.invalida());
    let b = u.abrir(sitio(0, 0, 100, 100), true).expect("b");
    assert!(primera.borrow().cerrada);
    assert!(a.invalida(), "lo de la ventana vieja ya no existe");
    assert!(!b.invalida());
    drop(a);
    u.con_taller(|t| assert_eq!(t.abiertas[1].borrow().capas.len(), 1));
}

#[test]
fn la_mesa_entera_pinta_todos_en_una_ventana_con_su_opacidad_y_no_la_esconde() {
    let mut mesa = Mesa::nueva(Unica::nueva(registro()), &TIPOS, false, false, None);
    mesa.disponer(disposicion(&TIPOS), vec![PANTALLA], false, 0.0);
    let instante = Instant::now();
    let mut ahora = 0.0;
    let mut pasa = |mesa: &mut Mesa<Unica<Registro>>, foto: &Arc<Snapshot>| {
        ahora += 1.0;
        mesa.llega(foto, ahora, instante + Duration::from_secs_f64(ahora));
        let layout = mesa.layout.clone();
        mesa.recuperar(ahora, || (layout.clone(), vec![PANTALLA]))
            .expect("recuperar");
        mesa.repasar();
        mesa.pintar(ahora);
    };
    pasa(&mut mesa, &foto());
    let v = ventana(&mesa.taller);
    assert_eq!(raices(&v.borrow()).len(), 3);
    for (id, _) in raices(&v.borrow()) {
        assert_eq!(v.borrow().fundidas[&id], 0.5, "la de la disposición");
        assert!(
            v.borrow()
                .capas
                .values()
                .any(|(padre, _)| *padre == Some(id)),
            "ha pintado dentro"
        );
    }
    // Ocultos como en el juego: la ventana sigue viva y sigue pintando.
    mesa.oculto = true;
    let antes = v.borrow().lotes;
    pasa(&mut mesa, &otra_foto(1));
    assert!(v.borrow().visible && !v.borrow().cerrada);
    assert!(v.borrow().lotes > antes, "nunca un fotograma congelado");
    // Quitar un widget de la disposición no toca a los otros dos.
    mesa.disponer(
        disposicion(&[Kind::Relative, Kind::Pedals]),
        vec![PANTALLA],
        false,
        ahora,
    );
    assert_eq!(raices(&v.borrow()).len(), 2);
    mesa.cerrar();
    assert!(!v.borrow().cerrada);
}

#[test]
fn obs_no_toca_el_relevo() {
    let leer = |args: &[&str]| opciones::leer(args.iter().map(ToString::to_string));
    let producto = leer(&["--producto", "--nucleo", "core.exe"]).expect("opciones");
    assert!(!producto.obs && releva(&producto));
    let obs = leer(&["--producto", "--nucleo", "core.exe", "--obs"]).expect("opciones");
    assert!(obs.obs && !releva(&obs));
    assert_eq!(
        obs.widgets.len(),
        widgets::todos().len(),
        "todos los que hay"
    );
    assert!(leer(&["--obs", "--obs"]).is_err());
}
