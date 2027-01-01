//! «¿Llego o no llego?»: las tablas del contrato del overlay, la tira del stint,
//! lo que cabe y la lámina de estados.
#![allow(clippy::many_single_char_names, clippy::cast_possible_truncation)]
use std::path::Path;

use serde_json::Value;
use vantare_domain::format::Language;
use vantare_domain::live_strategy::{Alert, Confidence, LiveStrategy, Reason, Verdict};
use vantare_domain::{Quality, SessionKind, Snapshot};

use super::super::DEFINICION;
use super::super::modelo::{Ajustes, Memoria, modelo as calcular};
use super::super::tira::{Meta, Puntos, Tira};
use super::{alto, de_sesion, en, jugador, llego, prefs, t, textos, vantare, widget};
use crate::escena::capas::{Dibujo, Instante, Lote, Operacion};
use crate::escena::{Escena, Medidor};
use crate::plataforma::{CapturaSoftware, Fuentes, Texto};
use crate::widgets::{Momento, Widget};
use vantare_domain::widget_settings::Settings as Todos;
use vantare_domain::widget_settings::fuel_strategy::Settings;
use vantare_domain::widget_settings::look::Look;

const METROS: f64 = 13626.0;

/// La carrera de la maqueta: vuelta 31, parar entre la 38 y la 44.
fn carrera() -> Snapshot {
    llego()[0].clone()
}

fn consejo(cambiar: impl FnOnce(&mut LiveStrategy)) -> Snapshot {
    con_consejo(carrera(), cambiar)
}

fn con_consejo(mut foto: Snapshot, cambiar: impl FnOnce(&mut LiveStrategy)) -> Snapshot {
    let mut s = *jugador(&mut foto).live_strategy.current().expect("consejo");
    cambiar(&mut s);
    jugador(&mut foto).live_strategy = Quality::Estimated(s);
    foto
}

fn llega(s: &mut LiveStrategy) {
    *s = LiveStrategy {
        verdict: Verdict::Finish,
        reason: Reason::Fuel,
        confidence: Confidence::Sure,
        alert: Alert::Finish,
        margin_laps: 2.3,
        race_laps: 8,
        ..LiveStrategy::default()
    };
}

/// Vuelta en curso y por dónde va, en partes de vuelta.
fn en_la_vuelta(mut foto: Snapshot, vuelta: u32, parte: f64) -> Snapshot {
    let coche = jugador(&mut foto).car;
    for c in &mut foto.state.cars {
        if c.id == coche {
            c.laps = Quality::Reliable(vuelta - 1);
            c.lap_distance_m = Quality::Reliable(METROS * parte);
        }
    }
    foto
}

fn con_litros(mut foto: Snapshot, litros: f64) -> Snapshot {
    let j = jugador(&mut foto);
    j.fuel.level_l = Quality::Reliable(litros);
    j.fuel.laps_left = Quality::Reliable(litros / 3.38);
    foto
}

fn sin_energia(mut foto: Snapshot) -> Snapshot {
    let j = jugador(&mut foto);
    j.fuel.energy = Quality::Unavailable;
    j.fuel.energy_per_lap = Quality::Unavailable;
    // Sin nada de energía en la fuente, el coche no la gasta.
    foto.state.capabilities.fuel = vantare_domain::Capability::WithData;
    foto
}

fn ver(foto: &Snapshot, idioma: Language) -> Value {
    widget(&vantare("standard"), idioma).modelo(foto, en(0.0))
}

fn es(foto: &Snapshot) -> Value {
    ver(foto, Language::Es)
}

fn ingles(foto: &Snapshot) -> Value {
    ver(foto, Language::En)
}

fn gratis(foto: &Snapshot, idioma: Language) -> (Value, Ajustes) {
    let mut a = Ajustes::de(&vantare("standard"), prefs(idioma), 1.0);
    a.completo = false;
    (calcular(foto, &a, &mut Memoria::default(), 0.0), a)
}

fn frase(m: &Value) -> String {
    format!("{} {}", t(&m["frase1"]), t(&m["frase2"]))
        .trim()
        .to_owned()
}

fn dice(m: &Value) -> (String, String) {
    (t(&m["titulo"]), t(&m["detalle"]))
}

fn par(a: &str, b: &str) -> (String, String) {
    (a.into(), b.into())
}

// ---- Tabla 2: la frase principal ------------------------------------------

#[test]
fn la_frase_principal_de_cada_veredicto() {
    let sobra = |m: f64| {
        consejo(|s| {
            llega(s);
            s.margin_laps = m;
        })
    };
    let falta = |m: f64, paradas: u32| {
        consejo(|s| {
            s.margin_laps = m;
            s.stops = paradas;
        })
    };
    for (foto, ingles_, espanol) in vec![
        (
            sobra(2.39),
            par("You'll make it", "+2.3 laps"),
            par("Llegas", "te sobran 2,3 vueltas"),
        ),
        (
            sobra(1.04),
            par("You'll make it", "+1 lap"),
            par("Llegas", "te sobra 1 vuelta"),
        ),
        (sobra(0.04), par("You'll make it", ""), par("Llegas", "")),
        (sobra(0.0), par("You'll make it", ""), par("Llegas", "")),
        // Un número que contradice el veredicto no se enseña.
        (sobra(-3.0), par("You'll make it", ""), par("Llegas", "")),
        (
            falta(-0.51, 1),
            par("You're short", "by 0.6 laps"),
            par("No llegas", "por 0,6 vueltas"),
        ),
        (
            falta(-0.6, 0),
            par("You're short", "by 0.6 laps"),
            par("No llegas", "por 0,6 vueltas"),
        ),
        (
            falta(-0.95, 1),
            par("You're short", "by 1 lap"),
            par("No llegas", "por 1 vuelta"),
        ),
        (
            falta(-30.0, 3),
            par("3 stops to go", ""),
            par("Quedan 3 paradas", ""),
        ),
        (
            falta(0.0, 1),
            par("You won't make it", ""),
            par("No llegas", ""),
        ),
        (
            falta(2.0, 1),
            par("You won't make it", ""),
            par("No llegas", ""),
        ),
    ] {
        assert_eq!(dice(&es(&foto)), espanol);
        assert_eq!(dice(&ingles(&foto)), ingles_);
    }
}

// ---- Tabla 3: qué hacer ----------------------------------------------------

/// Lo que cambia, lo que dice en cada idioma y la carga.
type Caso = (
    fn(&mut LiveStrategy),
    &'static str,
    &'static str,
    &'static str,
);

#[test]
fn la_segunda_linea_dice_cuando_parar_y_cuanto_cargar() {
    let casos: [Caso; 7] = [
        (
            |_| {},
            "Para entre la 38 y la 44",
            "Stop laps 38 to 44",
            "42 L y 48 %",
        ),
        (
            |s| s.reason = Reason::NoWindow,
            "Entra cuanto antes",
            "Box as soon as you can",
            "42 L y 48 %",
        ),
        (
            |s| s.alert = Alert::Soon,
            "Entra en la próxima o antes",
            "Box next lap at latest",
            "42 L y 48 %",
        ),
        (|s| s.last_stop_lap = 0, "", "", ""),
        (
            |s| s.first_stop_lap = 31,
            "Para como tarde en la 44",
            "Stop by lap 44",
            "42 L y 48 %",
        ),
        (
            |s| {
                s.first_stop_lap = 44;
                s.fuel_add_l = 41.2;
                s.energy_add = 0.0;
            },
            "Para como tarde en la 44",
            "Stop by lap 44",
            "42 L",
        ),
        (
            |s| s.fuel_add_l = 0.0,
            "Para entre la 38 y la 44",
            "Stop laps 38 to 44",
            "48 %",
        ),
    ];
    for (cambiar, espanol, ingles_, carga) in casos {
        let foto = consejo(cambiar);
        let m = es(&foto);
        assert_eq!(
            (t(&m["linea_izq"]), t(&m["linea_der"])),
            par(espanol, carga)
        );
        assert_eq!(ingles(&foto)["linea_izq"], ingles_);
    }
    assert_eq!(ingles(&carrera())["linea_der"], "42 L and 48%");
}

#[test]
fn en_esta_vuelta_la_cabecera_es_roja_y_la_frase_baja() {
    let foto = consejo(|s| s.alert = Alert::Now);
    let m = es(&foto);
    assert_eq!(
        (&m["roja"], &m["icono"], &m["titulo"]),
        (
            &true.into(),
            &"entra".into(),
            &"Entra en esta vuelta".into()
        )
    );
    assert_eq!(m["linea_izq"], "No llegas por 12,4 vueltas");
    assert_eq!(m["comb_tono"], "rojo");
    assert_eq!(m["motivo"], "");
    assert_eq!(m["apagadas"], Value::Array(Vec::new()), "sin tira");
    assert_eq!(m["bajo"], false, "con la cabecera roja sobra el borde");
    assert_eq!(ingles(&foto)["titulo"], "Box this lap");
    assert_eq!(ingles(&foto)["linea_izq"], "You're short by 12.4 laps");
    // Gratis: el aviso sí; la frase que baja, no.
    let (m, _) = gratis(&foto, Language::Es);
    assert_eq!(m["titulo"], "Entra en esta vuelta");
    assert_eq!(m["linea_izq"], "");
}

#[test]
fn con_una_parada_evitable_se_dice_el_ahorro() {
    let foto = consejo(|s| s.saving_per_lap = 0.031);
    assert_eq!(es(&foto)["motivo"], "O ahorra un 3 % por vuelta y no pares");
    assert_eq!(
        ingles(&foto)["motivo"],
        "Or save 3% a lap and skip the stop"
    );
    for cambiar in [
        (|s: &mut LiveStrategy| s.saving_per_lap = 0.0) as fn(&mut LiveStrategy),
        |s| {
            s.saving_per_lap = 0.03;
            s.stops = 2;
        },
    ] {
        assert_eq!(es(&consejo(cambiar))["motivo"], "");
    }
}

// ---- Tabla 4: el motivo ----------------------------------------------------

const MOTIVOS: [(Reason, &str, &str); 11] = [
    (Reason::Fuel, "Calculando", "Working it out"),
    (Reason::Energy, "Calculando", "Working it out"),
    (
        Reason::FuelOnly,
        "Falta la energía: solo miro la gasolina",
        "No energy data: checking fuel only",
    ),
    (
        Reason::FewLaps,
        "Necesito alguna vuelta limpia más",
        "I need a few more clean laps",
    ),
    (
        Reason::Neutral,
        "Coche de seguridad: espero",
        "Safety car: waiting",
    ),
    (
        Reason::Rain,
        "Cambia la lluvia: vuelvo a medir",
        "Rain is changing: measuring again",
    ),
    (
        Reason::Confirming,
        "Parece que llegas: confirmando",
        "Should make it: confirming",
    ),
    (
        Reason::Leader,
        "Quizá una vuelta más: falta el líder",
        "One more lap? Waiting for the leader",
    ),
    (
        Reason::Pits,
        "Te lo digo al salir de boxes",
        "I'll tell you when you leave the pits",
    ),
    (Reason::NoWindow, "Calculando", "Working it out"),
    (Reason::Other, "Calculando", "Working it out"),
];

#[test]
fn sin_veredicto_el_motivo_es_la_frase_y_no_hay_numeros_de_consejo() {
    for (razon, espanol, ingles_) in MOTIVOS {
        let foto = consejo(|s| {
            s.verdict = Verdict::None;
            s.reason = razon;
        });
        for (m, texto) in [(es(&foto), espanol), (ingles(&foto), ingles_)] {
            assert_eq!(frase(&m), texto, "{razon:?}");
            assert_eq!(dice(&m), par("", ""));
            assert_eq!(
                (t(&m["linea_izq"]), t(&m["linea_der"]), t(&m["motivo"])),
                (String::new(), String::new(), String::new())
            );
            assert_eq!(m["hay_confianza"], false);
        }
        // El motivo es de pago: gratis solo dice que está calculando.
        assert_eq!(frase(&gratis(&foto, Language::Es).0), "Calculando");
    }
}

#[test]
fn con_veredicto_solo_los_avisos_ocupan_el_sitio_de_la_tira() {
    for (razon, espanol, _) in MOTIVOS {
        let foto = consejo(|s| s.reason = razon);
        let m = es(&foto);
        let aviso = !matches!(
            razon,
            Reason::Fuel | Reason::Energy | Reason::NoWindow | Reason::Other
        );
        assert_eq!(
            t(&m["motivo"]),
            if aviso { espanol } else { "" },
            "{razon:?}"
        );
        assert_eq!(
            m["quedan"].as_array().is_some_and(Vec::is_empty),
            aviso,
            "{razon:?}"
        );
    }
}

#[test]
fn mientras_confirma_que_llegas_no_dice_que_no_llegas() {
    // Como lo publica el núcleo: en espera, sin vuelta ni carga.
    let espera = consejo(|s| {
        s.held = true;
        s.age_s = 25.0;
        s.reason = Reason::Confirming;
        s.first_stop_lap = 0;
        s.last_stop_lap = 0;
        s.stops = 0;
        s.fuel_add_l = 0.0;
        s.energy_add = 0.0;
    });
    let sin_veredicto = consejo(|s| {
        s.verdict = Verdict::None;
        s.reason = Reason::Confirming;
    });
    for idioma in [Language::Es, Language::En] {
        assert_eq!(ver(&espera, idioma), ver(&sin_veredicto, idioma));
        assert_eq!(gratis(&espera, idioma).0, gratis(&sin_veredicto, idioma).0);
    }
    let m = es(&espera);
    assert_eq!(frase(&m), "Parece que llegas: confirmando");
    assert_eq!(dice(&m), par("", ""), "ni «No llegas» ni «por N vueltas»");
    assert_eq!(frase(&gratis(&espera, Language::Es).0), "Calculando");
}

// ---- Tablas 1, 5 y 6 --------------------------------------------------------

#[test]
fn en_espera_se_atenua_y_dice_el_motivo_y_la_edad() {
    let espera = |edad: f64, razon: Reason| {
        consejo(|s| {
            s.held = true;
            s.age_s = edad;
            s.reason = razon;
        })
    };
    let m = es(&espera(25.4, Reason::Neutral));
    assert_eq!(m["atenuado"], true);
    assert_eq!(m["motivo"], "Coche de seguridad: espero");
    assert_eq!(m["edad"], "hace 25 s");
    assert_eq!(m["titulo"], "No llegas", "los números se pueden enseñar");
    assert_eq!(ingles(&espera(25.4, Reason::Neutral))["edad"], "25 s ago");
    assert_eq!(es(&espera(9.9, Reason::Rain))["edad"], "");
    assert_eq!(
        es(&espera(3.0, Reason::Fuel))["motivo"],
        "Manda la gasolina"
    );
}

#[test]
fn con_datos_viejos_no_hay_consejo_ni_numeros() {
    let mut foto = carrera();
    let s = *jugador(&mut foto).live_strategy.current().expect("consejo");
    for veredicto in [Verdict::Finish, Verdict::Stop] {
        jugador(&mut foto).live_strategy = Quality::Stale(LiveStrategy {
            verdict: veredicto,
            ..s
        });
        for (m, texto) in [
            (es(&foto), "Sin datos del juego"),
            (ingles(&foto), "No game data"),
        ] {
            assert_eq!(frase(&m), texto);
            assert!(
                !textos(&m)
                    .iter()
                    .any(|t| t.chars().any(|c| c.is_ascii_digit())),
                "{m}"
            );
            assert!(!textos(&m).iter().any(|t| t.contains("Llegas")));
        }
    }
    // Sin consejo publicado: como si aún no lo hubiera, sin motivo.
    jugador(&mut foto).live_strategy = Quality::Unavailable;
    let m = es(&foto);
    assert_eq!(frase(&m), "Calculando");
    assert_eq!(m["comb_nivel"], "47,7 L");
}

#[test]
fn la_confianza_son_barras() {
    for (confianza, barras) in [
        (Confidence::Sure, "alta"),
        (Confidence::Probable, "media"),
        (Confidence::Indicative, "baja"),
    ] {
        let m = es(&consejo(|s| s.confidence = confianza));
        assert_eq!(
            (&m["hay_confianza"], &m["confianza"]),
            (&true.into(), &barras.into())
        );
    }
}

// ---- Gratis, energía y alto --------------------------------------------------

#[test]
fn gratis_ensena_la_respuesta_y_los_recursos_y_nada_de_pago() {
    let (m, _) = gratis(&consejo(|s| s.saving_per_lap = 0.03), Language::Es);
    assert_eq!(dice(&m), par("No llegas", "por 12,4 vueltas"));
    assert_eq!(m["hay_confianza"], true);
    assert_eq!(
        (&m["comb_nivel"], &m["ene_nivel"]),
        (&"47,7 L".into(), &"57,0 %".into())
    );
    for campo in ["linea_izq", "linea_der", "motivo", "edad", "stint"] {
        assert_eq!(m[campo], "", "{campo}");
    }
    for campo in ["apagadas", "quedan", "ventana", "sin_gasolina", "ahora"] {
        assert_eq!(m[campo], Value::Array(Vec::new()), "{campo}");
    }
}

/// Lo gratis, visto como lo ve el anfitrión: nadie le ha dado lo de pago.
fn widget_gratis(ajustes: &Settings) -> Box<dyn Widget> {
    let mut w = (DEFINICION.nuevo)();
    w.ajustar(&Todos::FuelStrategy(ajustes.clone()), prefs(Language::Es));
    w
}

/// La misma foto con otros datos de pago: cuándo parar, cuántas veces, cuánto
/// cargar, ahorro, motivo, edad y el repostaje.
fn otro_pago(mut foto: Snapshot) -> Snapshot {
    let j = jugador(&mut foto);
    if let Some(mut s) = j.live_strategy.current().copied() {
        s.first_stop_lap += 3;
        s.last_stop_lap += 7;
        s.fuel_add_l += 41.0;
        s.energy_add += 0.21;
        s.saving_per_lap += 0.04;
        if s.stops >= 2 {
            s.stops += 4;
        } else if s.verdict == Verdict::Stop {
            s.stops = 2;
        }
        s.age_s += 33.0;
        if s.alert != Alert::Now && s.verdict != Verdict::Finish {
            s.alert = if s.alert == Alert::Soon {
                Alert::Short
            } else {
                Alert::Soon
            };
        }
        if s.reason != Reason::Other {
            s.reason = Reason::Rain;
        }
        j.live_strategy = match j.live_strategy {
            Quality::Stale(_) => Quality::Stale(s),
            _ => Quality::Estimated(s),
        };
    }
    foto
}

#[test]
fn sin_derecho_nada_de_pago_llega_al_modelo() {
    let mut fotos = llego();
    fotos.push(consejo(|s| {
        s.stops = 3;
        s.margin_laps = -60.0;
    }));
    fotos.push(consejo(|s| {
        s.held = true;
        s.age_s = 40.0;
    }));
    fotos.push(consejo(|s| s.alert = Alert::Now));
    fotos.push(consejo(|s| s.verdict = Verdict::None));
    fotos.push(de_sesion(carrera(), SessionKind::Practice));
    let mut pausa = carrera();
    pausa.state.source_state = vantare_domain::SourceState::Paused;
    fotos.push(pausa);
    // Aunque el documento pida Eficiencia, que enseña paradas, cargas e historial.
    let eficiencia = Settings {
        design_system: Look::Eficiencia,
        history_rows: 8,
        ..Settings::default()
    };
    for ajustes in [vantare("standard"), vantare("expanded"), eficiencia] {
        for (i, foto) in fotos.iter().enumerate() {
            let mut a = widget_gratis(&ajustes);
            let mut b = widget_gratis(&ajustes);
            let m = a.modelo(foto, en(0.0));
            assert_eq!(m, b.modelo(&otro_pago(foto.clone()), en(0.0)), "foto {i}");
            assert!(m["talla"].as_str().expect("talla").starts_with("gratis"));
            for campo in ["linea_izq", "linea_der", "motivo", "edad", "stint"] {
                assert_eq!(m[campo], "", "foto {i}: {campo}");
            }
            for campo in [
                "apagadas",
                "quedan",
                "ventana",
                "sin_gasolina",
                "verdes_hechas",
                "verdes",
                "verdes_sobran",
                "ahora",
            ] {
                assert_eq!(m[campo], Value::Array(Vec::new()), "foto {i}: {campo}");
            }
            assert_eq!(
                (&m["bandera"], &m["carga_barra"]),
                (&false.into(), &false.into())
            );
            for campo in ["historial", "paradas", "necesario", "meta"] {
                assert!(m.get(campo).is_none(), "foto {i}: {campo} de Eficiencia");
            }
        }
    }
}

#[test]
fn sin_derecho_el_repostaje_no_dice_cuanto_se_carga() {
    let boxes = llego()
        .into_iter()
        .find(|f| es(f)["titulo"] == "Repostando")
        .expect("escena de repostaje");
    let m = widget_gratis(&vantare("standard")).modelo(&boxes, en(0.0));
    assert_eq!(m["titulo"], "Repostando");
    for campo in ["detalle", "linea_izq", "linea_der", "motivo"] {
        assert_eq!(m[campo], "", "{campo}");
    }
    assert_eq!(
        (&m["carga_barra"], &m["carga_largo"]),
        (&false.into(), &0.into())
    );
}

#[test]
fn sin_derecho_varias_paradas_solo_es_no_llegas() {
    let foto = consejo(|s| {
        s.stops = 3;
        s.margin_laps = -60.0;
    });
    let m = widget_gratis(&vantare("standard")).modelo(&foto, en(0.0));
    assert_eq!(dice(&m), par("No llegas", "por 60,0 vueltas"));
}

#[test]
fn ganar_y_perder_lo_de_pago_cambia_el_mismo_widget() {
    let eficiencia = Settings {
        design_system: Look::Eficiencia,
        ..Settings::default()
    };
    let mut w = widget_gratis(&eficiencia);
    let pausa = {
        let mut f = carrera();
        f.state.source_state = vantare_domain::SourceState::Paused;
        f
    };
    let gratis = w.modelo(&carrera(), en(0.0));
    assert_eq!(gratis["talla"], "gratis");
    assert!(!w.completar(false), "ya estaba sin ello");
    assert!(w.completar(true));
    assert!(w.modelo(&carrera(), en(1.0)).get("historial").is_some());
    assert_eq!(w.tamano().0, 523.0, "su aspecto guardado vuelve");
    assert!(w.completar(false));
    // En pausa, la tabla de cuando había Pro ya no existe.
    let m = w.modelo(&pausa, en(2.0));
    assert!(m.get("historial").is_none(), "{m}");
    assert_eq!(m["linea_izq"], "");
    assert_eq!(w.tamano().0, 300.0);
}

#[test]
fn el_alto_solo_depende_de_la_energia_y_de_lo_de_pago() {
    let texto = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    let estados = [
        carrera(),
        consejo(llega),
        consejo(|s| s.alert = Alert::Now),
        consejo(|s| {
            s.held = true;
            s.reason = Reason::Neutral;
            s.age_s = 40.0;
        }),
        consejo(|s| s.verdict = Verdict::None),
        consejo(|s| s.saving_per_lap = 0.05),
    ];
    let w = widget(&vantare("standard"), Language::Es);
    for foto in &estados {
        assert_eq!(alto(&*w, &es(foto), &texto), 113.0);
        let sin = es(&sin_energia(foto.clone()));
        assert_eq!(sin["hay_energia"], false, "{sin}");
        assert_eq!(alto(&*w, &sin, &texto), 96.0);
        assert_eq!(alto(&*w, &gratis(foto, Language::Es).0, &texto), 79.0);
        let sin = gratis(&sin_energia(foto.clone()), Language::Es).0;
        assert_eq!(alto(&*w, &sin, &texto), 62.0);
    }
}

// ---- La tira ------------------------------------------------------------------

/// Extremos en `x` de cada cuadrado de un color.
fn cuadrados(puntos: &[f32]) -> Vec<(f32, f32)> {
    // Cada contorno son 16 puntos y vuelve al primero.
    puntos
        .chunks(34)
        .map(|c| {
            c.chunks(2)
                .fold((f32::MAX, f32::MIN), |(a, b), p| (a.min(p[0]), b.max(p[0])))
        })
        .collect()
}

fn puntos(m: &Value, campo: &str) -> Vec<f32> {
    m[campo]
        .as_array()
        .expect(campo)
        .iter()
        .map(|v| v.as_f64().expect("número") as f32)
        .collect()
}

fn parada(vuelta: u32, hechas: u32, primera: u32, ultima: u32, se_acaba: Option<f64>) -> Puntos {
    Tira {
        vuelta,
        hechas,
        meta: Meta::Parada {
            primera,
            ultima,
            se_acaba,
        },
        numero: false,
    }
    .puntos()
}

fn cerca(a: f32, b: f64) {
    assert!((f64::from(a) - b).abs() < 0.01, "{a} y {b}");
}

/// Vuelta 31 al 30 % y 14,1 vueltas en el depósito: se acaba al 40 % de la 45.
#[test]
fn el_cuadrado_rojo_se_llena_hasta_donde_se_acaba_la_gasolina() {
    let mut foto = carrera();
    jugador(&mut foto).fuel.energy = Quality::Reliable(0.95);
    let m = es(&con_litros(en_la_vuelta(foto, 31, 0.3), 14.1 * 3.38));
    let (hechas, gris, ambar, rojo) = (
        cuadrados(&puntos(&m, "apagadas")),
        cuadrados(&puntos(&m, "quedan")),
        cuadrados(&puntos(&m, "ventana")),
        cuadrados(&puntos(&m, "sin_gasolina")),
    );
    // 12 hechas y el fondo del cuadrado a medias; de la 31 a la 37; de la 38 a la 44.
    assert_eq!((hechas.len(), gris.len(), ambar.len()), (13, 7, 7), "{m}");
    assert_eq!(rojo.len(), 1);
    let entero = hechas[12].1 - hechas[12].0;
    cerca((rojo[0].1 - rojo[0].0) / entero, 0.4);
    assert_eq!(rojo[0].0, hechas[12].0);
    assert!(rojo[0].0 > ambar[6].1, "detrás de las naranjas");
}

/// Con la reserva de por medio, las vueltas enteras van en rojo completas.
#[test]
fn entre_la_parada_y_el_vacio_las_vueltas_enteras_son_rojas() {
    let p = parada(31, 0, 38, 42, Some(44.4));
    let rojo = cuadrados(&p.sin_gasolina);
    assert_eq!(rojo.len(), 3, "la 43 y la 44 enteras y el 40 % de la 45");
    cerca(rojo[0].1 - rojo[0].0, p.ancho);
    cerca(rojo[2].1 - rojo[2].0, p.ancho * 0.4);
    // Sin saber dónde se acaba, nada rojo.
    let p = parada(31, 0, 38, 42, None);
    assert_eq!((p.sin_gasolina.len(), p.apagadas.len()), (0, 0));
}

#[test]
fn sin_la_posicion_en_la_vuelta_no_se_pinta_el_relleno() {
    let mut foto = carrera();
    for c in &mut foto.state.cars {
        c.lap_distance_m = Quality::Unavailable;
    }
    let m = es(&foto);
    assert_eq!(puntos(&m, "sin_gasolina"), Vec::<f32>::new());
    assert_ne!(puntos(&m, "ventana"), Vec::<f32>::new());
}

#[test]
fn sin_las_vueltas_del_stint_la_tira_empieza_en_la_que_va() {
    let mut foto = sin_numero(carrera());
    jugador(&mut foto).stint.laps = Quality::Unavailable;
    let m = es(&foto);
    let gris = cuadrados(&puntos(&m, "quedan"));
    cerca(gris[0].0, 2.0);
    // Solo queda el fondo del cuadrado a medias.
    assert_eq!(cuadrados(&puntos(&m, "apagadas")).len(), 1);
}

#[test]
fn llegando_van_la_bandera_y_las_que_sobran_con_su_fraccion() {
    let p = Tira {
        vuelta: 32,
        hechas: 10,
        meta: Meta::Llegada {
            ultima: 39,
            sobran: 2.3,
        },
        numero: false,
    }
    .puntos();
    assert_eq!(cuadrados(&p.verdes_hechas).len(), 10);
    assert_eq!(cuadrados(&p.verdes).len(), 8);
    let sobran = cuadrados(&p.verdes_sobran);
    assert_eq!(sobran.len(), 3);
    cerca(sobran[2].1 - sobran[2].0, p.ancho * 0.3);
    let bandera = p.bandera.expect("bandera");
    assert!(cuadrados(&p.verdes)[7].1 < bandera && bandera + 13.0 < sobran[0].0);
    cerca(cuadrados(&p.apagadas)[0].1, 2.0 + 238.0);
}

/// Con stints largos: primero se van las hechas y luego cada cuadrado vale
/// varias vueltas, sin bajar de 3 puntos ni salirse.
#[test]
fn un_stint_largo_cabe_siempre() {
    for (vueltas, hechas) in [(60, 0), (60, 30), (60, 59), (120, 0), (120, 60), (400, 200)] {
        for vuelta in [hechas + 1, hechas + 1 + (vueltas - hechas) / 2, vueltas] {
            let tiras = [
                parada(
                    vuelta,
                    vuelta - 1,
                    vueltas - 5,
                    vueltas,
                    Some(f64::from(vueltas) + 2.4),
                ),
                Tira {
                    vuelta,
                    hechas: vuelta - 1,
                    meta: Meta::Llegada {
                        ultima: vueltas,
                        sobran: 3.4,
                    },
                    numero: false,
                }
                .puntos(),
            ];
            for p in tiras {
                assert!(
                    p.ancho >= 3.0 - 1e-9,
                    "{vueltas} en la {vuelta}: {}",
                    p.ancho
                );
                assert!(p.cuadrados <= 48);
                assert_ne!(p.ahora, Vec::<f32>::new(), "la que va se ve");
                for lista in [
                    &p.apagadas,
                    &p.quedan,
                    &p.ventana,
                    &p.sin_gasolina,
                    &p.verdes_hechas,
                    &p.verdes,
                    &p.verdes_sobran,
                ] {
                    assert!(lista.len() <= 4096);
                    for (a, b) in cuadrados(lista) {
                        assert!(a >= 1.99 && b <= 240.01, "{a}..{b}");
                    }
                }
            }
        }
    }
    // 60 con 30 hechas: se recortan hechas y cada cuadrado sigue siendo una vuelta.
    let p = parada(31, 30, 55, 60, None);
    assert_eq!(p.cuadrados, 48);
    // 120 por delante: no caben de una en una.
    let p = parada(1, 0, 110, 120, None);
    assert_eq!(p.cuadrados, 40);
}

#[test]
fn al_cruzar_meta_la_tira_no_salta() {
    let antes = parada(31, 12, 38, 44, Some(44.4));
    let despues = parada(32, 13, 38, 44, Some(44.4));
    assert_eq!(antes.cuadrados, despues.cuadrados);
    assert_eq!(antes.ventana, despues.ventana);
    assert_eq!(antes.sin_gasolina, despues.sin_gasolina);
    assert!(despues.ahora != antes.ahora, "avanza el borde");
    // «Llegas»: el coche ya cuenta la vuelta nueva y el consejo aún es el viejo.
    let foto = con_consejo(en_la_vuelta(carrera(), 32, 0.99), llega);
    let mut w = widget(&vantare("standard"), Language::Es);
    let a = w.modelo(&foto, en(0.0));
    let mut cruzada = en_la_vuelta(foto.clone(), 33, 0.0);
    jugador(&mut cruzada).stint.laps = Quality::Reliable(13);
    let b = w.modelo(&cruzada, en(0.1));
    assert_eq!(a["bandera_x"], b["bandera_x"]);
    assert_eq!(a["verdes_sobran"], b["verdes_sobran"]);
    let c = w.modelo(&con_consejo(cruzada.clone(), |s| s.race_laps = 7), en(0.2));
    assert_eq!(a["bandera_x"], c["bandera_x"]);
    // Si de verdad hay una vuelta más, se acepta pasado el margen.
    w.modelo(&cruzada, en(0.3));
    let d = w.modelo(&cruzada, en(1.2));
    assert_ne!(a["verdes"], d["verdes"]);
}

#[test]
fn el_ruido_del_consumo_no_mueve_el_punto() {
    let mut w = widget(&vantare("standard"), Language::Es);
    let foto = |litros| con_litros(carrera(), litros);
    let a = w.modelo(&foto(47.7), en(0.0));
    let b = w.modelo(&foto(47.55), en(0.2));
    assert_eq!(a["sin_gasolina"], b["sin_gasolina"]);
    let c = w.modelo(&foto(46.9), en(0.4));
    assert_ne!(a["sin_gasolina"], c["sin_gasolina"]);
}

#[test]
fn si_cambia_el_recurso_que_manda_el_punto_le_sigue() {
    let mut w = widget(&vantare("standard"), Language::Es);
    let a = w.modelo(&carrera(), en(0.0));
    assert_eq!(a["manda"], "combustible");
    let mut energia = carrera();
    // 0,546 / 0,039 = 14,0 vueltas: apenas 0,1 menos que la gasolina.
    jugador(&mut energia).fuel.energy = Quality::Reliable(0.546);
    let b = w.modelo(&energia, en(0.2));
    assert_eq!(b["manda"], "energia");
    let rojo = |m: &Value| {
        let c = cuadrados(&puntos(m, "sin_gasolina"));
        c.iter().map(|(a, b)| b - a).sum::<f32>()
    };
    assert!(rojo(&b) < rojo(&a), "{} y {}", rojo(&a), rojo(&b));
}

// ---- El número de stint ----------------------------------------------------

/// Con las paradas hechas que se digan.
fn con_paradas(mut foto: Snapshot, paradas: Quality<u32>) -> Snapshot {
    let coche = jugador(&mut foto).car;
    for c in &mut foto.state.cars {
        if c.id == coche {
            c.pit_stops = paradas;
        }
    }
    foto
}

fn sin_numero(foto: Snapshot) -> Snapshot {
    con_paradas(foto, Quality::Unavailable)
}

/// Los cuadrados de todos los colores, de izquierda a derecha.
fn tira_entera(m: &Value) -> Vec<(f32, f32)> {
    let mut todos: Vec<_> = [
        "apagadas",
        "quedan",
        "ventana",
        "sin_gasolina",
        "verdes_hechas",
        "verdes",
        "verdes_sobran",
    ]
    .iter()
    .flat_map(|campo| cuadrados(&puntos(m, campo)))
    .collect();
    todos.sort_by(|a, b| a.0.total_cmp(&b.0));
    todos
}

fn extremos(m: &Value) -> (f32, f32) {
    tira_entera(m)
        .iter()
        .fold((f32::MAX, f32::MIN), |(a, b), c| (a.min(c.0), b.max(c.1)))
}

#[test]
fn el_numero_de_stint_va_delante_de_la_tira_y_le_quita_solo_su_hueco() {
    for foto in [carrera(), consejo(llega)] {
        let sin = es(&sin_numero(foto.clone()));
        assert_eq!(sin["stint"], "");
        let (izquierda, derecha) = extremos(&sin);
        cerca(izquierda, 2.0);
        for (paradas, texto) in [(0, "S1"), (1, "S2"), (11, "S12"), (98, "S99")] {
            let foto = con_paradas(foto.clone(), Quality::Reliable(paradas));
            let m = es(&foto);
            assert_eq!(m["stint"], texto);
            assert_eq!(ingles(&foto)["stint"], texto);
            let (a, b) = extremos(&m);
            cerca(a, 2.0 + 23.0);
            cerca(b, f64::from(derecha));
        }
        // Con tres cifras no cabe: como si no se supiera.
        assert_eq!(es(&con_paradas(foto, Quality::Reliable(99))), sin);
    }
}

#[test]
fn donde_no_hay_tira_no_hay_numero_de_stint() {
    for (caso, foto) in [
        ("entra", consejo(|s| s.alert = Alert::Now)),
        ("aviso", consejo(|s| s.reason = Reason::Rain)),
        ("sin veredicto", consejo(|s| s.verdict = Verdict::None)),
        ("repostando", llego()[5].clone()),
        ("práctica", de_sesion(carrera(), SessionKind::Practice)),
        ("esperando", Snapshot::default()),
    ] {
        assert_eq!(es(&foto)["stint"], "", "{caso}");
    }
    let foto = con_paradas(carrera(), Quality::Reliable(11));
    assert_eq!(gratis(&foto, Language::Es).0["stint"], "");
}

/// El rectángulo de la capa que pinta un texto, en píxeles del panel.
fn sitio(lote: &Lote, texto: &str) -> (f32, f32) {
    let id = lote
        .operaciones
        .iter()
        .find_map(|o| match o {
            Operacion::Pintar { id, dibujos } => dibujos
                .iter()
                .any(|d| matches!(d, Dibujo::Texto { texto: t, .. } if t == texto))
                .then_some(*id),
            _ => None,
        })
        .unwrap_or_else(|| panic!("«{texto}» no se pinta"));
    lote.operaciones
        .iter()
        .find_map(|o| match o {
            Operacion::Colocar { id: i, rect } if *i == id => Some((rect.x, rect.ancho)),
            _ => None,
        })
        .expect("colocado")
}

#[test]
fn el_numero_de_stint_cabe_y_la_tira_no_lo_pisa_con_ningun_zoom() {
    let medidor = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    let foto = con_paradas(carrera(), Quality::Reliable(87));
    // Sin vueltas hechas la primera es la que va: su borde es lo que más sale.
    let mut primera = foto.clone();
    jugador(&mut primera).stint.laps = Quality::Unavailable;
    for zoom in [1.0, 1.25, 1.5] {
        for foto in [&foto, &primera] {
            let mut w = widget(&vantare("standard"), Language::Es);
            let m = w.modelo(foto, Momento { zoom, ..en(0.0) });
            let lote = Escena::nueva(w.receta(zoom).expect("receta").receta)
                .actualizar(&m, Instante(0.0), &medidor)
                .expect("escena");
            let (x, ancho) = sitio(&lote, "S88");
            let letras = mide(&lote, "S88", &medidor);
            assert!(letras <= ancho, "{zoom}: {letras} en {ancho}");
            // La tira va 2 puntos antes del margen de 11; su borde sobresale 1,5.
            let mut puntos_x = extremos(&m).0;
            for p in puntos(&m, "ahora").chunks(2) {
                puntos_x = puntos_x.min(p[0] - 0.75);
            }
            let tira = (9.0 + puntos_x) * zoom;
            assert!(x + letras < tira, "{zoom}: {} y {tira}", x + letras);
        }
    }
}

// ---- Que quepa --------------------------------------------------------------

fn pintar(m: &Value, idioma: Language, medidor: &Texto) -> Lote {
    let w = widget(&vantare("standard"), idioma);
    Escena::nueva(w.receta(1.0).expect("receta").receta)
        .actualizar(m, Instante(0.0), medidor)
        .expect("escena")
}

/// Lo que mide de verdad un texto del modelo con la letra con la que se pinta.
fn mide(lote: &Lote, texto: &str, medidor: &Texto) -> f32 {
    lote.operaciones
        .iter()
        .filter_map(|o| match o {
            Operacion::Pintar { dibujos, .. } => Some(dibujos),
            _ => None,
        })
        .flatten()
        .find_map(|d| match d {
            Dibujo::Texto {
                texto: t, fuente, ..
            } if t == texto => Some(medidor.medir(t, fuente).0),
            _ => None,
        })
        .unwrap_or_else(|| panic!("«{texto}» no se pinta"))
}

#[test]
fn los_textos_mas_largos_caben_sin_montarse() {
    let medidor = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    let largo = |foto: Snapshot| en_la_vuelta(foto, 131, 0.3);
    let ventana = |s: &mut LiveStrategy| {
        s.first_stop_lap = 138;
        s.last_stop_lap = 144;
        s.fuel_add_l = 110.0;
        s.energy_add = 1.0;
        s.margin_laps = -88.8;
    };
    let mut fotos = vec![
        largo(consejo(ventana)),
        largo(consejo(|s| {
            llega(s);
            s.margin_laps = 88.8;
        })),
        largo(consejo(|s| {
            s.stops = 12;
            ventana(s);
        })),
    ];
    for alerta in [Alert::Now, Alert::Soon] {
        fotos.push(largo(consejo(|s| {
            ventana(s);
            s.alert = alerta;
        })));
    }
    fotos.push(largo(consejo(|s| {
        ventana(s);
        s.reason = Reason::NoWindow;
    })));
    fotos.push(largo(consejo(|s| {
        ventana(s);
        s.first_stop_lap = 100;
    })));
    fotos.push(largo(consejo(|s| {
        ventana(s);
        s.saving_per_lap = 0.12;
    })));
    for (razon, ..) in MOTIVOS {
        fotos.push(consejo(|s| {
            s.reason = razon;
            s.held = true;
            s.age_s = 999.0;
        }));
        fotos.push(consejo(|s| {
            s.verdict = Verdict::None;
            s.reason = razon;
        }));
    }
    fotos.push(llego()[5].clone());
    fotos.push(de_sesion(llego()[4].clone(), SessionKind::Practice));
    fotos.push(de_sesion(llego()[4].clone(), SessionKind::Qualifying));
    for idioma in [Language::Es, Language::En] {
        for foto in &fotos {
            let m = ver(foto, idioma);
            let lote = pintar(&m, idioma, &medidor);
            let ancho = |campo: &str| {
                let texto = t(&m[campo]);
                if texto.is_empty() {
                    0.0
                } else {
                    mide(&lote, &texto, &medidor)
                }
            };
            // La cabecera: de 43 hasta las barras de confianza, en 234.
            let cabecera = ancho("titulo") + 8.0 + ancho("detalle");
            assert!(cabecera <= 186.0, "{idioma:?} {cabecera}: {m}");
            for campo in ["frase1", "frase2"] {
                assert!(ancho(campo) <= 206.0, "{idioma:?} {campo} {}", ancho(campo));
            }
            for (a, b) in [("linea_izq", "linea_der"), ("motivo", "edad")] {
                let juntos = ancho(a) + 6.0 + ancho(b);
                assert!(juntos <= 238.0, "{idioma:?} {juntos}: {} | {}", m[a], m[b]);
            }
            for (fila, campos) in [("comb", 3), ("ene", 3)] {
                for campo in &["nivel", "vuelta", "resta"][..campos] {
                    let campo = format!("{fila}_{campo}");
                    if m["hay_energia"] == true || fila == "comb" {
                        assert!(ancho(&campo) <= 57.3, "{idioma:?} {campo}: {}", m[&campo]);
                    }
                }
            }
        }
    }
}

// ---- Lámina -----------------------------------------------------------------

/// Los estados a 2×, para mirarlos junto a la maqueta: en la carpeta temporal,
/// `combustible/<nombre>.png`.
#[test]
#[ignore = "solo para sacar las fotos"]
fn lamina_en_png() {
    let carpeta = std::env::temp_dir().join("combustible");
    std::fs::create_dir_all(&carpeta).expect("carpeta");
    let lienzo = CapturaSoftware::nueva(Fuentes::Paquete).expect("WARP");
    let guardar = |nombre: &str, foto: &Snapshot, idioma, completo: bool| {
        let zoom = 2.0;
        let mut a = Ajustes::de(&vantare("standard"), prefs(idioma), zoom);
        a.completo = completo;
        let mut w = widget(&a.widget, idioma);
        let m = if completo {
            w.modelo(foto, Momento { zoom, ..en(0.0) })
        } else {
            calcular(foto, &a, &mut Memoria::default(), 0.0)
        };
        let lote = Escena::nueva(w.receta(zoom).expect("receta").receta)
            .actualizar(&m, Instante(0.0), &lienzo.texto)
            .expect("maquetación");
        lienzo
            .capturar(
                &lote,
                Instante(30.0),
                (520, 270),
                &Path::new(&carpeta).join(format!("{nombre}.png")),
            )
            .expect("captura");
    };
    let es = Language::Es;
    let fotos = llego();
    let no = fotos[0].clone();
    let si = fotos[1].clone();
    let ya = fotos[2].clone();
    guardar("01-no-llegas", &no, es, true);
    guardar("02-llegas", &si, es, true);
    guardar("03-entra", &ya, es, true);
    guardar("04-gratis", &no, es, false);
    guardar("05-espera", &fotos[3], es, true);
    guardar(
        "06-vueltas-limpias",
        &consejo(|s| {
            s.verdict = Verdict::None;
            s.reason = Reason::FewLaps;
        }),
        es,
        true,
    );
    guardar(
        "07-varias-paradas",
        &consejo(|s| {
            s.stops = 3;
            s.margin_laps = -60.0;
        }),
        es,
        true,
    );
    guardar("08-ahorro", &consejo(|s| s.saving_per_lap = 0.03), es, true);
    let mut vieja = no.clone();
    let s = *jugador(&mut vieja)
        .live_strategy
        .current()
        .expect("consejo");
    jugador(&mut vieja).live_strategy = Quality::Stale(s);
    guardar("09-datos-viejos", &vieja, es, true);
    guardar("10-sin-energia", &sin_energia(no.clone()), es, true);
    guardar("11-gratis-sin-energia", &sin_energia(si.clone()), es, false);
    guardar("12-practica", &fotos[4], es, true);
    guardar("13-repostando", &fotos[5], es, true);
    let larga = con_consejo(en_la_vuelta(no.clone(), 31, 0.3), |s| {
        s.first_stop_lap = 100;
        s.last_stop_lap = 120;
    });
    guardar("14-stint-largo", &larga, es, true);
    guardar("15-espera-sin-datos", &Snapshot::default(), es, true);
    guardar("16-en-no-llegas", &no, Language::En, true);
    guardar("17-en-llegas", &si, Language::En, true);
    guardar("18-en-entra", &ya, Language::En, true);
}
