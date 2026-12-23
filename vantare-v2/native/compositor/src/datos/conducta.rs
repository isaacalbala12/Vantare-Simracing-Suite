//! Reglas del programa que el Relative actual cumple en `native/ui/src/app.rs`:
//! frecuencia, movimiento reducido, datos pedidos, qué obliga a rehacer y qué
//! hace `--producto`. Sin Windows ni gráficos.
use std::time::Instant;

use vantare_domain::Snapshot;
use vantare_domain::performance::{Cadence, Preferences as Rendimiento};
use vantare_domain::widget_settings::Kind;
use vantare_ipc::layout::Layout;
use vantare_ipc::widget_demand::SettingsDemand as _;
use vantare_ipc::{Demand, Signal};

use super::disposicion::{self, Monitor, Sitio};
use super::modelo::Ajustes;
use crate::escena::capas::{Lote, Operacion, Propiedad};

/// Frecuencia elegida para el widget (`LiveScreens::ingest`).
#[derive(Default)]
pub struct Ritmo {
    cadencia: Cadence,
    rendimiento: Rendimiento,
}

impl Ritmo {
    /// Si esta foto se pinta. Aparecer o desaparecer no espera turno.
    pub fn toca(
        &mut self,
        layout: &Layout,
        foto: &Snapshot,
        cambia_visibilidad: bool,
        ahora: Instant,
    ) -> bool {
        if self.rendimiento != layout.performance {
            self.cadencia = Cadence::default();
            self.rendimiento.clone_from(&layout.performance);
        }
        if cambia_visibilidad {
            return true;
        }
        let Some((instancia, _)) = disposicion::relative(layout) else {
            return true;
        };
        let hz = layout.performance.hz(&instancia.id, Kind::Relative);
        self.cadencia
            .due(hz, (foto.epoch, foto.state.source_state), ahora)
    }
}

/// Se le puede quitar el Relative al programa actual (#3048): hay exactamente
/// uno visible y es el que este pinta.
pub fn relevable(layout: &Layout) -> bool {
    let visibles = layout
        .instances
        .iter()
        .filter(|i| i.visible && i.settings.kind() == Kind::Relative)
        .count();
    visibles == 1 && disposicion::relative(layout).is_some_and(|(i, _)| i.visible)
}

/// Lo que se pide al núcleo: solo lo del Relative que se ve.
pub fn demanda(layout: &Layout) -> Demand {
    let mut demanda = Demand::default();
    if let Some((instancia, _)) = disposicion::relative(layout)
        && instancia.visible
    {
        demanda.union(&instancia.settings.demand());
        if !instancia.show_in.is_all() {
            demanda.request(Signal::SessionInfo, 250);
        }
    }
    demanda
}

/// Movimiento reducido: cada animación salta a su valor final. Las que se
/// repiten se quedan, como el pulso del widget actual.
pub fn sin_movimiento(mut lote: Lote) -> Lote {
    for operacion in &mut lote.operaciones {
        if let Operacion::Animar {
            id,
            propiedad,
            curva,
        } = operacion
            && curva.repetir.is_none()
        {
            let valor = if *propiedad == Propiedad::Opacidad {
                curva.final_.clamp(0.0, 1.0)
            } else {
                curva.final_
            };
            *operacion = Operacion::Fijar {
                id: *id,
                propiedad: *propiedad,
                valor,
            };
        }
    }
    lote
}

/// Qué hay que hacer al cambiar la disposición.
#[derive(Debug, PartialEq, Eq)]
pub enum Cambio {
    Nada,
    /// Solo la ventana: sitio o recorte.
    Mover,
    /// Otra escena en la misma ventana: ajustes o tamaño.
    Rehacer,
}

pub fn cambio(antes: (Sitio, &Ajustes), despues: (Sitio, &Ajustes)) -> Cambio {
    if antes.1 != despues.1 {
        Cambio::Rehacer
    } else if antes.0 != despues.0 {
        Cambio::Mover
    } else {
        Cambio::Nada
    }
}

/// La disposición guardada o, sin fichero, la de partida. Con `--producto` no
/// hay de partida: se espera a que el fichero exista.
pub fn disposicion_actual(
    guardada: Option<&Layout>,
    producto: bool,
    monitores: &[Monitor],
) -> Layout {
    match guardada {
        Some(layout) => layout.clone(),
        None if producto => Layout::default(),
        None => disposicion::de_partida(monitores),
    }
}

/// Qué se enseña según los derechos.
#[derive(Debug, PartialEq, Eq)]
pub enum Contenido {
    Tabla,
    AvisoSinAcceso,
    Nada,
}

/// Con `--producto` el aviso lo enseña el programa de overlays, no este.
pub fn contenido(producto: bool, permitido: bool) -> Contenido {
    if permitido {
        Contenido::Tabla
    } else if producto {
        Contenido::Nada
    } else {
        Contenido::AvisoSinAcceso
    }
}

#[cfg(test)]
mod tests {
    use std::time::Duration;

    use vantare_domain::format::Preferences;
    use vantare_domain::geometry::{Geometry, Size};
    use vantare_domain::widget_session::ShowIn;
    use vantare_domain::widget_settings::Settings;
    use vantare_domain::widget_settings::look::Tone;
    use vantare_domain::widget_settings::pedals;
    use vantare_domain::widget_settings::relative::Settings as Relative;
    use vantare_ipc::Signal;
    use vantare_ipc::layout::{Instance, OffTrack};

    use super::super::{disposicion, fuente, modelo::Memoria};
    use super::*;
    use crate::escena::capas::{CapaId, Curva, Instante, Operacion, Propiedad};

    fn instancia(id: &str, settings: Settings) -> Instance {
        Instance {
            id: id.into(),
            x: 100.0,
            y: 50.0,
            visible: true,
            show_in: ShowIn::default(),
            opacity: 1.0,
            geometry: Geometry::default(),
            settings,
            off_track: OffTrack::default(),
        }
    }

    fn con(instancias: Vec<Instance>) -> Layout {
        Layout {
            instances: instancias,
            ..Layout::default()
        }
    }

    fn solo_relative() -> Layout {
        con(vec![instancia(
            "relative",
            Settings::Relative(Relative::default()),
        )])
    }

    const PANTALLA: Monitor = Monitor {
        x: 0,
        y: 0,
        ancho: 1920,
        alto: 1080,
        escala: 1.0,
    };

    fn sitio_de(layout: &Layout) -> Sitio {
        let ajustes = disposicion::ajustes(layout);
        let (i, _) = disposicion::relative(layout).expect("relative");
        disposicion::sitio(i, &ajustes, &[PANTALLA]).expect("sitio")
    }

    #[test]
    fn la_frecuencia_elegida_limita_las_fotos_que_se_pintan() {
        let mut layout = solo_relative();
        layout.performance.widgets.insert("relative".into(), 5);
        let foto = fuente::fotos_de_escena(fuente::DEMO)
            .expect("demo")
            .remove(0);
        let inicio = Instant::now();
        let mut ritmo = Ritmo::default();
        let pintadas = (0..100_u64)
            .filter(|i| {
                ritmo.toca(
                    &layout,
                    &foto,
                    false,
                    inicio + Duration::from_millis(i * 20),
                )
            })
            .count();
        assert_eq!(pintadas, 10, "5 Hz durante 2 s");
        // Aparecer o desaparecer no espera turno.
        let despues = inicio + Duration::from_millis(1990);
        assert!(ritmo.toca(&layout, &foto, true, despues));
        // Cambiar la frecuencia empieza de nuevo.
        layout.performance.widgets.insert("relative".into(), 1);
        assert!(ritmo.toca(&layout, &foto, false, despues));
        assert!(!ritmo.toca(&layout, &foto, false, despues + Duration::from_millis(500)));
    }

    #[test]
    fn solo_releva_cuando_hay_un_relative_visible_y_es_el_suyo() {
        let mut layout = solo_relative();
        assert!(relevable(&layout));
        layout.instances.push(instancia(
            "pedales",
            Settings::Pedals(pedals::Settings::default()),
        ));
        layout
            .instances
            .push(instancia("otro", Settings::Relative(Relative::default())));
        assert!(!relevable(&layout), "dos visibles");
        layout.instances[2].visible = false;
        assert!(relevable(&layout));
        // El único visible no es el primero, que es el que este pinta.
        layout.instances[0].visible = false;
        layout.instances[2].visible = true;
        assert!(!relevable(&layout));
        assert!(!relevable(&con(Vec::new())));
    }

    #[test]
    fn solo_pide_lo_del_relative() {
        let mut layout = solo_relative();
        let propia = demanda(&layout);
        layout.instances.push(instancia(
            "pedales",
            Settings::Pedals(pedals::Settings::default()),
        ));
        assert_eq!(demanda(&layout), propia);
        assert!(!demanda(&layout).contains(Signal::Pedals));
        assert!(demanda(&layout).contains(Signal::Relative));
        layout.instances[0].visible = false;
        assert_eq!(demanda(&layout), Demand::default());
    }

    #[test]
    fn con_movimiento_reducido_las_animaciones_saltan_al_final() {
        let curva = |repetir| Curva {
            inicio: Instante(1.0),
            tramos: Vec::new(),
            repetir,
            fin: 0.3,
            final_: 0.5,
        };
        let animar = |curva| Operacion::Animar {
            id: CapaId(1),
            propiedad: Propiedad::Opacidad,
            curva,
        };
        let lote = sin_movimiento(Lote {
            operaciones: vec![animar(curva(None)), animar(curva(Some((0.0, 1.2))))],
        });
        assert_eq!(
            lote.operaciones[0],
            Operacion::Fijar {
                id: CapaId(1),
                propiedad: Propiedad::Opacidad,
                valor: 0.5
            }
        );
        assert!(matches!(lote.operaciones[1], Operacion::Animar { .. }));
    }

    #[test]
    fn con_movimiento_reducido_no_hay_destellos_y_el_pulso_sigue() {
        let ajustes = disposicion::ajustes(&solo_relative());
        let carrera = super::super::demo::Demo::nueva().expect("demo");
        let mut memoria = Memoria::default();
        memoria.reducida = true;
        let mut pulsa = false;
        for i in 0..500_u32 {
            let t = f64::from(i) * super::super::demo::PASO_S;
            let m = memoria.pintar(&carrera.foto(t), &ajustes, t);
            for fila in m["filas"].as_array().expect("filas") {
                let resalte = fila["resalte"].as_str().expect("resalte");
                assert!(
                    !["gana", "pierde", "boxes"].contains(&resalte),
                    "t={t}: {resalte}"
                );
            }
        }
        // El tráfico rápido es de otra clase: hace falta enseñarlas todas.
        let todas = Ajustes::de(
            &Relative {
                class_scope: "all".into(),
                content_version: 1,
                ..Relative::default()
            },
            Preferences::default(),
        );
        for foto in fuente::fotos_de_escena(fuente::DEMO).expect("demo") {
            let mut memoria = Memoria::default();
            memoria.reducida = true;
            pulsa |= memoria.pintar(&foto, &todas, 0.0)["filas"]
                .as_array()
                .expect("filas")
                .iter()
                .any(|f| f["resalte"] == "trafico");
        }
        assert!(pulsa, "el pulso de tráfico se conserva");
    }

    #[test]
    fn mover_no_rehace_la_escena() {
        let layout = solo_relative();
        let ajustes = disposicion::ajustes(&layout);
        let antes = sitio_de(&layout);
        assert_eq!(cambio((antes, &ajustes), (antes, &ajustes)), Cambio::Nada);
        let movido = Sitio {
            x: antes.x + 50,
            ..antes
        };
        assert_eq!(cambio((antes, &ajustes), (movido, &ajustes)), Cambio::Mover);
        let recortado = Sitio { alto: 100, ..antes };
        assert_eq!(
            cambio((antes, &ajustes), (recortado, &ajustes)),
            Cambio::Mover
        );
        let mut escalado = ajustes.clone();
        escalado.zoom = 1.5;
        assert_eq!(
            cambio((antes, &ajustes), (antes, &escalado)),
            Cambio::Rehacer
        );
        let otro = Ajustes::de(
            &Relative {
                style: Tone::Neutro,
                ..Relative::default()
            },
            Preferences::default(),
        );
        assert_eq!(cambio((antes, &ajustes), (antes, &otro)), Cambio::Rehacer);
    }

    #[test]
    fn el_alto_guardado_recorta_y_no_estira() {
        let mut layout = solo_relative();
        let natural = sitio_de(&layout);
        let tamano = |alto| Geometry {
            size: Some(Size {
                width: natural.ancho as f32,
                height: alto,
            }),
            ..Geometry::default()
        };
        layout.instances[0].geometry = tamano(120.0);
        assert_eq!(sitio_de(&layout).alto, 120);
        layout.instances[0].geometry = tamano(900.0);
        assert_eq!(sitio_de(&layout).alto, natural.alto);
    }

    #[test]
    fn la_ventana_no_sale_de_su_monitor() {
        let mut layout = solo_relative();
        layout.instances[0].x = 1800.0;
        layout.instances[0].y = 1000.0;
        let sitio = sitio_de(&layout);
        assert_eq!((sitio.ancho, sitio.alto), (120, 80));
    }

    #[test]
    fn en_producto_sin_fichero_espera_y_no_pinta_uno_propio() {
        assert_eq!(
            disposicion_actual(None, true, &[PANTALLA]),
            Layout::default()
        );
        assert_eq!(
            disposicion_actual(None, false, &[PANTALLA]).instances.len(),
            1
        );
        let guardada = solo_relative();
        assert_eq!(
            disposicion_actual(Some(&guardada), true, &[PANTALLA]),
            guardada
        );
    }

    #[test]
    fn en_producto_sin_acceso_no_avisa() {
        assert_eq!(contenido(true, false), Contenido::Nada);
        assert_eq!(contenido(true, true), Contenido::Tabla);
        assert_eq!(contenido(false, false), Contenido::AvisoSinAcceso);
    }
}
