//! La instancia de Relative de la disposición guardada: ajustes, sitio, tamaño
//! y cuándo se oculta. Mismas reglas que `native/ui/src/app.rs`.
use vantare_domain::Snapshot;
use vantare_domain::geometry::Geometry;
use vantare_domain::widget_session::{Session, ShowIn};
use vantare_domain::widget_settings::{Kind, Settings};
use vantare_ipc::layout::{Instance, Layout, OffTrack};

use super::diseno;
use super::modelo::Ajustes;

/// Monitor en píxeles físicos y su escala (DPI / 96).
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Monitor {
    pub x: i32,
    pub y: i32,
    pub ancho: i32,
    pub alto: i32,
    pub escala: f32,
}

/// Rectángulo de la ventana en píxeles físicos y zoom pedido por el tamaño.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Sitio {
    pub x: i32,
    pub y: i32,
    pub ancho: i32,
    pub alto: i32,
    pub zoom: f32,
}

/// La primera instancia de Relative del documento.
pub fn relative(
    layout: &Layout,
) -> Option<(
    &Instance,
    &vantare_domain::widget_settings::relative::Settings,
)> {
    layout.instances.iter().find_map(|i| match &i.settings {
        Settings::Relative(ajustes) => Some((i, ajustes)),
        _ => None,
    })
}

/// Las instancias que pinta este programa, en el orden de la disposición: cada
/// una con su ventana, sus ajustes y su ritmo, aunque sean del mismo tipo.
pub fn instancias<'a>(layout: &'a Layout, tipos: &[Kind]) -> Vec<&'a Instance> {
    layout
        .instances
        .iter()
        .filter(|i| tipos.contains(&i.settings.kind()))
        .collect()
}

/// El Relative arriba a la derecha del primer monitor (no se escribe nada).
pub fn de_partida(monitores: &[Monitor]) -> Layout {
    let ancho = diseno::ancho(&ajustes(&Layout::default()));
    let (x, y) = monitores.first().map_or((0.0, 0.0), |m| {
        (
            (m.x + m.ancho) as f32 / m.escala - ancho - 24.0,
            m.y as f32 / m.escala + 24.0,
        )
    });
    let mut layout = Layout::default();
    layout.instances.push(Instance {
        id: "relative".into(),
        x,
        y,
        visible: true,
        show_in: ShowIn::default(),
        opacity: 1.0,
        geometry: Geometry::default(),
        settings: Settings::Relative(
            vantare_domain::widget_settings::relative::Settings::default(),
        ),
        off_track: OffTrack::default(),
    });
    layout
}

/// Ajustes del usuario; sin instancia, los de fábrica.
pub fn ajustes(layout: &Layout) -> Ajustes {
    match relative(layout) {
        Some((_, a)) => Ajustes::de(a, layout.preferences),
        None => Ajustes::de(
            &vantare_domain::widget_settings::relative::Settings::default(),
            layout.preferences,
        ),
    }
}

/// Se ve: instancia presente y visible, sesión admitida y no oculta fuera de pista.
pub fn visible(layout: &Layout, foto: Option<&Snapshot>) -> bool {
    relative(layout).is_some_and(|(instancia, _)| se_ve(instancia, layout, foto))
}

/// Lo mismo para cualquier instancia.
pub fn se_ve(instancia: &Instance, layout: &Layout, foto: Option<&Snapshot>) -> bool {
    instancia.visible
        && foto.is_none_or(|f| {
            !instancia.hidden_off_track(layout.hide_off_track, f.state.driving_situation)
                && instancia.show_in.allows(Session::of(&f.state.session.kind))
        })
}

/// Sitio de la ventana del Relative.
pub fn sitio(instancia: &Instance, ajustes: &Ajustes, monitores: &[Monitor]) -> Option<Sitio> {
    // Como el actual, el alto natural suma el aviso de pausa; en marcha ese
    // hueco queda transparente.
    let tamano = (
        diseno::ancho(ajustes),
        diseno::alto(ajustes) + diseno::PAUSA,
    );
    sitio_de(instancia, tamano, monitores)
}

/// Sitio de la ventana de un widget que mide `tamano`. `x`/`y` de la disposición son puntos lógicos de cada
/// monitor; fuera de todos no se muestra. El tamaño guardado fija el zoom por
/// el ancho y recorta por el alto (`Overlay::painted_size`); como la ventana
/// del widget actual es de su monitor, nada sale de él.
pub fn sitio_de(
    instancia: &Instance,
    tamano: (f32, f32),
    monitores: &[Monitor],
) -> Option<Sitio> {
    sitio_colgante(instancia, tamano, 0.0, monitores).map(|(sitio, _)| sitio)
}

/// Lo mismo cuando parte del ancho (`colgante`) es un desplegable: lo colocado y
/// su escala son lo demás. Se abre a la derecha; si no cabe y a la izquierda sí,
/// la ventana empieza antes y lo colocado no se mueve. Dice si es así.
///
/// Con desplegable, el tamaño guardado es una caja en la que lo colocado encaja:
/// el panel de daños cambió de forma y su tamaño antiguo no debe cortarlo.
pub fn sitio_colgante(
    instancia: &Instance,
    (ancho, alto): (f32, f32),
    colgante: f32,
    monitores: &[Monitor],
) -> Option<(Sitio, bool)> {
    let monitor = monitores.iter().find(|m| {
        let (x, y) = (instancia.x * m.escala, instancia.y * m.escala);
        x >= m.x as f32
            && y >= m.y as f32
            && x < (m.x + m.ancho) as f32
            && y < (m.y + m.alto) as f32
    })?;
    let base = ancho - colgante;
    let zoom = instancia.geometry.size.map_or(1.0, |s| {
        if colgante > 0.0 {
            (s.width / base).min(s.height / alto)
        } else {
            s.width / ancho
        }
    });
    let px = |v: f32| (v * monitor.escala).round() as i32;
    let natural = alto * zoom;
    let alto = instancia
        .geometry
        .size
        .map_or(natural, |s| natural.min(s.height));
    let (mut x, y) = (px(instancia.x), px(instancia.y));
    let (entero, cuelga) = (px(ancho * zoom), px(colgante * zoom));
    let izquierda =
        colgante > 0.0 && x + entero > monitor.x + monitor.ancho && x - cuelga >= monitor.x;
    if izquierda {
        x -= cuelga;
    }
    Some((
        Sitio {
            x,
            y,
            ancho: entero.min(monitor.x + monitor.ancho - x).max(1),
            alto: px(alto).min(monitor.y + monitor.alto - y).max(1),
            zoom,
        },
        izquierda,
    ))
}
