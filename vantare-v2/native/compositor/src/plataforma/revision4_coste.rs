//! Cuarta revisión (#3048): los 18 widgets a la vez en el mismo hilo, con 104
//! coches, a su frecuencia de fábrica y pintando por software.
#![allow(clippy::cast_precision_loss, clippy::cast_possible_truncation)]
use super::{Fuentes, Resultado, Texto, crear_dxgi, pintar, vaciar_cola};
use crate::datos::conducta::Ritmo;
use crate::escena::Escena;
use crate::escena::capas::{Instante, Operacion};
use crate::widgets::{Momento, Widget, todos};
use std::sync::Arc;
use std::time::{Duration, Instant};
use vantare_domain::format::Preferences;
use vantare_domain::geometry::Geometry;
use vantare_domain::performance::Level;
use vantare_domain::widget_session::ShowIn;
use vantare_domain::widget_settings::{Kind, Settings};
use vantare_domain::{CarId, Gap, Pose, Quality, Snapshot, SourceKind};
use vantare_ipc::layout::{Instance, Layout, OffTrack};
use windows::Win32::Graphics::{
    Direct2D::{
        Common::{D2D_SIZE_U, D2D1_ALPHA_MODE_PREMULTIPLIED, D2D1_PIXEL_FORMAT},
        D2D1_BITMAP_OPTIONS_TARGET, D2D1_BITMAP_PROPERTIES1, D2D1_DEVICE_CONTEXT_OPTIONS_NONE,
        D2D1CreateDevice,
    },
    Dxgi::Common::DXGI_FORMAT_B8G8R8A8_UNORM,
};
use windows::Win32::System::Com::{COINIT_APARTMENTTHREADED, CoInitializeEx};

struct Puesto {
    tipo: Kind,
    w: Box<dyn Widget>,
    escena: Escena,
    version: usize,
    instancia: Instance,
    ritmo: Ritmo,
    ms: Vec<f64>,
}

fn escena(nombre: &str) -> Snapshot {
    let ruta = format!(
        "{}/../ui/fixtures/{nombre}.scene.json",
        env!("CARGO_MANIFEST_DIR")
    );
    crate::datos::fuente::fotos_de_escena(&std::fs::read_to_string(ruta).expect("escena"))
        .expect("escena")
        .remove(0)
}

/// Una carrera con todo cambiando: diferencias, puestos, sitio, pedales.
fn mover(foto: &mut Snapshot, i: u32, t: f64) {
    foto.sequence += 1;
    foto.origin.received_at = std::time::Duration::from_secs_f64(100.0 + t);
    let yo = foto.state.player.map(|p| p.car);
    let n = foto.state.cars.len() as u32;
    for (j, c) in (0_u32..).zip(&mut foto.state.cars) {
        let k = f64::from(j);
        let gap = |cada: f64| {
            Quality::Reliable(Gap::Time {
                seconds: k * cada + (t * 0.3 + k).sin(),
            })
        };
        (c.gap_leader, c.gap_class_leader) = (gap(1.3), gap(1.1));
        (c.gap_ahead, c.gap_class_ahead) = (gap(0.01), gap(0.02));
        c.relative_s = Quality::Reliable((k - 30.0) * 1.7 + (t * 0.2 + k).sin());
        c.lap_distance_m = Quality::Reliable((k * 40.0 + t * 60.0) % 5000.0);
        c.pose = Quality::Reliable(if Some(c.id) == yo {
            Pose::default()
        } else {
            Pose {
                x_m: 14.0 * (t * 0.9 + k).sin(),
                y_m: 12.0 * (t * 0.7 + 2.1 * k).sin(),
                yaw_rad: 0.0,
            }
        });
        // Un adelantamiento cada dos segundos.
        let giro = i / 120;
        let puesto = if j == giro % n {
            (giro + 1) % n
        } else if j == (giro + 1) % n {
            giro % n
        } else {
            j
        };
        c.position = Quality::Reliable(puesto + 1);
        c.class_position = Quality::Reliable(puesto + 1);
        if (i + j * 53).is_multiple_of(5400) {
            c.last_lap_s = Quality::Reliable(100.0 + (k + t).sin());
        }
    }
    if let Some(p) = &mut foto.state.player {
        let onda = |f: f64| Quality::Reliable(0.5 + 0.5 * (t * f).sin());
        (p.telemetry.clutch, p.telemetry.brake) = (onda(3.0), onda(4.1));
        p.telemetry.throttle = onda(5.3);
        p.telemetry.steering = Quality::Reliable((t * 1.1).sin());
        p.telemetry.speed_mps = Quality::Reliable(50.0 + 20.0 * (t * 0.5).sin());
        p.delta_best_s = Quality::Reliable((t * 0.7).sin() * 0.8);
        p.fuel.level_l = Quality::Reliable(90.0 - t * 0.02);
        p.damage.aero = Quality::Reliable(1.0 - t / 1000.0);
    }
    foto.state.session.remaining_s = Quality::Reliable(7200.0 - t);
    foto.state.session.elapsed_s = Quality::Reliable(t);
}

fn parte(ms: &mut [f64]) -> (f64, f64, f64) {
    ms.sort_by(f64::total_cmp);
    (ms[ms.len() / 2], ms[ms.len() * 99 / 100], ms[ms.len() - 1])
}

#[test]
#[ignore = "mide: revision4_dieciocho_a_la_vez -- --ignored --nocapture"]
fn revision4_dieciocho_a_la_vez() -> Resultado<()> {
    // Todas las tablas en la misma vuelta, como antes de repartirlas, y repartidas.
    medir(Level::Balanced, true)?;
    medir(Level::Balanced, false)
}

/// Con el rendimiento en «Máximo», todos a la vez.
#[test]
#[ignore = "mide: revision4_dieciocho_al_maximo -- --ignored --nocapture"]
fn revision4_dieciocho_al_maximo() -> Resultado<()> {
    medir(Level::Maximum, true)?;
    medir(Level::Maximum, false)
}

/// Cinco minutos de carrera a 60 fotos por segundo, tan deprisa como salga.
#[allow(clippy::too_many_lines)] // La medida, seguida.
fn medir(nivel: Level, juntas: bool) -> Resultado<()> {
    // SAFETY: COM STA del hilo de la prueba; la segunda vez ya estaba.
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
        width: 1600,
        height: 1024,
    };
    // SAFETY: lienzo propio del mismo contexto.
    unsafe { ctx.SetTarget(&ctx.CreateBitmap(tamano, None, 0, &raw const props)?) };
    let texto = Texto::nuevo(Fuentes::Paquete)?;
    texto.repartir(todos().len());
    let mut foto = escena("standings-vantare-carrera");
    foto.origin.source.kind = SourceKind::Live;
    // Lo del jugador que esa escena no trae.
    if let (Some(p), Some(otro)) = (&mut foto.state.player, escena("fuel-vantare").state.player) {
        let coche = p.car;
        *p = otro;
        p.car = coche;
    }
    let caps = escena("pedals-default").state.capabilities;
    foto.state.capabilities.driver_inputs = caps.driver_inputs;
    foto.state.capabilities.powertrain = caps.powertrain;
    foto.state.capabilities.spatial = vantare_domain::Capability::Fresh;
    foto.state.capabilities.delta = vantare_domain::Capability::Fresh;
    foto.state.capabilities.damage = vantare_domain::Capability::Fresh;
    while foto.state.cars.len() < 104 {
        let mut c = foto.state.cars[0].clone();
        c.id = CarId(50_000 + foto.state.cars.len() as u32);
        foto.state.cars.push(c);
    }
    let mut puestos: Vec<Puesto> = todos()
        .iter()
        .map(|d| {
            let mut w = (d.nuevo)();
            w.ajustar(&Settings::default_for(d.tipo), Preferences::default());
            Puesto {
                tipo: d.tipo,
                escena: Escena::nueva(w.receta(1.0).expect("receta").receta),
                version: w.version_de_receta(),
                w,
                instancia: Instance {
                    id: d.tipo.name().into(),
                    x: 0.0,
                    y: 0.0,
                    visible: true,
                    show_in: ShowIn::default(),
                    opacity: 1.0,
                    geometry: Geometry::default(),
                    settings: Settings::default_for(d.tipo),
                    off_track: OffTrack::default(),
                },
                ritmo: Ritmo::default(),
                ms: Vec::with_capacity(18_000),
            }
        })
        .collect();
    let mut layout = Layout::default();
    layout.performance.level = nivel;
    let cero = Instant::now();
    let mut vueltas = Vec::with_capacity(18_000);
    let mut recursos = Vec::new();
    let (mut pintadas, mut sobre_ocho) = (0_u64, 0);
    for i in 0..18_000_u32 {
        let t = f64::from(i) / 60.0;
        mover(&mut foto, i, t);
        let compartida = Arc::new(foto.clone());
        let (mut suma, mut ocupada) = (0.0, false);
        for p in &mut puestos {
            ocupada &= !juntas;
            let ahora = cero + Duration::from_secs_f64(t);
            let toca =
                p.ritmo
                    .toca_repartido(&layout, &p.instancia, &foto, false, ahora, &mut ocupada);
            let refresca = p.escena.requiere_refresco();
            if !toca && !refresca {
                continue;
            }
            let reloj = Instant::now();
            let mut lotes = Vec::new();
            if toca {
                let momento = Momento {
                    ahora: 100.0 + t,
                    zoom: 1.0,
                    reducido: false,
                };
                let m = p.w.modelo(&compartida, momento);
                if std::mem::replace(&mut p.version, p.w.version_de_receta()) != p.version {
                    p.escena = Escena::nueva(p.w.receta(1.0).expect("receta").receta);
                }
                lotes.push(
                    p.escena
                        .actualizar(&m, Instante(100.0 + t), &texto)
                        .unwrap_or_else(|e| panic!("{:?}: {e}", p.tipo)),
                );
            } else {
                lotes.push(p.escena.avanzar(Instante(100.0 + t)).expect("fotograma"));
            }
            for op in lotes.iter().flat_map(|l| &l.operaciones) {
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
            if !lotes.iter().all(|l| l.operaciones.is_empty()) {
                vaciar_cola(&d2d)?;
            }
            let ms = reloj.elapsed().as_secs_f64() * 1000.0;
            p.ms.push(ms);
            suma += ms;
        }
        // El arranque pinta todo entero: no cuenta.
        if i >= 120 {
            vueltas.push(suma);
            sobre_ocho += usize::from(suma > 8.0);
        }
        if i % 3600 == 3599 {
            let (identificadores, memoria) = super::fugas::proceso()?;
            recursos.push((identificadores, memoria as f64 / 1_048_576.0));
        }
    }
    let total = vueltas.len();
    let (mediana, p99, peor) = parte(&mut vueltas);
    println!(
        "18 widgets, 104 coches, {nivel:?}, tablas juntas {juntas}: por vuelta mediana {mediana:.2} ms, p99 {p99:.2}, \
         peor {peor:.2}; {sobre_ocho} de {total} por encima de 8 ms; {:.1} capas pintadas",
        pintadas as f64 / 18_000.0
    );
    for p in &mut puestos {
        let veces = p.ms.len();
        let (m, n, x) = parte(&mut p.ms[2..]);
        println!(
            "  {:<20} {veces:>6} veces · {m:.3} · p99 {n:.3} · peor {x:.3}",
            p.tipo.name()
        );
    }
    println!("identificadores y MB cada minuto: {recursos:.1?}");
    // En el primer minuto aún se crean cosas una sola vez.
    let (primero, ultimo) = (recursos[1], recursos[recursos.len() - 1]);
    assert!(ultimo.0 <= primero.0 + 5, "identificadores: {recursos:?}");
    assert!(ultimo.1 < primero.1 + 8.0, "memoria: {recursos:?}");
    Ok(())
}
