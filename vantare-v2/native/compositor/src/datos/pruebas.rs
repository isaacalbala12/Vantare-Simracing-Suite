use std::io::BufRead;

use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::geometry::Geometry;
use vantare_domain::widget_session::ShowIn;
use vantare_domain::widget_settings::relative::Settings;
use vantare_domain::{DrivingSituation, Quality, Snapshot, SourceState};
use vantare_ipc::layout::{Instance, Layout, OffTrack};

use super::disposicion::{self, Monitor};
use super::modelo::{Ajustes, Memoria, modelo, tablero};
use super::{fuente, opciones};

const CONTRATO: &str = include_str!("relativo.modelo.json");
/// El que usa `examples/relativo`: el modelo debe seguir cumpliéndolo.
const CONTRATO_EJEMPLO: &str = include_str!("../../modelos/relativo.modelo.json");

fn demo() -> Vec<Snapshot> {
    fuente::fotos_de_escena(fuente::DEMO).expect("escena incluida")
}

/// Las filas del modelo son, hueco a hueco, las del `Board` del Relative actual.
fn comparar(foto: &Snapshot, ajustes: &Ajustes) -> usize {
    let board = tablero(foto, ajustes);
    let m = modelo(foto, ajustes);
    let filas = m["filas"].as_array().expect("filas");
    let esperando = !board.player_present
        || matches!(board.source_state, SourceState::Waiting | SourceState::Lost);
    if esperando {
        assert_eq!(filas.len(), 0);
        assert_eq!(m["pie"], "espera");
        return 0;
    }
    assert_eq!(filas.len(), board.slots.len());
    let mut coches = 0;
    for (fila, hueco) in filas.iter().zip(&board.slots) {
        let Some(row) = hueco else {
            assert_eq!(fila["vacio"], true);
            continue;
        };
        coches += 1;
        assert_eq!(fila["id"], row.id.0.to_string());
        assert_eq!(fila["gap"], row.rich_gap.as_ref());
        assert_eq!(fila["posicion"], row.class_position.as_ref());
        assert_eq!(fila["boxes"], row.in_pits);
        assert_eq!(fila["jugador"], row.is_player);
        assert_eq!(
            fila["vueltas_visible"],
            row.lap_delta.is_some_and(|v| v != 0)
        );
    }
    coches
}

fn golden(nombre: &str) -> usize {
    let ruta = format!(
        "{}/../runtime/tests/golden/{nombre}",
        env!("CARGO_MANIFEST_DIR")
    );
    let archivo = std::fs::File::open(ruta).expect("golden");
    let lineas = std::io::BufReader::new(flate2::read::GzDecoder::new(archivo)).lines();
    let todas = Ajustes::de(
        &Settings {
            class_scope: "all".into(),
            content_version: 1,
            ..Settings::default()
        },
        Preferences::default(),
    );
    let fabrica = disposicion::ajustes(&Layout::default());
    let mut fotos = 0;
    for linea in lineas {
        let foto = vantare_ipc::snapshot_from_saved_json(&linea.expect("línea")).expect("foto");
        comparar(&foto, &fabrica);
        comparar(&foto, &todas);
        fotos += 1;
    }
    fotos
}

#[test]
fn golden_lmu_mismas_filas() {
    assert_eq!(golden("lmu.jsonl.gz"), 10);
}

#[test]
fn golden_lmu47_mismas_filas() {
    assert_eq!(golden("lmu47.jsonl.gz"), 3839);
}

/// La demo tiene coches a ambos lados; los goldens (todos en boxes) no.
#[test]
fn demo_mismas_filas_y_contrato() {
    let ajustes = disposicion::ajustes(&Layout::default());
    assert!(demo().iter().map(|f| comparar(f, &ajustes)).sum::<usize>() > 10);
    for contrato in [CONTRATO, CONTRATO_EJEMPLO] {
        let contrato: Value = serde_json::from_str(contrato).expect("contrato");
        for foto in demo() {
            let m = modelo(&foto, &ajustes);
            for campo in contrato["campos"].as_object().expect("campos").keys() {
                assert!(m.get(campo).is_some(), "falta {campo}");
            }
        }
    }
}

#[test]
fn en_pausa_conserva_la_tabla_y_lo_dice() {
    let ajustes = disposicion::ajustes(&Layout::default());
    let mut memoria = Memoria::default();
    let mut foto = demo()[0].clone();
    let antes = memoria.pintar(&foto, &ajustes, 0.0);
    foto.state.source_state = SourceState::Paused;
    let pausa = memoria.pintar(&foto, &ajustes, 0.1);
    assert_eq!(pausa["filas"], antes["filas"]);
    assert_eq!(pausa["pausa_texto"], "EN PAUSA");
}

#[test]
fn disposicion_sitio_y_ocultacion() {
    let mut layout = Layout {
        hide_off_track: true,
        ..Layout::default()
    };
    layout.instances.push(Instance {
        id: "r".into(),
        x: 100.0,
        y: 50.0,
        visible: true,
        show_in: ShowIn::default(),
        opacity: 1.0,
        geometry: Geometry::default(),
        settings: vantare_domain::widget_settings::Settings::Relative(Settings::default()),
        off_track: OffTrack::Inherit,
    });
    let pantalla = Monitor {
        x: 0,
        y: 0,
        ancho: 2560,
        alto: 1440,
        escala: 1.5,
    };
    let (instancia, _) = disposicion::relative(&layout).expect("relative");
    let sitio =
        disposicion::sitio(instancia, &disposicion::ajustes(&layout), &[pantalla]).expect("dentro");
    assert_eq!((sitio.x, sitio.y, sitio.ancho), (150, 75, 630));
    assert_eq!(
        disposicion::sitio(instancia, &disposicion::ajustes(&layout), &[]),
        None
    );
    let mut foto = demo()[0].clone();
    foto.state.driving_situation = DrivingSituation::OnTrack;
    foto.state.session.kind = Quality::Reliable(vantare_domain::SessionKind::Race);
    assert!(disposicion::visible(&layout, Some(&foto)));
    foto.state.driving_situation = DrivingSituation::Garage;
    assert!(!disposicion::visible(&layout, Some(&foto)));
    assert!(!disposicion::visible(&Layout::default(), None));
}

#[test]
fn argumentos_del_supervisor() {
    let leer = |a: &[&str]| opciones::leer(a.iter().map(|s| (*s).to_owned()));
    let o = leer(&["--start-hidden", "--fuente", "pipe:qa", "--control-stdin"]).expect("ok");
    assert!(o.start_hidden && o.control_stdin);
    assert_eq!(o.tuberia.as_deref(), Some("qa"));
    for malo in [
        &["--fuente", "local"][..],
        &["--layout"],
        &["--demo", "--demo"],
        &["4"],
    ] {
        assert!(leer(malo).is_err(), "{malo:?}");
    }
}

/// Textos que la escena manda pintar con estos modelos, y la receta valida.
#[cfg(windows)]
fn pintado(ajustes: &Ajustes, zoom: f32, modelos: &[Value]) -> Vec<(String, f32)> {
    use crate::escena::Escena;
    use crate::escena::capas::{Dibujo, Instante, Operacion};

    let texto =
        crate::plataforma::Texto::nuevo(crate::plataforma::Fuentes::Paquete).expect("DirectWrite");
    let mut escena = Escena::nueva(
        super::recursos::receta_de(ajustes, zoom)
            .expect("receta")
            .receta,
    );
    let mut textos = Vec::new();
    for (i, m) in modelos.iter().enumerate() {
        let lote = escena
            .actualizar(m, Instante(i as f64), &texto)
            .expect("maquetación");
        for operacion in &lote.operaciones {
            if let Operacion::Pintar { dibujos, .. } = operacion {
                for d in dibujos {
                    if let Dibujo::Texto { texto, fuente, .. } = d {
                        textos.push((texto.clone(), fuente.tamano));
                    }
                }
            }
        }
    }
    assert!(texto.tomar_error_medicion().is_none());
    textos
}

#[cfg(windows)]
fn dice(textos: &[(String, f32)], esperado: &str) -> bool {
    textos.iter().any(|(t, _)| t.contains(esperado))
}

#[cfg(windows)]
#[test]
fn la_receta_maqueta_todos_los_estados() {
    let ajustes = disposicion::ajustes(&Layout::default());
    let mut modelos: Vec<Value> = demo().iter().map(|f| modelo(f, &ajustes)).collect();
    modelos.push(super::modelo::modelo_de_texto("Sin acceso", &ajustes));
    let textos = pintado(&ajustes, 1.0, &modelos);
    for esperado in [
        "Lotterer",
        "EN BOXES",
        "FCY",
        "Esperando al simulador",
        "Sin acceso",
    ] {
        assert!(dice(&textos, esperado), "falta {esperado}");
    }
}

/// Capturas por software (WARP), sin ventana. Solo si `VANTARE_CAPTURAS` indica
/// la carpeta de destino.
#[cfg(windows)]
#[test]
fn capturas() {
    use crate::escena::Escena;
    use crate::escena::capas::Instante;
    use crate::plataforma::{CapturaSoftware, Fuentes};
    use vantare_domain::widget_settings::look::{Accent, Tone};
    use vantare_domain::widget_settings::relative::vantare_template;
    use vantare_domain::{Flag, FlagKind, FlagScope};

    let Some(destino) = std::env::var_os("VANTARE_CAPTURAS").map(std::path::PathBuf::from) else {
        return;
    };
    std::fs::create_dir_all(&destino).expect("destino");
    let lienzo = CapturaSoftware::nueva(Fuentes::Paquete).expect("WARP");
    let texto = crate::plataforma::Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");

    let fabrica = disposicion::ajustes(&Layout::default());
    let completos = Ajustes::de(
        &Settings {
            columns: Some(vantare_template("expanded")),
            class_scope: "all".into(),
            content_version: 1,
            brand_visible: Some(true),
            ..Settings::default()
        },
        Preferences::default(),
    );
    let neutro = Ajustes::de(
        &Settings {
            style: Tone::Neutro,
            accent: Accent::Amber,
            ..Settings::default()
        },
        Preferences::default(),
    );
    let fotos = demo();
    let bandera = |alcance| {
        let mut foto = fotos[0].clone();
        foto.state.flags = Quality::Reliable(vec![Flag {
            kind: FlagKind::Yellow,
            scope: alcance,
        }]);
        foto
    };
    let mut pausa = fotos[0].clone();
    pausa.state.source_state = SourceState::Paused;
    let mut memoria = Memoria::default();
    let en_pausa = {
        memoria.pintar(&fotos[0], &fabrica, 0.0);
        memoria.pintar(&pausa, &fabrica, 0.1)
    };
    let casos: Vec<(&str, &Ajustes, f32, Value)> = vec![
        ("carrera", &fabrica, 1.0, modelo(&fotos[0], &fabrica)),
        ("trafico", &fabrica, 1.0, modelo(&fotos[1], &fabrica)),
        ("boxes", &fabrica, 1.0, modelo(&fotos[2], &fabrica)),
        (
            "fcy",
            &fabrica,
            1.0,
            modelo(&bandera(FlagScope::Session), &fabrica),
        ),
        (
            "amarilla",
            &fabrica,
            1.0,
            modelo(&bandera(FlagScope::Sector(1)), &fabrica),
        ),
        ("pausa", &fabrica, 1.0, en_pausa),
        ("espera", &fabrica, 1.0, modelo(&fotos[4], &fabrica)),
        ("completo", &completos, 1.0, modelo(&fotos[0], &completos)),
        (
            "completo-trafico",
            &completos,
            1.0,
            modelo(&fotos[1], &completos),
        ),
        ("neutro-ambar", &neutro, 1.0, modelo(&fotos[0], &neutro)),
        ("grande", &fabrica, 1.6, modelo(&fotos[2], &fabrica)),
    ];
    // Momentos de la carrera de la demo, con los destellos que le tocan.
    let carrera = super::demo::Demo::nueva().expect("demo");
    let mut memoria = Memoria::default();
    let mut casos = casos;
    let momentos = [
        ("demo-05-salida", 5.0),
        ("demo-09-adelantas", 9.5),
        ("demo-22-amarilla", 22.0),
        ("demo-30-boxes", 28.2),
        ("demo-43-te-pasan", 42.9),
    ];
    for i in 0..500_u32 {
        let t = f64::from(i) * super::demo::PASO_S;
        let m = memoria.pintar(&carrera.foto(t), &fabrica, t);
        for (nombre, momento) in momentos {
            if (t - momento).abs() < super::demo::PASO_S / 2.0 {
                casos.push((nombre, &fabrica, 1.0, m.clone()));
            }
        }
    }
    let eficiencia = Ajustes::de(&Settings::eficiencia(), Preferences::default());
    let configurada = Ajustes::de(
        &Settings {
            columns: Some(vantare_template("expanded")),
            footer_slots: vec!["position".into(), "lastLap".into()],
            ..Settings::eficiencia()
        },
        Preferences::default(),
    );
    casos.push((
        "eficiencia",
        &eficiencia,
        1.0,
        modelo(&fotos[0], &eficiencia),
    ));
    casos.push((
        "eficiencia-boxes",
        &eficiencia,
        1.0,
        modelo(&fotos[2], &eficiencia),
    ));
    casos.push((
        "eficiencia-espera",
        &eficiencia,
        1.0,
        modelo(&fotos[4], &eficiencia),
    ));
    casos.push((
        "eficiencia-columnas",
        &configurada,
        1.3,
        modelo(&fotos[0], &configurada),
    ));
    for (nombre, ajustes, zoom, m) in casos {
        let mut ajustes = ajustes.clone();
        ajustes.zoom = zoom;
        let mut escena = Escena::nueva(
            super::recursos::receta_de(&ajustes, zoom)
                .expect("receta")
                .receta,
        );
        let lote = escena
            .actualizar(&m, Instante(0.0), &texto)
            .expect("maquetación");
        // El desenfoque de 26 DIP ocupa hasta tres sigmas, más el offset de 10 DIP.
        let margen = if ajustes.aspecto == vantare_domain::widget_settings::look::Look::Eficiencia {
            0.0
        } else {
            (90.0 * zoom).ceil()
        };
        let tamano = (
            (super::diseno::ancho(&ajustes) * zoom + 2.0 * margen).ceil() as u32,
            (super::diseno::alto(&ajustes) * zoom + 2.0 * margen).ceil() as u32,
        );
        lienzo
            .capturar_con_origen(
                &lote,
                Instante(30.0),
                tamano,
                (margen, margen),
                &destino.join(format!("{nombre}.png")),
            )
            .expect("captura");
    }
}

/// Reproduce las mismas fotos que el lote del Relative de referencia.
#[cfg(windows)]
#[test]
fn capturas_referencia() {
    use crate::escena::{Escena, capas::Instante};
    use crate::plataforma::CapturaSoftware;

    let Some(referencia) = std::env::var_os("VANTARE_REFERENCIA").map(std::path::PathBuf::from)
    else {
        return;
    };
    let destino = std::path::PathBuf::from(std::env::var_os("VANTARE_CAPTURAS").expect("destino"));
    std::fs::create_dir_all(&destino).expect("destino");
    // Con las fuentes en memoria, como el programa.
    let lienzo = CapturaSoftware::nueva(crate::plataforma::Fuentes::Paquete).expect("WARP");
    // Las mismas fotos en cada aspecto; Eficiencia va a `eficiencia/`.
    for (ajustes, carpeta, tamano) in [
        (disposicion::ajustes(&Layout::default()), "", (420, 265)),
        (
            Ajustes::de(&Settings::eficiencia(), Preferences::default()),
            "eficiencia",
            (470, 277),
        ),
    ] {
        let destino = destino.join(carpeta);
        std::fs::create_dir_all(&destino).expect("destino");
        let receta = super::recursos::receta_de(&ajustes, 1.0)
            .expect("receta")
            .receta;
        for fichero in std::fs::read_dir(&referencia).expect("referencia") {
            let ruta = fichero.expect("entrada de referencia").path();
            let Some(nombre) = ruta
                .file_name()
                .and_then(|n| n.to_str())
                .and_then(|n| n.strip_suffix(".snapshot.json"))
            else {
                continue;
            };
            let entrada = std::fs::read_to_string(&ruta).expect("foto de referencia");
            let foto = vantare_ipc::snapshot_from_saved_json(&entrada).expect("foto de referencia");
            let lote = Escena::nueva(receta.clone())
                .actualizar(&modelo(&foto, &ajustes), Instante(0.0), &lienzo.texto)
                .expect("maquetación");
            lienzo
                .capturar(
                    &lote,
                    Instante(30.0),
                    tamano,
                    &destino.join(format!("{nombre}.png")),
                )
                .expect("captura");
        }
    }
}

/// La característica de desarrollo nunca entra en el paquete de usuarios.
#[test]
fn el_paquete_nunca_va_sin_derechos() {
    let cargo = include_str!("../../Cargo.toml");
    assert!(cargo.contains("default = []"));
    assert!(include_str!("../bin/vantare-relativo.rs").contains(
        "#[cfg(all(feature = \"paquete\", feature = \"desarrollo-sin-derechos\"))]\ncompile_error!"
    ));
}

/// La demostración recorre adelantamientos en los dos sentidos, boxes, amarilla
/// y un doblado, y en cada foto las posiciones concuerdan con las diferencias.
#[test]
fn demo_de_carrera_coherente() {
    use super::demo::{DURACION_S, Demo, PASO_S};

    let carrera = Demo::nueva().expect("demo");
    let ajustes = disposicion::ajustes(&Layout::default());
    let mut memoria = Memoria::default();
    let mut vistos = std::collections::BTreeSet::new();
    for i in 0..(DURACION_S / PASO_S) as u32 {
        let t = f64::from(i) * PASO_S;
        let m = memoria.pintar(&carrera.foto(t), &ajustes, t);
        if m["aviso"] == "amarilla" {
            vistos.insert("amarilla".to_owned());
        }
        let mut arriba: Option<(f64, u32)> = None;
        for fila in m["filas"].as_array().expect("filas") {
            if fila["vacio"] == true {
                continue;
            }
            vistos.insert(fila["resalte"].as_str().expect("resalte").to_owned());
            let gap: f64 = fila["gap"].as_str().expect("gap").parse().expect("número");
            if fila["vueltas"] != "" {
                assert_eq!(fila["vueltas"], "−1 V");
                vistos.insert("doblado".to_owned());
                continue;
            }
            let puesto: u32 = fila["posicion"]
                .as_str()
                .expect("posición")
                .trim_start_matches('P')
                .parse()
                .expect("puesto");
            // De arriba abajo: cada vez más atrás en pista y en la clasificación.
            if let Some((antes, puesto_antes)) = arriba {
                assert!(gap >= antes, "t={t}: {m}");
                assert!(puesto > puesto_antes, "t={t}: {m}");
            }
            arriba = Some((gap, puesto));
        }
    }
    for esperado in ["gana", "pierde", "boxes", "amarilla", "doblado"] {
        assert!(vistos.contains(esperado), "falta {esperado}: {vistos:?}");
    }
}

/// Eficiencia: filas del `Board` (nombre en mayúsculas, gap, mejor vuelta),
/// receta válida y sus textos, con columnas fijas y configuradas.
#[cfg(windows)]
#[test]
fn eficiencia_maqueta_el_mismo_tablero() {
    let fija = Ajustes::de(&Settings::eficiencia(), Preferences::default());
    let configurada = Ajustes::de(
        &Settings {
            columns: Some(vantare_domain::widget_settings::relative::vantare_template(
                "expanded",
            )),
            footer_slots: vec!["position".into()],
            ..Settings::eficiencia()
        },
        Preferences::default(),
    );
    for ajustes in [fija, configurada] {
        let foto = &demo()[0];
        let board = tablero(foto, &ajustes);
        let m = modelo(foto, &ajustes);
        let filas = m["filas"].as_array().expect("filas");
        assert_eq!(filas.len(), board.slots.len());
        for (fila, hueco) in filas.iter().zip(&board.slots) {
            if let Some(row) = hueco {
                assert_eq!(fila["id"], row.id.0.to_string());
                assert_eq!(fila["gap"], row.gap.as_ref());
                assert_eq!(fila["mejor"], row.best_lap.as_ref());
            }
        }
        let modelos: Vec<Value> = demo()
            .iter()
            .map(|f| modelo(f, &ajustes))
            .chain([super::modelo::modelo_de_texto("Sin acceso", &ajustes)])
            .collect();
        let textos = pintado(&ajustes, 1.0, &modelos);
        for esperado in ["LOTTERER", "Sin acceso"] {
            assert!(dice(&textos, esperado), "falta {esperado}");
        }
    }
}

/// Cambiar de escala sustituye la escena en un solo lote que la plataforma
/// acepta: sin ventana nueva ni un instante en blanco.
#[cfg(windows)]
#[test]
fn la_escena_nueva_entra_en_el_mismo_lote_que_sale_la_vieja() {
    use crate::escena::{Escena, capas::Instante, capas::Operacion};

    let fuentes = std::path::Path::new(env!("CARGO_MANIFEST_DIR")).join("../ui/assets/fonts");
    // SAFETY: COM del hilo de la prueba.
    unsafe {
        windows::Win32::System::Com::CoInitializeEx(
            None,
            windows::Win32::System::Com::COINIT_APARTMENTTHREADED,
        )
        .ok()
        .expect("COM");
    }
    let texto = crate::plataforma::Texto::nuevo(&fuentes).expect("DirectWrite");
    let ajustes = disposicion::ajustes(&Layout::default());
    let m = modelo(&demo()[0], &ajustes);
    let escena = |zoom| {
        Escena::nueva(
            super::recursos::receta_de(&ajustes, zoom)
                .expect("receta")
                .receta,
        )
    };
    let mut vieja = escena(1.0);
    let mut lote = vieja.actualizar(&m, Instante(0.0), &texto).expect("vieja");
    let salida = vieja.quitar_todo();
    assert_ne!(salida, crate::escena::capas::Lote::default());
    let nueva = escena(1.5)
        .actualizar(&m, Instante(1.0), &texto)
        .expect("nueva");
    assert!(
        nueva
            .operaciones
            .iter()
            .any(|o| matches!(o, Operacion::Crear { .. }))
    );
    lote.operaciones.extend(salida.operaciones);
    lote.operaciones.extend(nueva.operaciones);
    crate::plataforma::validar_suelto(&texto, &lote).expect("lote aceptado");
}

/// El programa carga las fuentes desde memoria: nada en `%TEMP%`.
#[test]
fn el_programa_no_escribe_en_la_carpeta_temporal() {
    let programa = include_str!("../bin/vantare-relativo.rs");
    assert!(!programa.contains("temp_dir") && !programa.contains("volcar_fuentes"));
}

#[test]
fn producto_exige_el_nucleo_y_no_admite_demostracion() {
    let leer = |a: &[&str]| opciones::leer(a.iter().map(ToString::to_string));
    let o = leer(&["--producto", "--nucleo", "vantare-core.exe"]).expect("producto");
    assert!(o.producto);
    assert!(leer(&["--producto"]).is_err());
    assert!(leer(&["--producto", "--nucleo", "x", "--demo"]).is_err());
}

/// Por encima de 128 coches, la tira se queda con los más cercanos.
#[test]
fn la_tira_se_queda_con_los_128_mas_cercanos() {
    let ajustes = Ajustes::de(
        &Settings {
            columns: Some(vantare_domain::widget_settings::relative::vantare_template(
                "expanded",
            )),
            ..Settings::default()
        },
        Preferences::default(),
    );
    let mut foto = demo()[0].clone();
    let yo = foto.state.player_car().expect("jugador").clone();
    let mio = yo.relative_s.last_known().copied().unwrap_or(0.0);
    foto.state.cars = (0..200_u32)
        .map(|i| {
            let mut coche = yo.clone();
            if i > 0 {
                coche.id = vantare_domain::CarId(20_000 + i);
                // Cada vez más lejos, alternando delante y detrás.
                let lejos = f64::from(i) * 0.04;
                coche.relative_s = Quality::Reliable(mio + if i % 2 == 0 { lejos } else { -lejos });
            }
            coche
        })
        .collect();
    let m = modelo(&foto, &ajustes);
    let puntos = m["puntos"].as_array().expect("puntos");
    assert_eq!(puntos.len(), 128);
    let esta = |i: u32| {
        puntos
            .iter()
            .any(|p| p["id"].as_str() == Some(&(20_000 + i).to_string()))
    };
    assert!(esta(1) && esta(100) && !esta(150), "los cercanos");
    assert!(puntos.iter().any(|p| p["jugador"] == true));
}

/// Coches (no huecos) de la tabla.
fn con_coches(m: &Value) -> usize {
    m["filas"]
        .as_array()
        .map_or(0, |f| f.iter().filter(|f| f["vacio"] != true).count())
}

/// Con una tabla guardada en marcha, lo que enseña una pausa sin coches propios
/// después de `entre`.
fn resucita(
    entre: impl FnOnce(&mut Memoria, &Ajustes, &mut vantare_domain::Snapshot) -> f64,
) -> usize {
    let ajustes = disposicion::ajustes(&Layout::default());
    let mut memoria = Memoria::default();
    let mut foto = demo()[0].clone();
    assert!(con_coches(&memoria.pintar(&foto, &ajustes, 0.0)) > 1);
    let t = entre(&mut memoria, &ajustes, &mut foto);
    foto.state.source_state = SourceState::Paused;
    foto.state.cars.clear();
    foto.state.player = None;
    con_coches(&memoria.pintar(&foto, &ajustes, t))
}

#[test]
fn en_pausa_no_resucita_la_tabla_de_otra_sesion() {
    // Control: la misma sesión sí conserva la tabla.
    assert!(resucita(|_, _, _| 1.0) > 1);
    let otra_sesion = resucita(|_, _, f| {
        f.state.session.id.0 += 1;
        1.0
    });
    assert_eq!(otra_sesion, 0, "otra sesión");
    let otra_fuente = resucita(|_, _, f| {
        f.epoch += 1;
        1.0
    });
    assert_eq!(otra_fuente, 0, "otra fuente o núcleo");
}

#[test]
fn en_pausa_no_resucita_tras_una_desconexion_larga() {
    let perdida = |hasta: f64| {
        resucita(move |memoria, ajustes, f| {
            let mut sin = f.clone();
            sin.state.source_state = SourceState::Lost;
            memoria.pintar(&sin, ajustes, 1.0);
            hasta
        })
    };
    assert!(perdida(5.0) > 1, "un corte corto la conserva");
    assert_eq!(perdida(120.0), 0);
}

#[test]
fn en_pausa_no_resucita_la_tabla_de_antes_de_perder_los_permisos() {
    let tras = resucita(|memoria, _, _| {
        memoria.olvidar();
        1.0
    });
    assert_eq!(tras, 0);
}
