//! Lo propio del Delta: cada ajuste, los datos raros, el movimiento, lo que
//! cambia por foto y lo que tarda. Lo común lo exige `widgets/pruebas.rs`.
use std::path::Path;

use serde_json::Value;
use vantare_domain::format::{Language, Preferences};
use vantare_domain::widget_settings::Settings as Todos;
use vantare_domain::widget_settings::delta::Settings;
use vantare_domain::widget_settings::look::{Accent, Look, Tone};
use vantare_domain::{CarId, Flag, FlagKind, FlagScope, Quality, Snapshot, SourceState};

use super::DEFINICION;
use crate::datos::fuente;
use crate::escena::Escena;
use crate::escena::Medidor;
use crate::escena::capas::{Dibujo, Fuente, Instante, Lote, Operacion, Propiedad};
use crate::plataforma::{CapturaSoftware, Fuentes, Texto};
use crate::widgets::{Momento, Widget, pruebas::exigir_tope};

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

/// Lo mismo con el fondo de la pastilla de la cápsula.
#[test]
fn la_pastilla_mide_su_texto() {
    let t = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    let mide = |texto: &str, tamano: f32| {
        let letra = Fuente {
            familia: "Inter".into(),
            peso: 750,
            tamano,
            interletra: -0.01 * tamano,
            interlinea: 21.0,
            tabulares: true,
            mayusculas: false,
        };
        t.medir(texto, &letra).0
    };
    for (flecha, numero) in [
        ("▼", "+0.214"),
        ("▲", "-1.938"),
        ("", "0.000"),
        ("", "—"),
        ("▼", "+12.567"),
    ] {
        let debe = 40.0 + mide(flecha, 10.0) + mide(numero, 14.0);
        let es = super::eficiencia::ancho_de_pastilla(flecha, numero);
        assert!((es - debe).abs() < 0.05, "{numero}: {es} y mide {debe}");
    }
}

/// Los formatos sin referencia (la captura del actual solo trae la píldora y el
/// instrumento), para mirarlos: `<carpeta>/formatos`.
#[test]
#[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
fn referencia_en_png_de_los_demas_formatos() {
    let Ok(pedido) = std::env::var("VANTARE_FOTOS_WIDGET") else {
        return;
    };
    let Some(carpeta) = pedido
        .strip_prefix("delta=")
        .and_then(|p| p.split_once('='))
    else {
        return;
    };
    let destino = Path::new(carpeta.1).join("formatos");
    std::fs::create_dir_all(&destino).expect("carpeta");
    let lienzo = CapturaSoftware::nueva(Fuentes::Paquete).expect("WARP");
    let ampliado = Settings {
        size: "expanded".into(),
        brand_visible: Some(true),
        ..Settings::default()
    };
    let casos = [
        ("barra", con_tamano("bar"), 1.0),
        ("ampliado", ampliado.clone(), 1.0),
        (
            "ampliado-sin-fondo",
            Settings {
                transparent_background: true,
                style: Tone::Neutro,
                accent: Accent::Amber,
                ..ampliado
            },
            1.0,
        ),
        (
            "pildora-sin-fondo",
            Settings {
                transparent_background: true,
                ..Settings::default()
            },
            1.0,
        ),
        ("capsula", capsula(), 1.0),
        ("instrumento-150", Settings::eficiencia(), 1.5),
    ];
    for (nombre, ajustes, zoom) in casos {
        let mut fotos = escena("delta-vantare");
        fotos.push(pausada(&fotos[0]));
        fotos.extend(escena("delta-vantare-carrera").into_iter().skip(3).take(3));
        let mut w = delta(&ajustes);
        let (ancho, alto) = w.tamano();
        for (i, n) in (0..=fotos.len()).zip(0_u32..) {
            let t = f64::from(n) * 10.0;
            let m = match fotos.get(i) {
                Some(foto) => {
                    let momento = |ahora| Momento {
                        ahora,
                        zoom,
                        reducido: false,
                    };
                    w.modelo(foto, momento(t));
                    w.modelo(foto, momento(t + 0.5))
                }
                None => w.sin_datos("Inicia sesión en Vantare para ver tus overlays"),
            };
            let lote = Escena::nueva(w.receta(zoom).expect("receta").receta)
                .actualizar(&m, Instante(0.0), &lienzo.texto)
                .expect("maquetación");
            let medida = ((ancho * zoom).ceil() as u32, (alto * zoom).ceil() as u32);
            lienzo
                .capturar(
                    &lote,
                    Instante(30.0),
                    medida,
                    &destino.join(format!("{nombre}-{i:02}.png")),
                )
                .expect("captura");
        }
    }
}

fn delta(ajustes: &Settings) -> Box<dyn Widget> {
    widget(&Todos::Delta(ajustes.clone()))
}

fn con_tamano(tamano: &str) -> Settings {
    Settings {
        size: tamano.into(),
        ..Settings::default()
    }
}

fn capsula() -> Settings {
    Settings {
        template_id: "capsule".into(),
        ..Settings::eficiencia()
    }
}

fn pausada(foto: &Snapshot) -> Snapshot {
    let mut foto = foto.clone();
    foto.state.source_state = SourceState::Paused;
    foto
}

/// La foto en marcha con otro delta frente a la mejor vuelta.
fn con_delta(foto: &Snapshot, segundos: f64) -> Snapshot {
    let mut foto = foto.clone();
    foto.state.player.as_mut().expect("jugador").delta_best_s = Quality::Reliable(segundos);
    foto
}

/// Lo que ocupa la barra, a un lado o al otro.
fn largo(m: &Value) -> f64 {
    ["barra_ancho", "barra_gana", "barra_pierde"]
        .iter()
        .filter_map(|k| m[*k].as_f64())
        .sum()
}

/// Lo pintado de primeras, y la receta como texto.
fn pintado(ajustes: &Settings, foto: &Snapshot) -> (Value, Vec<Dibujo>) {
    let texto = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    let mut w = delta(ajustes);
    let m = w.modelo(foto, en(0.0));
    let lote = Escena::nueva(w.receta(1.0).expect("receta").receta)
        .actualizar(&m, Instante(0.0), &texto)
        .expect("escena");
    (m, dibujos(&lote).cloned().collect())
}

fn dibujos(lote: &Lote) -> impl Iterator<Item = &Dibujo> {
    lote.operaciones.iter().flat_map(|op| match op {
        Operacion::Pintar { dibujos, .. } => dibujos.as_slice(),
        _ => &[],
    })
}

fn escritos(dibujos: &[Dibujo]) -> Vec<&str> {
    dibujos
        .iter()
        .filter_map(|d| match d {
            Dibujo::Texto { texto, .. } => Some(texto.as_str()),
            _ => None,
        })
        .collect()
}

// ------------------------------------------------------------------- ajustes

#[test]
fn ajuste_tamano() {
    assert_eq!(delta(&con_tamano("pill")).tamano(), (150.0, 58.0));
    assert_eq!(delta(&con_tamano("bar")).tamano(), (380.0, 161.0));
    assert_eq!(delta(&con_tamano("expanded")).tamano(), (768.0, 191.0));
    // Un tamaño que ya no existe es la píldora.
    assert_eq!(delta(&con_tamano("enorme")).tamano(), (150.0, 58.0));
    assert_eq!(delta(&Settings::eficiencia()).tamano(), (280.0, 118.0));
}

#[test]
fn ajuste_referencia() {
    let foto = &escena("delta-vantare")[0];
    for (referencia, titulo, numero) in [
        ("best", "DELTA · VS MEJOR", "\u{2212}0.214"),
        ("optimal", "DELTA · VS ÓPTIMA", "\u{2212}0.210"),
        ("leader", "DELTA · VS LÍDER", "+0.644"),
        ("ayer", "DELTA · VS MEJOR", "\u{2212}0.214"),
    ] {
        let ajustes = Settings {
            reference: referencia.into(),
            ..con_tamano("bar")
        };
        let (m, d) = pintado(&ajustes, foto);
        assert_eq!(m["numero"], numero, "{referencia}");
        assert!(escritos(&d).contains(&titulo), "{referencia}");
    }
}

#[test]
fn ajuste_barra_y_sectores() {
    let foto = &escena("delta-vantare")[0];
    let entero = con_tamano("expanded");
    let (m, d) = pintado(&entero, foto);
    assert!(largo(&m) > 0.0);
    assert!(escritos(&d).contains(&"+1.0"));
    assert_eq!(m["sectores"].as_array().map(Vec::len), Some(3));
    let sin_barra = Settings {
        show_bar: false,
        ..entero.clone()
    };
    let (m, d) = pintado(&sin_barra, foto);
    assert_eq!(largo(&m), 0.0);
    assert!(!escritos(&d).contains(&"+1.0"));
    assert_eq!(delta(&sin_barra).tamano(), (768.0, 165.0));
    let sin_sectores = Settings {
        show_sectors: false,
        ..entero
    };
    let (m, d) = pintado(&sin_sectores, foto);
    assert_eq!(m["sectores"].as_array().map(Vec::len), Some(0));
    assert!(!escritos(&d).contains(&"S1"));
    assert_eq!(delta(&sin_sectores).tamano(), (768.0, 161.0));
}

#[test]
fn ajuste_estilo_y_acento() {
    let foto = &escena("delta-vantare")[0];
    let base = con_tamano("expanded");
    let (_, neo) = pintado(&base, foto);
    for style in [Tone::Neo, Tone::Neutro] {
        for accent in [Accent::Red, Accent::Amber, Accent::Green, Accent::White] {
            let otro = Settings {
                style,
                accent,
                ..base.clone()
            };
            let igual = style == Tone::Neo && accent == Accent::Red;
            assert_eq!(pintado(&otro, foto).1 == neo, igual, "{style:?} {accent:?}");
        }
    }
}

#[test]
fn ajuste_sin_fondo_y_marca() {
    let foto = &escena("delta-vantare")[0];
    for tamano in ["pill", "bar", "expanded"] {
        let base = con_tamano(tamano);
        let sin_fondo = Settings {
            transparent_background: true,
            ..base.clone()
        };
        let sombras = |s: &Settings| {
            let d = pintado(s, foto).1;
            let n = d
                .iter()
                .filter(|d| matches!(d, Dibujo::Sombra { .. }))
                .count();
            let numeros = escritos(&d)
                .iter()
                .filter(|t| **t == "\u{2212}0.214")
                .count();
            (n, numeros)
        };
        assert_eq!(sombras(&base), (1, 1), "{tamano}: panel con sombra");
        // Sin panel, el número lleva las cinco sombras de letra de hoy.
        assert_eq!(sombras(&sin_fondo), (0, 6), "{tamano} sin fondo");
    }
    for (marca, veces) in [(None, 0), (Some(false), 0), (Some(true), 1)] {
        let ajustes = Settings {
            brand_visible: marca,
            ..con_tamano("bar")
        };
        let d = pintado(&ajustes, foto).1;
        let hay = escritos(&d).iter().filter(|t| **t == "VANTARE").count();
        assert_eq!(hay, veces, "{marca:?}");
    }
}

#[test]
fn ajuste_plantilla_de_eficiencia_y_ajustes_antiguos() {
    let foto = &escena("delta-default")[0];
    let (m, instrumento) = pintado(&Settings::eficiencia(), foto);
    let (n, pastilla) = pintado(&capsula(), foto);
    assert_eq!(
        (&m["numero"], &n["numero"]),
        (&"+0.214".into(), &"+0.214".into())
    );
    assert!(escritos(&instrumento).contains(&"+1.5"));
    assert!(!escritos(&pastilla).contains(&"+1.5"));
    // Antes Eficiencia no hacía caso de la referencia: al leerlo, la mejor.
    let antiguo: Settings = serde_json::from_str(
        r#"{"designSystem":"eficiencia","reference":"optimal","templateId":"capsule"}"#,
    )
    .expect("ajustes antiguos");
    let foto = &escena("delta-vantare")[0];
    assert_eq!(pintado(&antiguo, foto).0["numero"], "-0.214");
    let nuevo = Settings {
        content_version: 1,
        ..antiguo
    };
    assert_eq!(pintado(&nuevo, foto).0["numero"], "-0.210");
}

// --------------------------------------------------------------------- datos

#[test]
fn cada_situacion_dice_lo_suyo() {
    let fotos = escena("delta-vantare");
    let ajustes = con_tamano("expanded");
    for (i, numero, tono, detalle, aviso, sectores) in [
        (0, "\u{2212}0.214", "gana", "Predicha ", "ninguno", 3),
        (1, "+0.382", "pierde", "Predicha ", "ninguno", 3),
        (
            2,
            "\u{2212}0.214",
            "gris",
            "Vuelta invalidada · límites de pista",
            "ninguno",
            0,
        ),
        (3, "-.---", "gris", "", "ninguno", 0),
        (4, "—.———", "gris", "En boxes", "boxes", 0),
        (5, "—.———", "gris", "FCY · en pausa", "fcy", 0),
        (6, "-.---", "gris", "", "ninguno", 0),
        (7, "-.---", "gris", "", "ninguno", 0),
    ] {
        let m = pintado(&ajustes, &fotos[i]).0;
        let hay = m["sectores"].as_array().map(Vec::len);
        assert_eq!(
            (
                &m["numero"],
                &m["numero_tono"],
                &m["detalle"],
                &m["aviso"],
                hay
            ),
            (
                &numero.into(),
                &tono.into(),
                &detalle.into(),
                &aviso.into(),
                Some(sectores)
            ),
            "{i}"
        );
        assert_eq!(m["mensaje"], matches!(i, 3 | 6 | 7), "{i}");
        // La barra solo se llena con el delta en marcha.
        assert_eq!(largo(&m) > 0.0, i < 2, "{i}");
    }
    let titulo = |i: usize| pintado(&ajustes, &fotos[i]).0["mensaje_titulo"].clone();
    assert_eq!(titulo(3), "SIN REFERENCIA");
    assert_eq!(titulo(6), "ESPERANDO AL SIMULADOR");
    assert_eq!(titulo(7), "SIN COCHE PROPIO");
}

#[test]
fn los_sectores_no_inventan_diferencias() {
    let foto = escena("delta-vantare").remove(0);
    let ajustes = con_tamano("expanded");
    let sectores = |foto: &Snapshot| pintado(&ajustes, foto).0["sectores"].clone();
    let s = sectores(&foto);
    // −0,214 en total menos −0,120 del primero.
    assert_eq!(
        (&s[0]["valor"], &s[0]["tono"]),
        (&"\u{2212}0.120".into(), &"sesion".into())
    );
    assert_eq!(
        (&s[1]["valor"], &s[1]["titulo"]),
        (&"\u{2212}0.094".into(), &"S2 · en curso".into())
    );
    assert_eq!(
        (&s[2]["valor"], &s[2]["tono"]),
        (&"—".into(), &"ninguno".into())
    );
    let m = pintado(&ajustes, &foto).0;
    // El 60 % de una celda de 244 puntos.
    assert_eq!(
        (&m["sector_x"], &m["sector_ancho"]),
        (&262.0.into(), &146.0.into())
    );
    // Sin tu mejor primer sector no se sabe cuánto llevas en el segundo.
    let mut sin = foto.clone();
    let yo = sin.state.player.as_ref().expect("jugador").car;
    for c in sin.state.cars.iter_mut().filter(|c| c.id == yo) {
        c.best_sectors_s[0] = Quality::Unavailable;
    }
    let s = sectores(&sin);
    assert_eq!((&s[0]["valor"], &s[1]["valor"]), (&"—".into(), &"—".into()));
}

/// Los tres sectores caben en su celda y el tachado mide lo que el número.
#[test]
fn nada_se_sale_de_su_sitio() {
    let fotos = escena("delta-vantare");
    for sin_fondo in [false, true] {
        let ajustes = Settings {
            transparent_background: sin_fondo,
            ..con_tamano("expanded")
        };
        let d = pintado(&ajustes, &fotos[0]).1;
        let celda = |texto: &str| {
            d.iter()
                .rev()
                .find_map(|d| match d {
                    Dibujo::Texto { caja, texto: t, .. } if t == texto => Some(*caja),
                    _ => None,
                })
                .unwrap_or_else(|| panic!("falta {texto}"))
        };
        for (titulo, valor) in [
            ("S1", "\u{2212}0.120"),
            ("S2 · en curso", "\u{2212}0.094"),
            ("S3", "—"),
        ] {
            // Coordenadas de la celda, que mide 244.
            assert!(celda(titulo).x.abs() < 0.1, "{titulo}");
            let v = celda(valor);
            assert!((v.x + v.ancho - 244.0).abs() < 0.1, "{valor}: {v:?}");
        }
        let d = pintado(&ajustes, &fotos[2]).1;
        let raya = d.iter().find_map(|d| match d {
            Dibujo::Rect { rect, .. } if (rect.alto - 2.0).abs() < 0.01 => Some(rect.ancho),
            _ => None,
        });
        assert!(
            raya.is_some_and(|w| (70.0..110.0).contains(&w)),
            "tachado: {raya:?}"
        );
    }
}

/// Rajdhani va un punto más abajo que las demás letras, también en fila.
#[test]
fn el_numero_grande_va_en_su_linea() {
    let foto = &escena("delta-vantare")[0];
    for tamano in ["bar", "expanded"] {
        let d = pintado(&con_tamano(tamano), foto).1;
        let y = d.iter().find_map(|d| match d {
            Dibujo::Texto { caja, texto, .. } if texto == "\u{2212}0.214" => Some(caja.y),
            _ => None,
        });
        assert_eq!(y, Some(1.0), "{tamano}");
    }
}

#[test]
fn datos_raros() {
    let base = escena("delta-default").remove(0);
    for (segundos, vantare, eficiencia) in [
        (0.0, "+0.000", "0.000"),
        (-0.0001, "+0.000", "-0.000"),
        (99.5, "+99.500", "+99.500"),
        (-1234.5, "\u{2212}1234.500", "-1234.500"),
        (f64::NAN, "-.---", "—"),
        (f64::INFINITY, "-.---", "—"),
    ] {
        let foto = con_delta(&base, segundos);
        for tamano in ["pill", "bar", "expanded"] {
            let m = pintado(&con_tamano(tamano), &foto).0;
            assert_eq!(m["numero"], vantare, "{segundos} {tamano}");
            // La barra no se sale de su mitad.
            assert!(largo(&m) <= 372.0);
            assert!(m["fondo_ancho"].as_f64() <= Some(150.0));
        }
        for ajustes in [Settings::eficiencia(), capsula()] {
            let m = pintado(&ajustes, &foto).0;
            assert_eq!(m["numero"], eficiencia, "{segundos}");
            assert!(largo(&m) <= 130.0);
        }
    }
    // Un dato viejo se enseña diciéndolo.
    let mut viejo = base.clone();
    viejo.state.player.as_mut().expect("jugador").delta_best_s = Quality::Stale(0.2);
    let m = pintado(&Settings::eficiencia(), &viejo).0;
    assert_eq!(
        (&m["numero"], &m["estado"]),
        (&"+0.200".into(), &"DATOS ANTIGUOS".into())
    );
    assert_eq!(pintado(&con_tamano("bar"), &viejo).0["mensaje"], true);
}

#[test]
fn boxes_y_fcy_paran_la_barra_y_vuelta_de_salida() {
    let mut foto = escena("delta-default").remove(0);
    foto.state.player.as_mut().expect("jugador").stint.laps = Quality::Reliable(0);
    let m = pintado(&con_tamano("bar"), &foto).0;
    assert_eq!(
        (&m["detalle"], largo(&m)),
        (&"Vuelta de salida".into(), 0.0)
    );
    foto.state.flags = Quality::Reliable(vec![Flag {
        kind: FlagKind::Yellow,
        scope: FlagScope::Session,
    }]);
    assert_eq!(pintado(&con_tamano("bar"), &foto).0["aviso_texto"], "FCY");
}

#[test]
fn en_ingles() {
    let prefs = Preferences {
        language: Language::En,
        ..Preferences::default()
    };
    let mut w = (DEFINICION.nuevo)();
    w.ajustar(&Todos::Delta(con_tamano("expanded")), prefs);
    let m = w.modelo(&escena("delta-vantare")[0], en(0.0));
    assert_eq!(
        (&m["detalle"], &m["vuelta"]),
        (&"Predicted ".into(), &"Lap 14 · S2".into())
    );
    assert_eq!(m["sectores"][1]["titulo"], "S2 · live");
}

// ---------------------------------------------------------------- movimiento

#[test]
#[allow(clippy::many_single_char_names)] // Fotos, widget, modelo y escena.
fn la_barra_se_desliza_como_hoy() {
    let base = escena("delta-default").remove(0);
    let (a, b) = (con_delta(&base, 0.75), con_delta(&base, -0.75));
    // Eficiencia: 140 ms en línea recta; el relleno cruza el cero entero.
    let mut w = delta(&Settings::eficiencia());
    let m = w.modelo(&a, en(0.0));
    assert_eq!((&m["barra_x"], largo(&m)), (&140.0.into(), 62.0));
    assert!(!w.activo(), "aparecer no se anima");
    for (t, x) in [(1.0, 140.0), (1.07, 109.0), (1.14, 78.0)] {
        let m = w.modelo(&b, en(t));
        assert_eq!((&m["barra_x"], largo(&m)), (&x.into(), 62.0), "{t}");
    }
    // Vantare: 150 ms con frenada, y los pone la compositora: a mitad de tiempo,
    // 7/8 del camino. Cada lado se vacía o se llena desde el cero.
    let texto = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    let mut w = delta(&con_tamano("bar"));
    let mut e = Escena::nueva(w.receta(1.0).expect("receta").receta);
    let primera = e.actualizar(&w.modelo(&a, en(0.0)), Instante(0.0), &texto);
    let barras: Vec<_> = primera
        .expect("escena")
        .operaciones
        .iter()
        .filter_map(|o| match o {
            Operacion::Pintar { id, dibujos } => match dibujos[..] {
                [Dibujo::Barra { .. }] => Some(*id),
                _ => None,
            },
            _ => None,
        })
        .collect();
    let m = w.modelo(&b, en(1.0));
    assert!(!w.activo(), "no hace falta volver a pedirle nada");
    e.actualizar(&m, Instante(1.0), &texto).expect("escena");
    for (t, gana, pierde) in [
        (1.0, 0.0, 134.0),
        (1.075, 117.25, 16.75),
        (1.16, 134.0, 0.0),
    ] {
        let vistas = barras
            .iter()
            .map(|id| e.valor(*id, Propiedad::Largo, Instante(t)).expect("barra"));
        for (vista, debe) in vistas.zip([gana, pierde]) {
            assert!((vista - debe).abs() < 0.1, "{t}: {vista} y no {debe}");
        }
    }
}

#[test]
fn cruce_y_avisos_duran_lo_de_hoy() {
    let base = escena("delta-default").remove(0);
    let mut w = delta(&Settings::eficiencia());
    w.modelo(&con_delta(&base, 0.4), en(0.0));
    // Pasar por cero no borra de qué lado venía.
    w.modelo(&con_delta(&base, 0.0), en(1.0));
    let gana = con_delta(&base, -0.4);
    let m = w.modelo(&gana, en(2.0));
    assert_eq!(
        (&m["cruce"], &m["cruce_tono"]),
        (&true.into(), &"gana".into())
    );
    assert_eq!(w.modelo(&gana, en(2.69))["cruce"], true);
    let m = w.modelo(&gana, en(2.71));
    // Se apaga conservando su color.
    assert_eq!(
        (&m["cruce"], &m["cruce_tono"]),
        (&false.into(), &"gana".into())
    );
    assert!(!w.activo());

    let fotos = escena("delta-new-best");
    let mut w = delta(&Settings::eficiencia());
    w.modelo(&fotos[0], en(0.0));
    let m = w.modelo(&fotos[1], en(1.0));
    assert_eq!(
        (&m["aviso_mejor"], &m["aviso_ultima"]),
        (&true.into(), &true.into())
    );
    assert_eq!(
        (&m["mejor"], &m["ultima"]),
        (&"1:37.402".into(), &"1:31.234".into())
    );
    assert_eq!(w.modelo(&fotos[1], en(4.9))["aviso_mejor"], true);
    assert!(w.activo());
    let m = w.modelo(&fotos[1], en(5.1));
    assert_eq!(
        (&m["aviso_mejor"], &m["aviso_ultima"]),
        (&false.into(), &false.into())
    );
    assert!(!w.activo());
    // Otra sesión: ni aviso ni cruce.
    let mut otra = con_delta(&fotos[2], -0.3);
    otra.epoch += 1;
    let m = w.modelo(&otra, en(6.0));
    assert_eq!(
        (&m["cruce"], &m["aviso_ultima"]),
        (&false.into(), &false.into())
    );
}

#[test]
fn el_record_destella_en_el_numero_grande() {
    let fotos = escena("delta-new-best");
    let mut w = delta(&con_tamano("expanded"));
    assert_eq!(w.modelo(&fotos[0], en(0.0))["destello"], 0.0);
    let fuerza = |m: &Value| m["destello"].as_f64().expect("número");
    assert!((fuerza(&w.modelo(&fotos[1], en(1.0))) - 1.0).abs() < 1e-6);
    assert!((fuerza(&w.modelo(&fotos[1], en(1.7))) - 0.5).abs() < 1e-3);
    assert!(w.activo());
    assert!(fuerza(&w.modelo(&fotos[1], en(2.5))) < 1e-6);
    assert!(!w.activo());
}

#[test]
fn movimiento_reducido() {
    let base = escena("delta-default").remove(0);
    let quieto = |ahora| Momento {
        reducido: true,
        ..en(ahora)
    };
    for (ajustes, ancho) in [(Settings::eficiencia(), 62.0), (con_tamano("bar"), 134.0)] {
        let mut w = delta(&ajustes);
        w.modelo(&con_delta(&base, 0.3), quieto(0.0));
        let m = w.modelo(&con_delta(&base, 0.75), quieto(1.0));
        assert_eq!(largo(&m), ancho, "de golpe en su sitio");
    }
    let fotos = escena("delta-new-best");
    let mut w = delta(&con_tamano("bar"));
    w.modelo(&fotos[0], quieto(0.0));
    assert_eq!(w.modelo(&fotos[1], quieto(1.0))["destello"], 0.0);
    // Los avisos sí se ven: dicen algo.
    let mut w = delta(&Settings::eficiencia());
    w.modelo(&fotos[0], quieto(0.0));
    assert_eq!(w.modelo(&fotos[1], quieto(1.0))["aviso_mejor"], true);
}

#[test]
fn la_pausa_congela_y_sigue_los_ajustes() {
    let foto = escena("delta-vantare").remove(0);
    for ajustes in [
        Settings::eficiencia(),
        con_tamano("pill"),
        con_tamano("expanded"),
    ] {
        let mut w = delta(&ajustes);
        let viva = w.modelo(&foto, en(0.0));
        let mut pausa = pausada(&con_delta(&foto, 0.9));
        pausa.sequence += 1;
        let m = w.modelo(&pausa, en(1.0));
        assert_eq!(
            (&m["pausa"], &m["pausa_texto"]),
            (&true.into(), &"EN PAUSA".into())
        );
        assert_eq!(m["numero"], viva["numero"], "lo último en marcha");
        // Otro aspecto en plena pausa: el mismo dato.
        let otro = if ajustes.design_system == Look::Vantare {
            Settings::eficiencia()
        } else {
            con_tamano("bar")
        };
        w.ajustar(&Todos::Delta(otro), Preferences::default());
        let m = w.modelo(&pausa, en(2.0));
        assert!(m["numero"].as_str().is_some_and(|n| n.ends_with("0.214")));
    }
}

#[test]
fn sin_datos_lo_dice_entero() {
    let aviso = "Inicia sesión en Vantare para ver tus overlays";
    for ajustes in [
        Settings::eficiencia(),
        capsula(),
        con_tamano("pill"),
        con_tamano("bar"),
    ] {
        let m = delta(&ajustes).sin_datos(aviso);
        let dicho: Vec<&str> = (if m["nota"] == true {
            &["nota_1", "nota_2", "nota_3"][..]
        } else {
            &["mensaje_pista"][..]
        })
        .iter()
        .filter_map(|k| m[k].as_str().filter(|t| !t.is_empty()))
        .collect();
        assert_eq!(dicho.join(" "), aviso);
    }
}

// --------------------------------------------------------------------- coste

/// Con una centésima más se repinta lo que cambia y nunca el panel. En la foto
/// en que llega cambia el número; en las siguientes, mientras se desliza, la barra
/// de Eficiencia, que lleva brillo. La de Vantare no se repinta nunca.
#[test]
fn una_centesima_no_repinta_el_panel() {
    let texto = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    let base = escena("delta-vantare").remove(0);
    for (nombre, ajustes, del_numero, de_la_barra) in [
        ("instrumento", Settings::eficiencia(), 1, 1),
        ("cápsula", capsula(), 1, 2),
        ("píldora", con_tamano("pill"), 1, 0),
        ("barra", con_tamano("bar"), 1, 0),
        ("ampliado", con_tamano("expanded"), 2, 0),
    ] {
        for signo in [1.0, -1.0] {
            let mut w = delta(&ajustes);
            let mut e = Escena::nueva(w.receta(1.0).expect("receta").receta);
            let mut paso = |segundos: f64, t: f64| {
                let m = w.modelo(&con_delta(&base, segundos * signo), en(t));
                e.actualizar(&m, Instante(t), &texto).expect("escena")
            };
            paso(0.32, 0.0);
            for (que, lote, tope) in [
                ("número", paso(0.33, 5.0), del_numero),
                ("barra", paso(0.33, 6.0), de_la_barra),
                ("quieto", paso(0.33, 6.1), 0),
            ] {
                let mut cuenta = std::collections::BTreeMap::new();
                for op in &lote.operaciones {
                    let clase = match op {
                        Operacion::Pintar { .. } => "pintar",
                        Operacion::Colocar { .. } => "colocar",
                        Operacion::Fijar { .. } => "fijar",
                        Operacion::Animar { .. } => "animar",
                        _ => "otra",
                    };
                    *cuenta.entry(clase).or_insert(0) += 1;
                }
                println!("{nombre} {signo:+} {que}: {cuenta:?}");
                let pintadas = cuenta.get("pintar").copied().unwrap_or(0);
                assert_eq!(pintadas, tope, "{nombre} {signo:+} {que}");
                let panel = dibujos(&lote).any(|d| {
                    matches!(d, Dibujo::Rect { rect, .. } if rect.ancho > 140.0 && rect.alto > 30.0)
                });
                assert!(!panel, "{nombre}: repinta el panel");
            }
        }
    }
}

/// Modelo y maquetación de cada foto con 100 coches, a 60 por segundo y con el
/// delta cambiando siempre. Lo que tarda en pintarse se mide aparte (informe).
#[test]
fn cien_coches_a_sesenta() {
    let texto = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    let mut base = escena("delta-vantare").remove(0);
    let otro = base.state.cars[0].clone();
    while base.state.cars.len() < 100 {
        let mut c = otro.clone();
        c.id = CarId(50_000 + u32::try_from(base.state.cars.len()).expect("pocos"));
        base.state.cars.push(c);
    }
    for (nombre, ajustes) in [
        ("instrumento", Settings::eficiencia()),
        ("cápsula", capsula()),
        ("píldora", con_tamano("pill")),
        ("barra", con_tamano("bar")),
        ("ampliado", con_tamano("expanded")),
    ] {
        exigir_tope(nombre, (0.3, 2.0), || {
            let mut w = delta(&ajustes);
            let mut e = Escena::nueva(w.receta(1.0).expect("receta").receta);
            let mut ms = Vec::new();
            for i in 0..600_u32 {
                let t = f64::from(i) / 60.0;
                let mut foto = con_delta(&base, (t * 0.7).sin() * 0.8);
                foto.sequence = u64::from(i) + 1;
                // Como la entrega el anfitrión: compartida.
                let foto = std::sync::Arc::new(foto);
                let reloj = std::time::Instant::now();
                let m = w.modelo(&foto, en(t));
                e.actualizar(&m, Instante(t), &texto).expect("escena");
                ms.push(reloj.elapsed().as_secs_f64() * 1000.0);
            }
            // Las primeras crean las capas y las letras.
            ms.split_off(30)
        });
    }
}
