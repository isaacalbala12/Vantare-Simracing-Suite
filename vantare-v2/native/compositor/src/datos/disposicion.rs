//! La instancia de Relative de la disposición guardada: ajustes, sitio, tamaño
//! y cuándo se oculta. Mismas reglas que `native/ui/src/app.rs`.
use vantare_domain::Snapshot;
use vantare_domain::geometry::Geometry;
use vantare_domain::widget_session::{Session, ShowIn};
use vantare_domain::widget_settings::Settings;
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
    let Some((instancia, _)) = relative(layout) else {
        return false;
    };
    instancia.visible
        && foto.is_none_or(|f| {
            !instancia.hidden_off_track(layout.hide_off_track, f.state.driving_situation)
                && instancia.show_in.allows(Session::of(&f.state.session.kind))
        })
}

/// Sitio de la ventana. `x`/`y` de la disposición son puntos lógicos de cada
/// monitor; fuera de todos no se muestra. El tamaño guardado fija el zoom por
/// el ancho y recorta por el alto (`Overlay::painted_size`); como la ventana
/// del widget actual es de su monitor, nada sale de él.
pub fn sitio(instancia: &Instance, ajustes: &Ajustes, monitores: &[Monitor]) -> Option<Sitio> {
    let monitor = monitores.iter().find(|m| {
        let (x, y) = (instancia.x * m.escala, instancia.y * m.escala);
        x >= m.x as f32
            && y >= m.y as f32
            && x < (m.x + m.ancho) as f32
            && y < (m.y + m.alto) as f32
    })?;
    let ancho = diseno::ancho(ajustes);
    let zoom = instancia.geometry.size.map_or(1.0, |s| s.width / ancho);
    let px = |v: f32| (v * monitor.escala).round() as i32;
    // Como el actual, el alto natural suma el aviso de pausa; en marcha ese
    // hueco queda transparente.
    let natural = (diseno::alto(ajustes) + diseno::PAUSA) * zoom;
    let alto = instancia
        .geometry
        .size
        .map_or(natural, |s| natural.min(s.height));
    let (x, y) = (px(instancia.x), px(instancia.y));
    Some(Sitio {
        x,
        y,
        ancho: px(ancho * zoom).min(monitor.x + monitor.ancho - x).max(1),
        alto: px(alto).min(monitor.y + monitor.alto - y).max(1),
        zoom,
    })
}
