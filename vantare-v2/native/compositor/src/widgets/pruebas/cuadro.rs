//! Lo que queda en pantalla cuando acaban las animaciones, a partir de los
//! lotes: qué se ve, dónde y con qué textos. Sin gráfica.
use std::collections::BTreeMap;

use crate::escena::capas::{CapaId, Dibujo, Lote, Operacion, Propiedad, Rect};

#[derive(Default)]
struct Capa {
    padre: Option<CapaId>,
    rect: Option<Rect>,
    dibujos: Vec<Dibujo>,
    valores: Vec<(Propiedad, f32)>,
    recorta: bool,
}

impl Capa {
    fn valor(&self, propiedad: Propiedad, reposo: f32) -> f32 {
        self.valores
            .iter()
            .find(|(p, _)| *p == propiedad)
            .map_or(reposo, |(_, v)| *v)
    }
}

/// `x' = a·x + c·y + e`, `y' = b·x + d·y + f`.
type Matriz = [f32; 6];

fn componer(m: Matriz, n: Matriz) -> Matriz {
    [
        m[0] * n[0] + m[1] * n[2],
        m[0] * n[1] + m[1] * n[3],
        m[2] * n[0] + m[3] * n[2],
        m[2] * n[1] + m[3] * n[3],
        m[4] * n[0] + m[5] * n[2] + n[4],
        m[4] * n[1] + m[5] * n[3] + n[5],
    ]
}

/// Izquierda, arriba, derecha y abajo.
pub type Caja = [f32; 4];

fn en_pantalla(r: Rect, m: Matriz) -> Caja {
    let esquinas = [
        (r.x, r.y),
        (r.x + r.ancho, r.y),
        (r.x, r.y + r.alto),
        (r.x + r.ancho, r.y + r.alto),
    ]
    .map(|(x, y)| (m[0] * x + m[2] * y + m[4], m[1] * x + m[3] * y + m[5]));
    esquinas.iter().fold(
        [f32::MAX, f32::MAX, f32::MIN, f32::MIN],
        |[a, b, c, d], (x, y)| [a.min(*x), b.min(*y), c.max(*x), d.max(*y)],
    )
}

/// El círculo inscrito: lo que ocupa una imagen que gira, esté como esté.
fn en_su_circulo(r: Rect, m: Matriz) -> Caja {
    let (cx, cy) = (r.x + r.ancho / 2.0, r.y + r.alto / 2.0);
    let (x, y) = (m[0] * cx + m[2] * cy + m[4], m[1] * cx + m[3] * cy + m[5]);
    let radio = r.ancho.min(r.alto) / 2.0 * m[0].hypot(m[1]);
    [x - radio, y - radio, x + radio, y + radio]
}

pub struct Visto {
    pub caja: Caja,
    /// El texto y su tamaño de letra; lo demás, qué es.
    pub texto: Option<(String, f32)>,
    pub que: &'static str,
}

#[derive(Default)]
pub struct Cuadro(BTreeMap<CapaId, Capa>);

impl Cuadro {
    pub fn aplicar(&mut self, lote: &Lote) {
        for op in &lote.operaciones {
            let (id, propiedad, valor) = match op {
                Operacion::Crear { id, padre, .. } => {
                    let capa = Capa {
                        padre: *padre,
                        ..Capa::default()
                    };
                    self.0.insert(*id, capa);
                    continue;
                }
                Operacion::Colocar { id, rect } => {
                    self.0.entry(*id).or_default().rect = Some(*rect);
                    continue;
                }
                Operacion::Pintar { id, dibujos } => {
                    self.0.entry(*id).or_default().dibujos.clone_from(dibujos);
                    continue;
                }
                Operacion::Quitar { id } => {
                    self.quitar(*id);
                    continue;
                }
                Operacion::Fijar {
                    id,
                    propiedad,
                    valor,
                } => (id, propiedad, *valor),
                Operacion::Animar {
                    id,
                    propiedad,
                    curva,
                } => (id, propiedad, curva.final_),
                Operacion::Recortar { id, .. } => {
                    self.0.entry(*id).or_default().recorta = true;
                    continue;
                }
                Operacion::Comprobar | Operacion::Ordenar { .. } => continue,
            };
            let valores = &mut self.0.entry(*id).or_default().valores;
            valores.retain(|(p, _)| p != propiedad);
            valores.push((*propiedad, valor));
        }
    }

    fn quitar(&mut self, id: CapaId) {
        self.0.remove(&id);
        let hijas: Vec<_> = self
            .0
            .iter()
            .filter(|(_, c)| c.padre == Some(id))
            .map(|(id, _)| *id)
            .collect();
        for hija in hijas {
            self.quitar(hija);
        }
    }

    /// Opacidad y sitio de una capa, con los de sus padres.
    #[allow(clippy::many_single_char_names)] // Geometría.
    fn mundo(&self, capa: &Capa) -> (f32, Matriz) {
        let (opacidad, fuera) = capa
            .padre
            .and_then(|p| self.0.get(&p))
            .map_or((1.0, [1.0, 0.0, 0.0, 1.0, 0.0, 0.0]), |p| self.mundo(p));
        let r = capa.rect.unwrap_or(Rect {
            x: 0.0,
            y: 0.0,
            ancho: 0.0,
            alto: 0.0,
        });
        let escala = capa.valor(Propiedad::Escala, 1.0);
        let (seno, coseno) = capa.valor(Propiedad::Giro, 0.0).to_radians().sin_cos();
        let (s, c) = (seno * escala, coseno * escala);
        let (cx, cy) = (r.ancho / 2.0, r.alto / 2.0);
        let x = r.x + capa.valor(Propiedad::X, 0.0) + cx - c * cx + s * cy;
        let y = r.y + capa.valor(Propiedad::Y, 0.0) + cy - s * cx - c * cy;
        (
            opacidad * capa.valor(Propiedad::Opacidad, 1.0),
            componer([c, s, -s, c, x, y], fuera),
        )
    }

    /// Las cajas que la recortan: la suya y las de sus padres.
    fn recortes(&self, capa: &Capa) -> Vec<Caja> {
        let padre = capa.padre.and_then(|p| self.0.get(&p));
        let mut suyos = padre.map_or_else(Vec::new, |p| self.recortes(p));
        if let Some(r) = capa.rect.filter(|_| capa.recorta) {
            let local = Rect {
                x: 0.0,
                y: 0.0,
                ..r
            };
            suyos.push(en_pantalla(local, self.mundo(capa).1));
        }
        suyos
    }

    /// Todo lo que se ve. Las sombras no cuentan: hoy también salen de la
    /// ventana y se recortan.
    pub fn visto(&self) -> Vec<Visto> {
        let mut todo = Vec::new();
        for capa in self.0.values() {
            let (opacidad, m) = self.mundo(capa);
            if opacidad < 0.004 {
                continue;
            }
            let mut recortes = self.recortes(capa);
            let largo = capa.valor(Propiedad::Largo, 0.0);
            let dibujos = capa.dibujos.iter().filter_map(|d| d.con_largo(largo));
            for d in &dibujos.collect::<Vec<_>>() {
                let (rect, que) = match d {
                    Dibujo::Recorte { rect, .. } => {
                        recortes.push(en_pantalla(*rect, m));
                        continue;
                    }
                    Dibujo::FinRecorte => {
                        recortes.pop();
                        continue;
                    }
                    Dibujo::Sombra { .. } => continue,
                    Dibujo::Barra { rect, .. } => (rect, "una barra"),
                    Dibujo::Rect { rect, .. } => (rect, "un fondo o borde"),
                    Dibujo::Texto { caja, .. } => (caja, "un texto"),
                    Dibujo::Trazo { rect, .. } | Dibujo::Figura { rect, .. } => (rect, "un trazo"),
                    Dibujo::Imagen { rect, .. } => (rect, "una imagen"),
                    Dibujo::Traza { rect, .. } => (rect, "una traza"),
                    Dibujo::CapaD3d11 { rect, .. } => (rect, "un efecto"),
                };
                let texto = match d {
                    Dibujo::Texto { texto, fuente, .. } if !texto.is_empty() => {
                        Some((texto.clone(), fuente.tamano))
                    }
                    Dibujo::Texto { .. } => continue,
                    _ => None,
                };
                // Una imagen girada: las esquinas de su cuadro son transparentes.
                let entera = if matches!(d, Dibujo::Imagen { .. }) {
                    en_su_circulo(*rect, m)
                } else {
                    en_pantalla(*rect, m)
                };
                let caja = recortes.iter().fold(entera, |a, b| {
                    [
                        a[0].max(b[0]),
                        a[1].max(b[1]),
                        a[2].min(b[2]),
                        a[3].min(b[3]),
                    ]
                });
                if caja[2] > caja[0] && caja[3] > caja[1] {
                    todo.push(Visto { caja, texto, que });
                }
            }
        }
        todo
    }
}

/// Los textos de lo que se ve.
pub fn textos(visto: &[Visto]) -> Vec<String> {
    let mut textos: Vec<_> = visto
        .iter()
        .filter_map(|v| v.texto.as_ref().map(|(t, _)| t.clone()))
        .collect();
    textos.sort();
    textos
}

/// La caja que lo abarca todo.
pub fn abarca(visto: &[Visto]) -> Caja {
    visto.iter().fold(
        [f32::MAX, f32::MAX, f32::MIN, f32::MIN],
        |a, Visto { caja: b, .. }| {
            [
                a[0].min(b[0]),
                a[1].min(b[1]),
                a[2].max(b[2]),
                a[3].max(b[3]),
            ]
        },
    )
}
