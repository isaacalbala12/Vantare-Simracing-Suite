//! Clasificación. El cálculo es el de `vantare_domain::standings`, el mismo del
//! widget actual (`native/ui/src/standings`); aquí se eligen las filas, se
//! formatean los textos y se recuerda lo que destella.
//!
//! Las columnas cambian con la sesión (#1564) y la receta solo se pide al
//! cambiar los ajustes: lleva una **página** por cada juego de columnas distinto
//! y el modelo dice cuál toca (`pagina`).
#![allow(
    clippy::cast_possible_truncation, // Medidas de unos miles de puntos.
    clippy::cast_precision_loss,
    clippy::cast_sign_loss,
    clippy::many_single_char_names, // Geometría: x, w, y; `o`, la obra; `a`, los ajustes.
    // Un diseño declarativo se lee mejor entero que troceado.
    clippy::too_many_lines,
    // La obra se pasa igual en los dos aspectos.
    clippy::trivially_copy_pass_by_ref
)]

use std::cell::{Cell, RefCell};
use std::sync::Arc;

use serde_json::{Value, json};
use vantare_domain::Snapshot;
use vantare_domain::format::{Language, Preferences};
use vantare_domain::standings::{Board, Content, project_cached};
use vantare_domain::widget_session::Session;
use vantare_domain::widget_settings::look::Look;
use vantare_domain::widget_settings::standings::Settings as Opciones;
use vantare_domain::widget_settings::{Kind, Settings};

use super::{Definicion, Momento, Widget};
use crate::comun::obra::{Diseno, PAUSA};
use crate::comun::pausa::{Foto, Pausa, Pintado};
use crate::receta::{self, Carga};

mod diseno;
mod eficiencia;
mod medidas;
mod modelo;
mod paginas;
#[cfg(all(test, windows))]
mod pruebas;

pub const DEFINICION: Definicion = Definicion {
    tipo: Kind::Standings,
    nuevo: || Box::new(Clasificacion::nueva()),
    escenas: &[
        "standings-vantare",
        "standings-vantare-carrera",
        "standings-default",
        "standings-functional-battle",
        "standings-functional-combined",
        "standings-functional-personal-best",
        "standings-functional-pit",
        "standings-functional-position",
        "standings-functional-session-best",
        "standings-functional-window",
    ],
};

/// Los ajustes de una sesión, listos para pintar en cada aspecto.
#[derive(Clone, Debug, PartialEq)]
enum Pagina {
    Vantare(modelo::Ajustes),
    Eficiencia(Box<eficiencia::Ajustes>),
}

/// Ajustes del usuario ya resueltos para las tres sesiones.
#[derive(Clone, Debug, PartialEq)]
struct Ajustes {
    prefs: Preferences,
    /// Juegos de columnas distintos (de uno a tres).
    paginas: Vec<(Pagina, Content)>,
    /// La página de cada sesión, en el orden de `Session::ALL`.
    de_sesion: [usize; 3],
}

impl Ajustes {
    fn de(opciones: &Opciones, prefs: Preferences) -> Self {
        let todas = opciones.normalized();
        let mut paginas: Vec<(Pagina, Content)> = Vec::new();
        let de_sesion = Session::ALL.map(|sesion| {
            let mut suyas = todas.clone();
            match sesion {
                Session::Practice => {
                    suyas.columns = todas.practice_columns.clone().or(suyas.columns);
                }
                Session::Qualifying => {
                    suyas.columns = todas.qualifying_columns.clone().or(suyas.columns);
                }
                Session::Race => {}
            }
            let pagina = match suyas.design_system {
                Look::Vantare => Pagina::Vantare(modelo::Ajustes::de(&suyas)),
                Look::Eficiencia => Pagina::Eficiencia(Box::new(eficiencia::Ajustes::de(&suyas))),
            };
            let nueva = (pagina, eficiencia::contenido(&suyas));
            paginas.iter().position(|p| *p == nueva).unwrap_or_else(|| {
                paginas.push(nueva);
                paginas.len() - 1
            })
        });
        Self {
            prefs,
            paginas,
            de_sesion,
        }
    }

    fn es(&self) -> bool {
        self.prefs.language == Language::Es
    }

    fn pagina(&self, sesion: Session) -> usize {
        let cual = Session::ALL.iter().position(|s| *s == sesion).unwrap_or(2);
        self.de_sesion[cual]
    }

    fn vantare(&self) -> Vec<&modelo::Ajustes> {
        self.paginas
            .iter()
            .filter_map(|(p, _)| match p {
                Pagina::Vantare(a) => Some(a),
                Pagina::Eficiencia(_) => None,
            })
            .collect()
    }

    fn eficiencia(&self) -> Vec<&eficiencia::Ajustes> {
        self.paginas
            .iter()
            .filter_map(|(p, _)| match p {
                Pagina::Eficiencia(a) => Some(&**a),
                Pagina::Vantare(_) => None,
            })
            .collect()
    }

    fn diseno(&self, zoom: f32) -> Diseno {
        let vantare = self.vantare();
        if vantare.is_empty() {
            eficiencia::diseno(&self.eficiencia(), self.es(), zoom)
        } else {
            diseno::diseno(&vantare, self.es(), zoom)
        }
    }
}

/// Lo calculado de una foto; barato de copiar.
#[derive(Clone)]
struct Contenido {
    tablero: Arc<Board>,
    pagina: usize,
    /// Fuente y sesión, y número de la foto.
    sesion: (u64, u64),
    secuencia: u64,
}

struct Clasificacion {
    ajustes: Ajustes,
    pausa: Pausa<Ajustes, Contenido>,
    /// La última conocida: sin dato de sesión se sigue con ella.
    sesion: Cell<Session>,
    /// El tablero anterior: el dominio solo rehace lo que cambia.
    anterior: RefCell<Option<Arc<Board>>>,
    vantare: modelo::Memoria,
    eficiencia: eficiencia::Memoria,
}

impl Clasificacion {
    fn nueva() -> Self {
        Self {
            ajustes: Ajustes::de(&Opciones::default(), Preferences::default()),
            pausa: Pausa::default(),
            sesion: Cell::new(Session::Race),
            anterior: RefCell::default(),
            vantare: modelo::Memoria::default(),
            eficiencia: eficiencia::Memoria::default(),
        }
    }

    fn calcular(&self, foto: &Snapshot, ajustes: &Ajustes) -> Contenido {
        let sesion = Session::of(&foto.state.session.kind).unwrap_or(self.sesion.get());
        self.sesion.set(sesion);
        let pagina = ajustes.pagina(sesion);
        let mut anterior = self.anterior.borrow_mut();
        let tablero = project_cached(
            foto,
            ajustes.prefs,
            &ajustes.paginas[pagina].1,
            anterior.as_ref(),
        );
        *anterior = Some(tablero.clone());
        Contenido {
            tablero,
            pagina,
            sesion: (foto.epoch, foto.state.session.id.0),
            secuencia: foto.sequence,
        }
    }

    fn pintar(&mut self, c: &Contenido, momento: Momento, quieta: bool) -> Value {
        let es = self.ajustes.es();
        let quieta = quieta || momento.reducido;
        let mut m = match &self.ajustes.paginas[c.pagina].0 {
            Pagina::Vantare(a) => {
                let mut m = modelo::modelo(&c.tablero, a, es);
                self.vantare
                    .destellar(&mut m, &c.tablero, c.sesion, momento.ahora, quieta);
                m
            }
            Pagina::Eficiencia(a) => {
                eficiencia::modelo(c, a, es, momento, &mut self.eficiencia, quieta)
            }
        };
        m["pagina"] = json!(paginas::NOMBRES[c.pagina]);
        m
    }
}

impl Widget for Clasificacion {
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences) {
        if let Settings::Standings(ajustes) = ajustes {
            self.ajustes = Ajustes::de(ajustes, prefs);
        }
    }

    fn tamano(&self) -> (f32, f32) {
        // La ventana sirve para las tres sesiones: la página más grande.
        let (ancho, alto) = self
            .ajustes
            .paginas
            .iter()
            .map(|(p, _)| match p {
                Pagina::Vantare(a) => (diseno::ancho(a), diseno::alto(a)),
                Pagina::Eficiencia(a) => (a.ancho_total(), a.alto_maximo()),
            })
            .fold((0.0_f32, 0.0_f32), |a, b| (a.0.max(b.0), a.1.max(b.1)));
        (ancho, alto + PAUSA)
    }

    fn receta(&self, zoom: f32) -> Result<Carga, String> {
        let d = self.ajustes.diseno(zoom);
        receta::cargar_con_recursos(
            ("clasificacion.receta.json", &d.receta),
            ("clasificacion.sistema.json", &d.sistema),
            ("clasificacion.modelo.json", d.contrato),
            &["Inter", "Rajdhani", "Space Mono"],
            &[("marca", include_bytes!("marca-24.png"))],
        )
        .map_err(|errores| {
            errores
                .iter()
                .map(ToString::to_string)
                .collect::<Vec<_>>()
                .join("\n")
        })
    }

    fn modelo(&mut self, foto: &dyn Foto, momento: Momento) -> Value {
        let mut pausa = std::mem::take(&mut self.pausa);
        let hecho = pausa.pintar(
            foto,
            &self.ajustes,
            momento.ahora,
            |foto, ajustes| self.calcular(foto, ajustes),
            |c| c.tablero.groups.iter().any(|g| !g.rows.is_empty()),
        );
        self.pausa = pausa;
        match hecho {
            Pintado::EnMarcha(c) => self.pintar(&c, momento, false),
            Pintado::EnPausa(c) => {
                let mut m = self.pintar(&c, momento, true);
                m["pausa"] = json!(true);
                m["pausa_texto"] = json!(if self.ajustes.es() {
                    "EN PAUSA"
                } else {
                    "PAUSED"
                });
                m
            }
        }
    }

    fn sin_datos(&self, texto: &str) -> Value {
        let vacio = Snapshot::default();
        let pagina = self.ajustes.pagina(self.sesion.get());
        let (ajustes, contenido) = &self.ajustes.paginas[pagina];
        let tablero = project_cached(&vacio, self.ajustes.prefs, contenido, None);
        let es = self.ajustes.es();
        let mut m = match ajustes {
            Pagina::Vantare(a) => {
                let mut m = modelo::modelo(&tablero, a, es);
                modelo::avisar(&mut m, texto);
                m
            }
            Pagina::Eficiencia(a) => {
                let c = Contenido {
                    tablero,
                    pagina,
                    sesion: (0, 0),
                    secuencia: 0,
                };
                let momento = Momento {
                    ahora: 0.0,
                    zoom: 1.0,
                    reducido: true,
                };
                let mut memoria = eficiencia::Memoria::default();
                let mut m = eficiencia::modelo(&c, a, es, momento, &mut memoria, true);
                m["mensaje"] = json!(texto);
                m
            }
        };
        m["pagina"] = json!(paginas::NOMBRES[pagina]);
        m
    }

    fn activo(&self) -> bool {
        self.vantare.activa() || self.eficiencia.activa()
    }
}
