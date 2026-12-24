//! Una prueba por ajuste, los datos raros, el pico, la pausa y lo que cuesta.
//! Lo que se exige a todos los widgets está en `widgets/pruebas`.
use std::path::Path;
use std::time::Instant;

use serde_json::json;
use vantare_domain::format::Language;
use vantare_domain::widget_settings::look::{Accent, Tone};
use vantare_domain::{CarId, Quality, SourceState};

use vantare_domain::Snapshot;

use super::modelo::{Aviso, BITS, PEDALES, Pico, hueco, relleno};
use super::*;
use crate::datos::fuente::fotos_de_escena;
use crate::escena::capas::{Color, Dibujo, Fuente, Instante, Lote, Operacion, Pintura, Rect};
use crate::escena::{Escena, Medidor};
use crate::plataforma::{CapturaSoftware, Fuentes, Texto};

const VUELTA: &str = include_str!("../../../../ui/fixtures/pedals-lap.scene.json");
const EMBRAGUE: &str = include_str!("../../../../ui/fixtures/pedals-clutch.scene.json");
const FABRICA: &str = include_str!("../../../../ui/fixtures/pedals-default.scene.json");

fn texto() -> Texto {
    Texto::nuevo(Fuentes::Paquete).expect("DirectWrite")
}

/// Una foto en marcha con estos pedales.
fn foto(embrague: f64, freno: f64, gas: f64) -> Snapshot {
    let mut foto = fotos_de_escena(FABRICA).expect("escena").remove(0);
    foto.state.source_state = SourceState::Live;
    let t = &mut foto.state.player.as_mut().expect("jugador").telemetry;
    t.clutch = Quality::Reliable(embrague);
    t.brake = Quality::Reliable(freno);
    t.throttle = Quality::Reliable(gas);
    foto
}

fn con_estado(mut foto: Snapshot, estado: SourceState) -> Snapshot {
    foto.state.source_state = estado;
    foto
}

fn con_limitador(mut foto: Snapshot) -> Snapshot {
    foto.state
        .player
        .as_mut()
        .expect("jugador")
        .pit_limiter_active = Quality::Reliable(true);
    foto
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

fn widget_en(ajustes: &pedals::Settings, prefs: Preferences) -> Box<dyn Widget> {
    let mut w = (DEFINICION.nuevo)();
    w.ajustar(&Settings::Pedals(ajustes.clone()), prefs);
    w
}

fn widget(ajustes: &pedals::Settings) -> Box<dyn Widget> {
    widget_en(ajustes, Preferences::default())
}

/// Los dos aspectos de fábrica.
fn aspectos() -> [pedals::Settings; 2] {
    [Look::Vantare, Look::Eficiencia].map(pedals::Settings::for_look)
}

/// El primer lote de una foto suelta.
fn lote(ajustes: &pedals::Settings, foto: &Snapshot) -> Lote {
    let mut w = widget(ajustes);
    let m = w.modelo(foto, en(0.0, 1.0));
    Escena::nueva(w.receta(1.0).expect("receta").receta)
        .actualizar(&m, Instante(0.0), &texto())
        .expect("escena")
}

fn dibujos(lote: &Lote) -> Vec<&Dibujo> {
    lote.operaciones
        .iter()
        .filter_map(|o| match o {
            Operacion::Pintar { dibujos, .. } => Some(dibujos),
            _ => None,
        })
        .flatten()
        .collect()
}

/// Los rectángulos pintados de `ancho` píxeles, lisos o en degradado.
fn de_ancho(lote: &Lote, ancho: f32) -> usize {
    dibujos(lote)
        .iter()
        .filter(
            |d| matches!(d, Dibujo::Rect { rect, .. } if (rect.ancho - ancho).abs() < f32::EPSILON),
        )
        .count()
}

fn alto(m: &Value, pedal: &str) -> u32 {
    (0..BITS)
        .filter(|i| m[format!("{pedal}_{i}")] == true)
        .map(|i| 1 << i)
        .sum()
}

// ------------------------------------------------------------------- ajustes

/// `designSystem`: cada aspecto con su ancho y su dibujo; los rótulos, solo en
/// Eficiencia.
#[test]
fn ajuste_aspecto() {
    let foto = foto(0.0, 0.5, 1.0);
    for (s, ancho, rotulos) in [
        (pedals::Settings::for_look(Look::Vantare), 96.0, 0),
        (pedals::Settings::for_look(Look::Eficiencia), 108.0, 3),
    ] {
        assert_eq!(widget(&s).tamano(), (ancho, 182.0));
        let lote = lote(&s, &foto);
        let vistos = dibujos(&lote)
            .iter()
            .filter(
                |d| matches!(d, Dibujo::Texto { texto, .. } if ["C", "B", "T"].contains(&&**texto)),
            )
            .count();
        assert_eq!(vistos, rotulos, "{:?}", s.design_system);
    }
}

/// `style`: solo cambia el fondo del panel Vantare.
#[test]
fn ajuste_tono() {
    let foto = foto(0.0, 0.5, 1.0);
    let con = |look, style| {
        lote(
            &pedals::Settings {
                style,
                ..pedals::Settings::for_look(look)
            },
            &foto,
        )
    };
    let (neo, neutro) = (
        con(Look::Vantare, Tone::Neo),
        con(Look::Vantare, Tone::Neutro),
    );
    let distintos = dibujos(&neo)
        .iter()
        .zip(dibujos(&neutro))
        .filter(|(a, b)| *a != b)
        .count();
    assert_eq!(distintos, 1);
    assert_eq!(
        con(Look::Eficiencia, Tone::Neo),
        con(Look::Eficiencia, Tone::Neutro)
    );
}

/// `accent` y `brandVisible`: hoy no cambian nada en Pedales, y aquí tampoco.
#[test]
fn ajustes_acento_y_marca_no_cambian_nada() {
    let foto = foto(0.2, 0.5, 1.0);
    for base in aspectos() {
        let de_fabrica = lote(&base, &foto);
        for accent in [Accent::Red, Accent::Amber, Accent::Green, Accent::White] {
            for brand_visible in [None, Some(true), Some(false)] {
                let s = pedals::Settings {
                    accent,
                    brand_visible,
                    ..base.clone()
                };
                assert_eq!(lote(&s, &foto), de_fabrica);
            }
        }
    }
}

/// `transparentBackground`: sin panel; en Vantare, con aro y sombra de texto.
#[test]
fn ajuste_fondo_transparente() {
    let foto = foto(0.2, 0.5, 1.0);
    for base in aspectos() {
        let vantare = base.design_system == Look::Vantare;
        let sin_fondo = lote(
            &pedals::Settings {
                transparent_background: true,
                ..base.clone()
            },
            &foto,
        );
        let ancho = if vantare { 96.0 } else { 108.0 };
        assert!(de_ancho(&lote(&base, &foto), ancho) >= 1);
        assert_eq!(de_ancho(&sin_fondo, ancho), 0, "queda panel");
        assert!(
            !dibujos(&sin_fondo)
                .iter()
                .any(|d| matches!(d, Dibujo::Sombra { .. }))
        );
        assert_eq!(
            de_ancho(&sin_fondo, 18.0),
            if vantare { 3 } else { 0 },
            "aros"
        );
        let copias = dibujos(&sin_fondo)
            .iter()
            .filter(|d| matches!(d, Dibujo::Texto { texto, .. } if texto == "100%"))
            .count();
        assert_eq!(copias, if vantare { 6 } else { 1 });
    }
}

/// `showBrakePeak`: la marca, solo en Vantare y si se pide.
#[test]
fn ajuste_pico_de_frenada() {
    for base in aspectos() {
        for show_brake_peak in [true, false] {
            let s = pedals::Settings {
                show_brake_peak,
                ..base.clone()
            };
            let mut w = widget(&s);
            w.modelo(&foto(0.0, 0.9, 0.0), en(0.0, 1.0));
            let m = w.modelo(&foto(0.0, 0.3, 0.0), en(0.1, 1.0));
            let se_ve = show_brake_peak && s.design_system == Look::Vantare;
            assert_eq!(m["pico_opacidad"], json!(if se_ve { 1.0 } else { 0.0 }));
            if se_ve {
                // 31 + 118 · 0,1 − 1 = 41,8 → 42; en reposo está en 30.
                assert_eq!(m["pico"], json!(12.0));
            }
        }
    }
}

/// `gap`: ensancha el widget y separa las barras; lo que no vale se corrige.
#[test]
fn ajuste_separacion() {
    for (gap, vale) in [
        (0.0, 0.0),
        (2.0, 2.0),
        (5.5, 5.5),
        (12.0, 12.0),
        (99.0, 12.0),
        (-3.0, 0.0),
        (f32::NAN, 2.0),
    ] {
        for base in aspectos() {
            let ancho = if base.design_system == Look::Vantare {
                92.0
            } else {
                104.0
            };
            let s = pedals::Settings { gap, ..base };
            let w = widget(&s);
            assert_eq!(w.tamano().0, ancho + 2.0 * vale, "separación {gap}");
            // Entre la primera y la última barra, dos columnas y dos huecos.
            let lote = lote(&s, &foto(1.0, 1.0, 1.0));
            let barra = if s.design_system == Look::Vantare {
                16.0
            } else {
                12.0
            };
            let x: Vec<f32> = lote
                .operaciones
                .iter()
                .filter_map(|o| match o {
                    Operacion::Colocar { rect, .. } if (rect.ancho - barra).abs() < 0.01 => {
                        Some(rect.x)
                    }
                    _ => None,
                })
                .collect();
            let columna = if s.design_system == Look::Vantare {
                24.0 - 2.0 / 3.0
            } else {
                28.0
            };
            assert_eq!(x.len(), 3);
            assert!(
                (x[2] - x[0] - 2.0 * (columna + vale)).abs() <= 1.0,
                "{gap}: {x:?}"
            );
        }
    }
}

/// Las disposiciones guardadas antes de cada ajuste siguen viéndose igual.
#[test]
fn ajustes_antiguos() {
    let ancho = |guardado: &str| {
        let s: Settings = serde_json::from_str(guardado).expect("ajustes");
        let mut w = (DEFINICION.nuevo)();
        w.ajustar(&s, Preferences::default());
        w.receta(1.0).expect("receta");
        w.tamano().0
    };
    assert_eq!(ancho(r#"{"kind":"pedals"}"#), 108.0);
    assert_eq!(ancho(r#"{"kind":"pedals","gap":8}"#), 120.0);
    assert_eq!(
        ancho(r#"{"kind":"pedals","transparentBackground":true}"#),
        108.0
    );
    assert_eq!(ancho(r#"{"kind":"pedals","designSystem":"vantare"}"#), 96.0);
}

// --------------------------------------------------------------------- datos

/// El relleno pintado mide lo que dice el porcentaje, del 0 al 100 y con zoom.
#[test]
#[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
fn la_barra_mide_lo_que_dice_su_texto() {
    let medidor = texto();
    for s in aspectos() {
        for zoom in [0.6, 1.0, 1.5, 3.0] {
            let mut w = widget(&s);
            let mut escena = Escena::nueva(w.receta(zoom).expect("receta").receta);
            let limites = hueco(s.design_system, Aviso::Ninguno);
            let ancho = {
                let (x, a) = if s.design_system == Look::Vantare {
                    (11.0 + 24.0 / 2.0 - 1.0 / 3.0 - 8.0, 16.0)
                } else {
                    (18.0, 12.0)
                };
                modelo::ajustado(x + a, zoom) - modelo::ajustado(x, zoom)
            };
            for n in 0..=100_u32 {
                let v = f64::from(n) / 100.0;
                let m = w.modelo(&foto(v, v, v), en(f64::from(n), zoom));
                assert_eq!(m["gas_texto"], json!(format!("{n}%")));
                let debe = relleno(Some(v), limites, zoom);
                assert_eq!(PEDALES.map(|p| alto(&m, p)), [debe; 3]);
                let exacto = v * f64::from((limites.1 - limites.0) * zoom);
                assert!((f64::from(debe) - exacto).abs() <= 1.0, "{n} a {zoom}");
                let lote = escena
                    .actualizar(&m, Instante(f64::from(n)), &medidor)
                    .expect("escena");
                let pintado = lote.operaciones.iter().find_map(|o| match o {
                    Operacion::Pintar { dibujos, .. } => dibujos.iter().find_map(|d| match d {
                        Dibujo::Rect {
                            rect: Rect { ancho: w, alto, .. },
                            relleno: Some(p),
                            radios,
                            ..
                        } if (w - ancho).abs() < 0.01 && radios[0] > 0.0 && !invisible(p) => {
                            Some(alto.round() as u32)
                        }
                        _ => None,
                    }),
                    _ => None,
                });
                // En la primera foto también se pinta la pista: a partir de ahí, solo barras.
                if n > 0 {
                    let cambia = debe != relleno(Some(v - 0.01), limites, zoom);
                    assert_eq!(
                        pintado,
                        (cambia && debe > 0).then_some(debe),
                        "{n} % a {zoom}"
                    );
                }
            }
        }
    }
}

fn invisible(p: &Pintura) -> bool {
    matches!(p, Pintura::Solido(Color { a, .. }) if *a <= 0.0)
}

/// Sin un pedal: «—» y la pista vacía, con aviso; los otros siguen.
#[test]
fn un_pedal_sin_dato_no_es_un_cero() {
    for s in aspectos() {
        for falta in [
            Quality::Unavailable,
            Quality::Reliable(f64::NAN),
            Quality::Reliable(f64::INFINITY),
        ] {
            let mut f = foto(0.4, 0.5, 0.6);
            f.state.player.as_mut().expect("jugador").telemetry.brake = falta;
            let mut w = widget(&s);
            w.modelo(&foto(0.4, 0.9, 0.6), en(0.0, 1.0));
            let m = w.modelo(&f, en(0.1, 1.0));
            assert_eq!(m["freno_texto"], "—");
            assert_eq!(alto(&m, "freno"), 0);
            assert_eq!(m["aviso"], "sin_datos");
            assert_eq!(m["pico_opacidad"], json!(0.0), "un pico de algo que falta");
            assert_eq!(
                (&m["gas_texto"], alto(&m, "gas") > 0),
                (&json!("60%"), true)
            );
        }
    }
}

/// Fuera de 0–1 se recorta, como hoy.
#[test]
fn valores_fuera_de_rango() {
    let m = widget(&aspectos()[0]).modelo(&foto(-0.4, 1.7, 0.125), en(0.0, 1.0));
    assert_eq!(
        PEDALES.map(|p| m[format!("{p}_texto")].as_str().map(str::to_owned)),
        ["0%", "100%", "13%"].map(|t| Some(t.to_owned()))
    );
    assert_eq!((alto(&m, "embrague"), alto(&m, "freno")), (0, 118));
}

/// Cada aviso, en los dos idiomas y aspectos, con su texto y su sitio.
#[test]
fn los_avisos_bajan_las_barras_y_no_el_fondo() {
    let viejo = |mut f: Snapshot| {
        f.state.player.as_mut().expect("jugador").telemetry.clutch = Quality::Stale(1.0);
        f
    };
    for s in aspectos() {
        let vantare = s.design_system == Look::Vantare;
        for (lengua, desconectado, antiguos, limitador) in [
            (
                Language::Es,
                "DESCONECTADO",
                ["DATOS", "ANTIGUOS"],
                "LIMITADOR",
            ),
            (
                Language::En,
                "DISCONNECTED",
                ["DATA OUT OF", "DATE"],
                "LIMITER",
            ),
        ] {
            let ver = |f: &Snapshot| widget_en(&s, idioma(lengua)).modelo(f, en(0.0, 1.0));
            for estado in [SourceState::Waiting, SourceState::Lost] {
                let m = ver(&con_estado(foto(1.0, 1.0, 1.0), estado));
                assert_eq!(m["aviso_1"], desconectado);
                assert_eq!(alto(&m, "gas"), 0);
                assert_eq!(m["gas_texto"], "—");
            }
            let m = ver(&viejo(foto(1.0, 1.0, 1.0)));
            if vantare {
                assert_eq!(m["aviso_1"], antiguos.join(" "));
            } else {
                assert_eq!([&m["aviso_1"], &m["aviso_2"]], antiguos);
            }
            // El valor viejo se conserva, avisando; la pista mide menos.
            assert_eq!(m["embrague_texto"], "100%");
            assert_eq!(alto(&m, "embrague"), if vantare { 96 } else { 54 });
            // El limitador manda sobre los demás avisos; en Eficiencia no está.
            let m = ver(&con_limitador(viejo(foto(1.0, 1.0, 1.0))));
            assert_eq!(m["aviso_1"] == limitador, vantare);
            assert_eq!(alto(&m, "gas"), if vantare { 98 } else { 54 });
            let m = ver(&con_limitador(foto(1.0, 1.0, 1.0)));
            assert_eq!(m["aviso"], if vantare { "limitador" } else { "ninguno" });
        }
    }
}

/// Con estos anchos se encoge la letra de los avisos: si cambia la fuente o un
/// texto, hay que copiar aquí los nuevos.
#[test]
fn los_anchos_de_los_avisos_son_los_reales() {
    let medidor = texto();
    let mide = |texto: &str, familia: &str, peso: u16| {
        let fuente = Fuente {
            familia: familia.into(),
            peso,
            tamano: 100.0,
            interletra: 0.0,
            interlinea: 100.0,
            tabulares: true,
            mayusculas: false,
        };
        medidor.medir(texto, &fuente).0 / 100.0
    };
    let mut mal = Vec::new();
    for es in [true, false] {
        for aviso in Aviso::TODOS {
            for linea in aviso.lineas(Look::Vantare, es) {
                let real = mide(linea, "Rajdhani", 600);
                if (real - diseno::ancho_del_aviso(linea)).abs() > 0.002 {
                    mal.push(format!("Rajdhani {linea:?} => {real:.4}"));
                }
            }
            if aviso == Aviso::Limitador {
                continue;
            }
            for linea in aviso.lineas(Look::Eficiencia, es) {
                let real = mide(linea, "Inter", 700);
                if (real - eficiencia::ancho_de_linea(linea)).abs() > 0.002 {
                    mal.push(format!("Inter {linea:?} => {real:.4}"));
                }
            }
        }
    }
    assert!(mal.is_empty(), "{mal:#?}");
}

/// Ningún aviso ni mensaje real acaba en «…», con la separación más estrecha.
#[test]
fn ningun_texto_se_corta() {
    let medidor = texto();
    let revisar = |lote: &Lote, caso: &str| {
        for d in dibujos(lote) {
            if let Dibujo::Texto {
                caja,
                texto,
                fuente,
                ..
            } = d
            {
                let mide = medidor.medir(texto, fuente).0;
                assert!(
                    mide <= caja.ancho + 0.01,
                    "{caso}: «{texto}» mide {mide} en {}",
                    caja.ancho
                );
            }
        }
    };
    for base in aspectos() {
        for gap in [0.0, 2.0, 12.0] {
            for lengua in [Language::Es, Language::En] {
                let s = pedals::Settings {
                    gap,
                    ..base.clone()
                };
                let mut w = widget_en(&s, idioma(lengua));
                let mut viejo = foto(1.0, 1.0, 1.0);
                viejo
                    .state
                    .player
                    .as_mut()
                    .expect("jugador")
                    .telemetry
                    .clutch = Quality::Stale(1.0);
                let mut sin = foto(1.0, 1.0, 1.0);
                sin.state.player = None;
                let mut modelos: Vec<Value> = [
                    viejo,
                    sin,
                    con_estado(foto(1.0, 1.0, 1.0), SourceState::Lost),
                    con_limitador(foto(1.0, 1.0, 1.0)),
                    con_estado(foto(1.0, 1.0, 1.0), SourceState::Paused),
                ]
                .iter()
                .map(|f| w.modelo(f, en(0.0, 1.0)))
                .collect();
                for aviso in [
                    "Esperando al simulador",
                    "Waiting for the simulator",
                    "Inicia sesión en Vantare para ver tus overlays",
                    "Sign in to Vantare to see your overlays",
                ] {
                    let m = w.sin_datos(aviso);
                    let dice: Vec<&str> = m["mensaje"]
                        .as_array()
                        .expect("líneas")
                        .iter()
                        .filter_map(|l| l["texto"].as_str())
                        .collect();
                    assert_eq!(dice.join(" "), aviso);
                    modelos.push(m);
                }
                for m in modelos {
                    let lote = Escena::nueva(w.receta(1.0).expect("receta").receta)
                        .actualizar(&m, Instante(0.0), &medidor)
                        .expect("escena");
                    revisar(&lote, &format!("{:?} {gap} {lengua:?}", s.design_system));
                }
            }
        }
    }
}

// ------------------------------------------------------------- pico y pausa

#[test]
fn el_pico_es_el_de_la_ultima_frenada() {
    let mut pico = Pico::default();
    for v in [0.42, 0.93, 0.42, 0.0] {
        pico.tomar(Some(v));
    }
    assert_eq!(pico.valor, Some(0.93), "se queda al soltar");
    pico.tomar(Some(0.25));
    assert_eq!(pico.valor, Some(0.25), "frenada nueva");
    pico.tomar(None);
    assert_eq!(pico.valor, None);
}

#[test]
fn el_pico_no_pasa_a_otra_carrera_ni_a_otro_coche() {
    for cambio in 0..3 {
        let mut w = widget(&aspectos()[0]);
        w.modelo(&foto(0.0, 0.93, 0.0), en(0.0, 1.0));
        let mut otra = foto(0.0, 0.25, 0.0);
        match cambio {
            0 => otra.epoch += 1,
            1 => otra.state.session.id.0 += 1,
            _ => otra.state.player.as_mut().expect("jugador").car = CarId(77),
        }
        let suelta = widget(&aspectos()[0]).modelo(&otra, en(0.0, 1.0));
        assert_eq!(w.modelo(&otra, en(0.1, 1.0)), suelta, "cambio {cambio}");
    }
}

/// En pausa, lo último en marcha; con otros ajustes, lo mismo con ellos.
#[test]
fn la_pausa_congela_lo_ultimo() {
    for s in aspectos() {
        let mut w = widget(&s);
        w.modelo(&foto(0.0, 0.8, 0.0), en(0.0, 1.0));
        let viva = w.modelo(&foto(0.1, 0.4, 0.6), en(0.1, 1.0));
        let pausa = con_estado(foto(0.0, 0.0, 0.0), SourceState::Paused);
        let mut quieta = w.modelo(&pausa, en(0.2, 1.0));
        assert_eq!(quieta["pausa_texto"], "EN PAUSA");
        (quieta["pausa"], quieta["pausa_texto"]) = (json!(false), json!(""));
        assert_eq!(quieta, viva);
        // Con otros ajustes en plena pausa.
        let otros = pedals::Settings {
            show_brake_peak: false,
            gap: 9.0,
            ..s.clone()
        };
        w.ajustar(&Settings::Pedals(otros), idioma(Language::En));
        let m = w.modelo(&pausa, en(0.3, 1.0));
        assert_eq!(
            (&m["pausa_texto"], &m["gas_texto"]),
            (&json!("PAUSED"), &json!("60%"))
        );
        assert_eq!(m["pico_opacidad"], json!(0.0));
        // Abierto ya en pausa: lo que trae la foto, sin cartel de desconectado.
        let parada = con_estado(foto(0.2, 0.3, 0.4), SourceState::Paused);
        let m = widget(&s).modelo(&parada, en(0.0, 1.0));
        assert_eq!(
            (&m["gas_texto"], &m["aviso"]),
            (&json!("40%"), &json!("ninguno"))
        );
        assert_eq!(m["pausa"], true);
    }
}

// --------------------------------------------------------------- lo que cuesta

/// Al mover un pedal solo se repintan su barra y su número, y llega en esa misma
/// foto: nada se anima.
#[test]
fn mover_un_pedal_solo_repinta_lo_suyo() {
    let medidor = texto();
    for s in aspectos() {
        let mut w = widget(&s);
        let mut escena = Escena::nueva(w.receta(1.0).expect("receta").receta);
        let mut ops = |w: &mut Box<dyn Widget>, f: &Snapshot, t: f64| -> Vec<Operacion> {
            let m = w.modelo(f, en(t, 1.0));
            escena
                .actualizar(&m, Instante(t), &medidor)
                .expect("escena")
                .operaciones
        };
        ops(&mut w, &foto(0.0, 0.9, 0.0), 0.0);
        // Acaba la entrada y queda marcado el pico: desde aquí, solo pedales.
        ops(&mut w, &foto(0.0, 0.5, 0.0), 5.0);
        let solo_pintar = |ops: &[Operacion], cuantas: usize, que: &str| {
            assert_eq!(ops.len(), cuantas, "{que}: {ops:#?}");
            assert!(ops.iter().all(|o| matches!(o, Operacion::Pintar { .. })));
        };
        solo_pintar(&ops(&mut w, &foto(0.0, 0.5, 0.7), 6.0), 2, "gas");
        solo_pintar(&ops(&mut w, &foto(0.0, 0.6, 0.7), 6.1), 2, "freno");
        solo_pintar(&ops(&mut w, &foto(0.3, 0.6, 0.7), 6.2), 2, "embrague");
        solo_pintar(&ops(&mut w, &foto(0.4, 0.7, 0.8), 6.3), 6, "los tres");
        assert!(ops(&mut w, &foto(0.4, 0.7, 0.8), 6.4).is_empty(), "quieto");
        // Cambia por debajo de un punto: se ve lo mismo y no se hace nada.
        assert_eq!(ops(&mut w, &foto(0.401, 0.7, 0.8), 6.5), []);
        // Pasar del máximo mueve además la marca, sin repintarla.
        let mas = ops(&mut w, &foto(0.4, 1.0, 0.8), 6.6);
        let marca = usize::from(s.design_system == Look::Vantare);
        assert_eq!(mas.len(), 2 + marca);
        assert_eq!(
            mas.iter()
                .filter(|o| matches!(o, Operacion::Fijar { .. }))
                .count(),
            marca
        );
    }
}

/// 20 segundos a 60 Hz con 100 coches y los tres pedales moviéndose siempre.
#[test]
#[allow(clippy::cast_precision_loss)]
fn coste_con_100_coches() {
    let medidor = texto();
    for s in aspectos() {
        let mut base = foto(0.0, 0.0, 0.0);
        let coche = base.state.cars[0].clone();
        while base.state.cars.len() < 100 {
            let mut c = coche.clone();
            c.id = CarId(1000 + u32::try_from(base.state.cars.len()).expect("pocos"));
            base.state.cars.push(c);
        }
        let mut w = widget(&s);
        let mut escena = Escena::nueva(w.receta(1.0).expect("receta").receta);
        let (mut ms, mut ops) = (Vec::new(), 0);
        for i in 0..1200_u32 {
            let t = f64::from(i) / 60.0;
            let tele = &mut base.state.player.as_mut().expect("jugador").telemetry;
            tele.clutch = Quality::Reliable(0.5 + 0.5 * (t * 3.0).sin());
            tele.brake = Quality::Reliable(0.5 + 0.5 * (t * 4.1).sin());
            tele.throttle = Quality::Reliable(0.5 + 0.5 * (t * 5.3).cos());
            base.sequence += 1;
            let reloj = Instant::now();
            let m = w.modelo(&base, en(t, 1.0));
            let lote = escena
                .actualizar(&m, Instante(t), &medidor)
                .expect("escena");
            if i > 60 {
                ms.push(reloj.elapsed().as_secs_f64() * 1000.0);
                ops += lote.operaciones.len();
                assert!(lote.operaciones.len() <= 7, "{}", lote.operaciones.len());
            }
        }
        // Con las demás pruebas en marcha algún tramo compite por el procesador:
        // vale la mediana del segundo y medio más tranquilo.
        let mitad = |ms: &[f64]| {
            let mut ms = ms.to_vec();
            ms.sort_by(f64::total_cmp);
            ms[ms.len() / 2]
        };
        let tranquila = ms.chunks(90).map(mitad).fold(f64::MAX, f64::min);
        let mediana = mitad(&ms);
        ms.sort_by(f64::total_cmp);
        println!(
            "{:?}: mediana {mediana:.3} ms (sin competir, {tranquila:.3}), p99 {:.3}, peor {:.3}; \
             {:.1} operaciones por foto",
            s.design_system,
            ms[ms.len() * 99 / 100],
            ms[ms.len() - 1],
            ops as f64 / ms.len() as f64
        );
        if !cfg!(debug_assertions) {
            assert!(tranquila <= 0.3, "mediana {tranquila:.3} ms");
        }
    }
}

/// Una capa de número y una de barra.
fn es_numero(dibujos: &[Dibujo]) -> bool {
    matches!(dibujos, [Dibujo::Texto { .. }])
}
fn es_barra(dibujos: &[Dibujo]) -> bool {
    matches!(dibujos, [Dibujo::Rect { relleno: Some(p), .. }, _] if invisible(p))
}

/// Lo que añade pintar (por software) las tres barras y sus números, que es lo
/// que se repinta con todo en marcha: la misma captura con ellos y sin ellos.
/// Cuenta de más: la captura funde cada capa aparte. Solo informa.
#[test]
fn coste_de_pintar_lo_que_se_mueve() {
    let lienzo = CapturaSoftware::nueva(Fuentes::Paquete).expect("WARP");
    let ruta = std::env::temp_dir().join(format!("pedales-{}.png", std::process::id()));
    for s in aspectos() {
        let completo = lote(&s, &foto(0.3, 0.6, 1.0));
        let solo = |vale: &dyn Fn(&[Dibujo]) -> bool, cuantas: usize| {
            let mut lote = completo.clone();
            lote.operaciones.retain(|o| match o {
                Operacion::Pintar { dibujos, .. } => vale(dibujos),
                _ => true,
            });
            let quedan = lote.operaciones.iter();
            let quedan = quedan.filter(|o| matches!(o, Operacion::Pintar { .. }));
            assert_eq!(quedan.count(), cuantas);
            lote
        };
        let lotes = [
            solo(&|_| false, 0),
            solo(&es_barra, 3),
            solo(&es_numero, 3),
            solo(&|d| es_barra(d) || es_numero(d), 6),
        ];
        let mut tiempos = [const { Vec::new() }; 4];
        for _ in 0..300 {
            for (lote, tiempos) in lotes.iter().zip(&mut tiempos) {
                let reloj = Instant::now();
                lienzo
                    .capturar(lote, Instante(30.0), (108, 182), &ruta)
                    .expect("captura");
                tiempos.push(reloj.elapsed().as_secs_f64() * 1000.0);
            }
        }
        let [nada, barras, numeros, todo] = tiempos.map(|mut t: Vec<f64>| {
            t.sort_by(f64::total_cmp);
            t[t.len() / 2]
        });
        println!(
            "{:?}: pintar añade {:.3} ms (barras {:.3}, números {:.3}) sobre {nada:.3}",
            s.design_system,
            todo - nada,
            barras - nada,
            numeros - nada,
        );
    }
    std::fs::remove_file(ruta).expect("temporal");
}

// --------------------------------------------------------------------- fotos

/// Lo que no está en la referencia, para mirarlo: sale con las fotos de
/// `referencia_en_png` (`VANTARE_FOTOS_WIDGET=pedals=…`), en `otras`. En `x8`,
/// las de la referencia a ocho veces su tamaño.
#[test]
#[allow(
    clippy::cast_possible_truncation,
    clippy::cast_sign_loss,
    clippy::too_many_lines
)]
fn otras_que_no_estan_en_la_referencia_en_png() {
    let Ok(pedido) = std::env::var("VANTARE_FOTOS_WIDGET") else {
        return;
    };
    let mut partes = pedido.splitn(3, '=');
    let (Some("pedals"), Some(_), Some(carpeta)) = (partes.next(), partes.next(), partes.next())
    else {
        return;
    };
    let lienzo = CapturaSoftware::nueva(Fuentes::Paquete).expect("WARP");
    let guardar = |w: &dyn Widget, m: &Value, zoom: f32, escala: f32, ruta: &Path| {
        std::fs::create_dir_all(ruta.parent().expect("carpeta")).expect("carpeta");
        let lote = Escena::nueva(w.receta(zoom).expect("receta").receta)
            .actualizar(m, Instante(0.0), &lienzo.texto)
            .expect("escena");
        let (ancho, alto) = w.tamano();
        let px = |v: f32| (v * zoom * escala).ceil() as u32;
        lienzo
            .capturar_a_escala(&lote, Instante(30.0), (px(ancho), px(alto)), escala, ruta)
            .expect("captura");
    };
    let carpeta = Path::new(carpeta);
    for base in aspectos() {
        let aspecto = base.design_system;
        let nombre = if aspecto == Look::Vantare {
            "vantare"
        } else {
            "eficiencia"
        };
        for (escena, texto) in [("lap", VUELTA), ("clutch", EMBRAGUE), ("default", FABRICA)] {
            let mut w = widget(&base);
            for (i, f) in fotos_de_escena(texto).expect("escena").iter().enumerate() {
                let m = w.modelo(f, en(0.0, 1.0));
                let ruta = carpeta
                    .join("x8")
                    .join(nombre)
                    .join(format!("pedals-{escena}-{:02}.png", i + 1));
                guardar(&*w, &m, 1.0, 8.0, &ruta);
            }
        }
        let otra = |que: &str| carpeta.join("otras").join(format!("{nombre}-{que}.png"));
        let mut viejo = foto(0.3, 0.6, 1.0);
        viejo
            .state
            .player
            .as_mut()
            .expect("jugador")
            .telemetry
            .clutch = Quality::Stale(0.3);
        let mut sin = foto(0.3, 0.6, 1.0);
        sin.state.player.as_mut().expect("jugador").telemetry.clutch = Quality::Unavailable;
        for (lengua, sufijo) in [(Language::Es, "es"), (Language::En, "en")] {
            for (que, f) in [
                ("antiguos", &viejo),
                ("sin-dato", &sin),
                (
                    "desconectado",
                    &con_estado(foto(0.3, 0.6, 1.0), SourceState::Lost),
                ),
                ("limitador", &con_limitador(foto(0.3, 0.6, 1.0))),
                (
                    "pausa",
                    &con_estado(foto(0.3, 0.6, 1.0), SourceState::Paused),
                ),
            ] {
                let mut w = widget_en(&base, idioma(lengua));
                let m = w.modelo(f, en(0.0, 1.0));
                guardar(&*w, &m, 1.0, 1.0, &otra(&format!("{que}-{sufijo}")));
            }
        }
        let w = widget(&base);
        for (que, dice) in [
            ("espera", "Esperando al simulador"),
            (
                "sin-acceso",
                "Inicia sesión en Vantare para ver tus overlays",
            ),
        ] {
            guardar(&*w, &w.sin_datos(dice), 1.0, 1.0, &otra(que));
        }
        for (que, zoom, s) in [
            ("zoom-150", 1.5, base.clone()),
            (
                "transparente",
                1.0,
                pedals::Settings {
                    transparent_background: true,
                    ..base.clone()
                },
            ),
            (
                "separada-neutro",
                1.0,
                pedals::Settings {
                    gap: 12.0,
                    style: Tone::Neutro,
                    ..base.clone()
                },
            ),
        ] {
            let mut w = widget(&s);
            w.modelo(&foto(0.3, 0.8, 1.0), en(0.0, zoom));
            let m = w.modelo(&foto(0.3, 0.6, 1.0), en(0.1, zoom));
            guardar(&*w, &m, zoom, 1.0, &otra(que));
        }
    }
}
