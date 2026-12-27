//! Un aviso sonoro suena una vez aunque los avisos de sesión cambien de
//! programa entre medias, o el que lo tocó se muera.
//!
//! Los dos programas detectan los mismos avisos. Quien va a tocar uno lo anota
//! antes en una tabla común; si ya lo tocó **otro proceso** (el otro programa, o
//! este mismo antes de reiniciarse), calla. La tabla la mantienen abierta los
//! dos: no se pierde con ninguno. Repetir uno del propio proceso es cosa suya.

use std::sync::atomic::{AtomicU64, Ordering};

pub const HUECOS: usize = 256;

/// Lo que dura una anotación: el aviso más temprano sale una hora antes, y quien
/// entra tarde podría querer tocarlo hasta el final.
const VIGENCIA_MIN: u64 = 65;
/// Minutos de reloj de pared (dan la vuelta cada dos años).
const MINUTOS: u64 = (1 << 20) - 1;
const PROCESO: u64 = (1 << 12) - 1;

/// De la clave de un aviso (`Notice::sound_key`), la misma en los dos programas,
/// a su número (FNV-1a).
#[must_use]
pub fn identidad(clave: &str) -> u32 {
    clave.bytes().fold(0x811c_9dc5, |h, byte| {
        (h ^ u32::from(byte)).wrapping_mul(0x0100_0193)
    })
}

/// Anota y dice si toca sonar. Una sola operación atómica decide entre dos
/// procesos a la vez. `proceso`: una marca de quien toca; `minuto`, de reloj.
pub fn anotar(tabla: &[AtomicU64], proceso: u32, aviso: u32, minuto: u64) -> bool {
    let Some(hueco) = tabla.get(aviso as usize % tabla.len().max(1)) else {
        return true;
    };
    let proceso = u64::from(proceso) & PROCESO;
    // Nunca 0: distingue el hueco vacío.
    let minuto = (minuto & MINUTOS).max(1);
    let nuevo = u64::from(aviso) << 32 | proceso << 20 | minuto;
    hueco
        .try_update(Ordering::AcqRel, Ordering::Acquire, |antes| {
            let cuando = antes & MINUTOS;
            let ya_ha_sonado = cuando != 0
                && antes >> 20 & PROCESO != proceso
                && antes >> 32 == u64::from(aviso)
                && minuto.abs_diff(cuando) < VIGENCIA_MIN;
            (!ya_ha_sonado).then_some(nuevo)
        })
        .is_ok()
}

#[cfg(windows)]
pub use super::windows::Sonidos;

#[cfg(test)]
mod tests {
    use super::*;

    fn tabla() -> Vec<AtomicU64> {
        (0..HUECOS).map(|_| AtomicU64::new(0)).collect()
    }

    #[test]
    fn otro_proceso_no_repite_y_el_propio_decide() {
        let t = tabla();
        let (motor, actual) = (7, 8);
        let aviso = identidad("session:1:2/Carrera/5");
        let otro = identidad("session:1:2/Carrera/1");
        assert_ne!(aviso, otro);
        assert!(anotar(&t, motor, aviso, 1000));
        assert!(!anotar(&t, actual, aviso, 1000), "sonaría dos veces");
        assert!(!anotar(&t, actual, aviso, 1050), "entra tarde");
        assert!(!anotar(&t, 9, aviso, 1001), "el motor, reiniciado");
        assert!(anotar(&t, actual, otro, 1001), "otro aviso sí");
        assert!(anotar(&t, motor, aviso, 1002), "cosa suya");
        assert!(anotar(&t, actual, aviso, 1002 + VIGENCIA_MIN));
        // Sin tabla, como siempre.
        assert!(anotar(&[], actual, aviso, 1000));
    }

    #[test]
    fn a_la_vez_solo_suena_uno() {
        for ronda in 0..200_u32 {
            let t = tabla();
            let salida = std::sync::Barrier::new(2);
            let suenan = std::thread::scope(|s| {
                [1, 2]
                    .map(|p| {
                        let (t, salida) = (&t, &salida);
                        s.spawn(move || {
                            salida.wait();
                            anotar(t, p, ronda, 1000)
                        })
                    })
                    .map(|h| h.join().expect("hilo"))
            });
            assert_eq!(suenan.iter().filter(|s| **s).count(), 1);
        }
    }
}
