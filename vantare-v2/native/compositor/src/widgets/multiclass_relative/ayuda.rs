//! Para las pruebas de Multiclase, Cara a cara y Torre: qué se ve de un lote y
//! las fotos que no están en la referencia.
use std::collections::{HashMap, HashSet};

use serde_json::{Value, json};
use vantare_domain::format::{Language, Preferences};
use vantare_domain::widget_settings::Settings;
use vantare_domain::{Car, CarId, Snapshot, SourceState};

use crate::datos::fuente::fotos_de_escena;
use crate::escena::capas::{Dibujo, Instante, Lote, Operacion, Propiedad};
use crate::escena::{Escena, Medidor};
use crate::plataforma::{CapturaSoftware, Fuentes, Texto};
use crate::widgets::{Definicion, Momento, Widget};

pub fn texto() -> Texto {
    Texto::nuevo(Fuentes::Paquete).expect("DirectWrite")
}

pub fn en(ahora: f64) -> Momento {
    Momento {
        ahora,
        zoom: 1.0,
        reducido: false,
    }
}

pub fn idioma(language: Language) -> Preferences {
    Preferences {
        language,
        ..Preferences::default()
    }
}

pub fn estrenar(d: &Definicion, ajustes: &Settings, language: Language) -> Box<dyn Widget> {
    let mut w = (d.nuevo)();
    w.ajustar(ajustes, idioma(language));
    w
}

/// Las fotos de una escena, de una secuencia o de una foto suelta.
pub fn fotos(archivo: &str) -> Vec<Snapshot> {
    let v: Value = serde_json::from_str(archivo).expect("json");
    if v.get("frames").is_some() {
        return fotos_de_escena(archivo).expect("escena");
    }
    let sueltas = match v {
        Value::Array(v) => v,
        una => vec![una],
    };
    let cuadros: Vec<_> = sueltas
        .into_iter()
        .map(|f| json!({ "caption": "", "snapshot": f }))
        .collect();
    let escena = json!({ "label": "", "watchFor": "", "frameMs": 100, "frames": cuadros });
    fotos_de_escena(&escena.to_string()).expect("escena")
}

pub fn con_estado(foto: &Snapshot, estado: SourceState) -> Snapshot {
    let mut foto = foto.clone();
    foto.state.source_state = estado;
    foto
}

pub fn propio(foto: &mut Snapshot) -> &mut Car {
    let id = foto.state.player.expect("jugador").car;
    coche(foto, id)
}

pub fn coche(foto: &mut Snapshot, id: CarId) -> &mut Car {
    foto.state
        .cars
        .iter_mut()
        .find(|c| c.id == id)
        .expect("coche")
}

/// La misma con 100 coches: los de más, detrás de todos.
pub fn parrilla(foto: &Snapshot) -> Snapshot {
    let mut foto = foto.clone();
    let modelo = foto.state.cars.clone();
    for i in (0_u32..).take(100 - modelo.len()) {
        let mut c = modelo[i as usize % modelo.len()].clone();
        c.id = CarId(1000 + i);
        c.position = vantare_domain::Quality::Reliable(200 + i);
        foto.state.cars.push(c);
    }
    foto
}

pub fn pintar(w: &dyn Widget, m: &Value, medidor: &Texto) -> Lote {
    Escena::nueva(w.receta(1.0).expect("receta").receta)
        .actualizar(m, Instante(0.0), medidor)
        .expect("escena")
}

/// Lo que se ve: lo oculto también se pinta, pero en una capa sin opacidad.
pub fn dibujos(lote: &Lote) -> Vec<&Dibujo> {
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
pub fn textos(lote: &Lote) -> Vec<String> {
    dibujos(lote)
        .iter()
        .filter_map(|d| match d {
            Dibujo::Texto { texto, .. } if !texto.is_empty() => Some(texto.clone()),
            _ => None,
        })
        .collect()
}

/// El color de cada texto que se ve, en `r,g,b`.
pub fn color_de(lote: &Lote, buscado: &str) -> String {
    dibujos(lote)
        .iter()
        .find_map(|d| match d {
            Dibujo::Texto { texto, color, .. } if texto == buscado => {
                let b = |v: f32| (v * 255.0).round();
                Some(format!("{},{},{}", b(color.r), b(color.g), b(color.b)))
            }
            _ => None,
        })
        .unwrap_or_else(|| panic!("no se ve «{buscado}»: {:?}", textos(lote)))
}

/// Ningún texto acaba en «…» por falta de sitio.
pub fn sin_cortes(lote: &Lote, medidor: &Texto) {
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

/// Los avisos que de verdad manda el anfitrión se leen enteros.
pub fn avisos_enteros(w: &dyn Widget, medidor: &Texto) {
    for aviso in [
        "Esperando al simulador",
        "Waiting for the simulator",
        "Inicia sesión en Vantare para ver tus overlays",
        "Sign in to Vantare to see your overlays",
    ] {
        let lote = pintar(w, &w.sin_datos(aviso), medidor);
        sin_cortes(&lote, medidor);
        let todo = textos(&lote);
        assert!(todo.iter().any(|t| t == aviso), "{todo:?}");
    }
}

/// Lo que no está en la referencia, para mirarlo: sale con las fotos de
/// `referencia_en_png` (`VANTARE_FOTOS_WIDGET=<widget>=…`), en `otras`.
pub fn guardar_otras(widget: &str, fotos: &[(String, Box<dyn Widget>, Value, f32)]) {
    let Ok(pedido) = std::env::var("VANTARE_FOTOS_WIDGET") else {
        return;
    };
    let mut partes = pedido.splitn(3, '=');
    let (Some(cual), Some(_), Some(carpeta)) = (partes.next(), partes.next(), partes.next()) else {
        return;
    };
    if cual != widget {
        return;
    }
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
