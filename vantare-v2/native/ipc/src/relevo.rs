//! Relevo de los widgets entre `vantare-overlays` (el **principal**, que pinta
//! todo lo que nadie más tenga) y un **suplente**: `vantare-motor-overlays`, con
//! los tipos que sabe pintar, o `vantare-relativo`, solo con el Relative.
//!
//! Cada lado publica un aviso en memoria compartida, que desaparece con su
//! proceso:
//!
//! - el suplente, una **reclamación**: identificador nuevo cada vez, un
//!   **latido** que solo sube su bucle de pintar y los tipos que puede pintar;
//! - el principal, un **acuse** (qué tipos ha cedido y a qué reclamación) y si la
//!   bandeja tiene los overlays ocultos.
//!
//! El principal cede al ver avanzar el latido y da el acuse en un paso
//! posterior, cuando ya lo ha quitado; el suplente no enseña un tipo sin su
//! acuse. Para soltar uno, el suplente esconde sus ventanas y después lo retira
//! de la reclamación; los demás siguen como están.
//!
//! Los tipos van y vienen sin cambiar de reclamación, así que un acuse podría
//! ser de antes de soltarlo. Por eso cada cambio de la lista lleva un número de
//! **edición**: un tipo solo se enseña con el acuse de la edición en que se
//! pidió, o posterior.
//!
//! Los dos suplentes usan el mismo nombre de aviso con versiones distintas:
//! Windows no deja que existan a la vez, y quien no entiende la versión no cede
//! nada. Aquí solo está la decisión, con el reloj inyectado; cada lado mide con
//! su propio reloj, así que no hace falta que coincidan.

use vantare_domain::widget_settings::Kind;

pub mod sonido;
#[cfg(windows)]
mod windows;
#[cfg(windows)]
pub use self::windows::{EnlaceMotor, EnlacePrincipal, EnlaceSuplente, Suplentes};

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
/// Lo que se suelta no se vuelve a pedir hasta que el principal ha tenido tiempo
/// de verlo y pintarlo. Un widget que falla y se recupera sin parar se queda con
/// él, en vez de con nadie.
const RESPIRO: u64 = 1000;
/// Cuándo volver a mirar con una cesión a medias (ms).
pub const PRISA: u64 = ASENTAR + 10;

/// Conjunto de tipos de widget.
pub type Tipos = u32;

/// El bit de cada tipo en los avisos. Es parte del formato: no se reordena ni se
/// reutiliza; uno nuevo toma el siguiente.
#[must_use]
pub const fn bit(tipo: Kind) -> Tipos {
    1 << match tipo {
        Kind::Relative => 0,
        Kind::Standings => 1,
        Kind::Radar => 2,
        Kind::Pedals => 3,
        Kind::Delta => 4,
        Kind::CarDamageVisual => 5,
        Kind::InputTelemetry => 6,
        Kind::MulticlassRelative => 7,
        Kind::BroadcastTower => 8,
        Kind::DeltaTrace => 9,
        Kind::TrackMap => 10,
        Kind::TrackWeather => 11,
        Kind::CarDamageNumbers => 12,
        Kind::HeadToHead => 13,
        Kind::FuelStrategy => 14,
        Kind::PedalsTelemetry => 15,
        Kind::RacingFlags => 16,
        Kind::FastestLap => 17,
        Kind::SessionAlerts => 18,
    }
}

/// La reclamación que el principal ha leído, ya comprobado su dueño.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Reclamacion {
    pub id: u64,
    pub latido: u64,
    pub edicion: u32,
    pub tipos: Tipos,
}

/// Lo que el principal tiene que hacer. El orden importa: primero `matar`,
/// después publicar el acuse y por último pintar o quitar widgets.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct OrdenPrincipal {
    /// Los que no pinta.
    pub cedidos: Tipos,
    /// Reclamación a la que se da el acuse; 0 = ninguna.
    pub acuse: u64,
    /// De los cedidos, los que ya han salido de la pantalla.
    pub acusados: Tipos,
    /// Hasta qué edición de la lista ha visto.
    pub edicion: u32,
    /// El suplente está colgado: sus ventanas siguen en pantalla hasta cerrarlo.
    pub matar: bool,
}

/// Lo que se espera a que muera un colgado antes de pintar encima de él.
#[cfg(windows)]
const AGONIA: u64 = 1000;

impl OrdenPrincipal {
    /// El colgado aún no ha muerto y sus ventanas siguen en pantalla: `tipos`
    /// siguen siendo suyos, sin acuse.
    #[must_use]
    fn mientras_muere(self, tipos: Tipos) -> Self {
        Self {
            cedidos: self.cedidos | tipos,
            ..self
        }
    }

    /// Hay widgets sin acuse: nadie nuevo los pinta hasta el paso siguiente,
    /// que conviene dar en [`PRISA`] y no en el turno normal.
    #[must_use]
    pub fn a_medias(&self) -> bool {
        self.cedidos != self.acusados
    }
}

#[derive(Clone, Copy, Debug)]
struct Vista {
    reclamacion: Reclamacion,
    /// Cuándo avanzó el latido por última vez, con el reloj del principal.
    avance: u64,
    cedidos: Tipos,
    /// Cuándo se cedió cada uno; solo cuenta si está en `cedidos`.
    desde: [u64; Tipos::BITS as usize],
    acusados: Tipos,
}

/// Los bits puestos.
fn cada(tipos: Tipos) -> impl Iterator<Item = usize> {
    (0..Tipos::BITS as usize).filter(move |i| tipos & (1 << i) != 0)
}

/// Decisión del lado del programa actual.
#[derive(Debug, Default)]
pub struct Principal {
    vista: Option<Vista>,
    ultimo_paso: u64,
}

impl Principal {
    /// Al arrancar todavía no ha pintado nada: lo que ya esté reclamado se
    /// respeta con el acuse dado, y tiene [`LATIDO_PERDIDO`] para latir.
    pub fn arrancar(ahora: u64, visto: Option<Reclamacion>) -> (Self, OrdenPrincipal) {
        let principal = Self {
            vista: visto.map(|r| Vista {
                reclamacion: r,
                avance: ahora,
                cedidos: r.tipos,
                desde: [ahora; Tipos::BITS as usize],
                acusados: r.tipos,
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
        let Some(v) = self.vista.as_mut().filter(|v| v.reclamacion.id == r.id) else {
            // Reclamación nueva: hasta verla latir, todo es del principal.
            self.vista = Some(Vista {
                reclamacion: r,
                avance: ahora,
                cedidos: 0,
                desde: [ahora; Tipos::BITS as usize],
                acusados: 0,
            });
            return self.orden(false);
        };
        let avanza = v.reclamacion.latido != r.latido;
        if avanza || parado {
            v.avance = ahora;
        }
        v.reclamacion = r;
        // Lo que ya no pide vuelve; el suplente lo ha escondido antes.
        v.cedidos &= r.tipos;
        if v.cedidos != 0 && ahora.saturating_sub(v.avance) >= LATIDO_PERDIDO {
            (v.cedidos, v.acusados) = (0, 0);
            return self.orden(true);
        }
        for i in cada(v.cedidos) {
            if ahora.saturating_sub(v.desde[i]) >= ASENTAR {
                v.acusados |= 1 << i;
            }
        }
        v.acusados &= v.cedidos;
        if avanza {
            for i in cada(r.tipos & !v.cedidos) {
                v.desde[i] = ahora;
            }
            v.cedidos = r.tipos;
        }
        self.orden(false)
    }

    fn orden(&self, matar: bool) -> OrdenPrincipal {
        let cedida = self.vista.filter(|v| v.cedidos != 0);
        cedida.map_or(
            OrdenPrincipal {
                matar,
                ..OrdenPrincipal::default()
            },
            |v| OrdenPrincipal {
                cedidos: v.cedidos,
                acuse: if v.acusados == 0 { 0 } else { v.reclamacion.id },
                acusados: v.acusados,
                edicion: v.reclamacion.edicion,
                matar,
            },
        )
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

/// Lo que el motor ve del principal.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum VistoDesdeMotor {
    Ausente,
    Ajeno,
    Presente {
        acuse: u64,
        edicion: u32,
        acusados: Tipos,
        oculto: bool,
    },
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct OrdenMotor {
    /// Lo que se pide desde ahora y en qué edición. Vacío: sin reclamación.
    pub tipos: Tipos,
    pub edicion: u32,
    /// Los que se pueden enseñar; los demás se esconden antes de publicar.
    pub mostrar: Tipos,
    /// Lo que dice la bandeja; `None` si nunca se ha visto al principal.
    pub oculto: Option<bool>,
}

/// Decisión del lado de `vantare-motor-overlays`: lo de [`Suplente`], por tipo.
#[derive(Debug, Default)]
pub struct Motor {
    pedidos: Tipos,
    edicion: u32,
    /// Edición en que se pidió cada tipo por última vez.
    desde: [u32; Tipos::BITS as usize],
    confirmados: Tipos,
    /// Hasta cuándo no se vuelve a pedir cada tipo soltado.
    respiro: [u64; Tipos::BITS as usize],
    oculto: Option<bool>,
}

impl Motor {
    /// `puede`: los tipos que tienen derechos, datos y todas sus ventanas al
    /// día. `id`: la reclamación publicada ahora mismo; 0 = ninguna.
    /// `ahora`, en milisegundos de un reloj que solo avanza.
    pub fn paso(
        &mut self,
        ahora: u64,
        puede: Tipos,
        id: u64,
        principal: VistoDesdeMotor,
    ) -> OrdenMotor {
        if id == 0 {
            // Lo que se pidiera nadie lo ha visto.
            (self.pedidos, self.confirmados) = (0, 0);
        }
        if let VistoDesdeMotor::Presente {
            acuse,
            edicion,
            acusados,
            oculto,
        } = principal
        {
            self.oculto = Some(oculto);
            self.confirmados = 0;
            if acuse == id && id != 0 {
                for i in cada(acusados & self.pedidos) {
                    // Un acuse anterior a volver a pedirlo no vale.
                    if edicion >= self.desde[i] {
                        self.confirmados |= 1 << i;
                    }
                }
            }
        }
        let tipos = if principal == VistoDesdeMotor::Ajeno {
            0
        } else {
            cada(puede)
                .filter(|i| self.pedidos & (1 << i) != 0 || ahora >= self.respiro[*i])
                .fold(0, |tipos, i| tipos | 1 << i)
        };
        for i in cada(self.pedidos & !tipos) {
            self.respiro[i] = ahora + RESPIRO;
        }
        if tipos != self.pedidos {
            self.edicion += 1;
            for i in cada(tipos & !self.pedidos) {
                self.desde[i] = self.edicion;
            }
            self.pedidos = tipos;
            // Lo recién pedido no estaba confirmado: falta su acuse.
            self.confirmados &= tipos;
        }
        OrdenMotor {
            tipos,
            edicion: self.edicion,
            mostrar: self.confirmados,
            oculto: self.oculto,
        }
    }
}

#[cfg(test)]
mod tests;
