//! Lo que se le exige a cualquier widget del registro, sin que su autor
//! escriba nada. Por software, sin ventana.
use std::path::Path;

use vantare_domain::format::{Language, Preferences};
use vantare_domain::widget_settings::Settings;
use vantare_domain::{CarId, Snapshot, SourceState};

use super::{Definicion, Momento, Widget, todos};
use crate::datos::fuente;
use crate::escena::Escena;
use crate::escena::capas::Instante;
use crate::plataforma::{CapturaSoftware, Fuentes, Texto, validar_suelto};

fn estrenar(d: &Definicion, ajustes: &Settings, prefs: Preferences) -> Box<dyn Widget> {
    let mut widget = (d.nuevo)();
    widget.ajustar(ajustes, prefs);
    widget
}

fn escena(nombre: &str) -> Vec<Snapshot> {
    let ruta = Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("../ui/fixtures")
        .join(format!("{nombre}.scene.json"));
    let texto = std::fs::read_to_string(&ruta).unwrap_or_else(|e| panic!("{nombre}: {e}"));
    fuente::fotos_de_escena(&texto).unwrap_or_else(|e| panic!("{nombre}: {e}"))
}

const fn en(ahora: f64, zoom: f32) -> Momento {
    Momento {
        ahora,
        zoom,
        reducido: false,
    }
}

/// Las fotos que no salen en las escenas: vacía, en pausa sin nada antes, sin
/// fuente y con 100 coches.
fn raras(base: &Snapshot) -> Vec<(&'static str, Snapshot)> {
    let con = |estado| {
        let mut foto = base.clone();
        foto.state.source_state = estado;
        foto
    };
    let mut parrilla = base.clone();
    if let Some(coche) = base.state.cars.first() {
        let faltan = 100_usize.saturating_sub(parrilla.state.cars.len());
        parrilla.state.cars.extend((0_u32..).take(faltan).map(|i| {
            let mut c = coche.clone();
            c.id = CarId(50_000 + i);
            c.driver.name = "Nombre Larguísimo de Piloto con Muchos Apellidos".into();
            c
        }));
    }
    vec![
        ("vacía", Snapshot::default()),
        ("en pausa", con(SourceState::Paused)),
        ("sin fuente", con(SourceState::Lost)),
        ("100 coches", parrilla),
    ]
}

#[test]
fn cualquier_widget_pinta_sus_escenas_y_lo_raro() {
    for d in todos() {
        exigir(d);
    }
}

/// Las exigencias, para un widget cualquiera.
fn exigir(d: &Definicion) {
    let texto = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    {
        assert!(!d.escenas.is_empty(), "{:?}: sin escenas", d.tipo);
        let fabrica = Settings::default_for(d.tipo);
        for (idioma, zoom) in [
            (Language::Es, 1.0),
            (Language::En, 1.5),
            (Language::Es, 0.6),
        ] {
            let prefs = Preferences {
                language: idioma,
                ..Preferences::default()
            };
            let mut widget = estrenar(d, &fabrica, prefs);
            let (ancho, alto) = widget.tamano();
            assert!(ancho >= 1.0 && alto >= 1.0, "{:?}: tamaño", d.tipo);
            let receta = widget.receta(zoom).expect("receta").receta;
            let mut modelos = vec![("sin datos".to_owned(), widget.sin_datos("Sin acceso"))];
            let mut ahora = 0.0;
            for nombre in d.escenas {
                for (i, foto) in escena(nombre).iter().enumerate() {
                    ahora += 0.1;
                    modelos.push((
                        format!("{nombre} {i}"),
                        widget.modelo(foto, en(ahora, zoom)),
                    ));
                }
            }
            for (caso, foto) in raras(&escena(d.escenas[0])[0]) {
                // Con lo que recuerda y recién nacido.
                ahora += 0.1;
                modelos.push((caso.to_owned(), widget.modelo(&foto, en(ahora, zoom))));
                let mut nuevo = estrenar(d, &fabrica, prefs);
                modelos.push((caso.to_owned(), nuevo.modelo(&foto, en(0.0, zoom))));
            }
            for (caso, mut m) in modelos {
                for oculto in [false, true] {
                    assert!(m["en_garaje"].is_boolean(), "{:?}: en_garaje", d.tipo);
                    m["en_garaje"] = oculto.into();
                    let lote = Escena::nueva(receta.clone())
                        .actualizar(&m, Instante(0.0), &texto)
                        .unwrap_or_else(|e| panic!("{:?}, {caso}: {e}", d.tipo));
                    validar_suelto(&texto, &lote)
                        .unwrap_or_else(|e| panic!("{:?}, {caso}: {e}", d.tipo));
                    assert!(texto.tomar_error_medicion().is_none(), "{caso}");
                }
            }
        }
    }
}

#[test]
fn cada_tipo_se_registra_una_vez() {
    for (i, d) in todos().iter().enumerate() {
        assert!(todos()[..i].iter().all(|otro| otro.tipo != d.tipo));
    }
}

/// Las escenas de un widget en PNG, para compararlas con el actual. Solo si
/// `VANTARE_CAPTURAS_WIDGET` es `<widget>=<carpeta>`; con `VANTARE_AJUSTES`,
/// el JSON de sus ajustes.
#[test]
#[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
fn escenas_en_png() {
    let Ok(pedido) = std::env::var("VANTARE_CAPTURAS_WIDGET") else {
        return;
    };
    let (nombre, carpeta) = pedido.split_once('=').expect("<widget>=<carpeta>");
    let tipo = nombre.parse().expect("widget");
    let d = super::definicion(tipo).expect("registrado");
    let ajustes = match std::env::var_os("VANTARE_AJUSTES") {
        Some(ruta) => {
            serde_json::from_slice(&std::fs::read(ruta).expect("ajustes")).expect("ajustes")
        }
        None => Settings::default_for(tipo),
    };
    std::fs::create_dir_all(carpeta).expect("carpeta");
    let lienzo = CapturaSoftware::nueva(Fuentes::Paquete).expect("WARP");
    for nombre in d.escenas {
        for (i, foto) in escena(nombre).iter().enumerate() {
            let mut widget = estrenar(d, &ajustes, Preferences::default());
            let (ancho, alto) = widget.tamano();
            let m = widget.modelo(foto, en(0.0, 1.0));
            let lote = Escena::nueva(widget.receta(1.0).expect("receta").receta)
                .actualizar(&m, Instante(0.0), &lienzo.texto)
                .expect("maquetación");
            lienzo
                .capturar(
                    &lote,
                    Instante(30.0),
                    (ancho.ceil() as u32, alto.ceil() as u32),
                    &Path::new(carpeta).join(format!("{nombre}-{i}.png")),
                )
                .expect("captura");
        }
    }
}

mod revision3_contrato;
