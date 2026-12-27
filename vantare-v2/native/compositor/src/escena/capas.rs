//! Contrato entre la parte pura (receta + modelo → capas) y la plataforma
//! (capas → DirectComposition/Direct2D). Es la única frontera: la plataforma
//! no conoce recetas ni modelos, y la parte pura no conoce Windows.
//!
//! Unidades: píxeles lógicos (DIP) con origen arriba a la izquierda del
//! padre; tiempos en segundos del reloj del compositor (`Instante`).
//! Colores en RGBA lineal *no* premultiplicado, 0..=1 (sRGB codificado, como CSS).

use super::trazos::{Figura, Imagen, Pluma, Traza};
use serde::{Deserialize, Serialize};
use std::sync::Arc;

/// Identidad estable de una capa durante toda la vida de la escena.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash, PartialOrd, Ord, Serialize, Deserialize)]
pub struct CapaId(pub u32);

/// Segundos del reloj del compositor (misma base que `GetFrameStatistics`).
#[derive(Clone, Copy, Debug, PartialEq, PartialOrd, Serialize, Deserialize)]
pub struct Instante(pub f64);

#[derive(Clone, Copy, Debug, PartialEq, Serialize, Deserialize)]
pub struct Color {
    pub r: f32,
    pub g: f32,
    pub b: f32,
    pub a: f32,
}

#[derive(Clone, Copy, Debug, PartialEq, Serialize, Deserialize)]
pub struct Rect {
    pub x: f32,
    pub y: f32,
    pub ancho: f32,
    pub alto: f32,
}

#[derive(Clone, Copy, Debug, PartialEq, Serialize, Deserialize)]
pub struct Parada {
    /// 0..=1 a lo largo del degradado.
    pub posicion: f32,
    pub color: Color,
}

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub enum Pintura {
    Solido(Color),
    /// Degradado lineal entre dos puntos relativos al rectángulo dibujado (0..=1).
    Lineal {
        desde: (f32, f32),
        hasta: (f32, f32),
        paradas: Vec<Parada>,
    },
    /// Degradado radial; centro y radios relativos al rectángulo dibujado.
    Radial {
        centro: (f32, f32),
        radio: (f32, f32),
        paradas: Vec<Parada>,
    },
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub enum Alineacion {
    Inicio,
    Centro,
    Fin,
}

/// Fuente ya resuelta desde los tokens del sistema de diseño.
#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct Fuente {
    /// Familia registrada por la plataforma (p. ej. "Inter").
    /// Compartida: cada dibujo lleva la suya y se copia en cada foto.
    #[serde(with = "super::trazos::arco")]
    pub familia: Arc<str>,
    /// 100..=900.
    pub peso: u16,
    pub tamano: f32,
    /// Espaciado entre letras en DIP (CSS `letter-spacing`).
    pub interletra: f32,
    /// Altura de línea en DIP; la línea base se coloca como en CSS.
    pub interlinea: f32,
    /// Números tabulares (`tnum`).
    pub tabulares: bool,
    pub mayusculas: bool,
}

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub enum Dibujo {
    /// Contenido de una capa D3D11 en coordenadas locales.
    /// Una capa pintada solo con este dibujo puede generarse entera en D3D11.
    CapaD3d11 {
        rect: Rect,
        efecto: Efecto,
    },
    Rect {
        rect: Rect,
        /// Radios de esquina: arriba-izq, arriba-der, abajo-der, abajo-izq.
        radios: [f32; 4],
        relleno: Option<Pintura>,
        borde: Option<(f32, Pintura)>,
    },
    Texto {
        /// Caja de la línea (ancho = espacio disponible; el texto se recorta con «…»).
        caja: Rect,
        texto: String,
        fuente: Fuente,
        color: Color,
        alineacion: Alineacion,
    },
    /// Una barra que crece: sola en su capa, que enseña de ella [`Propiedad::Largo`].
    /// El degradado y las esquinas son los de la parte que se ve.
    Barra {
        rect: Rect,
        radios: [f32; 4],
        relleno: Pintura,
        crece: Lado,
    },
    /// Polígono cerrado con coordenadas relativas al rectángulo (0..=1).
    Trazo {
        rect: Rect,
        puntos: Vec<[f32; 2]>,
        relleno: Pintura,
    },
    /// Contorno abierto o cerrado, con relleno, borde (centrado en la línea) o ambos.
    /// Los seguidos se pintan juntos, con cuatro muestras por píxel.
    Figura {
        rect: Rect,
        #[serde(with = "super::trazos::arco")]
        figura: Arc<Figura>,
        relleno: Option<Pintura>,
        borde: Option<(Pluma, Pintura)>,
    },
    /// Imagen embebida, centrada y sin deformar.
    Imagen {
        rect: Rect,
        #[serde(with = "super::trazos::arco")]
        imagen: Arc<Imagen>,
    },
    /// Historia que avanza. Sola en su capa, solo se pintan las columnas nuevas.
    Traza {
        rect: Rect,
        #[serde(with = "super::trazos::arco")]
        traza: Arc<Traza>,
    },
    /// Sombra o brillo exterior de un rectángulo redondeado (desenfoque gaussiano).
    Sombra {
        rect: Rect,
        radios: [f32; 4],
        color: Color,
        desenfoque: f32,
        desplazamiento: (f32, f32),
    },
    /// Recorta los dibujos siguientes hasta `FinRecorte`.
    Recorte {
        rect: Rect,
        radios: [f32; 4],
    },
    FinRecorte,
}

/// Hacia dónde crece una barra.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub enum Lado {
    Izquierda,
    Derecha,
    Arriba,
    Abajo,
}

impl Dibujo {
    /// Una barra con este largo, ya sin movimiento; sin largo no hay nada.
    pub(crate) fn con_largo(&self, largo: f32) -> Option<Self> {
        let Self::Barra {
            rect: r,
            radios,
            relleno,
            crece,
        } = self
        else {
            return Some(self.clone());
        };
        let mut rect = *r;
        match crece {
            Lado::Derecha | Lado::Izquierda => rect.ancho = largo.min(r.ancho),
            Lado::Arriba | Lado::Abajo => rect.alto = largo.min(r.alto),
        }
        match crece {
            Lado::Izquierda => rect.x += r.ancho - rect.ancho,
            Lado::Arriba => rect.y += r.alto - rect.alto,
            Lado::Derecha | Lado::Abajo => {}
        }
        (largo > 0.0).then(|| Self::Rect {
            rect,
            radios: *radios,
            relleno: Some(relleno.clone()),
            borde: None,
        })
    }
}

pub(crate) fn puntos_validos(puntos: &[[f32; 2]]) -> bool {
    (3..=64).contains(&puntos.len()) && puntos.iter().flatten().all(|v| (0.0..=1.0).contains(v))
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub enum Shader {
    BrilloFila,
}

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub enum Parametro {
    Fijo(f32),
    Animado(Curva),
}

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct ParametrosBrillo {
    pub intensidad: Parametro,
    pub centro: Parametro,
}

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct Efecto {
    pub shader: Shader,
    pub parametros: ParametrosBrillo,
    /// Capas que proveen entradas de imagen al shader, en orden de enlace.
    pub entradas: Vec<CapaId>,
}

/// Propiedades que compone `DirectComposition` sin repintar el contenido.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash, Serialize, Deserialize)]
pub enum Propiedad {
    Opacidad,
    /// Traslación en DIP respecto a la posición de maquetación.
    X,
    Y,
    /// Escala alrededor del centro de la capa.
    Escala,
    /// Giro en grados alrededor del centro de la capa.
    Giro,
    /// Lo que se ve de una [`Dibujo::Barra`], en DIP. En reposo, nada.
    Largo,
}

/// Tramo `valor(t) = a + b·t + c·t² + d·t³`, con `t` en segundos desde `inicio`.
/// Es exactamente la forma de `IDCompositionAnimation::AddCubic`.
#[derive(Clone, Copy, Debug, PartialEq, Serialize, Deserialize)]
pub struct Tramo {
    /// Desplazamiento en segundos desde el comienzo de la curva.
    pub desde: f64,
    pub a: f32,
    pub b: f32,
    pub c: f32,
    pub d: f32,
}

/// Tiempo pedido para repetir un ciclo después de su primera ejecución.
pub(crate) const REPETICION_ADICIONAL: f64 = 1.0;

/// Curva completa: tramos ordenados (el primero con `desde == 0`), valor final
/// y repetición opcional.
#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct Curva {
    pub inicio: Instante,
    pub tramos: Vec<Tramo>,
    /// Instante relativo (segundos) en que termina y se queda en `final_`.
    /// Con repetición, debe ser `>= desde + duracion`. La plataforma usa
    /// el final del último ciclo completo como fin efectivo.
    pub fin: f64,
    pub final_: f32,
    /// `Some((desde, duracion))`: a partir del instante relativo `desde`, el
    /// tramo de tiempo `[desde, desde + duracion)` describe un ciclo.
    /// Lo anterior a `desde` se recorre una vez. Se ejecuta un número
    /// finito de ciclos y se vuelve al valor del comienzo del ciclo.
    pub repetir: Option<(f64, f64)>,
}

/// Una operación sobre el árbol de capas. Se aplican en orden y luego
/// la plataforma hace un único `Commit` (atómico para todos los overlays).
#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub enum Operacion {
    /// No cambia nada: solo mira que la gráfica siga viva.
    Comprobar,
    /// Crea una capa vacía como hija de `padre` (None = raíz de la salida),
    /// en la posición `orden` entre sus hermanas (0 = la de más abajo).
    Crear {
        id: CapaId,
        padre: Option<CapaId>,
        orden: u32,
    },
    /// Posición de maquetación (sin animar) y tamaño de la superficie.
    Colocar { id: CapaId, rect: Rect },
    /// Sustituye todo el contenido pintado de la capa (coordenadas locales).
    Pintar { id: CapaId, dibujos: Vec<Dibujo> },
    /// Recorta la capa y las que tiene dentro a su rectángulo, con estas esquinas.
    Recortar { id: CapaId, radios: [f32; 4] },
    /// Fija un valor compuesto sin animación (cancela cualquier curva previa).
    Fijar {
        id: CapaId,
        propiedad: Propiedad,
        valor: f32,
    },
    /// Anima un valor compuesto; sustituye cualquier curva previa.
    Animar {
        id: CapaId,
        propiedad: Propiedad,
        curva: Curva,
    },
    /// Destruye la capa y todas sus hijas.
    Quitar { id: CapaId },
    /// Fija el orden z de las hijas de `padre` (None = raíz de la salida):
    /// `hijos` contiene TODAS sus hijas existentes (vivas y fantasmas), de la
    /// de más abajo a la de más arriba. No repinta ni recrea capas.
    Ordenar {
        padre: Option<CapaId>,
        hijos: Vec<CapaId>,
    },
}

/// Lote de operaciones de un instante, en el orden en que deben aplicarse.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
pub struct Lote {
    pub operaciones: Vec<Operacion>,
}
