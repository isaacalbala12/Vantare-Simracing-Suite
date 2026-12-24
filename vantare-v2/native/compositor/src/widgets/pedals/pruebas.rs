use vantare_domain::format::Language;

use super::modelo::Aviso;
use super::*;
use crate::escena::Medidor;
use crate::escena::capas::Fuente;
use crate::plataforma::{Fuentes, Texto};

fn mide(texto: &str, familia: &str, peso: u16) -> f32 {
    let fuente = Fuente {
        familia: familia.into(),
        peso,
        tamano: 100.0,
        interletra: 0.0,
        interlinea: 100.0,
        tabulares: true,
        mayusculas: false,
    };
    let medidor = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    medidor.medir(texto, &fuente).0 / 100.0
}

/// Con estos anchos se encoge la letra de los avisos: si cambia la fuente o un
/// texto, hay que copiar aquí los nuevos.
#[test]
fn los_anchos_de_los_avisos_son_los_reales() {
    let mut mal = Vec::new();
    for es in [true, false] {
        for aviso in Aviso::TODOS {
            for (aspecto, familia, peso) in [
                (Look::Vantare, "Rajdhani", 600),
                (Look::Eficiencia, "Inter", 700),
            ] {
                if aviso == Aviso::Limitador && aspecto == Look::Eficiencia {
                    continue;
                }
                for linea in aviso.lineas(aspecto, es).iter().filter(|l| !l.is_empty()) {
                    let real = mide(linea, familia, peso);
                    let dicho = match aspecto {
                        Look::Vantare => diseno::ancho_del_aviso(linea),
                        Look::Eficiencia => eficiencia::ancho_de_linea(linea),
                    };
                    if (real - dicho).abs() > 0.002 {
                        mal.push(format!("{familia} {linea:?} => {real:.4}"));
                    }
                }
            }
        }
    }
    assert!(mal.is_empty(), "{mal:#?}");
    let _ = Language::Es;
}
