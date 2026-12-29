//! Una prueba por ajuste, los datos raros, la pausa y lo que cuesta. Lo que se
//! exige a todos los widgets está en `widgets/pruebas`.
use std::sync::Arc;

use serde_json::json;
use vantare_domain::Quality::{Reliable, Stale, Unavailable};
use vantare_domain::format::Language;
use vantare_domain::{SessionKind, Snapshot, SourceState};

use super::*;
use crate::escena::Escena;
use crate::escena::capas::{Instante, Operacion};
use crate::widgets::multiclass_relative::ayuda::{
    avisos_enteros, color_de, con_estado, en, estrenar, fotos, guardar_otras, idioma, parrilla,
    pintar, propio, sin_cortes, texto, textos,
};
use crate::widgets::pruebas::exigir_tope;

type Ajuste = head_to_head::Settings;

/// En carrera, tercero, con sectores: el de delante a 1,284.
fn carrera() -> Snapshot {
    fotos(include_str!(
        "../../../../ui/fixtures/head-to-head-design-system.sequence.json"
    ))
    .remove(0)
}

fn widget_en(s: &Ajuste, l: Language) -> Box<dyn Widget> {
    estrenar(&DEFINICION, &Settings::HeadToHead(s.clone()), l)
}

fn widget(s: &Ajuste) -> Box<dyn Widget> {
    widget_en(s, Language::Es)
}

fn ver(s: &Ajuste, f: &Snapshot) -> Value {
    widget(s).modelo(f, en(0.0))
}

fn detras() -> Ajuste {
    Ajuste {
        target: "behind".into(),
        ..Ajuste::default()
    }
}

/// El coche que va en este puesto.
fn en_puesto(f: &mut Snapshot, puesto: u32) -> &mut vantare_domain::Car {
    f.state
        .cars
        .iter_mut()
        .find(|c| c.position.current() == Some(&puesto))
        .expect("puesto")
}

fn mi_puesto(f: &mut Snapshot) -> u32 {
    propio(f).position.current().copied().expect("puesto")
}

// ------------------------------------------------------------------- ajustes

/// `target`: el de delante sale a tu izquierda; el de detrás, a tu derecha.
#[test]
fn ajuste_rival() {
    let f = carrera();
    let de = |target: &str| {
        let s = Ajuste {
            target: target.into(),
            ..Ajuste::default()
        };
        ver(&s, &f)
    };
    let delante = de("ahead");
    assert_eq!(
        (
            &delante["titulo"],
            &delante["piloto_izquierda"],
            &delante["gap"]
        ),
        (
            &json!("VS DELANTE"),
            &json!("P2  A. Pier Guidi  #51"),
            &json!("-1.284")
        )
    );
    assert_eq!(delante["propio_derecha"], true);
    let detras = de("behind");
    assert_eq!(detras["titulo"], "VS DETRÁS");
    assert_eq!(detras["piloto_izquierda"], "P3  Tú  #50");
    assert_eq!(detras["propio_izquierda"], true);
    assert!(
        detras["piloto_derecha"]
            .as_str()
            .is_some_and(|p| p.starts_with("P4  "))
    );
    assert_eq!(de("no-existe"), delante);
}

/// `showSectors`: los tres sectores, con su color, o ninguno.
#[test]
fn ajuste_sectores() {
    let medidor = texto();
    let f = carrera();
    for (show_sectors, rotulos) in [(true, 3), (false, 0)] {
        let s = Ajuste {
            show_sectors,
            ..Ajuste::default()
        };
        let mut w = widget(&s);
        let m = w.modelo(&f, en(0.0));
        let lote = pintar(&*w, &m, &medidor);
        let vistos = textos(&lote);
        let hay = ["S1", "S2", "S3"]
            .iter()
            .filter(|r| vistos.iter().any(|v| v == *r));
        assert_eq!(hay.count(), rotulos);
        assert_eq!(vistos.iter().any(|v| v == "+0.08"), show_sectors);
        if show_sectors {
            assert_eq!(color_de(&lote, "+0.08"), "255,122,130", "pierdes");
            assert_eq!(color_de(&lote, "-0.21"), "74,222,128", "ganas");
        }
    }
}

// --------------------------------------------------------------------- datos

/// Sin rival, sin puesto o con un puesto repetido, lo dice y no enseña ninguna
/// diferencia: ni la de antes, ni la de otro coche.
#[test]
fn sin_rival_lo_dice_y_no_ensena_la_de_otro() {
    let medidor = texto();
    let buena = carrera();
    let mut casos = Vec::new();
    // El rival se va y nadie ocupa su sitio: tú, el primero.
    let mut solo = buena.clone();
    let mio = mi_puesto(&mut solo);
    solo.state
        .cars
        .retain(|c| c.position.current().is_some_and(|p| *p >= mio));
    casos.push((solo, "SIN RIVAL"));
    // El rival sigue, pero se ha perdido su puesto.
    for perdido in [Unavailable, Stale(mio - 1), Reliable(0), Reliable(mio)] {
        let mut f = buena.clone();
        en_puesto(&mut f, mio - 1).position = perdido;
        casos.push((f, "SIN RIVAL"));
    }
    for estado in [SourceState::Lost, SourceState::Waiting, SourceState::Stale] {
        casos.push((con_estado(&buena, estado), "ESPERANDO AL JUEGO"));
    }
    casos.push((Snapshot::default(), "ESPERANDO AL JUEGO"));
    for (f, dice) in casos {
        let mut w = widget(&Ajuste::default());
        w.modelo(&buena, en(0.0));
        let m = w.modelo(&f, en(0.1));
        assert_eq!(textos(&pintar(&*w, &m, &medidor)), [dice]);
        assert_eq!((&m["gap"], &m["ritmo"]), (&json!(""), &json!("")));
    }
}

/// Si el rival desaparece y otro ocupa su puesto, cambian a la vez el nombre y
/// todos los datos.
#[test]
fn al_cambiar_de_rival_cambia_todo() {
    let buena = carrera();
    let mut otra = buena.clone();
    let mio = mi_puesto(&mut otra);
    let se_va = en_puesto(&mut otra, mio - 1).id;
    otra.state.cars.retain(|c| c.id != se_va);
    let nuevo = en_puesto(&mut otra, mio - 2);
    nuevo.driver.name = "Ana Uno".into();
    nuevo.relative_s = Unavailable;
    nuevo.last_lap_s = Unavailable;
    nuevo.last_sectors_s.clear();
    let mut w = widget(&Ajuste::default());
    w.modelo(&buena, en(0.0));
    let m = w.modelo(&otra, en(0.1));
    assert!(
        m["piloto_izquierda"]
            .as_str()
            .is_some_and(|p| p.contains("Ana Uno"))
    );
    for (campo, falta) in [
        ("gap", "—"),
        ("gap_tono", "neutro"),
        ("vuelta_izquierda", "—"),
        ("ritmo", ""),
        ("alcance", ""),
        ("sector_1", "—"),
        ("sector_2", "—"),
        ("sector_3", "—"),
        ("tono_1", "neutro"),
    ] {
        assert_eq!(m[campo], falta, "{campo}");
    }
}

/// Cada sector que falta, o que ya no es fiable, es «—».
#[test]
fn un_sector_que_falta_es_una_raya() {
    for perdido in [Unavailable, Stale(70.0), Reliable(f64::NAN), Reliable(0.0)] {
        for (mio, i) in [
            (true, 0),
            (true, 1),
            (true, 2),
            (false, 0),
            (false, 1),
            (false, 2),
        ] {
            let mut f = carrera();
            let puesto = mi_puesto(&mut f);
            let coche = if mio {
                propio(&mut f)
            } else {
                en_puesto(&mut f, puesto - 1)
            };
            coche.last_sectors_s[i] = perdido;
            let m = ver(&Ajuste::default(), &f);
            let rayas: Vec<bool> = (1..=3).map(|n| m[format!("sector_{n}")] == "—").collect();
            assert_eq!(rayas, [i == 0, i == 1, i == 2]);
        }
    }
}

/// En clasificación se comparan mejores vueltas y sectores, con el más rápido
/// de tu clase.
#[test]
fn en_clasificacion_compara_mejores_vueltas() {
    let medidor = texto();
    let mut f = carrera();
    f.state.session.kind = Reliable(SessionKind::Qualifying);
    let yo = propio(&mut f);
    yo.best_lap_s = Reliable(100.5);
    yo.best_sectors_s = vec![Reliable(30.2), Reliable(40.0), Reliable(30.3)];
    let (yo, clase) = (yo.id, yo.class.clone());
    for (i, c) in (0_u8..).zip(f.state.cars.iter_mut().filter(|c| c.id != yo)) {
        c.class.clone_from(&clase);
        c.best_lap_s = Reliable(100.0 + f64::from(i));
        c.best_sectors_s = vec![Reliable(30.0), Reliable(40.1), Reliable(29.9)];
    }
    for (lengua, titulo, rotulo, ritmo) in [
        (Language::Es, "VS POLE", "MEJOR", "pierdes en S1 y S3"),
        (Language::En, "VS POLE", "BEST", "losing in S1 and S3"),
    ] {
        let mut w = widget_en(&Ajuste::default(), lengua);
        let m = w.modelo(&f, en(0.0));
        assert_eq!(
            [
                &m["titulo"],
                &m["vuelta_rotulo"],
                &m["gap"],
                &m["ritmo"],
                &m["sector_3"]
            ],
            [titulo, rotulo, "+0.500", ritmo, "+0.400"]
        );
        sin_cortes(&pintar(&*w, &m, &medidor), &medidor);
    }
}

/// Todo cabe en los dos idiomas y por los dos lados; un nombre enorme se corta
/// dentro de su recuadro.
#[test]
fn todo_cabe_en_los_dos_idiomas() {
    let medidor = texto();
    for lengua in [Language::Es, Language::En] {
        for s in [Ajuste::default(), detras()] {
            let mut f = carrera();
            // Un ritmo enorme: los textos más largos.
            let mio = mi_puesto(&mut f);
            for (puesto, vuelta) in [(mio - 1, 100.0), (mio, 299.99), (mio + 1, 180.0)] {
                en_puesto(&mut f, puesto).last_lap_s = Reliable(vuelta);
            }
            let mut w = widget_en(&s, lengua);
            let m = w.modelo(&f, en(0.0));
            sin_cortes(&pintar(&*w, &m, &medidor), &medidor);
        }
    }
    avisos_enteros(&*widget(&Ajuste::default()), &medidor);
}

// --------------------------------------------------------------------- pausa

/// En pausa, lo último visto en marcha; si ya no había rival, tampoco en pausa.
#[test]
fn la_pausa_no_resucita_al_rival() {
    let buena = carrera();
    let mut w = widget(&Ajuste::default());
    let antes = w.modelo(&buena, en(0.0));
    let mut pausa = con_estado(&buena, SourceState::Paused);
    pausa.state.cars.clear();
    let m = w.modelo(&pausa, en(0.1));
    assert_eq!(
        (&m["gap"], &m["piloto_izquierda"]),
        (&antes["gap"], &antes["piloto_izquierda"])
    );
    assert_eq!(m["pausa_texto"], "EN PAUSA");
    w.ajustar(&Settings::HeadToHead(detras()), idioma(Language::En));
    let m = w.modelo(&pausa, en(0.2));
    assert_eq!(
        (&m["titulo"], &m["pausa_texto"]),
        (&json!("VS BEHIND"), &json!("PAUSED"))
    );
    let mut solo = buena.clone();
    let yo = propio(&mut solo).id;
    solo.state.cars.retain(|c| c.id == yo);
    w.modelo(&solo, en(0.3));
    let m = w.modelo(&con_estado(&buena, SourceState::Paused), en(0.4));
    assert_eq!(
        (&m["con_duelo"], &m["mensaje"]),
        (&json!(false), &json!("NO RIVAL"))
    );
}

// --------------------------------------------------------------- lo que cuesta

/// 30 veces por segundo con 100 coches y la diferencia cambiando.
#[test]
fn cien_coches_a_tiempo() {
    let medidor = texto();
    let mut w = widget(&Ajuste::default());
    let mut escena = Escena::nueva(w.receta(1.0).expect("receta").receta);
    let base = parrilla(&carrera());
    let mut t = 0.0;
    exigir_tope("cara a cara", (0.5, 2.0), || {
        let mut ms = Vec::new();
        for i in 0..600_u32 {
            t += 1.0 / 30.0;
            let mut f = base.clone();
            for c in &mut f.state.cars {
                if let Reliable(v) = &mut c.relative_s {
                    *v += f64::from(i % 40) * 0.1;
                }
            }
            let f = Arc::new(f);
            let reloj = std::time::Instant::now();
            let m = w.modelo(&f, en(t));
            escena
                .actualizar(&m, Instante(t), &medidor)
                .expect("escena");
            ms.push(reloj.elapsed().as_secs_f64() * 1000.0);
        }
        ms.split_off(30)
    });
    let f = Arc::new(base);
    let m = w.modelo(&f, en(t + 1.0));
    escena
        .actualizar(&m, Instante(t + 1.0), &medidor)
        .expect("escena");
    let m = w.modelo(&f, en(t + 2.0));
    let lote = escena
        .actualizar(&m, Instante(t + 2.0), &medidor)
        .expect("escena");
    let pinta = |o: &Operacion| matches!(o, Operacion::Pintar { .. });
    assert!(!lote.operaciones.iter().any(pinta), "sin cambios");
}

#[test]
fn otras_que_no_estan_en_la_referencia_en_png() {
    let mut salen: Vec<(String, Box<dyn Widget>, Value, f32)> = Vec::new();
    let f = &carrera();
    let mut poner = |nombre: &str, s: &Ajuste, l, f: &Snapshot, zoom: f32| {
        let mut w = widget_en(s, l);
        let m = w.modelo(f, Momento { zoom, ..en(0.0) });
        salen.push((nombre.into(), w, m, zoom));
    };
    let fabrica = Ajuste::default();
    poner("delante-150", &fabrica, Language::Es, f, 1.5);
    poner("detras-ingles", &detras(), Language::En, f, 1.0);
    poner(
        "pausa",
        &fabrica,
        Language::Es,
        &con_estado(f, SourceState::Paused),
        1.0,
    );
    poner(
        "perdida",
        &fabrica,
        Language::Es,
        &con_estado(f, SourceState::Lost),
        1.0,
    );
    let w = widget(&fabrica);
    let m = w.sin_datos("Inicia sesión en Vantare para ver tus overlays");
    salen.push(("sin-acceso".into(), w, m, 1.0));
    guardar_otras("head-to-head", &salen);
}
