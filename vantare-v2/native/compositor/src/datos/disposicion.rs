//! La instancia de Relative de la disposición guardada: ajustes, sitio, tamaño
//! y cuándo se oculta. Mismas reglas que `native/ui/src/app.rs`.
use vantare_domain::widget_session::Session;
use vantare_domain::widget_settings::Settings;
use vantare_domain::Snapshot;
use vantare_ipc::layout::{Instance, Layout};

use super::modelo::Ajustes;

/// Tamaño natural del panel (con su sombra) con ±3, en puntos lógicos.
pub const ANCHO: f32 = 420.0;
pub const ALTO: f32 = 265.0;
const FILA: f32 = 24.0;
/// Hueco extra de la ventana para la franja de aviso.
const FRANJA: f32 = 24.0;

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
pub fn relative(layout: &Layout) -> Option<(&Instance, &vantare_domain::widget_settings::relative::Settings)> {
    layout.instances.iter().find_map(|i| match &i.settings {
        Settings::Relative(ajustes) => Some((i, ajustes)),
        _ => None,
    })
}

/// Ajustes del usuario; sin instancia, los de fábrica.
pub fn ajustes(layout: &Layout) -> Ajustes {
    match relative(layout) {
        Some((_, a)) => Ajustes::de(a, layout.preferences),
        None => Ajustes::de(&Default::default(), layout.preferences),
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
/// monitor; fuera de todos no se muestra.
pub fn sitio(instancia: &Instance, huecos: usize, monitores: &[Monitor]) -> Option<Sitio> {
    let monitor = monitores.iter().find(|m| {
        let (x, y) = (instancia.x * m.escala, instancia.y * m.escala);
        x >= m.x as f32
            && y >= m.y as f32
            && x < (m.x + m.ancho) as f32
            && y < (m.y + m.alto) as f32
    })?;
    let alto = ALTO + (huecos as f32 - 7.0) * FILA;
    let zoom = instancia
        .geometry
        .size
        .map_or(1.0, |s| (s.width / ANCHO).min(s.height / alto));
    let px = |v: f32| (v * monitor.escala).round() as i32;
    Some(Sitio {
        x: px(instancia.x),
        y: px(instancia.y),
        ancho: px(ANCHO * zoom),
        alto: px((alto + FRANJA) * zoom),
        zoom,
    })
}
