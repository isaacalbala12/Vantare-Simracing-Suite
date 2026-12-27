//! Una prueba por ajuste, los cortes, las dos formas de la traza, la pausa y el coste.
//! Lo que se exige a todos los widgets está en `widgets/pruebas`.
#![allow(
    clippy::cast_possible_truncation,
    clippy::cast_precision_loss,
    clippy::cast_sign_loss,
    clippy::many_single_char_names,
    clippy::single_match_else
)]
use std::sync::Arc;

use std::time::Duration;

use serde_json::json;
use vantare_domain::Quality::{Reliable, Unavailable};
use vantare_domain::format::Language;
use vantare_domain::{Car, CarId, Class, ClassId, Player, SessionId, Snapshot, SourceState};

use super::*;
use crate::escena::capas::{Dibujo, Instante, Lote, Operacion};
use crate::escena::trazos::{Falta, Recorrido};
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

fn widget_en(ajustes: &delta_trace::Settings, language: Language) -> Box<dyn Widget> {
    let mut w = (DEFINICION.nuevo)();
    w.ajustar(&Settings::DeltaTrace(ajustes.clone()), idioma(language));
    w
}

fn widget(ajustes: &delta_trace::Settings) -> Box<dyn Widget> {
    widget_en(ajustes, Language::Es)
}

fn fabrica() -> delta_trace::Settings {
    delta_trace::Settings::default()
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
fn guardar_otras(fotos: &[(&str, Box<dyn Widget>, Value, f32)]) {
    let Ok(pedido) = std::env::var("VANTARE_FOTOS_WIDGET") else {
        return;
    };
    let mut partes = pedido.splitn(3, '=');
    let (Some("delta-trace"), Some(_), Some(carpeta)) =
        (partes.next(), partes.next(), partes.next())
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
    assert_eq!(w.tamano().1, 192.0 + 22.0);
}

/// La foto `i`, a 60 por segundo: vuelta de 100 s, 100 coches, delta cambiando.
fn rodando(i: u32) -> Snapshot {
    let t = f64::from(i) / 60.0;
    let mut f = foto(i, Some(t), 0.3 * (t * 0.7).sin());
    f.state.cars.extend((2..=100).map(|n| {
        let mut c = coche(n);
        c.class_position = Reliable(n);
        c.driver.name = "Nombre Larguísimo de Piloto".into();
        c
    }));
    f
}

fn coche(id: u32) -> Car {
    Car {
        id: CarId(id),
        class: Some(Class {
            id: ClassId(1),
            name: "HYPERCAR".into(),
        }),
        class_position: Reliable(id),
        best_lap_s: Reliable(100.0 + f64::from(id)),
        best_sectors_s: vec![Reliable(30.0), Reliable(35.0), Reliable(36.0)],
        ..Car::default()
    }
}

/// Con segundos de carrera, la distancia de una vuelta de 100 s; sin ellos, nada.
fn foto(i: u32, corre: Option<f64>, delta: f64) -> Snapshot {
    let mut f = Snapshot {
        epoch: 1,
        sequence: u64::from(i) + 1,
        ..Snapshot::default()
    };
    f.origin.received_at = Duration::from_secs_f64(f64::from(i) / 60.0);
    f.state.source_state = SourceState::Live;
    f.state.session.id = SessionId(1);
    f.state.session.track_length_m = Reliable(5000.0);
    f.state.player = Some(Player {
        car: CarId(1),
        delta_best_s: Reliable(delta),
        delta_optimal_s: Reliable(delta + 0.1),
        delta_leader_s: Reliable(delta - 0.1),
        ..Player::default()
    });
    let mut yo = coche(1);
    yo.laps = Reliable(3);
    if let Some(t) = corre {
        yo.laps = Reliable(3 + (t / 100.0) as u32);
        yo.lap_distance_m = Reliable(t % 100.0 * 50.0);
    }
    yo.current_sectors_s = vec![Reliable(29.5), Reliable(35.25), Unavailable];
    f.state.cars = vec![yo];
    f
}

fn anulada(mut f: Snapshot) -> Snapshot {
    f.state.player.as_mut().expect("jugador").lap_invalid = Reliable(true);
    f
}

/// Las filas `[t, buena, anulada]` de una traza.
fn filas(m: &Value, cual: &str) -> Vec<[Option<f64>; 3]> {
    m[cual]
        .as_array()
        .expect("traza")
        .chunks(3)
        .map(|f| std::array::from_fn(|i| f[i].as_f64()))
        .collect()
}

// ------------------------------------------------------------------- ajustes

/// `reference`: cada una con su nombre, su vuelta y su delta. Otra, la mejor.
#[test]
fn ajuste_referencia() {
    let medidor = letra();
    assert_eq!(
        serde_json::from_str::<delta_trace::Settings>("{}").expect("ajustes antiguos"),
        fabrica()
    );
    for (pide, cabecera, valor) in [
        (
            "best",
            "HISTORIAL DE DELTA · VS TU MEJOR 1:41.000",
            "+0.200",
        ),
        (
            "no-existe",
            "HISTORIAL DE DELTA · VS TU MEJOR 1:41.000",
            "+0.200",
        ),
        (
            "optimal",
            "HISTORIAL DE DELTA · VS ÓPTIMA 1:41.000",
            "+0.300",
        ),
        (
            "leader",
            "HISTORIAL DE DELTA · VS LÍDER DE CLASE 1:41.000",
            "+0.100",
        ),
    ] {
        let mut w = widget(&delta_trace::Settings {
            reference: pide.into(),
            ..fabrica()
        });
        let m = w.modelo(&foto(0, Some(30.0), 0.2), en(0.0));
        assert_eq!(
            (&m["cabecera"], &m["valor"]),
            (&json!(cabecera), &json!(valor))
        );
        textos(&pintar(&*w, &m, &medidor), &medidor);
    }
}

/// `windowSeconds`: los segundos que se ven cuando no hay distancia de vuelta.
#[test]
fn ajuste_ventana() {
    for (pide, da) in [
        (0.0, 1.0),
        (1.0, 1.0),
        (4.0, 4.0),
        (8.0, 8.0),
        (f64::NAN, 4.0),
    ] {
        let mut w = widget(&delta_trace::Settings {
            window_seconds: pide,
            ..fabrica()
        });
        let mut m = Value::Null;
        for i in 0..600 {
            m = w.modelo(&foto(i, None, 0.2), en(0.0));
        }
        let f = filas(&m, "reciente");
        let dura = f[f.len() - 1][0].expect("t") - f[0][0].expect("t");
        assert!(dura <= da && dura > da - 0.1, "{pide}: {dura}");
        assert_eq!(m["vuelta"], json!([]));
    }
}

/// `showSectors` y `showTrackMap` no cambian nada, como en el programa actual.
#[test]
fn ajustes_sin_efecto() {
    let f = foto(0, Some(30.0), 0.2);
    let base = widget(&fabrica()).modelo(&f, en(0.0));
    for (show_sectors, show_track_map) in [(false, true), (true, false), (false, false)] {
        let mut w = widget(&delta_trace::Settings {
            show_sectors,
            show_track_map,
            ..fabrica()
        });
        assert_eq!(w.modelo(&f, en(0.0)), base);
    }
}

// --------------------------------------------------------------------- traza

/// La vuelta va creciendo; al cruzar la meta pasa a ser la anterior.
#[test]
fn la_vuelta_crece_y_pasa_a_ser_la_anterior() {
    let mut w = widget(&fabrica());
    let m = (0..5990).fold(Value::Null, |_, i| w.modelo(&rodando(i), en(0.0)));
    let f = filas(&m, "vuelta");
    assert!(
        f.len() > 900 && f.iter().all(|f| f[2].is_none()),
        "{}",
        f.len()
    );
    assert_eq!((&m["previa"], &m["con_cursor"]), (&json!([]), &json!(1.0)));
    let m = (5990..6100).fold(Value::Null, |_, i| w.modelo(&rodando(i), en(0.0)));
    assert!(filas(&m, "vuelta").len() < 30);
    assert!(m["previa"].as_array().expect("previa").len() > 1800);
}

/// Un silencio o un delta que falta dejan hueco en las dos; una foto perdida, no.
#[test]
fn un_corte_deja_hueco() {
    for corre in [Some(0.2), None] {
        let cual = if corre.is_some() {
            "vuelta"
        } else {
            "reciente"
        };
        for nombre in ["foto perdida", "silencio", "sin delta"] {
            let mut w = widget(&fabrica());
            let dame = |i: u32| foto(i, corre.map(|v| f64::from(i) * v), 0.2);
            for i in 0..12 {
                w.modelo(&dame(i), en(0.0));
            }
            let mut f = dame(if nombre == "silencio" { 60 } else { 15 });
            if nombre == "silencio" {
                f.sequence = 13;
            }
            if nombre == "sin delta" {
                let mut sin = dame(12);
                sin.state.player.as_mut().expect("jugador").delta_best_s = Unavailable;
                let m = w.modelo(&sin, en(0.0));
                assert_eq!(m["valor"], "—");
                f.sequence = 14;
            }
            let f = filas(&w.modelo(&f, en(0.0)), cual);
            let ultima = f[f.len() - 1];
            assert!(ultima[1].is_some(), "{cual}, {nombre}: {f:?}");
            let corte = f[f.len() - 2] == [ultima[0], None, None];
            assert_eq!(corte, nombre != "foto perdida", "{cual}, {nombre}: {f:?}");
        }
    }
}

/// Una vuelta anulada va en gris y a rayas, y el número también en gris.
#[test]
fn la_vuelta_anulada_va_a_rayas() {
    let mut w = widget(&fabrica());
    let mut m = Value::Null;
    for i in 0..10 {
        m = w.modelo(&anulada(foto(i, Some(f64::from(i) * 0.2), -0.2)), en(0.0));
    }
    assert_eq!(m["valor_tono"], "nula");
    let f = filas(&m, "vuelta");
    assert!(f.iter().all(|f| f[1].is_none()));
    // Diez puntos, nueve tramos: el corte del principio y los tres del medio.
    assert_eq!(f.iter().filter(|f| f[2].is_none()).count(), 4);
}

/// Más de medio segundo se queda en el borde; ganar es verde y perder, rojo.
#[test]
fn colores_y_topes() {
    for (delta, tono, y) in [
        (-0.2, "gana", 110.0),
        (0.0, "pierde", 88.0),
        (3.0, "pierde", 34.0),
    ] {
        let m = widget(&fabrica()).modelo(&foto(0, Some(50.0), delta), en(0.0));
        assert_eq!((&m["valor_tono"], &m["punto_y"]), (&json!(tono), &json!(y)));
        assert_eq!(
            (&m["cursor_x"], &m["punto_x"]),
            (&json!(380.0), &json!(376.0))
        );
    }
    let m = widget(&fabrica()).modelo(&foto(0, Some(50.0), 0.1), en(0.0));
    let sectores = [&m["sector_1"], &m["sector_2"], &m["sector_3"]];
    assert_eq!(sectores, ["gana", "pierde", "pendiente"]);
    assert_eq!(
        (&m["sector_1_texto"], &m["sector_3_texto"]),
        (&json!("-0.500"), &json!("—"))
    );
}

/// Una vez llena, la ventana avanza: no se vuelve a pintar entera.
#[test]
fn solo_se_pinta_lo_nuevo() {
    let medidor = letra();
    for corre in [true, false] {
        let mut w = widget(&fabrica());
        let mut e = escena(&*w);
        let mut anillo = Anillo::default();
        for i in 0..900 {
            let t = f64::from(i) / 60.0;
            let m = w.modelo(&foto(i, corre.then_some(t), 0.3 * t.sin()), en(t));
            let lote = e.actualizar(&m, Instante(t), &medidor).expect("escena");
            let (columnas, entera) = anillo.pasar(&lote);
            // Sin distancia, hasta llenar los 4 s se estira, como hoy.
            let toca = if corre { i < 60 } else { i < 260 };
            // La vuelta no avanza: va del último punto al borde derecho.
            assert!(
                toca || !entera && (corre || columnas <= 24),
                "foto {i}: {columnas}"
            );
        }
    }
}

// --------------------------------------------------------------------- pausa

#[test]
fn la_pausa_congela_lo_ultimo() {
    let mut w = widget(&fabrica());
    let mut viva = Value::Null;
    for i in 0..60 {
        viva = w.modelo(&rodando(i), en(0.0));
    }
    let mut otra = foto(60, None, 0.0);
    otra.state.player.as_mut().expect("jugador").delta_best_s = Unavailable;
    let pausa = con_estado(&otra, SourceState::Paused);
    let mut m = w.modelo(&pausa, en(0.1));
    assert_eq!(m["pausa_texto"], "EN PAUSA");
    (m["pausa"], m["pausa_texto"]) = (json!(false), json!(""));
    assert_eq!(m, viva);
    w.ajustar(&Settings::DeltaTrace(fabrica()), idioma(Language::En));
    let m = w.modelo(&pausa, en(0.2));
    assert_eq!(m["cabecera"], "DELTA HISTORY · VS YOUR BEST 1:41.000");
    // Abierto ya en pausa: lo que trae la foto.
    let f = con_estado(&foto(0, Some(50.0), 0.1), SourceState::Paused);
    let m = widget(&fabrica()).modelo(&f, en(0.0));
    assert_eq!(
        (&m["valor"], &m["con_punto"]),
        (&json!("+0.100"), &json!(1.0))
    );
}

// --------------------------------------------------------------- lo que cuesta

/// Memoria privada del proceso, en bytes.
fn memoria() -> usize {
    use windows::Win32::System::{
        ProcessStatus::{K32GetProcessMemoryInfo, PROCESS_MEMORY_COUNTERS_EX},
        Threading::GetCurrentProcess,
    };
    let mut m = PROCESS_MEMORY_COUNTERS_EX::default();
    let tamano = std::mem::size_of::<PROCESS_MEMORY_COUNTERS_EX>() as u32;
    // SAFETY: pseudo-handle del proceso propio y salida local del tamaño declarado.
    unsafe { K32GetProcessMemoryInfo(GetCurrentProcess(), (&raw mut m).cast(), tamano) }
        .ok()
        .expect("memoria");
    m.PrivateUsage
}

/// Lo mismo que hace la plataforma para saber qué columnas pintar.
#[derive(Default)]
struct Anillo(std::collections::HashMap<u64, Recorrido>);

impl Anillo {
    /// Columnas que pintan las trazas de este lote, y si alguna se rehace entera.
    fn pasar(&mut self, lote: &Lote) -> (i64, bool) {
        let (mut columnas, mut entera) = (0, false);
        for o in &lote.operaciones {
            let Operacion::Pintar { id, dibujos } = o else {
                continue;
            };
            let [Dibujo::Traza { rect, traza }] = &dibujos[..] else {
                continue;
            };
            let ancho = rect.ancho.ceil() as i64;
            let falta = match self.0.get_mut(&u64::from(id.0)) {
                Some(r) => r.avanzar(traza.clone()),
                None => {
                    let r = Recorrido::nuevo(
                        traza.clone(),
                        ancho,
                        rect.alto,
                        f64::from(rect.ancho),
                        1.0,
                    );
                    self.0.insert(u64::from(id.0), r);
                    Falta::Todo
                }
            };
            match falta {
                Falta::Todo => {
                    columnas += ancho;
                    entera |= !traza.muestras.is_empty();
                }
                Falta::Columnas(a, b) => columnas += b - a,
            }
        }
        (columnas, entera)
    }
}

/// `n` fotos a 60 por segundo: lo que tarda cada una (modelo y escena), las
/// operaciones y las columnas de traza. Dice también cómo queda la memoria.
fn rodar(ajustes: &delta_trace::Settings, n: u32, minutos: bool) -> Vec<f64> {
    let medidor = letra();
    let mut w = widget(ajustes);
    let mut e = escena(&*w);
    let mut anillo = Anillo::default();
    // Con su sitio desde el principio: si creciera, parecería memoria del motor.
    let (mut ms, mut ops, mut cols, mut enteras) = (vec![0.0; n as usize], 0, 0, 0);
    let mut marcas = Vec::new();
    for i in 0..n {
        let f = Arc::new(rodando(i));
        let t = f64::from(i) / 60.0;
        let reloj = std::time::Instant::now();
        let m = w.modelo(&f, en(t));
        let lote = e.actualizar(&m, Instante(t), &medidor).expect("escena");
        ms[i as usize] = reloj.elapsed().as_secs_f64() * 1000.0;
        let (c, entera) = anillo.pasar(&lote);
        if i > 0 {
            ops += lote.operaciones.len();
            cols += c;
            enteras += u32::from(entera);
        }
        if minutos && i % 7200 == 7199 {
            marcas.push(memoria());
        }
    }
    let por = |v: f64| v / f64::from(n - 1);
    println!(
        "{n} fotos: {:.1} operaciones y {:.1} columnas de traza por foto; {enteras} veces entera",
        por(ops as f64),
        por(cols as f64),
    );
    if let (Some(primera), Some(ultima)) = (marcas.first(), marcas.last()) {
        println!("memoria cada dos minutos: {marcas:?}");
        assert!(*ultima <= primera + 2 * 1_048_576, "crece: {marcas:?}");
    }
    ms.split_off(60)
}

/// Un minuto a 60 por segundo.
#[test]
fn a_60_por_segundo_a_tiempo() {
    exigir_tope("historial", (0.3, 2.0), || rodar(&fabrica(), 3600, false));
}

/// Suelta: `cargo test --release --lib historial_diez -- --ignored --nocapture`.
#[test]
#[ignore = "diez minutos de fotos: mide la memoria y tiene que ir sola"]
fn historial_diez_minutos_de_fotos() {
    exigir_tope("historial, diez minutos", (0.3, 5.0), || {
        rodar(&fabrica(), 36_000, true)
    });
}

#[test]
fn otras_que_no_estan_en_la_referencia_en_png() {
    let mut fotos = Vec::new();
    for (nombre, language, zoom, estado, corre, nula) in [
        (
            "vuelta-en-150",
            Language::En,
            1.5,
            SourceState::Live,
            true,
            false,
        ),
        ("corte", Language::Es, 1.0, SourceState::Live, true, false),
        ("anulada", Language::Es, 1.0, SourceState::Live, true, true),
        (
            "reciente-corte",
            Language::Es,
            1.0,
            SourceState::Live,
            false,
            false,
        ),
        (
            "reciente-anulada",
            Language::Es,
            1.0,
            SourceState::Live,
            false,
            true,
        ),
        ("pausa", Language::Es, 1.0, SourceState::Paused, true, false),
        (
            "antiguos",
            Language::Es,
            1.0,
            SourceState::Stale,
            true,
            false,
        ),
        ("perdido", Language::Es, 1.0, SourceState::Lost, true, false),
    ] {
        let mut w = widget_en(&fabrica(), language);
        let momento = Momento { zoom, ..en(0.0) };
        let dame = |i: u32| {
            let t = f64::from(i) / 60.0;
            let f = foto(i, corre.then_some(t * 10.0), 0.4 * (t * 1.5).sin());
            if nula { anulada(f) } else { f }
        };
        for i in (0..700).chain(740..1000) {
            w.modelo(&dame(i), momento);
        }
        let m = w.modelo(&con_estado(&dame(1000), estado), momento);
        fotos.push((nombre, w, m, zoom));
    }
    let w = widget(&fabrica());
    let m = w.sin_datos("Inicia sesión en Vantare para ver tus overlays");
    fotos.push(("sin-acceso", w, m, 1.0));
    guardar_otras(&fotos);
}
