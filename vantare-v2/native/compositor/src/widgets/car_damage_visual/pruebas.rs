//! Una prueba por regla: lo que se enseña, cuándo se abre el desplegable, los
//! huecos, la foto del coche, hacia dónde se abre y lo que cuesta. Lo que se
//! exige a todos los widgets está en `widgets/pruebas`.
use std::collections::{HashMap, HashSet};
use std::io::Write;
use std::path::PathBuf;

use serde_json::json;
use vantare_domain::Quality::{Reliable, Unavailable};
use vantare_domain::format::Language;
use vantare_domain::widget_settings::car_damage_visual;
use vantare_domain::{Capability, CarId, Player, Snapshot, SourceState, VehicleFile};
use vantare_ipc::layout::Instance;

use super::foto::{self, Foto};
use super::*;
use crate::datos::disposicion::{Monitor, sitio_colgante};
use crate::datos::fuente::fotos_de_escena;
use crate::escena::capas::{Dibujo, Instante, Lote, Operacion, Propiedad};
use crate::escena::{Escena, Medidor};
use crate::plataforma::{CapturaSoftware, Fuentes, Texto};

const ESCENA: &str = include_str!("../../../../ui/fixtures/car-damage-visual-default.scene.json");

fn texto() -> Texto {
    Texto::nuevo(Fuentes::Paquete).expect("DirectWrite")
}

fn en(ahora: f64) -> Momento {
    Momento {
        ahora,
        zoom: 1.0,
        reducido: false,
    }
}

fn idioma(language: Language) -> Preferences {
    Preferences {
        language,
        ..Preferences::default()
    }
}

fn fabrica() -> Opciones {
    Opciones::default()
}

fn widget_en(ajustes: &Opciones, language: Language) -> Danos {
    let mut w = Danos::nuevo(lector());
    w.ajustar(
        &Settings::CarDamageVisual(ajustes.clone()),
        idioma(language),
    );
    w
}

fn widget() -> Danos {
    widget_en(&fabrica(), Language::Es)
}

/// Un coche intacto, con todos sus datos.
fn intacta() -> Snapshot {
    let mut foto = fotos_de_escena(ESCENA).expect("escena").remove(0);
    foto.state.source_state = SourceState::Live;
    foto.state.capabilities.damage = Capability::Fresh;
    let mut jugador = Player {
        car: CarId(1),
        ..Player::default()
    };
    let d = &mut jugador.damage;
    d.aero = Reliable(1.0);
    d.body = Reliable(1.0);
    d.suspension = Reliable(1.0);
    d.suspension_wheels = Reliable([1.0; 4]);
    d.zones = Reliable([0; 8]);
    d.part_detached = Reliable(false);
    d.wheels_detached = Reliable([false; 4]);
    d.repair_s = Reliable(0.0);
    d.vehicle_file = VehicleFile::new("99_99_PRUEBA").map_or(Unavailable, Reliable);
    foto.state.player = Some(jugador);
    foto
}

/// La foto con los daños cambiados.
fn con(cambio: impl FnOnce(&mut vantare_domain::Damage)) -> Snapshot {
    let mut foto = intacta();
    if let Some(j) = &mut foto.state.player {
        cambio(&mut j.damage);
    }
    foto
}

/// El de la maqueta: golpe fuerte.
fn golpe() -> Snapshot {
    con(|d| {
        d.aero = Reliable(0.54);
        d.body = Reliable(0.69);
        d.suspension_wheels = Reliable([0.36, 0.92, 0.69, 1.0]);
        d.zones = Reliable([0, 2, 1, 2, 0, 0, 0, 0]);
        d.repair_s = Reliable(47.2);
    })
}

fn toque() -> Snapshot {
    con(|d| {
        d.zones = Reliable([0, 0, 0, 0, 0, 0, 0, 1]);
        d.repair_s = Reliable(12.0);
    })
}

fn pintar(w: &Danos, m: &Value, medidor: &Texto) -> Lote {
    Escena::nueva(w.receta(1.0).expect("receta").receta)
        .actualizar(m, Instante(0.0), medidor)
        .expect("escena")
}

/// Lo que se ve: lo oculto también se pinta, pero en una capa sin opacidad.
fn a_la_vista(lote: &Lote) -> Vec<&Dibujo> {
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

/// Los textos que se ven, sin los vacíos, con lo que miden y su caja.
fn textos(lote: &Lote) -> Vec<(String, f32, f32)> {
    let medidor = texto();
    a_la_vista(lote)
        .into_iter()
        .filter_map(|d| match d {
            Dibujo::Texto {
                caja,
                texto,
                fuente,
                ..
            } if !texto.is_empty() => {
                Some((texto.clone(), medidor.medir(texto, fuente).0, caja.ancho))
            }
            _ => None,
        })
        .collect()
}

fn dichos(w: &Danos, m: &Value) -> Vec<String> {
    textos(&pintar(w, m, &texto()))
        .into_iter()
        .map(|t| t.0)
        .collect()
}

// ------------------------------------------------------------------- ajustes

/// Lo guardado con las vistas de antes se lee y se ve como lo de fábrica, con el
/// desplegable puesto.
#[test]
fn los_ajustes_guardados_se_leen() {
    for guardado in [
        json!({}),
        json!({"view":"numbers","showAero":false,"showPercent":false,"toggleKey":"F7"}),
        json!({"view":"car"}),
        json!({"view":"no-existe"}),
    ] {
        let s: car_damage_visual::Settings =
            serde_json::from_value(guardado.clone()).expect("ajustes antiguos");
        assert!(s.popup_on_hit, "{guardado}");
        let mut w = widget_en(&s, Language::Es);
        let m = w.modelo(&golpe(), en(0.0));
        assert_eq!(m, widget().modelo(&golpe(), en(0.0)), "{guardado}");
    }
}

/// «Desplegable al recibir un golpe» apagado: el golpe no lo abre, la tecla sí.
#[test]
fn ajuste_desplegable() {
    let mut w = widget_en(
        &Opciones {
            popup_on_hit: false,
            toggle_key: "f7".into(),
            ..fabrica()
        },
        Language::Es,
    );
    w.modelo(&intacta(), en(0.0));
    assert_eq!(w.modelo(&golpe(), en(0.5))["abierto"], false);
    assert_eq!(w.tecla(&|t| t == "f7"), Some(true));
    assert_eq!(w.modelo(&golpe(), en(1.0))["abierto"], true);
}

// --------------------------------------------------------------------- cerrado

#[test]
fn sin_danos_no_se_escribe_nada() {
    let mut w = widget();
    // Con segundos de menú y el coche entero, tampoco.
    let m = w.modelo(&con(|d| d.repair_s = Reliable(30.0)), en(0.0));
    assert_eq!((&m["abajo"], &m["con_abajo"]), (&json!(""), &json!(false)));
    for i in 0..8 {
        assert_eq!(m[format!("z{i}")], "nada");
    }
    for i in 0..4 {
        assert_eq!(m[format!("b{i}")], false);
    }
    assert_eq!(dichos(&w, &m), Vec::<String>::new());
}

#[test]
fn cada_zona_pinta_su_tramo() {
    let mut w = widget();
    let m = w.modelo(
        &con(|d| d.zones = Reliable([0, 1, 2, 0, 1, 2, 9, 0])),
        en(0.0),
    );
    for (i, nivel) in [
        "nada", "toque", "fuerte", "nada", "toque", "fuerte", "fuerte", "nada",
    ]
    .into_iter()
    .enumerate()
    {
        assert_eq!(m[format!("z{i}")], nivel, "zona {i}");
    }
}

/// Barra solo con la suspensión dañada: ámbar desde el 10 % perdido, rojo desde
/// el 40 %; rueda suelta, rojo.
#[test]
fn barras_de_suspension() {
    let mut w = widget();
    let m = w.modelo(
        &con(|d| d.suspension_wheels = Reliable([0.91, 0.90, 0.61, 0.60])),
        en(0.0),
    );
    let barras: Vec<_> = (0..4)
        .map(|i| (m[format!("b{i}")].clone(), m[format!("s{i}")].clone()))
        .collect();
    assert_eq!(
        barras,
        [
            (json!(false), json!("bien")),
            (json!(true), json!("tocado")),
            (json!(true), json!("tocado")),
            (json!(true), json!("grave")),
        ]
    );
    let m = w.modelo(
        &con(|d| d.wheels_detached = Reliable([false, false, true, false])),
        en(1.0),
    );
    assert_eq!((&m["b2"], &m["s2"]), (&json!(true), &json!("grave")));
}

#[test]
fn debajo_del_coche() {
    let dice =
        |f: &Snapshot, lengua| widget_en(&fabrica(), lengua).modelo(f, en(0.0))["abajo"].clone();
    assert_eq!(dice(&golpe(), Language::Es), "48 s");
    assert_eq!(dice(&toque(), Language::Es), "12 s");
    // 0 segundos o sin ellos, con daños: la gravedad, nunca «0 s».
    for sin in [Reliable(0.0), Unavailable] {
        let leve = con(|d| {
            d.zones = Reliable([1, 0, 0, 0, 0, 0, 0, 0]);
            d.repair_s = sin;
        });
        assert_eq!(dice(&leve, Language::Es), "Tocado");
        assert_eq!(dice(&leve, Language::En), "Damaged");
        for grave in [
            con(|d| {
                d.zones = Reliable([2, 0, 0, 0, 0, 0, 0, 0]);
                d.repair_s = sin;
            }),
            con(|d| {
                d.part_detached = Reliable(true);
                d.repair_s = sin;
            }),
            con(|d| {
                d.aero = Reliable(0.5);
                d.repair_s = sin;
            }),
        ] {
            assert_eq!(dice(&grave, Language::Es), "Grave");
            assert_eq!(dice(&grave, Language::En), "Severe");
        }
    }
}

// ----------------------------------------------------------------- desplegable

/// Lo que dice `abierto` al pasar de una foto a otra medio segundo después.
fn abre(antes: &Snapshot, despues: &Snapshot) -> bool {
    let mut w = widget();
    w.modelo(antes, en(0.0));
    w.modelo(despues, en(0.5))["abierto"] == true
}

#[test]
fn se_abre_solo_al_empeorar_un_dano() {
    let base = intacta();
    for (que, peor) in [
        ("aero", con(|d| d.aero = Reliable(0.9))),
        ("carrocería", con(|d| d.body = Reliable(0.9))),
        (
            "suspensión",
            con(|d| d.suspension_wheels = Reliable([1.0, 1.0, 0.8, 1.0])),
        ),
        ("zona", toque()),
        ("pieza", con(|d| d.part_detached = Reliable(true))),
        (
            "rueda",
            con(|d| d.wheels_detached = Reliable([true, false, false, false])),
        ),
    ] {
        assert!(abre(&base, &peor), "{que}");
        assert!(!abre(&peor, &peor), "{que} sin cambios");
        assert!(!abre(&peor, &base), "{que} reparado");
    }
    assert!(
        !abre(&base, &con(|d| d.tyre_wear = [Reliable(0.1); 4])),
        "gomas"
    );
    assert!(
        !abre(&base, &con(|d| d.repair_s = Reliable(20.0))),
        "segundos"
    );
    // Al entrar, el coche puede venir ya dañado.
    assert_eq!(
        widget().modelo(&golpe(), en(0.0))["abierto"],
        false,
        "al entrar"
    );
    let mut nueva_sesion = golpe();
    nueva_sesion.state.session.id.0 += 1;
    assert!(!abre(&base, &nueva_sesion), "otra sesión");
    let mut nuevo_coche = golpe();
    if let Some(j) = &mut nuevo_coche.state.player {
        j.car = CarId(7);
    }
    assert!(!abre(&base, &nuevo_coche), "otro coche");
}

#[test]
fn se_cierra_a_los_seis_segundos_y_otro_golpe_reinicia_la_cuenta() {
    let mut w = widget();
    w.modelo(&intacta(), en(0.0));
    assert!(!w.activo());
    let abierto = |w: &mut Danos, f: &Snapshot, t: f64| w.modelo(f, en(t))["abierto"] == true;
    assert!(abierto(&mut w, &toque(), 1.0));
    assert!(w.activo(), "para cerrarse sin fotos nuevas");
    for t in [3.0, 4.5] {
        assert!(abierto(&mut w, &toque(), t));
    }
    // Golpe nuevo a los 4 s de abrirse: otros 6.
    assert!(abierto(&mut w, &golpe(), 5.0));
    for t in [7.0, 9.0, 10.9] {
        assert!(abierto(&mut w, &golpe(), t), "{t}");
    }
    assert!(!abierto(&mut w, &golpe(), 11.0));
    assert!(!w.activo());
}

#[test]
fn la_tecla_abre_y_cierra() {
    let mut w = widget_en(
        &Opciones {
            toggle_key: "F7".into(),
            ..fabrica()
        },
        Language::Es,
    );
    assert_eq!(widget().tecla(&|_| panic!("sin tecla")), None);
    w.modelo(&intacta(), en(0.0));
    for (abajo, cambia) in [(false, false), (true, true), (true, false), (false, false)] {
        assert_eq!(w.tecla(&|t| t == "f7" && abajo), Some(cambia));
    }
    // A mano no se cierra solo, ni con un golpe entre medias.
    assert_eq!(w.modelo(&golpe(), en(1.0))["abierto"], true);
    for t in [4.0, 7.0, 10.0] {
        assert_eq!(w.modelo(&golpe(), en(t))["abierto"], true, "{t}");
    }
    w.tecla(&|_| true);
    assert_eq!(w.modelo(&golpe(), en(10.5))["abierto"], false);
    // Y cierra el que se abrió solo.
    w.tecla(&|_| false);
    let ruedas = con(|d| d.wheels_detached = Reliable([true; 4]));
    assert_eq!(w.modelo(&ruedas, en(11.0))["abierto"], true);
    w.tecla(&|_| true);
    assert_eq!(w.modelo(&ruedas, en(11.5))["abierto"], false);
}

// ---------------------------------------------------------------------- huecos

fn sin_servicio() -> Snapshot {
    con(|d| {
        *d = vantare_domain::Damage {
            tyre_wear: d.tyre_wear,
            ..Default::default()
        };
    })
}

#[test]
fn un_hueco_corto_no_parpadea_ni_abre() {
    let mut w = widget();
    w.modelo(&intacta(), en(0.0));
    let antes = w.modelo(&golpe(), en(1.0));
    let mut t = 1.0;
    while t < 9.0 {
        t += 0.5;
        w.modelo(&golpe(), en(t));
    }
    let cerrado = w.modelo(&golpe(), en(t + 0.5));
    assert_eq!(cerrado["abierto"], false);
    for hueco in [t + 1.0, t + 2.0, t + 3.4] {
        assert_eq!(w.modelo(&sin_servicio(), en(hueco)), cerrado, "{hueco}");
    }
    assert!(w.activo());
    assert_eq!(w.modelo(&golpe(), en(t + 3.8)), cerrado);
    assert_eq!(antes["abajo"], cerrado["abajo"]);
}

#[test]
fn un_hueco_largo_borra_y_al_volver_no_abre() {
    let mut w = widget();
    w.modelo(&intacta(), en(0.0));
    let mut t = 0.0;
    let mut m = json!(null);
    while t < 5.0 {
        t += 0.5;
        m = w.modelo(&sin_servicio(), en(t));
    }
    assert_eq!(
        (&m["di"], &m["aero"], &m["abajo"]),
        (&json!("—"), &json!("—"), &json!(""))
    );
    assert_eq!(m["con_foto"], true, "el coche sigue siendo el mismo");
    assert_eq!(
        w.modelo(&golpe(), en(t + 0.5))["abierto"],
        false,
        "datos viejos"
    );
    // También si nadie ha mirado en un rato.
    let mut w = widget();
    w.modelo(&intacta(), en(0.0));
    assert_eq!(w.modelo(&golpe(), en(40.0))["abierto"], false);
}

/// Sin fuente no se retiene nada a la vista.
#[test]
fn sin_fuente_se_borra_en_el_acto() {
    let mut w = widget();
    w.modelo(&golpe(), en(0.0));
    let mut perdida = golpe();
    perdida.state.source_state = SourceState::Stale;
    let m = w.modelo(&perdida, en(0.5));
    assert_eq!(
        (&m["di"], &m["abajo"], &m["z1"]),
        (&json!("—"), &json!(""), &json!("nada"))
    );
    assert_eq!(w.modelo(&golpe(), en(1.0))["abierto"], false);
}

/// Un golpe durante un hueco corto sí se ve al volver.
#[test]
fn el_golpe_de_un_hueco_corto_si_abre() {
    let mut w = widget();
    w.modelo(&intacta(), en(0.0));
    w.modelo(&sin_servicio(), en(1.0));
    assert_eq!(w.modelo(&golpe(), en(2.0))["abierto"], true);
}

#[test]
fn datos_que_no_valen_no_son_un_cero() {
    for malo in [
        con(|d| d.aero = Reliable(f64::NAN)),
        con(|d| d.aero = Reliable(7.0)),
        con(|d| d.aero = vantare_domain::Quality::Stale(0.5)),
        con(|d| d.aero = Unavailable),
    ] {
        let m = widget().modelo(&malo, en(0.0));
        assert_eq!((&m["aero"], &m["aero_tono"]), (&json!("—"), &json!("sin")));
        assert_eq!(m["carroceria"], "0%", "lo demás sigue");
    }
    let mut viejo = golpe();
    viejo.state.capabilities.damage = Capability::WithData;
    let mut nadie = golpe();
    nadie.state.player = None;
    let mut perdida = golpe();
    perdida.state.source_state = SourceState::Lost;
    for f in [viejo, nadie, perdida, Snapshot::default()] {
        let m = widget().modelo(&f, en(0.0));
        for campo in modelo::CELDAS {
            assert_eq!(m[campo], "—");
        }
        assert_eq!(m["abajo"], "");
    }
}

// ----------------------------------------------------------------------- tabla

#[test]
fn la_tabla_dice_cada_dato_una_vez_y_entero() {
    for lengua in [Language::Es, Language::En] {
        let mut w = widget_en(&fabrica(), lengua);
        w.modelo(&intacta(), en(0.0));
        let m = w.modelo(&golpe(), en(0.5));
        assert_eq!(
            modelo::CELDAS.map(|c| m[c].as_str().unwrap_or("").to_owned()),
            ["64%", "8%", "31%", "0%", "46%", "31%"]
        );
        assert_eq!(
            modelo::CELDAS.map(|c| m[format!("{c}_tono")].as_str().unwrap_or("").to_owned()),
            ["grave", "bien", "tocado", "bien", "grave", "tocado"]
        );
        let visto = textos(&pintar(&w, &m, &texto()));
        for (t, mide, caben) in &visto {
            assert!(*mide <= caben + 0.01, "«{t}» mide {mide} en {caben}");
        }
        // Cabecera, cuatro nombres, seis cifras y los segundos.
        assert_eq!(visto.len(), 13, "{visto:?}");
        assert_eq!(visto.iter().filter(|t| t.0.ends_with(" s")).count(), 1);
    }
}

#[test]
fn los_avisos_sin_datos_se_leen_enteros() {
    let w = widget();
    for aviso in [
        "Esperando al simulador",
        "Waiting for the simulator",
        "Inicia sesión en Vantare para ver tus overlays",
        "Sign in to Vantare to see your overlays",
    ] {
        let visto = textos(&pintar(&w, &w.sin_datos(aviso), &texto()));
        for (t, mide, caben) in &visto {
            assert!(*mide <= caben + 0.01, "«{t}» mide {mide} en {caben}");
        }
        let todo: Vec<_> = visto.into_iter().map(|t| t.0).collect();
        assert_eq!(todo.join(" "), aviso);
    }
}

// ----------------------------------------------------------------------- pausa

#[test]
fn la_pausa_congela_y_no_abre() {
    let mut w = widget();
    w.modelo(&intacta(), en(0.0));
    let mut pausa = golpe();
    pausa.state.source_state = SourceState::Paused;
    let m = w.modelo(&pausa, en(0.5));
    assert_eq!(
        (&m["pausa_texto"], &m["abierto"], &m["abajo"]),
        (&json!("EN PAUSA"), &json!(false), &json!(""))
    );
}

// ------------------------------------------------------------------- la foto

#[test]
fn con_foto_sin_foto_y_con_otro_coche() {
    let mut w = widget();
    let sin_fichero = con(|d| d.vehicle_file = Unavailable);
    let m = w.modelo(&sin_fichero, en(0.0));
    assert_eq!(
        (&m["con_foto"], &m["sin_foto"]),
        (&json!(false), &json!(true))
    );
    let antes = w.version_de_receta();
    let m = w.modelo(&intacta(), en(0.5));
    assert_eq!(m["con_foto"], true);
    assert_ne!(w.version_de_receta(), antes, "hay que rehacer la receta");
    let dibuja_foto = |w: &Danos, m: &Value| {
        let lote = pintar(w, m, &texto());
        a_la_vista(&lote)
            .iter()
            .any(|d| matches!(d, Dibujo::Imagen { .. }))
    };
    assert!(dibuja_foto(&w, &m));
    // Sin dato un momento, sigue la que había.
    assert_eq!(w.modelo(&sin_fichero, en(1.0))["con_foto"], true);
    // Otro coche del que no se sabe el fichero: la de antes no es suya.
    let mut otro = sin_fichero;
    if let Some(j) = &mut otro.state.player {
        j.car = CarId(9);
    }
    assert_eq!(w.modelo(&otro, en(1.5))["con_foto"], false);
    // Un lector que no la consigue: la silueta.
    let mut w = Danos::nuevo(|_| None);
    let m = w.modelo(&intacta(), en(0.0));
    assert_eq!(m["sin_foto"], true);
    assert!(!dibuja_foto(&w, &m));
}

#[test]
fn el_png_de_la_foto_vale_a_cualquier_tamano() {
    let coche = inventada();
    for zoom in [0.3, 1.0, 1.5, 4.0, 20.0] {
        let png = foto::png(&coche, (56.0, 134.0), zoom);
        assert!(png.len() < 1024 * 1024, "{zoom}: {}", png.len());
        crate::receta::leer_imagen(&png).unwrap_or_else(|e| panic!("{zoom}: {e}"));
    }
}

#[test]
fn se_recorta_a_lo_que_se_ve() {
    let mut bgra = vec![0; 5 * 4 * 4];
    bgra[(5 + 2) * 4..(5 + 4) * 4].fill(255);
    let entera = Foto {
        ancho: 5,
        alto: 4,
        bgra,
    };
    assert_eq!(
        foto::recortar(&entera),
        Some(Foto {
            ancho: 2,
            alto: 1,
            bgra: vec![255; 8]
        })
    );
    let nada = Foto {
        ancho: 2,
        alto: 2,
        bgra: vec![0; 16],
    };
    assert_eq!(foto::recortar(&nada), None);
}

/// 6 × 8 transparente con un rectángulo de 4 × 5: un webp inventado.
const WEBP: [u8; 40] = [
    82, 73, 70, 70, 32, 0, 0, 0, 87, 69, 66, 80, 86, 80, 56, 76, 20, 0, 0, 0, 47, 5, 192, 1, 16,
    15, 48, 30, 131, 60, 40, 243, 31, 240, 24, 143, 136, 254, 7, 31,
];

#[test]
fn windows_abre_el_webp() {
    let coche = foto::decodificar(&WEBP).expect("códec de webp de Windows");
    assert_eq!((coche.ancho, coche.alto), (4, 5));
    assert_eq!(coche.bgra[..4], [40, 30, 200, 255]);
    assert_eq!(foto::decodificar(b"no es un webp"), None);
}

/// Un zip de una entrada escrito a mano.
fn zip(nombre: &str, datos: &[u8], metodo: u16) -> Vec<u8> {
    let guardado = if metodo == 8 {
        let mut z = flate2::write::DeflateEncoder::new(Vec::new(), flate2::Compression::default());
        z.write_all(datos).expect("deflate");
        z.finish().expect("deflate")
    } else {
        datos.to_vec()
    };
    let mut crc = flate2::Crc::new();
    crc.update(datos);
    let n = u16::try_from(nombre.len()).expect("corto");
    let comun = |z: &mut Vec<u8>| {
        z.extend([20, 0, 0, 0]);
        z.extend(metodo.to_le_bytes());
        z.extend([0; 4]);
        z.extend(crc.sum().to_le_bytes());
        z.extend(u32::try_from(guardado.len()).expect("corto").to_le_bytes());
        z.extend(u32::try_from(datos.len()).expect("corto").to_le_bytes());
        z.extend(n.to_le_bytes());
        z.extend([0; 2]);
    };
    let mut z = 0x0403_4b50_u32.to_le_bytes().to_vec();
    comun(&mut z);
    z.extend(nombre.as_bytes());
    z.extend(&guardado);
    let indice = u32::try_from(z.len()).expect("corto");
    z.extend(0x0201_4b50_u32.to_le_bytes());
    z.extend([20, 0]);
    comun(&mut z);
    z.extend([0; 14]); // comentario, disco, atributos y sitio de la cabecera
    z.extend(nombre.as_bytes());
    let largo = u32::try_from(z.len()).expect("corto") - indice;
    z.extend(0x0605_4b50_u32.to_le_bytes());
    z.extend([0; 4]);
    z.extend([1, 0, 1, 0]);
    z.extend(largo.to_le_bytes());
    z.extend(indice.to_le_bytes());
    z.extend([0; 2]);
    z
}

fn fichero(nombre: &str, bytes: &[u8]) -> PathBuf {
    let ruta = std::env::temp_dir().join(format!("vantare-{}-{nombre}", std::process::id()));
    std::fs::write(&ruta, bytes).expect("temporal");
    ruta
}

#[test]
fn del_zip_solo_su_entrada_y_uno_roto_no_es_un_error() {
    let pedido = foto::nombre_en_el_zip(VehicleFile::new("99_PRUEBA").expect("nombre"));
    assert_eq!(
        pedido,
        "start/images/cars/topDownRotated/99_PRUEBA_topDown.webp"
    );
    let en_el_zip = pedido.replace('/', "\\");
    let datos: Vec<u8> = (0..3000_u32).flat_map(u32::to_le_bytes).collect();
    for metodo in [0, 8] {
        let bueno = zip(&en_el_zip, &datos, metodo);
        let ruta = fichero("bueno.zip", &bueno);
        assert_eq!(
            foto::entrada(&ruta, &pedido),
            Some(datos.clone()),
            "{metodo}"
        );
        assert_eq!(foto::entrada(&ruta, "start/otra.webp"), None);
        for n in [0, 10, bueno.len() / 2, bueno.len() - 1] {
            let ruta = fichero("cortado.zip", &bueno[..n]);
            assert_eq!(foto::entrada(&ruta, &pedido), None, "cortado en {n}");
        }
        // Un byte cambiado en cualquier sitio: nunca otra cosa que lo suyo.
        for i in (0..bueno.len()).step_by(7) {
            let mut malo = bueno.clone();
            malo[i] ^= 0x55;
            let leido = foto::entrada(&fichero("malo.zip", &malo), &pedido);
            assert!(leido.is_none_or(|l| l == datos), "byte {i}");
        }
        std::fs::remove_file(ruta).expect("borrar");
    }
    let enorme = zip(&en_el_zip, &vec![0; 5 * 1024 * 1024], 8);
    assert_eq!(
        foto::entrada(&fichero("enorme.zip", &enorme), &pedido),
        None
    );
    assert_eq!(
        foto::entrada(&PathBuf::from("no-existe.zip"), &pedido),
        None
    );
    for nombre in ["bueno", "cortado", "malo", "enorme"] {
        let ruta =
            std::env::temp_dir().join(format!("vantare-{}-{nombre}.zip", std::process::id()));
        let _ = std::fs::remove_file(ruta);
    }
}

#[test]
fn las_bibliotecas_de_steam() {
    let vdf = "\"libraryfolders\"\n{\n\t\"0\"\n\t{\n\t\t\"path\"\t\t\"C:\\\\Steam\"\n\t\t\"label\"\t\t\"\"\n\t}\n\t\"1\"\n\t{\n\t\t\"path\"\t\t\"D:\\\\Juegos\"\n\t}\n}\n";
    assert_eq!(
        foto::rutas_del_vdf(vdf),
        [PathBuf::from(r"C:\Steam"), PathBuf::from(r"D:\Juegos")]
    );
}

// ------------------------------------------------------------- hacia dónde

const PANTALLA: Monitor = Monitor {
    x: 0,
    y: 0,
    ancho: 1920,
    alto: 1080,
    escala: 1.0,
};

fn instancia(x: f32, medidas: Option<(f32, f32)>) -> Instance {
    let mut i = json!({
        "id": "danos", "x": x, "y": 100.0,
        "settings": { "kind": "car-damage-visual" },
    });
    if let Some((width, height)) = medidas {
        i["geometry"] = json!({ "size": { "width": width, "height": height } });
    }
    serde_json::from_value(i).expect("instancia")
}

#[test]
fn se_abre_al_lado_que_cabe_sin_mover_el_coche() {
    let w = widget();
    let sitio = |x, medidas| {
        sitio_colgante(
            &instancia(x, medidas),
            w.tamano(),
            w.colgante(),
            w.caja_del_hub(),
            &[PANTALLA],
        )
        .expect("dentro")
    };
    let (s, izquierda) = sitio(100.0, None);
    assert_eq!((s.x, s.ancho, s.alto, izquierda), (100, 324, 208, false));
    let (s, izquierda) = sitio(1800.0, None);
    assert_eq!((s.x, s.ancho, izquierda), (1580, 324, true));
    // El coche, a 220 de la ventana, queda donde estaba: 1580 + 220.
    // La caja del Hub es el 100 %; el doble de caja, el doble, sin cortar nada.
    for (caja, zoom, alto) in [((200.0, 272.0), 1.0, 208), ((400.0, 544.0), 2.0, 416)] {
        let (s, _) = sitio(100.0, Some(caja));
        assert!((s.zoom - zoom).abs() < 1e-4, "{}", s.zoom);
        assert_eq!(s.alto, alto);
    }
}

#[test]
fn a_la_izquierda_el_coche_va_a_la_derecha_de_la_ventana() {
    let panel_x = |izquierda| {
        let mut w = widget();
        w.lado(izquierda);
        let m = w.modelo(&golpe(), en(0.0));
        let lote = pintar(&w, &m, &texto());
        a_la_vista(&lote)
            .iter()
            .find_map(|d| match d {
                Dibujo::Imagen { rect, .. } => Some(rect.x),
                _ => None,
            })
            .expect("foto")
    };
    assert_ne!(widget().version_de_receta(), {
        let mut w = widget();
        w.lado(true);
        w.version_de_receta()
    });
    let diferencia = panel_x(true) - panel_x(false);
    assert!(
        diferencia.abs() < 1.0 || (diferencia - 220.0).abs() < 1.0,
        "{diferencia}"
    );
}

// --------------------------------------------------------------- lo que cuesta

#[test]
fn coste_por_foto() {
    let medidor = texto();
    let mut w = widget();
    w.modelo(&intacta(), en(0.0));
    let mut escena = Escena::nueva(w.receta(1.0).expect("receta").receta);
    let mut base = golpe();
    let coche = base.state.cars[0].clone();
    for i in base.state.cars.len()..100 {
        let mut c = coche.clone();
        c.id = CarId(1000 + u32::try_from(i).expect("pocos"));
        base.state.cars.push(c);
    }
    let mut t = 0.0;
    let empieza = std::time::Instant::now();
    loop {
        let mut ms = Vec::new();
        for i in 0..900_u32 {
            if let Some(j) = &mut base.state.player {
                j.damage.aero = Reliable(1.0 - f64::from(i % 100) / 100.0);
            }
            t += 0.5;
            let reloj = std::time::Instant::now();
            let m = w.modelo(&base, en(t));
            escena
                .actualizar(&m, Instante(t), &medidor)
                .expect("escena");
            ms.push(reloj.elapsed().as_secs_f64() * 1000.0);
        }
        let mut ms = ms.split_off(30);
        ms.sort_by(f64::total_cmp);
        let (mediana, peor) = (ms[ms.len() / 2], ms[ms.len() - 1]);
        if cfg!(debug_assertions) || (mediana <= 0.5 && peor <= 2.0) {
            println!("mediana {mediana:.3} ms, peor {peor:.3} ms");
            return;
        }
        assert!(
            empieza.elapsed().as_secs() < 30,
            "mediana {mediana:.3} ms, peor {peor:.3} ms"
        );
    }
}

// ------------------------------------------------------------------- las fotos

fn capturar(w: &Danos, m: &Value, zoom: f32, ruta: &std::path::Path) {
    let lienzo = CapturaSoftware::nueva(Fuentes::Paquete).expect("WARP");
    let lote = Escena::nueva(w.receta(zoom).expect("receta").receta)
        .actualizar(m, Instante(0.0), &lienzo.texto)
        .expect("escena");
    let (ancho, alto) = w.tamano();
    #[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
    let px = |v: f32| (v * zoom).ceil() as u32;
    lienzo
        .capturar(&lote, Instante(30.0), (px(ancho), px(alto)), ruta)
        .expect("captura");
}

/// Con los coches del LMU instalado, para mirarlas junto a la maqueta. Solo a
/// mano (`--ignored`): necesita el juego. Deja los PNG en `%TEMP%/danos`.
#[test]
#[ignore = "necesita LMU instalado"]
fn fotos_con_coches_reales() {
    let carpeta = std::env::temp_dir().join("danos");
    std::fs::create_dir_all(&carpeta).expect("carpeta");
    for coche in [
        "5_24_PORSC801F785B",
        "60_25_IRON37F74D7D",
        "51_26_FERR16908376",
        "14_24_AO_L43BDE906",
    ] {
        for (que, mut f, lengua, izquierda) in [
            ("intacto", intacta(), Language::Es, false),
            ("toque", toque(), Language::Es, false),
            ("golpe", golpe(), Language::Es, false),
            ("golpe-izquierda-en", golpe(), Language::En, true),
        ] {
            if let Some(j) = &mut f.state.player {
                j.damage.vehicle_file = VehicleFile::new(coche).map_or(Unavailable, Reliable);
            }
            let mut w = Danos::nuevo(foto::del_juego);
            w.ajustar(&Settings::CarDamageVisual(fabrica()), idioma(lengua));
            w.lado(izquierda);
            let mut antes = intacta();
            if let Some(j) = &mut antes.state.player {
                j.damage.vehicle_file = VehicleFile::new(coche).map_or(Unavailable, Reliable);
            }
            w.modelo(&antes, en(0.0));
            let mut m = if que.starts_with("golpe") {
                w.modelo(&f, en(0.1))
            } else {
                // El toque se enseña como queda, ya cerrado.
                w.modelo(&f, en(0.1));
                let mut t = 0.1;
                while t < 8.0 {
                    t += 0.5;
                    w.modelo(&f, en(t));
                }
                w.modelo(&f, en(t + 0.1))
            };
            assert_eq!(m["con_foto"], true, "{coche}: no sale del UI.zip");
            m["en_garaje"] = json!(false);
            capturar(&w, &m, 2.0, &carpeta.join(format!("{coche}-{que}.png")));
        }
    }
    let mut sin = Danos::nuevo(|_| None);
    let m = sin.modelo(&golpe(), en(0.0));
    capturar(&sin, &m, 2.0, &carpeta.join("silueta.png"));
    let w = widget();
    let m = w.sin_datos("Inicia sesión en Vantare para ver tus overlays");
    capturar(&w, &m, 2.0, &carpeta.join("sin-acceso.png"));
}
