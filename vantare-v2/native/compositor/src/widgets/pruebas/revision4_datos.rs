//! Cuarta revisión (#3048): lo que cada widget recuerda de antes. El mismo widget
//! con historia y uno recién nacido que solo ve lo último tienen que enseñar lo
//! mismo; lo que sobre es un dato viejo. Las que hoy fallan llevan `falla_` y
//! están ignoradas: se lanzan con `-- --ignored revision4_falla`.
use serde_json::Value;
use vantare_domain::widget_settings::Kind;
use vantare_domain::{DriverId, SourceKind};

use super::cuadro::{Cuadro, textos};
use super::*;

/// Avisos y vuelta rápida enseñan a propósito algo que ya ha pasado.
const CON_AVISO: [Kind; 2] = [Kind::SessionAlerts, Kind::FastestLap];

fn viva(d: &Definicion) -> Snapshot {
    let mut foto = escena(d.escenas[0])
        .into_iter()
        .find(|f| f.state.source_state == SourceState::Live && f.state.player.is_some())
        .unwrap_or_else(|| escena(d.escenas[0]).remove(0));
    foto.origin.source.kind = SourceKind::Live;
    foto
}

/// Lo que se lee tras estas fotos, una por segundo, con las animaciones acabadas.
fn leido(d: &Definicion, ajustes: &Settings, texto: &Texto, fotos: &[Snapshot]) -> Vec<String> {
    let mut w = estrenar(d, ajustes, Preferences::default());
    let mut ultimo = Value::Null;
    let mut t = 0.0;
    for foto in fotos {
        t += 1.0;
        ultimo = w.modelo(foto, en(t, 1.0));
    }
    // Sin foto nueva, que se asiente.
    for _ in 0..3 {
        t += 10.0;
        ultimo = w.modelo(fotos.last().expect("foto"), en(t, 1.0));
    }
    let lote = Escena::nueva(w.receta(1.0).expect("receta").receta)
        .actualizar(&ultimo, Instante(0.0), texto)
        .unwrap_or_else(|e| panic!("{:?}: {e}", d.tipo));
    let mut cuadro = Cuadro::default();
    cuadro.aplicar(&lote);
    textos(&cuadro.visto())
}

fn sigue(foto: &Snapshot, cambio: impl FnOnce(&mut Snapshot)) -> Snapshot {
    let mut otra = foto.clone();
    otra.sequence += 1;
    otra.origin.received_at += std::time::Duration::from_secs(1);
    cambio(&mut otra);
    otra
}

/// Compara, para cada widget y aspecto, con historia y sin ella. Devuelve los que
/// no coinciden.
fn comparar(
    caso: &str,
    todas: impl Fn(&Definicion) -> Vec<Snapshot>,
    ultimas: usize,
) -> Vec<String> {
    let texto = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    let mut malos = Vec::new();
    for d in todos().iter().filter(|d| !CON_AVISO.contains(&d.tipo)) {
        for ajustes in super::incremental::aspectos(d) {
            let fotos = todas(d);
            let con = leido(d, &ajustes, &texto, &fotos);
            let sin = leido(d, &ajustes, &texto, &fotos[fotos.len() - ultimas..]);
            if con != sin {
                let solo = |a: &[String], b: &[String]| -> Vec<String> {
                    a.iter().filter(|t| !b.contains(t)).cloned().collect()
                };
                println!(
                    "{caso} · {}: con historia {:?}; debería {:?}",
                    d.tipo.name(),
                    solo(&con, &sin),
                    solo(&sin, &con)
                );
                malos.push(d.tipo.name().to_owned());
            }
        }
    }
    malos.dedup();
    malos
}

/// El coche deja de ser tuyo (relevo, mirar a otro, volver al menú) y, un rato
/// después, se pausa. Lo último que se veía era «sin coche»; la pausa no puede
/// resucitar los números de cuando conducías.
#[test]
#[ignore = "falla hoy: `Pausa` guarda lo último con contenido, no lo último visto"]
fn revision4_falla_la_pausa_no_resucita_lo_de_antes_de_soltar_el_coche() {
    let malos = comparar(
        "sin coche y pausa",
        |d| {
            let mia = viva(d);
            let sin = sigue(&mia, |f| {
                f.state.player = None;
                f.state.cars.clear();
            });
            let pausa = sigue(&sin, |f| f.state.source_state = SourceState::Paused);
            vec![mia, sin, pausa]
        },
        2,
    );
    assert!(malos.is_empty(), "enseñan lo de antes: {malos:?}");
}

/// Solo se va el jugador: los demás coches siguen.
#[test]
#[ignore = "falla hoy: igual que la anterior, con los rivales en pista"]
fn revision4_falla_la_pausa_mirando_a_otro_no_ensena_tu_coche() {
    let malos = comparar(
        "de espectador y pausa",
        |d| {
            let mia = viva(d);
            let sin = sigue(&mia, |f| f.state.player = None);
            let pausa = sigue(&sin, |f| f.state.source_state = SourceState::Paused);
            vec![mia, sin, pausa]
        },
        2,
    );
    assert!(malos.is_empty(), "enseñan lo de antes: {malos:?}");
}

/// Otro coche del jugador (te bajas de uno y conduces otro), con sus datos.
#[test]
fn revision4_otro_coche_no_hereda_nada() {
    let malos = comparar(
        "otro coche",
        |d| {
            let mia = viva(d);
            let otra = sigue(&mia, |f| {
                let mio = f.state.player.map(|p| p.car);
                let otro = f.state.cars.iter().map(|c| c.id).find(|c| Some(*c) != mio);
                if let (Some(p), Some(otro)) = (&mut f.state.player, otro) {
                    p.car = otro;
                }
            });
            vec![mia, otra]
        },
        1,
    );
    assert!(malos.is_empty(), "heredan: {malos:?}");
}

/// El mismo coche con otro piloto.
#[test]
fn revision4_otro_piloto_en_el_mismo_coche() {
    let malos = comparar(
        "otro piloto",
        |d| {
            let mia = viva(d);
            let otra = sigue(&mia, |f| {
                let mio = f.state.player.map(|p| p.car);
                for c in f.state.cars.iter_mut().filter(|c| Some(c.id) == mio) {
                    c.driver.name = "Relevo Nuevo".into();
                    c.driver.id = DriverId(999);
                }
            });
            vec![mia, otra]
        },
        1,
    );
    assert!(malos.is_empty(), "heredan: {malos:?}");
}

#[test]
fn revision4_otra_sesion_u_otra_fuente_no_heredan_nada() {
    for (caso, epoca, sesion) in [("otra sesión", 0, 1), ("otra época", 1, 0)] {
        let malos = comparar(
            caso,
            |d| {
                let mia = viva(d);
                let otra = sigue(&mia, |f| {
                    f.epoch += epoca;
                    f.state.session.id.0 += sesion;
                });
                vec![mia, otra]
            },
            1,
        );
        assert!(malos.is_empty(), "{caso}: heredan {malos:?}");
    }
}

/// Perder la fuente o caducar: igual que si nunca hubiera habido otra cosa.
#[test]
fn revision4_sin_fuente_o_caducado_no_queda_lo_de_antes() {
    for estado in [SourceState::Lost, SourceState::Waiting] {
        let malos = comparar(
            &format!("{estado:?}"),
            |d| {
                let mia = viva(d);
                let otra = sigue(&mia, |f| {
                    vantare_domain::degrade(&mut f.state);
                    f.state.source_state = estado;
                });
                vec![mia, otra]
            },
            1,
        );
        assert!(malos.is_empty(), "{estado:?}: queda algo en {malos:?}");
    }
}

/// Al volver de la pausa manda la foto nueva.
#[test]
fn revision4_al_volver_de_la_pausa_manda_lo_nuevo() {
    let malos = comparar(
        "vuelta de pausa",
        |d| {
            let mia = viva(d);
            let pausa = sigue(&mia, |f| f.state.source_state = SourceState::Paused);
            let otra = sigue(&pausa, |f| {
                f.state.source_state = SourceState::Live;
                if let Some(p) = &mut f.state.player {
                    p.fuel.level_l = vantare_domain::Quality::Unavailable;
                    p.delta_best_s = vantare_domain::Quality::Unavailable;
                    p.telemetry = vantare_domain::Telemetry::default();
                }
            });
            vec![mia, pausa, otra]
        },
        1,
    );
    assert!(malos.is_empty(), "queda algo de antes: {malos:?}");
}

/// Lo que se lee con todo caducado, para mirarlo a ojo: qué números siguen y si
/// se dice que son viejos.
#[test]
#[ignore = "imprime: revision4_lo_caducado_se_dice -- --ignored --nocapture"]
fn revision4_lo_caducado_se_dice() {
    let texto = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    let avisa = |t: &[String]| {
        t.iter().any(|t| {
            let t = t.to_uppercase();
            ["ANTIGU", "ESPERANDO", "SIN DATOS", "DESCONEC", "SIN COCHE"]
                .iter()
                .any(|p| t.contains(p))
        })
    };
    for d in todos() {
        for ajustes in super::incremental::aspectos(d) {
            // Tres maneras de quedarse viejo: la fuente entera, solo las señales y
            // solo el reloj del jugador.
            for caso in ["fuente", "señales"] {
                let mia = viva(d);
                let otra = sigue(&mia, |f| {
                    vantare_domain::degrade(&mut f.state);
                    if caso == "fuente" {
                        f.state.source_state = SourceState::Stale;
                    }
                });
                let visto = leido(d, &ajustes, &texto, &[mia, otra]);
                let cifras: Vec<_> = visto
                    .iter()
                    .filter(|t| t.chars().any(|c| c.is_ascii_digit()))
                    .collect();
                let dicho = avisa(&visto);
                println!(
                    "{} · {caso}: {} · cifras {cifras:?}",
                    d.tipo.name(),
                    if dicho { "lo dice" } else { "NO LO DICE" }
                );
            }
        }
    }
}

/// La fuente sigue viva pero las señales han caducado (el juego deja de escribir
/// la clasificación o el coche). Un número con decimales que siga puesto tiene que
/// ir con su aviso. Es del dominio: el programa actual hace lo mismo.
#[test]
#[ignore = "falla hoy, y también en el programa actual"]
fn revision4_falla_un_numero_caducado_lleva_su_aviso() {
    let texto = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    let mut malos = Vec::new();
    for d in todos() {
        for ajustes in super::incremental::aspectos(d) {
            let mia = viva(d);
            let vieja = sigue(&mia, |f| vantare_domain::degrade(&mut f.state));
            let visto = leido(d, &ajustes, &texto, &[mia, vieja]);
            let avisa = visto.iter().any(|t| {
                let t = t.to_uppercase();
                ["ANTIGU", "SIN DATOS", "DESCONEC"]
                    .iter()
                    .any(|p| t.contains(p))
            });
            let numeros: Vec<_> = visto
                .iter()
                .filter(|t| {
                    let limpio = t.trim_start_matches(['+', '-', '−']);
                    limpio.contains('.') && limpio.parse::<f64>().is_ok_and(|v| v != 0.0)
                })
                .collect();
            if !avisa && !numeros.is_empty() {
                malos.push(format!("{} {numeros:?}", d.tipo.name()));
            }
        }
    }
    assert!(malos.is_empty(), "sin aviso: {}", malos.join("; "));
}
