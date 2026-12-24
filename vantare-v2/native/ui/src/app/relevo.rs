//! Lado de GPUI del relevo de los widgets (#3048): sin un programa nuevo en
//! marcha no cambia nada. La decisión está en `vantare_ipc::relevo`.
//!
//! No despierta nada por sí mismo: avanza con el bucle de 500 ms del documento
//! y, si hay fotos, con ellas. Con una cesión a medias pide volver antes.

use std::time::{Duration, Instant};

use vantare_ipc::relevo::{EnlacePrincipal, PRISA, Suplentes, Tipos};

/// Las fotos llegan mucho más a menudo de lo que hace falta mirar.
const ENTRE_PASOS: Duration = Duration::from_millis(200);

#[derive(Default)]
pub(super) struct Relevo {
    enlace: Option<EnlacePrincipal>,
    ultimo: Option<Instant>,
}

impl Relevo {
    /// Sin tubería (campaña, ejemplos) no hay relevo.
    pub(super) fn nuevo(tuberia: Option<&str>, oculto: bool) -> Self {
        let enlace = tuberia.zip(std::env::current_exe().ok()).map(|(t, exe)| {
            let suplentes = Suplentes {
                relativo: exe.with_file_name("vantare-relativo.exe"),
                motor: exe.with_file_name("vantare-motor-overlays.exe"),
            };
            EnlacePrincipal::arrancar(t, suplentes, oculto)
        });
        if let Some(tuberia) = tuberia {
            crate::session_alerts::compartir_sonido(tuberia);
        }
        Self {
            enlace,
            ultimo: None,
        }
    }

    /// Los tipos que tiene un programa nuevo.
    pub(super) fn cedidos(&self) -> Tipos {
        self.enlace.as_ref().map_or(0, EnlacePrincipal::cedidos)
    }

    /// Cuándo volver a mirar, si hay que hacerlo antes del turno normal.
    pub(super) fn prisa(&self) -> Option<Duration> {
        self.enlace
            .as_ref()
            .is_some_and(EnlacePrincipal::a_medias)
            .then_some(Duration::from_millis(PRISA))
    }

    pub(super) fn oculto(&mut self, oculto: bool) {
        if let Some(enlace) = &mut self.enlace {
            enlace.oculto(oculto);
        }
    }

    /// Devuelve si algún widget ha cambiado de manos.
    pub(super) fn paso(&mut self) -> bool {
        let espera = self.prisa().unwrap_or(ENTRE_PASOS);
        if self.ultimo.is_some_and(|t| t.elapsed() < espera) {
            return false;
        }
        let Some(enlace) = &mut self.enlace else {
            return false;
        };
        self.ultimo = Some(Instant::now());
        let antes = enlace.cedidos();
        enlace.paso() != antes
    }
}
