//! El Relative por el contrato es el de `vantare-relativo`: mismo modelo, mismo
//! lote y, si se piden (`VANTARE_CAPTURAS_MOTOR`), las mismas 44 imágenes.
use std::path::PathBuf;

use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::Settings as Todos;
use vantare_domain::widget_settings::look::{Accent, Look, Tone};
use vantare_domain::widget_settings::relative::{Settings, vantare_template};
use vantare_domain::{Flag, FlagKind, FlagScope, Quality, Snapshot, SourceState};

use super::DEFINICION;
use crate::datos::demo::{Demo, PASO_S};
use crate::datos::modelo::{Ajustes, Memoria, modelo};
use crate::datos::{diseno, fuente, recursos};
use crate::escena::Escena;
use crate::escena::capas::Instante;
use crate::plataforma::{CapturaSoftware, Fuentes};
use crate::widgets::{Momento, Widget};

fn momento(ahora: f64, zoom: f32) -> Momento {
    Momento {
        ahora,
        zoom,
        reducido: false,
    }
}

fn widget(ajustes: &Settings) -> Box<dyn Widget> {
    let mut w = (DEFINICION.nuevo)();
    w.ajustar(&Todos::Relative(ajustes.clone()), Preferences::default());
    w
}

struct Caso {
    nombre: String,
    ajustes: Settings,
    zoom: f32,
    /// Con margen para la sombra, como `datos::pruebas::capturas`.
    margen: bool,
    tamano: Option<(u32, u32)>,
    /// Por el programa de siempre y por el contrato.
    directo: Value,
    contrato: Value,
}

/// Una foto suelta. En 0,7 s el pulso de tráfico está apagado, como en `modelo`.
fn suelta(nombre: &str, ajustes: &Settings, zoom: f32, foto: &Snapshot) -> Caso {
    let mut directos = Ajustes::de(ajustes, Preferences::default());
    directos.zoom = zoom;
    Caso {
        nombre: nombre.into(),
        ajustes: ajustes.clone(),
        zoom,
        margen: true,
        tamano: None,
        directo: modelo(foto, &directos),
        contrato: widget(ajustes).modelo(foto, momento(0.7, zoom)),
    }
}

fn casos_de_capturas() -> Vec<Caso> {
    let fotos = fuente::fotos_de_escena(fuente::DEMO).expect("demo");
    let fabrica = Settings::default();
    let completos = Settings {
        columns: Some(vantare_template("expanded")),
        class_scope: "all".into(),
        content_version: 1,
        brand_visible: Some(true),
        ..Settings::default()
    };
    let neutro = Settings {
        style: Tone::Neutro,
        accent: Accent::Amber,
        ..Settings::default()
    };
    let eficiencia = Settings::eficiencia();
    let configurada = Settings {
        columns: Some(vantare_template("expanded")),
        footer_slots: vec!["position".into(), "lastLap".into()],
        ..Settings::eficiencia()
    };
    let bandera = |scope| {
        let mut foto = fotos[0].clone();
        foto.state.flags = Quality::Reliable(vec![Flag {
            kind: FlagKind::Yellow,
            scope,
        }]);
        foto
    };
    let mut casos = vec![
        suelta("carrera", &fabrica, 1.0, &fotos[0]),
        suelta("trafico", &fabrica, 1.0, &fotos[1]),
        suelta("boxes", &fabrica, 1.0, &fotos[2]),
        suelta("fcy", &fabrica, 1.0, &bandera(FlagScope::Session)),
        suelta("amarilla", &fabrica, 1.0, &bandera(FlagScope::Sector(1))),
        suelta("espera", &fabrica, 1.0, &fotos[4]),
        suelta("completo", &completos, 1.0, &fotos[0]),
        suelta("completo-trafico", &completos, 1.0, &fotos[1]),
        suelta("neutro-ambar", &neutro, 1.0, &fotos[0]),
        suelta("grande", &fabrica, 1.6, &fotos[2]),
        suelta("eficiencia", &eficiencia, 1.0, &fotos[0]),
        suelta("eficiencia-boxes", &eficiencia, 1.0, &fotos[2]),
        suelta("eficiencia-espera", &eficiencia, 1.0, &fotos[4]),
        suelta("eficiencia-columnas", &configurada, 1.3, &fotos[0]),
    ];
    // Con memoria: la pausa y los momentos de la carrera de demostración.
    let ajustes = Ajustes::de(&fabrica, Preferences::default());
    let mut con_memoria = |nombre: &str, fotos: &[(f64, Snapshot)]| {
        let (mut memoria, mut w) = (Memoria::default(), widget(&fabrica));
        let (mut directo, mut contrato) = (Value::Null, Value::Null);
        for (t, foto) in fotos {
            directo = memoria.pintar(foto, &ajustes, *t);
            contrato = w.modelo(foto, momento(*t, 1.0));
            assert_eq!(directo, contrato, "{nombre} en {t}");
            assert_eq!(memoria.activa(), w.activo());
        }
        casos.push(Caso {
            nombre: nombre.into(),
            ajustes: fabrica.clone(),
            zoom: 1.0,
            margen: true,
            tamano: None,
            directo,
            contrato,
        });
    };
    let mut pausa = fotos[0].clone();
    pausa.state.source_state = SourceState::Paused;
    con_memoria("pausa", &[(0.0, fotos[0].clone()), (0.1, pausa)]);
    let demo = Demo::nueva().expect("demo");
    for (nombre, pasos) in [
        ("demo-05-salida", 50),
        ("demo-09-adelantas", 95),
        ("demo-22-amarilla", 220),
        ("demo-30-boxes", 282),
        ("demo-43-te-pasan", 429),
    ] {
        let fotos: Vec<_> = (0..=pasos)
            .map(|i| (f64::from(i) * PASO_S, demo.foto(f64::from(i) * PASO_S)))
            .collect();
        con_memoria(nombre, &fotos);
    }
    casos
}

/// Las 12 fotos de referencia en los dos aspectos, si están a mano.
fn casos_de_referencia() -> Vec<Caso> {
    let Some(carpeta) = std::env::var_os("VANTARE_REFERENCIA") else {
        return Vec::new();
    };
    let mut casos = Vec::new();
    for fichero in std::fs::read_dir(carpeta).expect("referencia") {
        let ruta = fichero.expect("entrada").path();
        let nombre = ruta.file_name().and_then(|n| n.to_str()).expect("nombre");
        let Some(nombre) = nombre.strip_suffix(".snapshot.json") else {
            continue;
        };
        let foto = std::fs::read_to_string(&ruta).expect("foto");
        let foto = vantare_ipc::snapshot_from_saved_json(&foto).expect("foto");
        for (ajustes, donde, tamano) in [
            (Settings::default(), String::new(), (420, 265)),
            (Settings::eficiencia(), "eficiencia/".into(), (470, 277)),
        ] {
            let mut caso = suelta(&format!("{donde}{nombre}"), &ajustes, 1.0, &foto);
            (caso.margen, caso.tamano) = (false, Some(tamano));
            casos.push(caso);
        }
    }
    assert_eq!(casos.len(), 24);
    casos
}

#[test]
#[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
fn por_el_contrato_sale_lo_mismo_que_por_el_programa() {
    let destino = std::env::var_os("VANTARE_CAPTURAS_MOTOR").map(PathBuf::from);
    let lienzo = CapturaSoftware::nueva(Fuentes::Paquete).expect("WARP");
    let mut casos = casos_de_capturas();
    casos.extend(casos_de_referencia());
    for c in casos {
        let mut directos = Ajustes::de(&c.ajustes, Preferences::default());
        directos.zoom = c.zoom;
        let w = widget(&c.ajustes);
        let natural = (diseno::ancho(&directos), diseno::alto(&directos));
        assert_eq!(w.tamano(), (natural.0, natural.1 + diseno::PAUSA));
        assert_eq!(c.directo, c.contrato, "{}", c.nombre);
        let lote = |carga: crate::receta::Carga, m: &Value| {
            Escena::nueva(carga.receta)
                .actualizar(m, Instante(0.0), &lienzo.texto)
                .expect("maquetación")
        };
        let motor = lote(w.receta(c.zoom).expect("receta"), &c.contrato);
        let programa = lote(
            recursos::receta_de(&directos, c.zoom).expect("receta"),
            &c.directo,
        );
        assert_eq!(motor, programa, "{}", c.nombre);
        let Some(destino) = &destino else { continue };
        let margen = if c.margen && directos.aspecto != Look::Eficiencia {
            (90.0 * c.zoom).ceil()
        } else {
            0.0
        };
        let medida = |v: f32| (v * c.zoom + 2.0 * margen).ceil() as u32;
        let tamano = c.tamano.unwrap_or((medida(natural.0), medida(natural.1)));
        let ruta = destino.join(format!("{}.png", c.nombre));
        std::fs::create_dir_all(ruta.parent().expect("carpeta")).expect("carpeta");
        lienzo
            .capturar_con_origen(&motor, Instante(30.0), tamano, (margen, margen), &ruta)
            .expect("captura");
    }
}
