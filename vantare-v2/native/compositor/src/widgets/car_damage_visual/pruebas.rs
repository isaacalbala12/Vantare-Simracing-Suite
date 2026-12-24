//! Una prueba por ajuste, los datos raros, la pausa y lo que cuesta. Lo que se
//! exige a todos los widgets está en `widgets/pruebas`.
use std::collections::{HashMap, HashSet};

use serde_json::json;
use vantare_domain::Quality::Reliable;
use vantare_domain::format::Language;
use vantare_domain::widget_settings::car_damage_visual;
use vantare_domain::{Capability, CarId, Player, Quality, SourceState};

use vantare_domain::Snapshot;

use super::*;
use crate::datos::fuente::fotos_de_escena;
use crate::escena::capas::{Dibujo, Instante, Lote, Operacion, Propiedad};
use crate::escena::{Escena, Medidor};
use crate::plataforma::{CapturaSoftware, Fuentes, Texto};

const ESCENA: &str = include_str!("../../../../ui/fixtures/car-damage-visual-default.scene.json");

fn texto() -> Texto {
    Texto::nuevo(Fuentes::Paquete).expect("DirectWrite")
}

fn en(ahora: f64, zoom: f32) -> Momento {
    Momento {
        ahora,
        zoom,
        reducido: false,
    }
}

fn idioma(language: Language) -> Preferences {
    Preferences {
        language,
        ..Preferences::default()
    }
}

fn widget_en(ajustes: &car_damage_visual::Settings, language: Language) -> Box<dyn Widget> {
    let mut w = (DEFINICION.nuevo)();
    w.ajustar(
        &Settings::CarDamageVisual(ajustes.clone()),
        idioma(language),
    );
    w
}

fn widget(ajustes: &car_damage_visual::Settings) -> Box<dyn Widget> {
    widget_en(ajustes, Language::Es)
}

fn con_estado(mut foto: Snapshot, estado: SourceState) -> Snapshot {
    foto.state.source_state = estado;
    foto
}

fn pintar(w: &dyn Widget, m: &Value, medidor: &Texto) -> Lote {
    Escena::nueva(w.receta(1.0).expect("receta").receta)
        .actualizar(m, Instante(0.0), medidor)
        .expect("escena")
}

/// Lo que se ve: lo oculto también se pinta, pero en una capa sin opacidad.
fn dibujos(lote: &Lote) -> Vec<&Dibujo> {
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
fn textos(lote: &Lote) -> Vec<String> {
    dibujos(lote)
        .iter()
        .filter_map(|d| match d {
            Dibujo::Texto { texto, .. } if !texto.is_empty() => Some(texto.clone()),
            _ => None,
        })
        .collect()
}

/// Ningún texto acaba en «…».
fn sin_cortes(lote: &Lote, medidor: &Texto) {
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

/// Los avisos que de verdad manda el anfitrión, enteros.
#[test]
fn los_avisos_sin_datos_se_leen_enteros() {
    let medidor = texto();
    let w = widget(&car_damage_visual::Settings::default());
    for aviso in [
        "Esperando al simulador",
        "Waiting for the simulator",
        "Inicia sesión en Vantare para ver tus overlays",
        "Sign in to Vantare to see your overlays",
    ] {
        let lote = pintar(&*w, &w.sin_datos(aviso), &medidor);
        sin_cortes(&lote, &medidor);
        let todo = textos(&lote).join(" ");
        assert!(todo.contains(aviso), "{todo}");
    }
}

/// Mediana de 0,5 ms y peor de 2 ms, en la misma tanda. La batería entera compite
/// por la máquina: se repite hasta una tranquila; uno que de verdad tarde más no
/// la tiene nunca. Los límites, solo con `--release`.
fn exigir_coste(mut tanda: impl FnMut() -> Vec<f64>) {
    let empieza = std::time::Instant::now();
    loop {
        let mut ms = tanda();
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

/// Lo que no está en la referencia, para mirarlo: sale con las fotos de
/// `referencia_en_png` (`VANTARE_FOTOS_WIDGET=car-damage-visual=…`), en `otras`.
fn guardar_otras(fotos: &[(String, Box<dyn Widget>, Value, f32)]) {
    let Ok(pedido) = std::env::var("VANTARE_FOTOS_WIDGET") else {
        return;
    };
    let mut partes = pedido.splitn(3, '=');
    let (Some("car-damage-visual"), Some(_), Some(carpeta)) =
        (partes.next(), partes.next(), partes.next())
    else {
        return;
    };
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

/// Una foto en marcha con esta integridad y esta goma.
fn foto(partes: [Quality<f64>; 3], goma: [Quality<f64>; 4]) -> Snapshot {
    let mut foto = fotos_de_escena(ESCENA).expect("escena").remove(0);
    foto.state.source_state = SourceState::Live;
    foto.state.capabilities.damage = Capability::Fresh;
    let mut jugador = Player {
        car: CarId(1),
        ..Player::default()
    };
    [
        jugador.damage.aero,
        jugador.damage.body,
        jugador.damage.suspension,
    ] = partes;
    jugador.damage.tyre_wear = goma;
    foto.state.player = Some(jugador);
    foto
}

fn tocado() -> Snapshot {
    foto(
        [0.2, 0.7, 0.95].map(Reliable),
        [0.98, 0.8, 0.5, 0.91].map(Reliable),
    )
}

fn ver(s: &car_damage_visual::Settings, f: &Snapshot) -> Value {
    widget(s).modelo(f, en(0.0, 1.0))
}

fn fabrica() -> car_damage_visual::Settings {
    car_damage_visual::Settings::default()
}

fn cifras() -> car_damage_visual::Settings {
    car_damage_visual::Settings {
        view: "numbers".into(),
        ..fabrica()
    }
}

fn vistos(s: &car_damage_visual::Settings, f: &Snapshot) -> Vec<String> {
    textos(&pintar(&*widget(s), &ver(s, f), &texto()))
}

/// Cuántos caminos se dibujan: la silueta tiene cuatro.
fn caminos(s: &car_damage_visual::Settings) -> usize {
    let lote = pintar(&*widget(s), &ver(s, &tocado()), &texto());
    dibujos(&lote)
        .iter()
        .filter(|d| matches!(d, Dibujo::Figura { .. }))
        .count()
}

// ------------------------------------------------------------------- ajustes

/// `view`: silueta o cifras, en la misma caja; lo que no se conoce, silueta.
#[test]
fn ajuste_vista() {
    for (view, siluetas) in [("car", 4), ("numbers", 0), ("no-existe", 4)] {
        let s = car_damage_visual::Settings {
            view: view.into(),
            ..fabrica()
        };
        assert_eq!(caminos(&s), siluetas, "{view}");
        assert_eq!(widget(&s).tamano(), (200.0, 294.0));
        let textos = vistos(&s, &tocado());
        assert_eq!(textos.contains(&"Carrocería".to_owned()), siluetas == 0);
        assert_eq!(textos.contains(&"30%".to_owned()), siluetas == 0);
    }
}

/// `showAero`: fuera el alerón y su dato; en las cifras, lo demás sube.
#[test]
fn ajuste_aero() {
    let sin = |s| car_damage_visual::Settings {
        show_aero: false,
        ..s
    };
    assert!(vistos(&fabrica(), &tocado()).contains(&"Aero 80%".to_owned()));
    for s in [sin(fabrica()), sin(cifras())] {
        assert!(!vistos(&s, &tocado()).iter().any(|t| t.contains("Aero")));
    }
    let primera = |s: &car_damage_visual::Settings, dice: &str| {
        let lote = pintar(&*widget(s), &ver(s, &tocado()), &texto());
        dibujos(&lote).iter().find_map(|d| match d {
            Dibujo::Texto { caja, texto, .. } if texto == dice => Some(caja.y),
            _ => None,
        })
    };
    assert_eq!(
        primera(&sin(cifras()), "Carrocería"),
        primera(&cifras(), "Aero")
    );
}

/// `showPercent`: solo quita el dato junto a la silueta, como hoy.
#[test]
fn ajuste_porcentaje() {
    let sin = |s| car_damage_visual::Settings {
        show_percent: false,
        ..s
    };
    assert!(
        !vistos(&sin(fabrica()), &tocado())
            .iter()
            .any(|t| t.contains('%'))
    );
    assert_eq!(caminos(&sin(fabrica())), 4);
    assert_eq!(
        vistos(&sin(cifras()), &tocado()),
        vistos(&cifras(), &tocado())
    );
}

/// Tener `toggleKey` no cambia nada hasta que se pulsa. Y lo guardado antes de
/// cada ajuste se ve como de fábrica.
#[test]
fn ajuste_tecla_y_ajustes_antiguos() {
    let con_tecla = car_damage_visual::Settings {
        toggle_key: "F7".into(),
        ..fabrica()
    };
    let antiguos: car_damage_visual::Settings =
        serde_json::from_str("{}").expect("ajustes antiguos");
    for s in [con_tecla, antiguos] {
        assert_eq!(vistos(&s, &tocado()), vistos(&fabrica(), &tocado()));
    }
}

// --------------------------------------------------------------------- datos

/// Alterna una vez por pulsación, se queda aunque cambie otra cosa de la
/// disposición y vuelve a lo guardado cuando cambian sus ajustes.
#[test]
fn la_tecla_alterna_la_vista_una_vez_por_pulsacion() {
    let mut s = car_damage_visual::Settings {
        toggle_key: "F7".into(),
        ..car_damage_visual::Settings::default()
    };
    let mut sin = widget(&car_damage_visual::Settings::default());
    assert_eq!(sin.tecla(&|_| panic!("no hay tecla que mirar")), None);
    let mut w = widget(&s);
    let coche = w.version_de_receta();
    for (abajo, cambia) in [(false, false), (true, true), (true, false), (false, false)] {
        assert_eq!(w.tecla(&|t| t == "f7" && abajo), Some(cambia));
    }
    assert_ne!(w.version_de_receta(), coche, "cifras");
    w.ajustar(&Settings::CarDamageVisual(s.clone()), idioma(Language::En));
    assert_ne!(w.version_de_receta(), coche, "otro idioma no la devuelve");
    w.tecla(&|_| true);
    assert_eq!(w.version_de_receta(), coche, "otra pulsación, el coche");
    w.tecla(&|_| false);
    w.tecla(&|_| true);
    s.show_aero = false;
    w.ajustar(&Settings::CarDamageVisual(s), idioma(Language::Es));
    assert_eq!(w.version_de_receta(), coche, "otros ajustes, lo guardado");
}

/// Los límites de cada color y el aviso de arriba.
#[test]
fn cada_zona_con_su_color() {
    for (v, tono, grave) in [
        (0.0, "grave", true),
        (0.599, "grave", true),
        (0.6, "tocado", false),
        (0.899, "tocado", false),
        (0.9, "bien", false),
        (1.0, "bien", false),
    ] {
        let m = ver(&fabrica(), &foto([Reliable(v); 3], [Reliable(v); 4]));
        for zona in ["aero", "carroceria", "suspension", "rueda_0", "rueda_3"] {
            assert_eq!(m[format!("{zona}_tono")], tono, "{zona} con {v}");
        }
        assert_eq!(m["grave"], grave);
        assert_eq!(m["carroceria_intacta"], v >= 1.0);
        assert_eq!(m["estado"] == "Coche intacto", v >= 1.0);
    }
    // El desgaste grave de una rueda no es daño del coche.
    let gastado = foto([Reliable(1.0); 3], [Reliable(0.1); 4]);
    assert_eq!(ver(&fabrica(), &gastado)["grave"], false);
}

/// La silueta y las cifras dicen lo mismo: lo perdido. Intacto es «0%».
#[test]
fn las_dos_vistas_dicen_lo_perdido() {
    for (queda, aero, cifra) in [(0.2, "Aero 80%", "80%"), (1.0, "Aero 0%", "0%")] {
        let f = foto([Reliable(queda); 3], [Reliable(1.0); 4]);
        assert_eq!(ver(&fabrica(), &f)["aero_perdido"], aero);
        assert_eq!(ver(&cifras(), &f)["aero"], cifra);
    }
}

/// Una parte sin dato es «—» y gris; las demás siguen.
#[test]
fn una_parte_sin_dato_no_es_un_cero() {
    for falta in [
        Quality::Unavailable,
        Quality::Stale(0.5),
        Reliable(f64::NAN),
        Reliable(7.0),
    ] {
        let m = ver(
            &cifras(),
            &foto(
                [falta, Reliable(0.7), Reliable(0.95)],
                [Reliable(0.8), falta, Reliable(0.8), Reliable(0.8)],
            ),
        );
        assert_eq!(
            [
                &m["aero_tono"],
                &m["aero_perdido"],
                &m["rueda_1"],
                &m["rueda_1_tono"]
            ],
            [&json!("sin"), &json!("Aero —"), &json!("—"), &json!("sin")]
        );
        assert_eq!(
            [&m["carroceria"], &m["suspension"], &m["rueda_0"]],
            [&json!("30%"), &json!("5%"), &json!("20%")]
        );
        assert_eq!(m["estado"], "Daños del coche");
    }
}

/// Sin fuente, sin jugador o con datos viejos: todo «—» y se dice por qué.
#[test]
fn sin_datos_vigentes_no_queda_ningun_porcentaje() {
    let mut viejo = tocado();
    viejo.state.capabilities.damage = Capability::WithData;
    let mut nadie = tocado();
    nadie.state.player = None;
    for (f, es, ingles) in [
        (viejo, "DATOS ANTIGUOS", "DATA OUT OF DATE"),
        (nadie, "SIN DATOS", "NO DATA"),
        (
            con_estado(tocado(), SourceState::Stale),
            "DATOS ANTIGUOS",
            "DATA OUT OF DATE",
        ),
        (
            con_estado(tocado(), SourceState::Lost),
            "DESCONECTADO",
            "DISCONNECTED",
        ),
        (Snapshot::default(), "SIN DATOS", "NO DATA"),
    ] {
        for s in [fabrica(), cifras()] {
            // También después de haberlos tenido.
            let mut w = widget(&s);
            w.modelo(&tocado(), en(0.0, 1.0));
            let m = w.modelo(&f, en(0.1, 1.0));
            assert_eq!(m["estado"], es);
            assert_eq!(
                (&m["grave"], &m["carroceria_tono"]),
                (&json!(false), &json!("sin"))
            );
            let todo = textos(&pintar(&*w, &m, &texto()));
            assert!(!todo.iter().any(|t| t.contains('%')), "{todo:?}");
            let m = widget_en(&s, Language::En).modelo(&f, en(0.0, 1.0));
            assert_eq!(m["estado"], ingles);
        }
    }
}

#[test]
fn ningun_texto_se_corta() {
    let medidor = texto();
    let roto = foto([Reliable(0.0); 3], [Reliable(0.0); 4]);
    for s in [fabrica(), cifras()] {
        for lengua in [Language::Es, Language::En] {
            for f in [&roto, &tocado(), &Snapshot::default()] {
                let mut w = widget_en(&s, lengua);
                let m = w.modelo(f, en(0.0, 1.0));
                sin_cortes(&pintar(&*w, &m, &medidor), &medidor);
            }
        }
    }
}

// --------------------------------------------------------------------- pausa

#[test]
fn la_pausa_congela_lo_ultimo() {
    let mut w = widget(&fabrica());
    let viva = w.modelo(&tocado(), en(0.0, 1.0));
    let intacto = foto([Reliable(1.0); 3], [Reliable(1.0); 4]);
    let pausa = con_estado(intacto, SourceState::Paused);
    let mut quieta = w.modelo(&pausa, en(0.1, 1.0));
    assert_eq!(quieta["pausa_texto"], "EN PAUSA");
    (quieta["pausa"], quieta["pausa_texto"]) = (json!(false), json!(""));
    assert_eq!(quieta, viva);
    w.ajustar(&Settings::CarDamageVisual(cifras()), idioma(Language::En));
    let m = w.modelo(&pausa, en(0.2, 1.0));
    assert_eq!(
        (&m["pausa_texto"], &m["estado"], &m["carroceria"]),
        (&json!("PAUSED"), &json!("Car damage"), &json!("30%"))
    );
    // Abierto ya en pausa: lo que trae la foto.
    let m = widget(&fabrica()).modelo(&pausa, en(0.0, 1.0));
    assert_eq!(m["estado"], "Coche intacto");
}

// --------------------------------------------------------------- lo que cuesta

/// Con 100 coches y el daño creciendo en cada foto, en las dos vistas.
#[test]
fn coste_con_100_coches() {
    let medidor = texto();
    for s in [fabrica(), cifras()] {
        let mut w = widget(&s);
        let mut escena = Escena::nueva(w.receta(1.0).expect("receta").receta);
        let mut base = tocado();
        let coche = base.state.cars[0].clone();
        for i in base.state.cars.len()..100 {
            let mut c = coche.clone();
            c.id = CarId(1000 + u32::try_from(i).expect("pocos"));
            base.state.cars.push(c);
        }
        let mut t = 0.0;
        exigir_coste(|| {
            let mut ms = Vec::new();
            for i in 0..900_u32 {
                let v = Reliable(1.0 - f64::from(i % 100) / 100.0);
                let danos = &mut base.state.player.as_mut().expect("jugador").damage;
                (danos.aero, danos.body, danos.suspension) = (v, v, v);
                danos.tyre_wear = [v; 4];
                t += 0.5;
                let reloj = std::time::Instant::now();
                let m = w.modelo(&base, en(t, 1.0));
                escena
                    .actualizar(&m, Instante(t), &medidor)
                    .expect("escena");
                ms.push(reloj.elapsed().as_secs_f64() * 1000.0);
            }
            ms.split_off(30)
        });
        let m = w.modelo(&base, en(t + 1.0, 1.0));
        let lote = escena
            .actualizar(&m, Instante(t + 1.0), &medidor)
            .expect("escena");
        let pinta = |o: &Operacion| matches!(o, Operacion::Pintar { .. });
        assert!(!lote.operaciones.iter().any(pinta), "sin cambios");
    }
}

#[test]
fn otras_que_no_estan_en_la_referencia_en_png() {
    let mut fotos: Vec<(String, Box<dyn Widget>, Value, f32)> = Vec::new();
    let intacto = foto([Reliable(1.0); 3], [Reliable(1.0); 4]);
    let pausa = con_estado(tocado(), SourceState::Paused);
    let perdido = con_estado(tocado(), SourceState::Lost);
    for (vista, s) in [("coche", fabrica()), ("cifras", cifras())] {
        for (que, f, lengua, zoom) in [
            ("grave", &tocado(), Language::Es, 1.0),
            ("grave-en", &tocado(), Language::En, 1.0),
            ("intacto", &intacto, Language::Es, 1.0),
            ("pausa", &pausa, Language::Es, 1.0),
            ("perdido", &perdido, Language::Es, 1.0),
            ("150", &tocado(), Language::Es, 1.5),
        ] {
            let mut w = widget_en(&s, lengua);
            let m = w.modelo(f, en(0.0, zoom));
            fotos.push((format!("{vista}-{que}"), w, m, zoom));
        }
    }
    let w = widget(&fabrica());
    let m = w.sin_datos("Inicia sesión en Vantare para ver tus overlays");
    fotos.push(("sin-acceso".into(), w, m, 1.0));
    guardar_otras(&fotos);
}
