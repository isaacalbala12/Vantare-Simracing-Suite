//! Lo propio del Delta: cada ajuste, los datos raros, el movimiento, lo que
//! cambia por foto y lo que tarda. Lo común lo exige `widgets/pruebas.rs`.
use std::path::Path;

use serde_json::Value;
use vantare_domain::Snapshot;

use super::DEFINICION;
use crate::datos::fuente;
use crate::escena::Escena;
use crate::escena::Medidor;
use crate::escena::capas::{Fuente, Instante};
use crate::plataforma::{CapturaSoftware, Fuentes, Texto};
use crate::widgets::{Momento, Widget};
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::Settings as Todos;

fn en(ahora: f64) -> Momento {
    Momento {
        ahora,
        zoom: 1.0,
        reducido: false,
    }
}

fn escena(nombre: &str) -> Vec<Snapshot> {
    let ruta = Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("../ui/fixtures")
        .join(format!("{nombre}.scene.json"));
    fuente::fotos_de_escena(&std::fs::read_to_string(ruta).expect("escena")).expect("escena")
}

fn widget(ajustes: &Todos) -> Box<dyn Widget> {
    let mut w = (DEFINICION.nuevo)();
    w.ajustar(ajustes, Preferences::default());
    w
}

/// Las 48 fotos con todo ya quieto. La referencia se tomó así («espera a que el
/// movimiento termine»), mientras que `referencia_en_png` mira a los 0,8 s, con
/// un aviso de vuelta aún a la vista. Quedan en `<carpeta>/reposo`.
#[test]
#[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
fn referencia_en_png_en_reposo() {
    let Ok(pedido) = std::env::var("VANTARE_FOTOS_WIDGET") else {
        return;
    };
    let partes: Vec<_> = pedido.splitn(3, '=').collect();
    let ["delta", lote, carpeta] = partes[..] else {
        return;
    };
    let pedidos: Vec<Value> =
        serde_json::from_slice(&std::fs::read(lote).expect("lote")).expect("lote");
    let lienzo = CapturaSoftware::nueva(Fuentes::Paquete).expect("WARP");
    for p in pedidos.iter().filter(|p| p["widget"] == "delta") {
        let texto = |k: &str| p[k].as_str().expect("campo").replace('\\', "/");
        let (guion, salida) = (texto("scene"), texto("output"));
        let nombre = guion.rsplit('/').next().expect("escena");
        let fotos = escena(nombre.trim_end_matches(".scene.json"));
        let ajustes: Todos = serde_json::from_value(p["settings"].clone()).expect("ajustes");
        let hasta = p["until"].as_u64().expect("until") as usize;
        let mut w = widget(&ajustes);
        for foto in &fotos[..hasta] {
            w.modelo(foto, en(0.0));
        }
        let m = w.modelo(&fotos[hasta - 1], en(10.0));
        assert!(!w.activo(), "{salida} sigue moviéndose a los 10 s");
        let lote = Escena::nueva(w.receta(1.0).expect("receta").receta)
            .actualizar(&m, Instante(0.0), &lienzo.texto)
            .expect("maquetación");
        let cola: Vec<_> = salida.rsplit('/').take(2).collect();
        let destino = Path::new(carpeta).join("reposo").join(cola[1]);
        std::fs::create_dir_all(&destino).expect("carpeta");
        let (ancho, alto) = w.tamano();
        lienzo
            .capturar(
                &lote,
                Instante(30.0),
                (ancho.ceil() as u32, alto.ceil() as u32),
                &destino.join(cola[0]),
            )
            .expect("captura");
    }
}

/// El panel de la píldora mide lo que su texto: si cambian las letras, la tabla
/// de `diseno::avance` deja de valer y esto lo dice.
#[test]
fn la_pildora_mide_su_texto() {
    let t = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    let letra = |familia: &str, tamano: f32, interletra: f32| Fuente {
        familia: familia.into(),
        peso: if familia == "Rajdhani" { 600 } else { 400 },
        tamano,
        interletra,
        interlinea: 34.0,
        tabulares: true,
        mayusculas: false,
    };
    let etiqueta = t.medir("DELTA", &letra("Inter", 11.0, 0.3)).0;
    for (numero, mudo) in [
        ("+0.214", false),
        ("\u{2212}0.118", false),
        ("+3.567", false),
        ("\u{2212}9.840", false),
        ("—.———", false),
        ("-.---", true),
    ] {
        let suya = if mudo {
            letra("Space Mono", 18.0, 0.0)
        } else {
            letra("Rajdhani", 20.0, 0.0)
        };
        let debe = (48.0 + etiqueta + t.medir(numero, &suya).0).min(150.0);
        let es = super::diseno::ancho_de_pildora(numero, mudo);
        assert!((es - debe).abs() < 0.05, "{numero}: {es} y mide {debe}");
    }
}
