//! Tercera revisión (#3048): lo que las historias al azar no simulan.
use super::*;

const SUENO: u64 = 8 * 3600 * 1000;

/// Los dos se duermen con el equipo ocho horas. Al volver, el motor tarda en
/// rehacer la gráfica: por debajo del plazo no se le mata ni se pinta encima.
#[test]
fn revision3_volver_de_la_suspension_no_mata_al_motor() {
    for (tarda, muere) in [(0, false), (3000, false), (6000, true)] {
        for primero in [0, 137, 499] {
            let r = |latido| {
                Some(Reclamacion {
                    id: 7,
                    latido,
                    edicion: 1,
                    tipos: 1,
                })
            };
            let (mut p, _) = Principal::arrancar(0, None);
            let mut latido = 0;
            for t in (0..5000).step_by(500) {
                latido += 1;
                p.paso(t, r(latido));
            }
            let vuelve = SUENO + primero;
            let mut matado = false;
            for t in (vuelve..vuelve + 8000).step_by(500) {
                latido += u64::from(t >= vuelve + tarda);
                let o = p.paso(t, r(latido));
                matado |= o.matar;
                assert!(matado || o.cedidos == 1, "se pinta encima a los {t}");
            }
            assert_eq!(matado, muere, "tarda {tarda} ms");
        }
    }
}
