//! Relevo del Relative entre `vantare-overlays` (el **principal**, que lo pinta
//! siempre que nadie más lo tenga) y `vantare-relativo` (el **suplente**, el
//! programa nuevo).
//!
//! Cada lado publica un aviso en memoria compartida, que desaparece con su
//! proceso:
//!
//! - el suplente, una **reclamación**: identificador nuevo cada vez y un
//!   **latido** que solo sube su bucle de pintar. La mantiene mientras puede
//!   pintar;
//! - el principal, un **acuse** (a qué reclamación ha cedido el Relative) y si la
//!   bandeja tiene los overlays ocultos.
//!
//! El principal cede al ver avanzar el latido y da el acuse en un paso
//! posterior, cuando ya lo ha quitado; el suplente no se enseña sin ese acuse.
//! Para soltar, el suplente esconde su ventana y después retira la
//! reclamación. Aquí solo está la decisión, con el reloj inyectado; cada lado
//! mide con su propio reloj, así que no hace falta que coincidan.

#[cfg(windows)]
mod windows;
#[cfg(windows)]
pub use self::windows::{EnlacePrincipal, EnlaceSuplente};

/// Sin que avance el latido tanto tiempo, el suplente está colgado. Cubre un
/// cuelgue de gráfica que Windows resuelve solo (`TdrDelay`, 2 s, más el
/// reinicio): mientras dura, el suplente está dentro de una llamada y no puede
/// ni soltar. A cambio, uno colgado de verdad se queda hasta 4 s en pantalla.
pub const LATIDO_PERDIDO: u64 = 4000;
/// Un principal que ha estado parado más que esto no cuenta ese rato contra el
/// suplente: tampoco lo estaba mirando.
const PARON: u64 = 1500;
/// Entre quitar el Relative y dar el acuse, para que llegue a pantalla.
const ASENTAR: u64 = 100;

/// La reclamación que el principal ha leído, ya comprobado su dueño.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Reclamacion {
    pub id: u64,
    pub latido: u64,
}

/// Lo que el principal tiene que hacer. El orden importa: primero `matar`,
/// después publicar `acuse` y por último pintar o quitar el Relative.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct OrdenPrincipal {
    pub pintar: bool,
    /// Reclamación a la que se ha cedido; 0 = ninguna.
    pub acuse: u64,
    /// El suplente está colgado: su ventana sigue en pantalla hasta cerrarlo.
    pub matar: bool,
}

#[derive(Clone, Copy, Debug)]
struct Vista {
    id: u64,
    latido: u64,
    /// Cuándo avanzó por última vez, con el reloj del principal.
    avance: u64,
    /// Cuándo se cedió; `None` mientras el Relative sigue siendo suyo.
    cedido: Option<u64>,
    /// Acuse ya publicable.
    acusado: bool,
}

/// Decisión del lado de GPUI.
#[derive(Debug, Default)]
pub struct Principal {
    vista: Option<Vista>,
    ultimo_paso: u64,
}

impl Principal {
    /// Al arrancar todavía no ha pintado nada: una reclamación que ya exista se
    /// respeta con el acuse dado, y tiene [`LATIDO_PERDIDO`] para latir.
    pub fn arrancar(ahora: u64, visto: Option<Reclamacion>) -> (Self, OrdenPrincipal) {
        let principal = Self {
            vista: visto.map(|r| Vista {
                id: r.id,
                latido: r.latido,
                avance: ahora,
                cedido: Some(ahora),
                acusado: true,
            }),
            ultimo_paso: ahora,
        };
        let orden = principal.orden(false);
        (principal, orden)
    }

    pub fn paso(&mut self, ahora: u64, visto: Option<Reclamacion>) -> OrdenPrincipal {
        let parado = ahora.saturating_sub(self.ultimo_paso) > PARON;
        self.ultimo_paso = ahora;
        let Some(r) = visto else {
            self.vista = None;
            return self.orden(false);
        };
        let Some(v) = self.vista.as_mut().filter(|v| v.id == r.id) else {
            // Reclamación nueva: hasta verla latir, el Relative es del principal.
            self.vista = Some(Vista {
                id: r.id,
                latido: r.latido,
                avance: ahora,
                cedido: None,
                acusado: false,
            });
            return self.orden(false);
        };
        let avanza = v.latido != r.latido;
        if avanza || parado {
            v.latido = r.latido;
            v.avance = ahora;
        }
        match v.cedido {
            None if avanza => v.cedido = Some(ahora),
            None => {}
            Some(_) if ahora.saturating_sub(v.avance) >= LATIDO_PERDIDO => {
                v.cedido = None;
                v.acusado = false;
                return self.orden(true);
            }
            Some(desde) => v.acusado |= ahora.saturating_sub(desde) >= ASENTAR,
        }
        self.orden(false)
    }

    fn orden(&self, matar: bool) -> OrdenPrincipal {
        let cedida = self.vista.filter(|v| v.cedido.is_some());
        OrdenPrincipal {
            pintar: cedida.is_none(),
            acuse: cedida.filter(|v| v.acusado).map_or(0, |v| v.id),
            matar,
        }
    }
}

/// Lo que el suplente ve del principal.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum VistoPrincipal {
    /// Sin aviso: no ha arrancado todavía, o ha muerto.
    Ausente,
    /// Hay un aviso que no es de un `vantare-overlays` de esta instalación: no
    /// hay con quién coordinarse.
    Ajeno,
    Presente {
        acuse: u64,
        oculto: bool,
    },
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct OrdenSuplente {
    /// Mantener (o crear) la reclamación. Al soltarla, primero se esconde.
    pub reclamar: bool,
    /// Enseñar la ventana.
    pub mostrar: bool,
    /// Lo que dice la bandeja; `None` si nunca se ha visto al principal.
    pub oculto: Option<bool>,
}

/// Decisión del lado del programa nuevo.
#[derive(Debug, Default)]
pub struct Suplente {
    /// Reclamación que el principal llegó a reconocer.
    confirmada: u64,
    oculto: Option<bool>,
}

impl Suplente {
    /// `puede`: tiene derechos, datos, un solo Relative visible y ventana.
    /// `id`: la reclamación que sostiene ahora mismo; 0 = ninguna.
    pub fn paso(&mut self, puede: bool, id: u64, principal: VistoPrincipal) -> OrdenSuplente {
        if let VistoPrincipal::Presente { acuse, oculto } = principal {
            self.oculto = Some(oculto);
            self.confirmada = if acuse == id { id } else { 0 };
        }
        let reclamar = puede && principal != VistoPrincipal::Ajeno;
        OrdenSuplente {
            reclamar,
            // Sin principal solo sigue enseñando quien ya tenía su acuse.
            mostrar: reclamar && id != 0 && self.confirmada == id,
            oculto: self.oculto,
        }
    }
}

#[cfg(test)]
mod tests;
