//! Lo que la cuarta revisión (#3048) averió a propósito sin que cayera ninguna
//! prueba, y la tecla de Daños.
use super::revision4_anfitrion::{mesa, vuelta};
use super::*;
use crate::anfitrion::programa::{Buzon, Programa};
use std::sync::atomic::Ordering;

/// El Relative de verdad en el bucle de verdad. Un coche entra en boxes y no llegan
/// más fotos: qué filas destellan al cerrar, `espera_ms` después.
fn destellos_tras(espera_ms: u64) -> usize {
    let Prueba { mesa, .. } = Prueba::con(&[Kind::Relative], false, false, None);
    let bucle = Bucle::nuevo().expect("bucle");
    let mut programa = Programa::nuevo(mesa, Arc::<Buzon>::default());
    programa.monitores = || vec![PANTALLA];
    let (buzon, aviso) = (programa.buzon.clone(), bucle.avisador());
    let guion = std::thread::spawn(move || {
        for (boxes, espera) in [(false, 800), (true, espera_ms)] {
            let mut f = (*foto()).clone();
            f.sequence += u64::from(boxes);
            for c in &mut f.state.cars {
                c.in_pits = Quality::Reliable(boxes);
            }
            let f = vantare_ipc::Photo::full(Arc::new(f));
            *buzon.foto.lock().expect("buzón") = Some(f);
            aviso.avisar().expect("aviso");
            std::thread::sleep(Duration::from_millis(espera));
        }
        buzon.cerrar.store(true, Ordering::Relaxed);
        aviso.avisar().expect("cierre");
    });
    programa.correr(&bucle, None).expect("corre");
    guion.join().expect("guion");
    let tabla = programa.mesa.puestos[0].tabla().expect("tabla");
    let filas = tabla["filas"].as_array().expect("filas");
    filas.iter().filter(|f| f["resalte"] == "boxes").count()
}

#[test]
fn el_bucle_apaga_lo_que_caduca_sin_foto_nueva() {
    assert!(destellos_tras(200) > 0, "control: destella");
    assert_eq!(destellos_tras(1300), 0, "sigue encendido");
}

/// Cambiar a la vez el diseño de varios pasa del plazo: se late entre uno y otro.
#[test]
fn una_vuelta_larga_late_entre_widgets() {
    let (mut p, acuerdo) = Prueba::cedida(&[Kind::Pedals; 4], false);
    let antes = acuerdo.borrow().pasos.len();
    p.pasa(0.1, Some(&otra_foto(1))).expect("corta");
    assert_eq!(
        acuerdo.borrow().pasos.len(),
        antes + 1,
        "control: un latido"
    );
    RECETA_LENTA.set(150);
    VERSION.set(VERSION.get() + 1);
    p.pasa(0.1, Some(&otra_foto(2))).expect("larga");
    RECETA_LENTA.set(0);
    let pasos = acuerdo.borrow().pasos.len() - antes - 1;
    assert!(pasos >= 3, "{pasos} latidos en 0,6 s");
}

/// La gráfica rechaza el primer lote sin tocar nada: la siguiente foto lo pinta
/// todo, no solo lo que cambia.
#[test]
fn un_lote_rechazado_no_se_da_por_pintado() {
    let mut p = Prueba::con(&[Kind::Relative], false, false, None);
    RECHAZA.set(true);
    p.pasa(1.0, Some(&foto())).expect("sigue");
    assert!(!p.al_dia(Kind::Relative) && p.lotes(Kind::Relative) == 0);
    p.pasa(0.1, Some(&otra_foto(1))).expect("sigue");
    assert!(p.al_dia(Kind::Relative));
    let v = p.ventana(Kind::Relative).expect("ventana");
    assert!(v.borrow().capas.len() > 10, "a medias");
}

/// Dos del mismo tipo y uno ya retirado por fallar: al volver a ponerlo en la
/// disposición no puede salir su ventana con lo de antes.
#[test]
fn no_se_ensena_una_ventana_que_no_esta_al_dia() {
    let (mut p, _) = Prueba::cedida(&[Kind::Delta], false);
    let mut n = 0;
    let mut pasa = |p: &mut Prueba, segundos: f64| {
        n += 1;
        p.pasa(segundos, Some(&otra_foto(n))).expect("sigue");
        for puesto in &p.mesa.puestos {
            let ve = puesto
                .lienzo
                .as_ref()
                .is_some_and(|l| l.superficie.ventana.borrow().visible);
            assert!(!ve || puesto.puede_reclamar(), "{}", puesto.instancia.id);
        }
    };
    for _ in 0..3 {
        AVERIA.set(Averia::ModeloMalo);
        pasa(&mut p, 1.0);
        AVERIA.set(Averia::Ninguna);
        for _ in 0..13 {
            pasa(&mut p, 1.0);
        }
    }
    AVERIA.set(Averia::ModeloMalo);
    pasa(&mut p, 1.0);
    AVERIA.set(Averia::Ninguna);
    assert!(p.mesa.puestos[0].retirado());
    let mut layout = p.mesa.layout.clone();
    let mut sana = instancia(Kind::Delta);
    sana.id = "sana".into();
    layout.instances.push(sana);
    layout.instances[0].visible = false;
    p.cambiar(layout.clone(), false);
    for _ in 0..4 {
        pasa(&mut p, 0.1);
    }
    layout.instances[0].visible = true;
    p.cambiar(layout, false);
    for _ in 0..8 {
        pasa(&mut p, 0.1);
    }
}

/// Lo que pasó mientras no se veía no destella al volver.
#[test]
fn al_volver_no_destella_lo_que_no_se_vio() {
    let con = |boxes: bool, n: u64| {
        let mut f = (*foto()).clone();
        f.sequence += n;
        for c in &mut f.state.cars {
            c.in_pits = Quality::Reliable(boxes);
        }
        Arc::new(f)
    };
    for oculto in [false, true] {
        let mut p = Prueba::con(&[Kind::Relative], false, false, None);
        p.pasa(1.0, Some(&con(false, 1))).expect("se ve");
        p.mesa.oculto = oculto;
        p.pasa(1.0, None).expect("sigue");
        p.pasa(3.0, Some(&con(true, 2))).expect("entran");
        p.mesa.oculto = false;
        p.pasa(0.1, Some(&con(true, 3))).expect("vuelve");
        let filas = p.mesa.puestos[0].tabla().expect("tabla")["filas"].clone();
        let destella = filas.as_array().expect("filas").iter();
        let destella = destella.filter(|f| f["resalte"] == "boxes").count() > 0;
        assert_eq!(destella, !oculto);
    }
}

/// Un widget puesto mientras no hay permisos no hereda la foto de antes.
#[test]
fn un_widget_nuevo_sin_permisos_no_hereda_la_foto() {
    let mut p = Prueba::con(&[Kind::Relative], true, true, None);
    p.mesa.permisos(|_| true, 0.0);
    p.pasa(1.0, Some(&foto())).expect("se ve");
    p.mesa.permisos(|_| false, p.ahora);
    p.cambiar(disposicion(&[Kind::Relative, Kind::Pedals]), false);
    p.mesa.permisos(|_| true, p.ahora);
    p.pasa(0.1, None).expect("vuelve");
    assert!(p.mesa.puestos.iter().all(|p| p.tabla().is_none()));
}

// ----------------------------------------------------------- la tecla de Daños

/// El programa actual lo suelta o no; siempre dice que no está oculto.
struct Suelta(Rc<Cell<bool>>);

impl Cesion for Suelta {
    fn paso(&mut self, puede: Tipos, _: &mut dyn FnMut(Tipos)) -> OrdenMotor {
        OrdenMotor {
            tipos: puede,
            edicion: 0,
            mostrar: if self.0.get() { puede } else { 0 },
            oculto: Some(false),
        }
    }
}

#[test]
fn la_tecla_de_danos_solo_se_mira_si_lo_pinta_este_programa() {
    let suelto = Rc::new(Cell::new(true));
    let mut m = mesa(
        &[Kind::CarDamageVisual, Kind::Relative],
        Some(Box::new(Suelta(suelto.clone()))),
    );
    let mut layout = disposicion(&[Kind::Relative, Kind::CarDamageVisual]);
    let cero = Instant::now();
    let miradas = RefCell::new(Vec::new());
    let mut t = 0.0;
    let mut pulsa = |m: &mut Mesa<Registro>, abajo: bool| {
        t += 0.032;
        vuelta(m, Some(&foto()), t, cero);
        let hay = m.teclas(
            &|tecla| {
                miradas.borrow_mut().push(tecla.to_owned());
                abajo
            },
            t,
        );
        m.pintar(t);
        assert_eq!(hay, !miradas.borrow().is_empty());
        let lotes = m.puestos[1]
            .lienzo
            .as_ref()
            .map(|l| l.superficie.ventana.borrow().lotes);
        (std::mem::take(&mut *miradas.borrow_mut()), lotes)
    };
    // Sin tecla elegida no se mira ninguna.
    m.disponer(layout.clone(), vec![PANTALLA], false, 0.0);
    for _ in 0..3 {
        assert_eq!(pulsa(&mut m, true).0, [""; 0]);
    }
    if let Settings::CarDamageVisual(s) = &mut layout.instances[1].settings {
        s.toggle_key = "F7".into();
    }
    m.disponer(layout.clone(), vec![PANTALLA], false, 0.2);
    let (vistas, antes) = pulsa(&mut m, false);
    assert_eq!(vistas, ["f7"], "solo la elegida");
    // Una vez por pulsación, aunque siga abajo.
    for _ in 0..3 {
        pulsa(&mut m, true);
    }
    let (_, una) = pulsa(&mut m, true);
    assert_ne!(antes, una, "no cambia la vista");
    assert_eq!(pulsa(&mut m, true).1, una);
    // Lo pinta el otro, o no se ve: ni se mira.
    suelto.set(false);
    assert_eq!(pulsa(&mut m, true).0, [""; 0]);
    // Sin nadie con quien repartirse, tampoco mientras está oculto.
    let mut m = mesa(&[Kind::CarDamageVisual], None);
    m.disponer(
        Layout {
            instances: vec![layout.instances[1].clone()],
            ..Layout::default()
        },
        vec![PANTALLA],
        false,
        0.0,
    );
    for (oculto, mira) in [(false, true), (true, false)] {
        m.oculto = oculto;
        vuelta(
            &mut m,
            Some(&foto()),
            1.0 + f64::from(u8::from(oculto)),
            cero,
        );
        assert_eq!(m.teclas(&|_| false, 3.0), mira);
    }
}
