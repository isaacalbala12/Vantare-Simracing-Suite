//! Reglas del programa que el Relative actual cumple en `native/ui/src/app.rs`:
//! frecuencia, movimiento reducido, datos pedidos, qué obliga a rehacer y qué
//! hace `--producto`. Sin Windows ni gráficos.
use std::time::Instant;

use vantare_domain::performance::{Cadence, Preferences as Rendimiento};
use vantare_domain::widget_settings::Kind;
use vantare_domain::{Snapshot, SourceState};
use vantare_ipc::layout::{Instance, Layout};
use vantare_ipc::widget_demand::SettingsDemand as _;
use vantare_ipc::{Demand, Signal};

use super::disposicion::{self, Monitor, Sitio};
use crate::escena::capas::{Lote, Operacion, Propiedad};

/// Frecuencia elegida para el widget (`LiveScreens::ingest`).
#[derive(Default)]
pub struct Ritmo {
    cadencia: Cadence,
    rendimiento: Rendimiento,
    /// Le tocaba en la foto anterior y ha dejado paso.
    cede: bool,
}

/// Las tablas: calcularlas y pintarlas cuesta más que todo lo demás junto.
fn pesa(tipo: Kind) -> bool {
    matches!(
        tipo,
        Kind::Standings | Kind::Relative | Kind::MulticlassRelative | Kind::BroadcastTower
    )
}

impl Ritmo {
    /// Todos van en el mismo hilo, y cuatro tablas en la misma vuelta retrasan a los
    /// de 60 veces por segundo: la que coincide con otra (`ocupada`) espera a la foto
    /// siguiente, una sola vez, y así acaba cada una en la suya. Solo en marcha: en
    /// pausa las fotos llegan despacio.
    pub fn toca_repartido(
        &mut self,
        layout: &Layout,
        instancia: &Instance,
        foto: &Snapshot,
        cambia_visibilidad: bool,
        ahora: Instant,
        ocupada: &mut bool,
    ) -> bool {
        let antes = self.cadencia.clone();
        if !self.toca_a(layout, instancia, foto, cambia_visibilidad, ahora) {
            return false;
        }
        if !pesa(instancia.settings.kind()) {
            return true;
        }
        let en_marcha = antes.follows((foto.epoch, foto.state.source_state))
            && foto.state.source_state == SourceState::Live;
        self.cede = *ocupada && en_marcha && !cambia_visibilidad && !self.cede;
        if self.cede {
            self.cadencia = antes;
        }
        *ocupada |= !self.cede;
        !self.cede
    }

    /// Si esta foto se pinta. Aparecer o desaparecer no espera turno.
    pub fn toca(
        &mut self,
        layout: &Layout,
        foto: &Snapshot,
        cambia_visibilidad: bool,
        ahora: Instant,
    ) -> bool {
        let instancia = disposicion::relative(layout).map(|(i, _)| i);
        self.toca_si(layout, instancia, foto, cambia_visibilidad, ahora)
    }

    /// Lo mismo para cualquier instancia; cada una lleva su propio ritmo.
    pub fn toca_a(
        &mut self,
        layout: &Layout,
        instancia: &Instance,
        foto: &Snapshot,
        cambia_visibilidad: bool,
        ahora: Instant,
    ) -> bool {
        self.toca_si(layout, Some(instancia), foto, cambia_visibilidad, ahora)
    }

    fn toca_si(
        &mut self,
        layout: &Layout,
        instancia: Option<&Instance>,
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
        let Some(instancia) = instancia else {
            return true;
        };
        let hz = layout
            .performance
            .hz(&instancia.id, instancia.settings.kind());
        self.cadencia
            .due(hz, (foto.epoch, foto.state.source_state), ahora)
    }
}

/// Se le puede quitar el Relative al programa actual (#3048): hay exactamente
/// uno visible y es el que este pinta.
pub fn relevable(layout: &Layout) -> bool {
    relevable_tipo(layout, Kind::Relative)
        && disposicion::relative(layout).is_some_and(|(i, _)| i.visible)
}

/// Hay exactamente una instancia visible de este tipo.
pub fn relevable_tipo(layout: &Layout, tipo: Kind) -> bool {
    let visibles = layout
        .instances
        .iter()
        .filter(|i| i.visible && i.settings.kind() == tipo);
    visibles.count() == 1
}

/// Lo que se pide al núcleo: solo lo del Relative que se ve.
pub fn demanda(layout: &Layout) -> Demand {
    let instancia = disposicion::relative(layout).map(|(i, _)| i);
    demanda_de(instancia.as_slice())
}

/// Lo que piden entre todas las instancias que se ven.
pub fn demanda_de(instancias: &[&Instance]) -> Demand {
    let mut demanda = Demand::default();
    for instancia in instancias.iter().filter(|i| i.visible) {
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
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Cambio {
    Nada,
    /// Solo la ventana: sitio o recorte.
    Mover,
    /// Otra escena en la misma ventana: ajustes o tamaño.
    Rehacer,
}

pub fn cambio<A: PartialEq>(antes: (Sitio, &A), despues: (Sitio, &A)) -> Cambio {
    if antes.1 != despues.1 {
        Cambio::Rehacer
    } else if antes.0 != despues.0 {
        Cambio::Mover
    } else {
        Cambio::Nada
    }
}

/// Tras un aviso de pantallas, lo que manda es dónde está de verdad la
/// ventana: Windows puede haberla movido o redimensionado por su cuenta.
pub fn tras_pantallas(cambio: Cambio, real: Option<Sitio>, nuevo: Sitio) -> Cambio {
    let rect = |s: Sitio| (s.x, s.y, s.ancho, s.alto);
    match (cambio, real) {
        (Cambio::Nada, Some(real)) if rect(real) != rect(nuevo) => Cambio::Mover,
        _ => cambio,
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

/// Sin gráfica tanto tiempo, se sale y que decida el lanzador.
pub const RENDIRSE_S: f64 = 120.0;
/// Entre intentos de recuperar la gráfica.
pub const REINTENTO_S: f64 = 1.0;

/// Si lo que se ve está al día, y qué hacer cuando no: un modelo rechazado o
/// la gráfica perdida. Sin estar al día no se reclama el Relative.
#[derive(Default)]
pub struct Salud {
    al_dia: bool,
    rechazado: Option<serde_json::Value>,
    /// Desde cuándo no se pinta y cuándo toca volver a intentarlo.
    caida: Option<(f64, f64)>,
}

impl Salud {
    pub fn pintado(&mut self) {
        self.al_dia = true;
        self.rechazado = None;
        self.caida = None;
    }

    /// Anota el rechazo; dice si es la primera vez con este modelo. La gráfica
    /// responde: deja de contar para rendirse.
    pub fn rechazado(&mut self, modelo: &serde_json::Value) -> bool {
        self.al_dia = false;
        self.caida = None;
        let nuevo = !self.repetido(modelo);
        self.rechazado = Some(modelo.clone());
        nuevo
    }

    /// Ya se rechazó tal cual: no se reintenta.
    pub fn repetido(&self, modelo: &serde_json::Value) -> bool {
        self.rechazado.as_ref() == Some(modelo)
    }

    /// Con otra receta, el mismo modelo merece otro intento.
    pub fn olvidar_rechazo(&mut self) {
        self.rechazado = None;
    }

    pub fn perdida(&mut self, ahora: f64) {
        self.al_dia = false;
        self.rechazado = None;
        self.caida.get_or_insert((ahora, ahora));
    }

    /// Si toca intentar recuperar la gráfica ahora.
    pub fn toca_reintentar(&mut self, ahora: f64) -> bool {
        match &mut self.caida {
            Some((_, proximo)) if ahora >= *proximo => {
                *proximo = ahora + REINTENTO_S;
                true
            }
            _ => false,
        }
    }

    pub fn rendirse(&self, ahora: f64) -> bool {
        self.caida
            .is_some_and(|(desde, _)| ahora - desde >= RENDIRSE_S)
    }

    /// Lo último que se le dio no se pudo pintar.
    pub fn hay_rechazo(&self) -> bool {
        self.rechazado.is_some()
    }

    pub fn puede_reclamar(&self) -> bool {
        self.al_dia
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

    use super::super::{
        disposicion, fuente,
        modelo::{Ajustes, Memoria},
    };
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

    /// Las cuatro tablas y los pedales, a sesenta fotos por segundo.
    #[test]
    fn las_tablas_se_reparten_y_ninguna_pierde_su_ritmo() {
        let tipos = [
            Kind::Standings,
            Kind::Relative,
            Kind::Pedals,
            Kind::MulticlassRelative,
            Kind::BroadcastTower,
        ];
        let layout = con(tipos
            .iter()
            .map(|t| instancia(t.name(), Settings::default_for(*t)))
            .collect());
        let mut foto = fuente::fotos_de_escena(fuente::DEMO)
            .expect("demo")
            .remove(0);
        foto.state.source_state = SourceState::Live;
        let inicio = Instant::now();
        let mut ritmos = tipos.map(|_| Ritmo::default());
        let mut veces = tipos.map(|_| 0);
        let mut vuelta = |foto: &Snapshot, n: u64| {
            let mut ocupada = false;
            let mut tablas = 0;
            for (i, r) in ritmos.iter_mut().enumerate() {
                let ahora = inicio + Duration::from_micros(n * 16_667);
                let suya = &layout.instances[i];
                if r.toca_repartido(&layout, suya, foto, false, ahora, &mut ocupada) {
                    veces[i] += 1;
                    tablas += usize::from(pesa(tipos[i]));
                }
            }
            (tablas, veces)
        };
        assert_eq!(vuelta(&foto, 0).0, 4, "la primera foto no espera");
        let mut juntas = 0;
        for i in 1..=600_u64 {
            let (tablas, _) = vuelta(&foto, i);
            assert!(i < 60 || tablas <= 2, "{tablas} tablas en la foto {i}");
            juntas += usize::from(i >= 60 && tablas > 1);
        }
        assert!(juntas < 30, "{juntas} vueltas de 540 con dos");
        let (_, veces) = vuelta(&foto, 601);
        for (tipo, veces) in tipos.iter().zip(veces) {
            assert!(veces >= 115, "{tipo:?}: {veces} en diez segundos");
        }
        // Pausar no espera turno.
        foto.state.source_state = SourceState::Paused;
        assert_eq!(vuelta(&foto, 602).0, 4);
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
    fn tras_cambiar_las_pantallas_manda_donde_esta_la_ventana() {
        let nuevo = sitio_de(&solo_relative());
        let movida = Sitio { x: 0, ..nuevo };
        let encogida = Sitio { alto: 10, ..nuevo };
        for real in [movida, encogida] {
            assert_eq!(
                tras_pantallas(Cambio::Nada, Some(real), nuevo),
                Cambio::Mover
            );
        }
        // Donde toca (el zoom no es de la ventana) o sin ventana: nada.
        let igual = Sitio { zoom: 1.0, ..nuevo };
        assert_eq!(
            tras_pantallas(Cambio::Nada, Some(igual), nuevo),
            Cambio::Nada
        );
        assert_eq!(tras_pantallas(Cambio::Nada, None, nuevo), Cambio::Nada);
        assert_eq!(
            tras_pantallas(Cambio::Rehacer, Some(movida), nuevo),
            Cambio::Rehacer
        );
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
    #[test]
    fn un_modelo_rechazado_suelta_y_no_se_reintenta_igual() {
        let (uno, otro) = (serde_json::json!(1), serde_json::json!(2));
        let mut salud = Salud::default();
        assert!(!salud.puede_reclamar(), "sin haber pintado nada");
        salud.pintado();
        assert!(salud.puede_reclamar());
        assert!(salud.rechazado(&uno), "se anota");
        assert!(!salud.rechazado(&uno), "una sola vez");
        assert!(salud.repetido(&uno) && !salud.repetido(&otro));
        assert!(!salud.puede_reclamar(), "lo que se ve no está al día");
        salud.olvidar_rechazo();
        assert!(!salud.repetido(&uno) && !salud.puede_reclamar());
        salud.pintado();
        assert!(salud.puede_reclamar() && !salud.repetido(&uno));
    }

    #[test]
    fn sin_grafica_se_reintenta_dentro_del_proceso_antes_de_rendirse() {
        let mut salud = Salud::default();
        salud.pintado();
        salud.perdida(10.0);
        assert!(!salud.puede_reclamar(), "se suelta el relevo");
        assert!(salud.toca_reintentar(10.0));
        assert!(!salud.toca_reintentar(10.5), "sin ansia");
        assert!(salud.toca_reintentar(11.0));
        // Crear la ventana no basta: el plazo cuenta hasta volver a pintar.
        salud.perdida(60.0);
        assert!(!salud.rendirse(10.0 + RENDIRSE_S - 1.0));
        assert!(salud.rendirse(10.0 + RENDIRSE_S));
        salud.pintado();
        assert!(!salud.rendirse(1000.0) && !salud.toca_reintentar(1000.0));
        // Un modelo rechazado no es una gráfica perdida: nunca cierra.
        salud.perdida(2000.0);
        salud.rechazado(&serde_json::json!(1));
        assert!(!salud.rendirse(2000.0 + 10.0 * RENDIRSE_S));
    }
}
