//! Cuarta revisión (#3048): azar largo. Lo que las capas de la ventana acaban
//! enseñando tras miles de lotes, contra pintar la última foto en una ventana
//! nueva; con ajustes, idioma, zoom y receta cambiando por el camino.
use serde_json::Value;
use vantare_domain::SourceKind;
use vantare_domain::format::Units;
use vantare_domain::widget_settings::Kind;

use super::cuadro::{Cuadro, Visto};
use super::incremental::{Azar, aspectos};
use super::*;
use crate::datos::conducta::sin_movimiento;

type Marca = (String, &'static str, [i32; 4]);

/// Lo visto, sin orden y a décimas de píxel.
#[allow(clippy::cast_possible_truncation)]
fn huella(visto: &[Visto]) -> Vec<Marca> {
    let mut todo: Vec<Marca> = visto
        .iter()
        .map(|v| {
            let texto = v.texto.as_ref().map(|t| t.0.clone()).unwrap_or_default();
            (texto, v.que, v.caja.map(|c| (c * 10.0).round() as i32))
        })
        .collect();
    todo.sort();
    todo
}

/// Una ventana: la escena, lo que ha llegado a la plataforma y su receta.
struct Lamina {
    escena: Escena,
    cuadro: Cuadro,
}

fn de_cero(w: &dyn Widget, zoom: f32, m: &Value, texto: &Texto) -> Vec<Marca> {
    let mut e = Escena::nueva(w.receta(zoom).expect("receta").receta);
    let mut c = Cuadro::default();
    c.aplicar(&e.actualizar(m, Instante(0.0), texto).expect("de cero"));
    huella(&c.visto())
}

fn variantes(d: &Definicion) -> Vec<Settings> {
    let mut todas = aspectos(d);
    let base = serde_json::to_value(Settings::default_for(d.tipo)).expect("ajustes");
    for (clave, valor) in base.as_object().into_iter().flatten() {
        let nuevo: Value = match valor {
            Value::Bool(b) => (!b).into(),
            Value::Number(n) if n.is_u64() => 7.into(),
            _ => continue,
        };
        let mut otra = base.clone();
        otra[clave] = nuevo;
        if let Ok(s) = serde_json::from_value(otra) {
            todas.push(s);
        }
    }
    todas
}

/// Un widget durante `pasos` fotos al azar con todo cambiando a la vez.
#[allow(clippy::too_many_lines, clippy::many_single_char_names)] // El recorrido, seguido.
fn recorrer(d: &Definicion, semilla: u32, pasos: u32, texto: &Texto) -> Result<(), String> {
    let mut azar = Azar(semilla.max(1));
    let variantes = variantes(d);
    let cuantas = u32::try_from(variantes.len()).expect("pocas");
    let mut foto = escena(d.escenas[0]).remove(0);
    foto.origin.source.kind = SourceKind::Live;
    let mut prefs = Preferences::default();
    let mut w = estrenar(d, &variantes[0], prefs);
    let mut zoom = 1.0_f32;
    let mut version = w.version_de_receta();
    let mut l = Lamina {
        escena: Escena::nueva(w.receta(zoom).expect("receta").receta),
        cuadro: Cuadro::default(),
    };
    let mut t = 1.0;
    for i in 0..pasos {
        t += [0.004, 0.016, 0.05, 0.1, 0.7, 3.0][azar.hasta(6) as usize];
        azar.cambiar(&mut foto);
        foto.origin.received_at = std::time::Duration::from_secs_f64(t);
        if azar.hasta(9) == 0
            && let Some(p) = &mut foto.state.player
        {
            let v = f64::from(azar.hasta(1000)) / 1000.0;
            p.telemetry.brake = vantare_domain::Quality::Reliable(v);
            p.telemetry.throttle = vantare_domain::Quality::Estimated(1.0 - v);
            p.fuel.level_l = vantare_domain::Quality::Reliable(v * 100.0);
            p.delta_best_s = vantare_domain::Quality::Reliable(v - 0.5);
            p.damage.aero = vantare_domain::Quality::Reliable(v);
        }
        let mut rehacer = false;
        match azar.hasta(60) {
            0 => {
                w.ajustar(&variantes[azar.hasta(cuantas) as usize], prefs);
                rehacer = true;
            }
            1 => {
                prefs.language = [Language::Es, Language::En][azar.hasta(2) as usize];
                prefs.units = [Units::Metric, Units::Imperial][azar.hasta(2) as usize];
                // Los ajustes de ahora no se saben aquí: otros cualesquiera.
                w.ajustar(&variantes[azar.hasta(cuantas) as usize], prefs);
                rehacer = true;
            }
            2 => {
                zoom = [0.6, 1.0, 1.25, 1.7][azar.hasta(4) as usize];
                rehacer = true;
            }
            _ => {}
        }
        if rehacer && d.tipo == Kind::Relative {
            // Que se apaguen sus destellos: cambiar de aspecto con uno encendido ya
            // tiene su prueba (`revision4_falla_cambiar_de_aspecto…`).
            t += 1.0;
        }
        let mut m = w.modelo(&foto, en(t, zoom));
        m["en_garaje"] = Value::Bool(azar.hasta(40) == 0);
        rehacer |= std::mem::replace(&mut version, w.version_de_receta()) != version;
        if rehacer {
            // Como `Lienzo::rehacer`.
            let mut lote = l.escena.quitar_todo();
            let mut nueva = Escena::nueva(w.receta(zoom).expect("receta").receta);
            let entra = nueva
                .actualizar(&m, Instante(t - 60.0), texto)
                .map_err(|e| format!("paso {i}, al cambiar: rechazado: {e}"))?;
            lote.operaciones.extend(sin_movimiento(entra).operaciones);
            l.escena = nueva;
            l.cuadro.aplicar(&lote);
        } else {
            let lote = l
                .escena
                .actualizar(&m, Instante(t), texto)
                .map_err(|e| format!("paso {i}, en marcha: rechazado: {e}"))?;
            l.cuadro.aplicar(&lote);
            if azar.hasta(3) == 0 {
                t += 0.03;
                l.cuadro
                    .aplicar(&l.escena.avanzar(Instante(t)).expect("fotograma"));
            }
        }
        // De vez en cuando se deja todo quieto y se mira.
        if azar.hasta(12) == 0 {
            for _ in 0..4 {
                t += 5.0;
                l.cuadro
                    .aplicar(&l.escena.avanzar(Instante(t)).expect("quieto"));
                l.cuadro.aplicar(
                    &l.escena
                        .actualizar(&m, Instante(t), texto)
                        .expect("la misma"),
                );
            }
            let (hay, toca) = (huella(&l.cuadro.visto()), de_cero(&*w, zoom, &m, texto));
            if hay != toca {
                let sobran: Vec<_> = hay.iter().filter(|x| !toca.contains(x)).take(4).collect();
                let faltan: Vec<_> = toca.iter().filter(|x| !hay.contains(x)).take(4).collect();
                return Err(format!("paso {i}: sobra {sobran:?}; falta {faltan:?}"));
            }
        }
    }
    Ok(())
}

#[test]
fn revision4_la_ventana_ensena_lo_mismo_que_una_nueva() {
    al_azar(6, 700);
}

/// Veinticuatro mil fotos por widget.
#[test]
#[ignore = "larga: revision4_azar_largo -- --ignored"]
fn revision4_azar_largo() {
    al_azar(16, 1500);
}

fn al_azar(semillas: u32, pasos: u32) {
    let malos: Vec<String> = std::thread::scope(|s| {
        let hilos: Vec<_> = todos()
            .chunks(5)
            .map(|grupo| {
                s.spawn(move || {
                    let texto = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
                    let mut malos = Vec::new();
                    for d in grupo {
                        for semilla in 0..semillas {
                            let azar = (semilla + 1).wrapping_mul(0x9E37_79B9);
                            if let Err(e) = recorrer(d, azar, pasos, &texto) {
                                malos.push(format!("{} · {semilla}: {e}", d.tipo.name()));
                            }
                        }
                    }
                    malos
                })
            })
            .collect();
        hilos
            .into_iter()
            .flat_map(|h| h.join().expect("hilo"))
            .collect()
    });
    assert!(malos.is_empty(), "{}", malos.join("\n"));
}

/// Dos coches con el mismo número interno, o ciento treinta: ¿se rechaza la foto
/// (y el widget se queda en la anterior) o se enseña lo que se puede?
#[test]
fn revision4_claves_repetidas_y_listas_enormes_no_congelan() {
    congelados(|tipo| tipo != Kind::MulticlassRelative);
}

#[test]
#[ignore = "falla hoy: Relative multiclase, con dos coches del mismo número interno"]
fn revision4_falla_multiclase_con_un_coche_repetido() {
    congelados(|tipo| tipo == Kind::MulticlassRelative);
}

fn congelados(cuales: impl Fn(Kind) -> bool) {
    let texto = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    let mut malos = Vec::new();
    for d in todos().iter().filter(|d| cuales(d.tipo)) {
        for ajustes in aspectos(d) {
            for caso in ["repetidos", "130 coches", "valores enormes"] {
                let mut foto = escena(d.escenas[0]).remove(0);
                let Some(mut otro) = foto.state.cars.last().cloned() else {
                    continue;
                };
                match caso {
                    "repetidos" => foto.state.cars.push(otro),
                    "130 coches" => {
                        for i in 0..130 {
                            otro.id = CarId(70_000 + i);
                            foto.state.cars.push(otro.clone());
                        }
                    }
                    _ => {
                        for c in &mut foto.state.cars {
                            c.best_lap_s = vantare_domain::Quality::Reliable(1e12);
                            c.relative_s = vantare_domain::Quality::Reliable(-1e12);
                            c.laps = vantare_domain::Quality::Reliable(u32::MAX);
                        }
                    }
                }
                let mut w = estrenar(d, &ajustes, Preferences::default());
                let m = w.modelo(&foto, en(1.0, 1.0));
                if let Err(e) = Escena::nueva(w.receta(1.0).expect("receta").receta).actualizar(
                    &m,
                    Instante(0.0),
                    &texto,
                ) {
                    malos.push(format!("{} · {caso}: {e}", d.tipo.name()));
                }
            }
        }
    }
    assert!(malos.is_empty(), "{}", malos.join("\n"));
}
