//! Cuarta revisión (#3048): el mismo sitio y el mismo tamaño en los dos
//! programas, con los ajustes de fábrica del Hub, sus variantes y las
//! disposiciones antiguas del repositorio, en las tres sesiones.
use super::*;
use vantare_compositor::datos::disposicion::{Monitor, instancias, sitio_de};
use vantare_compositor::widgets::{definicion, todos};
use vantare_domain::{Quality, SessionKind};

const PANTALLA: (i32, i32) = (2560, 1440);

fn foto(tipo: Kind, sesion: &SessionKind) -> Snapshot {
    let nombre = definicion(tipo).expect("registrado").escenas[0];
    let ruta = format!(
        "{}/fixtures/{nombre}.scene.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let texto = std::fs::read_to_string(ruta).expect("escena");
    let mut foto = vantare_compositor::datos::fuente::fotos_de_escena(&texto)
        .expect("fotos")
        .remove(0);
    foto.state.session.kind = Quality::Reliable(sesion.clone());
    foto.state.source_state = vantare_domain::SourceState::Live;
    foto
}

/// Compara una instancia; devuelve lo que no cuadra.
fn mirar(caso: &str, i: &crate::layout::Instance, malos: &mut Vec<String>) {
    let tipo = i.settings.kind();
    let Some(d) = definicion(tipo) else { return };
    let prefs = Preferences::default();
    let mut w = (d.nuevo)();
    w.ajustar(&i.settings, prefs);
    let natural = w.tamano();
    for escala in [1.0_f32, 1.5] {
        let pantalla = Monitor {
            x: 0,
            y: 0,
            ancho: PANTALLA.0,
            alto: PANTALLA.1,
            escala,
        };
        let Some(sitio) = sitio_de(i, natural, &[pantalla]) else {
            continue;
        };
        for sesion in [
            SessionKind::Practice,
            SessionKind::Qualifying,
            SessionKind::Race,
        ] {
            let foto = foto(tipo, &sesion);
            let mut o = Overlay::with_snapshot(&i.settings, prefs, Some(&foto));
            o.set_frame_size(i.geometry.size);
            let (suyo, pintado) = (o.wanted_size(), o.painted_size());
            let zoom = pintado.0 / suyo.0;
            // El motor reserva siempre el hueco del aviso de pausa (22).
            let mio = (natural.0, natural.1 - PAUSE_BANNER_HEIGHT);
            let cerca = |a: f32, b: f32| (a - b).abs() < 0.51;
            if !cerca(suyo.0, mio.0) || suyo.1 > mio.1 + 0.51 || (zoom - sitio.zoom).abs() > 0.005 {
                malos.push(format!(
                    "{} · {caso} · {sesion:?} ×{escala}: actual {suyo:?} zoom {zoom:.3}; motor {mio:?} zoom {:.3}",
                    tipo.name(), sitio.zoom
                ));
            }
        }
    }
}

fn instancia(id: &str, settings: Settings) -> crate::layout::Instance {
    crate::layout::Instance {
        id: id.into(),
        x: 10.0,
        y: 10.0,
        visible: true,
        show_in: crate::session::ShowIn::default(),
        opacity: 1.0,
        geometry: crate::geometry::Geometry::default(),
        settings,
        off_track: crate::layout::OffTrack::default(),
    }
}

#[test]
fn revision4_mismo_tamano_con_lo_de_fabrica_del_hub() {
    de_fabrica(|tipo| tipo != Kind::Standings);
}

/// En práctica y clasificación la tabla es más estrecha que en carrera. Con el
/// tamaño que guarda el Hub, el programa actual la agranda un 7 % (y le corta el
/// final por abajo); el motor la deja al 100 %, con un hueco a la derecha.
#[test]
#[ignore = "no coincide: Clasificación en práctica y clasificación; decidir cuál vale"]
fn revision4_difiere_clasificacion_fuera_de_carrera() {
    de_fabrica(|tipo| tipo == Kind::Standings);
}

fn de_fabrica(cuales: impl Fn(Kind) -> bool) {
    let texto = include_str!("../../../hub-host/data/widget-defaults.json");
    let todo: serde_json::Value = serde_json::from_str(texto).expect("json");
    let mut malos = Vec::new();
    for d in todos().iter().filter(|d| cuales(d.tipo)) {
        let suyo = &todo["widgets"][d.tipo.name()];
        let settings: Settings = serde_json::from_value(suyo["settings"].clone()).expect("ajustes");
        let mut i = instancia("fabrica", settings.clone());
        mirar("fábrica, sin tamaño", &i, &mut malos);
        let size: crate::geometry::Size =
            serde_json::from_value(suyo["size"].clone()).expect("tamaño");
        i.geometry.size = Some(size);
        mirar("fábrica, con su tamaño", &i, &mut malos);
        // Cada opción cambiada.
        let base = serde_json::to_value(&settings).expect("ajustes");
        for (clave, valor) in base.as_object().into_iter().flatten() {
            let otras: Vec<serde_json::Value> = match valor {
                serde_json::Value::Bool(b) => vec![(!b).into()],
                serde_json::Value::Number(n) if n.is_u64() => {
                    vec![1.into(), 7.into(), 12.into(), 30.into()]
                }
                serde_json::Value::Number(_) => vec![0.0.into(), 6.5.into(), 24.0.into()],
                serde_json::Value::String(_) if clave != "kind" => [
                    "eficiencia",
                    "vantare",
                    "compact",
                    "standard",
                    "expanded",
                    "pill",
                    "bar",
                    "capsule",
                    "instrument",
                    "numbers",
                    "multiclass",
                    "none",
                ]
                .iter()
                .map(|p| (*p).into())
                .collect(),
                _ => continue,
            };
            for otra in otras {
                let mut v = base.clone();
                v[clave] = otra.clone();
                if let Ok(s) = serde_json::from_value::<Settings>(v) {
                    mirar(&format!("{clave} = {otra}"), &instancia("v", s), &mut malos);
                }
            }
        }
    }
    malos.dedup();
    for m in &malos {
        println!("{m}");
    }
    assert!(malos.is_empty(), "{} no cuadran", malos.len());
}

#[test]
fn revision4_las_disposiciones_antiguas_se_leen_igual() {
    let tipos: Vec<Kind> = todos().iter().map(|d| d.tipo).collect();
    let mut malos = Vec::new();
    for (nombre, texto) in [
        ("layout", include_str!("../../fixtures/layout.json")),
        (
            "beta 0.0.975",
            include_str!("../../fixtures/layouts/native-beta-v0.0.975.json"),
        ),
        (
            "puente v2",
            include_str!("../../fixtures/layouts/v2-bridge.json"),
        ),
        (
            "golden",
            include_str!("../../../packaging/fixtures/layout.golden.json"),
        ),
        (
            "onboarding",
            include_str!("../../../hub-host/fixtures/writer-bytes/onboarding-layout.json"),
        ),
        (
            "studio",
            include_str!("../../../hub-host/fixtures/writer-bytes/studio-settings.json"),
        ),
    ] {
        let layout: crate::layout::Layout = serde_json::from_str(texto).expect(nombre);
        let mias = instancias(&layout, &tipos);
        println!(
            "{nombre}: {} instancias, {} del motor",
            layout.instances.len(),
            mias.len()
        );
        for i in mias {
            let mut i = i.clone();
            // Fuera de esta pantalla no hay nada que comparar.
            (i.x, i.y) = (10.0, 10.0);
            mirar(nombre, &i, &mut malos);
        }
    }
    // Ajustes sueltos de versiones viejas, sin sitio.
    let sueltos: serde_json::Value = serde_json::from_str(include_str!(
        "../../fixtures/layouts/widget-settings-families.json"
    ))
    .expect("familias");
    for i in sueltos["instances"].as_array().expect("lista") {
        let id = i["id"].as_str().expect("nombre");
        let settings: Settings = serde_json::from_value(i["settings"].clone()).expect(id);
        println!("{id}: {}", settings.kind().name());
        mirar(id, &instancia(id, settings), &mut malos);
    }
    assert!(malos.is_empty(), "{}", malos.join("\n"));
}
