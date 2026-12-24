//! Tercera revisión (#3048): widgets mal hechos de formas plausibles contra las
//! exigencias automáticas. Cada prueba falla si el error de su autor pasa en verde.
use std::panic::{AssertUnwindSafe, catch_unwind};

use serde_json::{Value, json};
use vantare_domain::widget_settings::Kind;
use vantare_domain::{Car, Quality};

use super::*;
use crate::receta::{self, Carga};

const BIEN: u8 = 0;
const NO_SE_OCULTA: u8 = 1;
const UNWRAP_DE_UN_DATO: u8 = 2;
const VENTANA_CORTA: u8 = 3;
const SIN_ZOOM: u8 = 4;
const HISTORIA_SIN_TOPE: u8 = 5;
const CLAVE_REPETIDA: u8 = 6;
const CALLA_EL_AVISO: u8 = 7;
const CEROS: u8 = 8;

/// Un widget pequeño: un panel con un texto, los coches y una traza.
struct Mini<const ERROR: u8> {
    historia: Vec<Value>,
}

fn nuevo<const ERROR: u8>() -> Box<dyn Widget> {
    Box::new(Mini::<ERROR> {
        historia: Vec::new(),
    })
}

fn vuelta(coche: &Car) -> Option<f64> {
    coche.last_lap_s.last_known().copied()
}

impl<const ERROR: u8> Mini<ERROR> {
    fn modelo_con(&self, texto: &str, coches: &[Value], ahora: f64) -> Value {
        json!({ "en_garaje": false, "texto": texto, "coches": coches,
            "historia": self.historia, "ahora": ahora })
    }
}

impl<const ERROR: u8> Widget for Mini<ERROR> {
    fn ajustar(&mut self, _: &Settings, _: Preferences) {}

    fn tamano(&self) -> (f32, f32) {
        (200.0, if ERROR == VENTANA_CORTA { 38.0 } else { 60.0 })
    }

    fn receta(&self, zoom: f32) -> Result<Carga, String> {
        let z = if ERROR == SIN_ZOOM { 1.0 } else { zoom };
        let mut r = json!({ "receta": 1, "tipo": "overlay", "nombre": "mini", "modelo": "mini/1",
            "visible": "!en_garaje",
            "raiz": { "tipo": "caja", "estilo": { "ancho": "$medida.ancho", "alto": "$medida.alto",
                "fondo": "$color.panel" }, "hijos": [
                { "tipo": "texto", "texto": "{texto}",
                  "estilo": { "tipo": "$tipo.t", "color": "$color.tinta" } },
                { "tipo": "traza", "de": "historia",
                  "estilo": { "ancho": "$medida.ancho", "alto": "$medida.traza" },
                  "traza": { "fin": "{ahora}", "ventana": 6, "rango": [0, 1],
                    "lineas": [{ "color": "$color.tinta", "grosor": "$medida.raya" }] } },
                { "tipo": "lista", "de": "coches", "como": "c", "clave": "id",
                  "plantilla": { "tipo": "caja", "estilo": { "posicion": "absoluta",
                    "ancho": "$medida.raya", "alto": "$medida.raya", "fondo": "$color.tinta" } } }
            ] } });
        if ERROR == NO_SE_OCULTA {
            r.as_object_mut().expect("objeto").remove("visible");
        }
        let s = json!({ "sistema": 1, "nombre": "s", "fuentes": ["Inter"],
            "color": { "panel": "#101010", "tinta": "#ffffff" },
            "tipo": { "t": { "familia": "Inter", "peso": 400, "tamano": 12.0 * z, "interletra": 0,
                "interlinea": 16.0 * z, "tabulares": true } },
            "medida": { "ancho": 200.0 * z, "alto": 60.0 * z, "traza": 20.0 * z, "raya": 2.0 * z } });
        let m = json!({ "modelo": "mini/1", "campos": { "en_garaje": "bool", "texto": "texto",
            "ahora": "numero", "historia": { "muestras": 1 },
            "coches": { "lista": { "id": "texto" } } } });
        receta::cargar(
            ("r", &r.to_string()),
            ("s", &s.to_string()),
            ("m", &m.to_string()),
        )
        .map_err(|e| format!("{e:?}"))
    }

    fn modelo(&mut self, foto: &dyn crate::comun::pausa::Foto, momento: Momento) -> Value {
        let ahora = momento.ahora;
        self.historia.extend([json!(ahora), json!(0.5)]);
        if ERROR != HISTORIA_SIN_TOPE {
            let sobran = self
                .historia
                .chunks(2)
                .take_while(|m| m[0].as_f64().is_some_and(|t| t < ahora - 6.0))
                .count();
            self.historia.drain(..2 * sobran);
        }
        let coches: Vec<_> = foto
            .state
            .cars
            .iter()
            .map(|c| {
                let id = match ERROR {
                    CLAVE_REPETIDA => c.number.clone(),
                    _ => c.id.0.to_string(),
                };
                json!({ "id": id })
            })
            .collect();
        let texto = match foto.state.cars.first() {
            None => "—".into(),
            Some(c) if ERROR == UNWRAP_DE_UN_DATO => format!("{:.3}", vuelta(c).expect("vuelta")),
            Some(c) if ERROR == CEROS => format!("{:.3}", vuelta(c).unwrap_or(0.0)),
            Some(c) => vuelta(c).map_or("—".into(), |v| format!("{v:.3}")),
        };
        self.modelo_con(&texto, &coches, ahora)
    }

    fn sin_datos(&self, texto: &str) -> Value {
        let texto = if ERROR == CALLA_EL_AVISO { "" } else { texto };
        self.modelo_con(texto, &[], 0.0)
    }
}

/// Las exigencias rechazan un widget con este error.
fn lo_cazan<const ERROR: u8>() -> bool {
    let d = Definicion {
        tipo: Kind::Delta,
        nuevo: nuevo::<ERROR>,
        escenas: widgets_relative(),
    };
    catch_unwind(AssertUnwindSafe(|| exigir(&d))).is_err()
}

fn widgets_relative() -> &'static [&'static str] {
    super::super::relative::DEFINICION.escenas
}

#[test]
fn revision3_el_widget_de_muestra_bien_hecho_pasa() {
    assert!(!lo_cazan::<BIEN>());
}

#[test]
fn revision3_se_caza_una_clave_repetida() {
    assert!(lo_cazan::<CLAVE_REPETIDA>());
}

/// Se olvida `"visible": "!en_garaje"`: sigue en pantalla en el garaje, fuera de
/// pista y con «Ocultar» en la bandeja.
#[test]
fn revision3_se_caza_uno_que_no_se_oculta() {
    assert!(lo_cazan::<NO_SE_OCULTA>(), "pasa en verde: no se oculta");
}

/// `unwrap` de un dato que falta en un coche que sí está: en carrera se apaga.
#[test]
fn revision3_se_caza_el_unwrap_de_un_dato_que_falta() {
    let sin_vuelta = |foto: &Snapshot| foto.state.cars.first().is_some_and(|c| vuelta(c).is_none());
    let hay = widgets_relative()
        .iter()
        .flat_map(|e| escena(e))
        .any(|f| sin_vuelta(&f));
    println!("alguna escena sin última vuelta en el primer coche: {hay}");
    // Lo que pasa de verdad en una vuelta de salida.
    let mut foto = escena("relative-vantare").remove(0);
    foto.state.cars[0].last_lap_s = Quality::Unavailable;
    let en_carrera = catch_unwind(AssertUnwindSafe(|| {
        nuevo::<UNWRAP_DE_UN_DATO>().modelo(&foto, en(0.0, 1.0))
    }));
    assert!(en_carrera.is_err());
    assert!(
        lo_cazan::<UNWRAP_DE_UN_DATO>(),
        "pasa en verde: se cae en carrera"
    );
}

/// La ventana no suma los 22 puntos de la pausa: sale cortado por abajo.
#[test]
fn revision3_se_caza_una_ventana_que_corta() {
    assert!(lo_cazan::<VENTANA_CORTA>(), "pasa en verde: sale cortado");
}

/// Ignora el zoom: al agrandarlo en Studio crece la ventana y no el dibujo.
#[test]
fn revision3_se_caza_uno_que_ignora_el_zoom() {
    assert!(lo_cazan::<SIN_ZOOM>(), "pasa en verde: no cambia de tamaño");
}

/// Manda toda la historia sin recortarla: a 60 Hz llega a 4096 en 68 segundos y
/// desde ahí todo modelo se rechaza.
#[test]
fn revision3_se_caza_una_historia_que_no_para_de_crecer() {
    let texto = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    let foto = &escena("relative-vantare")[0];
    let mut w = nuevo::<HISTORIA_SIN_TOPE>();
    let mut e = Escena::nueva(w.receta(1.0).expect("receta").receta);
    let muere = (0..6000).map(|i| f64::from(i) / 60.0).find(|t| {
        let m = w.modelo(foto, en(*t, 1.0));
        // Solo se mira cerca del tope: antes no hace falta pintar.
        *t > 68.0 && e.actualizar(&m, Instante(*t), &texto).is_err()
    });
    println!("deja de pintarse a los {muere:?} s");
    assert!(muere.is_some());
    assert!(
        lo_cazan::<HISTORIA_SIN_TOPE>(),
        "pasa en verde: se congela a los {muere:?} s"
    );
}

/// No enseña el texto de `sin_datos`: sin núcleo o sin sesión sale un panel vacío.
#[test]
fn revision3_se_caza_uno_que_calla_el_aviso() {
    assert!(
        lo_cazan::<CALLA_EL_AVISO>(),
        "pasa en verde: panel vacío sin explicación"
    );
}

/// Un dato que falta sale como 0,000 en vez de «—».
#[test]
fn revision3_se_caza_un_dato_inventado() {
    assert!(
        lo_cazan::<CEROS>(),
        "pasa en verde: enseña 0,000 como si fuera un tiempo"
    );
}
