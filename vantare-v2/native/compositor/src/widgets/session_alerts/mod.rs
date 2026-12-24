//! Avisos de sesión: lo que queda, el final y la salida, con su pitido, y las
//! cuentas atrás pequeñas, que son otra instancia del mismo widget. Las reglas
//! son las de `vantare_domain::session_alerts`; aquí, el reloj, los textos y el
//! dibujo. El sonido solo se pide: lo toca el anfitrión.
use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::session_alerts::CalendarInput;
use vantare_domain::widget_settings::{Kind, Settings, session_alerts};

use super::{Dado, Definicion, Momento, Sonido, Widget};
use crate::comun::obra::{Diseno, PAUSA};
use crate::comun::pausa::Foto;
use crate::receta::{self, Carga};
use modelo::{Ajustes, Memoria};

mod diseno;
mod modelo;
#[cfg(all(test, windows))]
mod pruebas;

pub const DEFINICION: Definicion = Definicion {
    tipo: Kind::SessionAlerts,
    nuevo: || Box::new(Avisos::nuevos()),
    escenas: &["session-alerts-default"],
};

struct Avisos {
    ajustes: Ajustes,
    memoria: Memoria,
}

impl Avisos {
    fn nuevos() -> Self {
        Self {
            ajustes: Ajustes::de(&session_alerts::Settings::default(), Preferences::default()),
            memoria: Memoria::default(),
        }
    }
}

impl Widget for Avisos {
    fn ajustar(&mut self, ajustes: &Settings, prefs: Preferences) {
        if let Settings::SessionAlerts(ajustes) = ajustes {
            self.ajustes = Ajustes::de(ajustes, prefs);
        }
    }

    fn tamano(&self) -> (f32, f32) {
        let (ancho, alto) = diseno::medidas(&self.ajustes);
        (ancho, alto + PAUSA)
    }

    fn receta(&self, zoom: f32) -> Result<Carga, String> {
        let Diseno {
            receta,
            sistema,
            contrato,
        } = diseno::diseno(&self.ajustes, zoom);
        receta::cargar_con_fuentes(
            ("avisos.receta.json", &receta),
            ("avisos.sistema.json", &sistema),
            ("avisos.modelo.json", contrato),
            &["Inter", "Rajdhani", "Space Mono"],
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
        self.memoria.pintar(foto, &self.ajustes, momento)
    }

    fn sin_datos(&self, texto: &str) -> Value {
        modelo::modelo_de_texto(texto, &self.ajustes)
    }

    fn activo(&self) -> bool {
        self.memoria.queda_algo()
    }

    fn agenda(&mut self, carreras: &[CalendarInput], ahora: f64) -> bool {
        self.memoria.agenda(carreras, &self.ajustes, ahora)
    }

    fn sonidos(&mut self) -> Vec<Sonido> {
        self.memoria.sonidos()
    }

    fn dados(&mut self) -> Vec<Dado> {
        self.memoria.dados()
    }

    fn recordar(&mut self, dados: &[Dado]) {
        self.memoria.recordar(dados);
    }
}
