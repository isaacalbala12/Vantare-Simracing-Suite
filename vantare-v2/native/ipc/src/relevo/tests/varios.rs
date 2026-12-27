//! El relevo del motor: varios tipos que van y vienen cada uno por su cuenta.
use super::*;

const A: Tipos = bit(Kind::Relative);
const B: Tipos = bit(Kind::Standings);
const C: Tipos = bit(Kind::SessionAlerts);
const TODOS: Tipos = A | B | C;

#[allow(clippy::unnecessary_wraps)] // Como lo ve el principal.
fn m(id: u64, latido: u64, edicion: u32, tipos: Tipos) -> Option<Reclamacion> {
    Some(Reclamacion {
        id,
        latido,
        edicion,
        tipos,
    })
}

fn presente(o: OrdenPrincipal, oculto: bool) -> VistoDesdeMotor {
    VistoDesdeMotor::Presente {
        acuse: o.acuse,
        edicion: o.edicion,
        acusados: o.acusados,
        oculto,
    }
}

#[test]
fn cada_tipo_tiene_su_bit() {
    let mut vistos = 0;
    for tipo in Kind::ALL {
        assert_eq!(vistos & bit(*tipo), 0, "{tipo:?} repite bit");
        vistos |= bit(*tipo);
    }
    // El formato: cambiar esto exige otra versión del aviso.
    assert_eq!(bit(Kind::Relative), 1);
    assert_eq!(bit(Kind::SessionAlerts), 1 << 18);
}

#[test]
fn un_tipo_se_suelta_y_vuelve_sin_tocar_a_los_demas() {
    let (mut p, _) = Principal::arrancar(0, None);
    p.paso(0, m(7, 1, 1, A | B));
    assert_eq!(p.paso(200, m(7, 2, 1, A | B)).cedidos, A | B);
    let o = p.paso(400, m(7, 3, 1, A | B));
    assert_eq!((o.acusados, o.acuse, o.edicion), (A | B, 7, 1));
    // Suelta B: vuelve ya; A ni se entera.
    let o = p.paso(600, m(7, 4, 2, A));
    assert_eq!((o.cedidos, o.acusados, o.edicion), (A, A, 2));
    // Lo vuelve a pedir: otra vez todos los pasos.
    let o = p.paso(800, m(7, 5, 3, A | B));
    assert_eq!((o.cedidos, o.acusados), (A | B, A));
    assert_eq!(p.paso(1000, m(7, 6, 3, A | B)).acusados, A | B);
    // Colgado: todo vuelve.
    for t in [2000, 3000, 4000, 1000 + LATIDO_PERDIDO - 1] {
        assert!(!p.paso(t, m(7, 6, 3, A | B)).matar, "{t}");
    }
    let o = p.paso(1000 + LATIDO_PERDIDO, m(7, 6, 3, A | B));
    assert!(o.matar && o.cedidos == 0 && o.acuse == 0);
}

#[test]
fn hasta_que_muere_el_colgado_no_se_pinta_encima() {
    let colgado = OrdenPrincipal {
        matar: true,
        ..OrdenPrincipal::default()
    };
    let o = colgado.mientras_muere(A | B);
    assert_eq!((o.cedidos, o.acusados, o.acuse), (A | B, 0, 0));
    assert!(o.a_medias(), "hay que volver a mirar enseguida");
}

#[test]
fn un_acuse_de_antes_de_soltar_no_vale() {
    let mut s = Motor::default();
    assert_eq!(s.paso(100, A | B, 0, VistoDesdeMotor::Ausente).edicion, 1);
    // Publicada con el identificador 5.
    s.paso(200, A | B, 5, VistoDesdeMotor::Ausente);
    let acuse = |edicion, acusados| VistoDesdeMotor::Presente {
        acuse: 5,
        edicion,
        acusados,
        oculto: false,
    };
    let primera = s.edicion;
    assert_eq!(s.paso(300, A | B, 5, acuse(primera, A | B)).mostrar, A | B);
    // Suelta B y lo vuelve a pedir sin que el principal haya mirado.
    assert_eq!(s.paso(400, A, 5, acuse(primera, A | B)).mostrar, A);
    // Lo recién soltado no se pide enseguida: que el principal lo vea antes.
    assert_eq!(s.paso(1399, A | B, 5, acuse(primera, A | B)).tipos, A);
    let o = s.paso(1400, A | B, 5, acuse(primera, A | B));
    assert_eq!(o.tipos, A | B);
    assert_eq!(o.mostrar, A, "acuse viejo");
    // Puede que el principal lo esté pintando con lo que leyó entre medias.
    assert_eq!(s.paso(1600, A | B, 5, acuse(primera + 1, A | B)).mostrar, A);
    assert_eq!(
        s.paso(1700, A | B, 5, acuse(o.edicion, A | B)).mostrar,
        A | B
    );
    // Sin principal sigue lo confirmado, y nada más.
    assert_eq!(
        s.paso(1800, TODOS, 5, VistoDesdeMotor::Ausente).mostrar,
        A | B
    );
    assert_eq!(s.paso(1900, TODOS, 5, VistoDesdeMotor::Ajeno).mostrar, 0);
}

struct Actual {
    logica: Principal,
    desfase: u64,
    siguiente: u64,
    colgado_hasta: u64,
    /// Entre leer la reclamación y publicar puede pasar cualquier cosa.
    a_medias: Option<(u64, Option<Reclamacion>)>,
    oculto: bool,
    orden: OrdenPrincipal,
    /// Lo que aún se ve de lo que acaba de quitar.
    en_pantalla_hasta: u64,
    quitados: Tipos,
}

#[derive(Default)]
struct Nuevo {
    logica: Motor,
    siguiente: u64,
    colgado_hasta: u64,
    reclamacion: Option<Reclamacion>,
    ventanas: Tipos,
    oculto: bool,
}

struct Mundo {
    t: u64,
    actual: Option<Actual>,
    nuevo: Option<Nuevo>,
    /// Los tipos que el motor podría pintar ahora mismo: uno que falla solo, sin
    /// permiso o con una de sus ventanas caída, no está.
    sanos: Tipos,
    ids: u64,
    ninguno_desde: [Option<u64>; 3],
    hubo_colgado: [bool; 3],
    cesiones: u64,
    sueltos: u64,
    matados: u64,
    /// Avisos sonoros: el que hay ahora, qué proceso lo ha intentado ya (con
    /// los reinicios, son muchos) y cuántas veces ha sonado.
    tabla: Vec<std::sync::atomic::AtomicU64>,
    aviso: u32,
    procesos: [u32; 2],
    siguiente_proceso: u32,
    intentado: Vec<u32>,
    sonado: u32,
}

impl Mundo {
    fn visto(&self) -> Option<Reclamacion> {
        self.nuevo.as_ref()?.reclamacion
    }

    fn arrancar_actual(&mut self, azar: &mut Azar) {
        let desfase = azar.hasta(1_000_000);
        let (logica, orden) = Principal::arrancar(self.t + desfase, self.visto());
        self.actual = Some(Actual {
            logica,
            desfase,
            siguiente: self.t + azar.hasta(500),
            colgado_hasta: 0,
            a_medias: None,
            oculto: azar.una_de(5),
            orden,
            en_pantalla_hasta: 0,
            quitados: 0,
        });
    }

    fn paso_actual(&mut self, azar: &mut Azar) {
        let (t, visto) = (self.t, self.visto());
        let Some(g) = &mut self.actual else { return };
        if t < g.colgado_hasta {
            return;
        }
        let Some((cuando, leida)) = g.a_medias else {
            if t >= g.siguiente {
                g.siguiente = t + 50 + azar.hasta(431);
                // Casi siempre seguido; a veces lo interrumpen.
                let espera = if azar.una_de(4) {
                    azar.hasta(200) * 10
                } else {
                    0
                };
                g.a_medias = Some((t + espera, visto));
                if espera == 0 {
                    self.paso_actual(azar);
                }
            }
            return;
        };
        if t < cuando {
            return;
        }
        g.a_medias = None;
        let antes = g.orden.cedidos;
        g.orden = g.logica.paso(t + g.desfase, leida);
        if g.orden.a_medias() {
            // Un temporizador no es exacto.
            g.siguiente = t + PRISA + azar.hasta(40);
        }
        let quitados = g.orden.cedidos & !antes;
        if quitados != 0 {
            g.quitados = quitados;
            g.en_pantalla_hasta = t + azar.hasta(91);
            self.cesiones += u64::from(quitados.count_ones());
        }
        if g.orden.matar {
            self.nuevo = None;
            self.matados += 1;
        }
    }

    fn paso_nuevo(&mut self, azar: &mut Azar) {
        let principal = self
            .actual
            .as_ref()
            .map_or(VistoDesdeMotor::Ausente, |g| presente(g.orden, g.oculto));
        let Some(n) = &mut self.nuevo else { return };
        if self.t < n.colgado_hasta || self.t < n.siguiente {
            return;
        }
        n.siguiente = self.t + 10 + azar.hasta(241);
        let mut id = 0;
        if let Some(r) = &mut n.reclamacion {
            r.latido += 1;
            id = r.id;
        }
        let orden = n.logica.paso(self.t, self.sanos, id, principal);
        if n.ventanas & !orden.mostrar != 0 && orden.mostrar != 0 {
            self.sueltos += 1;
        }
        n.ventanas = orden.mostrar;
        n.oculto = orden.oculto.unwrap_or(false);
        if orden.tipos == 0 {
            n.reclamacion = None;
        } else if let Some(r) = &mut n.reclamacion {
            (r.edicion, r.tipos) = (orden.edicion, orden.tipos);
        } else {
            self.ids += 1;
            n.reclamacion = m(self.ids, 0, orden.edicion, orden.tipos);
        }
    }

    fn suceso(&mut self, azar: &mut Azar) {
        let t = self.t;
        match azar.hasta(16) {
            0 if self.actual.is_none() => self.arrancar_actual(azar),
            1 if azar.una_de(3) => self.actual = None,
            2 => {
                if let Some(g) = &mut self.actual {
                    g.colgado_hasta = t + 100 + azar.hasta(12000);
                }
            }
            3 | 4 if self.nuevo.is_none() => {
                self.nuevo = Some(Nuevo {
                    siguiente: t + azar.hasta(300),
                    ..Nuevo::default()
                });
            }
            5 if azar.una_de(2) => self.nuevo = None,
            6 => {
                if let Some(n) = &mut self.nuevo {
                    n.colgado_hasta = t + 100 + azar.hasta(12000);
                }
            }
            7 => {
                if let Some(g) = &mut self.actual
                    && t >= g.colgado_hasta
                {
                    g.oculto = !g.oculto;
                }
            }
            // Un widget falla solo, o vuelve.
            8..=11 => self.sanos ^= [A, B, C][usize::try_from(azar.hasta(3)).expect("índice")],
            12 | 13 => self.sanos = TODOS,
            // Un aviso nuevo, si al anterior ya le ha dado tiempo.
            14 => {
                self.aviso += 1;
                self.intentado.clear();
                self.sonado = 0;
            }
            _ => {}
        }
    }

    /// Lo que se ve de cada programa.
    fn se_ve(&self) -> (Tipos, Tipos) {
        let actual = self.actual.as_ref().filter(|g| !g.oculto).map_or(0, |g| {
            let saliendo = if self.t < g.en_pantalla_hasta {
                g.quitados
            } else {
                0
            };
            (TODOS & !g.orden.cedidos) | saliendo
        });
        let nuevo = self
            .nuevo
            .as_ref()
            .filter(|n| !n.oculto)
            .map_or(0, |n| n.ventanas);
        (actual, nuevo)
    }

    /// Quien pinta los avisos los toca, si no están tocados. Cada proceso, al ver
    /// uno por primera vez, quiere tocarlo.
    fn sonar(&mut self) {
        let (actual, nuevo) = self.se_ve();
        let vivos = [
            self.actual.as_ref().map(|g| g.colgado_hasta),
            self.nuevo.as_ref().map(|n| n.colgado_hasta),
        ];
        for (i, ve) in [actual, nuevo].into_iter().enumerate() {
            let Some(hasta) = vivos[i] else {
                self.procesos[i] = 0;
                continue;
            };
            if self.procesos[i] == 0 {
                // El que vuelve es otro proceso y no recuerda nada.
                self.siguiente_proceso += 1;
                self.procesos[i] = self.siguiente_proceso;
            }
            let proceso = self.procesos[i];
            if ve & C != 0 && self.t >= hasta && !self.intentado.contains(&proceso) {
                self.intentado.push(proceso);
                let minuto = 1000 + self.t / 60_000;
                self.sonado += u32::from(sonido::anotar(&self.tabla, proceso, self.aviso, minuto));
            }
        }
        assert!(self.sonado <= 1, "suena dos veces");
    }

    fn comprobar(&mut self, historia: u64) {
        let t = self.t;
        let (actual, nuevo) = self.se_ve();
        assert_eq!(
            actual & nuevo,
            0,
            "historia {historia}, t={t}: el mismo widget en los dos"
        );
        let podria = self
            .actual
            .as_ref()
            .is_some_and(|g| t >= g.colgado_hasta && !g.oculto && g.a_medias.is_none());
        let colgado = self.nuevo.as_ref().is_some_and(|n| t < n.colgado_hasta);
        for (i, tipo) in [A, B, C].into_iter().enumerate() {
            if !podria || (actual | nuevo) & tipo != 0 {
                (self.ninguno_desde[i], self.hubo_colgado[i]) = (None, false);
                continue;
            }
            let desde = *self.ninguno_desde[i].get_or_insert(t);
            self.hubo_colgado[i] |= colgado;
            let tope = if self.hubo_colgado[i] {
                LATIDO_PERDIDO + 1100
            } else {
                1000
            };
            assert!(
                t - desde <= tope,
                "historia {historia}, t={t}: nadie pinta {i} desde {desde}"
            );
        }
    }
}

/// Miles de historias con tres tipos: además de morir y colgarse los programas,
/// cada widget falla y vuelve por su cuenta, y el principal puede quedarse
/// parado entre leer y publicar.
#[test]
fn en_miles_de_historias_cada_widget_lo_pinta_uno_solo() {
    let (mut cesiones, mut sueltos, mut matados) = (0, 0, 0);
    // Con `VANTARE_HISTORIAS`, una tirada larga.
    let historias =
        std::env::var("VANTARE_HISTORIAS").map_or(5000_u64, |n| n.parse().expect("número"));
    for historia in 1..=historias {
        let mut azar = Azar(historia.wrapping_mul(0x9E37_79B9_7F4A_7C15));
        let mut mundo = Mundo {
            t: 0,
            actual: None,
            nuevo: Some(Nuevo::default()),
            sanos: TODOS,
            ids: 0,
            ninguno_desde: [None; 3],
            hubo_colgado: [false; 3],
            cesiones: 0,
            sueltos: 0,
            matados: 0,
            tabla: (0..sonido::HUECOS)
                .map(|_| std::sync::atomic::AtomicU64::new(0))
                .collect(),
            aviso: 1,
            procesos: [0, 0],
            siguiente_proceso: 0,
            intentado: Vec::new(),
            sonado: 0,
        };
        let ritmo = [30, 150, 600][usize::try_from(azar.hasta(3)).expect("índice")];
        if azar.una_de(2) {
            mundo.arrancar_actual(&mut azar);
        }
        for _ in 0..6000 {
            mundo.t += 10;
            if azar.una_de(ritmo) {
                mundo.suceso(&mut azar);
                mundo.comprobar(historia);
            }
            mundo.paso_actual(&mut azar);
            mundo.comprobar(historia);
            mundo.paso_nuevo(&mut azar);
            mundo.comprobar(historia);
            mundo.sonar();
        }
        cesiones += mundo.cesiones;
        sueltos += mundo.sueltos;
        matados += mundo.matados;
    }
    println!("{cesiones} cesiones, {sueltos} sueltos sin arrastrar, {matados} cerrados");
    assert!(cesiones > 24_000, "{cesiones} cesiones");
    assert!(sueltos > 5_000, "{sueltos} widgets sueltos");
    assert!(matados > 500, "{matados} colgados cerrados");
}
