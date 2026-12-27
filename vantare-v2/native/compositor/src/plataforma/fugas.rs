//! Miles de cambios de la demostración: capas vivas, handles y memoria privada.
//! Todo por software (WARP): sin ventana, sin `DComp` y sin GPU.
// Medición: contadores de Windows y tiempos, con conversiones acotadas.
#![allow(
    clippy::cast_possible_truncation,
    clippy::cast_precision_loss,
    clippy::cast_sign_loss,
    clippy::default_trait_access,
    clippy::similar_names
)]
use super::{Resultado, Texto, crear_dxgi, pintar, vaciar_cola};
use crate::datos::{disposicion, fuente, modelo::Memoria, recursos};
use crate::escena::{
    Escena,
    capas::{CapaId, Instante, Operacion},
};
use std::{collections::BTreeMap, path::Path};
use windows::Win32::{
    Graphics::{
        Direct2D::{
            Common::{D2D_SIZE_U, D2D1_ALPHA_MODE_PREMULTIPLIED, D2D1_PIXEL_FORMAT},
            D2D1_BITMAP_OPTIONS_TARGET, D2D1_BITMAP_PROPERTIES1, D2D1_DEVICE_CONTEXT_OPTIONS_NONE,
            D2D1CreateDevice,
        },
        Dxgi::Common::DXGI_FORMAT_B8G8R8A8_UNORM,
    },
    System::{
        Com::{COINIT_APARTMENTTHREADED, CoInitializeEx},
        ProcessStatus::{K32GetProcessMemoryInfo, PROCESS_MEMORY_COUNTERS_EX},
        Threading::{GetCurrentProcess, GetProcessHandleCount},
    },
};

pub(super) fn proceso() -> Resultado<(u32, usize)> {
    let mut handles = 0;
    let mut memoria = PROCESS_MEMORY_COUNTERS_EX::default();
    let tamano = std::mem::size_of::<PROCESS_MEMORY_COUNTERS_EX>() as u32;
    // SAFETY: pseudo-handle del proceso propio y salidas locales del tamaño declarado.
    unsafe {
        GetProcessHandleCount(GetCurrentProcess(), &raw mut handles)?;
        K32GetProcessMemoryInfo(GetCurrentProcess(), (&raw mut memoria).cast(), tamano).ok()?;
    }
    Ok((handles, memoria.PrivateUsage))
}

#[test]
#[ignore = "lenta: cargo test --release --lib fugas -- --ignored --nocapture"]
fn miles_de_cambios_no_acumulan_capas_handles_ni_memoria() -> Resultado<()> {
    // SAFETY: COM STA del hilo de la prueba.
    unsafe { CoInitializeEx(None, COINIT_APARTMENTTHREADED).ok()? };
    let dxgi = crear_dxgi(true)?;
    let texto = Texto::nuevo(Path::new(concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../ui/assets/fonts"
    )))?;
    // SAFETY: dispositivo, contexto y lienzo WARP del mismo hilo.
    let d2d = unsafe { D2D1CreateDevice(&dxgi, None)? };
    let ctx = unsafe {
        let ctx = d2d.CreateDeviceContext(D2D1_DEVICE_CONTEXT_OPTIONS_NONE)?;
        let lienzo = ctx.CreateBitmap(
            D2D_SIZE_U {
                width: 512,
                height: 384,
            },
            None,
            0,
            &D2D1_BITMAP_PROPERTIES1 {
                pixelFormat: D2D1_PIXEL_FORMAT {
                    format: DXGI_FORMAT_B8G8R8A8_UNORM,
                    alphaMode: D2D1_ALPHA_MODE_PREMULTIPLIED,
                },
                bitmapOptions: D2D1_BITMAP_OPTIONS_TARGET,
                ..Default::default()
            },
        )?;
        ctx.SetTarget(&lienzo);
        ctx
    };
    let fotos = fuente::fotos_de_escena(fuente::DEMO).expect("demo");
    let ajustes = disposicion::ajustes(&Default::default());
    let mut escena = Escena::nueva(recursos::receta().expect("receta").receta);
    let mut memoria = Memoria::default();
    let mut vivas = BTreeMap::<CapaId, Option<CapaId>>::new();
    let mut muestras = Vec::new();
    for cambio in 0..3000_u32 {
        let t = 100.0 + f64::from(cambio) * 2.0;
        let modelo = memoria.pintar(&fotos[cambio as usize % fotos.len()], &ajustes, t);
        // El cambio, un fotograma intermedio y el reposo, como el bucle real.
        for paso in [0.0, 0.1, 1.5] {
            let ahora = Instante(t + paso);
            let lote = if paso == 0.0 {
                escena.actualizar(&modelo, ahora, &texto)
            } else {
                escena.avanzar(ahora)
            }
            .expect("escena");
            for op in &lote.operaciones {
                match op {
                    Operacion::Crear { id, padre, .. } => {
                        vivas.insert(*id, *padre);
                    }
                    Operacion::Quitar { id } => {
                        let mut fuera = vec![*id];
                        while let Some(id) = fuera.pop() {
                            vivas.remove(&id);
                            fuera.extend(
                                vivas
                                    .iter()
                                    .filter(|(_, p)| **p == Some(id))
                                    .map(|(h, _)| *h),
                            );
                        }
                    }
                    Operacion::Pintar { dibujos, .. } => {
                        // SAFETY: par BeginDraw/EndDraw sobre el lienzo propio.
                        unsafe { ctx.BeginDraw() };
                        let dibujo = pintar::dibujar(&ctx, &texto, dibujos, ahora);
                        unsafe { ctx.EndDraw(None, None)? };
                        dibujo?;
                        vaciar_cola(&d2d)?;
                    }
                    _ => {}
                }
            }
        }
        // Siempre en la misma escena de la demo, para comparar capas iguales.
        if cambio >= 499 && (cambio + 1) % 500 == 0 {
            let (handles, privada) = proceso()?;
            println!(
                "cambio {}: capas {} handles {handles} privada {:.1} MB",
                cambio + 1,
                vivas.len(),
                privada as f64 / 1_048_576.0
            );
            muestras.push((vivas.len(), handles, privada));
        }
    }
    let (primera, ultima) = (muestras[0], muestras[muestras.len() - 1]);
    assert_eq!(ultima.0, primera.0, "capas vivas");
    // Los hilos de WARP suben unos pocos al principio; uno por cambio serían miles.
    assert!(
        ultima.1 <= primera.1 + 8,
        "handles {} -> {}",
        primera.1,
        ultima.1
    );
    assert!(ultima.2 <= primera.2 + 4 * 1_048_576, "memoria privada");
    Ok(())
}

#[test]
fn coste_de_la_carrera() -> Resultado<()> {
    use crate::datos::demo::{self, Demo};
    use std::time::{Duration, Instant};
    // SAFETY: COM STA del hilo de la prueba.
    unsafe { CoInitializeEx(None, COINIT_APARTMENTTHREADED).ok()? };
    let dxgi = crear_dxgi(true)?;
    let texto = Texto::nuevo(Path::new(concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../ui/assets/fonts"
    )))?;
    // SAFETY: dispositivo y contexto WARP del mismo hilo.
    let d2d = unsafe { D2D1CreateDevice(&dxgi, None)? };
    let ctx = unsafe { d2d.CreateDeviceContext(D2D1_DEVICE_CONTEXT_OPTIONS_NONE)? };
    let demo = Demo::nueva().expect("demo");
    let ajustes = disposicion::ajustes(&Default::default());
    let mut escena = Escena::nueva(recursos::receta().expect("receta").receta);
    let mut memoria = Memoria::default();
    let (mut maquetar, mut pintar_t) = (Duration::ZERO, Duration::ZERO);
    let (mut fotos, mut fotogramas, mut pintados, mut textos, mut commits) = (0, 0, 0, 0, 0);
    let pasos = (demo::DURACION_S / demo::PASO_S) as u32;
    for paso in 0..pasos {
        let t = f64::from(paso) * demo::PASO_S;
        let modelo = memoria.pintar(&demo.foto(t), &ajustes, t);
        let mut ahora = 100.0 + t;
        let mut primero = true;
        // La foto y los fotogramas de transición que entrega el bucle hasta la siguiente.
        while primero || (escena.requiere_refresco() && ahora < 100.0 + t + demo::PASO_S) {
            let reloj = Instant::now();
            let lote = if primero {
                fotos += 1;
                escena.actualizar(&modelo, Instante(ahora), &texto)
            } else {
                fotogramas += 1;
                escena.avanzar(Instante(ahora))
            }
            .expect("escena");
            maquetar += reloj.elapsed();
            commits += usize::from(!lote.operaciones.is_empty());
            let reloj = Instant::now();
            for op in &lote.operaciones {
                if let Operacion::Pintar { dibujos, .. } = op {
                    pintados += 1;
                    textos += dibujos
                        .iter()
                        .filter(|d| matches!(d, crate::escena::capas::Dibujo::Texto { .. }))
                        .count();
                    // SAFETY: par BeginDraw/EndDraw; el destino es una lista de órdenes.
                    unsafe {
                        let lista = ctx.CreateCommandList()?;
                        ctx.SetTarget(&lista);
                        ctx.BeginDraw();
                        let dibujo = pintar::dibujar(&ctx, &texto, dibujos, Instante(ahora));
                        ctx.EndDraw(None, None)?;
                        ctx.SetTarget(None);
                        dibujo?;
                    }
                }
            }
            vaciar_cola(&d2d)?;
            pintar_t += reloj.elapsed();
            primero = false;
            ahora += super::bucle::PASO_PINTADO;
        }
    }
    let total = (maquetar + pintar_t).as_secs_f64();
    println!(
        "fotos {fotos} fotogramas {fotogramas} pintados {pintados} textos {textos}\n\
         escena {:.0} ms, pintar {:.0} ms: {:.1} % de un núcleo en {} s",
        maquetar.as_secs_f64() * 1000.0,
        pintar_t.as_secs_f64() * 1000.0,
        total / demo::DURACION_S * 100.0,
        demo::DURACION_S
    );
    let maquetas = texto.creadas.get();
    println!("commits {commits} maquetas de texto {maquetas}");
    // Topes sobre lo medido el 23-dic. El tiempo se imprime, no se exige.
    assert_eq!(fotos, pasos);
    assert!(fotogramas <= 150, "despertares de transición: {fotogramas}");
    assert!(pintados <= 550, "repintados: {pintados}");
    assert!(commits <= 450, "commits: {commits}");
    assert!(maquetas <= 700, "maquetas de texto: {maquetas}");
    Ok(())
}
