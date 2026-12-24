//! Tercera revisión (#3048): historias al azar para la traza en anillo y basura
//! para los lectores de imágenes y trazados.
use super::*;
use crate::escena::trazos::{Figura, Muestra, Senal, Union};

struct Azar(u64);
impl Azar {
    fn n(&mut self, tope: u64) -> u64 {
        self.0 ^= self.0 << 13;
        self.0 ^= self.0 >> 7;
        self.0 ^= self.0 << 17;
        self.0 % tope
    }
    fn f(&mut self, desde: f64, hasta: f64) -> f64 {
        desde + (hasta - desde) * self.n(1_000_001) as f64 / 1.0e6
    }
    fn una_de(&mut self, n: u64) -> bool {
        self.n(n) == 0
    }
}

fn aspecto(a: &mut Azar) -> Traza {
    let tinta = |a: &mut Azar| crate::escena::capas::Color {
        r: a.f(0.0, 1.0) as f32,
        g: a.f(0.0, 1.0) as f32,
        b: a.f(0.0, 1.0) as f32,
        a: 1.0,
    };
    let senales = (0..=a.n(3))
        .map(|_| Senal {
            color: tinta(a),
            negativo: a.una_de(3).then(|| tinta(a)),
            ancho: a.f(0.5, 7.0) as f32,
            relleno: if a.una_de(2) { 0.0 } else { 0.3 },
            union: [
                None,
                Some(Union::Inglete),
                Some(Union::Redonda),
                Some(Union::Bisel),
            ][a.n(4) as usize],
        })
        .collect();
    Traza {
        fin: 0.0,
        ventana: a.f(0.5, 8.0),
        rango: if a.una_de(4) {
            [1.0, -1.0]
        } else {
            [-1.0, 1.0]
        },
        base: a.f(-1.0, 1.0) as f32,
        holgura: a.f(0.0, 6.0) as f32,
        senales,
        muestras: Vec::new(),
    }
}

/// Un paso de la historia: muestras nuevas, huecos, instantes repetidos,
/// correcciones, saltos y vueltas atrás.
fn seguir(t: &mut Traza, a: &mut Azar) {
    let salto = match a.n(40) {
        0 => a.f(1.0, 3.0) * t.ventana,
        1 => -a.f(0.0, 2.0) * t.ventana,
        2..=6 => 0.0,
        _ => a.f(0.0, 0.2) * t.ventana,
    };
    t.fin += salto;
    if salto < 0.0 {
        let fin = t.fin;
        t.muestras.retain(|m| m.x <= fin);
    }
    for _ in 0..a.n(5) {
        let ultima = t.muestras.last().map_or(t.fin - t.ventana, |m| m.x);
        let x = if a.una_de(5) {
            ultima
        } else {
            a.f(ultima.min(t.fin), t.fin.max(ultima))
        };
        let mut y = [None; 4];
        for v in y.iter_mut().take(t.senales.len()) {
            *v = (!a.una_de(8)).then(|| a.f(-1.3, 1.3) as f32);
        }
        t.muestras.push(Muestra { x, y });
    }
    if a.una_de(10)
        && let Some(m) = t.muestras.last_mut()
    {
        m.y[0] = Some(a.f(-1.0, 1.0) as f32);
    }
    // El autor recorta por donde quiere, a veces de más.
    if a.una_de(3) {
        let desde = t.fin - t.ventana * [1.0, 1.5, 0.9][a.n(3) as usize];
        t.muestras.retain(|m| m.x >= desde);
    }
}

#[test]
fn revision3_el_anillo_no_deja_restos_en_historias_al_azar() -> Resultado<()> {
    let (d2d, texto) = dispositivo()?;
    let (ancho, alto) = (150_i64, 40);
    let (mut peor, mut sueltas) = ((0, 0, 0), 0);
    for historia in 0..150_u64 {
        let mut a = Azar(0x1234_5678_9abc_def1 ^ (historia * 7_919_317));
        let densidad = [1.0_f32, 1.25, 1.5, 2.0][a.n(4) as usize];
        let mut t = aspecto(&mut a);
        t.fin = a.f(0.0, 90_000.0);
        let mut rec = Recorrido::nuevo(Arc::new(t.clone()), ancho, 40.0, 150.0, densidad);
        let mut anillo = Mapa::nuevo(&d2d, ancho, alto)?;
        let mut entero = Mapa::nuevo(&d2d, ancho, alto)?;
        poner_al_dia(&rec, Falta::Todo, alto, &texto.figuras, &mut anillo)?;
        for paso in 0..50 {
            seguir(&mut t, &mut a);
            assert!(t.valida());
            let falta = rec.avanzar(Arc::new(t.clone()));
            sueltas += u32::from(falta != Falta::Todo);
            poner_al_dia(&rec, falta, alto, &texto.figuras, &mut anillo)?;
            if paso % 5 != 4 {
                continue;
            }
            poner_al_dia(&rec, Falta::Todo, alto, &texto.figuras, &mut entero)?;
            let (x, y) = (anillo.leer()?, entero.leer()?);
            // Lo quitado de la historia puede verse hasta que sale.
            let primera = t.muestras.first().map_or(f64::MAX, |m| {
                rec.traza.x(rec.escalas, m.x) + 16.0 * f64::from(densidad)
            });
            let mut distintos = 0;
            for (n, (x, y)) in x.chunks(4).zip(y.chunks(4)).enumerate() {
                let columna = (n as i64 % ancho - rec.izquierda).rem_euclid(ancho);
                if (columna + rec.izquierda) as f64 > primera {
                    distintos += u32::from(x.iter().zip(y).any(|(x, y)| x.abs_diff(*y) > 40));
                }
            }
            if distintos > peor.0 {
                peor = (distintos, historia, paso);
            }
        }
    }
    println!("{sueltas} pasos por columnas; peor: {peor:?}");
    assert!(sueltas > 3000, "casi todo se repinta entero: {sueltas}");
    assert!(
        peor.0 <= 8,
        "{} píxeles de resto en la historia {}, paso {}",
        peor.0,
        peor.1,
        peor.2
    );
    Ok(())
}

/// Nada de lo que se lea puede tirar el programa.
#[test]
fn revision3_basura_en_svg_png_y_trazados() {
    let mut a = Azar(0xdead_beef_1234_5677);
    let bueno = std::fs::read(concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/tests/fixtures/dibujo/banderas-100.png"
    ))
    .expect("PNG");
    let svg = std::fs::read(concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../ui/src/pedals_telemetry/wheels/alpine-a424.svg"
    ))
    .unwrap_or_else(|_| {
        b"<svg viewBox='0 0 9 9'><path d='M1 1a3 2 9 0 1 4 4z' stroke='#fff'/></svg>".to_vec()
    });
    for base in [&bueno, &svg] {
        for _ in 0..1500 {
            let mut malo = base.clone();
            for _ in 0..=a.n(4) {
                let i = a.n(malo.len() as u64) as usize;
                malo[i] = if a.una_de(2) {
                    b"0123456789.-eMLACSZ<>/'\" "[a.n(25) as usize]
                } else {
                    a.n(256) as u8
                };
            }
            let _leida = receta::leer_imagen(&malo);
        }
    }
    let letras = b"MmLlHhVvCcSsQqTtAaZz0123456789.-e, ";
    for _ in 0..60_000 {
        let mut d = b"M1 1".to_vec();
        for _ in 0..a.n(40) {
            d.push(letras[a.n(letras.len() as u64) as usize]);
        }
        let d = String::from_utf8(d).expect("ASCII");
        let _leida =
            receta::leer_imagen(format!("<svg viewBox='0 0 9 9'><path d='{d}'/></svg>").as_bytes());
    }
    for _ in 0..50_000 {
        let f = Figura::arco(a.f(-1e6, 1e6) as f32, a.f(-1e6, 1e6) as f32);
        assert!(f.is_none_or(|f| f.valida()), "un arco que se sale");
    }
}
