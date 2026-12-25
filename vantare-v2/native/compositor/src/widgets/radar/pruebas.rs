//! Una prueba por ajuste, los datos raros, la pausa y lo que cuesta. Lo que se
//! exige a todos los widgets está en `widgets/pruebas`.
use std::collections::{HashMap, HashSet};

use serde_json::json;
use vantare_domain::Quality::Reliable;
use vantare_domain::format::Language;
use vantare_domain::{Capability, Car, CarId, Class, ClassId, Player, Pose, Quality, SourceState};

use vantare_domain::Snapshot;

use super::*;
use crate::datos::fuente::fotos_de_escena;
use crate::escena::capas::{Dibujo, Instante, Lote, Operacion, Propiedad};
use crate::escena::{Escena, Medidor};
use crate::plataforma::{CapturaSoftware, Fuentes, Texto};

const ESCENA: &str = include_str!("../../../../ui/fixtures/radar-default.scene.json");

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

fn widget_en(ajustes: &radar::Settings, language: Language) -> Box<dyn Widget> {
    let mut w = (DEFINICION.nuevo)();
    w.ajustar(&Settings::Radar(ajustes.clone()), idioma(language));
    w
}

fn widget(ajustes: &radar::Settings) -> Box<dyn Widget> {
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
    let w = widget(&radar::Settings::default());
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
/// `referencia_en_png` (`VANTARE_FOTOS_WIDGET=radar=…`), en `otras`.
fn guardar_otras(fotos: &[(String, Box<dyn Widget>, Value, f32)]) {
    let Ok(pedido) = std::env::var("VANTARE_FOTOS_WIDGET") else {
        return;
    };
    let mut partes = pedido.splitn(3, '=');
    let (Some("radar"), Some(_), Some(carpeta)) = (partes.next(), partes.next(), partes.next())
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

/// Un coche a estos metros por delante y a la derecha del jugador, que está en el
/// origen mirando hacia +x.
fn coche(id: u32, delante: f64, derecha: f64, clase: &str) -> Car {
    Car {
        id: CarId(id),
        class: Some(Class {
            id: ClassId(1),
            name: clase.into(),
        }),
        pose: Reliable(Pose {
            x_m: delante,
            y_m: -derecha,
            ..Pose::default()
        }),
        velocity_mps: Reliable([40.0, 0.0]),
        ..Car::default()
    }
}

fn foto(rivales: Vec<Car>) -> Snapshot {
    let mut foto = fotos_de_escena(ESCENA).expect("escena").remove(0);
    foto.state.source_state = SourceState::Live;
    foto.state.capabilities.spatial = Capability::Fresh;
    foto.state.player = Some(Player {
        car: CarId(1),
        ..Player::default()
    });
    foto.state.cars = vec![coche(1, 0.0, 0.0, "HYPERCAR")];
    foto.state.cars.extend(rivales);
    foto
}

fn ver(f: &Snapshot) -> Value {
    widget(&fabrica()).modelo(f, en(0.0, 1.0))
}

fn fabrica() -> radar::Settings {
    radar::Settings::default()
}

// ------------------------------------------------------------------- ajustes

/// `showPhrases`: sin frases la faja solo sale para decir por qué no hay radar.
#[test]
fn ajuste_frases() {
    let medidor = texto();
    let sin = radar::Settings {
        show_phrases: false,
    };
    let antiguos: radar::Settings = serde_json::from_str("{}").expect("ajustes antiguos");
    assert_eq!(antiguos, fabrica());
    let frases = |s: &radar::Settings, f: &Snapshot| {
        let mut w = widget(s);
        assert_eq!(w.tamano(), (220.0, 242.0));
        let m = w.modelo(f, en(0.0, 1.0));
        textos(&pintar(&*w, &m, &medidor))
    };
    let libre = foto(vec![]);
    assert_eq!(frases(&fabrica(), &libre), ["5", "10 m", "PISTA LIBRE"]);
    assert_eq!(frases(&sin, &libre), ["5", "10 m"]);
    let perdida = con_estado(libre, SourceState::Lost);
    assert_eq!(frases(&sin, &perdida).len(), 3);
}

// --------------------------------------------------------------------- datos

/// Cada coche en su sitio, con su clase, y fuera los que se cortarían.
#[test]
fn cada_coche_en_su_sitio() {
    let m = ver(&foto(vec![
        coche(2, 5.0, 2.5, "LMP2"),
        coche(3, -10.0, -6.0, "LMGT3"),
        coche(4, 12.0, 0.0, "HYPERCAR"),
        coche(5, 0.0, 13.0, "HYPERCAR"),
        coche(6, 200.0, 0.0, "HYPERCAR"),
        coche(7, -11.0, 0.0, "Safety"),
    ]));
    assert_eq!(
        m["coches"],
        json!([
            { "id": "2", "x": 122.0, "y": 51.0, "clase": "lmp", "cerca": true },
            { "id": "3", "x": 54.0, "y": 171.0, "clase": "gt", "cerca": false },
            { "id": "7", "x": 102.0, "y": 179.0, "clase": "otra", "cerca": false },
        ])
    );
}

/// Los sitios son píxeles enteros a cualquier tamaño: un coche no se emborrona.
#[test]
fn los_sitios_son_pixeles_enteros() {
    for zoom in [0.6, 1.0, 1.25, 1.5, 3.0] {
        for i in 0..50 {
            let f = foto(vec![coche(2, f64::from(i) * 0.137, 3.33, "LMP2")]);
            let m = widget(&fabrica()).modelo(&f, en(0.0, zoom));
            for eje in ["x", "y"] {
                let v = m["coches"][0][eje].as_f64().expect("sitio");
                assert!((v - v.round()).abs() < f64::EPSILON, "{v} a {zoom}");
            }
        }
    }
}

/// Un coche sin posición de ahora no está: ni donde estaba, ni en el centro.
#[test]
fn una_posicion_vieja_no_se_dibuja() {
    for pose in [
        Quality::Unavailable,
        Quality::Stale(Pose::default()),
        Reliable(Pose {
            x_m: f64::NAN,
            ..Pose::default()
        }),
    ] {
        let mut rival = coche(2, 3.0, 2.0, "LMP2");
        let antes = foto(vec![rival.clone()]);
        rival.pose = pose;
        let mut w = widget(&fabrica());
        w.modelo(&antes, en(0.0, 1.0));
        let m = w.modelo(&foto(vec![rival]), en(0.1, 1.0));
        assert_eq!(
            (&m["coches"], &m["luz_derecha"]),
            (&json!([]), &json!(false))
        );
        // Y sin la mía, no hay radar.
        let mut f = antes.clone();
        f.state.cars[0].pose = pose;
        let m = w.modelo(&f, en(0.2, 1.0));
        if !matches!(pose, Reliable(_)) {
            assert_eq!(m["disponible"], false);
        }
        assert_eq!(m["coches"], json!([]));
    }
}

/// Todas las frases, en los dos idiomas, enteras.
#[test]
fn cada_frase() {
    let medidor = texto();
    let sin = |capacidad| {
        let mut f = foto(vec![]);
        f.state.capabilities.spatial = capacidad;
        f.state.cars[0].pose = Quality::Unavailable;
        f
    };
    let mut se_acerca = coche(4, -8.0, 0.0, "LMP2");
    se_acerca.velocity_mps = Reliable([95.0, 0.0]);
    let mut sin_velocidad = se_acerca.clone();
    sin_velocidad.velocity_mps = Quality::Stale([95.0, 0.0]);
    // Uno de delante que se nos echa encima (frena) no viene por detrás.
    let mut frena = coche(5, 8.0, 0.0, "LMP2");
    frena.velocity_mps = Reliable([5.0, 0.0]);
    let (i, d) = (coche(2, 1.0, -3.0, "LMP2"), coche(3, 1.0, 3.0, "LMP2"));
    for (f, es, ingles) in vec![
        (foto(vec![]), "PISTA LIBRE", "CLEAR TRACK"),
        (foto(vec![frena]), "PISTA LIBRE", "CLEAR TRACK"),
        (foto(vec![i.clone()]), "COCHE A LA IZQUIERDA", "CAR LEFT"),
        (foto(vec![d.clone()]), "COCHE A LA DERECHA", "CAR RIGHT"),
        (
            foto(vec![i.clone(), d, se_acerca.clone()]),
            "TRES EN PARALELO",
            "THREE WIDE",
        ),
        (
            foto(vec![se_acerca]),
            "SE ACERCA DETRÁS · +198 KM/H",
            "CLOSING BEHIND · +198 KM/H",
        ),
        (foto(vec![sin_velocidad]), "PISTA LIBRE", "CLEAR TRACK"),
        (
            sin(Capability::Unsupported),
            "SIN POSICIÓN ESPACIAL",
            "SPATIAL POSITION UNAVAILABLE",
        ),
        (
            sin(Capability::Supported),
            "ESPERANDO POSICIÓN ESPACIAL",
            "WAITING FOR SPATIAL POSITION",
        ),
        (
            sin(Capability::WithData),
            "DATOS ESPACIALES ANTIGUOS",
            "SPATIAL DATA OUT OF DATE",
        ),
        (
            sin(Capability::Fresh),
            "ESPERANDO POSICIÓN PROPIA",
            "WAITING FOR PLAYER POSITION",
        ),
    ] {
        for (lengua, frase) in [(Language::Es, es), (Language::En, ingles)] {
            let mut w = widget_en(&fabrica(), lengua);
            let m = w.modelo(&f, en(0.0, 1.0));
            assert_eq!(m["frase"], frase);
            sin_cortes(&pintar(&*w, &m, &medidor), &medidor);
        }
    }
}

/// Más coches de los que admite el motor: el radar sigue.
#[test]
fn en_el_garaje_o_parado_en_boxes_no_se_afirma_pista_libre() {
    use vantare_domain::DrivingSituation;
    let parado = |garaje: bool, en_boxes: bool, velocidad: Quality<[f64; 2]>| {
        // El de al lado, a la distancia de un hueco de garaje: no solapa.
        let mut f = foto(vec![coche(2, 0.0, 6.0, "GT3")]);
        if garaje {
            f.state.driving_situation = DrivingSituation::Garage;
        }
        let yo = f
            .state
            .cars
            .iter_mut()
            .find(|c| c.id == CarId(1))
            .expect("yo");
        yo.in_pits = Reliable(en_boxes);
        yo.velocity_mps = velocidad;
        f
    };
    let quieto = Reliable([0.0, 0.0]);
    for f in [
        parado(true, false, quieto),
        parado(false, true, quieto),
        parado(false, true, Quality::Unavailable),
    ] {
        let m = ver(&f);
        assert_eq!(
            (m["frase"].as_str(), m["con_frase"].as_bool()),
            (Some(""), Some(false))
        );
    }
    // Rodando por el carril, o parado en la pista, se sigue diciendo.
    for f in [
        parado(false, true, Reliable([15.0, 0.0])),
        parado(false, false, quieto),
    ] {
        assert_eq!(ver(&f)["frase"], "PISTA LIBRE");
    }
    // Con un coche solapado, el aviso manda también en boxes.
    let mut f = parado(false, true, quieto);
    f.state.cars[1].pose = foto(vec![coche(2, 0.0, 3.0, "GT3")]).state.cars[1].pose;
    assert_eq!(ver(&f)["frase"], "COCHE A LA DERECHA");
}

#[test]
fn con_200_coches_encima_no_se_congela() {
    let rivales = (2..202).map(|i| coche(i, 3.0, 2.0, "LMP2")).collect();
    let mut w = widget(&fabrica());
    let m = w.modelo(&foto(rivales), en(0.0, 1.0));
    pintar(&*w, &m, &texto());
    assert_eq!(m["coches"].as_array().map(Vec::len), Some(120));
}

// --------------------------------------------------------------------- pausa

#[test]
fn la_pausa_congela_lo_ultimo() {
    let mut w = widget(&fabrica());
    let viva = w.modelo(&foto(vec![coche(2, 1.0, -3.0, "LMP2")]), en(0.0, 1.0));
    let pausa = con_estado(foto(vec![]), SourceState::Paused);
    let mut quieta = w.modelo(&pausa, en(0.1, 1.0));
    assert_eq!(quieta["pausa_texto"], "EN PAUSA");
    (quieta["pausa"], quieta["pausa_texto"]) = (json!(false), json!(""));
    assert_eq!(quieta, viva);
    w.ajustar(&Settings::Radar(fabrica()), idioma(Language::En));
    let m = w.modelo(&pausa, en(0.2, 1.0));
    assert_eq!(
        (&m["pausa_texto"], &m["frase"]),
        (&json!("PAUSED"), &json!("CAR LEFT"))
    );
    // Abierto ya en pausa: lo que trae la foto.
    let m = widget(&fabrica()).modelo(&pausa, en(0.0, 1.0));
    assert_eq!(m["frase"], "PISTA LIBRE");
}

// --------------------------------------------------------------- lo que cuesta

/// Mover coches mueve sus capas: no se pinta nada, tampoco el fondo.
#[test]
fn mover_un_coche_no_pinta_nada() {
    let medidor = texto();
    let mut w = widget(&fabrica());
    let mut escena = Escena::nueva(w.receta(1.0).expect("receta").receta);
    let mut ops = |rivales: Vec<Car>, t: f64| -> Vec<Operacion> {
        let m = w.modelo(&foto(rivales), en(t, 1.0));
        escena
            .actualizar(&m, Instante(t), &medidor)
            .expect("escena")
            .operaciones
    };
    let (a, b) = (
        |y: f64| coche(2, y, 6.0, "LMP2"),
        |y: f64| coche(3, y, -6.0, "LMGT3"),
    );
    ops(vec![a(7.0), b(2.0)], 0.0);
    let solo_mover = |ops: &[Operacion], cuantas: usize| {
        assert_eq!(ops.len(), cuantas, "{ops:#?}");
        assert!(ops.iter().all(|o| matches!(o, Operacion::Fijar { .. })));
    };
    solo_mover(&ops(vec![a(6.0), b(2.0)], 5.0), 1);
    solo_mover(&ops(vec![a(5.5), b(1.0)], 5.1), 2);
    // Medio píxel: se ve lo mismo.
    assert_eq!(ops(vec![a(5.51), b(1.0)], 5.2), []);
    // Uno que se pone al lado: la luz se enciende sin pintar; solo la frase.
    let al_lado = ops(vec![a(5.5), coche(3, 1.0, -3.0, "LMGT3")], 5.3);
    let pintadas = al_lado
        .iter()
        .filter(|o| matches!(o, Operacion::Pintar { .. }));
    assert_eq!(pintadas.count(), 1, "{al_lado:#?}");
}

/// 30 segundos a 30 Hz con 100 coches: 24 dentro del radar, siempre moviéndose.
#[test]
fn coste_con_100_coches() {
    let medidor = texto();
    let mut w = widget(&fabrica());
    let mut escena = Escena::nueva(w.receta(1.0).expect("receta").receta);
    let mut f = foto((2..=100).map(|i| coche(i, 500.0, 0.0, "LMP2")).collect());
    let mut t = 0.0;
    exigir_coste(|| {
        let mut ms = Vec::new();
        for _ in 0..900_u32 {
            t += 1.0 / 30.0;
            for (j, c) in (0_u32..).zip(f.state.cars[1..25].iter_mut()) {
                let (fila, lado) = (f64::from(j / 4) * 3.4 - 8.5, f64::from(j % 4) * 6.0 - 9.0);
                c.pose = Reliable(Pose {
                    x_m: fila + (t + f64::from(j)).sin() * 2.0,
                    y_m: lado + (t * 1.3 + f64::from(j)).cos() * 2.0,
                    ..Pose::default()
                });
            }
            let reloj = std::time::Instant::now();
            let m = w.modelo(&f, en(t, 1.0));
            escena
                .actualizar(&m, Instante(t), &medidor)
                .expect("escena");
            ms.push(reloj.elapsed().as_secs_f64() * 1000.0);
        }
        ms.split_off(30)
    });
}

#[test]
fn otras_que_no_estan_en_la_referencia_en_png() {
    let mut fotos: Vec<(String, Box<dyn Widget>, Value, f32)> = Vec::new();
    let mut detras = coche(4, -8.0, 5.0, "LMGT3");
    detras.velocity_mps = Reliable([50.0, 0.0]);
    let lado = foto(vec![
        coche(2, 1.0, 3.0, "HYPERCAR"),
        coche(3, 9.0, -8.0, "LMP2"),
        detras.clone(),
        coche(5, 6.0, -1.0, "Otra"),
    ]);
    let pausa = con_estado(lado.clone(), SourceState::Paused);
    for (que, f, lengua, zoom) in [
        ("lado-es", &lado, Language::Es, 1.0),
        ("lado-en", &lado, Language::En, 1.0),
        ("detras", &foto(vec![detras]), Language::Es, 1.0),
        ("pausa", &pausa, Language::Es, 1.0),
        ("perdido", &Snapshot::default(), Language::Es, 1.0),
        ("lado-150", &lado, Language::Es, 1.5),
    ] {
        let mut w = widget_en(&fabrica(), lengua);
        let m = w.modelo(f, en(0.0, zoom));
        fotos.push((que.into(), w, m, zoom));
    }
    let w = widget(&fabrica());
    let m = w.sin_datos("Inicia sesión en Vantare para ver tus overlays");
    fotos.push(("sin-acceso".into(), w, m, 1.0));
    guardar_otras(&fotos);
}
