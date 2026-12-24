//! Lectura de las imágenes embebidas: un SVG sencillo o un PNG de 8 bits.
//! Sin red, sin rutas y sin interpretar nada más: lo que no se entiende se
//! rechaza al cargar, para que no salga un dibujo distinto del original.
#![allow(clippy::many_single_char_names)] // Geometría: x, y, r, m…
use crate::escena::capas::Color;
use crate::escena::trazos::{Extremo, Figura, Imagen, Orden, Pieza, Pluma, TOPE_PUNTOS, Union};
use std::io::Read;

const TOPE_BYTES: usize = 1024 * 1024;
const TOPE_PIEZAS: usize = 2048;
const TOPE_LADO: u32 = 2048;
type Resultado<T> = Result<T, String>;

pub(crate) fn leer(bytes: &[u8]) -> Resultado<Imagen> {
    if bytes.len() > TOPE_BYTES {
        return Err("Imagen mayor de 1 MiB".into());
    }
    let imagen = if bytes.starts_with(b"\x89PNG\r\n\x1a\n") {
        png(&bytes[8..])?
    } else {
        svg(std::str::from_utf8(bytes).map_err(|_| "No es un PNG ni un SVG en UTF-8")?)?
    };
    if imagen.valida() {
        Ok(imagen)
    } else {
        Err("Imagen vacía, con números fuera de rango o figuras muy lejos de su viewBox".into())
    }
}

// ---------------------------------------------------------------- trazados

struct Numeros<'a> {
    resto: &'a [u8],
}
impl Numeros<'_> {
    fn saltar(&mut self) {
        while let [b' ' | b',' | b'\t' | b'\r' | b'\n', resto @ ..] = self.resto {
            self.resto = resto;
        }
    }
    fn orden(&mut self) -> Option<u8> {
        self.saltar();
        let letra = self
            .resto
            .first()
            .copied()
            .filter(u8::is_ascii_alphabetic)?;
        self.resto = &self.resto[1..];
        Some(letra)
    }
    fn quedan(&mut self) -> bool {
        self.saltar();
        self.resto
            .first()
            .is_some_and(|c| c.is_ascii_digit() || b"+-.".contains(c))
    }
    fn numero(&mut self) -> Resultado<f32> {
        self.saltar();
        let mut largo = 0;
        let (mut punto, mut exponente, mut cifras) = (false, false, false);
        while let Some(c) = self.resto.get(largo) {
            match c {
                b'0'..=b'9' => cifras = true,
                b'+' | b'-' if largo == 0 || matches!(self.resto[largo - 1], b'e' | b'E') => {}
                b'.' if !punto && !exponente => punto = true,
                b'e' | b'E' if cifras && !exponente => exponente = true,
                _ => break,
            }
            largo += 1;
        }
        let texto = std::str::from_utf8(&self.resto[..largo]).unwrap_or("");
        let valor = texto
            .parse::<f32>()
            .ok()
            .filter(|v| v.is_finite() && v.abs() <= 1.0e6)
            .ok_or("Número ausente o fuera de rango en un trazado")?;
        self.resto = &self.resto[largo..];
        Ok(valor)
    }
    fn par(&mut self) -> Resultado<[f32; 2]> {
        Ok([self.numero()?, self.numero()?])
    }
    /// Los indicadores de un arco pueden ir pegados: `a1 1 0 01 5 5`.
    fn indicador(&mut self) -> Resultado<bool> {
        self.saltar();
        let v = match self.resto.first() {
            Some(b'0') => false,
            Some(b'1') => true,
            _ => return Err("Indicador de arco distinto de 0 y 1".into()),
        };
        self.resto = &self.resto[1..];
        Ok(v)
    }
}
fn suma(a: [f32; 2], b: [f32; 2]) -> [f32; 2] {
    [a[0] + b[0], a[1] + b[1]]
}
fn mezcla(a: [f32; 2], b: [f32; 2], t: f32) -> [f32; 2] {
    [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t]
}
fn cuadratica(a: [f32; 2], c: [f32; 2], b: [f32; 2]) -> Orden {
    Orden::Curva(mezcla(a, c, 2.0 / 3.0), mezcla(b, c, 2.0 / 3.0), b)
}

/// Atributo `d` de SVG: todas sus órdenes, absolutas y relativas.
pub(super) fn camino(d: &str) -> Resultado<Vec<Orden>> {
    let mut n = Numeros {
        resto: d.as_bytes(),
    };
    let mut salida = Vec::new();
    let (mut actual, mut inicio) = ([0.0_f32; 2], [0.0_f32; 2]);
    // Último control, para S (cúbica) y T (cuadrática).
    let mut control: Option<(bool, [f32; 2])> = None;
    let mut abierta = false;
    while let Some(letra) = n.orden() {
        let relativa = letra.is_ascii_lowercase();
        let mut letra = letra.to_ascii_uppercase();
        if salida.is_empty() && letra != b'M' {
            return Err("El trazado debe empezar por M".into());
        }
        if letra == b'Z' {
            salida.push(Orden::Cerrar);
            (actual, control, abierta) = (inicio, None, false);
            continue;
        }
        loop {
            let origen = if relativa { actual } else { [0.0; 2] };
            if letra != b'M' && !abierta {
                salida.push(Orden::Mover(inicio));
                abierta = true;
            }
            let anterior = control.take();
            let reflejo = |cubica: bool| match anterior {
                Some((c, p)) if c == cubica => [2.0 * actual[0] - p[0], 2.0 * actual[1] - p[1]],
                _ => actual,
            };
            match letra {
                b'M' => {
                    actual = suma(origen, n.par()?);
                    inicio = actual;
                    salida.push(Orden::Mover(actual));
                    abierta = true;
                    letra = b'L';
                }
                b'L' | b'H' | b'V' => {
                    actual = match letra {
                        b'L' => suma(origen, n.par()?),
                        b'H' => [origen[0] + n.numero()?, actual[1]],
                        _ => [actual[0], origen[1] + n.numero()?],
                    };
                    salida.push(Orden::Linea(actual));
                }
                b'C' | b'S' => {
                    let a = if letra == b'C' {
                        suma(origen, n.par()?)
                    } else {
                        reflejo(true)
                    };
                    let b = suma(origen, n.par()?);
                    actual = suma(origen, n.par()?);
                    salida.push(Orden::Curva(a, b, actual));
                    control = Some((true, b));
                }
                b'Q' | b'T' => {
                    let c = if letra == b'Q' {
                        suma(origen, n.par()?)
                    } else {
                        reflejo(false)
                    };
                    let fin = suma(origen, n.par()?);
                    salida.push(cuadratica(actual, c, fin));
                    actual = fin;
                    control = Some((false, c));
                }
                b'A' => {
                    let radios = n.par()?;
                    let giro = n.numero()?;
                    let (grande, horario) = (n.indicador()?, n.indicador()?);
                    let fin = suma(origen, n.par()?);
                    arco_svg(actual, radios, giro, grande, horario, fin, &mut salida);
                    actual = fin;
                }
                _ => return Err(format!("Orden de trazado desconocida: {}", letra as char)),
            }
            if salida.len() > TOPE_PUNTOS {
                return Err("Trazado con más de 4096 órdenes".into());
            }
            if !n.quedan() {
                break;
            }
        }
    }
    n.saltar();
    if !n.resto.is_empty() {
        return Err("Texto sobrante en un trazado".into());
    }
    if salida.len() < 2 {
        return Err("Trazado sin recorrido".into());
    }
    Ok(salida)
}

/// Arco por sus extremos (apéndice B.2.4 de SVG), en cúbicas de hasta 90°.
fn arco_svg(
    a: [f32; 2],
    radios: [f32; 2],
    giro: f32,
    grande: bool,
    horario: bool,
    b: [f32; 2],
    salida: &mut Vec<Orden>,
) {
    let [mut rx, mut ry] = radios.map(|r| f64::from(r.abs()));
    let (ax, ay) = (f64::from(a[0]), f64::from(a[1]));
    let (bx, by) = (f64::from(b[0]), f64::from(b[1]));
    if rx < 1.0e-9 || ry < 1.0e-9 || (ax - bx).hypot(ay - by) < 1.0e-9 {
        salida.push(Orden::Linea(b));
        return;
    }
    let (s, c) = f64::from(giro).to_radians().sin_cos();
    let (dx, dy) = ((ax - bx) / 2.0, (ay - by) / 2.0);
    let (x, y) = (c * dx + s * dy, c * dy - s * dx);
    let exceso = (x / rx).powi(2) + (y / ry).powi(2);
    if exceso > 1.0 {
        rx *= exceso.sqrt();
        ry *= exceso.sqrt();
    }
    let den = (rx * y).powi(2) + (ry * x).powi(2);
    let factor = (((rx * ry).powi(2) - den) / den).max(0.0).sqrt()
        * if grande == horario { -1.0 } else { 1.0 };
    let (cx, cy) = (factor * rx * y / ry, -factor * ry * x / rx);
    let (mx, my) = (
        c * cx - s * cy + f64::midpoint(ax, bx),
        s * cx + c * cy + f64::midpoint(ay, by),
    );
    let desde = ((y - cy) / ry).atan2((x - cx) / rx);
    let hasta = ((-y - cy) / ry).atan2((-x - cx) / rx);
    let vuelta = std::f64::consts::TAU;
    let mut recorrido = (hasta - desde) % vuelta;
    if horario && recorrido < 0.0 {
        recorrido += vuelta;
    } else if !horario && recorrido > 0.0 {
        recorrido -= vuelta;
    }
    let mut tramos = 1.0;
    while recorrido.abs() / tramos > std::f64::consts::FRAC_PI_2 + 1.0e-6 {
        tramos += 1.0;
    }
    let paso = recorrido / tramos;
    let k = 4.0 / 3.0 * (paso / 4.0).tan();
    #[expect(
        clippy::cast_possible_truncation,
        reason = "coordenadas de un SVG acotado"
    )]
    let en = |x: f64, y: f64| {
        [
            (c * rx * x - s * ry * y + mx) as f32,
            (s * rx * x + c * ry * y + my) as f32,
        ]
    };
    let (mut angulo, mut i) = (desde, 0.0);
    while i < tramos {
        let ((s0, c0), (s1, c1)) = (angulo.sin_cos(), (angulo + paso).sin_cos());
        i += 1.0;
        let fin = if i < tramos { en(c1, s1) } else { b };
        salida.push(Orden::Curva(
            en(c0 - k * s0, s0 + k * c0),
            en(c1 + k * s1, s1 - k * c1),
            fin,
        ));
        angulo += paso;
    }
}

// --------------------------------------------------------------------- SVG

#[derive(Clone)]
struct Estilo {
    relleno: Option<Color>,
    borde: Option<Color>,
    opacidad_relleno: f32,
    opacidad_borde: f32,
    pluma: Pluma,
    par_impar: bool,
    matriz: [f32; 6],
}
fn por(m: [f32; 6], n: [f32; 6]) -> [f32; 6] {
    [
        m[0] * n[0] + m[2] * n[1],
        m[1] * n[0] + m[3] * n[1],
        m[0] * n[2] + m[2] * n[3],
        m[1] * n[2] + m[3] * n[3],
        m[0] * n[4] + m[2] * n[5] + m[4],
        m[1] * n[4] + m[3] * n[5] + m[5],
    ]
}
type Atributos<'a> = Vec<(&'a str, &'a str)>;

/// Nombre, atributos y si se cierra sola.
fn etiqueta(texto: &str) -> Resultado<(&str, Atributos<'_>, bool)> {
    let (texto, sola) = texto
        .strip_suffix('/')
        .map_or((texto, false), |t| (t, true));
    let fin = texto
        .find(|c: char| c.is_ascii_whitespace())
        .unwrap_or(texto.len());
    let (nombre, mut resto) = texto.split_at(fin);
    let mut atributos = Vec::new();
    loop {
        resto = resto.trim_start();
        if resto.is_empty() {
            return Ok((nombre, atributos, sola));
        }
        let (clave, r) = resto.split_once('=').ok_or("Atributo de SVG sin valor")?;
        let r = r.trim_start();
        let comilla = r
            .chars()
            .next()
            .filter(|c| matches!(c, '"' | '\''))
            .ok_or("Atributo de SVG sin comillas")?;
        let (valor, r) = r[1..]
            .split_once(comilla)
            .ok_or("Atributo de SVG sin cerrar")?;
        if valor.contains('&') {
            return Err("El SVG no admite entidades (&…;)".into());
        }
        atributos.push((clave.trim(), valor));
        resto = r;
    }
}
fn numero(v: &str) -> Resultado<f32> {
    v.trim()
        .trim_end_matches("px")
        .parse::<f32>()
        .ok()
        .filter(|v| v.is_finite() && v.abs() <= 1.0e6)
        .ok_or_else(|| format!("Número de SVG inválido: {v}"))
}
fn numeros(v: &str) -> Resultado<Vec<f32>> {
    let mut n = Numeros {
        resto: v.as_bytes(),
    };
    let mut salida = Vec::new();
    while n.quedan() {
        salida.push(n.numero()?);
        if salida.len() > 2 * TOPE_PUNTOS {
            return Err("Lista de números demasiado larga en el SVG".into());
        }
    }
    n.saltar();
    if n.resto.is_empty() {
        Ok(salida)
    } else {
        Err(format!("Lista de números inválida en el SVG: {v}"))
    }
}
fn color(v: &str) -> Resultado<Option<Color>> {
    let error = || format!("Color de SVG no admitido: {v}");
    let v = v.trim();
    if let Some(h) = v.strip_prefix('#') {
        let cifras: Vec<u8> = h
            .chars()
            .map(|c| c.to_digit(16).and_then(|d| u8::try_from(d).ok()))
            .collect::<Option<_>>()
            .ok_or_else(error)?;
        let canales: Vec<f32> = match cifras.len() {
            3 | 4 => cifras.iter().map(|c| f32::from(c * 17) / 255.0).collect(),
            6 | 8 => cifras
                .chunks(2)
                .map(|p| f32::from(p[0] * 16 + p[1]) / 255.0)
                .collect(),
            _ => return Err(error()),
        };
        return Ok(Some(Color {
            r: canales[0],
            g: canales[1],
            b: canales[2],
            a: canales.get(3).copied().unwrap_or(1.0),
        }));
    }
    if let Some(dentro) = v
        .strip_prefix("rgba(")
        .or_else(|| v.strip_prefix("rgb("))
        .and_then(|r| r.strip_suffix(')'))
    {
        let c = numeros(dentro).map_err(|_| error())?;
        if !(3..=4).contains(&c.len()) {
            return Err(error());
        }
        let canal = |i: usize| (c[i] / 255.0).clamp(0.0, 1.0);
        return Ok(Some(Color {
            r: canal(0),
            g: canal(1),
            b: canal(2),
            a: c.get(3).copied().unwrap_or(1.0).clamp(0.0, 1.0),
        }));
    }
    let gris = |n| {
        Some(Color {
            r: n,
            g: n,
            b: n,
            a: 1.0,
        })
    };
    match v {
        "none" | "transparent" => Ok(None),
        "white" => Ok(gris(1.0)),
        "black" => Ok(gris(0.0)),
        _ => Err(error()),
    }
}
fn transformacion(v: &str) -> Resultado<[f32; 6]> {
    let mut m = [1.0, 0.0, 0.0, 1.0, 0.0, 0.0];
    let mut resto = v.trim();
    while !resto.is_empty() {
        let (nombre, r) = resto
            .split_once('(')
            .ok_or("Transformación de SVG inválida")?;
        let (dentro, r) = r
            .split_once(')')
            .ok_or("Transformación de SVG sin cerrar")?;
        let n = numeros(dentro)?;
        let nueva = match (nombre.trim(), n.as_slice()) {
            ("translate", [x]) => [1.0, 0.0, 0.0, 1.0, *x, 0.0],
            ("translate", [x, y]) => [1.0, 0.0, 0.0, 1.0, *x, *y],
            ("scale", [s]) => [*s, 0.0, 0.0, *s, 0.0, 0.0],
            ("scale", [x, y]) => [*x, 0.0, 0.0, *y, 0.0, 0.0],
            ("rotate", [a] | [a, _, _]) => {
                let (s, c) = a.to_radians().sin_cos();
                let (x, y) = (
                    n.get(1).copied().unwrap_or(0.0),
                    n.get(2).copied().unwrap_or(0.0),
                );
                [c, s, -s, c, x - c * x + s * y, y - s * x - c * y]
            }
            ("matrix", [a, b, c, d, e, f]) => [*a, *b, *c, *d, *e, *f],
            _ => return Err(format!("Transformación de SVG no admitida: {nombre}")),
        };
        m = por(m, nueva);
        resto = r.trim_start_matches([' ', ',', '\n', '\r', '\t']);
    }
    Ok(m)
}

/// Atributos que no cambian el dibujo.
const INOCUOS: [&str; 8] = [
    "id",
    "role",
    "version",
    "xmlns",
    "focusable",
    "xml:space",
    "shape-rendering",
    "stroke-miterlimit",
];
impl Estilo {
    fn aplicar(&mut self, atributos: &Atributos<'_>, propios: &[&str]) -> Resultado<()> {
        for &(k, v) in atributos {
            match k {
                "fill" => self.relleno = color(v)?,
                "stroke" => self.borde = color(v)?,
                "fill-opacity" => self.opacidad_relleno = numero(v)?.clamp(0.0, 1.0),
                "stroke-opacity" => self.opacidad_borde = numero(v)?.clamp(0.0, 1.0),
                "stroke-width" => self.pluma.ancho = numero(v)?,
                "stroke-linecap" => {
                    self.pluma.extremo = match v {
                        "butt" => Extremo::Recto,
                        "round" => Extremo::Redondo,
                        "square" => Extremo::Cuadrado,
                        _ => return Err(format!("stroke-linecap no admitido: {v}")),
                    }
                }
                "stroke-linejoin" => {
                    self.pluma.union = match v {
                        "miter" => Union::Inglete,
                        "round" => Union::Redonda,
                        "bevel" => Union::Bisel,
                        _ => return Err(format!("stroke-linejoin no admitido: {v}")),
                    }
                }
                "stroke-dasharray" => {
                    self.pluma.guiones = if v == "none" { Vec::new() } else { numeros(v)? };
                }
                "fill-rule" => {
                    self.par_impar = match v {
                        "evenodd" => true,
                        "nonzero" => false,
                        _ => return Err(format!("fill-rule no admitido: {v}")),
                    }
                }
                "transform" => self.matriz = por(self.matriz, transformacion(v)?),
                "opacity" if numero(v)?.to_bits() == 1.0_f32.to_bits() => {}
                "stroke-miterlimit" if numero(v)?.to_bits() != 4.0_f32.to_bits() => {
                    return Err("stroke-miterlimit solo admite 4".into());
                }
                _ if propios.contains(&k)
                    || INOCUOS.contains(&k)
                    || k.starts_with("xmlns:")
                    || k.starts_with("aria-")
                    || k.starts_with("data-") => {}
                _ => return Err(format!("Atributo de SVG no admitido: {k}")),
            }
        }
        Ok(())
    }
}

/// Órdenes de una forma, con los atributos propios de su etiqueta.
fn forma(nombre: &str, a: &Atributos<'_>) -> Resultado<Option<Vec<Orden>>> {
    let texto = |k: &str| a.iter().find(|(n, _)| *n == k).map(|(_, v)| *v);
    let n = |k: &str| texto(k).map_or(Ok(0.0), numero);
    let elipse = |x: f32, y: f32, rx: f32, ry: f32| {
        if rx <= 0.0 || ry <= 0.0 {
            return Ok(None);
        }
        camino(&format!(
            "M{} {y}A{rx} {ry} 0 0 1 {x} {}A{rx} {ry} 0 0 1 {} {y}A{rx} {ry} 0 0 1 {x} {}A{rx} {ry} 0 0 1 {} {y}Z",
            x + rx,
            y + ry,
            x - rx,
            y - ry,
            x + rx
        ))
        .map(Some)
    };
    Ok(match nombre {
        "path" => Some(camino(texto("d").ok_or("path sin d")?)?),
        "circle" => elipse(n("cx")?, n("cy")?, n("r")?, n("r")?)?,
        "ellipse" => elipse(n("cx")?, n("cy")?, n("rx")?, n("ry")?)?,
        "line" => Some(vec![
            Orden::Mover([n("x1")?, n("y1")?]),
            Orden::Linea([n("x2")?, n("y2")?]),
        ]),
        "polyline" | "polygon" => {
            let p = numeros(texto("points").unwrap_or(""))?;
            if p.len() < 4 || p.len() % 2 != 0 {
                return Err(format!("{nombre} con puntos incompletos"));
            }
            let mut o: Vec<_> = p.chunks(2).map(|c| Orden::Linea([c[0], c[1]])).collect();
            o[0] = Orden::Mover([p[0], p[1]]);
            if nombre == "polygon" {
                o.push(Orden::Cerrar);
            }
            Some(o)
        }
        "rect" => {
            let (x, y, w, h) = (n("x")?, n("y")?, n("width")?, n("height")?);
            if w <= 0.0 || h <= 0.0 {
                return Ok(None);
            }
            let rx = texto("rx").or(texto("ry")).map_or(Ok(0.0), numero)?;
            let ry = texto("ry").or(texto("rx")).map_or(Ok(0.0), numero)?;
            let (rx, ry) = (rx.clamp(0.0, w / 2.0), ry.clamp(0.0, h / 2.0));
            let (r, b) = (x + w, y + h);
            Some(if rx > 0.0 && ry > 0.0 {
                camino(&format!(
                    "M{} {y}H{}A{rx} {ry} 0 0 1 {r} {}V{}A{rx} {ry} 0 0 1 {} {b}H{}A{rx} {ry} 0 0 1 {x} {}V{}A{rx} {ry} 0 0 1 {} {y}Z",
                    x + rx,
                    r - rx,
                    y + ry,
                    b - ry,
                    r - rx,
                    x + rx,
                    b - ry,
                    y + ry,
                    x + rx
                ))?
            } else {
                camino(&format!("M{x} {y}H{r}V{b}H{x}Z"))?
            })
        }
        _ => return Err(format!("Etiqueta de SVG no admitida: {nombre}")),
    })
}
fn propios(nombre: &str) -> &'static [&'static str] {
    match nombre {
        "svg" => &["width", "height", "viewBox", "preserveAspectRatio"],
        "path" => &["d"],
        "circle" => &["cx", "cy", "r"],
        "ellipse" => &["cx", "cy", "rx", "ry"],
        "line" => &["x1", "y1", "x2", "y2"],
        "polyline" | "polygon" => &["points"],
        "rect" => &["x", "y", "width", "height", "rx", "ry"],
        _ => &[],
    }
}
/// `viewBox` (o ancho y alto) y la matriz que lleva su esquina a (0, 0).
fn vista(a: &Atributos<'_>) -> Resultado<([f32; 2], [f32; 2], [f32; 6])> {
    let valor = |k: &str| a.iter().find(|(n, _)| *n == k).map(|(_, v)| *v);
    if valor("preserveAspectRatio").is_some_and(|v| v != "xMidYMid meet" && v != "xMidYMid") {
        return Err("preserveAspectRatio solo admite xMidYMid meet".into());
    }
    let caja = match valor("viewBox") {
        Some(v) => numeros(v)?,
        None => vec![
            0.0,
            0.0,
            numero(valor("width").ok_or("SVG sin viewBox ni width")?)?,
            numero(valor("height").ok_or("SVG sin viewBox ni height")?)?,
        ],
    };
    match caja.as_slice() {
        [x, y, w, h] if *w > 0.0 && *h > 0.0 => {
            let lado = |k: &str, v: f32| valor(k).map_or(Ok(v), numero);
            let tamano = [lado("width", *w)?, lado("height", *h)?];
            Ok(([*w, *h], tamano, [1.0, 0.0, 0.0, 1.0, -x, -y]))
        }
        _ => Err("viewBox de SVG inválido".into()),
    }
}
/// Una forma con su estilo, en las unidades de la vista. `None`: no pinta nada.
fn pieza(vista: [f32; 2], ordenes: Vec<Orden>, e: &Estilo) -> Option<Pieza> {
    let m = e.matriz;
    let p = |[x, y]: [f32; 2]| [m[0] * x + m[2] * y + m[4], m[1] * x + m[3] * y + m[5]];
    let escala = (m[0] * m[3] - m[1] * m[2]).abs().sqrt();
    let alfa =
        |c: Option<Color>, o: f32| c.map(|c| Color { a: c.a * o, ..c }).filter(|c| c.a > 0.0);
    let relleno = alfa(e.relleno, e.opacidad_relleno);
    let borde = alfa(e.borde, e.opacidad_borde).filter(|_| e.pluma.ancho * escala > 0.0);
    (relleno.is_some() || borde.is_some()).then(|| Pieza {
        figura: Figura {
            vista,
            ordenes: ordenes
                .into_iter()
                .map(|o| match o {
                    Orden::Mover(a) => Orden::Mover(p(a)),
                    Orden::Linea(a) => Orden::Linea(p(a)),
                    Orden::Curva(a, b, c) => Orden::Curva(p(a), p(b), p(c)),
                    Orden::Cerrar => Orden::Cerrar,
                })
                .collect(),
            par_impar: e.par_impar,
        },
        relleno,
        borde: borde.map(|c| {
            let mut pluma = e.pluma.clone();
            pluma.ancho *= escala;
            for g in &mut pluma.guiones {
                *g *= escala;
            }
            (pluma, c)
        }),
    })
}
fn svg(texto: &str) -> Resultado<Imagen> {
    let mut resto = texto.trim_start_matches('\u{feff}');
    let mut pila: Vec<(&str, Estilo)> = Vec::new();
    let mut medidas: Option<[f32; 2]> = None;
    let mut tamano = [0.0; 2];
    let mut piezas = Vec::new();
    let mut etiquetas = 0;
    while let Some((_, r)) = resto.split_once('<') {
        if let Some(r) = r.strip_prefix("!--") {
            resto = r.split_once("-->").ok_or("Comentario de SVG sin cerrar")?.1;
            continue;
        }
        let (dentro, r) = r.split_once('>').ok_or("Etiqueta de SVG sin cerrar")?;
        resto = r;
        if dentro.starts_with('?') {
            continue;
        }
        if dentro.starts_with('!') {
            return Err("El SVG no admite DOCTYPE ni CDATA".into());
        }
        if let Some(cierre) = dentro.strip_prefix('/') {
            if pila.pop().is_none_or(|(n, _)| n != cierre.trim()) {
                return Err("Etiquetas de SVG mal anidadas".into());
            }
            continue;
        }
        etiquetas += 1;
        if etiquetas > TOPE_PIEZAS || pila.len() > 32 {
            return Err("SVG con demasiadas etiquetas o niveles".into());
        }
        let (nombre, atributos, sola) = etiqueta(dentro)?;
        let estilo = if let Some((_, padre)) = pila.last() {
            let mut e = padre.clone();
            e.aplicar(&atributos, propios(nombre))?;
            match nombre {
                "g" | "title" | "desc" => {}
                _ => {
                    let vista = medidas.ok_or("Forma fuera de svg")?;
                    if let Some(o) = forma(nombre, &atributos)? {
                        piezas.extend(pieza(vista, o, &e));
                    }
                }
            }
            e
        } else {
            if nombre != "svg" || medidas.is_some() {
                return Err("El SVG debe tener una única raíz <svg>".into());
            }
            let (vista, propio, matriz) = vista(&atributos)?;
            medidas = Some(vista);
            tamano = propio;
            let mut e = Estilo {
                relleno: Some(Color {
                    r: 0.0,
                    g: 0.0,
                    b: 0.0,
                    a: 1.0,
                }),
                borde: None,
                opacidad_relleno: 1.0,
                opacidad_borde: 1.0,
                pluma: Pluma {
                    ancho: 1.0,
                    union: Union::Inglete,
                    extremo: Extremo::Recto,
                    guiones: Vec::new(),
                },
                par_impar: false,
                matriz,
            };
            e.aplicar(&atributos, propios(nombre))?;
            e
        };
        if !sola {
            pila.push((nombre, estilo));
        }
    }
    if !pila.is_empty() {
        return Err("SVG con etiquetas sin cerrar".into());
    }
    Ok(Imagen::Vectorial {
        vista: medidas.ok_or("No es un PNG ni un SVG")?,
        tamano,
        piezas,
    })
}

// --------------------------------------------------------------------- PNG

fn png(mut resto: &[u8]) -> Resultado<Imagen> {
    let corto = || "PNG cortado".to_owned();
    let entero = |b: &[u8]| u32::from_be_bytes([b[0], b[1], b[2], b[3]]);
    let (mut cabecera, mut paleta, mut transparencia, mut datos) =
        (None, &[][..], &[][..], Vec::new());
    loop {
        if resto.len() < 12 {
            return Err(corto());
        }
        let largo = entero(resto) as usize;
        let tipo = &resto[4..8];
        let cuerpo = resto.get(8..8 + largo).ok_or_else(corto)?;
        match tipo {
            b"IHDR" if largo == 13 => cabecera = Some(cuerpo),
            b"PLTE" => paleta = cuerpo,
            b"tRNS" => transparencia = cuerpo,
            b"IDAT" => datos.extend_from_slice(cuerpo),
            b"IEND" => break,
            _ => {}
        }
        resto = resto.get(12 + largo..).ok_or_else(corto)?;
    }
    let c = cabecera.ok_or("PNG sin cabecera")?;
    let (ancho, alto) = (entero(c), entero(&c[4..]));
    if !(1..=TOPE_LADO).contains(&ancho) || !(1..=TOPE_LADO).contains(&alto) {
        return Err("PNG vacío o mayor de 2048 píxeles de lado".into());
    }
    let canales: usize = match (c[8], c[9], c[12]) {
        (8, 0 | 3, 0) => 1,
        (8, 4, 0) => 2,
        (8, 2, 0) => 3,
        (8, 6, 0) => 4,
        _ => return Err("PNG no admitido: usa 8 bits por canal y sin entrelazar".into()),
    };
    if !transparencia.is_empty() && c[9] != 3 {
        return Err("PNG no admitido: usa canal alfa en vez de color transparente".into());
    }
    let fila = ancho as usize * canales;
    let total = (fila + 1) * alto as usize;
    let mut crudo = Vec::new();
    flate2::read::ZlibDecoder::new(datos.as_slice())
        .take(total as u64)
        .read_to_end(&mut crudo)
        .map_err(|_| "PNG con datos dañados")?;
    if crudo.len() != total {
        return Err(corto());
    }
    let mut bgra = Vec::with_capacity(ancho as usize * alto as usize * 4);
    let mut previa = vec![0_u8; fila];
    for linea in crudo.chunks_mut(fila + 1) {
        let (filtro, linea) = linea.split_first_mut().ok_or_else(corto)?;
        for i in 0..fila {
            let a = if i >= canales { linea[i - canales] } else { 0 };
            let b = previa[i];
            let c = if i >= canales { previa[i - canales] } else { 0 };
            let prediccion = match *filtro {
                0 => 0,
                1 => a,
                2 => b,
                3 => a.midpoint(b),
                4 => {
                    let (ia, ib, ic) = (i16::from(a), i16::from(b), i16::from(c));
                    let p = ia + ib - ic;
                    let (pa, pb, pc) = ((p - ia).abs(), (p - ib).abs(), (p - ic).abs());
                    if pa <= pb && pa <= pc {
                        a
                    } else if pb <= pc {
                        b
                    } else {
                        c
                    }
                }
                _ => return Err("PNG con un filtro desconocido".into()),
            };
            linea[i] = linea[i].wrapping_add(prediccion);
        }
        for p in linea.chunks(canales) {
            let [r, g, b, a] = match p {
                [g] if c[9] == 0 => [*g, *g, *g, 255],
                [i] => {
                    let i = usize::from(*i);
                    let rgb = paleta.get(3 * i..3 * i + 3).ok_or("PNG con paleta corta")?;
                    let a = transparencia.get(i).copied().unwrap_or(255);
                    [rgb[0], rgb[1], rgb[2], a]
                }
                [g, a] => [*g, *g, *g, *a],
                [r, g, b] => [*r, *g, *b, 255],
                [r, g, b, a] => [*r, *g, *b, *a],
                _ => return Err(corto()),
            };
            let premultiplicar =
                |v: u8| u8::try_from((u16::from(v) * u16::from(a) + 127) / 255).unwrap_or(255);
            bgra.extend([premultiplicar(b), premultiplicar(g), premultiplicar(r), a]);
        }
        previa.copy_from_slice(linea);
    }
    Ok(Imagen::Mapa { ancho, alto, bgra })
}
