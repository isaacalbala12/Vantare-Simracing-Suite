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

const CONTRATO: &str = include_str!("../../modelos/relativo.modelo.json");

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
        assert!(filas.is_empty());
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
    let contrato: Value = serde_json::from_str(CONTRATO).expect("contrato");
    let campos: Vec<_> = contrato["campos"].as_object().expect("campos").keys().collect();
    assert!(demo().iter().map(|f| comparar(f, &ajustes)).sum::<usize>() > 10);
    for foto in demo() {
        let m = modelo(&foto, &ajustes);
        let mias: Vec<_> = m.as_object().expect("objeto").keys().collect();
        assert_eq!(mias, campos);
    }
}

#[test]
fn en_pausa_conserva_la_tabla_y_lo_dice() {
    let ajustes = disposicion::ajustes(&Layout::default());
    let mut memoria = Memoria::default();
    let mut foto = demo()[0].clone();
    let antes = memoria.pintar(&foto, &ajustes);
    foto.state.source_state = SourceState::Paused;
    let pausa = memoria.pintar(&foto, &ajustes);
    assert_eq!(pausa["filas"], antes["filas"]);
    assert_eq!(pausa["aviso_texto"], "EN PAUSA");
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
    let sitio = disposicion::sitio(instancia, 7, &[pantalla]).expect("dentro");
    assert_eq!((sitio.x, sitio.y, sitio.ancho), (150, 75, 630));
    assert_eq!(disposicion::sitio(instancia, 7, &[]), None);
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
    for malo in [&["--fuente", "local"][..], &["--layout"], &["--demo", "--demo"], &["4"]] {
        assert!(leer(malo).is_err(), "{malo:?}");
    }
}

/// La receta incluida valida, y la escena la maqueta con `DirectWrite` (sin
/// dispositivo gráfico ni ventana) en todos los estados.
#[cfg(windows)]
#[test]
fn la_receta_incluida_maqueta_todos_los_estados() {
    use crate::escena::Escena;
    use crate::escena::capas::{Dibujo, Instante, Operacion};

    let carpeta = std::env::temp_dir().join("vantare-relativo-prueba-fuentes");
    super::recursos::volcar_fuentes(&carpeta).expect("fuentes");
    let texto = crate::plataforma::Texto::nuevo(&carpeta).expect("DirectWrite");
    let mut escena = Escena::nueva(super::recursos::receta().expect("receta").receta);
    let ajustes = disposicion::ajustes(&Layout::default());
    let mut modelos: Vec<Value> = demo().iter().map(|f| modelo(f, &ajustes)).collect();
    modelos.push(super::modelo::modelo_de_texto("Sin acceso", &ajustes));
    let mut pintado = String::new();
    for (i, m) in modelos.iter().enumerate() {
        let lote = escena
            .actualizar(m, Instante(i as f64), &texto)
            .expect("maquetación");
        for operacion in &lote.operaciones {
            if let Operacion::Pintar { dibujos, .. } = operacion {
                for d in dibujos {
                    if let Dibujo::Texto { .. } = d {
                        pintado += &format!("{d:?}");
                    }
                }
            }
        }
    }
    for esperado in ["Lotterer", "EN BOXES", "Esperando al simulador", "Sin acceso"] {
        assert!(pintado.contains(esperado), "falta {esperado}");
    }
    assert!(texto.tomar_error_medicion().is_none());
}
