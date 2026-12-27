//! Varios widgets en el mismo programa, por software (WARP): lo que cuesta cada
//! uno más y que compartir letras no cambia ni un píxel.
#![allow(clippy::cast_precision_loss, clippy::cast_possible_truncation)]
use super::{CapturaSoftware, Fuentes, Resultado, Texto, crear_dxgi, pintar, vaciar_cola};
use crate::datos::demo::{Demo, PASO_S};
use crate::escena::Escena;
use crate::escena::capas::{Instante, Lote, Operacion};
use crate::widgets::{Momento, Widget, relative::DEFINICION};
use std::time::{Duration, Instant};
use vantare_domain::format::Preferences;
use vantare_domain::widget_settings::{Settings, relative};
use windows::Win32::Graphics::{
    Direct2D::{
        Common::{D2D_SIZE_U, D2D1_ALPHA_MODE_PREMULTIPLIED, D2D1_PIXEL_FORMAT},
        D2D1_BITMAP_OPTIONS_TARGET, D2D1_BITMAP_PROPERTIES1, D2D1_DEVICE_CONTEXT_OPTIONS_NONE,
        D2D1CreateDevice,
    },
    Dxgi::Common::DXGI_FORMAT_B8G8R8A8_UNORM,
};
use windows::Win32::System::Com::{COINIT_APARTMENTTHREADED, CoInitializeEx};

/// Seis tamaños distintos: ni las letras ni las maquetas se repiten.
fn puestos(cuantos: usize) -> Vec<(Box<dyn Widget>, Escena, f32)> {
    (0..cuantos)
        .map(|i| {
            let mut w = (DEFINICION.nuevo)();
            let ajustes = if i % 2 == 0 {
                relative::Settings::default()
            } else {
                relative::Settings::eficiencia()
            };
            w.ajustar(&Settings::Relative(ajustes), Preferences::default());
            let zoom = 1.0 + i as f32 * 0.1;
            let escena = Escena::nueva(w.receta(zoom).expect("receta").receta);
            (w, escena, zoom)
        })
        .collect()
}

fn momento(ahora: f64, zoom: f32) -> Momento {
    Momento {
        ahora,
        zoom,
        reducido: false,
    }
}

#[test]
fn compartir_letras_no_cambia_ni_un_pixel() -> Resultado<()> {
    let foto = Demo::nueva().expect("demo").foto(9.5);
    let lotes = |texto: &dyn Fn(usize) -> std::rc::Rc<Texto>| -> Vec<Lote> {
        puestos(6)
            .iter_mut()
            .enumerate()
            .map(|(i, (w, escena, zoom))| {
                let m = w.modelo(&foto, momento(0.0, *zoom));
                escena
                    .actualizar(&m, Instante(0.0), &texto(i))
                    .expect("escena")
            })
            .collect()
    };
    let comun = CapturaSoftware::nueva(Fuentes::Paquete)?;
    let suyos: Vec<_> = (0..6)
        .map(|_| Texto::nuevo(Fuentes::Paquete).map(std::rc::Rc::new))
        .collect::<Resultado<_>>()?;
    let compartida = std::rc::Rc::new(Texto::nuevo(Fuentes::Paquete)?);
    let juntos = lotes(&|_| compartida.clone());
    assert_eq!(juntos, lotes(&|i| suyos[i].clone()));
    // Pintados uno detrás de otro con el mismo dispositivo o cada uno con el suyo.
    let tmp = std::env::temp_dir().join(format!("vantare-varios-{}", std::process::id()));
    std::fs::create_dir_all(&tmp)?;
    let mut distintos = Vec::new();
    for (i, lote) in juntos.iter().enumerate() {
        let (a, b) = (tmp.join(format!("{i}a.png")), tmp.join(format!("{i}b.png")));
        comun.capturar(lote, Instante(30.0), (720, 420), &a)?;
        CapturaSoftware::nueva(Fuentes::Paquete)?.capturar(lote, Instante(30.0), (720, 420), &b)?;
        if std::fs::read(&a)? != std::fs::read(&b)? {
            distintos.push(i);
        }
        std::fs::remove_file(a)?;
        std::fs::remove_file(b)?;
    }
    std::fs::remove_dir(tmp)?;
    assert!(distintos.is_empty(), "cambian: {distintos:?}");
    Ok(())
}

/// Con `VANTARE_CUANTOS=n` imprime lo que cuestan `n` widgets con un solo
/// dispositivo y un solo texto. Sin ella, seis.
#[test]
fn coste_de_varios_widgets() -> Resultado<()> {
    let cuantos = std::env::var("VANTARE_CUANTOS").map_or(6, |n| n.parse().expect("número"));
    // SAFETY: COM STA del hilo de la prueba.
    unsafe { CoInitializeEx(None, COINIT_APARTMENTTHREADED).ok()? };
    let vacio = super::fugas::proceso()?.1;
    let dxgi = crear_dxgi(true)?;
    let texto = Texto::nuevo(Fuentes::Paquete)?;
    texto.repartir(cuantos);
    // SAFETY: dispositivo y contexto WARP del mismo hilo.
    let d2d = unsafe { D2D1CreateDevice(&dxgi, None)? };
    let ctx = unsafe { d2d.CreateDeviceContext(D2D1_DEVICE_CONTEXT_OPTIONS_NONE)? };
    let demo = Demo::nueva().expect("demo");
    let mut puestos = puestos(cuantos);
    let mut tiempos = Vec::new();
    let mut maquetas_en_marcha = 0;
    for paso in 0..300_u32 {
        let t = f64::from(paso) * PASO_S;
        let foto = demo.foto(t);
        if paso == 100 {
            maquetas_en_marcha = texto.creadas.get();
        }
        let reloj = Instant::now();
        for (w, escena, zoom) in &mut puestos {
            let m = w.modelo(&foto, momento(t, *zoom));
            let lote = escena
                .actualizar(&m, Instante(100.0 + t), &texto)
                .expect("escena");
            for op in &lote.operaciones {
                if let Operacion::Pintar { dibujos, .. } = op {
                    // SAFETY: par BeginDraw/EndDraw; el destino es una lista de órdenes.
                    unsafe {
                        let lista = ctx.CreateCommandList()?;
                        ctx.SetTarget(&lista);
                        ctx.BeginDraw();
                        let dibujo = pintar::dibujar(&ctx, &texto, dibujos, Instante(100.0 + t));
                        ctx.EndDraw(None, None)?;
                        ctx.SetTarget(None);
                        dibujo?;
                    }
                }
            }
            vaciar_cola(&d2d)?;
        }
        tiempos.push(reloj.elapsed());
    }
    let creadas = texto.creadas.get() - maquetas_en_marcha;
    tiempos.sort();
    let ms = |d: Duration| d.as_secs_f64() * 1000.0;
    println!(
        "{cuantos} widgets: mediana {:.2} ms, p99 {:.2} ms por foto; memoria {:.1} MB sobre {:.1}; maquetas nuevas {creadas}",
        ms(tiempos[150]),
        ms(tiempos[297]),
        (super::fugas::proceso()?.1 - vacio) as f64 / 1_048_576.0,
        vacio as f64 / 1_048_576.0,
    );
    // Como uno solo por cada uno: las letras comunes no se pisan entre ellos.
    assert!(creadas <= 350 * cuantos, "maquetas nuevas: {creadas}");
    Ok(())
}

/// Lo que cuesta una foto entera, con el pintado: modelo, escena y Direct2D sobre
/// un mapa de bits. En cada foto cambia lo que se mueve en carrera, con 100
/// coches. Y, ya en marcha, tres mil cambios no dejan memoria. En milisegundos.
#[test]
#[ignore = "mide: cargo test --release --lib coste_con_pintado -- --ignored --nocapture"]
#[allow(clippy::too_many_lines)] // Los casos y sus fotos, seguidos.
fn coste_con_pintado() -> Resultado<()> {
    use vantare_domain::{CarId, Gap, Quality};
    // SAFETY: COM STA del hilo de la prueba.
    unsafe { CoInitializeEx(None, COINIT_APARTMENTTHREADED).ok()? };
    let dxgi = crear_dxgi(true)?;
    // SAFETY: dispositivo y contexto WARP del mismo hilo.
    let d2d = unsafe { D2D1CreateDevice(&dxgi, None)? };
    let ctx = unsafe { d2d.CreateDeviceContext(D2D1_DEVICE_CONTEXT_OPTIONS_NONE)? };
    let props = D2D1_BITMAP_PROPERTIES1 {
        pixelFormat: D2D1_PIXEL_FORMAT {
            format: DXGI_FORMAT_B8G8R8A8_UNORM,
            alphaMode: D2D1_ALPHA_MODE_PREMULTIPLIED,
        },
        bitmapOptions: D2D1_BITMAP_OPTIONS_TARGET,
        ..Default::default()
    };
    let tamano = D2D_SIZE_U {
        width: 1024,
        height: 1024,
    };
    // SAFETY: lienzo propio del mismo contexto.
    unsafe { ctx.SetTarget(&ctx.CreateBitmap(tamano, None, 0, &raw const props)?) };
    let texto = Texto::nuevo(Fuentes::Paquete)?;
    let casos = [
        ("pedals", "{}", "pedals-lap"),
        ("pedals", r#"{"designSystem":"eficiencia"}"#, "pedals-lap"),
        ("delta", "{}", "delta-vantare"),
        (
            "delta",
            r#"{"designSystem":"vantare","size":"expanded"}"#,
            "delta-vantare",
        ),
        ("fuel-strategy", r#"{"size":"expanded"}"#, "fuel-vantare"),
        ("standings", "{}", "standings-default"),
        (
            "standings",
            r#"{"designSystem":"eficiencia"}"#,
            "standings-default",
        ),
    ];
    for (tipo, ajustes, escena) in casos {
        let ruta = format!(
            "{}/../ui/fixtures/{escena}.scene.json",
            env!("CARGO_MANIFEST_DIR")
        );
        let mut foto = crate::datos::fuente::fotos_de_escena(&std::fs::read_to_string(ruta)?)
            .expect("escena")
            .remove(0);
        while foto.state.cars.len() < 100 {
            let mut c = foto.state.cars[0].clone();
            c.id = CarId(50_000 + foto.state.cars.len() as u32);
            foto.state.cars.push(c);
        }
        for (i, c) in (1_u32..).zip(&mut foto.state.cars) {
            c.position = Quality::Reliable(i);
        }
        let tipo = tipo.parse().expect("widget");
        let mut puesto = serde_json::to_value(Settings::default_for(tipo))?;
        let otros: serde_json::Value = serde_json::from_str(ajustes)?;
        for (k, v) in otros.as_object().expect("ajustes") {
            puesto[k] = v.clone();
        }
        let mut w = (crate::widgets::definicion(tipo).expect("registrado").nuevo)();
        w.ajustar(&serde_json::from_value(puesto)?, Preferences::default());
        let mut escena = Escena::nueva(w.receta(1.0).expect("receta").receta);
        let (mut antes_de_pintar, mut todo) = (Vec::new(), Vec::new());
        let (mut pintadas, mut memoria) = (0, 0);
        for i in 0..6000_u32 {
            let t = f64::from(i) / 60.0;
            foto.sequence += 1;
            for (i, c) in foto.state.cars.iter_mut().enumerate() {
                let gap = |cada: f64| {
                    let seconds = i as f64 * cada + t;
                    Quality::Reliable(Gap::Time { seconds })
                };
                (c.gap_leader, c.gap_class_leader) = (gap(1.3), gap(1.1));
                (c.gap_ahead, c.gap_class_ahead) = (gap(0.01), gap(0.02));
            }
            let yo = foto.state.player.as_mut().expect("jugador");
            yo.delta_best_s = Quality::Reliable((t * 0.7).sin() * 0.8);
            yo.fuel.level_l = Quality::Reliable(80.0 - t * 0.9);
            let onda = |f: f64| Quality::Reliable(0.5 + 0.5 * (t * f).sin());
            yo.telemetry.clutch = onda(3.0);
            yo.telemetry.brake = onda(4.1);
            yo.telemetry.throttle = onda(5.3);
            let compartida = std::sync::Arc::new(foto.clone());
            let reloj = Instant::now();
            let m = w.modelo(&compartida, momento(t, 1.0));
            let lote = escena
                .actualizar(&m, Instante(100.0 + t), &texto)
                .expect("escena");
            antes_de_pintar.push(reloj.elapsed().as_secs_f64() * 1000.0);
            for op in &lote.operaciones {
                if let Operacion::Pintar { dibujos, .. } = op {
                    pintadas += 1;
                    // SAFETY: par BeginDraw/EndDraw sobre el lienzo propio.
                    unsafe {
                        ctx.BeginDraw();
                        let dibujo = pintar::dibujar(&ctx, &texto, dibujos, Instante(100.0 + t));
                        ctx.EndDraw(None, None)?;
                        dibujo?;
                    }
                }
            }
            vaciar_cola(&d2d)?;
            todo.push(reloj.elapsed().as_secs_f64() * 1000.0);
            if i == 3000 {
                memoria = super::fugas::proceso()?.1;
            }
        }
        let crece = super::fugas::proceso()?.1 as f64 - memoria as f64;
        let medio = |ms: &mut Vec<f64>| {
            ms.drain(..60);
            ms.sort_by(f64::total_cmp);
            (ms[ms.len() / 2], ms[ms.len() * 99 / 100])
        };
        let (sin, con) = (medio(&mut antes_de_pintar), medio(&mut todo));
        println!(
            "{tipo:?} {ajustes}: sin pintar {:.3} (p99 {:.3}); con pintado {:.3} (p99 {:.3}); \
             {:.2} capas pintadas por foto; memoria {:+.1} MB",
            sin.0,
            sin.1,
            con.0,
            con.1,
            f64::from(pintadas) / 6000.0,
            crece / 1_048_576.0
        );
        assert!(crece < 4.0 * 1_048_576.0, "memoria: {crece}");
    }
    Ok(())
}
