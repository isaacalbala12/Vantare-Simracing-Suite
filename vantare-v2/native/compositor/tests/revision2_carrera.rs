//! Segunda revisión independiente (#3048): lo que ve el piloto en una carrera
//! larga, comparado con el Relative actual. Sin ventanas ni gráfica.
#![cfg(windows)]
#![allow(clippy::cast_precision_loss, clippy::cast_lossless)]

use std::time::Instant as Reloj;

use serde_json::Value;
use vantare_compositor::datos::fuente;
use vantare_compositor::datos::modelo::{Ajustes, Memoria, modelo, tablero};
use vantare_compositor::datos::recursos;
use vantare_compositor::escena::Escena;
use vantare_compositor::escena::capas::{Dibujo, Instante, Operacion};
use vantare_compositor::plataforma::{Fuentes, Texto};
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::relative::{Settings, vantare_template};
use vantare_domain::{CarId, Quality, Snapshot, SourceState};

fn en_marcha() -> Snapshot {
    let foto = fuente::fotos_de_escena(fuente::DEMO)
        .expect("demo")
        .remove(0);
    assert_eq!(foto.state.source_state, SourceState::Live);
    foto
}

fn con(foto: &Snapshot, estado: SourceState) -> Snapshot {
    let mut foto = foto.clone();
    foto.state.source_state = estado;
    foto
}

fn ajustes(settings: &Settings) -> Ajustes {
    Ajustes::de(settings, Preferences::default())
}

fn completo() -> Settings {
    Settings {
        columns: Some(vantare_template("expanded")),
        class_scope: "all".into(),
        ..Settings::default()
    }
}

/// Coches (no huecos) que enseña la tabla.
fn coches(m: &Value) -> usize {
    m["filas"].as_array().map_or(0, |filas| {
        filas.iter().filter(|f| f["vacio"] != true).count()
    })
}

/// Lo que enseña el Relative actual con una foto en pausa que no sigue a una en
/// marcha: `Overlay::project_snapshot` (`ui/src/app.rs`) la proyecta como `Live`.
fn como_el_actual(pausa: &Snapshot, a: &Ajustes) -> usize {
    tablero(&con(pausa, SourceState::Live), a)
        .slots
        .iter()
        .flatten()
        .count()
}

/// Pasa las fotos por el camino del programa y compara la última con el actual.
fn en_pausa(estados: &[SourceState]) -> Vec<String> {
    let base = en_marcha();
    let mut fallos = Vec::new();
    for (nombre, settings) in [
        ("Vantare", Settings::default()),
        ("Eficiencia", Settings::eficiencia()),
    ] {
        let a = ajustes(&settings);
        let mut memoria = Memoria::default();
        let mut visto = Value::Null;
        for (i, estado) in estados.iter().enumerate() {
            let mut foto = con(&base, *estado);
            if *estado == SourceState::Stale {
                vantare_domain::degrade(&mut foto.state);
            }
            visto = memoria.pintar(&foto, &a, i as f64);
        }
        assert_eq!(visto["pausa"], true, "{nombre}: acaba en pausa");
        let (nuevo, actual) = (coches(&visto), como_el_actual(&base, &a));
        assert!(actual > 1, "{nombre}: la escena tiene coches");
        if nuevo != actual {
            fallos.push(format!(
                "{nombre}: el nuevo enseña {nuevo} coches y el actual {actual}"
            ));
        }
    }
    fallos
}

/// Control: la pausa normal, sin nada en medio, conserva la tabla.
#[test]
fn control_la_pausa_directa_conserva_la_tabla() {
    let fallos = en_pausa(&[SourceState::Live, SourceState::Paused]);
    assert!(fallos.is_empty(), "{fallos:#?}");
}

/// Una respuesta lenta del juego (más de 500 ms) mete un «datos antiguos» en
/// plena pausa; `core-go/internal/lmu/revision2_pausa_test.go` lo reproduce con
/// el núcleo real, que después vuelve a mandar la última tabla buena.
#[test]
fn un_bache_del_juego_en_pausa_no_vacia_la_tabla() {
    use SourceState::{Live, Paused, Stale};
    let fallos = en_pausa(&[Live, Paused, Stale, Paused, Paused]);
    assert!(fallos.is_empty(), "{fallos:#?}");
}

/// El programa nuevo arranca (o el lanzador lo repone) con el juego en pausa.
#[test]
fn arrancar_con_el_juego_en_pausa_ensena_la_tabla() {
    let fallos = en_pausa(&[SourceState::Paused, SourceState::Paused]);
    assert!(fallos.is_empty(), "{fallos:#?}");
}

/// El núcleo se reinicia en pausa: primero «esperando» y luego la pausa.
#[test]
fn reiniciar_el_nucleo_en_pausa_no_vacia_la_tabla() {
    use SourceState::{Live, Paused, Waiting};
    let fallos = en_pausa(&[Live, Paused, Waiting, Paused]);
    assert!(fallos.is_empty(), "{fallos:#?}");
}

type Pintado = (String, f32, vantare_compositor::escena::capas::Fuente);

/// Textos que la escena manda pintar, con el ancho de su caja.
fn pintado(a: &Ajustes, m: &Value, texto: &Texto) -> Vec<Pintado> {
    let lote = Escena::nueva(recursos::receta_de(a, 1.0).expect("receta").receta)
        .actualizar(m, Instante(1.0), texto)
        .expect("escena");
    assert!(texto.tomar_error_medicion().is_none());
    lote.operaciones
        .into_iter()
        .filter_map(|op| match op {
            Operacion::Pintar { dibujos, .. } => Some(dibujos),
            _ => None,
        })
        .flatten()
        .filter_map(|d| match d {
            Dibujo::Texto {
                caja,
                texto,
                fuente,
                ..
            } => Some((texto, caja.ancho, fuente)),
            _ => None,
        })
        .collect()
}

/// Conectado sin coche propio (espectador, cambio de sesión): el actual dice
/// «SIN DATOS» (`relative/eficiencia.rs`, `if let Some(status)`).
#[test]
fn eficiencia_sin_coche_propio_dice_algo() {
    let mut foto = en_marcha();
    foto.state.player = None;
    let a = ajustes(&Settings::eficiencia());
    assert_eq!(tablero(&foto, &a).status.as_deref(), Some("SIN DATOS"));
    let t = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    let textos: Vec<String> = pintado(&a, &modelo(&foto, &a), &t)
        .into_iter()
        .map(|(texto, ..)| texto)
        .collect();
    assert!(
        textos.iter().any(|t| t == "SIN DATOS"),
        "el panel no lo dice; pinta: {textos:?}"
    );
}

/// Cifras de la tabla que no caben en su columna con las posiciones desde
/// `primera`: se cortan con «…» y se lee otro número.
fn cortadas(primera: u32) -> Vec<String> {
    let t = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    let mut foto = en_marcha();
    let yo = foto.state.player_car().expect("jugador").id;
    for (i, c) in foto.state.cars.iter_mut().enumerate() {
        c.position = Quality::Reliable(primera + u32::try_from(i).expect("pocos"));
        c.class_position = c.position;
        c.number = "911".into();
        c.best_lap_s = Quality::Reliable(227.888);
        c.last_lap_s = Quality::Reliable(628.888);
        c.safety_rating = Quality::Reliable(100.0);
        c.relative_trend_s_per_lap = Quality::Reliable(-18.8);
        c.relative_laps = Quality::Reliable(-18);
        if c.id != yo {
            let lado = if i % 2 == 0 { 1.0 } else { -1.0 };
            c.relative_s = Quality::Reliable(lado * (108.8 + i as f64));
        }
    }
    let mut fallos = Vec::new();
    for (nombre, settings) in [
        ("Vantare", Settings::default()),
        ("Vantare completo", completo()),
        ("Eficiencia", Settings::eficiencia()),
    ] {
        let a = ajustes(&Settings {
            class_scope: "all".into(),
            ..settings
        });
        let mut cifras = 0;
        for (texto, ancho, fuente) in pintado(&a, &modelo(&foto, &a), &t) {
            // Sin letras sueltas de frases, pero con «SR 100», «▲ 18.8» y «−18 V».
            if !texto.chars().any(|c| c.is_ascii_digit()) || texto.chars().count() > 8 {
                continue;
            }
            cifras += 1;
            let mide = |s: &str| t.medir_resultado(s, &fuente).expect("medida").0;
            if mide(&texto) > ancho + 0.01 {
                // El mismo recorte que `Texto::maquetar`.
                let letras: Vec<char> = texto.chars().collect();
                let queda = (0..letras.len())
                    .rev()
                    .map(|n| letras[..n].iter().collect::<String>() + "…")
                    .find(|s| mide(s) <= ancho + 0.01)
                    .unwrap_or_default();
                fallos.push(format!("{nombre}: «{texto}» se ve «{queda}»"));
            }
        }
        assert!(cifras > 10, "{nombre}: solo {cifras} cifras");
    }
    fallos.sort();
    fallos.dedup();
    fallos
}

/// Control: las cifras más anchas de una parrilla real (62 coches, Le Mans).
#[test]
fn control_las_cifras_anchas_de_una_carrera_real_caben() {
    let fallos = cortadas(50);
    assert!(fallos.is_empty(), "{fallos:#?}");
}

/// Con 100 coches o más. El actual no recorta la posición (`paint_row`).
#[test]
fn con_cien_coches_la_posicion_no_se_corta() {
    let fallos = cortadas(100);
    assert!(fallos.is_empty(), "{fallos:#?}");
}

/// La tira de pista no puede costar varias veces lo que toda la tabla.
#[test]
fn la_tira_de_pista_no_multiplica_el_trabajo_de_cada_foto() {
    let mut foto = en_marcha();
    let molde = foto.state.player_car().expect("jugador").clone();
    // Parrilla o coche de seguridad: 62 coches a menos de 10 s.
    foto.state.cars = (0..62_u32)
        .map(|i| {
            let mut coche = molde.clone();
            if i != 31 {
                coche.id = CarId(10_000 + i);
                coche.relative_s = Quality::Reliable((31.0 - f64::from(i)) * 0.3);
            }
            coche
        })
        .collect();
    let con_tira = ajustes(&completo());
    assert!(con_tira.tira);
    let mut sin_tira = con_tira.clone();
    sin_tira.tira = false;
    let medir = |a: &Ajustes| {
        let inicio = Reloj::now();
        let m = std::hint::black_box(modelo(&foto, a));
        let ms = inicio.elapsed().as_secs_f64() * 1000.0;
        drop(m);
        ms
    };
    // Una llamada con tira, otra sin ella, y la más rápida de cada una. Una sola
    // llamada dura mucho menos que un turno del planificador, así que entre
    // tantas alguna de cada caso corre sin que la interrumpan.
    let (con_tira, sin_tira) = (0..800)
        .map(|_| (medir(&con_tira), medir(&sin_tira)))
        .fold((f64::INFINITY, f64::INFINITY), |m, v| {
            (m.0.min(v.0), m.1.min(v.1))
        });
    println!("modelo por foto: {con_tira:.3} ms con tira, {sin_tira:.3} ms sin tira");
    assert!(
        con_tira < sin_tira * 3.0,
        "{con_tira:.3} ms por foto con tira y {sin_tira:.3} ms sin ella"
    );
}
