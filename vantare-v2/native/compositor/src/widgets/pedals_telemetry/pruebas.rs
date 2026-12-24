//! Una prueba por ajuste, los volantes y su giro, la pausa y el coste.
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
use vantare_domain::pedals_telemetry::WHEELS;
use vantare_domain::{CarId, Player, Snapshot, SourceState, Telemetry};

use super::*;
use crate::escena::capas::{Dibujo, Instante, Lote, Operacion, Propiedad};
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

fn widget_en(ajustes: &pedals_telemetry::Settings, language: Language) -> Box<dyn Widget> {
    let mut w = (DEFINICION.nuevo)();
    w.ajustar(
        &Settings::PedalsTelemetry(ajustes.clone()),
        idioma(language),
    );
    w
}

fn widget(ajustes: &pedals_telemetry::Settings) -> Box<dyn Widget> {
    widget_en(ajustes, Language::Es)
}

fn fabrica() -> pedals_telemetry::Settings {
    pedals_telemetry::Settings::default()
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
fn guardar_otras(fotos: &[(String, Box<dyn Widget>, Value, f32)]) {
    let Ok(pedido) = std::env::var("VANTARE_FOTOS_WIDGET") else {
        return;
    };
    let mut partes = pedido.splitn(3, '=');
    let (Some("pedals-telemetry"), Some(_), Some(carpeta)) =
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
    assert_eq!(w.tamano().1, 64.0 + 22.0);
}

/// Embrague, freno y gas; y la dirección, de -1 a 1.
fn foto([clutch, brake, throttle]: [Quality<f64>; 3], steering: Quality<f64>) -> Snapshot {
    let mut f = Snapshot {
        epoch: 1,
        ..Snapshot::default()
    };
    f.state.source_state = SourceState::Live;
    f.state.player = Some(Player {
        car: CarId(1),
        telemetry: Telemetry {
            clutch,
            brake,
            throttle,
            steering,
            gear: Reliable(4),
            speed_mps: Reliable(50.0),
            engine_speed_rad_s: Reliable(700.0),
        },
        ..Player::default()
    });
    f
}

fn quieta(direccion: f64) -> Snapshot {
    foto(
        [Reliable(0.1), Reliable(0.0), Reliable(0.5)],
        Reliable(direccion),
    )
}

fn ancho(m: &Value, pedal: &str) -> u32 {
    (0..modelo::BITS)
        .filter(|i| m[format!("{pedal}_{i}")] == true)
        .map(|i| 1 << i)
        .sum()
}

// ------------------------------------------------------------------- ajustes

/// `showClutch`: sin él desaparece su fila entera; las otras no se mueven.
#[test]
fn ajuste_embrague() {
    let medidor = letra();
    assert_eq!(
        serde_json::from_str::<pedals_telemetry::Settings>("{}").expect("ajustes antiguos"),
        fabrica()
    );
    for (show_clutch, dice) in [
        (true, vec!["E", "10", "F", "0", "A", "50"]),
        (false, vec!["F", "0", "A", "50"]),
    ] {
        let mut w = widget(&pedals_telemetry::Settings {
            show_clutch,
            ..fabrica()
        });
        let m = w.modelo(&quieta(0.0), en(0.0));
        let todo = textos(&pintar(&*w, &m, &medidor), &medidor);
        let filas: Vec<_> = todo
            .iter()
            .filter(|t| ["E", "F", "A", "10", "0", "50"].contains(&t.as_str()))
            .collect();
        assert_eq!(filas, dice);
    }
}

/// `showPosition` no cambia nada, como en el programa actual.
#[test]
fn ajuste_posicion_sin_efecto() {
    let sin = pedals_telemetry::Settings {
        show_position: false,
        ..fabrica()
    };
    let f = quieta(0.1);
    assert_eq!(
        widget(&sin).modelo(&f, en(0.0)),
        widget(&fabrica()).modelo(&f, en(0.0))
    );
}

/// `steeringWheel`: todos se leen, cada uno el suyo, y uno que no exista es el
/// genérico. Toyota GR010 y TR010 comparten dibujo, como hoy.
#[test]
fn ajuste_volante() {
    let imagen = |id: &str| {
        let mut w = widget(&pedals_telemetry::Settings {
            steering_wheel: id.into(),
            ..fabrica()
        });
        let m = w.modelo(&quieta(0.0), en(0.0));
        let lote = pintar(&*w, &m, &letra());
        pintados(&lote)
            .find_map(|d| match d {
                Dibujo::Imagen { imagen, .. } => Some(imagen.clone()),
                _ => None,
            })
            .expect("volante")
    };
    let generico = imagen("generic");
    for id in WHEELS {
        assert_eq!(imagen(id) == generico, *id == "generic", "{id}");
    }
    assert_eq!(imagen("toyota-tr010"), imagen("toyota-gr010"));
    for raro in ["", "no-existe", "../generic"] {
        assert_eq!(imagen(raro), generico);
    }
}

/// Girado como sea, ningún volante se sale de su cuadro: su dibujo cabe en el
/// círculo inscrito, así que tampoco lo corta el borde de la ventana.
#[test]
fn ningun_volante_se_sale_al_girar() {
    use crate::escena::trazos::{Imagen, Orden};
    for id in WHEELS {
        let Ok(Imagen::Vectorial { vista, piezas, .. }) = receta::leer_imagen(volantes::svg(id))
        else {
            panic!("{id}: no es un SVG");
        };
        let mut lejos = 0.0_f32;
        for p in &piezas {
            let borde = p.borde.as_ref().map_or(0.0, |(pluma, _)| pluma.ancho / 2.0);
            let escala = vista[0] / p.figura.vista[0];
            let mut mira = |q: [f32; 2]| {
                let r = (q[0] * escala - vista[0] / 2.0).hypot(q[1] * escala - vista[1] / 2.0);
                lejos = lejos.max(r + borde * escala);
            };
            let mut a = [0.0; 2];
            for o in &p.figura.ordenes {
                match *o {
                    Orden::Mover(b) | Orden::Linea(b) => {
                        mira(b);
                        a = b;
                    }
                    Orden::Curva(c, d, b) => {
                        for i in 0..=16_u8 {
                            let t = f32::from(i) / 16.0;
                            let u = 1.0 - t;
                            mira(std::array::from_fn(|k| {
                                u * u * u * a[k]
                                    + 3.0 * u * u * t * c[k]
                                    + 3.0 * u * t * t * d[k]
                                    + t * t * t * b[k]
                            }));
                        }
                        a = b;
                    }
                    Orden::Cerrar => {}
                }
            }
        }
        // Un punto de más son 0,6 de los 20 del radio.
        assert!(
            lejos <= vista[0] / 2.0 + 1.0,
            "{id}: {lejos} de {}",
            vista[0] / 2.0
        );
    }
}

// --------------------------------------------------------------------- datos

/// El giro, de medio en medio grado hasta 450 a cada lado, y su número.
#[test]
fn el_giro() {
    for (v, giro, dice) in [
        (0.0, 0.0, "+0°"),
        (0.08, 36.0, "+36°"),
        (-1.0, -450.0, "-450°"),
        (5.0, 450.0, "+450°"),
        (0.00334, 1.5, "+2°"),
    ] {
        let m = widget(&fabrica()).modelo(&quieta(v), en(0.0));
        assert_eq!((&m["giro"], &m["angulo"]), (&json!(giro), &json!(dice)));
    }
}

#[test]
fn lo_que_falta_se_ensena_como_falta() {
    let medidor = letra();
    let mut f = foto([Unavailable; 3], Unavailable);
    if let Some(p) = &mut f.state.player {
        p.telemetry = Telemetry::default();
    }
    for (language, dice) in [(Language::Es, "SIN DATOS"), (Language::En, "NO DATA")] {
        let mut w = widget_en(&fabrica(), language);
        let m = w.modelo(&f, en(0.0));
        assert_eq!(m["aviso"], dice);
        for campo in [
            "marcha",
            "embrague_texto",
            "freno_texto",
            "gas_texto",
            "angulo",
        ] {
            assert_eq!(m[campo], "—", "{campo}");
        }
        assert_eq!((&m["velocidad"], ancho(&m, "gas")), (&json!("— km/h"), 0));
        textos(&pintar(&*w, &m, &medidor), &medidor);
    }
    let m = widget(&fabrica()).modelo(&con_estado(&quieta(0.1), SourceState::Stale), en(0.0));
    assert_eq!(
        (&m["antiguos"], &m["aviso"]),
        (&json!(true), &json!("DATOS ANTIGUOS"))
    );
}

/// Una barra tarda 60 ms; de un hueco a un dato salta; reducido, no se mueve.
#[test]
fn las_barras_se_mueven_y_se_paran() {
    let gas = |v| foto([Unavailable, Reliable(0.0), v], Unavailable);
    let mut w = widget(&fabrica());
    let mut ve = |v, t, reducido| {
        let m = w.modelo(&gas(v), Momento { reducido, ..en(t) });
        (ancho(&m, "gas"), w.activo())
    };
    assert_eq!(ve(Reliable(1.0), 0.0, false), (188, false));
    assert_eq!(ve(Reliable(0.0), 1.0, false), (188, true));
    assert_eq!(ve(Reliable(0.0), 1.03, false), (94, true));
    assert_eq!(ve(Reliable(0.0), 1.2, false), (0, false));
    assert_eq!(ve(Unavailable, 1.3, false).0, 0);
    assert_eq!(ve(Reliable(0.5), 1.4, false).0, 94);
    assert_eq!(ve(Reliable(1.0), 1.5, true), (188, false));
}

// --------------------------------------------------------------------- pausa

#[test]
fn la_pausa_congela_lo_ultimo() {
    let mut w = widget(&fabrica());
    let viva = w.modelo(&quieta(0.2), en(0.0));
    let pausa = con_estado(&foto([Unavailable; 3], Unavailable), SourceState::Paused);
    let mut m = w.modelo(&pausa, en(0.1));
    assert_eq!(m["pausa_texto"], "EN PAUSA");
    (m["pausa"], m["pausa_texto"]) = (json!(false), json!(""));
    assert_eq!(m, viva);
    let m = widget(&fabrica()).modelo(&con_estado(&quieta(0.2), SourceState::Paused), en(0.0));
    assert_eq!(m["angulo"], "+90°");
}

// --------------------------------------------------------------- lo que cuesta

/// Girar el volante gira su capa: la imagen no se vuelve a pintar.
#[test]
fn girar_no_pinta_la_imagen() {
    let medidor = letra();
    let mut w = widget(&fabrica());
    let mut e = escena(&*w);
    for i in 0..100 {
        let m = w.modelo(&quieta(f64::from(i) * 0.01), en(f64::from(i)));
        let lote = e
            .actualizar(&m, Instante(f64::from(i)), &medidor)
            .expect("escena");
        let imagenes = pintados(&lote)
            .filter(|d| matches!(d, Dibujo::Imagen { .. }))
            .count();
        let giros = lote.operaciones.iter().filter(|o| {
            matches!(
                o,
                Operacion::Fijar {
                    propiedad: Propiedad::Giro,
                    ..
                }
            )
        });
        if i > 0 {
            assert_eq!((imagenes, giros.count()), (0, 1), "foto {i}");
        }
    }
}

/// Todo moviéndose a 60 por segundo.
#[test]
fn a_60_por_segundo_a_tiempo() {
    let medidor = letra();
    exigir_tope("volante", (0.3, 2.0), || {
        let mut w = widget(&fabrica());
        let mut e = escena(&*w);
        let mut ms = Vec::new();
        for i in 0..3600 {
            let t = f64::from(i) / 60.0;
            let onda = |f: f64| Reliable((t * f).sin() * 0.5 + 0.5);
            let f = Arc::new(foto([onda(1.3), onda(2.1), onda(3.7)], Reliable(t.sin())));
            let reloj = std::time::Instant::now();
            let m = w.modelo(&f, en(t));
            e.actualizar(&m, Instante(t), &medidor).expect("escena");
            ms.push(reloj.elapsed().as_secs_f64() * 1000.0);
        }
        ms.split_off(60)
    });
}

/// Girado por el motor (`gira-…`) y con el SVG girado antes de pintarlo, que es lo
/// que hace el programa actual (`hoy-…`), para comparar la nitidez.
fn volante_girado(fotos: &mut Vec<(String, Box<dyn Widget>, Value, f32)>) {
    /// El mismo widget con otra imagen.
    struct Girado(Ajustes, Vec<u8>);
    impl Widget for Girado {
        fn ajustar(&mut self, _: &Settings, _: Preferences) {}
        fn tamano(&self) -> (f32, f32) {
            (diseno::ANCHO, diseno::ALTO + PAUSA)
        }
        fn receta(&self, zoom: f32) -> Result<Carga, String> {
            let d = diseno::diseno(&self.0, zoom);
            receta::cargar_con_recursos(
                ("r", &d.receta),
                ("s", &d.sistema),
                ("m", d.contrato),
                &["Inter", "Rajdhani", "Space Mono"],
                &[("volante", &self.1)],
            )
            .map_err(|e| format!("{e:?}"))
        }
        fn modelo(&mut self, _: &dyn Foto, _: Momento) -> Value {
            Value::Null
        }
        fn sin_datos(&self, _: &str) -> Value {
            Value::Null
        }
    }
    for id in ["generic", "ferrari-499p", "lexus-rc-f-gt3"] {
        let ajustes = pedals_telemetry::Settings {
            steering_wheel: id.into(),
            ..fabrica()
        };
        for grados in [0, 36, 90, 450] {
            let mut w = widget(&ajustes);
            let m = w.modelo(&quieta(f64::from(grados) / 450.0), en(0.0));
            let mut quieto = m.clone();
            quieto["giro"] = json!(0.0);
            fotos.push((format!("gira-{id}-{grados}"), w, m, 1.0));
            let svg = std::str::from_utf8(volantes::svg(id))
                .expect("SVG")
                .replacen(
                    "<g>",
                    &format!("<g transform=\"rotate({grados} 32 32)\">"),
                    1,
                );
            let a = Ajustes::de(&ajustes, Preferences::default());
            let hoy = Box::new(Girado(a, svg.into_bytes()));
            fotos.push((format!("hoy-{id}-{grados}"), hoy, quieto, 1.0));
        }
    }
}

#[test]
fn otras_que_no_estan_en_la_referencia_en_png() {
    let mut fotos: Vec<(String, Box<dyn Widget>, Value, f32)> = Vec::new();
    for (nombre, language, zoom, estado) in [
        ("en-150", Language::En, 1.5, SourceState::Live),
        ("pausa", Language::Es, 1.0, SourceState::Paused),
        ("antiguos", Language::Es, 1.0, SourceState::Stale),
        ("perdido", Language::Es, 1.0, SourceState::Lost),
    ] {
        let mut w = widget_en(&fabrica(), language);
        let m = w.modelo(
            &con_estado(&quieta(-0.3), estado),
            Momento { zoom, ..en(0.0) },
        );
        fotos.push((nombre.into(), w, m, zoom));
    }
    let w = widget(&fabrica());
    let m = w.sin_datos("Inicia sesión en Vantare para ver tus overlays");
    fotos.push(("sin-acceso".into(), w, m, 1.0));
    volante_girado(&mut fotos);
    guardar_otras(&fotos);
}
