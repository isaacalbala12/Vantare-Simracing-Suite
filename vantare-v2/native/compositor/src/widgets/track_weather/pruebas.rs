//! Una prueba por ajuste, los datos que faltan, la pausa y lo que cuesta. Lo que
//! se exige a todos los widgets está en `widgets/pruebas`.
use std::collections::{HashMap, HashSet};
use std::sync::Arc;

use serde_json::json;
use vantare_domain::format::{Language, Units};
use vantare_domain::{CarId, Quality, SessionKind, Snapshot, SourceState, Weather};

use super::*;
use crate::datos::fuente::fotos_de_escena;
use crate::escena::capas::{Dibujo, Instante, Lote, Operacion, Propiedad};
use crate::escena::{Escena, Medidor};
use crate::plataforma::{CapturaSoftware, Fuentes, Texto};
use crate::widgets::pruebas::exigir_tope;

const ESCENA: &str = include_str!("../../../../ui/fixtures/track-weather-default.scene.json");

fn medidor() -> Texto {
    Texto::nuevo(Fuentes::Paquete).expect("DirectWrite")
}

fn en(ahora: f64, zoom: f32) -> Momento {
    Momento {
        ahora,
        zoom,
        reducido: false,
    }
}

fn idioma(language: Language) -> Preferences {
    Preferences {
        language,
        ..Preferences::default()
    }
}

fn widget_en(vertical: bool, prefs: Preferences) -> Box<dyn Widget> {
    let mut w = (DEFINICION.nuevo)();
    let ajustes = track_weather::Settings {
        vertical,
        ..track_weather::Settings::default()
    };
    w.ajustar(&Settings::TrackWeather(ajustes), prefs);
    w
}

fn widget(vertical: bool) -> Box<dyn Widget> {
    widget_en(vertical, Preferences::default())
}

fn pintar(w: &dyn Widget, m: &Value, medidor: &Texto) -> Lote {
    Escena::nueva(w.receta(1.0).expect("receta").receta)
        .actualizar(m, Instante(0.0), medidor)
        .expect("escena")
}

/// Lo que se ve: lo oculto también se pinta, pero en una capa sin opacidad.
fn dibujos(lote: &Lote) -> Vec<&Dibujo> {
    let mut padres = HashMap::new();
    let mut ocultas = HashSet::new();
    for o in &lote.operaciones {
        let (id, valor) = match o {
            Operacion::Crear { id, padre, .. } => {
                padres.insert(*id, *padre);
                continue;
            }
            Operacion::Fijar {
                id,
                propiedad: Propiedad::Opacidad,
                valor,
            } => (*id, *valor),
            Operacion::Animar {
                id,
                propiedad: Propiedad::Opacidad,
                curva,
            } => (*id, curva.final_),
            _ => continue,
        };
        if valor > 0.0 {
            ocultas.remove(&id);
        } else {
            ocultas.insert(id);
        }
    }
    let se_ve = |id| {
        std::iter::successors(Some(id), |id| padres.get(id).copied().flatten())
            .all(|id| !ocultas.contains(&id))
    };
    lote.operaciones
        .iter()
        .filter_map(|o| match o {
            Operacion::Pintar { id, dibujos } if se_ve(*id) => Some(dibujos),
            _ => None,
        })
        .flatten()
        .collect()
}

/// Los textos que se ven, comprobando que ninguno acaba en «…».
fn textos(lote: &Lote, medidor: &Texto) -> Vec<String> {
    dibujos(lote)
        .iter()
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

fn dichos(w: &mut dyn Widget, f: &Snapshot, medidor: &Texto) -> Vec<String> {
    let m = w.modelo(f, en(0.0, 1.0));
    textos(&pintar(w, &m, medidor), medidor)
}

/// La escena, en marcha y con todos los datos del tiempo.
fn foto() -> Snapshot {
    let mut foto = fotos_de_escena(ESCENA).expect("escena").remove(0);
    foto.state.source_state = SourceState::Live;
    foto.state.session.weather = Weather {
        track_temperature_k: Quality::Reliable(301.15),
        air_temperature_k: Quality::Reliable(294.15),
        wind_speed_mps: Quality::Reliable(14.0 / 3.6),
        wind_direction_rad: Quality::Reliable(7.0 * std::f64::consts::FRAC_PI_4),
        rain: Quality::Reliable(0.25),
        track_wetness: Quality::Reliable(0.5),
        pressure_pa: Quality::Unavailable,
    };
    foto
}

fn con_tiempo(cambia: impl FnOnce(&mut Weather)) -> Snapshot {
    let mut f = foto();
    cambia(&mut f.state.session.weather);
    f
}

// ------------------------------------------------------------------- ajustes

/// `vertical`: otra forma y otra ventana, con los mismos datos.
#[test]
fn ajuste_vertical() {
    let medidor = medidor();
    for (vertical, tamano, viento) in [
        (false, (280.0, 232.0), "14 km/h"),
        (true, (132.0, 462.0), "14 km/h NO"),
    ] {
        let mut w = widget(vertical);
        assert_eq!(w.tamano(), tamano);
        let vistos = dichos(&mut *w, &foto(), &medidor);
        for dato in ["PISTA MOJADA", "28°", "21°", viento, "50 %", "25 %"] {
            assert!(vistos.iter().any(|v| v == dato), "{dato}: {vistos:?}");
        }
        // El pronóstico no lo da el simulador: cuatro rayas, no cuatro ceros.
        assert_eq!(vistos.iter().filter(|v| *v == "—").count(), 4);
    }
}

/// `showAmbient`, `showTrack`, `showRain` y `showWind` se guardan y hoy no hacen
/// nada (`Settings::UNSUPPORTED`): aquí tampoco.
#[test]
fn ajustes_que_hoy_no_hacen_nada() {
    for guardado in [
        "{}",
        r#"{"showAmbient":false}"#,
        r#"{"showTrack":false}"#,
        r#"{"showRain":false}"#,
        r#"{"showWind":false}"#,
    ] {
        let s: track_weather::Settings = serde_json::from_str(guardado).expect("ajustes");
        let mut w = (DEFINICION.nuevo)();
        w.ajustar(&Settings::TrackWeather(s), Preferences::default());
        assert_eq!(
            w.modelo(&foto(), en(0.0, 1.0)),
            widget(false).modelo(&foto(), en(0.0, 1.0)),
            "{guardado}"
        );
    }
}

#[test]
fn unidades_e_idioma() {
    let prefs = Preferences {
        language: Language::En,
        units: Units::Imperial,
    };
    let medidor = medidor();
    for (vertical, viento) in [(false, "9 mph"), (true, "9 mph NW")] {
        let vistos = dichos(&mut *widget_en(vertical, prefs), &foto(), &medidor);
        for dato in ["WET TRACK", "82°", "70°", viento, "Now"] {
            assert!(vistos.iter().any(|v| v == dato), "{dato}: {vistos:?}");
        }
    }
}

// --------------------------------------------------------------------- datos

/// Sin un dato, su raya: ni un cero, ni «seco», ni la flecha del viento.
#[test]
fn lo_que_falta_se_dice() {
    type Cambio = fn(&mut Weather);
    let falta: [(Cambio, &str, &str); 6] = [
        (
            |w| w.track_temperature_k = Quality::Unavailable,
            "pista",
            "--°",
        ),
        (|w| w.air_temperature_k = Quality::Unavailable, "aire", "—"),
        (|w| w.wind_speed_mps = Quality::Unavailable, "viento", "—"),
        (|w| w.rain = Quality::Unavailable, "lluvia", "—"),
        (|w| w.track_wetness = Quality::Stale(0.0), "agua", "—"),
        (
            |w| w.track_wetness = Quality::Unavailable,
            "estado",
            "PISTA SIN DATOS",
        ),
    ];
    for vertical in [false, true] {
        for (cambia, campo, dice) in falta {
            let m = widget(vertical).modelo(&con_tiempo(cambia), en(0.0, 1.0));
            assert_eq!(m[campo], dice, "{campo}");
            assert_eq!(m["esperando"], false);
        }
        let m = widget(vertical).modelo(
            &con_tiempo(|w| w.track_wetness = Quality::Unavailable),
            en(0.0, 1.0),
        );
        assert_eq!(
            (&m["agua_puntos"], &m["mojada"]),
            (&json!([]), &json!(false))
        );
    }
    let sin_rumbo = widget(false).modelo(
        &con_tiempo(|w| w.wind_direction_rad = Quality::Unavailable),
        en(0.0, 1.0),
    );
    assert_eq!(
        (
            &sin_rumbo["con_flecha"],
            &sin_rumbo["flecha"],
            &sin_rumbo["viento"]
        ),
        (&json!(false), &json!([]), &json!("14 km/h"))
    );
}

/// Con el tiempo viejo no se enseña ninguna cifra, ni de dónde soplaba.
#[test]
fn el_tiempo_viejo_no_parece_de_ahora() {
    let medidor = medidor();
    for vertical in [false, true] {
        let mut f = foto();
        f.state.source_state = SourceState::Stale;
        let mut w = widget(vertical);
        w.modelo(&foto(), en(0.0, 1.0));
        let vistos = dichos(&mut *w, &f, &medidor);
        assert!(vistos.iter().any(|v| v == "DATOS ANTIGUOS"), "{vistos:?}");
        let cifras = |t: &String| t.chars().any(|c| c.is_ascii_digit()) && !t.starts_with('+');
        assert!(!vistos.iter().any(cifras), "{vistos:?}");
        assert_eq!(w.modelo(&f, en(0.1, 1.0))["con_flecha"], false);
    }
}

/// Sin simulador, la tarjeta espera y la columna se queda en rayas.
#[test]
fn sin_simulador() {
    let medidor = medidor();
    let vistos = dichos(&mut *widget(false), &Snapshot::default(), &medidor);
    assert!(
        vistos.iter().any(|v| v == "Esperando al juego"),
        "{vistos:?}"
    );
    let vistos = dichos(&mut *widget(true), &Snapshot::default(), &medidor);
    assert!(vistos.iter().any(|v| v == "SIN DATOS"), "{vistos:?}");
}

/// La barra del agua mide lo que el dato y nunca se sale.
#[test]
fn la_barra_del_agua() {
    for (agua, dice, largo) in [
        (0.0, "Seca", 0.0),
        (0.5, "50 %", 88.0),
        (1.0, "100 %", 176.0),
    ] {
        let f = con_tiempo(|w| w.track_wetness = Quality::Reliable(agua));
        let m = widget(false).modelo(&f, en(0.0, 1.0));
        assert_eq!(m["agua"], dice);
        let puntos = m["agua_puntos"].as_array().expect("puntos");
        let hasta = puntos
            .iter()
            .step_by(2)
            .filter_map(Value::as_f64)
            .fold(0.0, f64::max);
        assert!((hasta - largo).abs() < 0.01, "{hasta}");
    }
}

/// La flecha apunta hacia arriba con el norte y a la derecha con el este.
#[test]
fn la_flecha_gira_con_el_viento() {
    for (rumbo, x, y) in [(0.0, 10.0, 3.0), (std::f64::consts::FRAC_PI_2, 17.0, 10.0)] {
        let f = con_tiempo(|w| w.wind_direction_rad = Quality::Reliable(rumbo));
        let m = widget(false).modelo(&f, en(0.0, 1.0));
        let en = |i: usize| m["flecha"][i].as_f64().expect("punta");
        assert!((en(0) - x).abs() < 0.06 && (en(1) - y).abs() < 0.06);
    }
}

/// Los textos más largos caben en las dos formas y los dos idiomas.
#[test]
fn nada_sale_cortado() {
    let medidor = medidor();
    let mut largo = con_tiempo(|w| {
        w.track_temperature_k = Quality::Reliable(253.15);
        w.air_temperature_k = Quality::Reliable(253.15);
        w.wind_speed_mps = Quality::Reliable(40.0);
        w.rain = Quality::Reliable(1.0);
        w.track_wetness = Quality::Reliable(1.0);
    });
    largo.state.session.kind = Quality::Reliable(SessionKind::Qualifying);
    largo.state.session.remaining_s = Quality::Reliable(5_025.0);
    let mut viejo = largo.clone();
    viejo.state.source_state = SourceState::Stale;
    let sin_agua = con_tiempo(|w| w.track_wetness = Quality::Unavailable);
    for lengua in [Language::Es, Language::En] {
        for vertical in [false, true] {
            for f in [&largo, &viejo, &sin_agua, &Snapshot::default()] {
                dichos(&mut *widget_en(vertical, idioma(lengua)), f, &medidor);
            }
            let w = widget_en(vertical, idioma(lengua));
            for aviso in [
                "Esperando al simulador",
                "Waiting for the simulator",
                "Inicia sesión en Vantare para ver tus overlays",
                "Sign in to Vantare to see your overlays",
            ] {
                let todo = textos(&pintar(&*w, &w.sin_datos(aviso), &medidor), &medidor);
                assert!(todo.join(" ").contains(aviso), "{todo:?}");
            }
        }
    }
}

// --------------------------------------------------------------------- pausa

#[test]
fn la_pausa_conserva_el_tiempo() {
    let mut w = widget(false);
    w.modelo(&foto(), en(0.0, 1.0));
    let mut pausa = Snapshot {
        epoch: foto().epoch,
        ..Snapshot::default()
    };
    pausa.state.session.id = foto().state.session.id;
    pausa.state.source_state = SourceState::Paused;
    let m = w.modelo(&pausa, en(0.1, 1.0));
    assert_eq!(
        (&m["pista"], &m["pausa_texto"]),
        (&json!("28°"), &json!("EN PAUSA"))
    );
    // Con otros ajustes en plena pausa, lo mismo con ellos.
    let ajustes = track_weather::Settings {
        vertical: true,
        ..track_weather::Settings::default()
    };
    w.ajustar(&Settings::TrackWeather(ajustes), idioma(Language::En));
    let m = w.modelo(&pausa, en(0.2, 1.0));
    assert_eq!(
        (&m["viento"], &m["pausa_texto"]),
        (&json!("14 km/h NW"), &json!("PAUSED"))
    );
}

// --------------------------------------------------------------- lo que cuesta

/// Con 100 coches y todo el tiempo cambiando en cada foto. Sin cambios no se
/// pinta nada.
#[test]
fn cien_coches_a_tiempo() {
    let medidor = medidor();
    let mut base = foto();
    let coche = base.state.cars.first().cloned().unwrap_or_default();
    for i in 0..100_u32 {
        let mut c = coche.clone();
        c.id = CarId(1000 + i);
        base.state.cars.push(c);
    }
    for vertical in [false, true] {
        let mut w = widget(vertical);
        let mut escena = Escena::nueva(w.receta(1.0).expect("receta").receta);
        let mut t = 0.0;
        let fotos: Vec<Arc<Snapshot>> = (0..50_u32)
            .map(|i| {
                let v = f64::from(i);
                let mut f = base.clone();
                f.state.session.weather = Weather {
                    track_temperature_k: Quality::Reliable(290.0 + v),
                    air_temperature_k: Quality::Reliable(280.0 + v),
                    wind_speed_mps: Quality::Reliable(v / 3.0),
                    wind_direction_rad: Quality::Reliable(v / 8.0),
                    rain: Quality::Reliable(v / 50.0),
                    track_wetness: Quality::Reliable(v / 50.0),
                    pressure_pa: Quality::Unavailable,
                };
                Arc::new(f)
            })
            .collect();
        exigir_tope("tiempo en pista", (0.5, 2.0), || {
            let mut ms = Vec::new();
            for i in 0..600 {
                t += 0.25;
                let reloj = std::time::Instant::now();
                let m = w.modelo(&fotos[i % fotos.len()], en(t, 1.0));
                escena
                    .actualizar(&m, Instante(t), &medidor)
                    .expect("escena");
                ms.push(reloj.elapsed().as_secs_f64() * 1000.0);
            }
            ms.split_off(60)
        });
        let m = w.modelo(&fotos[599 % fotos.len()], en(t + 1.0, 1.0));
        let lote = escena
            .actualizar(&m, Instante(t + 1.0), &medidor)
            .expect("escena");
        let pinta = |o: &Operacion| matches!(o, Operacion::Pintar { .. });
        assert!(!lote.operaciones.iter().any(pinta), "sin cambios");
    }
}

// --------------------------------------------------------------------- fotos

/// Lo que no está en la referencia, para mirarlo: sale con las fotos de
/// `referencia_en_png` (`VANTARE_FOTOS_WIDGET=track-weather=…`), en `otras`.
#[test]
#[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
fn otras_que_no_estan_en_la_referencia_en_png() {
    let Ok(pedido) = std::env::var("VANTARE_FOTOS_WIDGET") else {
        return;
    };
    let Some(resto) = pedido.strip_prefix("track-weather=") else {
        return;
    };
    let carpeta = resto.split_once('=').expect("carpeta").1;
    let carpeta = std::path::Path::new(carpeta).join("otras");
    std::fs::create_dir_all(&carpeta).expect("carpeta");
    let lienzo = CapturaSoftware::nueva(Fuentes::Paquete).expect("WARP");
    let guardar = |nombre: &str, w: &dyn Widget, m: &Value, zoom: f32| {
        let lote = Escena::nueva(w.receta(zoom).expect("receta").receta)
            .actualizar(m, Instante(0.0), &lienzo.texto)
            .expect("escena");
        let (ancho, alto) = w.tamano();
        let px = |v: f32| (v * zoom).ceil() as u32;
        let ruta = carpeta.join(format!("{nombre}.png"));
        lienzo
            .capturar(&lote, Instante(30.0), (px(ancho), px(alto)), &ruta)
            .expect("captura");
    };
    let mut pausa = foto();
    pausa.state.source_state = SourceState::Paused;
    let mut viejo = foto();
    viejo.state.source_state = SourceState::Stale;
    let sin_agua = con_tiempo(|w| {
        w.track_wetness = Quality::Unavailable;
        w.wind_speed_mps = Quality::Unavailable;
        w.air_temperature_k = Quality::Unavailable;
    });
    for (vertical, forma) in [(false, "tarjeta"), (true, "columna")] {
        for (lengua, sufijo) in [(Language::Es, "es"), (Language::En, "en")] {
            for (nombre, f) in [
                ("mojada", &foto()),
                ("faltan", &sin_agua),
                ("viejo", &viejo),
                ("pausa", &pausa),
                ("espera", &Snapshot::default()),
            ] {
                let mut w = widget_en(vertical, idioma(lengua));
                let m = w.modelo(f, en(0.0, 1.0));
                guardar(&format!("{forma}-{nombre}-{sufijo}"), &*w, &m, 1.0);
            }
        }
        let mut w = widget(vertical);
        let m = w.modelo(&foto(), en(0.0, 1.5));
        guardar(&format!("{forma}-150"), &*w, &m, 1.5);
        let m = w.sin_datos("Inicia sesión en Vantare para ver tus overlays");
        guardar(&format!("{forma}-sin-acceso"), &*w, &m, 1.0);
    }
}
