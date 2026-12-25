//! Una prueba por ajuste, de dónde sale el trazado, los coches, la pausa y el coste.
//! Lo que se exige a todos los widgets está en `widgets/pruebas`.
#![allow(
    clippy::cast_possible_truncation,
    clippy::cast_precision_loss,
    clippy::cast_sign_loss,
    clippy::many_single_char_names,
    clippy::single_match_else
)]
use std::sync::Arc;

use serde_json::json;
use vantare_domain::Quality::{self, Reliable, Unavailable};
use vantare_domain::format::Language;
use vantare_domain::track_map::{Geometry, project_with_geometry};
use vantare_domain::{
    Car, CarId, Class, ClassId, Player, Pose, SessionKind, Snapshot, SourceKind, SourceState,
};

use super::*;
use crate::escena::capas::{Dibujo, Instante, Lote, Operacion};
use crate::escena::{Escena, Medidor};
use crate::plataforma::{CapturaSoftware, Fuentes, Texto};
use crate::widgets::pruebas::exigir_tope;

fn letra() -> Texto {
    Texto::nuevo(Fuentes::Paquete).expect("DirectWrite")
}

fn en(ahora: f64) -> Momento {
    Momento {
        ahora,
        zoom: 1.0,
        reducido: false,
    }
}

fn idioma(language: Language) -> Preferences {
    Preferences {
        language,
        ..Preferences::default()
    }
}

fn widget_en(ajustes: &track_map::Settings, language: Language) -> Box<dyn Widget> {
    let mut w = (DEFINICION.nuevo)();
    w.ajustar(&Settings::TrackMap(ajustes.clone()), idioma(language));
    w
}

fn widget(ajustes: &track_map::Settings) -> Box<dyn Widget> {
    widget_en(ajustes, Language::Es)
}

fn fabrica() -> track_map::Settings {
    track_map::Settings::default()
}

fn escena(w: &dyn Widget) -> Escena {
    Escena::nueva(w.receta(1.0).expect("receta").receta)
}

fn pintar(w: &dyn Widget, m: &Value, medidor: &Texto) -> Lote {
    escena(w)
        .actualizar(m, Instante(0.0), medidor)
        .expect("escena")
}

fn pintados(lote: &Lote) -> impl Iterator<Item = &Dibujo> {
    lote.operaciones
        .iter()
        .filter_map(|o| match o {
            Operacion::Pintar { dibujos, .. } => Some(dibujos),
            _ => None,
        })
        .flatten()
}

/// Los textos pintados; ninguno se sale de su caja.
fn textos(lote: &Lote, medidor: &Texto) -> Vec<String> {
    pintados(lote)
        .filter_map(|d| match d {
            Dibujo::Texto {
                caja,
                texto,
                fuente,
                ..
            } if !texto.is_empty() => {
                let mide = medidor.medir(texto, fuente).0;
                assert!(
                    mide <= caja.ancho + 0.01,
                    "«{texto}» mide {mide} en {}",
                    caja.ancho
                );
                Some(texto.clone())
            }
            _ => None,
        })
        .collect()
}

fn con_estado(foto: &Snapshot, estado: SourceState) -> Snapshot {
    let mut foto = foto.clone();
    foto.state.source_state = estado;
    foto
}

/// Lo que no está en la referencia, para mirarlo: sale con las fotos de
/// `referencia_en_png`, en `otras`.
fn guardar_otras<N: std::fmt::Display>(fotos: &[(N, Box<dyn Widget>, Value, f32)]) {
    let Ok(pedido) = std::env::var("VANTARE_FOTOS_WIDGET") else {
        return;
    };
    let mut partes = pedido.splitn(3, '=');
    let (Some("track-map"), Some(_), Some(carpeta)) = (partes.next(), partes.next(), partes.next())
    else {
        return;
    };
    let carpeta = std::path::Path::new(carpeta).join("otras");
    std::fs::create_dir_all(&carpeta).expect("carpeta");
    let lienzo = CapturaSoftware::nueva(Fuentes::Paquete).expect("WARP");
    for (nombre, w, m, zoom) in fotos {
        let lote = Escena::nueva(w.receta(*zoom).expect("receta").receta)
            .actualizar(m, Instante(0.0), &lienzo.texto)
            .expect("escena");
        let (ancho, alto) = w.tamano();
        let px = |v: f32| (v * zoom).ceil() as u32;
        lienzo
            .capturar(
                &lote,
                Instante(30.0),
                (px(ancho), px(alto)),
                &carpeta.join(format!("{nombre}.png")),
            )
            .expect("captura");
    }
}

/// Los avisos que de verdad manda el anfitrión, enteros.
#[test]
fn los_avisos_sin_datos_se_leen_enteros() {
    let medidor = letra();
    let w = widget(&fabrica());
    for aviso in [
        "Esperando al simulador",
        "Waiting for the simulator",
        "Inicia sesión en Vantare para ver tus overlays",
        "Sign in to Vantare to see your overlays",
    ] {
        let todo = textos(&pintar(&*w, &w.sin_datos(aviso), &medidor), &medidor);
        assert!(
            todo.iter().any(|t| t == aviso) || todo.join(" ").contains(aviso),
            "{todo:?}"
        );
    }
    assert_eq!(w.tamano().1, 248.0 + 22.0);
}

/// Un circuito largo: 13,6 km con un punto cada tres metros y pico.
fn largo() -> Vec<(f64, f64)> {
    (0..4096)
        .map(|i| {
            let a = f64::from(i) / 4096.0 * std::f64::consts::TAU;
            let r = 1800.0 + 300.0 * (5.0 * a).sin();
            (r * a.cos(), r * a.sin() * 0.7)
        })
        .collect()
}

fn geometria(puntos: &[(f64, f64)]) -> Geometry<'_> {
    Geometry {
        track_name: "Prueba",
        label: "Prueba",
        points_m: puntos,
        synthetic: false,
    }
}

/// `n` coches repartidos por la pista; el primero es el jugador.
fn foto(n: u32, puntos: &[(f64, f64)], avance: usize) -> Snapshot {
    let mut f = Snapshot {
        epoch: 1,
        ..Snapshot::default()
    };
    f.state.source_state = SourceState::Live;
    f.state.session.kind = Reliable(SessionKind::Race);
    f.state.session.track_name = Reliable("Prueba".into());
    f.state.session.track_length_m = Reliable(13_626.0);
    f.state.session.laps_total = Reliable(38);
    f.state.player = Some(Player {
        car: CarId(1),
        ..Player::default()
    });
    f.state.cars = (1..=n)
        .map(|i| {
            let (x_m, y_m) = puntos[(i as usize * 37 + avance) % puntos.len()];
            let clase = ["HYPERCAR", "LMP2", "LMP3", "LMGT3", "GTE"][i as usize % 5];
            Car {
                id: CarId(i),
                class: Some(Class {
                    id: ClassId(i % 5),
                    name: clase.into(),
                }),
                pose: Reliable(Pose {
                    x_m,
                    y_m,
                    ..Pose::default()
                }),
                laps: Reliable(14),
                position: Reliable(i),
                ..Car::default()
            }
        })
        .collect();
    f
}

fn ver(f: &Snapshot, puntos: &[(f64, f64)], ajustes: &track_map::Settings) -> Value {
    let a = Ajustes::de(ajustes, Preferences::default());
    Memoria::default().pintar(f, Some(&geometria(puntos)), &a, en(0.0))
}

fn demo() -> Vec<Snapshot> {
    let texto = include_str!("../../../../ui/fixtures/track-map-design-system.sequence.json");
    serde_json::from_str::<Vec<Value>>(texto)
        .expect("demo")
        .iter()
        .map(|f| vantare_ipc::snapshot_from_saved_json(&f.to_string()).expect("foto"))
        .collect()
}

// ------------------------------------------------------------------- ajustes

/// `transparent`: sin panel, y la pista con un borde oscuro.
#[test]
fn ajuste_transparente() {
    let medidor = letra();
    assert_eq!(
        serde_json::from_str::<track_map::Settings>("{}").expect("ajustes antiguos"),
        fabrica()
    );
    let f = &demo()[0];
    for (transparent, panel) in [(false, true), (true, false)] {
        let mut w = widget(&track_map::Settings {
            transparent,
            ..fabrica()
        });
        let m = w.modelo(f, en(0.0));
        let lote = pintar(&*w, &m, &medidor);
        let hay = pintados(&lote).any(|d| matches!(d, Dibujo::Sombra { .. } | Dibujo::Rect { .. }));
        assert_eq!(hay, panel);
    }
}

/// `showTrackLabel` no cambia nada, como en el programa actual.
#[test]
fn ajuste_nombre_sin_efecto() {
    let puntos = largo();
    let f = foto(5, &puntos, 0);
    let sin = track_map::Settings {
        show_track_label: false,
        ..fabrica()
    };
    assert_eq!(ver(&f, &puntos, &sin), ver(&f, &puntos, &fabrica()));
}

// --------------------------------------------------------------------- datos

/// El trazado de la demostración no sale nunca en una carrera de verdad.
#[test]
fn la_geometria_de_la_demo_no_sale_en_directo() {
    let fotos = demo();
    let mut w = widget(&fabrica());
    for (f, coches) in fotos.iter().zip([14, 5, 4]) {
        let m = w.modelo(f, en(0.0));
        assert_eq!(m["coches"].as_array().map(Vec::len), Some(coches));
        let cambios: [fn(&mut Snapshot); 3] = [
            |f| f.origin.source.kind = SourceKind::Live,
            |f| f.epoch += 1,
            |f| f.state.cars[1].pose = Unavailable,
        ];
        for cambio in cambios {
            let mut otra = f.clone();
            cambio(&mut otra);
            let m = widget(&fabrica()).modelo(&otra, en(0.0));
            assert_eq!((&m["pista"], &m["coches"]), (&json!([]), &json!([])));
            assert_eq!(m["vacio"], "PISTA SIN MAPA");
            assert_eq!(m["pie"], "Esperando trazado de la pista");
        }
    }
}

/// Cada coche en su sitio con su clase; uno sin posición no está.
#[test]
fn cada_coche_en_su_sitio() {
    let cuadrado = [(0.0, 0.0), (1000.0, 0.0), (1000.0, 1000.0), (0.0, 1000.0)];
    let mut f = foto(4, &cuadrado, 0);
    f.state.cars[2].pose = Quality::Stale(Pose {
        x_m: 500.0,
        y_m: 500.0,
        ..Pose::default()
    });
    f.state.cars[3].pose = Unavailable;
    let m = ver(&f, &cuadrado, &fabrica());
    let coches = m["coches"].as_array().expect("coches");
    let clases: Vec<_> = coches.iter().map(|c| &c["clase"]).collect();
    assert_eq!(clases, ["propio", "lmp3", "gt3"]);
    let en_medio = &coches[2];
    let lejos = |v: &Value, de: f64| (v.as_f64().expect("sitio") - de).abs() > 0.01;
    assert!(
        !lejos(&en_medio["x"], 160.0) && !lejos(&en_medio["y"], 126.0),
        "{en_medio}"
    );
    assert_eq!((&m["pie"], &m["vacio"]), (&json!("Tú P1"), &json!("")));
    // Sin el mío, el pie explica los colores.
    f.state.cars[0].pose = Unavailable;
    assert_eq!(ver(&f, &cuadrado, &fabrica())["pie"], "Coches por clase");
}

/// Vueltas en carrera, tiempo en lo demás, y lo que falta no se inventa.
#[test]
fn la_cabecera() {
    let medidor = letra();
    let puntos = largo();
    let mut f = foto(1, &puntos, 0);
    let sesion = |f: &Snapshot| ver(f, &puntos, &fabrica())["sesion"].clone();
    assert_eq!(sesion(&f), "CARRERA · V 14/38");
    f.state.session.laps_total = Unavailable;
    assert_eq!(sesion(&f), "CARRERA");
    f.state.session.kind = Reliable(SessionKind::Qualifying);
    f.state.session.remaining_s = Reliable(522.9);
    assert_eq!(sesion(&f), "CLASIFICACIÓN · 08:42");
    f.state.session.remaining_s = Reliable(-1.0);
    assert_eq!(sesion(&f), "CLASIFICACIÓN");
    // Un nombre largo se recorta y no pisa la sesión.
    f.state.session.remaining_s = Reliable(522.0);
    let nombre = "Autodromo Internazionale Enzo e Dino Ferrari de Imola";
    f.state.session.track_name = Reliable(nombre.into());
    let mut w = widget(&fabrica());
    let m = w.modelo(&f, en(0.0));
    let lote = pintar(&*w, &m, &medidor);
    let cajas: Vec<_> = pintados(&lote)
        .filter_map(|d| match d {
            Dibujo::Texto {
                caja,
                texto,
                fuente,
                ..
            } => Some((caja, texto, medidor.medir(texto, fuente).0)),
            _ => None,
        })
        .collect();
    let de = |que: &str| cajas.iter().rfind(|c| c.1.contains(que)).expect("texto");
    let (circuito, sesion) = (de("AUTODROMO"), de("CLASIFICACIÓN"));
    assert!(
        circuito.0.x + circuito.0.ancho + 7.9 <= sesion.0.x,
        "se pisan"
    );
    assert!(sesion.2 <= sesion.0.ancho + 0.01, "la sesión se corta");
    f.state.session = vantare_domain::Session::default();
    assert_eq!(ver(&f, &puntos, &fabrica())["circuito"], "CIRCUITO");
}

/// Ningún circuito del juego sale cortado, lo publique por recinto o por trazado.
#[test]
fn los_nombres_de_los_circuitos_caben_en_la_cabecera() {
    let medidor = letra();
    let puntos = largo();
    let circuitos: Vec<_> = pistas::todas().map(|p| (p.0, p.1, p.2)).collect();
    assert_eq!(circuitos.len(), 22);
    for (recinto, trazado, largo_m) in circuitos {
        for nombre in [recinto, trazado] {
            for (idioma_, tipo) in [
                (Language::Es, SessionKind::Qualifying),
                (Language::En, SessionKind::Qualifying),
                (Language::Es, SessionKind::Race),
            ] {
                let mut f = foto(1, &puntos, 0);
                f.state.session.track_name = Reliable(nombre.into());
                f.state.session.track_length_m = Reliable(largo_m);
                f.state.session.kind = Reliable(tipo);
                f.state.session.remaining_s = Reliable(5999.0);
                f.state.session.laps_total = Reliable(388);
                f.state.cars[0].laps = Reliable(388);
                let mut w = widget_en(&fabrica(), idioma_);
                let m = w.modelo(&f, en(0.0));
                let circuito = m["circuito"].as_str().expect("circuito");
                assert!(!circuito.contains('…'), "{circuito}");
                // Falla si algún texto mide más que su caja.
                textos(&pintar(&*w, &m, &medidor), &medidor);
            }
        }
    }
}

/// Más de lo que admite el motor: se recorta, y el jugador sigue.
#[test]
fn con_300_coches_y_10000_puntos_no_se_congela() {
    let medidor = letra();
    let puntos: Vec<_> = largo().into_iter().cycle().take(10_000).collect();
    let mut f = foto(300, &puntos, 0);
    f.state.player.as_mut().expect("jugador").car = CarId(1);
    let m = ver(&f, &puntos, &fabrica());
    assert_eq!(m["coches"].as_array().map(Vec::len), Some(120));
    assert_eq!(m["pie"], "Tú P1");
    pintar(&*widget(&fabrica()), &m, &medidor);
}

// --------------------------------------------------------------------- pausa

#[test]
fn la_pausa_congela_lo_ultimo() {
    let fotos = demo();
    let mut w = widget(&fabrica());
    let viva = w.modelo(&fotos[0], en(0.0));
    let mut pausa = con_estado(&fotos[0], SourceState::Paused);
    pausa.state.cars.clear();
    let mut m = w.modelo(&pausa, en(0.1));
    assert_eq!(m["pausa_texto"], "EN PAUSA");
    (m["pausa"], m["pausa_texto"]) = (json!(false), json!(""));
    assert_eq!(m, viva);
}

// --------------------------------------------------------------- lo que cuesta

/// Con el trazado puesto, mover los coches no pinta nada: tampoco la pista.
#[test]
fn mover_los_coches_no_pinta_nada() {
    let medidor = letra();
    let puntos = largo();
    let a = Ajustes::de(&fabrica(), Preferences::default());
    let mut memoria = Memoria::default();
    let mut e = escena(&*widget(&fabrica()));
    for i in 0..60 {
        let m = memoria.pintar(
            &foto(100, &puntos, i * 9),
            Some(&geometria(&puntos)),
            &a,
            en(0.0),
        );
        let lote = e
            .actualizar(&m, Instante(i as f64), &medidor)
            .expect("escena");
        if i > 0 {
            assert_eq!(lote.operaciones.len(), 200);
            assert!(
                lote.operaciones
                    .iter()
                    .all(|o| matches!(o, Operacion::Fijar { .. }))
            );
        }
    }
}

/// De un circuito largo se toman puntos salteados: los que faltan caen a menos de una
/// décima de píxel de la línea que se dibuja.
#[test]
fn un_circuito_largo_se_dibuja_igual_con_menos_puntos() {
    let puntos = largo();
    let f = foto(5, &puntos, 0);
    let m = ver(&f, &puntos, &fabrica());
    let pista: Vec<f64> = m["pista"]
        .as_array()
        .expect("pista")
        .iter()
        .map(|v| v.as_f64().expect("número"))
        .collect();
    let linea: Vec<(f64, f64)> = pista
        .as_chunks::<2>()
        .0
        .iter()
        .map(|p| (p[0], p[1]))
        .collect();
    assert_eq!(linea.len(), 1024);
    let todos = project_with_geometry(&f, Preferences::default(), Some(&geometria(&puntos)));
    assert_eq!(todos.outline.len(), 4096);
    let peor = todos
        .outline
        .iter()
        .enumerate()
        .map(|(i, p)| {
            let (a, b) = (linea[i / 4], linea[(i / 4 + 1) % linea.len()]);
            let (dx, dy) = (b.0 - a.0, b.1 - a.1);
            ((p.x - a.0) * dy - (p.y - a.1) * dx).abs() / dx.hypot(dy)
        })
        .fold(0.0, f64::max);
    assert!(peor < 0.1, "{peor}");
}

/// 100 coches siempre en marcha por un circuito de 4096 puntos, 30 veces por segundo.
#[test]
fn cien_coches_y_un_circuito_largo_a_tiempo() {
    let medidor = letra();
    let puntos = largo();
    let a = Ajustes::de(&fabrica(), Preferences::default());
    exigir_tope("mapa", (0.5, 2.0), || {
        let mut memoria = Memoria::default();
        let mut e = escena(&*widget(&fabrica()));
        let mut ms = Vec::new();
        for i in 0..900 {
            let f = Arc::new(foto(100, &puntos, i * 9));
            let reloj = std::time::Instant::now();
            let m = memoria.pintar(&f, Some(&geometria(&puntos)), &a, en(0.0));
            e.actualizar(&m, Instante(i as f64), &medidor)
                .expect("escena");
            ms.push(reloj.elapsed().as_secs_f64() * 1000.0);
        }
        ms.split_off(30)
    });
}

#[test]
fn otras_que_no_estan_en_la_referencia_en_png() {
    let mut fotos = Vec::new();
    let puntos = largo();
    for (nombre, language, zoom, transparent, estado) in [
        ("cien-150", Language::En, 1.5, false, SourceState::Live),
        ("cien", Language::Es, 1.0, false, SourceState::Live),
        ("pausa", Language::Es, 1.0, false, SourceState::Paused),
        (
            "perdido-transparente",
            Language::Es,
            1.0,
            true,
            SourceState::Lost,
        ),
    ] {
        let ajustes = track_map::Settings {
            transparent,
            ..fabrica()
        };
        let a = Ajustes::de(&ajustes, idioma(language));
        let f = con_estado(&foto(100, &puntos, 0), estado);
        let momento = Momento { zoom, ..en(0.0) };
        let m = Memoria::default().pintar(&f, Some(&geometria(&puntos)), &a, momento);
        fotos.push((nombre, widget_en(&ajustes, language), m, zoom));
    }
    let w = widget(&fabrica());
    let m = w.sin_datos("Inicia sesión en Vantare para ver tus overlays");
    fotos.push(("sin-acceso", w, m, 1.0));
    guardar_otras(&fotos);
}

/// Con más coches de los que caben sobra cualquiera menos el tuyo, vaya donde vaya
/// en la lista.
#[test]
fn con_muchos_coches_el_tuyo_se_queda() {
    let puntos = largo();
    let mut f = foto(130, &puntos, 0);
    for vuelta in 0..2 {
        let m = ver(&f, &puntos, &fabrica());
        let coches = m["coches"].as_array().expect("coches");
        assert_eq!(coches.len(), 120);
        assert!(coches.iter().any(|c| c["propio"] == true), "{vuelta}");
        f.state.cars.reverse();
    }
}

// ------------------------------------------------------- de dónde sale el trazado

type Puntos = Vec<(f64, f64)>;

/// Los puntos del trazado de un circuito del paquete.
fn de(trazado: &str) -> (f64, Puntos) {
    let (.., largo, puntos) = pistas::todas()
        .find(|p| p.1 == trazado)
        .expect("en el paquete");
    (largo, puntos)
}

/// Una foto en ese circuito, con el coche propio en su sitio a `d` metros de meta.
fn en_pista(nombre: &str, largo: f64, puntos: &[(f64, f64)], d: f64) -> Snapshot {
    let mut f = foto(1, puntos, 0);
    f.state.session.track_name = Reliable(nombre.into());
    f.state.session.track_length_m = Reliable(largo);
    let en = d / largo * puntos.len() as f64;
    let (a, b) = (
        puntos[en as usize % puntos.len()],
        puntos[(en as usize + 1) % puntos.len()],
    );
    let k = en.fract();
    let yo = &mut f.state.cars[0];
    yo.in_pits = Reliable(false);
    yo.lap_distance_m = Reliable(d % largo);
    yo.pose = Reliable(Pose {
        x_m: a.0 + (b.0 - a.0) * k,
        y_m: a.1 + (b.1 - a.1) * k,
        ..Pose::default()
    });
    f
}

fn hay(m: &Value) -> bool {
    m["pista"].as_array().is_some_and(|p| !p.is_empty())
}

/// Conduce de `desde` a `hasta` a 60 m/s y 30 fotos por segundo, con la distancia
/// cada 200 ms, como LMU. Da el último modelo.
fn conducir(
    w: &mut dyn Widget,
    (nombre, largo, puntos): (&str, f64, &[(f64, f64)]),
    (desde, hasta): (f64, f64),
    cambio: impl Fn(&mut Snapshot, f64),
) -> Value {
    let mut m = Value::Null;
    for i in 0..((hasta - desde) / 2.0) as usize {
        let d = desde + i as f64 * 2.0;
        let mut f = en_pista(nombre, largo, puntos, d);
        f.state.cars[0].lap_distance_m = Reliable((d / 12.0).floor() * 12.0 % largo);
        cambio(&mut f, d);
        m = w.modelo(&f, en(d / 60.0));
    }
    m
}

/// Con el nombre del recinto o el del trazado sale el suyo, cerrado y sin picos, con
/// la longitud que declara el juego (la trazada recorta las curvas).
#[test]
fn cada_circuito_sale_al_detectarlo() {
    for (recinto, trazado, largo, puntos) in pistas::todas() {
        let n = puntos.len();
        let tramo = |i: usize| {
            let (a, b) = (puntos[i % n], puntos[(i + 1) % n]);
            (b.0 - a.0, b.1 - a.1)
        };
        let mide: f64 = (0..n).map(|i| tramo(i).0.hypot(tramo(i).1)).sum();
        assert!((-0.02..0.005).contains(&(mide / largo - 1.0)), "{trazado}");
        assert!(n <= 1024, "{trazado}");
        for i in 0..n {
            let ((ax, ay), (bx, by)) = (tramo(i), tramo(i + 1));
            assert!(ax.hypot(ay) < 15.0, "{trazado}: hueco en {i}");
            let giro = (ax * by - ay * bx).atan2(ax * bx + ay * by).to_degrees();
            assert!(giro.abs() < 40.0, "{trazado}: pico de {giro} en {i}");
        }
        for nombre in [recinto, trazado, &trazado.to_uppercase()] {
            // En el garaje, antes de salir y sin saber dónde está el coche.
            let mut f = en_pista(nombre, largo, &puntos, 0.0);
            f.state.cars[0].in_pits = Reliable(true);
            f.state.cars[0].pose = Unavailable;
            let mut w = widget(&fabrica());
            let m = w.modelo(&f, en(0.0));
            let esperado = ver(&f, &puntos, &fabrica());
            // En `ver` el circuito se llama «Prueba»: aquí se compara lo dibujado.
            assert!(hay(&m) && !hay(&esperado), "{nombre}");
            let geometria = Geometry {
                track_name: nombre,
                ..geometria(&puntos)
            };
            let vm = project_with_geometry(&f, Preferences::default(), Some(&geometria));
            assert_eq!(m["pista"][0].as_f64(), Some(vm.outline[0].x), "{nombre}");
            assert_eq!(m["pista"].as_array().map(Vec::len), Some(2 * n), "{nombre}");
            assert!(hay(
                &w.modelo(&en_pista(nombre, largo, &puntos, 900.0), en(0.1))
            ));
        }
    }
    // Las tildes llegan como llegan.
    let (largo, puntos) = de("Autódromo José Carlos Pace");
    let f = en_pista(
        "Aut\u{fffd}dromo Jos\u{fffd} Carlos Pace",
        largo,
        &puntos,
        0.0,
    );
    assert!(hay(&widget(&fabrica()).modelo(&f, en(0.0))));
}

/// Con el norte arriba, como en cualquier plano: reflejado, el circuito giraría al
/// revés. Casi todos van en el sentido del reloj; estos, no.
#[test]
fn cada_circuito_gira_hacia_donde_gira() {
    let a_izquierdas = ["Enzo", "Pace", "Americas", "COTA", "Daytona", "Laguna"];
    for (_, trazado, largo, puntos) in pistas::todas() {
        let m = widget(&fabrica()).modelo(&en_pista(trazado, largo, &puntos, 0.0), en(0.0));
        let xy: Vec<f64> = m["pista"]
            .as_array()
            .expect("pista")
            .iter()
            .filter_map(Value::as_f64)
            .collect();
        let p = xy.as_chunks::<2>().0;
        // En pantalla la y baja: el área positiva es el sentido del reloj.
        let area: f64 = (0..p.len())
            .map(|i| (p[i], p[(i + 1) % p.len()]))
            .map(|(a, b)| a[0] * b[1] - b[0] * a[1])
            .sum();
        let izquierdas = a_izquierdas.iter().any(|n| trazado.contains(n));
        assert_eq!(area < 0.0, izquierdas, "{trazado}");
    }
}

/// Dos trazados del mismo recinto se distinguen por la longitud, o son el mismo.
#[test]
fn los_trazados_de_un_recinto_no_se_confunden() {
    let todas: Vec<_> = pistas::todas().collect();
    for (i, a) in todas.iter().enumerate() {
        for b in todas[i + 1..].iter().filter(|b| a.0 == b.0) {
            assert!((a.2 - b.2).abs() > 30.0 || a.3 == b.3, "{} y {}", a.1, b.1);
        }
    }
}

/// Otra variante, otra longitud o un coche que va por otro sitio: no se enseña.
#[test]
fn nunca_un_circuito_equivocado() {
    let (largo, monza) = de("Autodromo Nazionale Monza");
    for (nombre, largo) in [
        ("Autodromo Nazionale Monza Junior", largo),
        ("Autodromo Nazionale Monza", largo - 20.0),
        ("Autodromo", largo),
        ("Autodromo Nazionale Monza", f64::NAN),
        ("Silverstone Grand Prix Circuit - ELMS", 5869.2),
        ("Paul Ricard Circuit", 5698.6),
        ("Lusail International Circuit", 5405.4),
        ("", largo),
    ] {
        let m = widget(&fabrica()).modelo(&en_pista(nombre, largo, &monza, 50.0), en(0.0));
        assert!(!hay(&m), "{nombre} {largo}");
    }
    let mut sin = en_pista("Autodromo Nazionale Monza", largo, &monza, 50.0);
    sin.state.session.track_length_m = Unavailable;
    assert!(!hay(&widget(&fabrica()).modelo(&sin, en(0.0))));
    // Mismo nombre y longitud, pero el asfalto es otro: ni un instante en pantalla.
    let (spa, otro) = de("Circuit de Spa-Francorchamps");
    let otro: Puntos = otro
        .iter()
        .map(|p| (p.0 * largo / spa, p.1 * largo / spa))
        .collect();
    let mut w = widget(&fabrica());
    let pista = ("Autodromo Nazionale Monza", largo, &otro[..]);
    for hasta in [1002.0, 1030.0, 1300.0] {
        assert!(!hay(&conducir(&mut *w, pista, (1000.0, hasta), |_, _| {})));
    }
    // Descartado, se aprende como cualquier otro.
    let m = conducir(&mut *w, pista, (1300.0, 2.0 * largo + 60.0), |_, _| {});
    assert!(hay(&m));
}

/// Una foto rara con el coche ya comprobado no apaga el mapa.
#[test]
fn una_foto_rara_no_apaga_el_mapa() {
    let (largo, puntos) = de("Fuji Speedway Classic");
    let mut w = widget(&fabrica());
    let mut f = en_pista("Fuji Speedway", largo, &puntos, 700.0);
    assert!(hay(&w.modelo(&f, en(0.0))));
    f.state.cars[0].lap_distance_m = Reliable(3000.0);
    assert!(hay(&w.modelo(&f, en(0.1))));
    f.state.cars[0].lap_distance_m = Reliable(700.0);
    assert!(hay(&w.modelo(&f, en(5.0))));
}

/// Un circuito que no está sale al acabar la primera vuelta entera, y es el de verdad.
#[test]
fn aprende_el_circuito_que_falta() {
    let medidor = letra();
    let (largo, puntos) = de("Circuit of the Americas");
    let pista = ("Circuito nuevo", largo, &puntos[..]);
    for (language, meta, esta) in [
        (
            Language::Es,
            "Aprendiendo el circuito: da una vuelta completa",
            "Aprendiendo el circuito: sale al acabar esta vuelta",
        ),
        (
            Language::En,
            "Learning the track: drive one full lap",
            "Learning the track: ready when this lap ends",
        ),
    ] {
        let mut w = widget_en(&fabrica(), language);
        let m = conducir(&mut *w, pista, (3000.0, largo - 10.0), |_, _| {});
        assert_eq!(m["pie"], meta);
        assert!(textos(&pintar(&*w, &m, &medidor), &medidor).contains(&meta.to_owned()));
        let m = conducir(
            &mut *w,
            pista,
            (largo - 10.0, 2.0 * largo - 10.0),
            |_, _| {},
        );
        assert!(!hay(&m));
        assert_eq!(m["pie"], esta);
        assert!(textos(&pintar(&*w, &m, &medidor), &medidor).contains(&esta.to_owned()));
        let m = conducir(
            &mut *w,
            pista,
            (2.0 * largo - 10.0, 2.0 * largo + 30.0),
            |_, _| {},
        );
        assert_eq!(
            m["pie"],
            if language == Language::Es {
                "Tú P1"
            } else {
                "You P1"
            }
        );
        // Lo aprendido cae sobre el de verdad: 3 m son menos de medio píxel.
        let mut memoria = pistas::Pistas::default();
        for i in 0..(largo * 1.02) as usize {
            memoria.mirar(
                &en_pista(pista.0, largo, &puntos, largo - 50.0 + i as f64),
                0.0,
            );
        }
        let f = en_pista(pista.0, largo, &puntos, 0.0);
        let aprendido = memoria.mirar(&f, 0.0).0.expect("aprendido");
        assert!(aprendido.len() <= 1024);
        for p in &puntos {
            let cerca = aprendido
                .iter()
                .map(|q| (p.0 - q.0).hypot(p.1 - q.1))
                .fold(f64::MAX, f64::min);
            assert!(cerca < 6.0, "a {cerca} m");
        }
        // Sigue en la sesión siguiente del mismo circuito, y no en otro.
        let mut f = en_pista(pista.0, largo, &puntos, 0.0);
        f.state.session.id.0 += 1;
        assert!(hay(&w.modelo(&f, en(0.0))));
        f.state.session.track_name = Reliable("Otro".into());
        assert!(!hay(&w.modelo(&f, en(0.0))));
    }
}

/// Qué pasa, si la vuelta vale y qué cambia en la foto según los metros.
type Caso<'a> = (&'a str, bool, &'a dyn Fn(&mut Snapshot, f64));

/// Boxes, teletransportes, atajos, sesión nueva o marcha atrás: esa vuelta no vale. La
/// pausa no la estropea.
#[test]
fn una_vuelta_rota_no_da_trazado() {
    let (largo, puntos) = de("Circuit de Barcelona");
    let pista = ("Circuito nuevo", largo, &puntos[..]);
    let medio = 1.5 * largo;
    let casos: [Caso<'_>; 8] = [
        ("limpia", true, &|_, _| {}),
        ("pausa", true, &|f, d| {
            if (medio..medio + 60.0).contains(&d) {
                f.state.source_state = SourceState::Paused;
            }
        }),
        ("boxes", false, &|f, d| {
            if d > medio && d < medio + 200.0 {
                f.state.cars[0].in_pits = Reliable(true);
            }
        }),
        ("teletransporte", false, &|f, d| {
            if d > medio && d < medio + 4.0 {
                f.state.cars[0].pose = Reliable(Pose::default());
            }
        }),
        ("atajo", false, &|f, d| {
            // Dos trozos de pista que se tocan: la distancia salta y el sitio no.
            if d > medio {
                f.state.cars[0].lap_distance_m = Reliable((d + 200.0) % largo);
            }
        }),
        ("sesión nueva", false, &|f, d| {
            f.state.session.id.0 = u64::from(d > medio);
        }),
        ("marcha atrás", false, &|f, d| {
            if (medio..medio + 60.0).contains(&d) {
                f.state.cars[0].lap_distance_m = Reliable(d % largo - 100.0);
            }
        }),
        ("sin datos del coche", false, &|f, _| {
            f.state.cars[0].in_pits = Unavailable;
        }),
    ];
    for (que, vale, cambio) in casos {
        let mut w = widget(&fabrica());
        let m = conducir(&mut *w, pista, (largo - 100.0, 2.0 * largo + 40.0), cambio);
        assert_eq!(hay(&m), vale, "{que}");
        // Después, dando vueltas limpias, sí.
        if que != "sin datos del coche" {
            let m = conducir(
                &mut *w,
                pista,
                (2.0 * largo + 40.0, 4.0 * largo + 60.0),
                |f, _| f.state.session.id.0 = u64::from(que == "sesión nueva"),
            );
            assert!(hay(&m), "{que}, la siguiente");
        }
    }
}

/// Con el circuito más largo, cien coches y comprobando el sitio, dentro del tope de
/// siempre; y el fotograma en que cambia de circuito, dentro del peor permitido.
#[test]
fn los_circuitos_de_verdad_a_tiempo() {
    let medidor = letra();
    let dos = ["Circuit de la Sarthe", "Circuit de la Sarthe Mulsanne"].map(|p| (p, de(p)));
    exigir_tope("mapa de verdad", (0.5, 2.0), || {
        let mut w = widget(&fabrica());
        let mut e = escena(&*w);
        let mut ms = Vec::new();
        for i in 0..900_u32 {
            // Cada segundo cambia de circuito: treinta cargas en la medida.
            let (nombre, (largo, puntos)) = &dos[(i / 30 % 2) as usize];
            let mut f = foto(100, puntos, i as usize * 9);
            f.state.cars[0] = en_pista(nombre, *largo, puntos, f64::from(i) * 3.0)
                .state
                .cars
                .remove(0);
            f.state.session.track_name = Reliable((*nombre).into());
            f.state.session.track_length_m = Reliable(*largo);
            let f = Arc::new(f);
            let reloj = std::time::Instant::now();
            let m = w.modelo(&f, en(f64::from(i) / 30.0));
            e.actualizar(&m, Instante(f64::from(i)), &medidor)
                .expect("escena");
            ms.push(reloj.elapsed().as_secs_f64() * 1000.0);
            assert!(hay(&m));
        }
        ms.split_off(30)
    });
}

/// Todos los circuitos, con coches encima, para mirarlos.
#[test]
fn circuitos_fuera_de_la_referencia_en_png() {
    let mut fotos = Vec::new();
    for (i, (_, trazado, largo, puntos)) in pistas::todas().enumerate() {
        let mut f = foto(20, &puntos, 0);
        f.state.session.track_name = Reliable(trazado.into());
        f.state.session.track_length_m = Reliable(largo);
        f.state.cars[0] = en_pista(trazado, largo, &puntos, 150.0)
            .state
            .cars
            .remove(0);
        let mut w = widget(&fabrica());
        let m = w.modelo(&f, en(0.0));
        fotos.push((format!("circuito-{i:02}"), w, m, 1.0));
    }
    guardar_otras(&fotos);
}
