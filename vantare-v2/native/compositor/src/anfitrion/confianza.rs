//! Cuánto se fía el anfitrión de un widget: si falla a ratos deja de quitárselo
//! al programa actual, y si va lento se apaga.

use windows::Win32::Foundation::FILETIME;
use windows::Win32::System::Threading::{GetCurrentThread, GetThreadTimes};

/// Tras cada tropiezo, cuánto se espera para volver a pedirlo. Al siguiente se
/// queda con el programa actual hasta que cambie algo de verdad.
const ESPERAS_S: [f64; 2] = [1.0, 10.0];

#[derive(Default)]
pub struct Confianza {
    tropiezos: usize,
    hasta: f64,
}

impl Confianza {
    /// Pintaba bien y ha dejado de hacerlo. Devuelve si ya no se le da más.
    pub fn tropezar(&mut self, ahora: f64) -> bool {
        let espera = ESPERAS_S.get(self.tropiezos);
        self.hasta = espera.map_or(f64::INFINITY, |s| ahora + s);
        self.tropiezos += 1;
        self.agotada()
    }

    /// Se puede volver a pedir.
    pub fn hay(&self, ahora: f64) -> bool {
        ahora >= self.hasta
    }

    pub fn agotada(&self) -> bool {
        self.hasta == f64::INFINITY
    }
}

/// Lo que gasta de procesador este hilo. Por el reloj, un tirón de todo el equipo
/// (el juego cargando una pista) parecería culpa del widget que estuviera
/// pintando. Avanza a saltos de unos 16 ms: aquí basta.
pub struct Gasto(f64);

impl Gasto {
    pub fn empezar() -> Self {
        Self(cpu_s())
    }

    pub fn segundos(&self) -> f64 {
        (cpu_s() - self.0).max(0.0)
    }
}

fn cpu_s() -> f64 {
    let mut t = [FILETIME::default(); 4];
    let [nacido, muerto, nucleo, usuario] = &mut t;
    // SAFETY: el seudoidentificador del hilo no se cierra; los cuatro destinos viven aquí.
    if unsafe { GetThreadTimes(GetCurrentThread(), nacido, muerto, nucleo, usuario) }.is_err() {
        return 0.0;
    }
    let s = |t: &FILETIME| {
        (f64::from(t.dwHighDateTime) * 4_294_967_296.0 + f64::from(t.dwLowDateTime)) / 1.0e7
    };
    s(&t[2]) + s(&t[3])
}

/// Lo que puede tardar un widget en una foto sin que lo noten los demás: todos
/// van en el mismo hilo.
const HOLGURA_S: f64 = 0.1;
/// Retraso acumulado que ya se nota.
const DEUDA_S: f64 = 0.25;
/// Una sola vez así no se repite: con cuatro segundos sin latir, el programa
/// actual cerraría este.
const INTOLERABLE_S: f64 = 1.0;

#[derive(Debug, PartialEq, Eq)]
pub enum Paso {
    Bien,
    /// Se nota; puede haber sido el equipo y no el widget.
    Aviso,
    Apagar,
}

/// Lo que lleva retrasado a los demás. Se perdona poco a poco: un tirón suelto
/// del equipo no apaga a nadie.
#[derive(Default)]
pub struct Lentitud {
    deuda: f64,
    avisado: bool,
    a_tiempo: u32,
}

impl Lentitud {
    pub fn anotar(&mut self, segundos: f64) -> Paso {
        self.deuda = (self.deuda + segundos - HOLGURA_S).max(0.0);
        self.a_tiempo = if segundos < HOLGURA_S {
            self.a_tiempo.saturating_add(1)
        } else {
            0
        };
        if self.a_tiempo > 100 {
            self.avisado = false;
        }
        if segundos >= INTOLERABLE_S {
            return Paso::Apagar;
        }
        if self.deuda < DEUDA_S {
            return Paso::Bien;
        }
        self.deuda = 0.0;
        if std::mem::replace(&mut self.avisado, true) {
            Paso::Apagar
        } else {
            Paso::Aviso
        }
    }
}

/// Un widget lento de mentira: gasta procesador, no duerme.
#[cfg(test)]
pub fn trabajar(ms: u64) {
    let g = Gasto::empezar();
    #[allow(clippy::cast_precision_loss)]
    while g.segundos() < ms as f64 / 1000.0 {
        std::hint::spin_loop();
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn tras_pocos_tropiezos_se_deja_de_intentar() {
        let mut c = Confianza::default();
        assert!(c.hay(0.0));
        assert!(!c.tropezar(100.0) && !c.hay(100.9) && c.hay(101.0));
        assert!(!c.tropezar(200.0) && !c.hay(209.0) && c.hay(210.0));
        assert!(c.tropezar(300.0) && !c.hay(1.0e9));
    }

    #[test]
    fn solo_cuenta_lo_que_gasta_el_y_no_lo_que_espera() {
        let g = Gasto::empezar();
        std::thread::sleep(std::time::Duration::from_millis(300));
        assert!(g.segundos() < 0.1, "{}", g.segundos());
        super::trabajar(200);
        assert!(g.segundos() > 0.15, "{}", g.segundos());
    }

    #[test]
    fn se_apaga_el_lento_y_no_el_que_sufre_un_tiron() {
        let mut l = Lentitud::default();
        assert_eq!(l.anotar(0.4), Paso::Aviso);
        assert_eq!(l.anotar(0.4), Paso::Apagar);
        // Un tirón de vez en cuando, con fotos normales entre medias.
        let mut l = Lentitud::default();
        for _ in 0..20 {
            assert_ne!(l.anotar(0.5), Paso::Apagar);
            for _ in 0..200 {
                assert_eq!(l.anotar(0.002), Paso::Bien);
            }
        }
        // Siempre un poco lento: también.
        let mut l = Lentitud::default();
        assert!((0..10).any(|_| l.anotar(0.16) == Paso::Apagar));
        // Antes de que se pierda el latido.
        assert_eq!(Lentitud::default().anotar(1.2), Paso::Apagar);
    }
}
