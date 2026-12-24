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
use windows::Win32::Graphics::Direct2D::{D2D1_DEVICE_CONTEXT_OPTIONS_NONE, D2D1CreateDevice};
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
