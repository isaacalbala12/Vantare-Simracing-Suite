//! Una prueba por ajuste, cuándo sale y suena y cuándo no, los textos y lo que
//! cuesta. Lo que se exige a todos los widgets está en `widgets/pruebas`. Aquí no
//! suena nada: el widget solo lo pide.
use std::collections::{HashMap, HashSet};
use std::sync::Arc;

use serde_json::json;
use vantare_domain::format::Language;
use vantare_domain::session_alerts::Tone;
use vantare_domain::{
    CarId, Quality, SessionId, SessionKind, Snapshot, SourceKind, SourceState, StartPhase,
};

use super::*;
use crate::datos::fuente::fotos_de_escena;
use crate::escena::capas::{Dibujo, Instante, Lote, Operacion, Propiedad};
use crate::escena::{Escena, Medidor};
use crate::plataforma::{CapturaSoftware, Fuentes, Texto};
use crate::widgets::pruebas::exigir_tope;

const ESCENA: &str = include_str!("../../../../ui/fixtures/session-alerts-default.scene.json");
/// Una hora cualquiera del reloj del bucle.
const HORA: f64 = 5000.0;

fn medidor() -> Texto {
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

fn ajustado(guardado: &str) -> Settings {
    Settings::SessionAlerts(serde_json::from_str(guardado).expect("ajustes"))
}

fn widget_en(guardado: &str, lengua: Language) -> Box<dyn Widget> {
    let mut w = (DEFINICION.nuevo)();
    w.ajustar(&ajustado(guardado), idioma(lengua));
    w
}

fn widget(guardado: &str) -> Box<dyn Widget> {
    widget_en(guardado, Language::Es)
}

/// La ventana de las cuentas atrás, con más ajustes.
fn pequeno(mas: &str) -> Box<dyn Widget> {
    widget(&format!(r#"{{"companionFor":"avisos"{mas}}}"#))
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

/// Los textos que se ven, comprobando que ninguno acaba en «…».
fn textos(lote: &Lote, medidor: &Texto) -> Vec<String> {
    dibujos(lote)
        .iter()
        .filter_map(|d| match d {
            Dibujo::Texto {
                caja,
                texto,
                fuente,
                ..
            } if !texto.is_empty() => {
                let mide = medidor.medir(texto, fuente).0;
                assert!(
                    mide <= caja.ancho + 0.01,
                    "«{texto}» mide {mide} en {}",
                    caja.ancho
                );
                Some(texto.clone())
            }
            _ => None,
        })
        .collect()
}

fn dichos(w: &dyn Widget, m: &Value, medidor: &Texto) -> Vec<String> {
    textos(&pintar(w, m, medidor), medidor)
}

/// Una carrera de verdad: el tiempo de sesión es el del bucle, y cada foto, nueva.
fn sesion(tipo: SessionKind, ahora: f64) -> Snapshot {
    let mut f = fotos_de_escena(ESCENA).expect("escena").remove(0);
    f.origin.source.kind = SourceKind::Live;
    f.state.source_state = SourceState::Live;
    f.epoch = 1;
    #[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
    let secuencia = (ahora * 1000.0) as u64;
    f.sequence = secuencia;
    f.state.session.id = SessionId(1);
    f.state.session.kind = Quality::Reliable(tipo);
    f.state.session.elapsed_s = Quality::Reliable(ahora);
    f.state.session.timing.scheduled_end_s = Quality::Unavailable;
    f
}

/// Prácticas que acaban a esa hora.
fn practicas(fin: f64, ahora: f64) -> Snapshot {
    let mut f = sesion(SessionKind::Practice, ahora);
    f.state.session.timing.scheduled_end_s = Quality::Reliable(fin);
    f
}

fn terminadas(ahora: f64) -> Snapshot {
    let mut f = practicas(ahora, ahora);
    f.state.session.timing.finished_at_s = Quality::Reliable(ahora);
    f
}

fn salida(fase: StartPhase, metros: Quality<f64>, ahora: f64) -> Snapshot {
    let mut f = sesion(SessionKind::Race, ahora);
    f.state.session.timing.start_phase = Quality::Reliable(fase);
    f.state.session.timing.distance_to_start_line_m = metros;
    f
}

fn con_estado(foto: &Snapshot, estado: SourceState) -> Snapshot {
    let mut foto = foto.clone();
    foto.state.source_state = estado;
    foto
}

#[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
fn carrera(id: &str, hora: f64) -> CalendarInput {
    CalendarInput {
        id: id.into(),
        label: "Spa · GT3".into(),
        starts_at_ms: (hora * 1000.0) as u64,
    }
}

fn se_ve(m: &Value) -> bool {
    m["a_la_vista"] == true
}

/// Cuatro fotos por segundo desde `desde`: el modelo de cada una y lo que suena.
fn rodar(
    w: &mut dyn Widget,
    (desde, hasta): (f64, f64),
    foto: impl Fn(f64) -> Snapshot,
) -> (Vec<Value>, Vec<Sonido>) {
    let (mut modelos, mut suena) = (Vec::new(), Vec::new());
    let mut t = desde;
    while t <= hasta {
        modelos.push(w.modelo(&foto(t), en(t)));
        suena.extend(w.sonidos());
        t += 0.25;
    }
    (modelos, suena)
}

/// Las franjas distintas que se han visto, en orden.
fn franjas(modelos: &[Value]) -> Vec<String> {
    let mut vistas: Vec<String> = modelos
        .iter()
        .filter(|m| se_ve(m))
        .filter_map(|m| m["franja"].as_str().map(str::to_owned))
        .collect();
    vistas.dedup();
    vistas
}

/// Prácticas a las que les quedan once minutos, hasta que se acaban.
fn once_minutos(guardado: &str) -> (Vec<String>, Vec<Sonido>) {
    let fin = HORA + 660.0;
    let (modelos, suena) = rodar(&mut *widget(guardado), (HORA, fin), |t| practicas(fin, t));
    (franjas(&modelos), suena)
}

// ------------------------------------------------------------------- ajustes

/// `thresholds`: cuándo se avisa; fuera de 1 a 60, repetidos o de más, no cuentan.
#[test]
fn ajuste_umbrales() {
    for (guardado, esperado) in [
        ("{}", &["FIN PREVISTO · 5 MIN", "FIN PREVISTO · 1 MIN"][..]),
        (
            r#"{"thresholds":[3,0,10,3,90]}"#,
            &["FIN PREVISTO · 10 MIN", "FIN PREVISTO · 3 MIN"],
        ),
        (r#"{"thresholds":[]}"#, &[]),
    ] {
        let (vistas, suena) = once_minutos(guardado);
        assert_eq!(vistas, esperado, "{guardado}");
        assert_eq!(suena.len(), esperado.len(), "un pitido por aviso");
    }
}

/// `session`, `finished`, `starts` y `calendar`: de qué se avisa.
#[test]
fn ajustes_de_que_se_avisa() {
    assert_eq!(once_minutos(r#"{"session":false}"#).0.len(), 0);
    for (guardado, hay) in [("{}", true), (r#"{"finished":false}"#, false)] {
        let mut w = widget(guardado);
        w.modelo(&practicas(HORA + 1200.0, HORA), en(HORA));
        let m = w.modelo(&terminadas(HORA + 0.5), en(HORA + 0.5));
        assert_eq!(se_ve(&m), hay);
        assert_eq!(w.sonidos().len(), usize::from(hay));
    }
    for (guardado, hay) in [("{}", true), (r#"{"starts":false}"#, false)] {
        let mut w = widget(guardado);
        w.modelo(&sesion(SessionKind::Race, HORA), en(HORA));
        let f = salida(StartPhase::Formation, Quality::Unavailable, HORA + 0.5);
        assert_eq!(se_ve(&w.modelo(&f, en(HORA + 0.5))), hay);
    }
    for (guardado, hay) in [("{}", true), (r#"{"calendar":false}"#, false)] {
        let mut w = widget(guardado);
        w.agenda(&[carrera("a", HORA + 290.0)], HORA);
        let m = w.modelo(&sesion(SessionKind::Race, HORA), en(HORA));
        assert_eq!(se_ve(&m), hay);
    }
}

/// `durationSeconds`: de 4 a 15 segundos. Caduca con la misma foto, y sin
/// movimiento no se empieza a apagar antes.
#[test]
fn ajuste_duracion() {
    for (guardado, dura) in [
        ("{}", 8.0),
        (r#"{"durationSeconds":4}"#, 4.0),
        (r#"{"durationSeconds":1}"#, 4.0),
        (r#"{"durationSeconds":200}"#, 15.0),
    ] {
        for (reducido, fundido) in [(false, 0.15), (true, 0.0)] {
            let mut w = widget(guardado);
            let en = |ahora| Momento {
                reducido,
                ..en(ahora)
            };
            // Del calendario: no hacen falta fotos nuevas.
            w.agenda(&[carrera("a", HORA + 290.0)], HORA);
            let foto = sesion(SessionKind::Race, HORA);
            let fin = HORA + dura - fundido;
            let mut t = HORA;
            while t < fin - 0.001 {
                assert!(se_ve(&w.modelo(&foto, en(t))) && w.activo(), "{t}");
                t += 0.25;
            }
            let m = w.modelo(&foto, en(HORA + dura + 0.001));
            assert!(!se_ve(&m), "{guardado}");
            // El texto se queda mientras se apaga.
            assert_eq!(m["franja"], "CALENDARIO · 5 MIN");
        }
    }
}

/// `sound` y `volume`: qué pitido pide y con qué volumen. Sin sonido lo dice.
#[test]
fn ajustes_de_sonido() {
    let uno = |guardado: &str| {
        let fin = HORA + 299.0;
        let mut w = widget(guardado);
        let (modelos, suena) = rodar(&mut *w, (HORA, HORA + 5.0), |t| practicas(fin, t));
        (modelos[0]["contexto"].clone(), suena)
    };
    let clave = "session:1:1/PRÁCTICAS/5".to_owned();
    for (guardado, contexto, volumen) in [
        ("{}", "PRÁCTICAS", Some(70)),
        (r#"{"volume":200}"#, "PRÁCTICAS", Some(100)),
        (r#"{"volume":1}"#, "PRÁCTICAS", Some(1)),
        (r#"{"volume":0}"#, "PRÁCTICAS", None),
        (r#"{"sound":false}"#, "PRÁCTICAS · sin sonido", None),
    ] {
        let (dice, suena) = uno(guardado);
        assert_eq!(dice, contexto);
        let esperado = volumen.map(|volumen| Sonido {
            clave: clave.clone(),
            tono: Tone::Mild,
            volumen,
        });
        assert_eq!(suena, Vec::from_iter(esperado), "{guardado}");
    }
}

/// `soundZero`: otro pitido al llegar a cero, si además hay sonido.
#[test]
fn ajuste_pitido_en_el_cero() {
    for (guardado, tonos) in [
        ("{}", &[Tone::Final][..]),
        (r#"{"soundZero":true}"#, &[Tone::Final, Tone::Final]),
        (r#"{"soundZero":true,"sound":false}"#, &[]),
        (r#"{"soundZero":true,"volume":0}"#, &[]),
    ] {
        let mut w = widget(guardado);
        w.agenda(&[carrera("a", HORA + 30.0)], HORA);
        let foto = |t| sesion(SessionKind::Race, t);
        let (_, suena) = rodar(&mut *w, (HORA, HORA + 40.0), foto);
        let oidos: Vec<Tone> = suena.iter().map(|s| s.tono).collect();
        assert_eq!(oidos, tonos, "{guardado}");
        if let [_, cero] = &suena[..] {
            assert_eq!(cero.clave, "calendar:a/zero");
        }
    }
}

/// `style`: el panel de cada aspecto; uno que no exista es el de siempre.
#[test]
fn ajuste_aspecto() {
    let medidor = medidor();
    // Radio y sombra del panel, y si el texto lleva la suya.
    let panel = |guardado: &str| {
        let mut w = widget(guardado);
        let m = w.modelo(&practicas(HORA + 299.0, HORA), en(HORA));
        let r = w.receta(1.0).expect("receta").receta;
        let estilo = serde_json::to_string(&r.datos.sistema.color).expect("colores");
        let lote = pintar(&*w, &m, &medidor);
        let radio = dibujos(&lote).iter().find_map(|d| match d {
            Dibujo::Rect { rect, radios, .. } if rect.alto >= 88.0 => Some(radios[0]),
            _ => None,
        });
        let copias = textos(&lote, &medidor)
            .iter()
            .filter(|t| t.starts_with("FIN PREVISTO · PR"))
            .count();
        (radio.map(f32::round), copias, estilo.contains("#341018"))
    };
    for (estilo, esperado) in [
        ("neo", (Some(10.0), 1, false)),
        ("no-existe", (Some(10.0), 1, false)),
        ("carmin", (Some(6.0), 1, true)),
        ("limpio", (Some(4.0), 1, false)),
        ("transparente", (None, 2, false)),
    ] {
        let visto = panel(&format!(r#"{{"style":"{estilo}"}}"#));
        if estilo == "transparente" {
            assert_eq!((visto.1, visto.2), (esperado.1, esperado.2));
        } else {
            assert_eq!(visto, esperado, "{estilo}");
        }
    }
}

// ------------------------------------------------- las cuentas atrás pequeñas

/// Las cuentas (rótulo y valor) cuando ya se ha apagado el aviso grande.
fn cuentas_de(
    mas: &str,
    agenda: &[CalendarInput],
    foto: impl Fn(f64) -> Snapshot,
) -> Vec<[String; 2]> {
    let mut w = pequeno(mas);
    w.agenda(agenda, HORA);
    let (modelos, suena) = rodar(&mut *w, (HORA, HORA + 9.0), foto);
    assert_eq!(suena.len(), 0, "suena la otra ventana");
    let ultimo = modelos.last().expect("modelo");
    ultimo["cuentas"]
        .as_array()
        .expect("cuentas")
        .iter()
        .map(|c| ["rotulo", "valor"].map(|k| c[k].as_str().expect("texto").to_owned()))
        .collect()
}

/// `companionFor`: la ventana de las cuentas no enseña el aviso ni suena, y la
/// del aviso no enseña cuentas. Mientras dura el aviso, su cuenta espera.
#[test]
fn ajuste_ventana_de_las_cuentas() {
    let foto = |t| practicas(HORA + 299.0, t);
    let mut w = pequeno("");
    let (modelos, _) = rodar(&mut *w, (HORA, HORA + 9.0), foto);
    assert_eq!(modelos[4]["cuentas"], json!([]));
    assert!(modelos[4].get("franja").is_none() && w.activo());
    assert_eq!(
        cuentas_de("", &[], foto),
        [["FIN PRÁCTICAS".to_owned(), "04:50".into()]]
    );
}

/// `mini`: sin ella no hay cuentas.
#[test]
fn ajuste_mini() {
    let foto = |t| practicas(HORA + 299.0, t);
    assert_eq!(cuentas_de("", &[], foto).len(), 1);
    assert_eq!(cuentas_de(r#","mini":false"#, &[], foto).len(), 0);
}

/// `miniSession`: la cuenta de la sesión, hasta el último minuto.
#[test]
fn ajuste_mini_de_la_sesion() {
    let foto = |t| practicas(HORA + 299.0, t);
    assert_eq!(cuentas_de(r#","miniSession":false"#, &[], foto).len(), 0);
    let al_final = |t| practicas(HORA + 50.0, t);
    assert_eq!(
        cuentas_de(r#","miniSession":false"#, &[], al_final).len(),
        1
    );
}

/// `miniFinal`: la del último minuto.
#[test]
fn ajuste_mini_del_final() {
    let foto = |t| practicas(HORA + 50.0, t);
    assert_eq!(
        cuentas_de("", &[], foto),
        [["FIN PRÁCTICAS".to_owned(), "00:41".into()]]
    );
    assert_eq!(cuentas_de(r#","miniFinal":false"#, &[], foto).len(), 0);
}

/// `miniCalendar`: la de la próxima carrera del calendario.
#[test]
fn ajuste_mini_del_calendario() {
    let foto = |t| sesion(SessionKind::Race, t);
    let agenda = [carrera("a", HORA + 299.0)];
    assert_eq!(
        cuentas_de("", &agenda, foto),
        [["Spa · GT3 · cal".to_owned(), "04:50".into()]]
    );
    assert_eq!(
        cuentas_de(r#","miniCalendar":false"#, &agenda, foto).len(),
        0
    );
}

/// `miniStart`: los metros hasta la línea.
#[test]
fn ajuste_mini_de_la_salida() {
    let foto = |t| salida(StartPhase::Countdown, Quality::Estimated(119.2), t);
    assert_eq!(
        cuentas_de("", &[], foto),
        [["SALIDA".to_owned(), "≈120 m".into()]]
    );
    assert_eq!(cuentas_de(r#","miniStart":false"#, &[], foto).len(), 0);
}

/// `miniLimit`: de una a tres; se quedan las que antes llegan.
#[test]
fn ajuste_limite_de_cuentas() {
    // Todas dentro del aviso de cinco minutos.
    let agenda = [200.0, 250.0, 220.0, 280.0].map(|s| carrera(&format!("{s}"), HORA + s));
    for (limite, quedan) in [(0, 1), (1, 1), (2, 2), (3, 3), (9, 3)] {
        let mut w = pequeno(&format!(r#","miniLimit":{limite},"durationSeconds":4"#));
        w.agenda(&agenda, HORA);
        // Los cuatro avisos pasan uno detrás de otro.
        let foto = |t| sesion(SessionKind::Race, t);
        let (modelos, _) = rodar(&mut *w, (HORA, HORA + 17.0), foto);
        let cuentas = modelos.last().expect("modelo")["cuentas"]
            .as_array()
            .expect("cuentas")
            .clone();
        let ids: Vec<_> = cuentas.iter().map(|c| c["id"].clone()).collect();
        let antes = ["calendar:200", "calendar:220", "calendar:250"];
        assert_eq!(ids, antes[..quedan], "{limite}");
        let alto = 36.0 * f32::from(u8::try_from(quedan).expect("pocas"))
            + 8.0 * (f32::from(u8::try_from(quedan).expect("pocas")) - 1.0);
        assert_eq!(w.tamano(), (210.0, alto + 22.0));
    }
}

/// `miniSize`: la ventana y la letra crecen a la par.
#[test]
fn ajuste_tamano_de_las_cuentas() {
    let medidor = medidor();
    for (tamano, escala) in [("s", 0.85), ("m", 1.0), ("l", 1.25), ("xxl", 1.0)] {
        let mut w = pequeno(&format!(r#","miniLimit":1,"miniSize":"{tamano}""#));
        let (ancho, alto) = w.tamano();
        assert!((ancho - 210.0 * escala).abs() < 0.01, "{tamano}");
        assert!((alto - 36.0 * escala - 22.0).abs() < 0.01, "{tamano}");
        let foto = |t| practicas(HORA + 299.0, t);
        let (modelos, _) = rodar(&mut *w, (HORA, HORA + 9.0), foto);
        let lote = pintar(&*w, modelos.last().expect("modelo"), &medidor);
        assert_eq!(textos(&lote, &medidor), ["FIN PRÁCTICAS", "04:50"]);
        let letras: Vec<f32> = dibujos(&lote)
            .iter()
            .filter_map(|d| match d {
                Dibujo::Texto { fuente, .. } => Some(fuente.tamano),
                _ => None,
            })
            .collect();
        for (letra, natural) in letras.iter().zip([11.0, 20.0]) {
            assert!((letra - natural * escala).abs() < 0.01, "{tamano}: {letra}");
        }
    }
}

// ----------------------------------------------------------- no vuelve a salir

/// Un aviso dado no se repite, ni en pantalla ni con el pitido: al cambiar un
/// ajuste, al quitar y poner la opción, tras la pausa, con el dato perdido un
/// momento, ni al volver de estar oculto.
#[test]
fn un_aviso_no_vuelve_a_salir() {
    let fin = HORA + 299.0;
    let foto = |t| practicas(fin, t);
    let agenda = [carrera("a", fin)];
    for del_calendario in [false, true] {
        let dado = || {
            let mut w = widget("{}");
            let vista: Box<dyn Fn(f64) -> Snapshot> = if del_calendario {
                w.agenda(&agenda, HORA);
                Box::new(|t| sesion(SessionKind::Race, t))
            } else {
                Box::new(foto)
            };
            let (modelos, suena) = rodar(&mut *w, (HORA, HORA + 10.0), &vista);
            assert_eq!((franjas(&modelos).len(), suena.len()), (1, 1));
            (w, vista)
        };
        let nada = |w: &mut dyn Widget, desde: f64, vista: &dyn Fn(f64) -> Snapshot| {
            let (modelos, suena) = rodar(w, (desde, desde + 12.0), vista);
            assert_eq!(franjas(&modelos).len(), 0, "{:?}", franjas(&modelos));
            assert_eq!(suena.len(), 0);
        };
        for guardado in [
            r#"{"thresholds":[10,5,1]}"#,
            r#"{"style":"carmin"}"#,
            r#"{"durationSeconds":15,"sound":true,"volume":10}"#,
            r#"{"session":false,"calendar":false}"#,
        ] {
            let (mut w, vista) = dado();
            w.ajustar(&ajustado(guardado), idioma(Language::En));
            nada(&mut *w, HORA + 11.0, &*vista);
            w.ajustar(&ajustado("{}"), idioma(Language::Es));
            nada(&mut *w, HORA + 24.0, &*vista);
        }
        for estado in [SourceState::Paused, SourceState::Stale, SourceState::Lost] {
            let (mut w, vista) = dado();
            nada(&mut *w, HORA + 11.0, &|t| con_estado(&vista(t), estado));
            nada(&mut *w, HORA + 24.0, &*vista);
        }
        // Oculto medio minuto: el anfitrión da la última en marcha y la de ahora.
        let (mut w, vista) = dado();
        w.modelo(&vista(HORA + 40.0), en(HORA + 39.0));
        nada(&mut *w, HORA + 40.0, &*vista);
    }
}

/// Otro widget con lo que recuerda el anfitrión: ni el umbral ni la salida que ya
/// estaban dados. Una salida relanzada después es otra.
#[test]
fn quien_lo_sustituye_no_lo_repite() {
    let formacion = |t| salida(StartPhase::Formation, Quality::Unavailable, t);
    let casos: [&dyn Fn(f64) -> Snapshot; 2] = [&|t| practicas(HORA + 299.0, t), &formacion];
    for foto in casos {
        let mut w = widget("{}");
        assert!(se_ve(&w.modelo(&foto(HORA), en(HORA))));
        let dados = w.dados();
        assert_eq!((dados.len(), w.dados().len()), (1, 0));
        let mut otro = widget("{}");
        otro.recordar(&dados);
        let (modelos, suena) = rodar(&mut *otro, (HORA + 2.0, HORA + 14.0), foto);
        assert_eq!((franjas(&modelos).len(), suena.len()), (0, 0));
    }
    let mut otro = widget("{}");
    otro.recordar(&[Dado {
        aviso: "SALIDA/formación".into(),
        hora: 5_000_000,
    }]);
    otro.modelo(
        &salida(StartPhase::Racing, Quality::Unavailable, HORA + 60.0),
        en(HORA + 60.0),
    );
    assert!(se_ve(
        &otro.modelo(&formacion(HORA + 61.0), en(HORA + 61.0))
    ));
}

/// La franja de la pausa cabe entera debajo de las cuentas.
#[test]
fn la_pausa_de_las_cuentas_cabe() {
    let medidor = medidor();
    for tamano in ["s", "m", "l"] {
        let mut w = pequeno(&format!(r#","miniSize":"{tamano}""#));
        let agenda = [200.0, 220.0, 240.0].map(|s| carrera(&format!("{s}"), HORA + s));
        w.agenda(&agenda, HORA);
        let foto = |t| sesion(SessionKind::Race, t);
        rodar(&mut *w, (HORA, HORA + 26.0), foto);
        let pausa = con_estado(&foto(HORA + 26.0), SourceState::Paused);
        let m = w.modelo(&pausa, en(HORA + 26.0));
        let mut escena = Escena::nueva(w.receta(1.0).expect("receta").receta);
        let lote = escena
            .actualizar(&m, Instante(0.0), &medidor)
            .expect("escena");
        // Ninguna capa se sale: la de la franja es la última.
        let bajo = lote.operaciones.iter().filter_map(|o| match o {
            Operacion::Colocar { rect, .. } => Some(rect.y + rect.alto),
            _ => None,
        });
        let bajo = bajo.fold(0.0, f32::max);
        assert!(textos(&lote, &medidor).contains(&"EN PAUSA".to_owned()));
        assert!(bajo <= w.tamano().1 + 0.01, "{tamano}: {bajo}");
    }
}

/// Al acabar, tu puesto en la clase y tu mejor vuelta; sin saberlos, rayas.
#[test]
fn el_final_dice_tu_resultado() {
    let final_con = |vuelta, puesto| {
        let mut fotos = [practicas(HORA + 1200.0, HORA), terminadas(HORA + 0.5)];
        for f in &mut fotos {
            f.state.player = Some(vantare_domain::Player {
                car: CarId(7),
                ..vantare_domain::Player::default()
            });
            f.state.cars = vec![vantare_domain::Car {
                id: CarId(7),
                best_lap_s: vuelta,
                class_position: puesto,
                ..vantare_domain::Car::default()
            }];
        }
        let mut w = widget("{}");
        w.modelo(&fotos[0], en(HORA));
        let m = w.modelo(&fotos[1], en(HORA + 0.5));
        [m["titulo"].clone(), m["valor"].clone()]
    };
    assert_eq!(
        final_con(Quality::Reliable(91.234), Quality::Reliable(3)),
        ["MEJOR VUELTA 1:31.234", "P3"]
    );
    assert_eq!(
        final_con(Quality::Unavailable, Quality::Unavailable),
        ["SIN VUELTA VÁLIDA", "—"]
    );
}

/// Una ventana rehecha con el aviso puesto no lo hace entrar otra vez, y una
/// rehecha después de apagarse no lo enseña.
#[test]
fn rehacer_la_ventana_no_lo_repite() {
    let medidor = medidor();
    let mut w = widget("{}");
    let nada = w.modelo(&sesion(SessionKind::Practice, HORA), en(HORA));
    let foto = |t| practicas(HORA + 300.0, t);
    let (modelos, _) = rodar(&mut *w, (HORA + 1.0, HORA + 12.0), foto);
    let (puesto, apagado) = (&modelos[0], modelos.last().expect("modelo"));
    let fundidos = |lote: &Lote| {
        lote.operaciones
            .iter()
            .filter(|o| {
                matches!(o, Operacion::Animar { propiedad: Propiedad::Opacidad, curva, .. }
                    if (curva.fin - 0.15).abs() < 0.001)
            })
            .count()
    };
    assert_eq!(fundidos(&pintar(&*w, puesto, &medidor)), 0, "rehecha");
    assert_eq!(dibujos(&pintar(&*w, apagado, &medidor)).len(), 0);
    // En la misma ventana sí entra y sale fundido.
    let mut escena = Escena::nueva(w.receta(1.0).expect("receta").receta);
    for (m, t, fundido) in [(&nada, 0.0, 0), (puesto, 1.0, 1), (apagado, 12.0, 1)] {
        let lote = escena.actualizar(m, Instante(t), &medidor).expect("escena");
        assert_eq!(fundidos(&lote), fundido, "{t}");
    }
}

/// Con una carrera lejos en el calendario sigue despierto y avisa solo, sin que
/// lleguen fotos. Al pasar la hora se duerme.
#[test]
fn el_calendario_avisa_sin_fotos() {
    let mut w = widget("{}");
    let foto = sesion(SessionKind::Race, HORA);
    w.modelo(&foto, en(HORA));
    assert!(!w.activo(), "sin nada pendiente, dormido");
    let salida = HORA + 1000.0;
    assert!(w.agenda(&[carrera("a", salida)], HORA));
    // La misma, leída otra vez: la hora baila unos milisegundos.
    assert!(!w.agenda(&[carrera("a", salida + 0.004)], HORA + 0.5));
    w.modelo(&foto, en(HORA));
    let (modelos, suena) = rodar(&mut *w, (HORA + 1.0, salida - 1.0), |_| foto.clone());
    assert_eq!(
        franjas(&modelos),
        ["CALENDARIO · 5 MIN", "CALENDARIO · 1 MIN"]
    );
    assert_eq!(suena.len(), 2);
    assert!(w.activo());
    rodar(&mut *w, (salida, salida + 3.0), |_| foto.clone());
    assert!(!w.activo());
    // Quitada de la agenda en pleno aviso, se quita.
    let mut w = widget("{}");
    w.agenda(&[carrera("a", HORA + 200.0)], HORA);
    assert!(se_ve(&w.modelo(&foto, en(HORA))));
    assert!(w.agenda(&[], HORA + 1.0));
    assert!(!se_ve(&w.modelo(&foto, en(HORA + 1.0))) && !w.activo());
}

/// Sin pausa que lo sostenga: a los 1,5 s sin fotos de la sesión ya no se sabe
/// cuánto queda. El calendario sigue.
#[test]
fn en_pausa_lo_de_la_sesion_se_apaga() {
    let mut w = widget("{}");
    let foto = practicas(HORA + 299.0, HORA);
    assert!(se_ve(&w.modelo(&foto, en(HORA))));
    let pausa = con_estado(&foto, SourceState::Paused);
    let m = w.modelo(&pausa, en(HORA + 0.5));
    assert!(se_ve(&m));
    assert_eq!(m["pausa_texto"], "EN PAUSA");
    assert!(!se_ve(&w.modelo(&pausa, en(HORA + 2.0))));
}

// --------------------------------------------------------------------- datos

/// Una grabación (Studio) lo enseña sin sonar, y sin avisos dice qué es esto.
#[test]
fn la_vista_del_studio_calla() {
    let mut w = widget("{}");
    let foto = |t| {
        let mut f = practicas(HORA + 299.0, t);
        f.origin.source.kind = SourceKind::Replay;
        f
    };
    let (modelos, suena) = rodar(&mut *w, (HORA, HORA + 9.0), foto);
    assert_eq!(
        franjas(&modelos),
        ["FIN PREVISTO · 5 MIN", "AVISOS DE SESIÓN"]
    );
    assert_eq!(suena.len(), 0);
    let m = pequeno("").modelo(
        &{
            let mut f = sesion(SessionKind::Race, HORA);
            f.origin.source.kind = SourceKind::Replay;
            f
        },
        en(HORA),
    );
    assert_eq!(m["cuentas"][0]["rotulo"], "Mini cuenta atrás");
}

/// Sin avisos no se ve nada en pista, tampoco en pausa.
#[test]
fn sin_avisos_no_ocupa_nada() {
    let medidor = medidor();
    for f in [
        sesion(SessionKind::Race, HORA),
        con_estado(&sesion(SessionKind::Race, HORA), SourceState::Paused),
        Snapshot::default(),
    ] {
        for mut w in [widget("{}"), pequeno("")] {
            let m = w.modelo(&f, en(HORA));
            assert_eq!(dibujos(&pintar(&*w, &m, &medidor)).len(), 0);
        }
    }
}

/// La salida: formación, metros a la línea y, sin ellos, una raya.
#[test]
fn la_salida_dice_los_metros_si_los_hay() {
    let mut w = widget("{}");
    w.modelo(&sesion(SessionKind::Race, HORA), en(HORA));
    let paso = |w: &mut dyn Widget, fase, metros, dt: f64| {
        w.modelo(&salida(fase, metros, HORA + dt), en(HORA + dt))
    };
    let m = paso(&mut *w, StartPhase::Formation, Quality::Unavailable, 0.5);
    assert_eq!(
        (&m["franja"], &m["valor"], &m["rotulo"]),
        (
            &json!("VUELTA DE FORMACIÓN"),
            &json!("—"),
            &json!("RESTANTE")
        )
    );
    let m = paso(
        &mut *w,
        StartPhase::Countdown,
        Quality::Reliable(250.0),
        3.0,
    );
    assert_eq!(
        (&m["franja"], &m["valor"], &m["rotulo"]),
        (&json!("SALIDA"), &json!("250 m"), &json!("A LA LÍNEA"))
    );
    let m = paso(&mut *w, StartPhase::Countdown, Quality::Stale(200.0), 3.5);
    assert_eq!(
        (&m["valor"], &m["rotulo"]),
        (&json!("—"), &json!("RESTANTE"))
    );
    let m = paso(&mut *w, StartPhase::Racing, Quality::Unavailable, 4.0);
    assert!(!se_ve(&m));
}

/// Todos los letreros, en los dos idiomas, sin nada cortado ni mezclado.
fn letreros(lengua: Language, estilo: &str) -> Vec<(&'static str, Box<dyn Widget>, Value)> {
    let nuevo = || widget_en(&format!(r#"{{"style":"{estilo}"}}"#), lengua);
    let mut todos: Vec<(&'static str, Box<dyn Widget>, Value)> = Vec::new();
    let mut poner = |nombre, fotos: &[Snapshot], agenda: &[CalendarInput]| {
        let mut w = nuevo();
        w.agenda(agenda, HORA);
        let mut m = Value::Null;
        for f in fotos {
            let t = f.state.session.elapsed_s.current().copied().expect("reloj");
            m = w.modelo(f, en(t));
        }
        assert!(se_ve(&m), "{nombre}");
        todos.push((nombre, w, m));
    };
    let carrera_en_marcha = sesion(SessionKind::Race, HORA);
    let mut qualy = practicas(HORA + 40.0, HORA);
    qualy.state.session.kind = Quality::Reliable(SessionKind::Qualifying);
    let mut fin_de_qualy = terminadas(HORA + 0.5);
    fin_de_qualy.state.session.kind = qualy.state.session.kind.clone();
    let mut siguiente = sesion(SessionKind::Practice, HORA);
    siguiente.state.session.timing.next_kind = Quality::Reliable(SessionKind::Qualifying);
    siguiente.state.session.timing.next_starts_at_s = Quality::Reliable(HORA + 250.0);
    poner("practicas", &[practicas(HORA + 299.0, HORA)], &[]);
    poner("qualy-ultimo-minuto", &[qualy.clone()], &[]);
    poner("siguiente", &[siguiente], &[]);
    poner(
        "practicas-terminadas",
        &[practicas(HORA + 1200.0, HORA), terminadas(HORA + 0.5)],
        &[],
    );
    poner("qualy-terminada", &[qualy, fin_de_qualy], &[]);
    let fase = |f, metros| salida(f, metros, HORA + 0.5);
    poner(
        "formacion",
        &[
            carrera_en_marcha.clone(),
            fase(StartPhase::Formation, Quality::Unavailable),
        ],
        &[],
    );
    poner(
        "salida",
        &[
            carrera_en_marcha.clone(),
            fase(StartPhase::Countdown, Quality::Estimated(1249.0)),
        ],
        &[],
    );
    poner(
        "calendario-y-otro",
        &[carrera_en_marcha],
        &[carrera("a", HORA + 299.0), carrera("b", HORA + 280.0)],
    );
    todos
}

#[test]
fn los_dos_idiomas_enteros() {
    let medidor = medidor();
    let espanol = [
        "PREVISTO",
        "TERMINAD",
        "SALIDA",
        "EMPIEZA",
        "PRÁCTICAS",
        "QUALY ",
        "CARRERA",
        "sesión",
        "VUELTA",
        "RESTANTE",
        "POSICIÓN",
        "puede",
    ];
    for estilo in ["neo", "transparente"] {
        for (_, w, m) in letreros(Language::Es, estilo) {
            dichos(&*w, &m, &medidor);
        }
        for (nombre, w, m) in letreros(Language::En, estilo) {
            let vistos = dichos(&*w, &m, &medidor).join(" | ");
            for palabra in espanol {
                assert!(!vistos.contains(palabra), "{nombre}: {vistos}");
            }
        }
    }
    let w = widget("{}");
    for aviso in [
        "Esperando al simulador",
        "Inicia sesión en Vantare para ver tus overlays",
        "Sign in to Vantare to see your overlays",
    ] {
        assert_eq!(dichos(&*w, &w.sin_datos(aviso), &medidor), [aviso]);
    }
}

// --------------------------------------------------------------- lo que cuesta

/// Con 100 coches y la agenda llena, el aviso y las cuentas.
#[test]
fn cien_coches_a_tiempo() {
    let medidor = medidor();
    let agenda: Vec<_> = (0..256_u32)
        .map(|i| carrera(&format!("{i}"), HORA + 200.0 + f64::from(i)))
        .collect();
    for (nombre, guardado) in [
        ("avisos", "{}"),
        ("cuentas atrás", r#"{"companionFor":"avisos"}"#),
    ] {
        let mut t = HORA;
        let mut empezar = || {
            t = HORA;
            let mut w = widget(guardado);
            w.agenda(&agenda, HORA);
            let e = Escena::nueva(w.receta(1.0).expect("receta").receta);
            (w, e)
        };
        exigir_tope(nombre, (0.5, 2.0), || {
            let (mut w, mut escena) = empezar();
            let fotos: Vec<Arc<Snapshot>> = (0..300_u32)
                .map(|i| {
                    let mut f = practicas(HORA + 299.0, HORA + f64::from(i) / 4.0);
                    let coche = vantare_domain::Car::default();
                    f.state.cars = (0..100_u32)
                        .map(|i| vantare_domain::Car {
                            id: CarId(i),
                            ..coche.clone()
                        })
                        .collect();
                    Arc::new(f)
                })
                .collect();
            let mut ms = Vec::new();
            for (i, f) in (0_u32..).zip(&fotos) {
                let t = HORA + f64::from(i) / 4.0;
                let reloj = std::time::Instant::now();
                let m = w.modelo(f, en(t));
                escena
                    .actualizar(&m, Instante(t), &medidor)
                    .expect("escena");
                ms.push(reloj.elapsed().as_secs_f64() * 1000.0);
            }
            ms.split_off(30)
        });
    }
}

// --------------------------------------------------------------------- fotos

/// Lo que no está en la referencia, para mirarlo: sale con las fotos de
/// `referencia_en_png` (`VANTARE_FOTOS_WIDGET=session-alerts=…`), en `otras`.
#[test]
#[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
fn otras_que_no_estan_en_la_referencia_en_png() {
    let Ok(pedido) = std::env::var("VANTARE_FOTOS_WIDGET") else {
        return;
    };
    let Some(resto) = pedido.strip_prefix("session-alerts=") else {
        return;
    };
    let carpeta = resto.split_once('=').expect("carpeta").1;
    let carpeta = std::path::Path::new(carpeta).join("otras");
    std::fs::create_dir_all(&carpeta).expect("carpeta");
    let lienzo = CapturaSoftware::nueva(Fuentes::Paquete).expect("WARP");
    let guardar = |nombre: &str, w: &dyn Widget, m: &Value, zoom: f32| {
        let lote = Escena::nueva(w.receta(zoom).expect("receta").receta)
            .actualizar(m, Instante(0.0), &lienzo.texto)
            .expect("escena");
        let (ancho, alto) = w.tamano();
        let px = |v: f32| (v * zoom).ceil() as u32;
        let ruta = carpeta.join(format!("{nombre}.png"));
        lienzo
            .capturar(&lote, Instante(30.0), (px(ancho), px(alto)), &ruta)
            .expect("captura");
    };
    for (lengua, sufijo) in [(Language::Es, "es"), (Language::En, "en")] {
        for (nombre, w, m) in letreros(lengua, "neo") {
            guardar(&format!("{nombre}-{sufijo}"), &*w, &m, 1.0);
        }
    }
    for estilo in ["carmin", "limpio", "transparente"] {
        let (_, w, m) = letreros(Language::Es, estilo).remove(0);
        guardar(&format!("aspecto-{estilo}"), &*w, &m, 1.0);
        guardar(&format!("aspecto-{estilo}-150"), &*w, &m, 1.5);
    }
    let mut w = widget("{}");
    let foto = practicas(HORA + 299.0, HORA);
    w.modelo(&foto, en(HORA));
    let m = w.modelo(&con_estado(&foto, SourceState::Paused), en(HORA + 0.5));
    guardar("pausa", &*w, &m, 1.0);
    let m = w.sin_datos("Inicia sesión en Vantare para ver tus overlays");
    guardar("sin-acceso", &*w, &m, 1.0);
    let agenda = [carrera("a", HORA + 60.0), carrera("b", HORA + 290.0)];
    for (nombre, mas) in [
        ("normal", ""),
        ("pequeno", r#","miniSize":"s""#),
        ("grande", r#","miniSize":"l""#),
        ("una", r#","miniLimit":1"#),
        ("carmin", r#","style":"carmin""#),
        ("limpio", r#","style":"limpio""#),
        ("transparente", r#","style":"transparente""#),
    ] {
        let mut w = pequeno(mas);
        w.agenda(&agenda, HORA);
        let foto = |t| practicas(HORA + 299.0, t);
        let (modelos, _) = rodar(&mut *w, (HORA, HORA + 26.0), foto);
        guardar(
            &format!("cuentas-{nombre}"),
            &*w,
            modelos.last().expect("modelo"),
            1.0,
        );
        if nombre == "normal" {
            let pausa = con_estado(&foto(HORA + 26.0), SourceState::Paused);
            let m = w.modelo(&pausa, en(HORA + 26.2));
            guardar("cuentas-pausa", &*w, &m, 1.0);
            guardar("cuentas-150", &*w, &m, 1.5);
        }
    }
}
