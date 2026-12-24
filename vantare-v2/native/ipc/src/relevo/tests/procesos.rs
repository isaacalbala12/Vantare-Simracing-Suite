//! El relevo con los avisos reales de Windows y dos procesos sin ventana: este
//! hace de GPUI y otra copia del ejecutable de pruebas, del programa nuevo.

use std::io::{BufRead, BufReader, Write};
use std::process::{Child, ChildStdin, Command, Stdio};
use std::sync::Arc;
use std::sync::atomic::{AtomicU8, Ordering};
use std::sync::mpsc::{Receiver, channel};
use std::time::{Duration, Instant};

use vantare_domain::widget_settings::Kind;

use super::super::sonido::Sonidos;
use super::super::{
    EnlaceMotor, EnlacePrincipal, EnlaceSuplente, LATIDO_PERDIDO, PRISA, Suplentes, Tipos, bit,
};

/// Este mismo ejecutable hace de los dos suplentes.
fn suplentes(exe: &std::path::Path) -> Suplentes {
    Suplentes {
        relativo: exe.to_owned(),
        motor: exe.to_owned(),
    }
}

impl EnlacePrincipal {
    fn pinta(&self) -> bool {
        self.cedidos() == 0
    }
}

const VARIABLE: &str = "VANTARE_RELEVO_PRUEBA";
const PUEDE: u8 = 0;
const NO_PUEDE: u8 = 1;
const COLGADO: u8 = 2;

/// El programa nuevo de mentira. Sin la variable no hace nada.
#[test]
fn hijo() {
    let Ok(tuberia) = std::env::var(VARIABLE) else {
        return;
    };
    let modo = Arc::new(AtomicU8::new(PUEDE));
    let orden = modo.clone();
    std::thread::spawn(move || {
        for linea in std::io::stdin().lock().lines() {
            let nuevo = match linea.as_deref() {
                Ok("puede") => PUEDE,
                Ok("no") => NO_PUEDE,
                Ok("cuelga") => COLGADO,
                _ => break,
            };
            orden.store(nuevo, Ordering::Relaxed);
        }
        std::process::exit(0);
    });
    let mut enlace = EnlaceSuplente::nuevo(&tuberia, std::env::current_exe().expect("exe"));
    let mut visto = String::new();
    loop {
        let modo = modo.load(Ordering::Relaxed);
        let mut pausa = 250;
        if modo != COLGADO {
            let orden = enlace.paso(modo == PUEDE, || {});
            let ahora = match (orden.mostrar, orden.oculto) {
                (false, _) => "escondido",
                (true, Some(true)) => "oculto",
                (true, _) => "visible",
            };
            if ahora != visto {
                println!("RELEVO {ahora}");
                ahora.clone_into(&mut visto);
            }
            if orden.reclamar && !orden.mostrar {
                pausa = 50;
            }
        }
        std::thread::sleep(Duration::from_millis(pausa));
    }
}

struct Hijo {
    proceso: Child,
    entrada: ChildStdin,
    estados: Receiver<String>,
}

impl Hijo {
    fn arrancar(tuberia: &str) -> Self {
        let mut proceso = Command::new(std::env::current_exe().expect("exe"))
            .args([
                "--exact",
                "relevo::tests::procesos::hijo",
                "--nocapture",
                "--test-threads=1",
            ])
            .env(VARIABLE, tuberia)
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .spawn()
            .expect("hijo");
        let entrada = proceso.stdin.take().expect("entrada");
        let salida = proceso.stdout.take().expect("salida");
        let (enviar, estados) = channel();
        std::thread::spawn(move || {
            for linea in BufReader::new(salida).lines().map_while(Result::ok) {
                if let Some((_, estado)) = linea.split_once("RELEVO ")
                    && enviar.send(estado.to_owned()).is_err()
                {
                    break;
                }
            }
        });
        Self {
            proceso,
            entrada,
            estados,
        }
    }

    fn decir(&mut self, orden: &str) {
        writeln!(self.entrada, "{orden}").expect("orden al hijo");
    }
}

impl Drop for Hijo {
    fn drop(&mut self) {
        let _ya_muerto = self.proceso.kill();
        let _recogido = self.proceso.wait();
    }
}

/// Lo que hace GPUI: un paso cada 500 ms. Comprueba a cada vuelta que nunca
/// pinta mientras el hijo dice que se le ve, y devuelve cuánto tardó `hasta`.
fn gpui_hasta(
    gpui: &mut EnlacePrincipal,
    hijo: &Hijo,
    estado: &mut String,
    que: &str,
    hasta: impl Fn(bool, &str) -> bool,
) -> Duration {
    let inicio = Instant::now();
    // El primer paso, a un periodo entero: el peor caso.
    let mut siguiente = inicio + Duration::from_millis(500);
    let mut sin_nadie = None;
    loop {
        if Instant::now() >= siguiente {
            gpui.paso();
            siguiente += Duration::from_millis(500);
        }
        while let Ok(nuevo) = hijo.estados.try_recv() {
            *estado = nuevo;
        }
        assert!(
            !(gpui.pinta() && estado == "visible"),
            "{que}: los dos a la vez"
        );
        if !gpui.pinta() && estado == "escondido" {
            sin_nadie.get_or_insert_with(Instant::now);
        }
        if hasta(gpui.pinta(), estado) {
            let hueco = sin_nadie.map_or(0, |t| t.elapsed().as_millis());
            println!(
                "{que}: {} ms, {hueco} sin nadie",
                inicio.elapsed().as_millis()
            );
            assert!(hueco < 1000, "{que}: {hueco} ms sin Relative");
            return inicio.elapsed();
        }
        assert!(inicio.elapsed() < Duration::from_secs(8), "{que}: no llega");
        std::thread::sleep(Duration::from_millis(5));
    }
}

#[test]
fn relevo_entre_dos_procesos_de_verdad() {
    let tuberia = format!("vantare-test-relevo-{}", std::process::id());
    let exe = std::env::current_exe().expect("exe");
    let mut gpui = EnlacePrincipal::arrancar(&tuberia, suplentes(&exe), false);
    assert!(gpui.pinta());
    let mut hijo = Hijo::arrancar(&tuberia);
    let mut estado = "escondido".to_owned();
    gpui_hasta(
        &mut gpui,
        &hijo,
        &mut estado,
        "arranque y cesión",
        |p, e| !p && e == "visible",
    );

    gpui.oculto(true);
    gpui_hasta(&mut gpui, &hijo, &mut estado, "bandeja oculta", |_, e| {
        e == "oculto"
    });
    gpui.oculto(false);
    gpui_hasta(&mut gpui, &hijo, &mut estado, "bandeja muestra", |_, e| {
        e == "visible"
    });

    hijo.decir("no");
    let soltar = gpui_hasta(&mut gpui, &hijo, &mut estado, "suelta y vuelve", |p, e| {
        p && e == "escondido"
    });
    assert!(soltar < Duration::from_secs(1), "{soltar:?}");
    hijo.decir("puede");
    gpui_hasta(&mut gpui, &hijo, &mut estado, "recupera y cede", |p, e| {
        !p && e == "visible"
    });

    // Muerte brusca: sin despedirse.
    hijo.proceso.kill().expect("matar");
    hijo.proceso.wait().expect("muerto");
    "escondido".clone_into(&mut estado);
    let muerte = gpui_hasta(&mut gpui, &hijo, &mut estado, "muerte brusca", |p, _| p);
    assert!(muerte < Duration::from_secs(1), "{muerte:?}");

    let mut hijo = Hijo::arrancar(&tuberia);
    gpui_hasta(
        &mut gpui,
        &hijo,
        &mut estado,
        "reinicio del nuevo",
        |p, e| !p && e == "visible",
    );
    hijo.decir("cuelga");
    let colgado = Instant::now();
    // Colgado, su ventana sigue en pantalla hasta que se le cierra.
    let mut antes = 0;
    while !gpui.pinta() {
        // Con el colgado ya cerrándose solo falta que muera.
        let espera = if gpui.a_medias() {
            PRISA
        } else {
            antes = gpui.sin_latir();
            500
        };
        std::thread::sleep(Duration::from_millis(espera));
        gpui.paso();
        assert!(colgado.elapsed() < Duration::from_secs(8), "no se recupera");
    }
    println!("colgado: {} ms", colgado.elapsed().as_millis());
    // Ni antes de tiempo ni un paso tarde. Lo que tarde cada paso es del sistema:
    // con el procesador lleno, medirlo por fuera falla sin que falle nada.
    assert!(antes < LATIDO_PERDIDO, "tarde: ya llevaba {antes} ms");
    assert!(gpui.sin_latir() >= LATIDO_PERDIDO, "antes de tiempo");
    assert!(
        hijo.proceso.try_wait().expect("estado").is_some(),
        "el colgado sigue vivo"
    );
}

#[test]
fn gpui_que_vuelve_respeta_al_que_ya_lo_tiene() {
    let tuberia = format!("vantare-test-relevo-vuelta-{}", std::process::id());
    let exe = std::env::current_exe().expect("exe");
    let mut gpui = EnlacePrincipal::arrancar(&tuberia, suplentes(&exe), false);
    let hijo = Hijo::arrancar(&tuberia);
    let mut estado = "escondido".to_owned();
    gpui_hasta(&mut gpui, &hijo, &mut estado, "cesión", |p, e| {
        !p && e == "visible"
    });
    drop(gpui);
    // Sin GPUI el nuevo se queda; el que vuelve no llega a pintarlo.
    std::thread::sleep(Duration::from_millis(600));
    assert!(hijo.estados.try_recv().is_err(), "cambió sin GPUI");
    let mut gpui = EnlacePrincipal::arrancar(&tuberia, suplentes(&exe), true);
    assert!(!gpui.pinta(), "GPUI pintaría encima del nuevo");
    gpui_hasta(&mut gpui, &hijo, &mut estado, "vuelve oculto", |p, e| {
        !p && e == "oculto"
    });
}

#[test]
fn un_proceso_que_no_es_el_programa_nuevo_no_quita_el_relative() {
    let tuberia = format!("vantare-test-relevo-ajeno-{}", std::process::id());
    let otro = std::env::current_exe()
        .expect("exe")
        .with_file_name("no-es-el-relative.exe");
    let mut gpui = EnlacePrincipal::arrancar(&tuberia, suplentes(&otro), false);
    let _hijo = Hijo::arrancar(&tuberia);
    for _ in 0..6 {
        std::thread::sleep(Duration::from_millis(250));
        assert_eq!(gpui.paso(), 0, "cedió a un proceso ajeno");
    }
}

const REL: Tipos = bit(Kind::Relative);
const TABLA: Tipos = bit(Kind::Standings);

/// Pasos de los dos lados hasta que se cumpla `hasta`, comprobando que ningún
/// tipo se ve en los dos.
fn motor_hasta(
    gpui: &mut EnlacePrincipal,
    motor: &mut EnlaceMotor,
    puede: Tipos,
    hasta: impl Fn(Tipos, Tipos) -> bool,
) {
    for _ in 0..100 {
        let mut escondidos = 0;
        let orden = motor.paso(puede, |tipos| escondidos = tipos);
        assert_eq!(escondidos, !orden.mostrar);
        let cedidos = gpui.paso();
        assert_eq!(orden.mostrar & !cedidos, 0, "en los dos");
        if hasta(cedidos, orden.mostrar) {
            return;
        }
        std::thread::sleep(Duration::from_millis(20));
    }
    panic!("no llega");
}

/// Con los avisos de verdad: ceder dos, soltar uno, y que el formato de un
/// programa no lo entienda el otro.
#[test]
fn el_motor_cede_por_tipos_y_no_convive_con_vantare_relativo() {
    let tuberia = format!("vantare-test-relevo-motor-{}", std::process::id());
    let exe = std::env::current_exe().expect("exe");
    let mut gpui = EnlacePrincipal::arrancar(&tuberia, suplentes(&exe), false);
    let mut motor = EnlaceMotor::nuevo(&tuberia, exe.clone());
    motor_hasta(&mut gpui, &mut motor, REL | TABLA, |c, m| {
        c == REL | TABLA && m == c
    });
    motor_hasta(&mut gpui, &mut motor, TABLA, |c, m| {
        c == TABLA && m == TABLA
    });
    motor_hasta(&mut gpui, &mut motor, REL | TABLA, |_, m| m == REL | TABLA);
    // El Relative suelto no puede reclamar mientras la tenga el motor.
    let mut relativo = EnlaceSuplente::nuevo(&tuberia, exe);
    for _ in 0..20 {
        assert!(!relativo.paso(true, || {}).mostrar);
        motor.paso(REL | TABLA, |_| {});
        assert_eq!(gpui.paso(), REL | TABLA);
        std::thread::sleep(Duration::from_millis(10));
    }
    // El motor se va: lo suyo vuelve, y ahora sí, el Relative suelto.
    drop(motor);
    assert_eq!(gpui.paso(), 0);
    let mut visto = false;
    for _ in 0..100 {
        visto |= relativo.paso(true, || {}).mostrar;
        assert!(!visto || gpui.cedidos() == REL);
        gpui.paso();
        std::thread::sleep(Duration::from_millis(10));
    }
    assert!(visto && gpui.cedidos() == REL);
}

/// Un programa solo puede reclamar en su formato: el Relative suelto no se lleva
/// otros tipos y otro ejecutable no se hace pasar por el motor.
#[test]
fn cada_formato_es_de_su_ejecutable() {
    let tuberia = format!("vantare-test-relevo-formato-{}", std::process::id());
    let exe = std::env::current_exe().expect("exe");
    let solo_relativo = Suplentes {
        relativo: exe.clone(),
        motor: exe.with_file_name("vantare-motor-overlays.exe"),
    };
    let mut gpui = EnlacePrincipal::arrancar(&tuberia, solo_relativo, false);
    let mut motor = EnlaceMotor::nuevo(&tuberia, exe);
    for _ in 0..30 {
        assert_eq!(motor.paso(REL | TABLA, |_| {}).mostrar, 0);
        assert_eq!(gpui.paso(), 0);
        std::thread::sleep(Duration::from_millis(10));
    }
}

/// El que tocó el aviso se muere; el que recupera el widget no lo repite.
#[test]
fn un_aviso_sonoro_no_se_repite_aunque_muera_quien_lo_toco() {
    let tuberia = format!("vantare-test-sonidos-{}", std::process::id());
    let aviso = "session:1:2/Carrera/5";
    let actual = Sonidos::abrir(&tuberia).expect("tabla");
    let motor = Sonidos::abrir(&tuberia).expect("tabla");
    assert!(motor.toca(aviso));
    drop(motor);
    assert!(!actual.toca(aviso), "suena dos veces");
    let motor = Sonidos::abrir(&tuberia).expect("tabla");
    assert!(!motor.toca(aviso), "lo repite al reiniciarse");
    let otro = "session:1:2/Carrera/1";
    assert!(actual.toca(otro) && !motor.toca(otro));
}
