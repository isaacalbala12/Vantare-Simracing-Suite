//! Qué placa, qué título y qué frase tocan con cada foto
//! (`native/ui/src/racing_flags/mod.rs`).
use std::sync::OnceLock;

use serde_json::{Value, json};
use vantare_domain::format::{Language, Preferences};
use vantare_domain::racing_flags::{Config, ViewModel, project_with_penalty};
use vantare_domain::widget_session::Session as Sesion;
use vantare_domain::widget_settings::racing_flags::Settings;
use vantare_domain::{
    FlagKind, PenaltyKind, Quality, Session, Snapshot, SourceKind, SourceState, State,
};

use crate::comun::pausa::{Pausa, Pintado};

/// Los ajustes del usuario, normalizados.
#[derive(Clone, Debug, PartialEq)]
pub struct Ajustes {
    /// `#rrggbb`.
    pub color: String,
    pub sectores: bool,
    pub oculta_en_verde: bool,
    pub prefs: Preferences,
}

impl Ajustes {
    pub fn de(ajustes: &Settings, prefs: Preferences) -> Self {
        let s = ajustes.normalized();
        Self {
            color: s.text_color,
            sectores: s.show_sector_flags,
            oculta_en_verde: s.hide_when_green,
            prefs,
        }
    }

    fn es(&self) -> bool {
        self.prefs.language == Language::Es
    }

    fn proyeccion(&self) -> Config {
        Config {
            show_sector_flags: self.sectores,
            hide_when_green: self.oculta_en_verde,
            text_color: u32::from_str_radix(self.color.trim_start_matches('#'), 16).unwrap_or(0),
        }
    }
}

/// Lo que se congela con la pausa.
#[derive(Clone, Debug, PartialEq)]
struct Contenido {
    vm: ViewModel,
    esperando: bool,
    /// Lo que hay es de antes: no se sabe si sigue.
    vieja: bool,
    sesion: Option<Sesion>,
    /// Puesto en su clase y clase, al acabar una carrera.
    puesto: Option<(u32, String)>,
}

/// Las cuatro fotos de la demostración de Studio enseñan las sanciones, que el
/// simulador aún no da: solo valen esas, exactas, y nunca en directo.
fn sancion_de_demostracion(foto: &Snapshot) -> Option<PenaltyKind> {
    static FOTOS: OnceLock<Vec<Snapshot>> = OnceLock::new();
    const SANCIONES: [Option<PenaltyKind>; 4] = [
        None,
        Some(PenaltyKind::DriveThrough),
        Some(PenaltyKind::StopGo),
        Some(PenaltyKind::Disqualified),
    ];
    if foto.origin.source.kind == SourceKind::Live {
        return None;
    }
    let fotos = FOTOS.get_or_init(|| {
        let texto =
            include_str!("../../../../ui/fixtures/racing-flags-design-system.sequence.json");
        let fotos: Vec<Value> = serde_json::from_str(texto).unwrap_or_default();
        fotos
            .iter()
            .filter_map(|f| vantare_ipc::snapshot_from_saved_json(&f.to_string()).ok())
            .collect()
    });
    let cual = fotos.iter().position(|f| f == foto)?;
    SANCIONES.get(cual).copied().flatten()
}

fn calcular(foto: &Snapshot, a: &Ajustes) -> Contenido {
    let estado = &foto.state;
    let vm = project_with_penalty(foto, a.prefs, a.proyeccion(), sancion_de_demostracion(foto));
    let esperando = matches!(
        estado.source_state,
        SourceState::Waiting | SourceState::Lost
    );
    let sesion = Sesion::of(&estado.session.kind);
    let puesto = if !esperando
        && sesion == Some(Sesion::Race)
        && vm.flag == Some(FlagKind::Checkered)
        && vm.penalty.is_none()
    {
        estado.player_car().and_then(|coche| {
            let puesto = coche.class_position.current().copied().filter(|p| *p > 0)?;
            Some((puesto, coche.class.as_ref()?.name.clone()))
        })
    } else {
        None
    };
    Contenido {
        vm,
        esperando,
        vieja: !esperando
            && (estado.source_state == SourceState::Stale
                || matches!(estado.flags, Quality::Stale(_))),
        sesion,
        puesto,
    }
}

/// Solo lo que mira este widget: la pausa copia la foto 30 veces por segundo.
/// Las de la demostración van enteras, que se reconocen por ser iguales.
fn recortada(foto: &Snapshot) -> Snapshot {
    if sancion_de_demostracion(foto).is_some() {
        return foto.clone();
    }
    Snapshot {
        epoch: foto.epoch,
        origin: foto.origin,
        state: State {
            source_state: foto.state.source_state,
            session: Session {
                id: foto.state.session.id,
                kind: foto.state.session.kind.clone(),
                ..Session::default()
            },
            flags: foto.state.flags.clone(),
            player: foto.state.player,
            cars: foto.state.player_car().cloned().into_iter().collect(),
            ..State::default()
        },
        ..Snapshot::default()
    }
}

#[derive(Default)]
pub struct Memoria {
    pausa: Pausa<Ajustes, Contenido>,
}

impl Memoria {
    pub fn pintar(&mut self, foto: &Snapshot, a: &Ajustes, ahora: f64) -> Value {
        // Vale todo lo visto en marcha: «sin banderas» también es la última
        // noticia, y congelar la bandera de antes la daría por vigente.
        let pintado = self
            .pausa
            .pintar(&recortada(foto), a, ahora, calcular, |_| true);
        match pintado {
            Pintado::EnMarcha(c) => modelo(&c, false, a),
            Pintado::EnPausa(c) => modelo(&c, true, a),
        }
    }
}

/// Placa, título y frase.
struct Letrero {
    placa: &'static str,
    titulo: &'static str,
    mensaje: &'static str,
}

#[allow(clippy::too_many_lines)] // Una tabla de textos.
fn letrero(c: &Contenido, es: bool) -> Letrero {
    let l = |placa, (es_t, en_t), (es_m, en_m)| Letrero {
        placa,
        titulo: if es { es_t } else { en_t },
        mensaje: if es { es_m } else { en_m },
    };
    let descalificado = || {
        l(
            "negra",
            ("BANDERA NEGRA", "BLACK FLAG"),
            (
                "Descalificado · vuelve a boxes",
                "Disqualified · return to pits",
            ),
        )
    };
    let sin_informacion = (
        "Esperando información de pista",
        "Waiting for track information",
    );
    if c.esperando {
        return l(
            "espera",
            ("ESPERANDO A LMU", "WAITING FOR LMU"),
            (
                "Las banderas aparecen al entrar en pista",
                "Flags appear when you enter the track",
            ),
        );
    }
    if c.vieja {
        return l(
            "antigua",
            ("DATOS ANTIGUOS", "DATA OUT OF DATE"),
            sin_informacion,
        );
    }
    match c.vm.penalty {
        Some(PenaltyKind::DriveThrough) => {
            return l(
                "sancion",
                ("DRIVE-THROUGH", "DRIVE-THROUGH"),
                (
                    "Sanción · pasa por el pit lane",
                    "Penalty · drive through the pit lane",
                ),
            );
        }
        Some(PenaltyKind::StopGo) => {
            return l(
                "sancion",
                ("STOP & GO", "STOP & GO"),
                ("Sanción · para en tu box", "Penalty · stop in your pit box"),
            );
        }
        Some(PenaltyKind::Disqualified) => return descalificado(),
        None => {}
    }
    match &c.vm.flag {
        Some(FlagKind::Yellow) => l(
            "amarilla",
            ("AMARILLA", "YELLOW"),
            ("Precaución · no adelantes", "Caution · no overtaking"),
        ),
        Some(FlagKind::Green) => l(
            "verde",
            ("VERDE", "GREEN"),
            (
                "Pista libre · se puede adelantar",
                "Track clear · overtaking allowed",
            ),
        ),
        Some(FlagKind::Red) => l(
            "roja",
            ("ROJA", "RED"),
            (
                "Sesión detenida · vuelve a boxes",
                "Session stopped · return to pits",
            ),
        ),
        Some(FlagKind::Blue) => l(
            "azul",
            ("AZUL", "BLUE"),
            (
                "Coche más rápido · déjale pasar",
                "Faster car · let it pass",
            ),
        ),
        Some(FlagKind::White) => l(
            "blanca",
            ("BLANCA", "WHITE"),
            ("Coche lento delante", "Slow car ahead"),
        ),
        Some(FlagKind::Black) => descalificado(),
        Some(FlagKind::Checkered) => l(
            "cuadros",
            ("BANDERA A CUADROS", "CHEQUERED FLAG"),
            ("Fin de la sesión", "Session finished"),
        ),
        otra => l(
            if otra.is_some() { "otra" } else { "sin" },
            ("SIN BANDERAS", "NO FLAGS"),
            sin_informacion,
        ),
    }
}

fn modelo(c: &Contenido, pausa: bool, a: &Ajustes) -> Value {
    let es = a.es();
    let l = letrero(c, es);
    let quieta = matches!(l.placa, "espera" | "sin" | "antigua");
    let clasificacion = c.sesion == Some(Sesion::Qualifying);
    let con_sectores = !quieta && c.vm.penalty.is_none() && !c.vm.sectors.is_empty();
    let en_sector = |i: usize| c.vm.sectors.get(i) == Some(&Some(FlagKind::Yellow));
    let amarilla =
        c.vm.sectors
            .iter()
            .position(|s| *s == Some(FlagKind::Yellow));
    let titulo = match (l.placa, amarilla) {
        ("roja", _) if clasificacion && es => "ROJA · CLASIFICACIÓN".to_owned(),
        ("roja", _) if clasificacion => "RED · QUALIFYING".to_owned(),
        ("cuadros", _) if clasificacion && es => "FIN DE LA CLASIFICACIÓN".to_owned(),
        ("cuadros", _) if clasificacion => "QUALIFYING FINISHED".to_owned(),
        ("amarilla", Some(i)) if con_sectores => format!("{} · SECTOR {}", l.titulo, i + 1),
        _ => l.titulo.to_owned(),
    };
    let mensaje = match (l.placa, &c.puesto) {
        ("cuadros", _) if clasificacion && es => "Termina la vuelta en curso".to_owned(),
        ("cuadros", _) if clasificacion => "Finish your current lap".to_owned(),
        ("cuadros", Some((puesto, clase))) if es => {
            format!("Fin de la carrera · P{puesto} en {clase}")
        }
        ("cuadros", Some((puesto, clase))) => format!("Race finished · P{puesto} in {clase}"),
        _ => l.mensaje.to_owned(),
    };
    json!({
        "en_garaje": false,
        "pausa": pausa,
        "pausa_texto": match (pausa, es) {
            (false, _) => "",
            (true, true) => "EN PAUSA",
            (true, false) => "PAUSED",
        },
        // Oculta quiere decir «verde»: con el dato viejo ya no se sabe.
        "a_la_vista": quieta || !c.vm.hidden,
        "con_aviso": false,
        "aviso": "",
        "placa": l.placa,
        "quieta": quieta,
        "sancion": match c.vm.penalty {
            Some(PenaltyKind::DriveThrough) => "DT",
            Some(PenaltyKind::StopGo) => "SG",
            _ => "",
        },
        "titulo": titulo,
        "mensaje": mensaje,
        "texto_blanco": l.placa == "negra" && c.vm.text_color == 0x00ff_ffff,
        "con_sectores": con_sectores,
        "sector_1": en_sector(0),
        "sector_2": en_sector(1),
        "sector_3": en_sector(2),
    })
}

/// Sin datos o sin acceso: solo el texto, en el panel.
pub fn modelo_de_texto(texto: &str, a: &Ajustes) -> Value {
    let mut m = modelo(&calcular(&Snapshot::default(), a), false, a);
    if !texto.is_empty() {
        m["con_aviso"] = json!(true);
        m["aviso"] = json!(texto);
    }
    m
}
