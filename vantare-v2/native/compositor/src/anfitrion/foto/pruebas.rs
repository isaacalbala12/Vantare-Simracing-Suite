//! La orden entera, por software (WARP) y con los datos de ejemplo de Studio.
use std::path::PathBuf;

use vantare_domain::SourceState;
use vantare_domain::widget_settings::Kind;

use super::*;
use crate::escena::capas::{CapaId, Color, Dibujo, Operacion, Pintura, Rect};
use crate::widgets::todos;

struct Carpeta(PathBuf);

impl Carpeta {
    fn nueva(nombre: &str) -> Self {
        let ruta =
            std::env::temp_dir().join(format!("vantare-foto-{nombre}-{}", std::process::id()));
        std::fs::create_dir_all(&ruta).expect("carpeta");
        Self(ruta)
    }
    fn dejar(&self, nombre: &str, contenido: impl AsRef<[u8]>) -> String {
        let ruta = self.0.join(nombre);
        std::fs::write(&ruta, contenido).expect("archivo");
        ruta.display().to_string()
    }
    fn ruta(&self, nombre: &str) -> String {
        self.0.join(nombre).display().to_string()
    }
    fn nombres(&self) -> Vec<String> {
        let mut nombres: Vec<_> = std::fs::read_dir(&self.0)
            .expect("carpeta")
            .map(|e| e.expect("entrada").file_name().display().to_string())
            .collect();
        nombres.sort();
        nombres
    }
}

impl Drop for Carpeta {
    fn drop(&mut self) {
        let _barrida = std::fs::remove_dir_all(&self.0);
    }
}

fn ejemplo(tipo: Kind) -> String {
    let ruta = Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("../ui/fixtures")
        .join(format!("{}.snapshot.json", tipo.name()));
    std::fs::read_to_string(&ruta).unwrap_or_else(|e| panic!("{}: {e}", ruta.display()))
}

fn pedir(args: &[&str]) -> Result<(), Fallo> {
    hacer(&args.iter().map(OsString::from).collect::<Vec<_>>())
}

fn codigo(args: &[&str]) -> u8 {
    pedir(args).expect_err("tenía que fallar").codigo
}

fn lados(png: &str) -> (u32, u32) {
    let bytes = std::fs::read(png).expect("PNG");
    let lado = |en: usize| u32::from_be_bytes(bytes[en..en + 4].try_into().expect("lado"));
    (lado(16), lado(20))
}

#[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
fn natural(tipo: Kind, ajustes: &Settings, escala: f32, aviso: bool) -> (u32, u32) {
    let mut widget = (definicion(tipo).expect("registrado").nuevo)();
    widget.ajustar(ajustes, Preferences::default());
    widget.completar(true);
    let (ancho, alto) = widget.tamano();
    let alto = if aviso { alto } else { alto - 22.0 };
    (
        (ancho * escala).round() as u32,
        (alto * escala).round() as u32,
    )
}

#[test]
fn todos_los_tipos_y_aspectos_salen_a_su_tamano_y_sin_dejar_restos() {
    for d in todos() {
        let c = Carpeta::nueva(d.tipo.name());
        let foto = c.dejar("foto.json", ejemplo(d.tipo));
        for (i, aspecto) in ["vantare", "eficiencia"].into_iter().enumerate() {
            let con = format!(r#"{{"designSystem":"{aspecto}"}}"#);
            let escala = ["1", "1.5"][i];
            let (ajustes, salida) = (c.dejar("a.json", &con), c.ruta(&format!("{aspecto}.png")));
            pedir(&[
                "--widget",
                d.tipo.name(),
                "--settings",
                &ajustes,
                "--scale",
                escala,
                "--output",
                &salida,
                "--snapshot",
                &foto,
            ])
            .unwrap_or_else(|e| panic!("{:?} {aspecto}: {e}", d.tipo));
            let con = format!(r#"{{"kind":"{}",{}"#, d.tipo.name(), &con[1..]);
            let de: Settings = serde_json::from_str(&con).expect("ajustes");
            assert_eq!(
                lados(&salida),
                natural(d.tipo, &de, escala.parse().expect("escala"), false),
                "{:?} {aspecto}",
                d.tipo
            );
        }
        assert_eq!(
            c.nombres(),
            ["a.json", "eficiencia.png", "foto.json", "vantare.png"]
        );
    }
}

#[test]
fn el_hueco_del_aviso_de_pausa_solo_sale_con_su_aviso() {
    let mut foto = vantare_ipc::snapshot_from_saved_json(&ejemplo(Kind::Relative)).expect("foto");
    let ajustes = Settings::default_for(Kind::Relative);
    let marcha = Arc::new(foto.clone());
    foto.state.source_state = SourceState::Paused;
    let pausa = Arc::new(foto);
    let prefs = Preferences::default();
    let pixeles = |fotos: &[(u64, Arc<Snapshot>)]| {
        let cuadro = Cuadro::preparar(&ajustes, prefs, fotos, 0.1, true, true).expect("cuadro");
        cuadro.pixeles(1.0).expect("tamaño")
    };
    assert_eq!(
        pixeles(&[(0, marcha.clone())]),
        natural(Kind::Relative, &ajustes, 1.0, false)
    );
    assert_eq!(
        pixeles(&[(0, marcha), (100, pausa)]),
        natural(Kind::Relative, &ajustes, 1.0, true)
    );
}

/// En vivo sin derecho: la foto no enseña más que la pista (`--completo false`).
#[test]
fn sin_pagar_la_foto_no_lleva_lo_de_pago() {
    let mut carrera = crate::datos::fuente::fotos_de_escena(include_str!(
        "../../widgets/fuel_strategy/llego.scene.json"
    ))
    .expect("escena")
    .remove(0);
    carrera.state.driving_situation = vantare_domain::DrivingSituation::OnTrack;
    let fotos = [(0, Arc::new(carrera))];
    let ajustes = Settings::default_for(Kind::FuelStrategy);
    let talla = |mas: &[&str]| {
        let base = [
            "--widget",
            "fuel-strategy",
            "--settings",
            "a.json",
            "--output",
            "a.png",
        ];
        let args: Vec<_> = base.iter().chain(mas).map(OsString::from).collect();
        let pedido = Pedido::leer(&args).expect("pedido");
        Cuadro::preparar(
            &ajustes,
            Preferences::default(),
            &fotos,
            0.0,
            true,
            pedido.completo,
        )
        .expect("cuadro")
        .modelo["talla"]
            .clone()
    };
    assert_eq!(talla(&[]), "completa");
    assert_eq!(talla(&["--completo", "false"]), "gratis");
}

/// Un círculo naranja al 50 %: por dentro y en el filo, el color es el mismo y
/// solo cambia la transparencia.
#[test]
fn el_color_de_lo_semitransparente_sale_sin_multiplicar() {
    let c = Carpeta::nueva("color");
    let lienzo = CapturaSoftware::nueva(Fuentes::Paquete).expect("WARP");
    let (id, rect) = (
        CapaId(1),
        Rect {
            x: 0.0,
            y: 0.0,
            ancho: 40.0,
            alto: 40.0,
        },
    );
    let lote = Lote {
        operaciones: vec![
            Operacion::Crear {
                id,
                padre: None,
                orden: 0,
            },
            Operacion::Colocar { id, rect },
            Operacion::Pintar {
                id,
                dibujos: vec![Dibujo::Rect {
                    rect,
                    radios: [20.0; 4],
                    relleno: Some(Pintura::Solido(Color {
                        r: 1.0,
                        g: 0.5,
                        b: 0.0,
                        a: 0.5,
                    })),
                    borde: None,
                }],
            },
        ],
    };
    let salida = c.0.join("foto.png");
    png::publicar(&salida, (40, 40), |ruta| {
        lienzo
            .capturar_a_escala(&lote, Instante(0.0), (40, 40), 1.0, ruta)
            .map_err(Fallo::captura)
    })
    .expect("foto");
    let bgra = png::leer(&salida, (40, 40)).expect("PNG");
    let centro = &bgra[(20 * 40 + 20) * 4..][..4];
    assert!(
        centro[2] >= 254 && centro[3].abs_diff(128) <= 1,
        "{centro:?}"
    );
    // Con muy poca transparencia no quedan cifras para el color.
    let filo: Vec<_> = bgra
        .as_chunks::<4>()
        .0
        .iter()
        .filter(|p| (30..120).contains(&p[3]))
        .collect();
    assert!(filo.len() > 20, "{} píxeles de filo", filo.len());
    for p in filo {
        let bien = p[0] == 0 && p[1].abs_diff(128) <= 5 && p[2] >= 250;
        assert!(bien, "{p:?}");
    }
    assert_eq!(bgra[..4], [0; 4], "fuera del círculo no hay nada");
}

#[test]
fn lo_que_no_vale_da_su_codigo_y_no_deja_foto() {
    let c = Carpeta::nueva("malo");
    let (ajustes, foto) = (
        c.dejar("a.json", "{}"),
        c.dejar("foto.json", ejemplo(Kind::Relative)),
    );
    let salida = c.ruta("foto.png");
    let con = |cambio: &[(&str, &str)]| {
        let mut args = vec![
            ("--widget", "relative"),
            ("--settings", ajustes.as_str()),
            ("--snapshot", foto.as_str()),
            ("--output", salida.as_str()),
        ];
        for (clave, valor) in cambio {
            args.retain(|(c, _)| c != clave);
            if !valor.is_empty() {
                args.push((clave, valor));
            }
        }
        codigo(&args.iter().flat_map(|(c, v)| [*c, *v]).collect::<Vec<_>>())
    };
    let grande = |n: usize| " ".repeat(n);
    let hondo = "[".repeat(200_000);
    for (que, cambio) in [
        ("widget", ("--widget", "nada")),
        ("escala", ("--scale", "2")),
        ("escala NaN", ("--scale", "NaN")),
        ("clave", ("--otra", "x")),
        ("tiempo", ("--at-ms", "60001")),
        ("hora", ("--wall-ms", "18446744073709551615")),
        ("movimiento", ("--motion", "si")),
        ("salida", ("--output", "foto.jpg")),
        ("sin ajustes", ("--settings", "")),
        ("ajustes que no están", ("--settings", &c.ruta("no.json"))),
        (
            "ajustes de otro",
            ("--settings", &c.dejar("b.json", r#"{"kind":"radar"}"#)),
        ),
        (
            "ajustes que no son objeto",
            ("--settings", &c.dejar("c.json", "[]")),
        ),
        (
            "ajustes de otro tipo",
            ("--settings", &c.dejar("d.json", r#"{"rangeAhead":"x"}"#)),
        ),
        (
            "ajustes sin fondo",
            ("--settings", &c.dejar("e.json", &hondo)),
        ),
        (
            "ajustes enormes",
            (
                "--settings",
                &c.dejar("f.json", "{}".to_owned() + &grande(1024 * 1024)),
            ),
        ),
        ("foto cortada", ("--snapshot", &c.dejar("g.json", "{\"ve"))),
        ("foto sin fondo", ("--snapshot", &c.dejar("h.json", &hondo))),
        (
            "foto enorme",
            (
                "--snapshot",
                &c.dejar("i.json", ejemplo(Kind::Relative) + &grande(8 * 1024 * 1024)),
            ),
        ),
        (
            "foto que es carpeta",
            ("--snapshot", &c.0.display().to_string()),
        ),
    ] {
        assert_eq!(con(&[cambio]), 2, "{que}");
    }
    assert_eq!(
        con(&[("--snapshot", "")]),
        3,
        "sin datos no se inventa nada"
    );
    assert_eq!(con(&[("--output", &c.ruta("no/foto.png"))]), 5);
    let hecha = c.dejar("hecha.png", "OTRA FOTO");
    assert_eq!(con(&[("--output", &hecha)]), 5);
    assert_eq!(std::fs::read(&hecha).expect("sigue"), b"OTRA FOTO");
    assert!(!Path::new(&salida).exists());
    assert_eq!(codigo(&["--widget"]), 2);
    assert_eq!(codigo(&[]), 2);
}

/// De aquí sabe el Hub qué tipos pinta el motor.
#[test]
fn el_widget_que_no_tiene_lo_dice_sin_leer_la_foto() {
    let c = Carpeta::nueva("sin-widget");
    let (ajustes, salida) = (c.dejar("a.json", "{}"), c.ruta("foto.png"));
    for tipo in Kind::ALL {
        let codigo = codigo(&[
            "--widget",
            tipo.name(),
            "--settings",
            &ajustes,
            "--snapshot",
            &c.ruta("no.json"),
            "--output",
            &salida,
        ]);
        let tiene = definicion(*tipo).is_some();
        assert_eq!(codigo, if tiene { 2 } else { 7 }, "{tipo:?}");
    }
    assert_eq!(
        Fallo::sin_widget().to_string().split(' ').next(),
        Some("UNSUPPORTED_WIDGET")
    );
}

#[test]
fn una_secuencia_se_mira_en_la_ultima_foto_y_no_sale_de_su_carpeta() {
    let c = Carpeta::nueva("secuencia");
    c.dejar("foto.json", ejemplo(Kind::Delta));
    let disposicion = c.dejar(
        "layout.json",
        r#"{"version":1,"instances":[{"id":"uno","x":1,"y":2,"settings":{"kind":"delta"}},{"id":"dos","x":1,"y":2,"settings":{"kind":"radar"}}]}"#,
    );
    let salida = c.ruta("foto.png");
    let con = |filas: &str, mas: &[&str]| {
        let lista = c.dejar("lista.tsv", filas);
        let mut args = vec!["--layout", &disposicion, "--sequence", &lista];
        args.extend(["--output", &salida]);
        args.extend(mas);
        pedir(&args).map_err(|f| f.codigo)
    };
    let bien = "0\tfoto.json\n0\tfoto.json\n400\tfoto.json\n";
    for filas in [
        "",
        "0 foto.json",
        "5\tfoto.json\n4\tfoto.json",
        "60001\tfoto.json",
        "0\t../foto.json",
        "0\tC:/Windows/win.ini",
        "0\t//servidor/foto.json",
        "0\tfoto.json:otra",
    ] {
        assert_eq!(con(filas, &["--instance", "uno"]), Err(2), "{filas:?}");
    }
    assert_eq!(
        con(&"0\tfoto.json\n".repeat(257), &["--instance", "uno"]),
        Err(2)
    );
    assert_eq!(con(bien, &[]), Err(2), "hay dos y no se dice cuál");
    assert_eq!(con(bien, &["--instance", "tres"]), Err(2));
    assert_eq!(con(bien, &["--instance", "uno", "--at-ms", "399"]), Err(2));
    assert_eq!(
        con(
            bien,
            &["--instance", "uno", "--at-ms", "500", "--motion", "true"]
        ),
        Ok(())
    );
    assert_eq!(
        lados(&salida),
        natural(Kind::Delta, &Settings::default_for(Kind::Delta), 1.0, false)
    );
}
