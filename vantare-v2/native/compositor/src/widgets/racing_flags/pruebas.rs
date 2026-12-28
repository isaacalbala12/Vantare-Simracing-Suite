//! Una prueba por ajuste, los datos raros, la pausa y lo que cuesta. Lo que se
//! exige a todos los widgets está en `widgets/pruebas`.
use std::collections::{HashMap, HashSet};

use serde_json::json;
use vantare_domain::format::Language;
use vantare_domain::{
    CarId, Flag, FlagKind, FlagScope, Player, Quality, SessionKind, SourceKind, SourceState,
};

use vantare_domain::Snapshot;

use super::*;
use crate::datos::fuente::fotos_de_escena;
use crate::escena::capas::{Dibujo, Instante, Lote, Operacion, Propiedad};
use crate::escena::{Escena, Medidor};
use crate::plataforma::{CapturaSoftware, Fuentes, Texto};

const ESCENA: &str = include_str!("../../../../ui/fixtures/racing-flags-default.scene.json");

fn texto() -> Texto {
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

fn widget_en(ajustes: &racing_flags::Settings, language: Language) -> Box<dyn Widget> {
    let mut w = (DEFINICION.nuevo)();
    w.ajustar(&Settings::RacingFlags(ajustes.clone()), idioma(language));
    w
}

fn widget(ajustes: &racing_flags::Settings) -> Box<dyn Widget> {
    widget_en(ajustes, Language::Es)
}

fn con_estado(mut foto: Snapshot, estado: SourceState) -> Snapshot {
    foto.state.source_state = estado;
    foto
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

/// Los textos que se ven, sin los vacíos.
fn textos(lote: &Lote) -> Vec<String> {
    dibujos(lote)
        .iter()
        .filter_map(|d| match d {
            Dibujo::Texto { texto, .. } if !texto.is_empty() => Some(texto.clone()),
            _ => None,
        })
        .collect()
}

/// Ningún texto acaba en «…».
fn sin_cortes(lote: &Lote, medidor: &Texto) {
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
                "«{texto}» mide {mide} en {}",
                caja.ancho
            );
        }
    }
}

/// Los avisos que de verdad manda el anfitrión, enteros.
#[test]
fn los_avisos_sin_datos_se_leen_enteros() {
    let medidor = texto();
    let w = widget(&racing_flags::Settings::default());
    for aviso in [
        "Esperando al simulador",
        "Waiting for the simulator",
        "Inicia sesión en Vantare para ver tus overlays",
        "Sign in to Vantare to see your overlays",
    ] {
        let lote = pintar(&*w, &w.sin_datos(aviso), &medidor);
        sin_cortes(&lote, &medidor);
        let todo = textos(&lote).join(" ");
        assert!(todo.contains(aviso), "{todo}");
    }
}

/// Mediana de 0,5 ms y peor de 2 ms, en la misma tanda. La batería entera compite
/// por la máquina: se repite hasta una tranquila; uno que de verdad tarde más no
/// la tiene nunca. Los límites, solo con `--release`.
fn exigir_coste(mut tanda: impl FnMut() -> Vec<f64>) {
    let empieza = std::time::Instant::now();
    loop {
        let mut ms = tanda();
        ms.sort_by(f64::total_cmp);
        let (mediana, peor) = (ms[ms.len() / 2], ms[ms.len() - 1]);
        if cfg!(debug_assertions) || (mediana <= 0.5 && peor <= 2.0) {
            println!("mediana {mediana:.3} ms, peor {peor:.3} ms");
            return;
        }
        assert!(
            empieza.elapsed().as_secs() < 30,
            "mediana {mediana:.3} ms, peor {peor:.3} ms"
        );
    }
}

/// Lo que no está en la referencia, para mirarlo: sale con las fotos de
/// `referencia_en_png` (`VANTARE_FOTOS_WIDGET=racing-flags=…`), en `otras`.
fn guardar_otras(fotos: &[(String, Box<dyn Widget>, Value, f32)]) {
    let Ok(pedido) = std::env::var("VANTARE_FOTOS_WIDGET") else {
        return;
    };
    let mut partes = pedido.splitn(3, '=');
    let (Some("racing-flags"), Some(_), Some(carpeta)) =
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
        #[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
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

fn bandera(kind: FlagKind, scope: FlagScope) -> Flag {
    Flag { kind, scope }
}

/// Una foto en marcha, con el jugador en el coche 1 y estas banderas.
fn foto(banderas: Vec<Flag>) -> Snapshot {
    let mut foto = fotos_de_escena(ESCENA).expect("escena").remove(0);
    foto.state.source_state = SourceState::Live;
    foto.state.player = Some(Player {
        car: CarId(1),
        ..Player::default()
    });
    foto.state.flags = Quality::Reliable(banderas);
    foto
}

fn de_sesion(kind: FlagKind) -> Snapshot {
    foto(vec![bandera(kind, FlagScope::Session)])
}

fn ver(s: &racing_flags::Settings, f: &Snapshot) -> Value {
    widget(s).modelo(f, en(0.0, 1.0))
}

fn fabrica() -> racing_flags::Settings {
    racing_flags::Settings::default()
}

const TODAS: [FlagKind; 7] = [
    FlagKind::Green,
    FlagKind::Yellow,
    FlagKind::Blue,
    FlagKind::Red,
    FlagKind::White,
    FlagKind::Black,
    FlagKind::Checkered,
];

// ------------------------------------------------------------------- ajustes

/// `textColor`: el título y la frase. Con la bandera negra, el negro heredado
/// pasa a blanco para que se lea.
#[test]
fn ajuste_color_del_texto() {
    let medidor = texto();
    let color = |s: &racing_flags::Settings, f: &Snapshot| -> Vec<String> {
        let w = widget(s);
        let lote = pintar(&*w, &widget(s).modelo(f, en(0.0, 1.0)), &medidor);
        dibujos(&lote)
            .iter()
            .filter_map(|d| match d {
                Dibujo::Texto { color, .. } => {
                    let b = |v: f32| (v * 255.0).round();
                    Some(format!("{},{},{}", b(color.r), b(color.g), b(color.b)))
                }
                _ => None,
            })
            .collect()
    };
    let con = |guardado: &str| -> racing_flags::Settings {
        serde_json::from_str(guardado).expect("ajustes")
    };
    let verde = de_sesion(FlagKind::Green);
    let negra = de_sesion(FlagKind::Black);
    for (guardado, en_verde, en_negra) in [
        ("{}", "236,230,231", "236,230,231"),
        (r##"{"textColor":"#22C55E"}"##, "34,197,94", "34,197,94"),
        // El negro que se guardaba antes sin usarse no cuenta; el elegido, sí.
        (r##"{"textColor":"#000000"}"##, "236,230,231", "236,230,231"),
        (
            r##"{"contentVersion":1,"textColor":"#000000"}"##,
            "0,0,0",
            "255,255,255",
        ),
        (r#"{"textColor":"rojo"}"#, "236,230,231", "236,230,231"),
    ] {
        let s = con(guardado);
        assert_eq!(color(&s, &verde), [en_verde; 2], "{guardado}");
        assert_eq!(color(&s, &negra), [en_negra; 2], "{guardado}");
    }
}

/// `showSectorFlags`: las tres casillas y el sector del título.
#[test]
fn ajuste_sectores() {
    let medidor = texto();
    let f = foto(vec![
        bandera(FlagKind::Yellow, FlagScope::Sector(1)),
        bandera(FlagKind::Green, FlagScope::Sector(0)),
    ]);
    for (show_sector_flags, titulo, casillas) in
        [(true, "AMARILLA · SECTOR 2", 3), (false, "AMARILLA", 0)]
    {
        let s = racing_flags::Settings {
            show_sector_flags,
            ..fabrica()
        };
        let m = ver(&s, &f);
        assert_eq!(m["titulo"], titulo);
        assert_eq!(
            [&m["sector_1"], &m["sector_2"], &m["sector_3"]],
            [&json!(false), &json!(show_sector_flags), &json!(false)]
        );
        let vistos = textos(&pintar(&*widget(&s), &m, &medidor));
        let hay = ["S1", "S2", "S3"]
            .iter()
            .filter(|t| vistos.iter().any(|v| v == *t));
        assert_eq!(hay.count(), casillas);
    }
}

/// `hideWhenGreen`: desaparece el panel entero, pero solo con un verde vigente.
#[test]
fn ajuste_oculta_en_verde() {
    let medidor = texto();
    let s = racing_flags::Settings {
        hide_when_green: true,
        ..fabrica()
    };
    let se_ve = |f: &Snapshot| {
        let mut w = widget(&s);
        let m = w.modelo(f, en(0.0, 1.0));
        !dibujos(&pintar(&*w, &m, &medidor)).is_empty()
    };
    let verde = de_sesion(FlagKind::Green);
    assert!(!se_ve(&verde));
    assert!(!se_ve(&con_estado(verde.clone(), SourceState::Paused)));
    assert_eq!(ver(&fabrica(), &verde)["a_la_vista"], true);
    let mut vieja = verde.clone();
    vieja.state.flags = Quality::Stale(vec![bandera(FlagKind::Green, FlagScope::Session)]);
    let mut nada = verde.clone();
    nada.state.flags = Quality::Unavailable;
    for f in [
        // Oculta diría «verde», y ya no se sabe.
        vieja,
        nada,
        con_estado(verde.clone(), SourceState::Stale),
        con_estado(verde, SourceState::Lost),
        de_sesion(FlagKind::Yellow),
    ] {
        assert!(se_ve(&f), "{:?}", f.state.flags);
    }
}

// --------------------------------------------------------------------- datos

/// Cada bandera con su placa, en los dos idiomas y sin cortar nada.
#[test]
fn cada_bandera_dice_lo_suyo() {
    let medidor = texto();
    for (lengua, titulos) in [
        (
            Language::Es,
            [
                "VERDE",
                "AMARILLA",
                "AZUL",
                "ROJA",
                "BLANCA",
                "BANDERA NEGRA",
                "BANDERA A CUADROS",
            ],
        ),
        (
            Language::En,
            [
                "GREEN",
                "YELLOW",
                "BLUE",
                "RED",
                "WHITE",
                "BLACK FLAG",
                "CHEQUERED FLAG",
            ],
        ),
    ] {
        for (kind, titulo) in TODAS.into_iter().zip(titulos) {
            let mut w = widget_en(&fabrica(), lengua);
            let m = w.modelo(&de_sesion(kind), en(0.0, 1.0));
            assert_eq!(m["titulo"], titulo);
            let lote = pintar(&*w, &m, &medidor);
            sin_cortes(&lote, &medidor);
            assert_eq!(textos(&lote).len(), 2);
        }
        let mut w = widget_en(&fabrica(), lengua);
        for f in [
            foto(vec![]),
            Snapshot::default(),
            foto(vec![bandera(FlagKind::Yellow, FlagScope::Sector(2))]),
        ] {
            let m = w.modelo(&f, en(0.0, 1.0));
            sin_cortes(&pintar(&*w, &m, &medidor), &medidor);
        }
    }
}

/// Una bandera vieja no se enseña como vigente: ni su color, ni su texto, ni sus
/// sectores, ni la descalificación.
#[test]
fn una_bandera_vieja_no_parece_vigente() {
    let medidor = texto();
    let banderas = |kind: &FlagKind| {
        vec![
            bandera(kind.clone(), FlagScope::Session),
            bandera(FlagKind::Yellow, FlagScope::Sector(0)),
        ]
    };
    for kind in TODAS {
        let mut vieja = foto(vec![]);
        vieja.state.flags = Quality::Stale(banderas(&kind));
        let parada = con_estado(foto(banderas(&kind)), SourceState::Stale);
        for f in [vieja, parada] {
            // También después de haberla visto en marcha.
            let mut w = widget(&fabrica());
            w.modelo(&foto(banderas(&kind)), en(0.0, 1.0));
            let m = w.modelo(&f, en(0.1, 1.0));
            assert_eq!(m["placa"], "antigua", "{kind:?}");
            assert_eq!(
                textos(&pintar(&*w, &m, &medidor)),
                ["DATOS ANTIGUOS", "Esperando información de pista"]
            );
        }
    }
}

/// Sin banderas, sin dato o sin fuente no hay verde inventado.
#[test]
fn sin_banderas_no_es_verde() {
    let mut sin = foto(vec![]);
    sin.state.flags = Quality::Unavailable;
    for f in [sin, foto(vec![])] {
        assert_eq!(ver(&fabrica(), &f)["placa"], "sin");
    }
    for estado in [SourceState::Waiting, SourceState::Lost] {
        let m = ver(&fabrica(), &con_estado(de_sesion(FlagKind::Red), estado));
        assert_eq!(
            (&m["placa"], &m["titulo"]),
            (&json!("espera"), &json!("ESPERANDO AL JUEGO"))
        );
    }
    let rara = ver(&fabrica(), &de_sesion(FlagKind::Other("x".into())));
    assert_eq!(rara["placa"], "otra");
}

/// La bandera de otro coche no es la mía.
#[test]
fn solo_cuentan_las_banderas_de_mi_coche() {
    for (coche, placa) in [(1, "azul"), (3, "sin")] {
        let f = foto(vec![bandera(FlagKind::Blue, FlagScope::Car(CarId(coche)))]);
        assert_eq!(ver(&fabrica(), &f)["placa"], placa);
    }
    let f = foto(vec![
        bandera(FlagKind::Green, FlagScope::Session),
        bandera(FlagKind::Black, FlagScope::Car(CarId(1))),
    ]);
    assert_eq!(ver(&fabrica(), &f)["placa"], "negra");
}

/// Los textos que dependen de la sesión y del puesto.
#[test]
fn el_final_dice_la_sesion_y_el_puesto() {
    let con = |kind: FlagKind, sesion: SessionKind, puesto: Quality<u32>| {
        let mut f = de_sesion(kind);
        f.state.session.kind = Quality::Reliable(sesion);
        f.state.cars[0].class_position = puesto;
        let m = ver(&fabrica(), &f);
        [&m["titulo"], &m["mensaje"]].map(|t| t.as_str().unwrap_or_default().to_owned())
    };
    let tercero = Quality::Reliable(3);
    let clase = fotos_de_escena(ESCENA).expect("escena")[0].state.cars[0]
        .class
        .as_ref()
        .expect("clase")
        .name
        .clone();
    assert_eq!(
        con(FlagKind::Checkered, SessionKind::Race, tercero)[1],
        format!("Fin de la carrera · P3 en {clase}")
    );
    // Sin puesto fiable no se dice ninguno.
    for puesto in [
        Quality::Unavailable,
        Quality::Stale(3),
        Quality::Reliable(0),
    ] {
        assert_eq!(
            con(FlagKind::Checkered, SessionKind::Race, puesto)[1],
            "Fin de la sesión"
        );
    }
    assert_eq!(
        con(FlagKind::Checkered, SessionKind::Qualifying, tercero),
        ["FIN DE LA CLASIFICACIÓN", "Termina la vuelta en curso"]
    );
    assert_eq!(
        con(FlagKind::Red, SessionKind::Qualifying, tercero)[0],
        "ROJA · CLASIFICACIÓN"
    );
}

/// Las sanciones de la demostración no pasan a una carrera de verdad.
#[test]
fn las_sanciones_son_solo_de_la_demostracion() {
    let texto = include_str!("../../../../ui/fixtures/racing-flags-design-system.sequence.json");
    let fotos: Vec<Value> = serde_json::from_str(texto).expect("secuencia");
    for (f, placa, sancion) in [
        (&fotos[0], "verde", ""),
        (&fotos[1], "sancion", "DT"),
        (&fotos[2], "sancion", "SG"),
        (&fotos[3], "negra", ""),
    ] {
        let mut f = vantare_ipc::snapshot_from_saved_json(&f.to_string()).expect("foto");
        let m = ver(&fabrica(), &f);
        assert_eq!(
            (&m["placa"], &m["sancion"]),
            (&json!(placa), &json!(sancion))
        );
        f.origin.source.kind = SourceKind::Live;
        assert_eq!(ver(&fabrica(), &f)["sancion"], "");
    }
}

// --------------------------------------------------------------------- pausa

/// En pausa, lo último visto en marcha; también si era «sin banderas».
#[test]
fn la_pausa_no_resucita_una_bandera() {
    let mut w = widget(&fabrica());
    w.modelo(&de_sesion(FlagKind::Yellow), en(0.0, 1.0));
    let pausa = con_estado(de_sesion(FlagKind::Red), SourceState::Paused);
    let m = w.modelo(&pausa, en(0.1, 1.0));
    assert_eq!(
        (&m["placa"], &m["pausa_texto"]),
        (&json!("amarilla"), &json!("EN PAUSA"))
    );
    // Con otros ajustes en plena pausa, lo mismo con ellos.
    w.ajustar(&Settings::RacingFlags(fabrica()), idioma(Language::En));
    let m = w.modelo(&pausa, en(0.2, 1.0));
    assert_eq!(
        (&m["titulo"], &m["pausa_texto"]),
        (&json!("YELLOW"), &json!("PAUSED"))
    );
    let mut sin = foto(vec![]);
    sin.state.flags = Quality::Unavailable;
    w.modelo(&sin, en(0.3, 1.0));
    assert_eq!(w.modelo(&pausa, en(0.4, 1.0))["placa"], "sin");
}

// --------------------------------------------------------------- lo que cuesta

/// 30 veces por segundo con 100 coches y otra bandera en cada foto. Sin
/// cambios no se pinta nada.
#[test]
fn coste_con_100_coches() {
    let medidor = texto();
    let mut w = widget(&fabrica());
    let mut escena = Escena::nueva(w.receta(1.0).expect("receta").receta);
    let mut base = de_sesion(FlagKind::Green);
    let coche = base.state.cars[0].clone();
    for i in base.state.cars.len()..100 {
        let mut c = coche.clone();
        c.id = CarId(1000 + u32::try_from(i).expect("pocos"));
        base.state.cars.push(c);
    }
    let mut t = 0.0;
    exigir_coste(|| {
        let mut ms = Vec::new();
        for i in 0..900_u32 {
            t += 1.0 / 30.0;
            let kind = TODAS[i as usize % TODAS.len()].clone();
            base.state.flags = Quality::Reliable(vec![bandera(kind, FlagScope::Session)]);
            let reloj = std::time::Instant::now();
            let m = w.modelo(&base, en(t, 1.0));
            escena
                .actualizar(&m, Instante(t), &medidor)
                .expect("escena");
            ms.push(reloj.elapsed().as_secs_f64() * 1000.0);
        }
        ms.split_off(30)
    });
    let m = w.modelo(&base, en(t + 1.0, 1.0));
    let lote = escena
        .actualizar(&m, Instante(t + 1.0), &medidor)
        .expect("escena");
    let pinta = |o: &Operacion| matches!(o, Operacion::Pintar { .. });
    assert!(!lote.operaciones.iter().any(pinta), "sin cambios");
}

#[test]
fn otras_que_no_estan_en_la_referencia_en_png() {
    let mut fotos: Vec<(String, Box<dyn Widget>, Value, f32)> = Vec::new();
    let mut poner = |nombre: String, lengua, f: &Snapshot, zoom: f32| {
        let mut w = widget_en(&fabrica(), lengua);
        let m = w.modelo(f, en(0.0, zoom));
        fotos.push((nombre, w, m, zoom));
    };
    let sectores = foto(vec![
        bandera(FlagKind::Yellow, FlagScope::Sector(1)),
        bandera(FlagKind::Green, FlagScope::Sector(0)),
    ]);
    for (lengua, sufijo) in [(Language::Es, "es"), (Language::En, "en")] {
        for kind in TODAS {
            poner(
                format!("{kind:?}-{sufijo}").to_lowercase(),
                lengua,
                &de_sesion(kind),
                1.0,
            );
        }
        poner(format!("sectores-{sufijo}"), lengua, &sectores, 1.0);
        poner(format!("sin-{sufijo}"), lengua, &foto(vec![]), 1.0);
        poner(
            format!("espera-{sufijo}"),
            lengua,
            &Snapshot::default(),
            1.0,
        );
        let pausa = con_estado(sectores.clone(), SourceState::Paused);
        poner(format!("pausa-{sufijo}"), lengua, &pausa, 1.0);
    }
    poner(
        "cuadros-150".into(),
        Language::Es,
        &de_sesion(FlagKind::Checkered),
        1.5,
    );
    poner(
        "azul-150".into(),
        Language::Es,
        &de_sesion(FlagKind::Blue),
        1.5,
    );
    let w = widget(&fabrica());
    let m = w.sin_datos("Inicia sesión en Vantare para ver tus overlays");
    fotos.push(("sin-acceso".into(), w, m, 1.0));
    guardar_otras(&fotos);
}
