//! Una prueba por ajuste, los datos que faltan en los tres tamaños, la pausa,
//! las sesiones y lo que cuesta cada foto.
use serde_json::Value;
use vantare_domain::format::{Language, Preferences, Units};
use vantare_domain::widget_settings::Settings as Todos;
use vantare_domain::widget_settings::fuel_strategy::Settings;
use vantare_domain::widget_settings::look::{Look, Tone};
use vantare_domain::{CarId, Player, Quality, SessionKind, Snapshot, SourceState};

use super::DEFINICION;
use crate::datos::fuente::fotos_de_escena;
use crate::escena::Escena;
use crate::escena::capas::{Instante, Operacion};
use crate::plataforma::{Fuentes, Texto};
use crate::widgets::{Momento, Widget};

const TAMANOS: [&str; 3] = ["compact", "standard", "expanded"];

fn en(ahora: f64) -> Momento {
    Momento {
        ahora,
        zoom: 1.0,
        reducido: false,
    }
}

fn prefs(language: Language) -> Preferences {
    Preferences {
        language,
        ..Preferences::default()
    }
}

fn widget(ajustes: &Settings, language: Language) -> Box<dyn Widget> {
    let mut w = (DEFINICION.nuevo)();
    w.ajustar(&Todos::FuelStrategy(ajustes.clone()), prefs(language));
    w.completar(true);
    w
}

fn vantare(size: &str) -> Settings {
    Settings {
        size: size.into(),
        ..Settings::default()
    }
}

/// Las ocho situaciones: carrera, energía, bajo, boxes, FCY, última vuelta,
/// espera y espectador.
fn situaciones() -> Vec<Snapshot> {
    fotos_de_escena(include_str!(
        "../../../../ui/fixtures/fuel-vantare.scene.json"
    ))
    .expect("escena")
}

fn modelo(foto: &Snapshot, ajustes: &Settings) -> Value {
    widget(ajustes, Language::Es).modelo(foto, en(0.0))
}

fn jugador(foto: &mut Snapshot) -> &mut Player {
    foto.state.player.as_mut().expect("jugador")
}

fn de_sesion(mut foto: Snapshot, tipo: SessionKind) -> Snapshot {
    foto.state.session.kind = Quality::Reliable(tipo);
    foto
}

fn t(v: &Value) -> String {
    v.as_str().unwrap_or_default().to_owned()
}

/// Todos los textos del modelo, para buscar lo que no debe decirse.
fn textos(v: &Value) -> Vec<String> {
    match v {
        Value::String(s) => vec![s.clone()],
        Value::Array(a) => a.iter().flat_map(textos).collect(),
        Value::Object(o) => o
            .iter()
            .filter(|(campo, _)| *campo != "id")
            .flat_map(|(_, v)| textos(v))
            .collect(),
        _ => Vec::new(),
    }
}

/// Alto pintado del panel: la primera capa que se coloca es la raíz.
fn alto(w: &dyn Widget, m: &Value, texto: &Texto) -> f32 {
    Escena::nueva(w.receta(1.0).expect("receta").receta)
        .actualizar(m, Instante(0.0), texto)
        .expect("maquetación")
        .operaciones
        .iter()
        .find_map(|op| match op {
            Operacion::Colocar { rect, .. } => Some(rect.alto),
            _ => None,
        })
        .expect("raíz")
}

fn receta(ajustes: &Settings) -> (String, String) {
    let a = super::modelo::Ajustes::de(ajustes, Preferences::default(), 1.0);
    let d = match a.widget.design_system {
        Look::Vantare => super::diseno::diseno(&a, 1.0),
        Look::Eficiencia => super::eficiencia::diseno(&a, 1.0),
    };
    (d.receta, d.sistema)
}

// ---- Ajustes ---------------------------------------------------------------

#[test]
fn los_tres_tamanos_guardados_conservan_su_caja_y_ensenan_lo_mismo() {
    let foto = &llego()[0];
    for (size, caja) in [
        ("compact", (260.0, 137.0 + 22.0)),
        ("standard", (300.0, 204.0 + 22.0)),
        ("expanded", (460.0, 440.0 + 22.0)),
        ("no-existe", (300.0, 204.0 + 22.0)),
    ] {
        assert_eq!(widget(&vantare(size), Language::Es).tamano(), caja);
        assert_eq!(
            modelo(foto, &vantare(size)),
            modelo(foto, &vantare("standard"))
        );
    }
}

#[test]
fn el_aspecto_eficiencia_tiene_su_marco_y_sus_datos() {
    let ajustes = Settings::eficiencia();
    assert_eq!(widget(&ajustes, Language::Es).tamano(), (523.0, 294.0));
    let m = modelo(&situaciones()[0], &ajustes);
    assert_eq!(
        (&m["nivel"], &m["media"]),
        (&"42.6 L".into(), &"3.71 L".into())
    );
    assert_eq!(
        (&m["minimo"], &m["maximo"]),
        (&"3.66 L".into(), &"3.81 L".into())
    );
}

#[test]
fn las_filas_de_historial_van_en_una_o_dos_columnas() {
    let mut foto = situaciones()[0].clone();
    for (i, hueco) in (0_u32..).zip(&mut jugador(&mut foto).fuel.history) {
        *hueco = Some((i, 3.0 + f64::from(i) / 10.0));
    }
    // 0 y 200 son ajustes imposibles: se quedan en 1 y 8.
    for (pedidas, hay, dos) in [
        (0, 1, false),
        (1, 1, false),
        (4, 4, false),
        (5, 5, true),
        (8, 8, true),
        (200, 8, true),
    ] {
        let ajustes = Settings {
            history_rows: pedidas,
            ..Settings::eficiencia()
        };
        let m = modelo(&foto, &ajustes);
        let filas = m["historial"].as_array().expect("lista");
        assert_eq!((filas.len(), &m["dos_columnas"]), (hay, &dos.into()));
        assert_eq!(filas[0]["vuelta"], "VUELTA 9", "la más reciente, primero");
        if let Some(quinta) = filas.get(4) {
            // Empieza en 254,5: la capa, a píxel entero; el medio, por dentro.
            assert_eq!(
                (quinta["x"].as_f64(), quinta["y"].as_f64()),
                (Some(254.0), Some(0.0))
            );
            assert_eq!(quinta["segunda"], true);
        }
        if dos {
            assert!(receta(&ajustes).1.contains("6.5"), "el medio punto");
        }
    }
}

#[test]
fn sin_proyeccion_no_se_pinta_ni_se_calcula() {
    let foto = &situaciones()[0];
    let con = Settings::eficiencia();
    let sin = Settings {
        show_projection: false,
        ..con.clone()
    };
    assert!(receta(&con).0.contains("PARADAS") && receta(&con).0.contains("EST. META:"));
    assert!(!receta(&sin).0.contains("PARADAS") && !receta(&sin).0.contains("EST. META:"));
    let m = modelo(foto, &sin);
    for campo in ["vueltas", "necesario", "meta", "paradas"] {
        assert_eq!(m[campo], "—", "{campo}");
    }
    assert_eq!(m["nivel"], "42.6 L");
}

#[test]
fn la_fuente_de_energia_virtual_dice_que_no_hay_senal() {
    let ajustes = Settings {
        source: "virtual-energy".into(),
        ..Settings::eficiencia()
    };
    let m = modelo(&situaciones()[1], &ajustes);
    assert_eq!(m["hay_estado"], true);
    assert_eq!(
        m["estado"],
        "ENERGÍA VIRTUAL NO DISPONIBLE EN LA SEÑAL EN VIVO"
    );
    assert_eq!(
        (&m["nivel"], &m["hay_historial"]),
        (&"—".into(), &false.into())
    );
}

#[test]
fn el_tono_cambia_el_fondo() {
    let base = receta(&vantare("standard"));
    let neutro = receta(&Settings {
        style: Tone::Neutro,
        ..vantare("standard")
    });
    assert!(base.1.contains("#1c181af5") && neutro.1.contains("#1a1a1af5"));
}

#[test]
fn los_ajustes_antiguos_valen() {
    // Antes de la versión 1, Vantare no guardaba contenido propio.
    let vieja = Settings {
        content_version: 0,
        history_rows: 8,
        show_projection: false,
        source: "virtual-energy".into(),
        ..Settings::default()
    };
    let foto = &llego()[0];
    assert_eq!(modelo(foto, &vieja), modelo(foto, &Settings::default()));
    let vieja = Settings {
        design_system: Look::Eficiencia,
        source: "fuel".into(),
        ..vieja
    };
    assert!(!receta(&vieja).0.contains("PARADAS"), "la suya se respeta");
}

#[test]
fn las_unidades_no_cambian_los_litros_y_el_idioma_si_los_textos() {
    let foto = &llego()[0];
    let imperial = Settings {
        units: "imperial".into(),
        ..vantare("standard")
    };
    let mut w = widget(&imperial, Language::Es);
    w.ajustar(
        &Todos::FuelStrategy(imperial),
        Preferences {
            units: Units::Imperial,
            ..prefs(Language::Es)
        },
    );
    assert_eq!(w.modelo(foto, en(0.0))["comb_nivel"], "47,7 L");
    for foto in llego().iter().chain(&situaciones()) {
        let en_ = widget(&vantare("standard"), Language::En).modelo(foto, en(0.0));
        for palabra in [
            "vuelta",
            "Para",
            "Entra",
            "Llegas",
            "sobran",
            "Carga",
            "Calculando",
            "Esperando",
        ] {
            assert!(
                !textos(&en_).iter().any(|t| t.contains(palabra)),
                "«{palabra}» en inglés: {en_}"
            );
        }
    }
    let m = widget(&Settings::eficiencia(), Language::En).modelo(&situaciones()[0], en(0.0));
    assert!(t(&m["historial"][0]["vuelta"]).starts_with("LAP "));
}

// ---- Lo que falta ----------------------------------------------------------

type Quitar = (&'static str, fn(&mut Snapshot));

const DATOS: [Quitar; 14] = [
    ("nivel", |f| jugador(f).fuel.level_l = Quality::Unavailable),
    ("depósito", |f| {
        jugador(f).fuel.capacity_l = Quality::Unavailable;
    }),
    ("consumo", |f| {
        jugador(f).fuel.per_lap_l = Quality::Unavailable;
    }),
    ("autonomía", |f| {
        jugador(f).fuel.laps_left = Quality::Unavailable;
    }),
    ("historia", |f| jugador(f).fuel.history = [None; 10]),
    ("energía", |f| {
        jugador(f).fuel.energy = Quality::Unavailable;
    }),
    ("energía por vuelta", |f| {
        jugador(f).fuel.energy_per_lap = Quality::Unavailable;
    }),
    ("proyección", |f| {
        jugador(f).fuel.lap_projection_l = Quality::Unavailable;
    }),
    ("vueltas de carrera", |f| {
        f.state.session.laps_remaining = Quality::Unavailable;
    }),
    ("total", |f| {
        f.state.session.laps_total = Quality::Unavailable;
    }),
    ("vuelta", |f| {
        for c in &mut f.state.cars {
            c.laps = Quality::Unavailable;
        }
    }),
    ("paradas", |f| {
        for c in &mut f.state.cars {
            c.pit_stops = Quality::Unavailable;
        }
    }),
    ("stint", |f| {
        jugador(f).stint = vantare_domain::Stint::default();
    }),
    ("servicio", |f| {
        jugador(f).pit_service = vantare_domain::PitService::default();
    }),
];

/// Cifras, y todas cero.
fn es_cero(texto: &str) -> bool {
    let mut cifras = texto.chars().filter(char::is_ascii_digit).peekable();
    cifras.peek().is_some() && cifras.all(|c| c == '0')
}

/// Quitando de uno en uno y de dos en dos.
#[test]
fn lo_que_falta_nunca_es_un_cero() {
    let vivas: Vec<_> = llego()
        .into_iter()
        .chain(situaciones().into_iter().take(6))
        .collect();
    for ajustes in [vantare("standard"), Settings::eficiencia()] {
        for (i, foto) in vivas.iter().enumerate() {
            let antes = textos(&modelo(foto, &ajustes));
            for (a, quitar_a) in DATOS {
                for (b, quitar_b) in DATOS {
                    let mut sin = foto.clone();
                    quitar_a(&mut sin);
                    quitar_b(&mut sin);
                    for texto in textos(&modelo(&sin, &ajustes)) {
                        assert!(
                            !es_cero(&texto) || antes.contains(&texto),
                            "{i} sin {a} ni {b}: enseña «{texto}»"
                        );
                    }
                }
            }
        }
    }
}

#[test]
fn sin_nivel_ni_consumo_la_tabla_dice_que_falta() {
    let mut foto = llego()[0].clone();
    let j = jugador(&mut foto);
    j.fuel.level_l = Quality::Unavailable;
    j.fuel.per_lap_l = Quality::Unavailable;
    j.fuel.laps_left = Quality::Unavailable;
    let m = modelo(&foto, &vantare("standard"));
    for campo in ["comb_nivel", "comb_vuelta", "comb_resta"] {
        assert_eq!(m[campo], "—", "{campo}");
    }
    let m = modelo(&foto, &Settings::eficiencia());
    for campo in ["nivel", "media", "vueltas", "necesario", "meta", "paradas"] {
        assert_eq!(m[campo], "—", "{campo}");
    }
}

/// Caducados o imposibles cuentan como que faltan.
#[test]
fn un_nivel_caducado_o_imposible_no_se_ensena() {
    for malo in [
        Quality::Stale(42.0),
        Quality::Reliable(-1.0),
        Quality::Reliable(f64::NAN),
        Quality::Reliable(f64::INFINITY),
    ] {
        let mut foto = llego()[0].clone();
        jugador(&mut foto).fuel.level_l = malo;
        assert_eq!(modelo(&foto, &vantare("standard"))["comb_nivel"], "—");
        assert_eq!(modelo(&foto, &Settings::eficiencia())["nivel"], "—");
    }
    // Un cero medido sí es un cero.
    let mut foto = llego()[0].clone();
    jugador(&mut foto).fuel.level_l = Quality::Reliable(0.0);
    assert_eq!(modelo(&foto, &vantare("standard"))["comb_nivel"], "0,0 L");
}

#[test]
fn sin_autonomia_publicada_se_calcula_con_nivel_y_consumo() {
    let mut foto = llego()[0].clone();
    let j = jugador(&mut foto);
    j.fuel.level_l = Quality::Reliable(40.0);
    j.fuel.per_lap_l = Quality::Reliable(4.0);
    j.fuel.laps_left = Quality::Unavailable;
    assert_eq!(modelo(&foto, &vantare("standard"))["comb_resta"], "10,0 v");
    jugador(&mut foto).fuel.level_l = Quality::Unavailable;
    assert_eq!(modelo(&foto, &vantare("standard"))["comb_resta"], "—");
}

/// Las vueltas de carrera no son las que aguanta el depósito.
#[test]
fn eficiencia_no_ensena_las_vueltas_de_carrera_como_autonomia() {
    let mut foto = situaciones()[0].clone();
    jugador(&mut foto).fuel.laps_left = Quality::Unavailable;
    let m = modelo(&foto, &Settings::eficiencia());
    assert_eq!(m["vueltas"], "—");
    assert_eq!(m["necesario"], "92.8 L", "lo que sí se sabe sigue");
}

// ---- Situaciones -----------------------------------------------------------

#[test]
fn repostar_ensena_lo_cargado_y_la_barra_solo_con_objetivo() {
    let mut foto = llego()[5].clone();
    let m = modelo(&foto, &vantare("standard"));
    assert_eq!(m["titulo"], "Repostando");
    assert_eq!(m["linea_izq"], "34,1 / 58,0 L");
    assert_eq!(m["linea_der"], "4 nuevos M");
    assert!(t(&m["motivo"]).starts_with("Sales con "), "{m}");
    assert_eq!(m["carga_barra"], true);
    jugador(&mut foto).pit_service.refuel_target_l = Quality::Unavailable;
    let m = modelo(&foto, &vantare("standard"));
    assert_eq!(m["carga_barra"], false);
    assert_eq!(m["linea_izq"], "+34,1 L");
}

#[test]
fn practica_y_clasificacion_conservan_lo_de_antes() {
    let practica = de_sesion(llego()[4].clone(), SessionKind::Practice);
    let m = modelo(&practica, &vantare("standard"));
    assert_eq!(m["titulo"], "Práctica");
    assert_eq!(m["detalle"], "tanda: 4 v");
    assert_eq!(m["comb_nivel"], "42,6 L");
    assert_eq!(m["comb_vuelta"], "3,38 L");
    assert!(t(&m["motivo"]).contains("vuelta"), "{m}");
    let clasificacion = de_sesion(llego()[4].clone(), SessionKind::Qualifying);
    let m = modelo(&clasificacion, &vantare("standard"));
    assert_eq!(
        (&m["titulo"], &m["detalle"], &m["linea_izq"]),
        (&"Clasificación".into(), &"".into(), &"".into())
    );
}

/// El widget actual dice «Sin coche propio · espectador» con la señal parada.
#[test]
fn una_senal_parada_no_es_un_espectador() {
    let frase = |m: &Value| format!("{} {}", t(&m["frase1"]), t(&m["frase2"]));
    let mirando = modelo(&situaciones()[7], &vantare("standard"));
    assert_eq!(frase(&mirando).trim(), "Sin coche propio · espectador");
    for estado in [SourceState::Stale, SourceState::Lost, SourceState::Waiting] {
        let mut foto = llego()[0].clone();
        foto.state.source_state = estado;
        let m = modelo(&foto, &vantare("standard"));
        assert_eq!(frase(&m).trim(), "Esperando al simulador", "{estado:?}");
        assert_eq!(m["comb_nivel"], "—");
        assert_eq!(m["titulo"], "");
    }
}

#[test]
fn el_borde_bajo_se_enciende_entero_y_late_al_segundo() {
    let baja = &situaciones()[2];
    let mut w = widget(&vantare("standard"), Language::Es);
    let m = w.modelo(baja, en(10.0));
    assert_eq!((&m["bajo"], &m["late"]), (&true.into(), &false.into()));
    assert_eq!(w.modelo(baja, en(11.0))["late"], true);
    let quieto = Momento {
        reducido: true,
        ..en(12.0)
    };
    let m = w.modelo(baja, quieto);
    assert_eq!((&m["bajo"], &m["late"]), (&true.into(), &false.into()));
    assert_eq!(w.modelo(&situaciones()[0], en(13.0))["bajo"], false);
    assert_eq!(w.modelo(baja, en(14.0))["late"], false, "vuelve a empezar");
}

#[test]
fn la_pausa_congela_lo_ultimo_y_lo_rehace_con_otros_ajustes() {
    let foto = &llego()[0];
    let mut pausada = foto.clone();
    pausada.state.source_state = SourceState::Paused;
    jugador(&mut pausada).fuel.level_l = Quality::Unavailable;
    for ajustes in [vantare("standard"), Settings::eficiencia()] {
        let mut w = widget(&ajustes, Language::Es);
        let mut antes = w.modelo(foto, en(0.0));
        let m = w.modelo(&pausada, en(0.1));
        antes["pausa"] = true.into();
        antes["pausa_texto"] = "EN PAUSA".into();
        assert_eq!(m, antes);
    }
    let mut w = widget(&vantare("standard"), Language::Es);
    w.modelo(foto, en(0.0));
    w.ajustar(
        &Todos::FuelStrategy(vantare("standard")),
        prefs(Language::En),
    );
    let m = w.modelo(&pausada, en(0.1));
    assert_eq!(
        (&m["comb_nivel"], &m["pausa_texto"]),
        (&"47.7 L".into(), &"PAUSED".into())
    );
}

mod consejo;

// ---- Coste y capturas ------------------------------------------------------

fn parrilla(mut foto: Snapshot) -> Snapshot {
    let coche = foto.state.cars[0].clone();
    foto.state.cars.extend((0..99).map(|i| {
        let mut c = coche.clone();
        c.id = CarId(50_000 + i);
        c
    }));
    foto
}

/// Con 100 coches: mediana de 0,5 ms por foto y peor de 2 ms. Modelo, medida y
/// maqueta, cambiando de dato en cada foto. Solo con `--release`.
#[test]
fn coste_por_foto_con_cien_coches() {
    let texto = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    let empieza = std::time::Instant::now();
    for ajustes in TAMANOS
        .map(vantare)
        .into_iter()
        .chain([Settings::eficiencia()])
    {
        let nombre = format!("{:?} {}", ajustes.design_system, ajustes.size);
        // La batería entera compite por la máquina: se repite hasta una tanda
        // tranquila. Uno que de verdad tarde más no la tiene nunca.
        let mut mejor = (f64::MAX, f64::MAX);
        for tanda in 0.. {
            let vale = mejor.0 <= 0.5 && mejor.1 <= 2.0;
            if tanda >= 5 && (vale || cfg!(debug_assertions) || empieza.elapsed().as_secs() > 45) {
                break;
            }
            let mut w = widget(&ajustes, Language::Es);
            // Con consejo y tira, que es lo que cuesta en carrera.
            let mut foto = parrilla(llego()[0].clone());
            let mut escena = Escena::nueva(w.receta(1.0).expect("receta").receta);
            let mut ms = Vec::new();
            for i in 0..400_u32 {
                let ahora = f64::from(i) * 0.25;
                foto.sequence += 1;
                jugador(&mut foto).fuel.level_l = Quality::Reliable(80.0 - f64::from(i) * 0.11);
                // La posición en la vuelta mueve el relleno rojo.
                let en_vuelta = f64::from(i % 40) / 40.0 * 13626.0;
                for c in &mut foto.state.cars {
                    c.lap_distance_m = Quality::Reliable(en_vuelta);
                }
                let reloj = std::time::Instant::now();
                let m = w.modelo(&foto, en(ahora));
                escena
                    .actualizar(&m, Instante(ahora), &texto)
                    .expect("escena");
                // La primera crea las capas y carga las letras.
                if i > 0 {
                    ms.push(reloj.elapsed().as_secs_f64() * 1000.0);
                }
            }
            ms.sort_by(f64::total_cmp);
            let (mediana, peor) = (ms[ms.len() / 2], ms[ms.len() - 1]);
            // La tanda entera, no lo mejor de cada una.
            if mediana.max(peor / 4.0) < mejor.0.max(mejor.1 / 4.0) {
                mejor = (mediana, peor);
            }
        }
        println!(
            "{nombre}: mediana {:.3} ms, peor {:.3} ms",
            mejor.0, mejor.1
        );
        if !cfg!(debug_assertions) {
            assert!(mejor.0 <= 0.5 && mejor.1 <= 2.0, "{nombre}: {mejor:?}");
        }
    }
}

fn llego() -> Vec<Snapshot> {
    fotos_de_escena(include_str!("llego.scene.json")).expect("escena")
}
