//! Lo que se le exige a cualquier widget del registro, sin que su autor
//! escriba nada. Por software, sin ventana.
use std::path::Path;

use vantare_domain::format::{Language, Preferences};
use vantare_domain::widget_settings::Settings;
use vantare_domain::{CarId, Snapshot, SourceState};

use super::{Definicion, Momento, Widget, todos};
use crate::datos::fuente;
use crate::escena::Escena;
use crate::escena::capas::{Curva, Instante, Lote, Operacion, Propiedad};
use crate::plataforma::{CapturaSoftware, Fuentes, Texto, validar_suelto};

fn estrenar(d: &Definicion, ajustes: &Settings, prefs: Preferences) -> Box<dyn Widget> {
    let mut widget = (d.nuevo)();
    widget.ajustar(ajustes, prefs);
    widget.completar(true);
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

/// Cómo se mueve la primera barra que se mueve.
pub fn largo(lote: &Lote) -> Option<&Curva> {
    lote.operaciones.iter().find_map(|o| match o {
        Operacion::Animar {
            propiedad: Propiedad::Largo,
            curva,
            ..
        } => Some(curva),
        _ => None,
    })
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

/// Exige un tope a lo que tarda cada foto, en milisegundos: mediana y peor. Sola
/// y repitiendo la pasada hasta que salga limpia: lo que haya en marcha en el
/// equipo solo puede sumar. Sin optimizar, solo lo dice.
pub fn exigir_tope(
    nombre: &str,
    (mediana, peor): (f64, f64),
    mut pasada: impl FnMut() -> Vec<f64>,
) {
    let _sola = (!cfg!(debug_assertions))
        .then(|| crate::plataforma::dibujo::esperar_a_estar_sola().expect("hilos"));
    let desde = std::time::Instant::now();
    loop {
        let mut ms = pasada();
        ms.sort_by(f64::total_cmp);
        let (media, ultima) = (ms[ms.len() / 2], ms[ms.len() - 1]);
        println!(
            "{nombre}: mediana {media:.3} ms, p99 {:.3}, peor {ultima:.3}",
            ms[ms.len() * 99 / 100]
        );
        if media <= mediana && ultima <= peor || cfg!(debug_assertions) {
            return;
        }
        assert!(
            desde.elapsed().as_secs() < 30,
            "{nombre}: {media:.3} ms y {ultima:.3} la peor; el tope es {mediana} y {peor}"
        );
        std::thread::sleep(std::time::Duration::from_millis(500));
    }
}

/// Lo que se le exige a cada widget, una prueba por exigencia y widget: juntas
/// tardaban minutos sin optimizar y no se sabía cuál fallaba. El que falte aquí lo
/// caza `ningun_widget_se_queda_sin_pruebas`.
macro_rules! por_widget {
    ($($widget:ident),* $(,)?) => {
        $(mod $widget {
            use crate::widgets::$widget::DEFINICION as D;

            #[test]
            fn pinta_sus_escenas_y_lo_raro() {
                super::examinar(&D, super::lo_primero);
            }
            #[test]
            fn sin_cada_dato_se_dice() {
                super::examinar(&D, |e| e.sin_cada_dato());
            }
            #[test]
            fn con_otros_ajustes() {
                super::examinar(&D, |e| e.otros_ajustes());
            }
            #[test]
            fn diez_minutos_sin_crecer() {
                super::examinar(&D, |e| e.diez_minutos());
            }
            #[test]
            fn cada_foto_sale_igual_que_de_cero() {
                super::incremental::cada_foto(&D);
            }
            #[test]
            fn mil_cambios_al_azar_salen_igual_que_de_cero() {
                super::incremental::mil_cambios(&D);
            }
            #[test]
            fn revision4_la_ventana_ensena_lo_mismo_que_una_nueva() {
                super::revision4_azar::al_azar(&D, 6, 700);
            }
        })*

        #[test]
        fn ningun_widget_se_queda_sin_pruebas() {
            let con = [$(crate::widgets::$widget::DEFINICION.tipo),*];
            let hay: Vec<_> = todos().iter().map(|d| d.tipo).collect();
            assert_eq!(hay, con, "añade el widget a `por_widget!`, en el orden de `TODOS`");
        }
    };
}

por_widget!(
    broadcast_tower,
    car_damage_visual,
    delta,
    delta_trace,
    fastest_lap,
    fuel_strategy,
    head_to_head,
    input_telemetry,
    multiclass_relative,
    pedals,
    pedals_telemetry,
    racing_flags,
    radar,
    relative,
    session_alerts,
    standings,
    track_map,
    track_weather,
);

fn examinar(d: &Definicion, que: impl Fn(&Examen<'_>)) {
    assert!(
        !d.escenas.is_empty(),
        "{:?}: sin escenas en `DEFINICION`",
        d.tipo
    );
    let texto = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    que(&Examen { d, texto: &texto });
}

/// Todas las exigencias seguidas, para las muestras mal hechas a propósito.
fn exigir(d: &Definicion) {
    examinar(d, |examen| {
        lo_primero(examen);
        examen.sin_cada_dato();
        examen.otros_ajustes();
        examen.diez_minutos();
    });
}

/// Las rápidas, que son las que dicen algo más claro.
fn lo_primero(examen: &Examen<'_>) {
    examen.se_oculta();
    examen.dice_el_aviso();
    examen.crece_entero();
    let fabrica = Settings::default_for(examen.d.tipo);
    for (idioma, zoom, reducido) in [
        (Language::Es, 1.0, false),
        (Language::En, 1.5, false),
        (Language::Es, 0.6, true),
    ] {
        let prefs = Preferences {
            language: idioma,
            ..Preferences::default()
        };
        examen.escenas(&fabrica, prefs, zoom, reducido);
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

mod cuadro;
mod exigencias;
use exigencias::Examen;
mod incremental;
mod referencia;
mod revision3_contrato;
mod revision4_azar;
mod revision4_datos;
mod tamanos;
