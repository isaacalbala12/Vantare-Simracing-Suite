//! Una prueba por ajuste, cuándo sale y cuándo no, los datos que faltan y lo que
//! cuesta. Lo que se exige a todos los widgets está en `widgets/pruebas`.
use std::collections::{HashMap, HashSet};
use std::sync::Arc;

use serde_json::json;
use vantare_domain::format::Language;
use vantare_domain::{CarId, Quality, SessionKind, Snapshot, SourceKind, SourceState};

use super::*;
use crate::datos::fuente::fotos_de_escena;
use crate::escena::capas::{Dibujo, Instante, Lote, Operacion, Propiedad};
use crate::escena::{Escena, Medidor};
use crate::plataforma::{CapturaSoftware, Fuentes, Texto};
use crate::widgets::pruebas::exigir_tope;

const ESCENA: &str = include_str!("../../../../ui/fixtures/fastest-lap-alert.scene.json");

fn medidor() -> Texto {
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

fn ajustado(guardado: &str) -> Settings {
    Settings::FastestLap(serde_json::from_str(guardado).expect("ajustes"))
}

fn widget_en(guardado: &str, lengua: Language) -> Box<dyn Widget> {
    let mut w = (DEFINICION.nuevo)();
    w.ajustar(&ajustado(guardado), idioma(lengua));
    w
}

fn widget(guardado: &str) -> Box<dyn Widget> {
    widget_en(guardado, Language::Es)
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

/// Las cuatro fotos de la escena como si fueran de una carrera de verdad:
/// referencia, mejor personal, récord de clase y las dos cosas a la vez.
fn carrera() -> Vec<Snapshot> {
    let mut fotos = fotos_de_escena(ESCENA).expect("escena");
    for f in &mut fotos {
        f.origin.source.kind = SourceKind::Live;
    }
    fotos
}

fn con_estado(foto: &Snapshot, estado: SourceState) -> Snapshot {
    let mut foto = foto.clone();
    foto.state.source_state = estado;
    foto
}

fn dichos(w: &dyn Widget, m: &Value, medidor: &Texto) -> Vec<String> {
    textos(&pintar(w, m, medidor), medidor)
}

fn se_ve(m: &Value) -> bool {
    m["a_la_vista"] == true
}

// ------------------------------------------------------------------- ajustes

/// `showClass` y `showPersonal`: qué récords se anuncian. Sin la clase, una
/// vuelta que bate las dos marcas sale como personal.
#[test]
fn ajustes_que_records() {
    for (guardado, esperado) in [
        ("{}", [Some("personal"), Some("clase"), Some("clase")]),
        (
            r#"{"showClass":false}"#,
            [Some("personal"), None, Some("personal")],
        ),
        (
            r#"{"showPersonal":false}"#,
            [None, Some("clase"), Some("clase")],
        ),
        (r#"{"showClass":false,"showPersonal":false}"#, [None; 3]),
    ] {
        let mut w = widget(guardado);
        let fotos = carrera();
        assert!(!se_ve(&w.modelo(&fotos[0], en(0.0))));
        let mut antes = 0.0;
        for (f, esperado) in fotos[1..].iter().zip(esperado) {
            // Cada una cuando la anterior ya se ha apagado, con fotos por medio.
            for _ in 0..8 {
                antes += 1.0;
                let mut quieta = fotos[0].clone();
                quieta.sequence = 0;
                w.modelo(&quieta, en(antes));
            }
            let m = w.modelo(f, en(antes + 0.1));
            assert_eq!(se_ve(&m).then(|| m["tono"].as_str()).flatten(), esperado);
        }
    }
}

/// `showDriver`: la línea del piloto.
#[test]
fn ajuste_piloto() {
    let medidor = medidor();
    for (guardado, hay) in [("{}", true), (r#"{"showDriver":false}"#, false)] {
        let mut w = widget(guardado);
        let fotos = carrera();
        w.modelo(&fotos[0], en(0.0));
        let m = w.modelo(&fotos[2], en(0.1));
        let vistos = dichos(&*w, &m, &medidor);
        assert_eq!(vistos.iter().any(|t| t.contains("Giovinazzi")), hay);
        assert!(vistos.iter().any(|t| t == "1:29.902"), "{vistos:?}");
    }
}

/// `durationSeconds`: de 3 a 15 segundos; fuera de ahí, lo más cercano. Sin
/// movimiento no se empieza a apagar antes.
#[test]
fn ajuste_duracion() {
    for (guardado, dura) in [
        ("{}", 6.0),
        (r#"{"durationSeconds":3}"#, 3.0),
        (r#"{"durationSeconds":1}"#, 3.0),
        (r#"{"durationSeconds":200}"#, 15.0),
    ] {
        for (reducido, fundido) in [(false, 0.22), (true, 0.0)] {
            let en = |ahora| Momento {
                reducido,
                ..en(ahora)
            };
            let fotos = carrera();
            let mut w = widget(guardado);
            w.modelo(&fotos[0], en(0.0));
            assert!(!w.activo());
            assert!(se_ve(&w.modelo(&fotos[1], en(1.0))));
            let fin = 1.0 + dura - fundido;
            // Sin fotos nuevas: cuatro veces por segundo con la misma.
            let mut t = 1.25;
            while t < fin {
                assert!(se_ve(&w.modelo(&fotos[1], en(t))) && w.activo(), "{t}");
                t += 0.25;
            }
            let m = w.modelo(&fotos[1], en(fin + 0.001));
            assert!(!se_ve(&m) && !w.activo(), "{guardado}");
            // El texto se queda mientras se apaga.
            assert_eq!(m["tiempo"], "1:31.202");
        }
    }
}

// ----------------------------------------------------------- no vuelve a salir

/// La primera foto solo pone la referencia: un récord antiguo no se anuncia.
#[test]
fn un_record_de_antes_no_se_anuncia() {
    for f in carrera() {
        assert!(!se_ve(&widget("{}").modelo(&f, en(0.0))));
    }
}

/// Apagado, no vuelve: ni con la misma foto, ni al cambiar ajustes, ni tras la
/// pausa, ni al volver de estar oculto.
#[test]
fn un_aviso_no_vuelve_a_salir() {
    let fotos = carrera();
    let hasta_apagarse = || {
        let mut w = widget("{}");
        w.modelo(&fotos[0], en(0.0));
        assert!(se_ve(&w.modelo(&fotos[1], en(0.5))));
        for i in 1..30 {
            w.modelo(&fotos[1], en(0.5 + 0.25 * f64::from(i)));
        }
        w
    };
    let mut w = hasta_apagarse();
    assert!(!se_ve(&w.modelo(&fotos[1], en(8.0))));
    for (i, guardado) in [
        r#"{"showClass":false}"#,
        r#"{"durationSeconds":15}"#,
        r#"{"showDriver":false}"#,
        "{}",
    ]
    .into_iter()
    .enumerate()
    {
        w.ajustar(&ajustado(guardado), idioma(Language::En));
        let t = 8.1 + 0.1 * f64::from(u32::try_from(i).expect("pocos"));
        assert!(!se_ve(&w.modelo(&fotos[1], en(t))), "{guardado}");
    }
    let pausa = con_estado(&fotos[1], SourceState::Paused);
    let mut w = hasta_apagarse();
    assert!(!se_ve(&w.modelo(&pausa, en(8.0))));
    assert!(!se_ve(&w.modelo(&fotos[1], en(8.2))));
    // Oculto un minuto: el anfitrión da la última en marcha, un segundo atrás, y
    // la de ahora. Lo que cayó mientras no se veía no se anuncia.
    for ahora_es in [&fotos[1], &fotos[2]] {
        let mut w = hasta_apagarse();
        assert!(!se_ve(&w.modelo(ahora_es, en(67.0))));
        assert!(!se_ve(&w.modelo(ahora_es, en(68.0))));
        // Lo siguiente, sí.
        assert!(se_ve(&w.modelo(&fotos[3], en(68.2))));
    }
}

/// En pausa el aviso acaba su tiempo, y no nace otro.
#[test]
fn la_pausa_no_lo_alarga_ni_lo_repite() {
    let fotos = carrera();
    let mut w = widget("{}");
    w.modelo(&fotos[0], en(0.0));
    w.modelo(&fotos[1], en(0.1));
    let pausa = con_estado(&fotos[2], SourceState::Paused);
    let m = w.modelo(&pausa, en(1.0));
    assert!(se_ve(&m));
    assert_eq!(
        (&m["tono"], &m["pausa_texto"]),
        (&json!("personal"), &json!("EN PAUSA"))
    );
    for i in 1..25 {
        w.modelo(&pausa, en(1.0 + 0.25 * f64::from(i)));
    }
    assert!(!se_ve(&w.modelo(&pausa, en(7.5))) && !w.activo());
    // Abierto en pausa: es la referencia, no un aviso.
    let mut w = widget("{}");
    assert!(!se_ve(&w.modelo(&pausa, en(0.0))));
    assert!(!se_ve(&w.modelo(&fotos[2], en(0.2))));
    assert!(se_ve(&w.modelo(&fotos[3], en(0.4))));
}

/// Una ventana rehecha con el aviso puesto no lo hace entrar otra vez, y una
/// rehecha después de apagarse no lo enseña.
#[test]
fn rehacer_la_ventana_no_lo_repite() {
    let medidor = medidor();
    let fotos = carrera();
    let mut w = widget("{}");
    let nada = w.modelo(&fotos[0], en(0.0));
    let puesto = w.modelo(&fotos[1], en(0.1));
    let apagado = {
        for i in 1..25 {
            w.modelo(&fotos[1], en(0.1 + 0.25 * f64::from(i)));
        }
        w.modelo(&fotos[1], en(7.0))
    };
    let fundidos = |lote: &Lote| {
        lote.operaciones
            .iter()
            .filter(|o| {
                matches!(o, Operacion::Animar { propiedad: Propiedad::Opacidad, curva, .. }
                    if (curva.fin - 0.22).abs() < 0.001)
            })
            .count()
    };
    assert_eq!(fundidos(&pintar(&*w, &puesto, &medidor)), 0, "rehecha");
    assert!(dibujos(&pintar(&*w, &apagado, &medidor)).is_empty());
    // En la misma ventana sí entra y sale fundido.
    let mut escena = Escena::nueva(w.receta(1.0).expect("receta").receta);
    for (m, t, fundido) in [(&nada, 0.0, 0), (&puesto, 1.0, 1), (&apagado, 7.0, 1)] {
        let lote = escena.actualizar(m, Instante(t), &medidor).expect("escena");
        assert_eq!(fundidos(&lote), fundido, "{t}");
    }
}

/// Otra sesión, otro coche o el dato perdido lo quitan sin anunciar nada.
#[test]
fn otra_sesion_empieza_de_cero() {
    let fotos = carrera();
    type Cambio = fn(&mut Snapshot);
    let cambios: [Cambio; 3] = [
        |f| f.epoch += 1,
        |f| f.state.session.id.0 += 1,
        |f| f.state.source_state = SourceState::Lost,
    ];
    for cambia in cambios {
        let mut w = widget("{}");
        w.modelo(&fotos[0], en(0.0));
        assert!(se_ve(&w.modelo(&fotos[1], en(0.1))));
        let mut otra = fotos[2].clone();
        cambia(&mut otra);
        assert!(!se_ve(&w.modelo(&otra, en(0.2))) && !w.activo());
    }
}

// --------------------------------------------------------------------- datos

/// Una grabación (Studio) enseña la mejor vuelta quieta; una carrera, no.
#[test]
fn la_muestra_es_solo_de_las_grabaciones() {
    let mut foto = carrera().remove(0);
    foto.origin.source.kind = SourceKind::Replay;
    let mut w = widget("{}");
    for t in [0.0, 100.0] {
        let m = w.modelo(&foto, en(t));
        assert!(se_ve(&m) && !w.activo());
        assert_eq!(
            (&m["tiempo"], &m["mejora"]),
            (&json!("1:30.904"), &json!("—"))
        );
    }
}

/// El título dice la sesión y, en clasificación, lo que queda.
#[test]
fn el_titulo_sigue_a_la_sesion() {
    let medidor = medidor();
    for (lengua, titulos, vueltas) in [
        (
            Language::Es,
            ["VUELTA RÁPIDA", "POLE PROVISIONAL", "MEJOR DE LA PRÁCTICA"],
            ["V 127", "08:42", "V 127"],
        ),
        (
            Language::En,
            ["FASTEST LAP", "PROVISIONAL POLE", "PRACTICE BEST"],
            ["L 127", "08:42", "L 127"],
        ),
    ] {
        for ((kind, titulo), vuelta) in [
            SessionKind::Race,
            SessionKind::Qualifying,
            SessionKind::Practice,
        ]
        .into_iter()
        .zip(titulos)
        .zip(vueltas)
        {
            let mut fotos = carrera();
            for f in &mut fotos {
                f.state.session.kind = Quality::Reliable(kind.clone());
                f.state.session.remaining_s = Quality::Reliable(522.0);
            }
            let mut w = widget_en("{}", lengua);
            w.modelo(&fotos[0], en(0.0));
            let m = w.modelo(&fotos[2], en(0.1));
            assert_eq!(
                (&m["titulo"], &m["vuelta"]),
                (&json!(titulo), &json!(vuelta))
            );
            dichos(&*w, &m, &medidor);
            // El reloj de la clasificación sigue corriendo.
            fotos[2].state.session.remaining_s = Quality::Reliable(521.0);
            let m = w.modelo(&fotos[2], en(1.1));
            assert_eq!(m["vuelta"] == "08:41", titulos[1] == titulo);
        }
    }
}

/// Lo que no se sabe no se inventa: ni sectores, ni coche, ni vueltas.
#[test]
fn lo_que_falta_se_dice() {
    let anuncio = |cambia: &dyn Fn(&mut vantare_domain::Car)| {
        let mut fotos = carrera();
        for f in &mut fotos {
            let yo = f.state.player.expect("jugador").car;
            let coche = f.state.cars.iter_mut().find(|c| c.id == yo).expect("coche");
            coche.last_lap_s = coche.best_lap_s;
            coche.vehicle = "Porsche 963".into();
            coche.number = "6".into();
            coche.last_sectors_s = vec![Quality::Reliable(30.0); 3];
            coche.best_sectors_s = [30.0, 31.0, 29.0].map(Quality::Reliable).to_vec();
            cambia(coche);
        }
        let mut w = widget("{}");
        w.modelo(&fotos[0], en(0.0));
        w.modelo(&fotos[1], en(0.1))
    };
    let sectores =
        |m: &Value| [1, 2, 3].map(|i| m[format!("sector_{i}")].as_str().map(str::to_owned));
    let m = anuncio(&|_| {});
    assert_eq!(m["piloto"], "André Lotterer · Porsche 963 #6");
    assert_eq!(m["mejora"], "-1.102");
    assert_eq!(
        sectores(&m),
        ["mejor", "mejor", "bien"].map(|s| Some(s.into()))
    );
    // Sin referencia, o si los sectores son de otra vuelta, no hay color.
    type Cambio = fn(&mut vantare_domain::Car);
    let sin_color: [Cambio; 3] = [
        |c| c.best_sectors_s.clear(),
        |c| c.last_sectors_s = vec![Quality::Unavailable; 3],
        |c| c.last_lap_s = Quality::Reliable(95.0),
    ];
    for cambia in sin_color {
        assert_eq!(
            sectores(&anuncio(&cambia)),
            ["nada"; 3].map(|s| Some(s.into()))
        );
    }
    let m = anuncio(&|c| {
        c.vehicle = "".into();
        c.number.clear();
        c.laps = Quality::Unavailable;
    });
    assert_eq!(
        (&m["piloto"], &m["vuelta"]),
        (&json!("André Lotterer"), &json!("—"))
    );
    let m = anuncio(&|c| c.number.clear());
    assert_eq!(m["piloto"], "André Lotterer · Porsche 963");
}

/// La primera vuelta de todas no mejora a ninguna.
#[test]
fn la_primera_vuelta_no_dice_cuanto_mejora() {
    let mut fotos = carrera();
    for c in &mut fotos[0].state.cars {
        c.best_lap_s = Quality::Unavailable;
        c.laps = Quality::Reliable(0);
    }
    for c in &mut fotos[1].state.cars {
        c.last_lap_s = c.best_lap_s;
        c.laps = Quality::Reliable(1);
    }
    let mut w = widget("{}");
    w.modelo(&fotos[0], en(0.0));
    let m = w.modelo(&fotos[1], en(0.1));
    assert!(se_ve(&m));
    assert_eq!((&m["mejora"], &m["vuelta"]), (&json!("—"), &json!("V 1")));
}

/// Los avisos sin datos, enteros; un nombre larguísimo se recorta en su sitio.
#[test]
fn nada_se_sale() {
    let medidor = medidor();
    let w = widget("{}");
    for aviso in [
        "Esperando al simulador",
        "Inicia sesión en Vantare para ver tus overlays",
        "Sign in to Vantare to see your overlays",
    ] {
        assert_eq!(dichos(&*w, &w.sin_datos(aviso), &medidor), [aviso]);
    }
    let mut fotos = carrera();
    for c in fotos.iter_mut().flat_map(|f| &mut f.state.cars) {
        c.driver.name = "Nombre Larguísimo de Piloto con Muchos Apellidos Seguidos".into();
        if let Some(clase) = &mut c.class {
            clase.name = "Una Clase de Nombre Interminable".into();
        }
    }
    let mut w = widget("{}");
    w.modelo(&fotos[0], en(0.0));
    let m = w.modelo(&fotos[1], en(0.1));
    for d in dibujos(&pintar(&*w, &m, &medidor)) {
        if let Dibujo::Texto { caja, .. } = d {
            assert!(caja.x >= 0.0 && caja.x + caja.ancho <= 480.0);
        }
    }
}

// --------------------------------------------------------------- lo que cuesta

/// Con 100 coches y un récord en cada foto. Sin cambios no se pinta nada.
#[test]
fn cien_coches_a_tiempo() {
    let medidor = medidor();
    let mut base = carrera().remove(0);
    let coche = base.state.cars[0].clone();
    for i in base.state.cars.len()..100 {
        let mut c = coche.clone();
        c.id = CarId(1000 + u32::try_from(i).expect("pocos"));
        base.state.cars.push(c);
    }
    let mut tiempo = 200_000_u32;
    let mut t = 0.0;
    let mut w = widget("{}");
    let mut escena = Escena::nueva(w.receta(1.0).expect("receta").receta);
    exigir_tope("vuelta rápida", (0.5, 2.0), || {
        let fotos: Vec<Arc<Snapshot>> = (0..300)
            .map(|_| {
                tiempo -= 1;
                base.sequence += 1;
                base.state.cars[0].best_lap_s = Quality::Reliable(f64::from(tiempo) / 1000.0);
                Arc::new(base.clone())
            })
            .collect();
        let mut ms = Vec::new();
        for f in &fotos {
            t += 0.25;
            let reloj = std::time::Instant::now();
            let m = w.modelo(f, en(t));
            escena
                .actualizar(&m, Instante(t), &medidor)
                .expect("escena");
            ms.push(reloj.elapsed().as_secs_f64() * 1000.0);
        }
        ms.split_off(30)
    });
    let m = w.modelo(&base, en(t + 0.2));
    assert!(se_ve(&m));
    let lote = escena
        .actualizar(&m, Instante(t + 0.2), &medidor)
        .expect("escena");
    let pinta = |o: &Operacion| matches!(o, Operacion::Pintar { .. });
    assert!(!lote.operaciones.iter().any(pinta), "sin cambios");
}

// --------------------------------------------------------------------- fotos

/// Lo que no está en la referencia, para mirarlo: sale con las fotos de
/// `referencia_en_png` (`VANTARE_FOTOS_WIDGET=fastest-lap=…`), en `otras`.
#[test]
#[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
fn otras_que_no_estan_en_la_referencia_en_png() {
    let Ok(pedido) = std::env::var("VANTARE_FOTOS_WIDGET") else {
        return;
    };
    let Some(resto) = pedido.strip_prefix("fastest-lap=") else {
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
    for (lengua, sufijo) in [(Language::Es, "es"), (Language::En, "en")] {
        for (sesion, kind) in [
            ("carrera", SessionKind::Race),
            ("qualy", SessionKind::Qualifying),
            ("practica", SessionKind::Practice),
        ] {
            let mut fotos = carrera();
            for f in &mut fotos {
                f.state.session.kind = Quality::Reliable(kind.clone());
                f.state.session.remaining_s = Quality::Reliable(522.0);
            }
            for (cual, tipo) in [(1, "personal"), (2, "clase")] {
                let mut w = widget_en("{}", lengua);
                w.modelo(&fotos[0], en(0.0));
                let m = w.modelo(&fotos[cual], en(0.1));
                guardar(&format!("{sesion}-{tipo}-{sufijo}"), &*w, &m, 1.0);
            }
        }
        let fotos = carrera();
        let mut w = widget_en("{}", lengua);
        w.modelo(&fotos[0], en(0.0));
        w.modelo(&fotos[1], en(0.1));
        let m = w.modelo(&con_estado(&fotos[1], SourceState::Paused), en(0.2));
        guardar(&format!("pausa-{sufijo}"), &*w, &m, 1.0);
        guardar(&format!("grande-{sufijo}"), &*w, &m, 1.5);
    }
    let mut w = widget("{}");
    let m = w.modelo(&carrera()[0], en(0.0));
    guardar("sin-aviso", &*w, &m, 1.0);
    let m = w.sin_datos("Inicia sesión en Vantare para ver tus overlays");
    guardar("sin-acceso", &*w, &m, 1.0);
}
