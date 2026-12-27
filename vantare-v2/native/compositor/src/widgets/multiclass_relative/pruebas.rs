//! Una prueba por ajuste, los datos raros, la pausa y lo que cuesta. Lo que se
//! exige a todos los widgets está en `widgets/pruebas`.
#![allow(clippy::cast_precision_loss)] // Pocas filas.
#![allow(clippy::many_single_char_names)] // Ajuste, widget, foto, modelo y tiempo.
use std::sync::Arc;

use serde_json::json;
use vantare_domain::Quality::{Reliable, Stale, Unavailable};
use vantare_domain::format::Language;
use vantare_domain::{Flag, FlagKind, FlagScope, Snapshot, SourceState};

use super::ayuda::{
    avisos_enteros, color_de, con_estado, en, estrenar, fotos, guardar_otras, idioma, parrilla,
    pintar, propio, sin_cortes, texto, textos,
};
use super::*;
use crate::escena::Escena;
use crate::escena::capas::{Instante, Operacion};
use crate::widgets::pruebas::exigir_tope;

type Ajuste = multiclass_relative::Settings;

/// Carrera por clases con tráfico, tendencias y dorsales; luego, FCY y perdida.
fn carrera() -> Vec<Snapshot> {
    fotos(include_str!(
        "../../../../ui/fixtures/multiclass-relative-design-system.sequence.json"
    ))
}

fn widget_en(s: &Ajuste, l: Language) -> Box<dyn Widget> {
    estrenar(&DEFINICION, &Settings::MulticlassRelative(s.clone()), l)
}

fn widget(s: &Ajuste) -> Box<dyn Widget> {
    widget_en(s, Language::Es)
}

fn ver(s: &Ajuste, f: &Snapshot) -> Value {
    widget(s).modelo(f, en(0.0))
}

/// Un campo de cada fila con coche.
fn columna(m: &Value, campo: &str) -> Vec<Value> {
    let filas = m["filas"].as_array().expect("filas");
    let con_coche = filas.iter().filter(|f| f["vacio"] == false);
    con_coche.map(|f| f[campo].clone()).collect()
}

fn huecos(m: &Value) -> usize {
    (0..9).filter(|i| m[format!("hueco_{i}")] == true).count()
}

// ------------------------------------------------------------------- ajustes

/// `rowCount`: ±3 o ±4; cualquier otro número guardado cae en uno de los dos.
#[test]
fn ajuste_filas() {
    for (row_count, filas, rango) in [
        (0, 7, "±3"),
        (3, 7, "±3"),
        (8, 7, "±3"),
        (9, 9, "±4"),
        (99, 9, "±4"),
    ] {
        let s = Ajuste {
            row_count,
            ..Ajuste::default()
        };
        let m = ver(&s, &carrera()[0]);
        assert_eq!(m["filas"].as_array().map(Vec::len), Some(filas));
        assert!(m["contexto"].as_str().is_some_and(|t| t.ends_with(rango)));
        assert_eq!(
            m["filas"][filas / 2]["resalte"],
            "jugador",
            "siempre en el centro"
        );
        let alto = 77.0 + 24.0 * filas as f32;
        assert_eq!(widget(&s).tamano(), (440.0, alto + PAUSA));
    }
}

/// `classMode`: todas, solo la tuya o solo las demás; tú sales siempre.
#[test]
fn ajuste_clases() {
    let f = &carrera()[0];
    let clases = |modo: &str| {
        let s = Ajuste {
            class_mode: modo.into(),
            ..Ajuste::default()
        };
        let m = ver(&s, f);
        assert_eq!(
            columna(&m, "resalte")
                .iter()
                .filter(|r| **r == "jugador")
                .count(),
            1
        );
        assert_eq!(huecos(&m) + columna(&m, "id").len(), 7);
        let filas = m["filas"].as_array().cloned().unwrap_or_default();
        filas
            .into_iter()
            .filter(|f| f["vacio"] == false && f["resalte"] == "ninguno")
            .map(|f| f["clase_texto"].clone())
            .collect::<Vec<_>>()
    };
    assert_eq!(clases("all"), ["GT3", "GT3", "GT3", "LMP2", "HY", "HY"]);
    assert!(clases("same").iter().all(|c| c == "GT3") && !clases("same").is_empty());
    assert!(clases("other").iter().all(|c| c != "GT3") && !clases("other").is_empty());
    assert_eq!(clases("no-existe"), clases("all"));
}

/// `showClassDivider`: una raya donde cambia la clase.
#[test]
fn ajuste_separador() {
    for (show_class_divider, donde) in [
        (false, [false; 7]),
        (true, [false, false, false, false, true, true, false]),
    ] {
        let s = Ajuste {
            show_class_divider,
            ..Ajuste::default()
        };
        assert_eq!(columna(&ver(&s, &carrera()[0]), "separador"), donde);
    }
}

// --------------------------------------------------------------------- datos

/// El tráfico tapa la tendencia, y cada uno lleva su color.
#[test]
fn el_aviso_dice_trafico_o_tendencia() {
    let m = ver(&Ajuste::default(), &carrera()[0]);
    assert_eq!(
        columna(&m, "aviso"),
        [
            "▼ 0.1",
            "▲ 0.2",
            "▲ 0.4",
            "",
            "▲ encima",
            "▲ cerca",
            "▲ cerca"
        ]
    );
    assert_eq!(
        columna(&m, "aviso_tipo"),
        [
            "mala", "buena", "buena", "ninguno", "encima", "cerca", "cerca"
        ]
    );
    assert_eq!(m["pie"], "▲ 3 coches más rápidos a menos de 6 s");
}

/// Con la carrera neutralizada no hay avisos y las diferencias se apagan.
#[test]
fn neutralizada_no_hay_trafico() {
    let medidor = texto();
    let mut f = carrera()[0].clone();
    f.state.flags = Reliable(vec![Flag {
        kind: FlagKind::Yellow,
        scope: FlagScope::Session,
    }]);
    let mut w = widget(&Ajuste::default());
    let m = w.modelo(&f, en(0.0));
    assert!(columna(&m, "aviso").iter().all(|a| a == ""));
    assert_eq!(m["pie"], "Gaps congelados · no adelantar");
    assert_eq!(color_de(&pintar(&*w, &m, &medidor), "0.0"), "110,102,104");
}

/// Con datos viejos conserva las filas y lo dice.
#[test]
fn con_datos_viejos_conserva_las_filas_y_lo_dice() {
    let buena = carrera()[0].clone();
    let mut vieja = con_estado(&buena, SourceState::Stale);
    for c in &mut vieja.state.cars {
        if let Reliable(v) = c.relative_s {
            c.relative_s = Stale(v);
        }
    }
    let mut w = widget(&Ajuste::default());
    let antes = w.modelo(&buena, en(0.0));
    let m = w.modelo(&vieja, en(0.1));
    assert_eq!(m["pie"], "DATOS ANTIGUOS");
    assert_eq!(m["pausa"], false);
    for campo in ["piloto", "gap", "clase_texto"] {
        assert_eq!(columna(&m, campo), columna(&antes, campo));
    }
}

/// Sin fuente o sin coche propio no queda ninguna fila de antes.
#[test]
fn sin_fuente_no_queda_nadie() {
    let buena = carrera()[0].clone();
    let mut sin_mi = buena.clone();
    sin_mi.state.player = None;
    for (f, dice) in [
        (con_estado(&buena, SourceState::Lost), "DESCONECTADO"),
        (con_estado(&buena, SourceState::Waiting), "SIN DATOS"),
        (sin_mi, "SIN DATOS"),
    ] {
        let mut w = widget(&Ajuste::default());
        w.modelo(&buena, en(0.0));
        let m = w.modelo(&f, en(0.1));
        assert_eq!((&m["pie"], huecos(&m)), (&json!(dice), 7));
    }
}

/// Lo que falta es «—»: puesto, dorsal, nombre y clase.
#[test]
fn lo_que_falta_es_una_raya() {
    let mut f = carrera()[0].clone();
    for c in &mut f.state.cars {
        c.class_position = Unavailable;
        c.number.clear();
        c.driver.name.clear();
    }
    let yo = propio(&mut f);
    yo.class = None;
    let m = ver(&Ajuste::default(), &f);
    for campo in ["posicion", "dorsal"] {
        assert!(columna(&m, campo).iter().all(|v| v == "—"), "{campo}");
    }
    assert_eq!(
        columna(&m, "piloto").iter().filter(|v| **v == "—").count(),
        6
    );
    assert_eq!(m["filas"][3]["clase_texto"], "—");
    assert_eq!(m["contexto"], "TÚ EN — · ±3");
}

/// Un número imposible no cuenta como coche cercano.
#[test]
fn una_diferencia_imposible_no_pone_a_nadie_al_lado() {
    for raro in [f64::NAN, f64::INFINITY, 0.0] {
        let mut f = carrera()[0].clone();
        for c in &mut f.state.cars {
            c.relative_s = Reliable(raro);
        }
        let m = ver(&Ajuste::default(), &f);
        assert_eq!(columna(&m, "gap"), ["0.0"], "{raro}: solo tú");
        assert_eq!(huecos(&m), 6);
    }
}

/// En los dos idiomas cabe todo; un nombre enorme se corta y no pisa el aviso.
#[test]
fn todo_cabe_en_los_dos_idiomas() {
    let medidor = texto();
    for (lengua, titulo, cerca) in [
        (Language::Es, "RELATIVE MULTICLASE", "▲ encima"),
        (Language::En, "MULTICLASS RELATIVE", "▲ near"),
    ] {
        for f in carrera() {
            let mut w = widget_en(&Ajuste::default(), lengua);
            let m = w.modelo(&f, en(0.0));
            let lote = pintar(&*w, &m, &medidor);
            sin_cortes(&lote, &medidor);
            assert!(textos(&lote).iter().any(|t| t == titulo));
        }
        let mut f = carrera()[0].clone();
        for c in &mut f.state.cars {
            c.driver.name = "Maximiliano Wolfeschlegelsteinhausenbergerdorff".into();
        }
        let mut w = widget_en(&Ajuste::default(), lengua);
        let m = w.modelo(&f, en(0.0));
        assert!(
            textos(&pintar(&*w, &m, &medidor))
                .iter()
                .any(|t| t == cerca)
        );
    }
    avisos_enteros(&*widget(&Ajuste::default()), &medidor);
}

// --------------------------------------------------------------------- pausa

/// En pausa, lo último visto en marcha; con otros ajustes, lo mismo con ellos.
#[test]
fn la_pausa_congela_la_tabla() {
    let buena = carrera()[0].clone();
    let mut w = widget(&Ajuste::default());
    let antes = w.modelo(&buena, en(0.0));
    let mut pausa = con_estado(&buena, SourceState::Paused);
    pausa.state.cars.clear();
    let m = w.modelo(&pausa, en(0.1));
    assert_eq!((&m["filas"], &m["pie"]), (&antes["filas"], &antes["pie"]));
    assert_eq!(m["pausa_texto"], "EN PAUSA");
    let s = Ajuste {
        row_count: 9,
        ..Ajuste::default()
    };
    w.ajustar(&Settings::MulticlassRelative(s), idioma(Language::En));
    let m = w.modelo(&pausa, en(0.2));
    assert_eq!(m["filas"].as_array().map(Vec::len), Some(9));
    assert_eq!(m["pausa_texto"], "PAUSED");
}

// --------------------------------------------------------------- lo que cuesta

/// 30 veces por segundo con 100 coches y todas las diferencias cambiando.
#[test]
fn cien_coches_a_tiempo() {
    let medidor = texto();
    let s = Ajuste {
        row_count: 9,
        show_class_divider: true,
        ..Ajuste::default()
    };
    let mut w = widget(&s);
    let mut escena = Escena::nueva(w.receta(1.0).expect("receta").receta);
    let base = parrilla(&carrera()[0]);
    let mut t = 0.0;
    exigir_tope("multiclase", (0.5, 2.0), || {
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
    let nueve = Ajuste {
        row_count: 9,
        show_class_divider: true,
        ..Ajuste::default()
    };
    let f = &carrera()[0];
    let mut viejas = con_estado(f, SourceState::Stale);
    propio(&mut viejas).class = None;
    let mut poner = |nombre: &str, s: &Ajuste, l, f: &Snapshot, zoom: f32| {
        let mut w = widget_en(s, l);
        let m = w.modelo(f, Momento { zoom, ..en(0.0) });
        salen.push((nombre.into(), w, m, zoom));
    };
    let fabrica = Ajuste::default();
    poner("nueve-150", &nueve, Language::Es, f, 1.5);
    poner("ingles", &fabrica, Language::En, f, 1.0);
    poner("viejas-sin-clase", &fabrica, Language::Es, &viejas, 1.0);
    poner(
        "pausa",
        &fabrica,
        Language::Es,
        &con_estado(f, SourceState::Paused),
        1.0,
    );
    let w = widget(&fabrica);
    let m = w.sin_datos("Inicia sesión en Vantare para ver tus overlays");
    salen.push(("sin-acceso".into(), w, m, 1.0));
    guardar_otras("multiclass-relative", &salen);
}
