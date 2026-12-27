//! Una prueba por ajuste, los cortes de la traza, la pausa y lo que cuesta.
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
use vantare_domain::Quality::{self, Reliable, Unavailable};
use vantare_domain::format::Language;
use vantare_domain::{CarId, Player, SessionId, Snapshot, SourceState, Telemetry};

use super::*;
use crate::escena::capas::{Dibujo, Instante, Lote, Operacion};
use crate::escena::trazos::{Falta, Recorrido};
use crate::escena::{Escena, Medidor};
use crate::plataforma::{CapturaSoftware, Fuentes, Texto};
use crate::widgets::pruebas::{exigir_tope, largo};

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

fn widget_en(ajustes: &input_telemetry::Settings, language: Language) -> Box<dyn Widget> {
    let mut w = (DEFINICION.nuevo)();
    w.ajustar(&Settings::InputTelemetry(ajustes.clone()), idioma(language));
    w
}

fn widget(ajustes: &input_telemetry::Settings) -> Box<dyn Widget> {
    widget_en(ajustes, Language::Es)
}

fn fabrica() -> input_telemetry::Settings {
    input_telemetry::Settings::default()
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
    let (Some("input-telemetry"), Some(_), Some(carpeta)) =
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
    assert_eq!(w.tamano().1, 84.0 + 22.0);
}

/// La foto `i`, a 60 por segundo, con los pedales moviéndose siempre.
fn rodando(i: u32) -> Snapshot {
    let t = f64::from(i) / 60.0;
    let onda = |f: f64| Reliable((t * f).sin() * 0.5 + 0.5);
    let mut f = foto(i, [onda(1.3), onda(2.1), onda(3.7)]);
    if let Some(p) = &mut f.state.player {
        p.telemetry.engine_speed_rad_s = Reliable(500.0 + 300.0 * t.sin());
        p.telemetry.speed_mps = Reliable(50.0 + 20.0 * t.cos());
    }
    f
}

/// Embrague, freno y gas.
fn foto(i: u32, [clutch, brake, throttle]: [Quality<f64>; 3]) -> Snapshot {
    let mut f = Snapshot {
        epoch: 1,
        sequence: u64::from(i) + 1,
        ..Snapshot::default()
    };
    f.origin.received_at = Duration::from_secs_f64(f64::from(i) / 60.0);
    f.state.source_state = SourceState::Live;
    f.state.session.id = SessionId(1);
    f.state.player = Some(Player {
        car: CarId(1),
        telemetry: Telemetry {
            clutch,
            brake,
            throttle,
            gear: Reliable(4),
            speed_mps: Reliable(50.0),
            engine_speed_rad_s: Reliable(700.0),
            ..Telemetry::default()
        },
        ..Player::default()
    });
    f
}

fn quieta(i: u32) -> Snapshot {
    foto(i, [Reliable(0.1), Reliable(0.2), Reliable(0.5)])
}

/// Las filas `[t, embrague, freno, gas]` de la historia.
fn filas(m: &Value) -> Vec<[Option<f64>; 4]> {
    m["historia"]
        .as_array()
        .expect("historia")
        .chunks(4)
        .map(|f| std::array::from_fn(|i| f[i].as_f64()))
        .collect()
}

fn alto(m: &Value, pedal: &str) -> f64 {
    m[format!("{pedal}_largo")].as_f64().expect("largo")
}

// ------------------------------------------------------------------- ajustes

/// `historySeconds`: de 1 a 8, y lo que cabe en la traza.
#[test]
fn ajuste_segundos() {
    let medidor = letra();
    assert_eq!(
        serde_json::from_str::<input_telemetry::Settings>("{}").expect("ajustes antiguos"),
        fabrica()
    );
    for (pide, da) in [(0, 1), (1, 1), (6, 6), (8, 8), (200, 8)] {
        let mut w = widget(&input_telemetry::Settings {
            history_seconds: pide,
            ..fabrica()
        });
        let mut m = Value::Null;
        for i in 0..600 {
            m = w.modelo(&quieta(i), en(f64::from(i) / 60.0));
        }
        let f = filas(&m);
        let dura = f[f.len() - 1][0].expect("t") - f[0][0].expect("t");
        assert!(dura <= da.into() && dura > f64::from(da) - 0.05, "{dura}");
        assert!(textos(&pintar(&*w, &m, &medidor), &medidor).contains(&format!("{da} s")));
    }
}

/// Acortar la ventana en marcha no deja muestras de más.
#[test]
fn acortar_la_ventana_en_marcha() {
    let mut w = widget(&fabrica());
    for i in 0..300 {
        w.modelo(&quieta(i), en(0.0));
    }
    let corta = input_telemetry::Settings {
        history_seconds: 1,
        ..fabrica()
    };
    w.ajustar(&Settings::InputTelemetry(corta), Preferences::default());
    let f = filas(&w.modelo(&quieta(299), en(0.0)));
    assert!(f[f.len() - 1][0].expect("t") - f[0][0].expect("t") <= 1.0);
}

/// `showClutch`: con él, tres barras y tres líneas; sin el dato, dos, como hoy.
#[test]
fn ajuste_embrague() {
    let con = input_telemetry::Settings {
        show_clutch: true,
        ..fabrica()
    };
    let sin_dato = foto(0, [Unavailable, Reliable(0.2), Reliable(0.5)]);
    for (ajustes, f, sale) in [
        (&fabrica(), quieta(0), false),
        (&con, quieta(0), true),
        (&con, sin_dato, false),
    ] {
        let m = widget(ajustes).modelo(&f, en(0.0));
        assert_eq!(m["con_embrague"], sale);
        assert_eq!(filas(&m)[1][1].is_some(), sale);
        assert_eq!(alto(&m, "embrague") > 0.0, sale);
    }
}

// --------------------------------------------------------------------- traza

/// Medio segundo de silencio o un pedal que falta dejan hueco; una foto perdida, no.
#[test]
fn un_corte_deja_hueco() {
    for (nombre, siguiente) in [("foto perdida", 12), ("silencio", 60)] {
        let mut w = widget(&fabrica());
        for i in 0..10 {
            w.modelo(&quieta(i), en(0.0));
        }
        let mut f = quieta(siguiente);
        if nombre == "silencio" {
            f.sequence = 11;
        }
        let f = filas(&w.modelo(&f, en(0.0)));
        let [.., antes, corte, despues] = f[..] else {
            panic!("{nombre}: {f:?}")
        };
        assert!(antes[3].is_some() && despues[3].is_some(), "{nombre}");
        let hueco = corte == [despues[0], None, None, None];
        assert_eq!(hueco, nombre != "foto perdida", "{nombre}");
    }
    // Solo se corta el pedal que falta, y nunca se dibuja como cero.
    let mut w = widget(&fabrica());
    for i in 0..10 {
        w.modelo(&quieta(i), en(0.0));
    }
    let sin_freno = foto(10, [Reliable(0.1), Unavailable, Reliable(0.5)]);
    let m = w.modelo(&sin_freno, en(0.0));
    let f = filas(&m);
    assert_eq!(f[f.len() - 1][2..], [None, Some(50.0)]);
    let f = filas(&w.modelo(&quieta(12), en(0.1)));
    assert!(f.iter().all(|f| f[2] != Some(0.0)));
}

/// Otra sesión, otro coche o el tiempo hacia atrás empiezan de cero.
#[test]
fn otra_carrera_no_hereda_la_traza() {
    let cambios: [fn(&mut Snapshot); 4] = [
        |f| f.epoch = 2,
        |f| f.state.session.id = SessionId(2),
        |f| f.state.player.as_mut().expect("jugador").car = CarId(2),
        |f| f.origin.received_at = Duration::ZERO,
    ];
    for cambio in cambios {
        let mut w = widget(&fabrica());
        for i in 0..50 {
            w.modelo(&rodando(i), en(0.0));
        }
        let mut f = quieta(50);
        cambio(&mut f);
        let m = w.modelo(&f, en(0.0));
        // Una muestra, con el corte de delante.
        assert_eq!((filas(&m).len(), &m["ahora"]), (2, &json!(0.0)));
    }
}

/// Avanzar solo pinta unas columnas: nunca toda la traza.
#[test]
fn solo_se_pinta_lo_nuevo() {
    let medidor = letra();
    let mut w = widget(&fabrica());
    let mut e = escena(&*w);
    let mut anillo = Anillo::default();
    for i in 0..900 {
        let m = w.modelo(&rodando(i), en(f64::from(i) / 60.0));
        let lote = e
            .actualizar(&m, Instante(f64::from(i) / 60.0), &medidor)
            .expect("escena");
        let (columnas, entera) = anillo.pasar(&lote);
        assert!(i < 2 || !entera && columnas <= 16, "foto {i}: {columnas}");
    }
}

// --------------------------------------------------------------------- datos

#[test]
fn lo_que_falta_se_ensena_como_falta() {
    let medidor = letra();
    let mut f = foto(0, [Unavailable, Unavailable, Unavailable]);
    if let Some(p) = &mut f.state.player {
        p.telemetry = Telemetry::default();
    }
    for (language, dice) in [(Language::Es, "SIN DATOS"), (Language::En, "NO DATA")] {
        let mut w = widget_en(&fabrica(), language);
        let m = w.modelo(&f, en(0.0));
        assert_eq!(m["aviso"], dice);
        assert_eq!((&m["marcha"], &m["velocidad"]), (&json!("—"), &json!("—")));
        assert_eq!(m["revoluciones"], "— rpm");
        assert_eq!((alto(&m, "gas"), &m["punto_opacidad"]), (0.0, &json!(0.0)));
        assert_eq!(filas(&m), [] as [[Option<f64>; 4]; 0]);
        textos(&pintar(&*w, &m, &medidor), &medidor);
    }
}

/// Una barra tarda 80 ms en llegar, en línea recta: la mueve la compositora.
#[test]
fn las_barras_se_mueven_y_se_paran() {
    let medidor = letra();
    let gas = |i, v| foto(i, [Unavailable, Reliable(0.0), Reliable(v)]);
    let mut w = widget(&fabrica());
    let mut e = escena(&*w);
    let m = w.modelo(&gas(0, 1.0), en(0.0));
    e.actualizar(&m, Instante(0.0), &medidor).expect("primera");
    let m = w.modelo(&gas(1, 0.5), en(1.0));
    let lote = e.actualizar(&m, Instante(1.0), &medidor).expect("baja");
    let curva = largo(&lote).expect("se anima");
    assert!((curva.fin - 0.08).abs() < 1e-6 && (curva.final_ - 32.0).abs() < 1e-3);
    let recta = curva.tramos.iter().all(|t| t.c.abs() + t.d.abs() < 1e-6);
    assert!(recta && curva.tramos.len() == 1);
}

// --------------------------------------------------------------------- pausa

#[test]
fn la_pausa_congela_y_al_volver_hay_hueco() {
    let mut w = widget(&fabrica());
    let mut viva = Value::Null;
    for i in 0..60 {
        viva = w.modelo(&quieta(i), en(f64::from(i) / 60.0));
    }
    let mut pausa = con_estado(&foto(60, [Unavailable; 3]), SourceState::Paused);
    for i in 60..120 {
        pausa.sequence = i + 1;
        let mut m = w.modelo(&pausa, en(1.0));
        assert_eq!(m["pausa_texto"], "EN PAUSA");
        (m["pausa"], m["pausa_texto"]) = (json!(false), json!(""));
        assert_eq!(m, viva);
    }
    let f = filas(&w.modelo(&quieta(120), en(2.0)));
    assert_eq!(f[f.len() - 2][1..], [None; 3]);
    // Abierto ya en pausa: lo que trae la foto.
    let m = widget(&fabrica()).modelo(&con_estado(&quieta(0), SourceState::Paused), en(0.0));
    assert_eq!((alto(&m, "gas"), filas(&m).len()), (32.0, 2));
}

// --------------------------------------------------------------- lo que cuesta

const PEOR: input_telemetry::Settings = input_telemetry::Settings {
    history_seconds: 8,
    show_clutch: true,
};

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
fn rodar(ajustes: &input_telemetry::Settings, n: u32, minutos: bool) -> Vec<f64> {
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
    exigir_tope("telemetría", (0.3, 2.0), || rodar(&PEOR, 3600, false));
}

/// Suelta: `cargo test --release --lib telemetria_diez -- --ignored --nocapture`.
#[test]
#[ignore = "diez minutos de fotos: mide la memoria y tiene que ir sola"]
fn telemetria_diez_minutos_de_fotos() {
    exigir_tope("telemetría, diez minutos", (0.3, 5.0), || {
        rodar(&PEOR, 36_000, true)
    });
}

#[test]
fn otras_que_no_estan_en_la_referencia_en_png() {
    let mut fotos = Vec::new();
    for (nombre, language, zoom, estado) in [
        ("corte-es", Language::Es, 1.0, SourceState::Live),
        ("corte-en-150", Language::En, 1.5, SourceState::Live),
        ("pausa", Language::Es, 1.0, SourceState::Paused),
        ("antiguos", Language::Es, 1.0, SourceState::Stale),
        ("perdido", Language::Es, 1.0, SourceState::Lost),
    ] {
        let mut w = widget_en(&PEOR, language);
        let momento = |t| Momento { zoom, ..en(t) };
        for i in (0..200).chain(260..400) {
            w.modelo(&rodando(i), momento(0.0));
        }
        let ultima = con_estado(&rodando(400), estado);
        w.modelo(&ultima, momento(1.0));
        let m = w.modelo(&ultima, momento(2.0));
        fotos.push((nombre, w, m, zoom));
    }
    let w = widget(&fabrica());
    let m = w.sin_datos("Inicia sesión en Vantare para ver tus overlays");
    fotos.push(("sin-acceso", w, m, 1.0));
    guardar_otras(&fotos);
}
