//! Una prueba por ajuste, los datos raros, los adelantamientos, el carrusel, la
//! pausa y lo que cuesta. Lo que se exige a todos los widgets está en
//! `widgets/pruebas`.
#![allow(clippy::many_single_char_names)] // Foto, widget, escena, modelo y tiempo.
use std::sync::Arc;

use serde_json::json;
use vantare_domain::Quality::{Reliable, Stale, Unavailable};
use vantare_domain::format::Language;
use vantare_domain::{Class, ClassId, SessionKind, Snapshot, SourceState};

use super::*;
use crate::escena::Escena;
use crate::escena::capas::{Instante, Operacion, Propiedad};
use crate::widgets::multiclass_relative::ayuda::{
    avisos_enteros, con_estado, en, estrenar, fotos, guardar_otras, idioma, parrilla, pintar,
    propio, sin_cortes, texto,
};
use crate::widgets::pruebas::exigir_tope;

type Ajuste = broadcast_tower::Settings;

/// En carrera, por clases, con diferencias, uno en boxes y dos pegados.
fn carrera() -> Snapshot {
    fotos(include_str!(
        "../../../../ui/fixtures/broadcast-tower-design-system.sequence.json"
    ))
    .remove(0)
}

fn widget_en(s: &Ajuste, l: Language) -> Box<dyn Widget> {
    estrenar(&DEFINICION, &Settings::BroadcastTower(s.clone()), l)
}

fn widget(s: &Ajuste) -> Box<dyn Widget> {
    widget_en(s, Language::Es)
}

fn ver(s: &Ajuste, f: &Snapshot) -> Value {
    widget(s).modelo(f, en(0.0))
}

fn columna(m: &Value, lista: &str, campo: &str) -> Vec<Value> {
    let filas = m[lista].as_array().expect("lista");
    filas.iter().map(|f| f[campo].clone()).collect()
}

fn numero(v: &Value) -> f64 {
    v.as_f64().expect("número")
}

fn con_filas(row_count: usize) -> Ajuste {
    Ajuste {
        row_count,
        ..Ajuste::default()
    }
}

fn girando() -> Ajuste {
    Ajuste {
        driver_carousel: true,
        ..Ajuste::default()
    }
}

/// Los dos primeros cambian de puesto.
fn adelantado(f: &Snapshot) -> Snapshot {
    let mut f = f.clone();
    for c in &mut f.state.cars {
        c.position = match c.position {
            Reliable(1) => Reliable(2),
            Reliable(2) => Reliable(1),
            otro => otro,
        };
    }
    f
}

// ------------------------------------------------------------------- ajustes

/// `rowCount`: de 3 a 11 coches, siempre los primeros y sin salirse.
#[test]
fn ajuste_filas() {
    for (guardado, salen) in [(0, 3), (3, 3), (5, 5), (11, 11), (200, 11)] {
        for show_weather in [false, true] {
            let s = Ajuste {
                show_weather,
                ..con_filas(guardado)
            };
            let m = ver(&s, &carrera());
            assert_eq!(m["tarjetas"].as_array().map(Vec::len), Some(salen));
            let puestos: Vec<u32> = columna(&m, "tarjetas", "puesto")
                .iter()
                .map(|p| p.as_str().and_then(|p| p.parse().ok()).expect("puesto"))
                .collect();
            assert!(puestos.is_sorted(), "{puestos:?}");
            let ultima = columna(&m, "tarjetas", "x")
                .iter()
                .map(numero)
                .fold(0.0, f64::max);
            assert!(ultima + 60.0 < f64::from(sitios::fin(show_weather)));
        }
    }
}

/// `showWeather`: la temperatura de la pista a la derecha, o nada; si falta, «—».
#[test]
fn ajuste_tiempo() {
    let s = Ajuste {
        show_weather: true,
        ..Ajuste::default()
    };
    let mut sin = carrera();
    sin.state.session.weather.track_temperature_k = Unavailable;
    assert_eq!(ver(&s, &carrera())["temperatura"], "31°");
    assert_eq!(ver(&s, &sin)["temperatura"], "—");
    assert_eq!(ver(&Ajuste::default(), &carrera())["temperatura"], "");
}

/// `driverCarousel`: la tira gira; sin él, o con movimiento reducido, está quieta.
#[test]
fn ajuste_carrusel() {
    let f = carrera();
    let quieta = columna(&ver(&Ajuste::default(), &f), "tarjetas", "x");
    for (s, reducido, gira) in [
        (girando(), false, true),
        (girando(), true, false),
        (Ajuste::default(), false, false),
    ] {
        let mut w = widget(&s);
        let mut m = Value::Null;
        for i in 0..20 {
            let momento = Momento {
                reducido,
                ..en(f64::from(i) * 0.25)
            };
            m = w.modelo(&f, momento);
        }
        assert_eq!(w.activo(), gira);
        assert_eq!(columna(&m, "tarjetas", "x") != quieta, gira);
    }
}

/// `showSof` no se ofrece: guardado de antes, no cambia nada.
#[test]
fn ajuste_sof_no_cambia_nada() {
    let s = Ajuste {
        show_sof: true,
        ..Ajuste::default()
    };
    assert_eq!(ver(&s, &carrera()), ver(&Ajuste::default(), &carrera()));
}

// --------------------------------------------------------------------- datos

/// Puesto, código, diferencia, boxes, clases y quién va pegado.
#[test]
fn la_tira_dice_lo_de_la_carrera() {
    let m = ver(&con_filas(5), &carrera());
    assert_eq!(
        (&m["sesion"], &m["vuelta"]),
        (&json!("CARRERA"), &json!("V 14/38 · 05:42:18"))
    );
    assert_eq!(
        columna(&m, "tarjetas", "piloto"),
        ["LOT", "PIE", "ALB", "BUE", "RAS"]
    );
    assert_eq!(
        columna(&m, "tarjetas", "gap"),
        ["Líder", "+0.912", "+3.802", "+7.115", "+9.460"]
    );
    let propias = columna(&m, "tarjetas", "propia");
    let mia: Vec<bool> = propias.iter().map(|p| p != &json!([])).collect();
    assert_eq!(mia, [false, false, true, false, false]);
    assert_eq!(columna(&m, "fijos", "clase"), ["HY", "", ""]);
    assert_eq!(columna(&m, "fijos", "intervalo"), ["", "", "0.9"]);
    let once = ver(&Ajuste::default(), &carrera());
    assert!(columna(&once, "tarjetas", "gap").contains(&json!("BOX")));
}

/// Lo que falta es «—», nunca un cero ni «Líder».
#[test]
fn lo_que_falta_es_una_raya() {
    let mut f = carrera();
    f.state.session.kind = Unavailable;
    f.state.session.remaining_s = Unavailable;
    f.state.session.laps_total = Unavailable;
    propio(&mut f).laps = Stale(13);
    for c in &mut f.state.cars {
        c.gap_leader = Unavailable;
        c.in_pits = Unavailable;
        c.driver.name.clear();
        c.class = None;
        if c.position.current() != Some(&1) {
            c.position = Unavailable;
        }
    }
    let m = ver(&con_filas(5), &f);
    assert_eq!(
        (&m["sesion"], &m["vuelta"]),
        (&json!("—"), &json!("V — · —"))
    );
    assert_eq!(columna(&m, "fijos", "clase"), ["—"]);
    for (campo, primero) in [("puesto", "1"), ("gap", "Líder"), ("piloto", "—")] {
        let v = columna(&m, "tarjetas", campo);
        assert_eq!(v[0], primero);
        assert!(v[1..].iter().all(|v| v == "—"), "{campo}: {v:?}");
    }
}

/// Sin datos de ahora no queda ningún coche y se dice por qué.
#[test]
fn sin_datos_de_ahora_lo_dice() {
    let buena = carrera();
    for (estado, dice) in [
        (SourceState::Lost, "DESCONECTADO"),
        (SourceState::Waiting, "DESCONECTADO"),
        (SourceState::Stale, "DATOS ANTIGUOS"),
    ] {
        let mut w = widget(&Ajuste::default());
        w.modelo(&buena, en(0.0));
        let m = w.modelo(&con_estado(&buena, estado), en(0.1));
        assert_eq!((&m["estado"], &m["tarjetas"]), (&json!(dice), &json!([])));
        assert_eq!(m["fijos"], json!([]));
    }
}

/// Todo cabe en los dos idiomas y en cada sesión; las diferencias largas llevan
/// su «…» puesto por el modelo.
#[test]
fn todo_cabe_en_los_dos_idiomas() {
    let medidor = texto();
    for lengua in [Language::Es, Language::En] {
        for kind in [
            SessionKind::Race,
            SessionKind::Practice,
            SessionKind::Qualifying,
        ] {
            for filas in [3, 5, 11] {
                let mut f = carrera();
                f.state.session.kind = Reliable(kind.clone());
                f.state.session.laps_total = Reliable(240);
                propio(&mut f).laps = Reliable(127);
                let s = Ajuste {
                    show_weather: true,
                    ..con_filas(filas)
                };
                let mut w = widget_en(&s, lengua);
                let m = w.modelo(&f, en(0.0));
                sin_cortes(&pintar(&*w, &m, &medidor), &medidor);
                let espera = w.modelo(&con_estado(&f, SourceState::Stale), en(0.1));
                sin_cortes(&pintar(&*w, &espera, &medidor), &medidor);
            }
        }
    }
    avisos_enteros(&*widget(&Ajuste::default()), &medidor);
}

/// El recorte de la diferencia cuenta letras: cada una mide lo que se supone.
#[test]
fn las_letras_de_la_diferencia_miden_lo_que_se_cuenta() {
    let medidor = texto();
    let mut w = widget(&Ajuste::default());
    let m = w.modelo(&carrera(), en(0.0));
    let lote = pintar(&*w, &m, &medidor);
    let mut vistas = 0;
    for d in crate::widgets::multiclass_relative::ayuda::dibujos(&lote) {
        let crate::escena::capas::Dibujo::Texto { texto, fuente, .. } = d else {
            continue;
        };
        if texto.starts_with('+') {
            let letras = f32::from(u8::try_from(texto.chars().count()).expect("pocas"));
            let mide = crate::escena::Medidor::medir(&medidor, texto, fuente).0;
            assert!((mide - letras * 6.12).abs() < 0.05, "«{texto}» mide {mide}");
            vistas += 1;
        }
    }
    assert!(vistas > 3);
}

/// Once clases distintas: las tarjetas más estrechas tampoco se salen.
#[test]
fn con_once_clases_todo_sigue_dentro() {
    let mut f = carrera();
    for (i, c) in (0_u32..).zip(&mut f.state.cars) {
        c.class = Some(Class {
            id: ClassId(i),
            name: format!("C{i:02}"),
        });
    }
    let s = Ajuste {
        show_weather: true,
        ..Ajuste::default()
    };
    let m = ver(&s, &f);
    assert_eq!(m["fijos"].as_array().map(Vec::len), Some(11));
    let xs: Vec<f64> = columna(&m, "tarjetas", "x").iter().map(numero).collect();
    assert!(xs.is_sorted() && xs[10] + 68.0 <= 1350.0, "{xs:?}");
}

// ------------------------------------------------------------ adelantamientos

/// Quien gana puesto se marca en verde y quien lo pierde en rojo, un momento.
/// Entrar en la tira, otra sesión o el movimiento reducido no marcan a nadie.
#[test]
fn adelantar_marca_a_los_dos_un_momento() {
    let f = carrera();
    let otra = adelantado(&f);
    let marcas = |m: &Value| {
        let viva = columna(m, "tarjetas", "marca_viva");
        let tono = columna(m, "tarjetas", "marca_tono");
        let vivas = viva.into_iter().zip(tono).filter(|(v, _)| *v == true);
        vivas.map(|(_, t)| t).collect::<Vec<_>>()
    };
    let mut w = widget(&Ajuste::default());
    assert_eq!(
        marcas(&w.modelo(&f, en(0.0))),
        [] as [Value; 0],
        "al nacer, nadie"
    );
    assert_eq!(marcas(&w.modelo(&otra, en(0.1))), ["gana", "pierde"]);
    assert!(w.activo());
    assert_eq!(marcas(&w.modelo(&otra, en(0.5))), [] as [Value; 0]);
    assert!(!w.activo());

    let mut sesion = f.clone();
    sesion.state.session.id.0 += 1;
    assert_eq!(
        marcas(&w.modelo(&sesion, en(0.6))),
        [] as [Value; 0],
        "otra sesión"
    );
    let reducido = Momento {
        reducido: true,
        ..en(0.7)
    };
    assert_eq!(
        marcas(&w.modelo(&adelantado(&sesion), reducido)),
        [] as [Value; 0]
    );

    // Se va el primero y entra uno nuevo por detrás: nadie adelanta.
    let mut w = widget(&con_filas(5));
    w.modelo(&f, en(0.0));
    let mut sin = f.clone();
    sin.state.cars.retain(|c| c.position.current() != Some(&1));
    assert_eq!(marcas(&w.modelo(&sin, en(0.1))), [] as [Value; 0]);
}

/// Al adelantar solo se mueven las capas de las dos tarjetas, y llegan.
#[test]
fn adelantar_desliza_las_tarjetas() {
    let medidor = texto();
    let f = carrera();
    let mut w = widget(&Ajuste::default());
    let mut e = Escena::nueva(w.receta(1.0).expect("receta").receta);
    e.actualizar(&w.modelo(&f, en(0.0)), Instante(0.0), &medidor)
        .expect("una");
    let lote = e
        .actualizar(&w.modelo(&adelantado(&f), en(1.0)), Instante(1.0), &medidor)
        .expect("otra");
    let movidas = lote.operaciones.iter().filter_map(|o| match o {
        Operacion::Animar {
            propiedad: Propiedad::X,
            curva,
            ..
        } => Some(curva.fin),
        _ => None,
    });
    let duran: Vec<f64> = movidas.collect();
    assert_eq!(duran.len(), 2);
    assert!(duran.iter().all(|d| (d - 0.35).abs() < 0.001), "{duran:?}");
}

// ------------------------------------------------------------------- carrusel

/// Una vuelta entera, como la ve quien mira: en cada momento, dónde está de
/// verdad cada pieza según el motor.
#[test]
fn el_carrusel_gira_a_velocidad_fija_y_sin_pisarse() {
    let medidor = texto();
    let f = carrera();
    let mut w = widget(&girando());
    let mut e = Escena::nueva(w.receta(1.0).expect("receta").receta);
    let mut vistos = std::collections::BTreeSet::new();
    // Cada pieza: desde dónde, hacia dónde, cuándo empezó y cuánto dura.
    let mut capas = std::collections::BTreeMap::new();
    let mut t = 0.0_f64;
    let mut lentas = 0;
    for paso in 0_u32..260 {
        // Las fotos no llegan a ritmo fijo.
        t += if paso % 3 == 0 { 0.05 } else { 0.2 };
        let m = w.modelo(&f, en(t));
        let lote = e.actualizar(&m, Instante(t), &medidor).expect("escena");
        for o in &lote.operaciones {
            if let Operacion::Animar {
                id,
                propiedad: Propiedad::X,
                curva,
            } = o
            {
                let (ahora, v) = crate::escena::animacion::muestra(curva, Instante(t + 0.01));
                capas.insert(*id, (ahora, v));
                // 1232 puntos en 30 s son 41 por segundo; la recién puesta
                // recupera lo que ha esperado.
                assert!((-50.0..=0.1).contains(&v), "paso {paso}: va a {v}");
                lentas += u32::from(v > -36.0);
            }
        }
        for c in columna(&m, "tarjetas", "piloto") {
            vistos.insert(c.as_str().unwrap_or_default().to_owned());
        }
        let fijos = columna(&m, "fijos", "id");
        let de = |que: &str| {
            let cuales = fijos
                .iter()
                .filter(|id| id.as_str().is_some_and(|id| id.starts_with(que)));
            cuales.count()
        };
        assert!(de("intervalo") <= de("marco"), "un número sin su marco");
        let ids = columna(&m, "tarjetas", "id");
        let unicos: std::collections::BTreeSet<_> = ids.iter().map(Value::to_string).collect();
        assert_eq!(unicos.len(), ids.len());
        assert!(ids.len() >= 9, "paso {paso}: solo {} coches", ids.len());
    }
    assert_eq!(vistos.len(), 11, "salen todos");
    assert!(capas.len() > 20, "vuelven a entrar");
    assert_eq!(lentas, 0, "nadie se queda atrás");
}

/// En pausa se queda donde está, y tras un rato oculto no pega un salto.
#[test]
fn el_carrusel_se_para_en_pausa_y_no_salta() {
    let f = carrera();
    let pausa = con_estado(&f, SourceState::Paused);
    let mut w = widget(&girando());
    let x_de = |m: &Value, id: &str| {
        m["tarjetas"]
            .as_array()
            .and_then(|t| t.iter().find(|t| t["id"] == id))
            .map(|t| numero(&t["x"]))
    };
    let mut m = Value::Null;
    for i in 0..10 {
        m = w.modelo(&f, en(f64::from(i) * 0.25));
    }
    let id = m["tarjetas"][3]["id"].as_str().expect("id").to_owned();
    let a = w.modelo(&pausa, en(2.5));
    let b = w.modelo(&pausa, en(60.0));
    assert_eq!(a["tarjetas"], b["tarjetas"]);
    assert!(!w.activo());
    let antes = x_de(&b, &id).expect("sigue");
    let m = w.modelo(&f, en(300.0));
    let salto = antes - x_de(&m, &id).expect("sigue");
    assert!((0.0..110.0).contains(&salto), "{salto}");
}

// --------------------------------------------------------------------- pausa

/// En pausa, lo último visto en marcha; con otros ajustes, lo mismo con ellos.
#[test]
fn la_pausa_congela_la_tira() {
    let buena = carrera();
    let mut w = widget(&Ajuste::default());
    let antes = w.modelo(&buena, en(0.0));
    let mut pausa = con_estado(&buena, SourceState::Paused);
    pausa.state.cars.clear();
    let m = w.modelo(&pausa, en(0.1));
    assert_eq!(
        (&m["tarjetas"], &m["vuelta"]),
        (&antes["tarjetas"], &antes["vuelta"])
    );
    assert_eq!(m["pausa_texto"], "EN PAUSA");
    w.ajustar(
        &Settings::BroadcastTower(con_filas(5)),
        idioma(Language::En),
    );
    let m = w.modelo(&pausa, en(0.2));
    assert_eq!(m["tarjetas"].as_array().map(Vec::len), Some(5));
    assert_eq!(
        (&m["sesion"], &m["pausa_texto"]),
        (&json!("RACE"), &json!("PAUSED"))
    );
    assert_eq!(m["tarjetas"][0]["gap"], "Leader");
}

// --------------------------------------------------------------- lo que cuesta

/// 100 coches, todas las diferencias cambiando y un adelantamiento por segundo,
/// con y sin carrusel.
#[test]
fn cien_coches_a_tiempo() {
    let medidor = texto();
    for (nombre, s) in [("torre", Ajuste::default()), ("torre girando", girando())] {
        let mut w = widget(&s);
        let mut escena = Escena::nueva(w.receta(1.0).expect("receta").receta);
        let base = [parrilla(&carrera()), adelantado(&parrilla(&carrera()))];
        let mut t = 0.0;
        exigir_tope(nombre, (0.5, 2.0), || {
            let mut ms = Vec::new();
            for i in 0..600_u32 {
                t += 0.25;
                let mut f = base[(i / 4 % 2) as usize].clone();
                for c in &mut f.state.cars {
                    if let Reliable(vantare_domain::Gap::Time { seconds }) = &mut c.gap_leader {
                        *seconds += f64::from(i % 40) * 0.1;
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
    }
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
    poner("once-150", &fabrica, Language::Es, f, 1.5);
    poner("cinco-ingles", &con_filas(5), Language::En, f, 1.0);
    poner(
        "pausa",
        &fabrica,
        Language::Es,
        &con_estado(f, SourceState::Paused),
        1.0,
    );
    poner(
        "viejos",
        &fabrica,
        Language::Es,
        &con_estado(f, SourceState::Stale),
        1.0,
    );
    let mut clasi = f.clone();
    clasi.state.session.kind = Reliable(SessionKind::Qualifying);
    poner("clasificacion", &con_filas(5), Language::Es, &clasi, 1.0);
    // Un adelantamiento con su marca, y el carrusel a los 0, 5 y 20 segundos.
    let mut w = widget(&con_filas(5));
    w.modelo(f, en(0.0));
    let m = w.modelo(&adelantado(f), en(0.1));
    salen.push(("adelantamiento".into(), w, m, 1.0));
    for hasta in [0_u32, 20, 80] {
        let mut w = widget(&girando());
        for i in 0..hasta {
            w.modelo(f, en(f64::from(i) * 0.25));
        }
        // Como en otra escena: cada pieza, donde está ahora.
        w.ajustar(&Settings::BroadcastTower(girando()), idioma(Language::Es));
        let m = w.modelo(f, en(f64::from(hasta) * 0.25));
        salen.push((format!("carrusel-{:02}", hasta / 4), w, m, 1.0));
    }
    let w = widget(&fabrica);
    let m = w.sin_datos("Inicia sesión en Vantare para ver tus overlays");
    salen.push(("sin-acceso".into(), w, m, 1.0));
    guardar_otras("broadcast-tower", &salen);
}
