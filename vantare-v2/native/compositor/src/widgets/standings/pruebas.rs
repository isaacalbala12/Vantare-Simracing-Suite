//! Pruebas propias de la clasificación: una por opción de sus ajustes, las
//! páginas por sesión, los datos raros, los avisos y lo que tarda.
use std::cell::RefCell;
use std::path::Path;
use std::sync::Arc;
use std::time::Instant;

use serde_json::{Value, json};
use vantare_domain::format::{Language, Preferences};
use vantare_domain::widget_settings::Settings as Todos;
use vantare_domain::widget_settings::columns::ColumnSetting;
use vantare_domain::widget_settings::look::{Accent, Look, Tone};
use vantare_domain::widget_settings::standings::{Settings, vantare_template};
use vantare_domain::{
    Car, CarId, Class, ClassId, Gap, Quality, SessionKind, Snapshot, SourceState, TyreCompound,
};

use super::{Ajustes, Clasificacion};
use crate::datos::fuente;
use crate::escena::Escena;
use crate::escena::capas::{Dibujo, Instante, Lote, Operacion, Pintura, Rect};
use crate::plataforma::{CapturaSoftware, Fuentes, Texto, validar_suelto};
use crate::widgets::{Momento, Widget, pruebas::exigir_tope};

thread_local! {
    static LETRA: RefCell<Option<Texto>> = const { RefCell::new(None) };
}

fn con_letra<R>(usar: impl FnOnce(&Texto) -> R) -> R {
    LETRA.with(|t| {
        let mut t = t.borrow_mut();
        usar(t.get_or_insert_with(|| Texto::nuevo(Fuentes::Paquete).expect("DirectWrite")))
    })
}

fn fotos(nombre: &str) -> Vec<Snapshot> {
    let ruta = Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("../ui/fixtures")
        .join(format!("{nombre}.scene.json"));
    fuente::fotos_de_escena(&std::fs::read_to_string(ruta).expect("escena")).expect("fotos")
}

/// Carrera con siete coches de una clase, dorsales, paradas y sectores.
fn carrera() -> Snapshot {
    fotos("standings-vantare")[0].clone()
}

/// Tres clases, con todo lo que se puede enseñar.
fn tres_clases() -> Snapshot {
    let mut foto = carrera();
    let base = foto.state.cars.clone();
    let mut coches = Vec::new();
    for (k, clase) in ["Hypercar", "LMP2", "LMGT3"].into_iter().enumerate() {
        for (i, coche) in base.iter().take(4).enumerate() {
            let mut c = coche.clone();
            let puesto = (k * 4 + i + 1) as u32;
            c.id = CarId(puesto + if k == 0 { 0 } else { 1000 });
            if k == 0 {
                c.id = coche.id;
            }
            c.class = Some(Class {
                id: ClassId(k as u32),
                name: clase.into(),
            });
            c.position = Quality::Reliable(puesto);
            c.class_position = Quality::Reliable(i as u32 + 1);
            c.gap_leader = Quality::Reliable(Gap::Time {
                seconds: f64::from(puesto - 1) * 1.5,
            });
            c.tyre_compound = Quality::Reliable(
                [
                    TyreCompound::Soft,
                    TyreCompound::Medium,
                    TyreCompound::Hard,
                    TyreCompound::Wet,
                ][i],
            );
            coches.push(c);
        }
    }
    foto.state.cars = coches;
    foto
}

fn en_sesion(mut foto: Snapshot, tipo: SessionKind) -> Snapshot {
    foto.state.session.kind = Quality::Reliable(tipo);
    foto
}

#[allow(clippy::unnecessary_wraps)] // Así lo guardan los ajustes.
fn columnas(metricas: &[&str]) -> Option<Vec<ColumnSetting>> {
    Some(
        metricas
            .iter()
            .map(|m| ColumnSetting {
                id: (*m).into(),
                metric_id: (*m).into(),
                ..ColumnSetting::default()
            })
            .collect(),
    )
}

fn nuevo(ajustes: &Settings) -> Clasificacion {
    let mut w = Clasificacion::nueva();
    w.ajustar(&Todos::Standings(ajustes.clone()), Preferences::default());
    w
}

fn momento(ahora: f64) -> Momento {
    Momento {
        ahora,
        zoom: 1.0,
        reducido: false,
    }
}

fn lote(w: &Clasificacion, m: &Value) -> Lote {
    con_letra(|t| {
        let mut escena = Escena::nueva(w.receta(1.0).expect("receta").receta);
        let lote = escena.actualizar(m, Instante(0.0), t).expect("modelo");
        validar_suelto(t, &lote).expect("dibujo");
        lote
    })
}

/// Lo pintado: texto o color, y dónde (dentro de su capa).
struct Hoja {
    textos: Vec<(String, Rect, f32)>,
    fondos: Vec<(Rect, [u8; 4])>,
}

impl Hoja {
    fn de(lote: &Lote) -> Self {
        let mut hoja = Self {
            textos: Vec::new(),
            fondos: Vec::new(),
        };
        // Lo de los nodos que no se ven no cuenta.
        let ocultas: Vec<_> = lote
            .operaciones
            .iter()
            .filter_map(|op| match op {
                Operacion::Fijar {
                    id,
                    propiedad: crate::escena::capas::Propiedad::Opacidad,
                    valor,
                } if *valor < 0.004 => Some(*id),
                _ => None,
            })
            .collect();
        for op in &lote.operaciones {
            let Operacion::Pintar { id, dibujos } = op else {
                continue;
            };
            if ocultas.contains(id) {
                continue;
            }
            for d in dibujos {
                match d {
                    Dibujo::Texto {
                        texto,
                        caja,
                        fuente,
                        ..
                    } => hoja.textos.push((texto.clone(), *caja, fuente.tamano)),
                    Dibujo::Rect {
                        rect,
                        relleno: Some(Pintura::Solido(c)),
                        ..
                    } => hoja.fondos.push((
                        *rect,
                        [c.r, c.g, c.b, c.a].map(|v| (v * 255.0).round() as u8),
                    )),
                    _ => {}
                }
            }
        }
        hoja
    }

    fn dice(&self, texto: &str) -> bool {
        self.textos.iter().any(|(t, ..)| t == texto)
    }

    fn x(&self, texto: &str) -> f32 {
        let (_, caja, _) = self
            .textos
            .iter()
            .find(|(t, ..)| t == texto)
            .unwrap_or_else(|| panic!("no sale «{texto}»: {:?}", self.palabras()));
        caja.x
    }

    fn palabras(&self) -> Vec<&str> {
        self.textos.iter().map(|(t, ..)| t.as_str()).collect()
    }
}

fn pintar(ajustes: &Settings, foto: &Snapshot) -> (Value, Hoja) {
    let mut w = nuevo(ajustes);
    let m = w.modelo(foto, momento(0.0));
    let hoja = Hoja::de(&lote(&w, &m));
    (m, hoja)
}

fn filas(m: &Value) -> Vec<&Value> {
    m["filas"].as_array().expect("filas").iter().collect()
}

fn campo<'a>(m: &'a Value, campo: &str) -> Vec<&'a str> {
    filas(m)
        .into_iter()
        .map(|f| f[campo].as_str().expect("texto"))
        .collect()
}

fn vantare() -> Settings {
    Settings::default()
}

fn eficiencia() -> Settings {
    Settings::eficiencia()
}

// --- Vantare, opción por opción --------------------------------------------

#[test]
fn filas_visibles_y_el_jugador_siempre_a_la_vista() {
    let foto = tres_clases();
    for (pedidas, salen) in [(0, 1), (1, 1), (5, 5), (12, 12), (200, 12)] {
        let ajustes = Settings {
            row_count: pedidas,
            class_scope: "all-classes".into(),
            ..vantare()
        };
        assert_eq!(filas(&pintar(&ajustes, &foto).0).len(), salen, "{pedidas}");
        let de_eficiencia = Settings {
            row_count: pedidas,
            class_scope: "all-classes".into(),
            ..eficiencia()
        };
        assert_eq!(filas(&pintar(&de_eficiencia, &foto).0).len(), salen);
    }
    // Con sitio para cinco y el jugador el décimo: dos primeros y su entorno.
    let mut lejos = foto;
    let ultimo = lejos.state.cars[9].id;
    lejos.state.player.as_mut().expect("jugador").car = ultimo;
    let ajustes = Settings {
        row_count: 5,
        class_scope: "all-classes".into(),
        ..vantare()
    };
    assert_eq!(
        campo(&pintar(&ajustes, &lejos).0, "posicion"),
        ["1", "2", "9", "10", "11"]
    );
}

#[test]
fn clases_que_se_ensenan() {
    let foto = tres_clases();
    let con = |alcance: &str, modo: &str| Settings {
        class_scope: alcance.into(),
        classification_mode: modo.into(),
        ..vantare()
    };
    let (m, _) = pintar(&con("player-class", "normal"), &foto);
    assert_eq!(filas(&m).len(), 4, "solo la suya");
    assert_eq!(m["contexto"], "HY");
    let (m, _) = pintar(&con("all-classes", "normal"), &foto);
    assert_eq!(filas(&m).len(), 12);
    assert_eq!(m["contexto"], "HY · LMP2 · LMGT3");
    // El primero de otra clase se rotula con ella; el del jugador, «Líder».
    let gaps = campo(&m, "gap");
    assert_eq!((gaps[0], gaps[4], gaps[8]), ("Líder", "1º LMP2", "1º GT3"));
    let (m, hoja) = pintar(&con("all-classes", "multiclass"), &foto);
    assert_eq!(filas(&m).len(), 15, "una franja por clase");
    assert!(hoja.dice("HYPERCAR") && hoja.dice("LMP2") && hoja.dice("LMGT3"));
    assert_eq!(filas(&m)[0]["sep_detalle"], "4 coches · mejor 3:27.046");
}

#[test]
fn con_mas_clases_de_las_reservadas_nada_se_sale() {
    let mut foto = tres_clases();
    let mut coches = foto.state.cars.clone();
    for (i, c) in coches.iter_mut().enumerate() {
        c.class = Some(Class {
            id: ClassId(i as u32),
            name: format!("Clase {i}"),
        });
    }
    foto.state.cars = coches;
    for base in [vantare(), eficiencia()] {
        for pedidas in [3, 8, 12] {
            let ajustes = Settings {
                row_count: pedidas,
                class_scope: "all-classes".into(),
                classification_mode: "multiclass".into(),
                ..base.clone()
            };
            let mut w = nuevo(&ajustes);
            let m = w.modelo(&foto, momento(0.0));
            assert_ne!(filas(&m).len(), 0);
            let abajo = lote(&w, &m)
                .operaciones
                .iter()
                .filter_map(|op| match op {
                    Operacion::Colocar { rect, .. } => Some(rect.y + rect.alto),
                    _ => None,
                })
                .fold(0.0_f32, f32::max);
            assert!(abajo <= w.tamano().1 + 0.5, "{abajo} en {:?}", w.tamano());
        }
    }
}

#[test]
fn columnas_en_su_orden_ocultas_repetidas_y_ninguna() {
    let foto = carrera();
    let (_, hoja) = pintar(
        &Settings {
            columns: columnas(&["gap", "driverName", "lastLap", "driverNumber"]),
            ..vantare()
        },
        &foto,
    );
    let xs = ["Líder", "A. Lotterer", "3:28.412", "#6"].map(|t| hoja.x(t));
    assert!(xs.windows(2).all(|x| x[0] < x[1]), "en su orden: {xs:?}");
    assert!(hoja.dice("DORSAL") && hoja.dice("ÚLTIMA"), "con rótulos");

    // Ocultas: no salen ni dejan sitio. El piloto se ve aunque se apague.
    let mut ocultas = columnas(&["driverName", "gap", "lastLap"]).expect("columnas");
    for c in &mut ocultas {
        c.enabled = false;
    }
    let ajustes = Settings {
        columns: Some(ocultas),
        ..vantare()
    };
    let (m, hoja) = pintar(&ajustes, &foto);
    assert!(hoja.dice("A. Lotterer") && !hoja.dice("Líder"));
    assert!(campo(&m, "gap").iter().all(|g| g.is_empty()));

    // Repetidas (y `carNumber`, el nombre antiguo): una vez cada una.
    let repetidas = [
        "driverNumber",
        "carNumber",
        "driverName",
        "driverName",
        "gap",
        "gap",
    ];
    let (m, hoja) = pintar(
        &Settings {
            columns: columnas(&repetidas),
            ..vantare()
        },
        &foto,
    );
    let veces = |t: &str| hoja.palabras().iter().filter(|p| **p == t).count();
    assert_eq!(
        (veces("#6"), veces("A. Lotterer"), veces("Líder")),
        (1, 1, 1)
    );
    assert_eq!(filas(&m).len(), 7);

    // Ninguna y desconocidas: el piloto y su puesto.
    for lista in [Some(Vec::new()), columnas(&["no-existe"])] {
        let ajustes = Settings {
            columns: lista,
            ..vantare()
        };
        let (_, hoja) = pintar(&ajustes, &foto);
        assert!(hoja.dice("A. Lotterer") && hoja.dice("1") && !hoja.dice("Líder"));
    }
}

#[test]
fn cada_columna_ensena_su_dato() {
    let foto = tres_clases();
    let sale = |metrica: &str, texto: &str| {
        let ajustes = Settings {
            columns: columnas(&["driverName", metrica]),
            ..vantare()
        };
        let (_, hoja) = pintar(&ajustes, &foto);
        assert!(hoja.dice(texto), "{metrica}: {:?}", hoja.palabras());
    };
    sale("positionsGained", "▲1");
    sale("driverNumber", "#6");
    sale("tireCompound", "LL");
    sale("tireCompound", "B");
    sale("pit", "1 P");
    sale("currentLap", "13");
    sale("lastLap", "3:28.412");
    sale("bestLap", "3:27.046");
    sale("interval", "Líder");
    sale("gap", "+1.284");
    sale("vehicle", " · Porsche #6");
    // Sectores: barras, o cifras con la mejor vuelta y sin la última.
    let con = |c: &[&str]| {
        pintar(
            &Settings {
                columns: columnas(c),
                ..vantare()
            },
            &foto,
        )
    };
    let (m, hoja) = con(&["driverName", "sectors"]);
    assert!(hoja.dice("SECT.") && !hoja.dice("S1"));
    assert!(
        filas(&m)
            .iter()
            .any(|f| f["m1"] != "ninguna" && f["m1"] != "pendiente")
    );
    let (m, hoja) = con(&["driverName", "sectors", "bestLap"]);
    assert!(hoja.dice("S1") && !hoja.dice("SECT."));
    assert!(campo(&m, "s1").iter().all(|s| !s.is_empty()));
    let (_, hoja) = con(&["driverName", "sectors", "bestLap", "lastLap"]);
    assert!(hoja.dice("SECT."), "con la última vuelven las barras");
}

#[test]
fn ancho_y_formato_del_piloto() {
    let mut foto = carrera();
    foto.state.cars[0].driver.name = "Nombre Inventado Largo (ESP)".into();
    let con = |ancho: &str, modo: &str, letras: Option<usize>| {
        let mut c = vantare_template("standard");
        let piloto = c
            .iter_mut()
            .find(|c| c.metric_id == "driverName")
            .expect("piloto");
        piloto.width_preset = ancho.into();
        piloto.format.mode = modo.into();
        piloto.format.max_chars = letras;
        Settings {
            columns: Some(c),
            ..vantare()
        }
    };
    let anchos = ["xs", "sm", "auto", "lg"].map(|a| nuevo(&con(a, "", None)).tamano().0);
    assert!(anchos.windows(2).all(|a| a[0] < a[1]), "{anchos:?}");
    for (modo, letras, sale) in [
        ("full", None, "Nombre Inventado Largo (ESP)"),
        ("initial", None, "N. Inventado Largo"),
        ("surname", None, "Inventado Largo"),
        ("truncate", Some(8), "Nombre …"),
        ("truncate", Some(0), "…"),
        ("no-existe", None, "Nombre Inventado Largo (ESP)"),
    ] {
        let (m, _) = pintar(&con("md", modo, letras), &foto);
        assert_eq!(filas(&m)[0]["piloto"], sale, "{modo}");
        // Eficiencia lo escribe en mayúsculas.
        let mut de_eficiencia = con("md", modo, letras);
        de_eficiencia.design_system = Look::Eficiencia;
        let (m, _) = pintar(&de_eficiencia, &foto);
        assert_eq!(filas(&m)[0]["piloto"], sale.to_uppercase(), "{modo}");
    }
    // Con el piloto ancho, el coche entero.
    let (m, _) = pintar(&con("lg", "", None), &foto);
    assert_eq!(filas(&m)[0]["detalle"], " · Porsche 963 #6");
}

#[test]
fn tono_acento_y_marca() {
    let receta = |s: &Settings| Ajustes::de(s, Preferences::default()).diseno(1.0);
    let base = receta(&vantare());
    for otro in [
        Settings {
            style: Tone::Neutro,
            ..vantare()
        },
        Settings {
            accent: Accent::Green,
            ..vantare()
        },
    ] {
        let otra = receta(&otro);
        assert!(otra.sistema != base.sistema, "cambian los colores");
    }
    let foto = carrera();
    for (marca, sale) in [(None, false), (Some(false), false), (Some(true), true)] {
        let ajustes = Settings {
            brand_visible: marca,
            ..vantare()
        };
        assert_eq!(pintar(&ajustes, &foto).1.dice("VANTARE"), sale, "{marca:?}");
    }
}

#[test]
fn cada_sesion_con_sus_columnas_en_la_misma_receta() {
    let ajustes = Settings {
        columns: columnas(&["driverNumber", "driverName", "gap", "lastLap", "pit"]),
        practice_columns: columnas(&[
            "driverName",
            "vehicle",
            "bestLap",
            "sectors",
            "tireCompound",
        ]),
        qualifying_columns: columnas(&["bestLap", "driverName", "interval"]),
        ..vantare()
    };
    let sesiones = [
        (SessionKind::Race, &ajustes.columns),
        (SessionKind::Practice, &ajustes.practice_columns),
        (SessionKind::Qualifying, &ajustes.qualifying_columns),
    ];
    for aspecto in [Look::Vantare, Look::Eficiencia] {
        let mut w = nuevo(&Settings {
            design_system: aspecto,
            ..ajustes.clone()
        });
        assert_eq!(w.ajustes.paginas.len(), 3);
        for (tipo, columnas) in &sesiones {
            let foto = en_sesion(tres_clases(), tipo.clone());
            // Lo mismo que un widget que solo tuviera esas columnas.
            let solo = Settings {
                design_system: aspecto,
                columns: (*columnas).clone(),
                ..vantare()
            };
            let mut suyo = nuevo(&solo);
            let (a, b) = (
                w.modelo(&foto, momento(0.0)),
                suyo.modelo(&foto, momento(0.0)),
            );
            let (junto, aparte) = (visible(&lote(&w, &a)), visible(&lote(&suyo, &b)));
            let solo_en = |a: &[String], b: &[String]| -> Vec<String> {
                a.iter().filter(|x| !b.contains(x)).cloned().collect()
            };
            assert_eq!(
                (solo_en(&junto, &aparte), solo_en(&aparte, &junto)),
                (Vec::new(), Vec::new()),
                "{aspecto:?} {tipo:?}"
            );
        }
        // Sin dato de sesión se sigue con la última conocida.
        w.modelo(&en_sesion(carrera(), SessionKind::Practice), momento(0.0));
        let mut sin = carrera();
        sin.state.session.kind = Quality::Unavailable;
        let practica = w
            .ajustes
            .pagina(vantare_domain::widget_session::Session::Practice);
        let m = w.modelo(&sin, momento(0.1));
        assert_eq!(m["pagina"], super::paginas::NOMBRES[practica]);
    }
    // Iguales o heredadas: una sola página.
    let heredadas = Settings {
        practice_columns: None,
        qualifying_columns: None,
        ..ajustes
    };
    assert_eq!(nuevo(&heredadas).ajustes.paginas.len(), 1);
}

/// Los textos y fondos que se ven, con su sitio, para comparar dos recetas.
fn visible(lote: &Lote) -> Vec<String> {
    let hoja = Hoja::de(lote);
    let caja = |r: &Rect| format!("{:.1} {:.1} {:.1} {:.1}", r.x, r.y, r.ancho, r.alto);
    let mut todo: Vec<String> = hoja
        .textos
        .iter()
        .map(|(t, r, letra)| format!("{t} · {} · {letra}", caja(r)))
        .chain(
            hoja.fondos
                .iter()
                .filter(|(_, c)| c[3] > 0)
                .map(|(r, c)| format!("{c:?} · {}", caja(r))),
        )
        .collect();
    todo.sort();
    todo
}

#[test]
fn ajustes_antiguos() {
    // Versión 0: el modo decidía las clases.
    for (modo, alcance) in [("multiclass", "all-classes"), ("normal", "player-class")] {
        let viejo: Settings = serde_json::from_value(json!({
            "contentVersion": 0, "designSystem": "vantare", "classificationMode": modo,
            "classScope": "all-classes",
        }))
        .expect("ajustes");
        let nuevos = Settings {
            classification_mode: modo.into(),
            class_scope: alcance.into(),
            ..vantare()
        };
        let foto = tres_clases();
        assert_eq!(pintar(&viejo, &foto).0, pintar(&nuevos, &foto).0, "{modo}");
    }
    // Valores que ya no existen y claves sin efecto.
    let raro: Settings = serde_json::from_value(json!({
        "classScope": "otra", "classificationMode": "otro", "templateId": "otra",
        "windowAround": 5, "rowCount": 20, "headerFirst": "rain", "headerSecond": "wetness",
        "designSystem": "vantare", "contentVersion": 1,
    }))
    .expect("ajustes");
    assert_eq!(
        pintar(&raro, &carrera()).0,
        pintar(&vantare(), &carrera()).0
    );
}

// --- Eficiencia, opción por opción ------------------------------------------

#[test]
fn eficiencia_ventana_alrededor_del_jugador() {
    let mut foto = tres_clases();
    foto.state.player.as_mut().expect("jugador").car = foto.state.cars[8].id;
    let puestos = |ventana: bool, alrededor: usize| {
        let ajustes = Settings {
            player_window: ventana,
            window_around: alrededor,
            class_scope: "all-classes".into(),
            ..eficiencia()
        };
        campo(&pintar(&ajustes, &foto).0, "posicion").join(" ")
    };
    assert_eq!(puestos(true, 0), "1 2 3 9");
    assert_eq!(puestos(true, 2), "1 2 3 8 9 10");
    assert_eq!(puestos(true, 4), "1 2 3 7 8 9 10 11");
    assert_eq!(
        puestos(true, 5),
        puestos(true, 4),
        "un valor raro es cuatro"
    );
    assert_eq!(puestos(false, 2).split(' ').count(), 12);
}

#[test]
fn eficiencia_cabecera_marca_y_pie() {
    let foto = carrera();
    let alto = |s: &Settings| nuevo(s).tamano().1;
    let entero = eficiencia();
    assert_eq!(nuevo(&entero).tamano(), (440.0, 664.0 + 22.0));
    let (_, hoja) = pintar(&entero, &foto);
    assert!(hoja.dice("VANTARE") && hoja.dice("CARRERA") && hoja.dice("PISTA"));

    let sin_cabecera = Settings {
        show_session_header: false,
        ..eficiencia()
    };
    let (_, hoja) = pintar(&sin_cabecera, &foto);
    assert!(!hoja.dice("VANTARE") && !hoja.dice("CARRERA") && hoja.dice("PILOTO"));
    assert_eq!(alto(&sin_cabecera), alto(&entero) - 14.0);
    // La marca sin cabecera lleva su propia banda; `showBrand` es la clave vieja.
    for marca in [
        Settings {
            brand_visible: Some(true),
            ..sin_cabecera.clone()
        },
        Settings {
            show_brand: true,
            ..sin_cabecera.clone()
        },
    ] {
        assert!(pintar(&marca, &foto).1.dice("VANTARE"));
        assert_eq!(alto(&marca), alto(&sin_cabecera) + 22.0);
    }
    let sin_marca = Settings {
        brand_visible: Some(false),
        ..eficiencia()
    };
    let (_, hoja) = pintar(&sin_marca, &foto);
    assert!(!hoja.dice("VANTARE") && hoja.dice("CARRERA"));

    let sin_pie = Settings {
        show_session_footer: false,
        ..eficiencia()
    };
    assert!(!pintar(&sin_pie, &foto).1.dice("PISTA"));
    assert_eq!(alto(&sin_pie), alto(&entero) - 22.0);
}

#[test]
fn eficiencia_datos_del_pie() {
    let foto = carrera();
    let con = |uno: &str, otro: &str| {
        let ajustes = Settings {
            footer_first: uno.into(),
            footer_second: otro.into(),
            ..eficiencia()
        };
        pintar(&ajustes, &foto).1
    };
    let hoja = con("track", "estimatedLaps");
    assert!(hoja.dice("Le Mans") && hoja.dice("25"));
    assert!(hoja.x("PISTA") < hoja.x("V. REST. EST.") || hoja.dice("V. REST. EST."));
    let hoja = con("none", "none");
    assert!(!hoja.dice("PISTA") && !hoja.dice("V. REST. EST."));
    for (id, rotulo, valor) in [
        ("trackTemperature", "PISTA", "31°C"),
        ("airTemperature", "AIRE", "21°C"),
        ("totalLaps", "V. TOTALES", "38"),
        ("remaining", "RESTANTE", "05:42:18"),
        ("rain", "LLUVIA", "0%"),
        ("wetness", "HÚMEDO", "0%"),
    ] {
        let hoja = con("none", id);
        assert!(
            hoja.dice(rotulo) && hoja.dice(valor),
            "{id}: {:?}",
            hoja.palabras()
        );
    }
}

#[test]
fn eficiencia_celdas_propias_del_pie() {
    let foto = carrera();
    let todas = vantare_domain::widget_settings::FOOTER_KEYS;
    for cuantas in 0..=todas.len() {
        let mut elegidas: Vec<String> = todas[..cuantas].iter().map(|c| (*c).into()).collect();
        for _ in 0..2 {
            for metricas in [None, columnas(&["driverName", "gap"])] {
                let ajustes = Settings {
                    footer_slots: Some(elegidas.clone()),
                    columns: metricas,
                    ..eficiencia()
                };
                let ancho = nuevo(&ajustes).tamano().0;
                let (m, _) = pintar(&ajustes, &foto);
                let puestas: Vec<usize> = (0..9).filter(|n| m[format!("c{n}_e")] != "").collect();
                assert_eq!(puestas.len(), cuantas);
                for n in puestas {
                    let x = m[format!("c{n}_x")].as_f64().expect("x") as f32;
                    assert!(x >= 0.0 && x < ancho - 20.0, "{n} de {cuantas} en {x}");
                }
            }
            elegidas.reverse();
        }
    }
    let repetidas = Settings {
        footer_slots: Some(vec!["gap".into(), "gap".into(), "no-existe".into()]),
        ..eficiencia()
    };
    let (m, hoja) = pintar(&repetidas, &foto);
    assert_eq!(
        (&m["c0_e"], &m["c1_e"]),
        (&json!("AL LÍDER"), &json!("AL LÍDER"))
    );
    assert!(hoja.dice("—"), "la desconocida, sin dato");
}

#[test]
fn eficiencia_columnas_formato_alineacion_y_plantilla() {
    let foto = carrera();
    let con = |c: Option<Vec<ColumnSetting>>| Settings {
        columns: c,
        ..eficiencia()
    };
    let (_, hoja) = pintar(
        &con(columnas(&[
            "lastLap",
            "gap",
            "driverName",
            "class",
            "currentLap",
            "interval",
        ])),
        &foto,
    );
    let xs = ["3:28.412", "I. ALBALÁ", "Hypercar", "13"].map(|t| hoja.x(t));
    assert!(xs.windows(2).all(|x| x[0] < x[1]), "{xs:?}");
    assert!(hoja.dice("CLASE") && hoja.dice("VUELTA") && hoja.dice("INTERVALO"));
    // Ninguna: el panel mínimo, sin caerse.
    let vacias = con(Some(Vec::new()));
    assert_eq!(nuevo(&vacias).tamano().0, 238.0);
    pintar(&vacias, &foto);
    // Boxes: el carril de la derecha.
    let boxes = con(columnas(&["driverName", "bestLap", "pit"]));
    assert_eq!(
        nuevo(&boxes).tamano().0,
        nuevo(&con(columnas(&["driverName", "bestLap"]))).tamano().0 + 34.0
    );
    let (m, _) = pintar(&boxes, &foto);
    assert_eq!(
        filas(&m).iter().filter(|f| f["en_boxes"] == true).count(),
        1
    );

    // Decimales y tiempo corto.
    for (decimales, corto, sale) in [
        (None, false, "3:28.412"),
        (Some(1), false, "3:28.4"),
        (Some(0), false, "3:28"),
        (Some(9), false, "3:28.412"),
        (None, true, "28.412"),
    ] {
        for metrica in ["lastLap", "bestLap"] {
            let mut c = columnas(&["driverName", metrica]).expect("columnas");
            c[1].format.decimals = decimales;
            c[1].format.display = corto.then(|| "compact".into());
            let (m, _) = pintar(&con(Some(c)), &foto);
            let dato = if metrica == "lastLap" {
                "ultima"
            } else {
                "mejor"
            };
            let esperado = sale
                .replace("28.412", "27.046")
                .replace("28.4", "27.0")
                .replace("3:28", "3:27");
            let esperado = if metrica == "lastLap" {
                sale
            } else {
                &esperado
            };
            assert_eq!(
                filas(&m)[0][dato],
                esperado,
                "{metrica} {decimales:?} {corto}"
            );
        }
    }
    // Alineación: el mismo dato, cada vez más a la derecha en su celda.
    let borde = |lado: Option<&str>| {
        let mut c = columnas(&["driverName", "lastLap"]).expect("columnas");
        c[1].style.align = lado.map(Into::into);
        serde_json::from_str::<Value>(
            &Ajustes::de(&con(Some(c)), Preferences::default())
                .diseno(1.0)
                .receta,
        )
        .expect("receta")
        .to_string()
    };
    assert_eq!(borde(None), borde(Some("right")));
    assert_eq!(borde(None), borde(Some("no-existe")));
    assert!(borde(Some("left")) != borde(Some("center")) && borde(Some("left")) != borde(None));

    // Retransmisión: cabecera de 46 y rótulos sueltos de 24.
    let tele = Settings {
        template_id: "broadcast".into(),
        ..eficiencia()
    };
    let (_, hoja) = pintar(&tele, &foto);
    assert!(hoja.dice("PILOTO") && hoja.dice("POS"));
    assert_eq!(
        nuevo(&tele).tamano(),
        (460.0, 46.0 + 24.0 + 600.0 + 22.0 + 22.0)
    );
}

#[test]
fn eficiencia_clases_y_multiclase() {
    let foto = tres_clases();
    let con = |alcance: &str, modo: &str| Settings {
        class_scope: alcance.into(),
        classification_mode: modo.into(),
        ..eficiencia()
    };
    assert_eq!(
        filas(&pintar(&con("player-class", "normal"), &foto).0).len(),
        4
    );
    assert_eq!(
        filas(&pintar(&con("all-classes", "normal"), &foto).0).len(),
        12
    );
    let (m, hoja) = pintar(&con("all-classes", "multiclass"), &foto);
    assert_eq!((filas(&m).len(), &m["franjas"]), (15, &json!("f3")));
    assert!(hoja.dice("LMGT3"));
    assert_eq!(
        campo(&m, "posicion")[6],
        "1",
        "el puesto, dentro de su clase"
    );
}

// --- Datos raros --------------------------------------------------------------

#[test]
fn fuera_de_carrera_manda_la_mejor_vuelta() {
    let mut foto = en_sesion(carrera(), SessionKind::Qualifying);
    foto.state.cars[3].best_lap_s = Quality::Unavailable;
    let con_mejor = Settings {
        columns: columnas(&["driverName", "pit", "bestLap", "gap"]),
        ..vantare()
    };
    let (m, hoja) = pintar(&con_mejor, &foto);
    assert!(
        hoja.dice("Pole") && hoja.dice("+0.858"),
        "{:?}",
        hoja.palabras()
    );
    assert_eq!(filas(&m)[3]["gap"], "—");
    assert_eq!(filas(&m)[3]["sin_vuelta"], true);
    assert_eq!(
        (&m["rotulo_gap"], &m["rotulo_boxes"]),
        (&json!("AL MEJOR"), &json!("ESTADO"))
    );
    assert_eq!(m["pie_texto"], "Pole ");
    // Sin columna de mejor vuelta, el primero enseña su tiempo.
    let (m, _) = pintar(&vantare(), &foto);
    assert_eq!(filas(&m)[0]["gap"], "3:27.046");
}

#[test]
fn textos_enormes_y_coches_repetidos_no_congelan_la_tabla() {
    let mut foto = tres_clases();
    let largo = "Ñ".repeat(400);
    for c in &mut foto.state.cars {
        c.driver.name.clone_from(&largo);
        c.number.clone_from(&largo);
        c.vehicle.clone_from(&largo);
        c.position = Quality::Reliable(4_000_000_000);
        c.laps = Quality::Reliable(u32::MAX);
        c.best_lap_s = Quality::Reliable(f64::INFINITY);
        c.last_lap_s = Quality::Reliable(-3.0);
        c.gap_class_leader = Quality::Reliable(Gap::Time { seconds: f64::NAN });
        c.in_pits = Quality::Reliable(true);
    }
    foto.state.cars[0].class = Some(Class {
        id: ClassId(0),
        name: largo.clone(),
    });
    let repetido = foto.state.cars[1].clone();
    foto.state.cars.push(repetido);
    foto.state.session.track_name = Quality::Reliable(largo.clone());
    foto.state.session.kind = Quality::Reliable(SessionKind::Other(largo));
    let completa = [
        "positionsGained",
        "driverNumber",
        "driverName",
        "vehicle",
        "tireCompound",
        "pit",
        "currentLap",
        "sectors",
        "lastLap",
        "bestLap",
        "interval",
        "gap",
        "class",
    ];
    for base in [vantare(), eficiencia()] {
        for modo in ["normal", "multiclass"] {
            let ajustes = Settings {
                columns: columnas(&completa),
                class_scope: "all-classes".into(),
                classification_mode: modo.into(),
                ..base.clone()
            };
            pintar(&ajustes, &foto);
        }
    }
}

#[test]
fn sin_fuente_y_con_otro_aviso() {
    for ajustes in [vantare(), eficiencia()] {
        let (m, _) = pintar(&ajustes, &Snapshot::default());
        assert_eq!(filas(&m).len(), 0);
        let w = nuevo(&ajustes);
        let hoja = Hoja::de(&lote(&w, &w.sin_datos("Entra en Vantare para verlo")));
        assert!(hoja.dice("Entra en Vantare para verlo"));
    }
    let mut w = nuevo(&vantare());
    let ingles = Preferences {
        language: Language::En,
        ..Preferences::default()
    };
    w.ajustar(&Todos::Standings(vantare()), ingles);
    let hoja = Hoja::de(&lote(&w, &w.sin_datos("Waiting for the simulator")));
    assert!(hoja.dice("WAITING FOR THE SIMULATOR") && hoja.dice("STANDINGS"));
}

// --- Lo que se recuerda -----------------------------------------------------

fn cambiar(foto: &Snapshot, cambio: impl Fn(&mut Vec<Car>)) -> Snapshot {
    let mut otra = foto.clone();
    otra.sequence += 1;
    cambio(&mut otra.state.cars);
    otra
}

fn intercambiar(coches: &mut [Car], a: usize, b: usize) {
    let (p, q) = (coches[a].position, coches[a].class_position);
    (coches[a].position, coches[a].class_position) = (coches[b].position, coches[b].class_position);
    (coches[b].position, coches[b].class_position) = (p, q);
}

type Cambio = Box<dyn Fn(&mut Vec<Car>)>;

#[test]
fn destellos_de_vantare() {
    let antes = carrera();
    let id = |i: usize| antes.state.cars[i].id.0.to_string();
    let resalte = |m: &Value, id: &str| {
        filas(m).into_iter().find(|f| f["id"] == id).expect("fila")["resalte"]
            .as_str()
            .expect("texto")
            .to_owned()
    };
    let casos: [(&str, usize, Cambio); 5] = [
        ("gana", 4, Box::new(|c| intercambiar(c, 3, 4))),
        ("pierde", 3, Box::new(|c| intercambiar(c, 3, 4))),
        ("lidera", 1, Box::new(|c| intercambiar(c, 0, 1))),
        (
            "boxes",
            4,
            Box::new(|c| c[4].in_pits = Quality::Reliable(true)),
        ),
        (
            "mejor",
            4,
            Box::new(|c| c[4].best_lap_s = Quality::Reliable(200.0)),
        ),
    ];
    for (sale, quien, cambio) in casos {
        let despues = cambiar(&antes, cambio);
        let mut w = nuevo(&vantare());
        let m = w.modelo(&antes, momento(0.0));
        assert!(
            filas(&m)
                .iter()
                .all(|f| ["ninguno", "jugador"].contains(&f["resalte"].as_str().expect("texto")))
        );
        assert!(!w.activo(), "la primera foto no destella");
        let m = w.modelo(&despues, momento(1.0));
        assert_eq!(resalte(&m, &id(quien)), sale);
        assert!(w.activo());
        let m = w.modelo(&despues, momento(1.8));
        assert!(resalte(&m, &id(quien)) != sale && !w.activo(), "caduca");

        // Movimiento reducido, otra sesión y pausa: nada.
        let mut w = nuevo(&vantare());
        w.modelo(&antes, momento(0.0));
        let reducido = Momento {
            reducido: true,
            ..momento(1.0)
        };
        assert_ne!(resalte(&w.modelo(&despues, reducido), &id(quien)), sale);
        let mut w = nuevo(&vantare());
        w.modelo(&antes, momento(0.0));
        let mut otra = despues.clone();
        otra.epoch += 1;
        assert_ne!(resalte(&w.modelo(&otra, momento(1.0)), &id(quien)), sale);
    }
}

#[test]
fn avisos_y_duelo_de_eficiencia() {
    let ajustes = Settings {
        columns: columnas(&["position", "driverName", "gap", "bestLap", "pit"]),
        ..eficiencia()
    };
    let antes = carrera();
    let fila = |m: &Value, i: usize| {
        let id = antes.state.cars[i].id.0.to_string();
        filas(m)
            .into_iter()
            .find(|f| f["id"] == id)
            .expect("fila")
            .clone()
    };
    let mut w = nuevo(&ajustes);
    w.modelo(&antes, momento(0.0));
    let despues = cambiar(&antes, |c| {
        intercambiar(c, 3, 4);
        c[1].best_lap_s = Quality::Reliable(206.0);
        c[5].best_lap_s = Quality::Reliable(207.5);
    });
    let m = w.modelo(&despues, momento(1.0));
    assert_eq!(
        (&fila(&m, 4)["aviso"], &fila(&m, 4)["destello"]),
        (&json!("+1"), &json!("gana"))
    );
    assert_eq!(fila(&m, 1)["barrido"], "sesion");
    assert_eq!(fila(&m, 1)["mejor_sesion"], true);
    // Solo tres a la vez, y mandan los más importantes.
    let con_aviso = (0..7)
        .filter(|i| fila(&m, *i)["aviso"] != "" || fila(&m, *i)["barrido"] != "ninguno")
        .count();
    assert_eq!(con_aviso, 3);
    let m = w.modelo(&despues, momento(1.8));
    assert_eq!(
        (&fila(&m, 4)["aviso_visible"], &fila(&m, 1)["barrido"]),
        (&json!(false), &json!("ninguno"))
    );
    w.modelo(&despues, momento(2.5));
    assert!(!w.activo());

    // Duelo: a menos de 0,8 s empieza; hasta 1,2 aguanta; en boxes, no hay.
    let con_gap = |segundos: f64, boxes: bool| {
        cambiar(&antes, |c| {
            c[1].gap_class_leader = Quality::Reliable(Gap::Time { seconds: segundos });
            c[1].in_pits = Quality::Reliable(boxes);
            for (i, c) in c.iter_mut().enumerate().skip(2) {
                c.gap_class_leader = Quality::Reliable(Gap::Time {
                    seconds: 10.0 * i as f64,
                });
            }
        })
    };
    let mut w = nuevo(&ajustes);
    let mut duelo = |f: &Snapshot, t: f64| {
        let m = w.modelo(f, momento(t));
        (fila(&m, 0)["duelo"] == true, fila(&m, 1)["duelo"] == true)
    };
    duelo(&con_gap(1.0, false), 0.0);
    assert_eq!(duelo(&con_gap(1.0, false), 1.0), (false, false));
    assert_eq!(duelo(&con_gap(0.7, false), 2.0), (true, true));
    assert_eq!(duelo(&con_gap(1.1, false), 3.0), (true, true));
    assert_eq!(duelo(&con_gap(1.3, false), 4.0), (false, false));
    assert_eq!(duelo(&con_gap(0.5, true), 5.0), (false, false));
}

#[test]
fn la_pausa_congela_la_tabla_y_sigue_a_los_ajustes() {
    for base in [vantare(), eficiencia()] {
        let foto = carrera();
        let mut pausa = foto.clone();
        pausa.state.source_state = SourceState::Paused;
        pausa.state.cars.clear();
        let mut w = nuevo(&base);
        let viva = w.modelo(&foto, momento(0.0));
        let mut quieta = w.modelo(&pausa, momento(0.1));
        assert_eq!(
            (&quieta["pausa"], &quieta["pausa_texto"]),
            (&json!(true), &json!("EN PAUSA"))
        );
        (quieta["pausa"], quieta["pausa_texto"]) = (json!(false), json!(""));
        assert_eq!(quieta, viva, "lo mismo que en marcha");
        let menos = Settings {
            row_count: 2,
            ..base
        };
        w.ajustar(&Todos::Standings(menos), Preferences::default());
        assert_eq!(filas(&w.modelo(&pausa, momento(0.2))).len(), 2);
    }
}

// --- Lo que tarda y las fotos ------------------------------------------------

/// Modelo y escena con 104 coches de cuatro clases, con todas las diferencias
/// cambiando en cada foto.
#[test]
fn cien_coches_a_tiempo() {
    let mut foto = tres_clases();
    let base = foto.state.cars.clone();
    foto.state.cars = (0..104_u32)
        .map(|i| {
            let mut c = base[i as usize % base.len()].clone();
            if i as usize >= base.len() {
                c.id = CarId(5000 + i);
            }
            c.position = Quality::Reliable(i + 1);
            c
        })
        .collect();
    for (nombre, base) in [("Vantare", vantare()), ("Eficiencia", eficiencia())] {
        for (filas, alcance) in [(20, "player-class"), (30, "all-classes")] {
            let ajustes = Settings {
                row_count: filas,
                class_scope: alcance.into(),
                ..base.clone()
            };
            exigir_tope(&format!("{nombre}, {filas} filas"), (0.5, 2.0), || {
                let mut w = nuevo(&ajustes);
                let mut escena = Escena::nueva(w.receta(1.0).expect("receta").receta);
                let mut ms = Vec::new();
                for paso in 0..400_u32 {
                    foto.sequence += 1;
                    for (i, c) in foto.state.cars.iter_mut().enumerate() {
                        let gap = |cada: f64| {
                            let seconds = i as f64 * cada + f64::from(paso) * 0.0137;
                            Quality::Reliable(Gap::Time { seconds })
                        };
                        (c.gap_leader, c.gap_class_leader) = (gap(1.3), gap(1.1));
                        (c.gap_ahead, c.gap_class_ahead) = (gap(0.01), gap(0.02));
                    }
                    let t = f64::from(paso) * 0.25;
                    // Como la entrega el anfitrión: compartida.
                    let compartida = Arc::new(foto.clone());
                    let reloj = Instant::now();
                    let m = w.modelo(&compartida, momento(t));
                    let lote = con_letra(|texto| escena.actualizar(&m, Instante(t), texto))
                        .expect("escena");
                    ms.push(reloj.elapsed().as_secs_f64() * 1000.0);
                    assert!(!lote.operaciones.is_empty(), "no cambia nada que se vea");
                }
                // Las primeras crean las capas y las letras.
                ms.split_off(50)
            });
        }
    }
}

/// Con la misma petición que `referencia_en_png`, deja en `opciones` cómo quedan
/// los demás ajustes, para mirarlos: no hay foto del widget actual con ellos.
#[test]
#[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
fn opciones_como_referencia_en_png() {
    let Ok(pedido) = std::env::var("VANTARE_FOTOS_WIDGET") else {
        return;
    };
    let Some(carpeta) = pedido.splitn(3, '=').nth(2) else {
        return;
    };
    let carpeta = Path::new(carpeta).join("opciones");
    std::fs::create_dir_all(&carpeta).expect("carpeta");
    let lienzo = CapturaSoftware::nueva(Fuentes::Paquete).expect("WARP");
    let ampliada = Some(vantare_template("expanded"));
    let multiclase = |s: Settings| Settings {
        class_scope: "all-classes".into(),
        classification_mode: "multiclass".into(),
        ..s
    };
    let columnas_efi = columnas(&[
        "position",
        "carNumber",
        "driverName",
        "class",
        "gap",
        "interval",
        "currentLap",
        "bestLap",
        "pit",
    ]);
    let nueve: Vec<String> = vantare_domain::widget_settings::FOOTER_KEYS
        .iter()
        .map(|s| (*s).into())
        .collect();
    let casos: Vec<(&str, Settings, Snapshot)> = vec![
        (
            "vantare-ampliada",
            Settings {
                columns: ampliada.clone(),
                brand_visible: Some(true),
                row_count: 12,
                class_scope: "all-classes".into(),
                ..vantare()
            },
            tres_clases(),
        ),
        (
            "vantare-compacta",
            Settings {
                columns: Some(vantare_template("compact")),
                row_count: 8,
                ..vantare()
            },
            carrera(),
        ),
        (
            "vantare-multiclase",
            multiclase(Settings {
                columns: ampliada,
                row_count: 12,
                ..vantare()
            }),
            tres_clases(),
        ),
        (
            "vantare-clasificacion",
            Settings {
                columns: columnas(&["driverNumber", "driverName", "bestLap", "gap", "sectors"]),
                row_count: 8,
                style: Tone::Neutro,
                accent: Accent::Amber,
                brand_visible: Some(true),
                ..vantare()
            },
            en_sesion(carrera(), SessionKind::Qualifying),
        ),
        (
            "vantare-practica",
            Settings {
                columns: columnas(&[
                    "driverName",
                    "vehicle",
                    "pit",
                    "currentLap",
                    "bestLap",
                    "gap",
                ]),
                row_count: 8,
                ..vantare()
            },
            en_sesion(carrera(), SessionKind::Practice),
        ),
        (
            "eficiencia-completa",
            Settings {
                columns: columnas_efi.clone(),
                row_count: 8,
                ..eficiencia()
            },
            carrera(),
        ),
        (
            "eficiencia-multiclase",
            multiclase(Settings {
                columns: columnas_efi.clone(),
                row_count: 12,
                ..eficiencia()
            }),
            tres_clases(),
        ),
        (
            "eficiencia-retransmision",
            Settings {
                template_id: "broadcast".into(),
                columns: columnas_efi,
                row_count: 8,
                ..eficiencia()
            },
            carrera(),
        ),
        (
            "eficiencia-sin-cabecera",
            Settings {
                show_session_header: false,
                show_brand: true,
                row_count: 8,
                footer_slots: Some(nueve[..4].to_vec()),
                ..eficiencia()
            },
            carrera(),
        ),
        (
            "eficiencia-sin-marca",
            Settings {
                brand_visible: Some(false),
                row_count: 8,
                footer_slots: Some(nueve),
                ..eficiencia()
            },
            carrera(),
        ),
        (
            "eficiencia-pie",
            Settings {
                row_count: 8,
                footer_first: "remaining".into(),
                footer_second: "trackTemperature".into(),
                ..eficiencia()
            },
            carrera(),
        ),
        (
            "eficiencia-estrecha",
            Settings {
                columns: columnas(&["driverName", "gap"]),
                row_count: 5,
                footer_slots: Some(vec![
                    "time".into(),
                    "bestLap".into(),
                    "lastLap".into(),
                    "wind".into(),
                ]),
                ..eficiencia()
            },
            carrera(),
        ),
        ("eficiencia-espera", eficiencia(), Snapshot::default()),
        (
            "eficiencia-practica",
            Settings {
                columns: columnas(&["position", "driverNumber", "driverName", "bestLap", "gap"]),
                row_count: 8,
                ..eficiencia()
            },
            en_sesion(carrera(), SessionKind::Practice),
        ),
    ];
    for (nombre, ajustes, foto) in casos {
        for zoom in [1.0, 1.5] {
            let mut w = nuevo(&ajustes);
            let m = w.modelo(
                &foto,
                Momento {
                    zoom,
                    ..momento(0.0)
                },
            );
            let lote = Escena::nueva(w.receta(zoom).expect("receta").receta)
                .actualizar(&m, Instante(0.0), &lienzo.texto)
                .expect("escena");
            let (ancho, alto) = w.tamano();
            let ruta = carpeta.join(format!("{nombre}-{:.0}.png", zoom * 100.0));
            let medida = ((ancho * zoom).ceil() as u32, (alto * zoom).ceil() as u32);
            lienzo
                .capturar(&lote, Instante(30.0), medida, &ruta)
                .expect("captura");
        }
    }
}
