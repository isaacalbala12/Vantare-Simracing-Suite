//! Lado de GPUI del relevo del Relative (#3048): sin el programa nuevo en
//! marcha no cambia nada. La decisión está en `vantare_ipc::relevo`.
//!
//! No despierta nada por sí mismo: avanza con el bucle de 500 ms del documento
//! y, si hay fotos, con ellas.

use std::time::{Duration, Instant};

use vantare_ipc::relevo::EnlacePrincipal;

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
            let suplente = exe.with_file_name("vantare-relativo.exe");
            EnlacePrincipal::arrancar(t, suplente, oculto)
        });
        Self {
            enlace,
            ultimo: None,
        }
    }

    /// El Relative lo tiene el programa nuevo.
    pub(super) fn cedido(&self) -> bool {
        self.enlace.as_ref().is_some_and(|e| !e.pinta())
    }

    pub(super) fn oculto(&mut self, oculto: bool) {
        if let Some(enlace) = &mut self.enlace {
            enlace.oculto(oculto);
        }
    }

    /// Devuelve si el Relative ha cambiado de manos.
    pub(super) fn paso(&mut self) -> bool {
        if self.ultimo.is_some_and(|t| t.elapsed() < ENTRE_PASOS) {
            return false;
        }
        let Some(enlace) = &mut self.enlace else {
            return false;
        };
        self.ultimo = Some(Instant::now());
        let antes = enlace.pinta();
        enlace.paso() != antes
    }
}
