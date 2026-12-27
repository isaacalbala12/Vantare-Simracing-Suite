use super::*;

/// La de `vantare-relativo`: solo el Relative.
fn r(id: u64, latido: u64) -> Reclamacion {
    Reclamacion {
        id,
        latido,
        edicion: 0,
        tipos: bit(Kind::Relative),
    }
}

const PINTA: OrdenPrincipal = OrdenPrincipal {
    cedidos: 0,
    acuse: 0,
    acusados: 0,
    edicion: 0,
    matar: false,
};

impl OrdenPrincipal {
    fn pintar(&self) -> bool {
        self.cedidos == 0
    }
}

#[test]
fn cede_al_ver_latir_y_da_el_acuse_despues_de_quitarlo() {
    let (mut p, orden) = Principal::arrancar(0, None);
    assert_eq!(orden, PINTA);
    // Verla una vez no basta: un aviso quieto no quita nada.
    assert_eq!(p.paso(500, Some(r(7, 1))), PINTA);
    assert_eq!(p.paso(1000, Some(r(7, 1))), PINTA);
    let cede = p.paso(1500, Some(r(7, 3)));
    assert!(!cede.pintar() && cede.acuse == 0, "{cede:?}");
    assert_eq!(
        p.paso(1550, Some(r(7, 4))).acuse,
        0,
        "aún no está en pantalla"
    );
    assert_eq!(p.paso(1600, Some(r(7, 5))).acuse, 7);
}

#[test]
fn recupera_al_soltar_al_colgarse_y_con_otra_reclamacion() {
    let (mut p, orden) = Principal::arrancar(0, Some(r(7, 1)));
    assert_eq!(
        (orden.pintar(), orden.acuse),
        (false, 7),
        "aún no ha pintado"
    );
    assert_eq!(p.paso(500, None), PINTA);

    let (mut p, _) = Principal::arrancar(0, Some(r(7, 1)));
    for t in [500, 1000, 1500, 2000, 2500, 3000, 3500] {
        assert!(!p.paso(t, Some(r(7, 1))).pintar(), "{t}");
    }
    let colgado = p.paso(4000, Some(r(7, 1)));
    assert!(colgado.pintar() && colgado.matar && colgado.acuse == 0);
    assert_eq!(
        p.paso(4500, Some(r(7, 1))),
        PINTA,
        "sin latir no se vuelve a ceder"
    );
    assert!(!p.paso(5000, Some(r(7, 2))).pintar(), "si revive, otra vez");

    let (mut p, _) = Principal::arrancar(0, Some(r(7, 1)));
    assert_eq!(
        p.paso(500, Some(r(8, 1))),
        PINTA,
        "la nueva aún no ha latido"
    );
}

#[test]
fn lo_que_el_principal_ha_estado_parado_no_cuenta_contra_el_suplente() {
    let (mut p, _) = Principal::arrancar(0, Some(r(7, 1)));
    assert!(!p.paso(500, Some(r(7, 2))).pintar());
    let tras = p.paso(30_000, Some(r(7, 2)));
    assert!(!tras.pintar() && !tras.matar, "{tras:?}");
    assert_eq!(p.paso(30_500, Some(r(7, 2))).acuse, 7);
    assert!(!p.paso(31_000, Some(r(7, 2))).matar);
}

#[test]
fn el_suplente_solo_se_ensena_con_acuse_y_obedece_a_la_bandeja() {
    let presente = |acuse, oculto| VistoPrincipal::Presente { acuse, oculto };
    let mut s = Suplente::default();
    // Sin haber visto nunca al principal no se enseña.
    let o = s.paso(true, 5, VistoPrincipal::Ausente);
    assert!(o.reclamar && !o.mostrar && o.oculto.is_none());
    assert!(!s.paso(true, 5, presente(0, false)).mostrar);
    assert!(!s.paso(true, 5, presente(4, false)).mostrar, "acuse viejo");
    let o = s.paso(true, 5, presente(5, true));
    assert!(o.mostrar && o.oculto == Some(true));
    // Sin principal conserva lo último.
    let o = s.paso(true, 5, VistoPrincipal::Ausente);
    assert!(o.mostrar && o.oculto == Some(true));
    // Otra reclamación necesita su propio acuse.
    assert!(!s.paso(true, 6, VistoPrincipal::Ausente).mostrar);
    assert!(!s.paso(true, 0, presente(0, false)).mostrar);
    // No puede pintar o no hay con quién coordinarse: suelta.
    for (puede, visto) in [(false, presente(5, false)), (true, VistoPrincipal::Ajeno)] {
        let o = s.paso(puede, 5, visto);
        assert!(!o.reclamar && !o.mostrar, "{puede} {visto:?}");
    }
}

/// Azar repetible, sin dependencias.
struct Azar(u64);

impl Azar {
    fn hasta(&mut self, n: u64) -> u64 {
        self.0 ^= self.0 << 13;
        self.0 ^= self.0 >> 7;
        self.0 ^= self.0 << 17;
        self.0 % n
    }

    fn una_de(&mut self, n: u64) -> bool {
        self.hasta(n) == 0
    }
}

struct Gpui {
    logica: Principal,
    desfase: u64,
    siguiente: u64,
    colgado_hasta: u64,
    oculto: bool,
    acuse: u64,
    pinta: bool,
    /// Lo pintado tarda en salir de la pantalla.
    en_pantalla_hasta: u64,
}

#[derive(Default)]
struct Nuevo {
    logica: Suplente,
    siguiente: u64,
    colgado_hasta: u64,
    /// Identificador y latido.
    reclamacion: Option<(u64, u64)>,
    ventana: bool,
    oculto: bool,
}

#[derive(Default)]
#[allow(clippy::struct_excessive_bools)] // estado de una simulación
struct Mundo {
    t: u64,
    gpui: Option<Gpui>,
    nuevo: Option<Nuevo>,
    derechos: bool,
    derechos_nuevo: bool,
    un_solo_relative: bool,
    ids: u64,
    ninguno_desde: Option<u64>,
    hubo_colgado: bool,
    cesiones: u64,
    matados: u64,
}

impl Mundo {
    fn visto(&self) -> Option<Reclamacion> {
        let (id, latido) = self.nuevo.as_ref()?.reclamacion?;
        Some(r(id, latido))
    }

    fn arrancar_gpui(&mut self, azar: &mut Azar) {
        let desfase = azar.hasta(1_000_000);
        let (logica, orden) = Principal::arrancar(self.t + desfase, self.visto());
        self.gpui = Some(Gpui {
            logica,
            desfase,
            siguiente: self.t + azar.hasta(500),
            colgado_hasta: 0,
            oculto: azar.una_de(5),
            acuse: orden.acuse,
            pinta: orden.pintar(),
            en_pantalla_hasta: 0,
        });
    }

    fn paso_gpui(&mut self, azar: &mut Azar) {
        let visto = self.visto();
        let Some(g) = &mut self.gpui else { return };
        if self.t < g.colgado_hasta || self.t < g.siguiente {
            return;
        }
        // El bucle de 500 ms, adelantado a veces por una foto.
        g.siguiente = self.t + 50 + azar.hasta(461);
        let orden = g.logica.paso(self.t + g.desfase, visto);
        if orden.matar {
            self.nuevo = None;
            self.matados += 1;
        }
        g.acuse = orden.acuse;
        if g.pinta && !orden.pintar() {
            g.en_pantalla_hasta = self.t + azar.hasta(91);
            self.cesiones += 1;
        }
        g.pinta = orden.pintar();
    }

    fn paso_nuevo(&mut self, azar: &mut Azar) {
        let principal =
            self.gpui
                .as_ref()
                .map_or(VistoPrincipal::Ausente, |g| VistoPrincipal::Presente {
                    acuse: g.acuse,
                    oculto: g.oculto,
                });
        let puede = self.derechos_nuevo && self.un_solo_relative;
        let Some(n) = &mut self.nuevo else { return };
        if self.t < n.colgado_hasta || self.t < n.siguiente {
            return;
        }
        n.siguiente = self.t + 10 + azar.hasta(291);
        let mut id = 0;
        if let Some((suyo, latido)) = &mut n.reclamacion {
            *latido += 1;
            id = *suyo;
        }
        let orden = n.logica.paso(puede, id, principal);
        n.ventana = orden.mostrar;
        n.oculto = orden.oculto.unwrap_or(false);
        if !orden.reclamar {
            n.reclamacion = None;
        } else if n.reclamacion.is_none() {
            self.ids += 1;
            n.reclamacion = Some((self.ids, 0));
        }
    }

    fn suceso(&mut self, azar: &mut Azar) {
        let t = self.t;
        match azar.hasta(14) {
            0 if self.gpui.is_none() => self.arrancar_gpui(azar),
            1 if azar.una_de(3) => self.gpui = None,
            2 => {
                if let Some(g) = &mut self.gpui {
                    g.colgado_hasta = t + 100 + azar.hasta(12000);
                }
            }
            3 | 4 if self.nuevo.is_none() => {
                self.nuevo = Some(Nuevo {
                    siguiente: t + azar.hasta(300),
                    ..Nuevo::default()
                });
            }
            5 => self.nuevo = None,
            6 => {
                if let Some(n) = &mut self.nuevo {
                    n.colgado_hasta = t + 100 + azar.hasta(12000);
                }
            }
            7 => {
                if let Some(g) = &mut self.gpui
                    && t >= g.colgado_hasta
                {
                    g.oculto = !g.oculto;
                }
            }
            8 => self.derechos = !self.derechos,
            9 => self.derechos_nuevo = !self.derechos_nuevo,
            10 => self.un_solo_relative = !self.un_solo_relative,
            // Vuelve todo a lo normal.
            11 | 12 => {
                (self.derechos, self.derechos_nuevo) = (true, true);
                self.un_solo_relative = true;
            }
            _ => {}
        }
    }

    fn comprobar(&mut self, historia: u64) {
        let t = self.t;
        let actual = self
            .gpui
            .as_ref()
            .is_some_and(|g| !g.oculto && self.derechos && (g.pinta || t < g.en_pantalla_hasta));
        let nuevo = self.nuevo.as_ref().is_some_and(|n| n.ventana && !n.oculto);
        assert!(
            !(actual && nuevo),
            "historia {historia}, t={t}: se ven los dos"
        );
        let podria = self
            .gpui
            .as_ref()
            .is_some_and(|g| t >= g.colgado_hasta && !g.oculto && self.derechos);
        if !podria || actual || nuevo {
            (self.ninguno_desde, self.hubo_colgado) = (None, false);
            return;
        }
        let desde = *self.ninguno_desde.get_or_insert(t);
        self.hubo_colgado |= self.nuevo.as_ref().is_some_and(|n| t < n.colgado_hasta);
        // Un colgado tarda en darse por perdido; lo demás, menos de 1 s.
        let tope = if self.hubo_colgado {
            LATIDO_PERDIDO + 1100
        } else {
            1000
        };
        assert!(
            t - desde <= tope,
            "historia {historia}, t={t}: ninguno desde {desde}"
        );
    }
}

/// Los dos lados a la vez, en miles de historias de arrancar, morir, colgarse,
/// volver, ocultar, cambiar la disposición y perder derechos, con cada reloj por
/// su cuenta. Nunca los dos; ninguno, nunca más de lo que toca.
#[test]
fn en_miles_de_historias_nunca_los_dos_ni_ninguno() {
    let (mut cesiones, mut matados) = (0, 0);
    for historia in 1..=5000_u64 {
        let mut azar = Azar(historia.wrapping_mul(0x9E37_79B9_7F4A_7C15));
        let mut mundo = Mundo {
            derechos: true,
            derechos_nuevo: true,
            un_solo_relative: true,
            ..Mundo::default()
        };
        // Unas historias con sucesos seguidos y otras con ratos largos.
        let ritmo = [30, 150, 600][usize::try_from(azar.hasta(3)).expect("índice")];
        // Lo normal: los dos en marcha, en cualquier orden.
        if azar.una_de(2) {
            mundo.arrancar_gpui(&mut azar);
        }
        mundo.nuevo = Some(Nuevo::default());
        for _ in 0..6000 {
            mundo.t += 10;
            if azar.una_de(ritmo) {
                mundo.suceso(&mut azar);
                mundo.comprobar(historia);
            }
            mundo.paso_gpui(&mut azar);
            mundo.comprobar(historia);
            mundo.paso_nuevo(&mut azar);
            mundo.comprobar(historia);
        }
        cesiones += mundo.cesiones;
        matados += mundo.matados;
    }
    // La simulación tiene que pasar por lo que dice probar.
    println!("{cesiones} cesiones, {matados} colgados cerrados");
    assert!(cesiones > 8000, "{cesiones} cesiones");
    assert!(matados > 500, "{matados} colgados cerrados");
}

mod varios;

#[cfg(windows)]
mod procesos;

mod revision3_relevo;
