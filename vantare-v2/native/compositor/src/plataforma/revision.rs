//! Revisión independiente (#3048): cada prueba describe lo que debería pasar en
//! el PC de un piloto. Sin ventanas y sin `DComp`; Direct2D solo por WARP.
#![allow(
    clippy::cast_possible_truncation,
    clippy::cast_precision_loss,
    clippy::cast_sign_loss,
    clippy::too_many_lines
)]
use super::{Bucle, Error, Modo, Opciones, Plataforma, Resultado, Texto, validar, ventana};
use crate::datos::conducta::sin_movimiento;
use crate::datos::{
    disposicion, fuente,
    modelo::{Ajustes, Memoria, modelo},
    recursos,
};
use crate::escena::{
    Escena,
    capas::{Alineacion, CapaId, Color, Fuente, Instante, Lote, Operacion, Rect},
};
use std::collections::BTreeMap;
use vantare_domain::format::{Language, Preferences};
use vantare_domain::widget_settings::look::Look;
use vantare_domain::widget_settings::relative::{Settings, vantare_template};
use vantare_domain::{Car, CarId, Quality, Snapshot, SourceState};
use vantare_ipc::layout::Layout;

fn texto() -> Texto {
    Texto::nuevo(super::Fuentes::Paquete).expect("DirectWrite")
}

fn demo() -> Snapshot {
    fuente::fotos_de_escena(fuente::DEMO)
        .expect("demo")
        .remove(0)
}

fn escena(ajustes: &Ajustes) -> Escena {
    Escena::nueva(
        recursos::receta_de(ajustes, ajustes.zoom)
            .expect("receta")
            .receta,
    )
}

fn ajustes(settings: &Settings) -> Ajustes {
    Ajustes::de(settings, Preferences::default())
}

/// Parrilla de `n` coches con el jugador en medio y todos a `paso` segundos.
fn parrilla(n: u32, paso: f64) -> Snapshot {
    let mut foto = demo();
    let yo = foto.state.player_car().expect("jugador").clone();
    foto.state.cars = (0..n)
        .map(|i| {
            let mut coche: Car = yo.clone();
            if i != n / 2 {
                coche.id = CarId(10_000 + i);
                coche.driver.name = format!("Piloto Apellido{i}");
                coche.relative_s = Quality::Reliable((f64::from(n / 2) - f64::from(i)) * paso);
            }
            coche.position = Quality::Reliable(i + 1);
            coche.class_position = Quality::Reliable(i + 1);
            coche
        })
        .collect();
    foto
}

/// Lo que hace el bucle principal en pausa cuando Studio cambia los ajustes:
/// `memoria.pintar` con los nuevos y `Lienzo::rehacer` con su receta.
fn cambiar_en_pausa(antes: &Settings, despues: &Settings) -> (serde_json::Value, Ajustes) {
    let (antes, despues) = (ajustes(antes), ajustes(despues));
    let mut foto = demo();
    let mut memoria = Memoria::default();
    memoria.pintar(&foto, &antes, 0.0);
    foto.state.source_state = SourceState::Paused;
    memoria.pintar(&foto, &antes, 0.1);
    (memoria.pintar(&foto, &despues, 0.2), despues)
}

/// Pausa + cambiar de aspecto en Studio. Ni `rehacer` ni el segundo intento del
/// bucle (`Lienzo::nuevo` + `pintar(&m)`) aceptan el modelo: el proceso sale.
#[test]
fn en_pausa_cambiar_de_aspecto_se_puede_pintar() {
    let mut fallos = Vec::new();
    for (antes, despues) in [
        (Settings::default(), Settings::eficiencia()),
        (Settings::eficiencia(), Settings::default()),
    ] {
        let (m, nuevos) = cambiar_en_pausa(&antes, &despues);
        if let Err(e) = escena(&nuevos).actualizar(&m, Instante(1.0), &texto()) {
            fallos.push(format!(
                "{:?} -> {:?}: {e}",
                antes.design_system, despues.design_system
            ));
        }
    }
    assert!(fallos.is_empty(), "{fallos:#?}");
}

#[test]
fn en_pausa_cambiar_el_numero_de_filas_se_ve() {
    let despues = Settings {
        range_ahead: 6,
        range_behind: 6,
        ..Settings::default()
    };
    let (m, nuevos) = cambiar_en_pausa(&Settings::default(), &despues);
    assert_eq!(
        m["filas"].as_array().map(Vec::len),
        Some(nuevos.huecos()),
        "la tabla sigue con las filas de antes"
    );
}

/// Parrilla llena: más de 64 coches a menos de 10 s.
#[test]
fn una_parrilla_de_104_coches_se_pinta() {
    let a = ajustes(&Settings {
        columns: Some(vantare_template("expanded")),
        class_scope: "all".into(),
        ..Settings::default()
    });
    assert!(a.tira);
    let t = texto();
    for n in [40, 62, 64, 65, 80, 104] {
        let foto = parrilla(n, 0.18);
        let hecho = escena(&a).actualizar(&modelo(&foto, &a), Instante(1.0), &t);
        assert!(hecho.is_ok(), "{n} coches: {}", hecho.expect_err("error"));
    }
}

/// Lo mismo con todas las filas y la parrilla que LMU admite hoy, y el pelotón
/// entero cambiando en cada foto (cámara de espectador, vuelta al garaje).
#[test]
fn cambiar_de_coche_observado_en_plena_parrilla_no_agota_las_capas() {
    let a = ajustes(&Settings {
        columns: Some(vantare_template("expanded")),
        class_scope: "all".into(),
        range_ahead: 8,
        range_behind: 8,
        ..Settings::default()
    });
    let t = texto();
    for hz in [2.0_f64, 5.0, 10.0, 30.0] {
        let mut e = escena(&a);
        for i in 0..30_u32 {
            let mut foto = parrilla(62, 0.3);
            // Otro coche observado: la tabla y la tira son de otros coches.
            for c in &mut foto.state.cars {
                if c.id.0 >= 10_000 {
                    c.id = CarId(c.id.0 + (i % 2) * 1000);
                }
            }
            let hecho = e.actualizar(&modelo(&foto, &a), Instante(1.0 + f64::from(i) / hz), &t);
            assert!(
                hecho.is_ok(),
                "a {hz} cambios/s, foto {i}: {}",
                hecho.expect_err("error")
            );
        }
    }
}

fn capas_de(lote: &Lote, capas: &mut BTreeMap<CapaId, (Option<CapaId>, Rect)>) {
    for op in &lote.operaciones {
        match op {
            Operacion::Crear { id, padre, .. } => {
                capas.insert(
                    *id,
                    (
                        *padre,
                        Rect {
                            x: 0.0,
                            y: 0.0,
                            ancho: 1.0,
                            alto: 1.0,
                        },
                    ),
                );
            }
            Operacion::Colocar { id, rect } => {
                capas.get_mut(id).expect("capa").1 = *rect;
            }
            Operacion::Quitar { id } => {
                let mut fuera = vec![*id];
                while let Some(id) = fuera.pop() {
                    capas.remove(&id);
                    fuera.extend(
                        capas
                            .iter()
                            .filter(|(_, (p, _))| *p == Some(id))
                            .map(|(h, _)| *h),
                    );
                }
            }
            _ => {}
        }
    }
}

struct Azar(u64);
impl Azar {
    fn n(&mut self, n: u64) -> u64 {
        self.0 ^= self.0 << 13;
        self.0 ^= self.0 >> 7;
        self.0 ^= self.0 << 17;
        self.0 % n
    }
}

const NOMBRES: [&str; 14] = [
    "",
    " ",
    "佐藤 琢磨",
    "محمد بن سليم",
    "אורי",
    "🏎️👨‍👩‍👧‍👦🇪🇸 Player",
    "a\u{0}b\nc\td",
    "ẞẞẞẞ ŉŉŉ",
    "Z̸̢̛͎͖a̶l̷g̴o̵",
    "\u{202e}atleuv",
    "\u{feff}\u{200b}\u{200d}",
    "Maximiliano Alejandro Fernández-Ordóñez de Todos los Santos y Más",
    "ไทย กรุงเทพ",
    "\u{fffd}\u{fffd}\u{10ffff}",
];

/// Historias al azar: NaN, tiempos negativos, sin jugador, números repetidos,
/// nombres raros, apariciones a medias. Cualquier error del motor cierra el
/// programa (`rehacer` + un único reintento con el mismo modelo).
#[test]
fn historias_al_azar_nunca_cierran_el_programa() {
    let t = texto();
    let aspectos = [
        Settings::default(),
        Settings::eficiencia(),
        Settings {
            columns: Some(vantare_template("expanded")),
            class_scope: "all".into(),
            range_ahead: 8,
            range_behind: 8,
            ..Settings::default()
        },
    ];
    let mut fallos = BTreeMap::<String, usize>::new();
    for historia in 1..=60_u64 {
        let mut z = Azar(historia.wrapping_mul(0x9E37_79B9_7F4A_7C15));
        let a = ajustes(&aspectos[z.n(3) as usize]);
        let mut e = escena(&a);
        let mut memoria = Memoria::default();
        let mut capas = BTreeMap::new();
        let mut ahora = 100.0;
        let mut oculto = false;
        memoria.reducida = z.n(5) == 0;
        let n = [0, 1, 2, 20, 60][z.n(5) as usize];
        let mut foto = parrilla(n.max(1), 0.4);
        if n == 0 {
            foto.state.cars.clear();
        }
        for _ in 0..80 {
            ahora += [0.004, 0.033, 0.12, 0.5, 3.0][z.n(5) as usize];
            for c in &mut foto.state.cars {
                match z.n(24) {
                    0 => c.relative_s = Quality::Reliable(f64::NAN),
                    1 => c.relative_s = Quality::Reliable(f64::INFINITY),
                    2 => c.relative_s = Quality::Unavailable,
                    3 => c.relative_s = Quality::Reliable(z.n(400) as f64 / 10.0 - 20.0),
                    4 => c.best_lap_s = Quality::Reliable(-5.0),
                    5 => c.last_lap_s = Quality::Reliable(f64::NEG_INFINITY),
                    6 => c.driver.name = NOMBRES[z.n(14) as usize].into(),
                    7 => c.number = NOMBRES[z.n(14) as usize].into(),
                    8 => c.vehicle = NOMBRES[z.n(14) as usize].into(),
                    9 => c.in_pits = Quality::Reliable(z.n(2) == 0),
                    10 => c.relative_laps = Quality::Reliable(z.n(9) as i32 - 4),
                    11 => c.relative_trend_s_per_lap = Quality::Reliable(-1.0e6),
                    12 => c.safety_rating = Quality::Reliable(f64::NAN),
                    13 => c.class = None,
                    _ => {}
                }
            }
            foto.state.source_state = match z.n(20) {
                0 => SourceState::Paused,
                1 => SourceState::Lost,
                2 => SourceState::Stale,
                3 => SourceState::Waiting,
                _ => SourceState::Live,
            };
            if z.n(8) == 0 {
                oculto = !oculto;
            }
            let mut m = memoria.pintar(&foto, &a, ahora);
            m["en_garaje"] = serde_json::json!(oculto);
            let resultado = if z.n(4) == 0 {
                e.avanzar(Instante(ahora))
            } else {
                e.actualizar(&m, Instante(ahora), &t)
            };
            let mut lote = match resultado {
                Ok(l) => l,
                Err(error) => {
                    *fallos.entry(format!("escena: {error}")).or_default() += 1;
                    break;
                }
            };
            if memoria.reducida {
                lote = sin_movimiento(lote);
            }
            if let Some(error) = t
                .tomar_error_medicion()
                .or_else(|| validar::lote(&t, capas.clone(), &lote).err())
            {
                *fallos.entry(format!("plataforma: {error}")).or_default() += 1;
                break;
            }
            capas_de(&lote, &mut capas);
        }
    }
    assert!(fallos.is_empty(), "{fallos:#?}");
}

/// Repite `pasos` cambios del modelo y devuelve los lotes que la plataforma
/// rechaza: el bucle suelta el Relative y rehace la ventana en cada uno.
fn rechazos(
    a: &Ajustes,
    historias: u64,
    mut cambio: impl FnMut(&mut Azar, u32) -> (f64, serde_json::Value),
) -> Vec<String> {
    let t = texto();
    let mut fallos = Vec::new();
    for historia in 1..=historias {
        let mut z = Azar(historia.wrapping_mul(0x9E37_79B9_7F4A_7C15));
        let mut e = escena(a);
        let (mut capas, mut ahora) = (BTreeMap::new(), 100.0);
        for i in 0..60 {
            let (espera, m) = cambio(&mut z, i);
            ahora += espera;
            let lote = match e.actualizar(&m, Instante(ahora), &t) {
                Ok(lote) => lote,
                Err(error) => {
                    fallos.push(format!("historia {historia}, foto {i}: {error}"));
                    break;
                }
            };
            if let Err(error) = validar::lote(&t, capas.clone(), &lote) {
                let mut detalle = String::new();
                for op in &lote.operaciones {
                    if let Operacion::Animar {
                        propiedad, curva, ..
                    } = op
                        && let Ok((min, max)) = super::tiempo::rango(curva)
                        && (min < -0.01 || max > 1.01)
                        && *propiedad == crate::escena::capas::Propiedad::Opacidad
                    {
                        detalle = format!(" (opacidad de {min:.3} a {max:.3})");
                    }
                }
                fallos.push(format!(
                    "historia {historia}, foto {i} (+{espera:.3} s): {error}{detalle}"
                ));
                break;
            }
            capas_de(&lote, &mut capas);
        }
    }
    fallos
}

/// Lo que pasa en cada carrera: un coche en el borde de la tabla entra y sale
/// entre fotos (33 ms) mientras su fila aún se está fundiendo.
#[test]
fn un_coche_que_entra_y_sale_de_la_tabla_no_rompe_la_ventana() {
    let mut fallos = Vec::new();
    for (nombre, settings) in [
        ("Vantare", Settings::default()),
        ("Eficiencia", Settings::eficiencia()),
    ] {
        let a = ajustes(&settings);
        let vistas: Vec<_> = [40, 41]
            .map(|n| {
                let mut foto = parrilla(40, 0.5);
                if n == 41 {
                    // El de delante del todo es otro.
                    foto.state.cars[17].relative_s = Quality::Reliable(9.0);
                }
                modelo(&foto, &a)
            })
            .into();
        fallos.extend(
            rechazos(&a, 40, |z, _| {
                (0.033 * (1 + z.n(6)) as f64, vistas[z.n(2) as usize].clone())
            })
            .into_iter()
            .map(|f| format!("{nombre}: {f}")),
        );
    }
    assert!(fallos.is_empty(), "{} de 80: {fallos:#?}", fallos.len());
}

/// Ocultar y mostrar (bandeja, Studio, entrar y salir de pista) a medias.
#[test]
fn ocultar_y_mostrar_seguido_no_rompe_la_ventana() {
    let mut fallos = Vec::new();
    for (nombre, settings) in [
        ("Vantare", Settings::default()),
        ("Eficiencia", Settings::eficiencia()),
    ] {
        let a = ajustes(&settings);
        let vistas = [false, true].map(|oculto| {
            let mut m = modelo(&demo(), &a);
            m["en_garaje"] = serde_json::json!(oculto);
            m
        });
        fallos.extend(
            rechazos(&a, 40, |z, i| {
                (
                    0.033 * (1 + z.n(8)) as f64,
                    vistas[(i % 2) as usize].clone(),
                )
            })
            .into_iter()
            .map(|f| format!("{nombre}: {f}")),
        );
    }
    assert!(fallos.is_empty(), "{} de 80: {fallos:#?}", fallos.len());
}

/// Todos los tamaños que admite la disposición, en los dos aspectos.
#[test]
fn cualquier_tamano_que_studio_admite_tiene_receta() {
    let t = texto();
    let foto = demo();
    let mut fallos = Vec::new();
    for settings in [Settings::default(), Settings::eficiencia()] {
        let mut a = ajustes(&settings);
        let natural = crate::datos::diseno::ancho(&a);
        for ancho in [
            vantare_domain::geometry::MIN_SIZE.0,
            60.0,
            120.0,
            300.0,
            1000.0,
            2000.0,
            vantare_domain::geometry::MAX_SIZE.0,
        ] {
            a.zoom = ancho / natural;
            match recursos::receta_de(&a, a.zoom) {
                Err(e) => fallos.push(format!("{:?} {ancho}: receta: {e:.200}", a.aspecto)),
                Ok(carga) => {
                    let mut e = Escena::nueva(carga.receta);
                    match e.actualizar(&modelo(&foto, &a), Instante(1.0), &t) {
                        Err(e) => fallos.push(format!("{:?} {ancho}: {e}", a.aspecto)),
                        Ok(lote) => {
                            if let Err(e) = validar::lote(&t, BTreeMap::new(), &lote) {
                                fallos.push(format!("{:?} {ancho}: {e}", a.aspecto));
                            }
                        }
                    }
                }
            }
        }
    }
    assert!(fallos.is_empty(), "{fallos:#?}");
}

/// Un cambio de una sola cifra no debe volver a maquetar la tabla entera.
#[test]
fn con_muchas_filas_una_foto_no_vuelve_a_maquetar_todo_el_texto() {
    for (nombre, settings) in [
        ("de fábrica", Settings::default()),
        (
            "17 filas y todas las columnas",
            Settings {
                columns: Some(vantare_template("expanded")),
                class_scope: "all".into(),
                range_ahead: 8,
                range_behind: 8,
                ..Settings::default()
            },
        ),
    ] {
        let a = ajustes(&settings);
        let t = texto();
        let mut e = escena(&a);
        let mut foto = parrilla(40, 0.9);
        let mut capas = BTreeMap::new();
        for i in 0..20_u32 {
            // Solo cambia un coche entre fotos.
            foto.state.cars[19].relative_s = Quality::Reliable(1.0 + f64::from(i) / 10.0);
            if i == 10 {
                t.creadas.set(0);
            }
            let lote = e
                .actualizar(&modelo(&foto, &a), Instante(f64::from(i)), &t)
                .expect("escena");
            validar::lote(&t, capas.clone(), &lote).expect("lote");
            capas_de(&lote, &mut capas);
        }
        let por_foto = t.creadas.get() / 10;
        println!("{nombre}: {por_foto} maquetas nuevas por foto");
        assert!(
            por_foto <= 10,
            "{nombre}: {por_foto} maquetas nuevas por foto"
        );
    }
}

/// Códigos con los que Windows avisa de que la gráfica se ha perdido
/// (`GetDeviceRemovedReason`): todos deben reconstruir y seguir.
#[test]
fn toda_perdida_de_la_grafica_se_reconoce() {
    use windows::Win32::Graphics::Dxgi;
    let mut fallos = Vec::new();
    for (nombre, codigo) in [
        ("DEVICE_REMOVED", Dxgi::DXGI_ERROR_DEVICE_REMOVED),
        ("DEVICE_RESET", Dxgi::DXGI_ERROR_DEVICE_RESET),
        ("DEVICE_HUNG", Dxgi::DXGI_ERROR_DEVICE_HUNG),
        (
            "DRIVER_INTERNAL_ERROR",
            Dxgi::DXGI_ERROR_DRIVER_INTERNAL_ERROR,
        ),
    ] {
        if !matches!(
            Error::from(windows::core::Error::from(codigo)),
            Error::DispositivoPerdido
        ) {
            fallos.push(nombre);
        }
    }
    assert!(fallos.is_empty(), "no se reconocen: {fallos:?}");
}

/// Un glifo árabe suelto debe caer dentro de su caja, no a su derecha.
#[test]
fn el_texto_de_derecha_a_izquierda_cae_en_su_sitio() -> Resultado<()> {
    use windows::Win32::Graphics::Direct2D::{
        Common::{D2D_SIZE_U, D2D1_ALPHA_MODE_PREMULTIPLIED, D2D1_COLOR_F, D2D1_PIXEL_FORMAT},
        D2D1_BITMAP_OPTIONS_CANNOT_DRAW, D2D1_BITMAP_OPTIONS_CPU_READ, D2D1_BITMAP_OPTIONS_TARGET,
        D2D1_BITMAP_PROPERTIES1, D2D1_DEVICE_CONTEXT_OPTIONS_NONE, D2D1_DRAW_TEXT_OPTIONS_NONE,
        D2D1_MAP_OPTIONS_READ, D2D1CreateDevice,
    };
    let com = unsafe {
        windows::Win32::System::Com::CoInitializeEx(
            None,
            windows::Win32::System::Com::COINIT_APARTMENTTHREADED,
        )
    };
    com.ok()?;
    let t = texto();
    let fuente = Fuente {
        familia: "Inter".into(),
        peso: 600,
        tamano: 20.0,
        interletra: 0.0,
        interlinea: 28.0,
        tabulares: true,
        mayusculas: false,
    };
    let blanco = Color {
        r: 1.0,
        g: 1.0,
        b: 1.0,
        a: 1.0,
    };
    let (w, h) = (300_u32, 40_u32);
    let caja = Rect {
        x: 20.0,
        y: 4.0,
        ancho: 260.0,
        alto: 28.0,
    };
    let formato = D2D1_PIXEL_FORMAT {
        format: windows::Win32::Graphics::Dxgi::Common::DXGI_FORMAT_B8G8R8A8_UNORM,
        alphaMode: D2D1_ALPHA_MODE_PREMULTIPLIED,
    };
    // Columnas con tinta: con el pintor propio y con el de Direct2D.
    let columnas = |cadena: &str, propio: bool| -> Resultado<Vec<bool>> {
        // SAFETY: WARP, sin ventana, todo en el hilo de la prueba.
        unsafe {
            let d2d = D2D1CreateDevice(&super::crear_dxgi(true)?, None)?;
            let ctx = d2d.CreateDeviceContext(D2D1_DEVICE_CONTEXT_OPTIONS_NONE)?;
            let tam = D2D_SIZE_U {
                width: w,
                height: h,
            };
            let lienzo = ctx.CreateBitmap(
                tam,
                None,
                0,
                &D2D1_BITMAP_PROPERTIES1 {
                    pixelFormat: formato,
                    bitmapOptions: D2D1_BITMAP_OPTIONS_TARGET,
                    ..Default::default()
                },
            )?;
            ctx.SetTarget(&lienzo);
            ctx.BeginDraw();
            ctx.Clear(Some(&D2D1_COLOR_F::default()));
            let dibujo = if propio {
                t.dibujar(&ctx, cadena, &fuente, caja, Alineacion::Inicio, blanco)
            } else {
                let layout =
                    t.layout(cadena, &fuente, caja.ancho, caja.alto, Alineacion::Inicio)?;
                let pincel = ctx.CreateSolidColorBrush(&super::pintar::color(blanco), None)?;
                let mut p = windows::Win32::Graphics::Direct2D::D2D1_LINEAR_GRADIENT_BRUSH_PROPERTIES::default().startPoint;
                p.X = caja.x;
                p.Y = caja.y;
                ctx.DrawTextLayout(p, &layout, &pincel, D2D1_DRAW_TEXT_OPTIONS_NONE);
                Ok(())
            };
            ctx.EndDraw(None, None)?;
            dibujo?;
            ctx.SetTarget(None);
            let lectura = ctx.CreateBitmap(
                tam,
                None,
                0,
                &D2D1_BITMAP_PROPERTIES1 {
                    pixelFormat: formato,
                    bitmapOptions: D2D1_BITMAP_OPTIONS_CPU_READ | D2D1_BITMAP_OPTIONS_CANNOT_DRAW,
                    ..Default::default()
                },
            )?;
            lectura.CopyFromBitmap(None, &lienzo, None)?;
            let mapa = lectura.Map(D2D1_MAP_OPTIONS_READ)?;
            let bytes = std::slice::from_raw_parts(mapa.bits, (mapa.pitch * h) as usize).to_vec();
            lectura.Unmap()?;
            Ok((0..w)
                .map(|x| (0..h).any(|y| bytes[(y * mapa.pitch + x * 4 + 3) as usize] > 60))
                .collect())
        }
    };
    let rango = |c: &[bool]| (c.iter().position(|v| *v), c.iter().rposition(|v| *v));
    let mut fallos = Vec::new();
    for cadena in ["Lotterer", "佐藤琢磨", "م", "محمد بن سليم", "אורי"] {
        let (propio, patron) = (columnas(cadena, true)?, columnas(cadena, false)?);
        let distintas = propio.iter().zip(&patron).filter(|(a, b)| a != b).count();
        println!(
            "{cadena}: propio {:?} Direct2D {:?}, {distintas} columnas distintas",
            rango(&propio),
            rango(&patron)
        );
        assert!(
            patron.iter().any(|v| *v),
            "{cadena}: el patrón no pinta nada"
        );
        let cerca =
            |a: Option<usize>, b: Option<usize>| a.zip(b).is_some_and(|(a, b)| a.abs_diff(b) <= 2);
        let ((a0, a1), (b0, b1)) = (rango(&propio), rango(&patron));
        if !cerca(a0, b0) || !cerca(a1, b1) {
            fallos.push(cadena);
        }
    }
    assert!(fallos.is_empty(), "fuera de sitio: {fallos:?}");
    Ok(())
}

/// Plataforma sin ventana ni `DComp`: el dispositivo de composición es otro
/// objeto COM y solo sirve para llegar al reloj (`ahora` no lo toca).
fn plataforma_de_reloj() -> Resultado<Plataforma> {
    use windows::core::Interface;
    let dpi = ventana::ContextoDpi::nuevo()?;
    // SAFETY: COM STA equilibrado por `Com`; el puntero prestado solo recibe `Release`.
    let (d2d, falso) = unsafe {
        windows::Win32::System::Com::CoInitializeEx(
            None,
            windows::Win32::System::Com::COINIT_APARTMENTTHREADED,
        )
        .ok()?;
        let d2d =
            windows::Win32::Graphics::Direct2D::D2D1CreateDevice(&super::crear_dxgi(true)?, None)?;
        let falso = super::IDCompositionDesktopDevice::from_raw(d2d.clone().into_raw());
        (d2d, falso)
    };
    // SAFETY: COM STA otra vez en este hilo, equilibrado por el `Com` de la gráfica.
    unsafe {
        windows::Win32::System::Com::CoInitializeEx(
            None,
            windows::Win32::System::Com::COINIT_APARTMENTTHREADED,
        )
        .ok()?;
    }
    let grafica = super::Grafica::con((d2d.clone(), falso.clone()), texto(), true, super::Com);
    Ok(Plataforma {
        capas: BTreeMap::new(),
        salidas: BTreeMap::new(),
        dispositivo: falso,
        d2d,
        texto: grafica.texto(),
        version: 1,
        _plaza: grafica.ocupar(),
        grafica,
        modo: Modo::PorOverlay,
        region: super::RECT::default(),
        margen: 0.0,
        trabajos_ms: Vec::new(),
        trabajos_detalle: Vec::new(),
        midiendo: false,
        invalida: false,
        pintados: 0,
        superficies_creadas: 0,
        animaciones_programadas: 0,
        _hilo: std::marker::PhantomData,
        repintados: std::cell::Cell::new(0),
        opciones: Opciones::default(),
        _com: super::Com,
        _dpi: dpi,
    })
}

thread_local! {
    static PARADO: std::cell::Cell<Option<std::time::Instant>> = const { std::cell::Cell::new(None) };
}

/// Reloj del compositor sin tics (pantalla dormida, DWM parado): agota siempre
/// su plazo. A los 3 s hace de foto nueva, para que la prueba termine.
unsafe extern "system" fn reloj_sin_tics(
    _cantidad: u32,
    handles: *const windows::Win32::Foundation::HANDLE,
    plazo: u32,
) -> u32 {
    let desde = PARADO.get().unwrap_or_else(|| {
        let t = std::time::Instant::now();
        PARADO.set(Some(t));
        t
    });
    std::thread::sleep(std::time::Duration::from_millis(plazo.into()));
    if desde.elapsed().as_secs() >= 3 {
        // SAFETY: el primero del array es el evento vivo del bucle.
        let _ = unsafe { windows::Win32::System::Threading::SetEvent(*handles) };
    }
    258
}

/// El bucle promete despertar en `limite`: ahí late, mira derechos, bandeja y
/// disposición. Con una transición a medias y el reloj sin tics no lo cumple, y
/// a los 2 s sin latir GPUI lo cierra (`LATIDO_PERDIDO`).
#[test]
fn el_bucle_despierta_en_su_plazo_aunque_el_reloj_no_de_tics() -> Resultado<()> {
    let p = plataforma_de_reloj()?;
    let mut bucle = Bucle::nuevo()?;
    bucle.poner_reloj(reloj_sin_tics);
    let comienzo = std::time::Instant::now();
    let limite = Instante(p.ahora()?.0 + 0.25);
    let suceso = bucle.esperar_hasta(&p, true, Some(limite))?;
    let tardo = comienzo.elapsed().as_secs_f64();
    println!("{suceso:?} tras {tardo:.2} s");
    assert!(tardo < 1.0, "pidió despertar a 0,25 s y tardó {tardo:.2} s");
    Ok(())
}

/// Con la pantalla quieta no se comprueba la gráfica: si se pierde ahí, la
/// ventana queda vacía y el latido sigue.
#[test]
fn sin_cambios_en_la_tabla_tambien_se_comprueba_la_grafica() {
    let a = disposicion::ajustes(&Layout::default());
    let t = texto();
    let mut e = escena(&a);
    let m = modelo(&demo(), &a);
    e.actualizar(&m, Instante(0.0), &t).expect("primera");
    e.avanzar(Instante(5.0)).expect("reposo");
    // La misma foto otra vez, como en boxes o con el juego en pausa.
    let lote = e.actualizar(&m, Instante(10.0), &t).expect("quieta");
    let mut comprobada = false;
    // El mismo camino que `Plataforma::aplicar`: `comprobar_dispositivo` va dentro.
    super::aplicar_si_hay_trabajo(&lote, || {
        comprobada = true;
        Ok(())
    })
    .expect("aplicar");
    assert!(comprobada, "nadie mira si la gráfica sigue viva");
}

/// El idioma y la leyenda de la pausa, con los ajustes del momento.
#[test]
fn en_pausa_cambiar_de_idioma_traduce_la_tabla() {
    let es = ajustes(&Settings::default());
    let en = Ajustes::de(
        &Settings::default(),
        Preferences {
            language: Language::En,
            ..Preferences::default()
        },
    );
    let mut foto = demo();
    let mut memoria = Memoria::default();
    memoria.pintar(&foto, &es, 0.0);
    foto.state.source_state = SourceState::Paused;
    let m = memoria.pintar(&foto, &en, 0.1);
    let yo = m["filas"]
        .as_array()
        .and_then(|f| f.iter().find(|f| f["jugador"] == true))
        .map(|f| f["piloto"].clone());
    assert_eq!(yo, Some(serde_json::json!("You")));
    assert_eq!(es.aspecto, Look::Vantare);
}

/// El aviso de pausa cae dentro de la ventana en los dos aspectos.
#[test]
fn el_aviso_de_pausa_cabe_en_la_ventana() {
    let t = texto();
    let expandido = Settings {
        columns: Some(vantare_template("expanded")),
        ..Settings::default()
    };
    let mut fallos = Vec::new();
    let fotos = fuente::fotos_de_escena(fuente::DEMO).expect("demo");
    for (nombre, settings, foto) in [
        ("Vantare", Settings::default(), 0),
        ("Vantare en boxes", Settings::default(), 2),
        ("Vantare completo", expandido, 0),
        ("Eficiencia", Settings::eficiencia(), 0),
    ] {
        let a = ajustes(&settings);
        let mut layout = Layout::default();
        layout.instances.push(vantare_ipc::layout::Instance {
            id: "r".into(),
            x: 100.0,
            y: 50.0,
            visible: true,
            show_in: vantare_domain::widget_session::ShowIn::default(),
            opacity: 1.0,
            geometry: vantare_domain::geometry::Geometry::default(),
            settings: vantare_domain::widget_settings::Settings::Relative(settings),
            off_track: vantare_ipc::layout::OffTrack::default(),
        });
        let pantalla = disposicion::Monitor {
            x: 0,
            y: 0,
            ancho: 1920,
            alto: 1080,
            escala: 1.0,
        };
        let ventana = disposicion::sitio(&layout.instances[0], &a, &[pantalla]).expect("sitio");
        let mut foto = fotos[foto].clone();
        let mut memoria = Memoria::default();
        memoria.pintar(&foto, &a, 0.0);
        foto.state.source_state = SourceState::Paused;
        let m = memoria.pintar(&foto, &a, 0.1);
        let lote = escena(&a)
            .actualizar(&m, Instante(1.0), &t)
            .expect("escena");
        let mut capas = BTreeMap::new();
        capas_de(&lote, &mut capas);
        let mut visto = false;
        for op in &lote.operaciones {
            let Operacion::Pintar { id, dibujos } = op else {
                continue;
            };
            for d in dibujos {
                let crate::escena::capas::Dibujo::Texto { caja, texto, .. } = d else {
                    continue;
                };
                if texto != "EN PAUSA" {
                    continue;
                }
                visto = true;
                let (mut y, mut capa) = (caja.y, Some(*id));
                while let Some(id) = capa {
                    let (padre, rect) = capas[&id];
                    y += rect.y;
                    capa = padre;
                }
                println!(
                    "{nombre}: aviso de {y} a {}, ventana {}",
                    y + caja.alto,
                    ventana.alto
                );
                if y + caja.alto > ventana.alto as f32 {
                    fallos.push(nombre);
                }
            }
        }
        assert!(visto, "{nombre}: sin aviso");
    }
    assert!(fallos.is_empty(), "cortado fuera de la ventana: {fallos:?}");
}
