//! El carrusel: la tira entera da una vuelta cada 30 segundos. Cada pieza va a
//! un sitio que se le adelanta un poco y el motor la lleva a velocidad fija, así
//! que se mueve en cada fotograma aunque el modelo salga cuatro veces por segundo.
use std::collections::HashMap;

use super::sitios::VISIBLE;

/// Lo que tarda una vuelta.
const VUELTA_S: f64 = 30.0;
/// Lo que dura cada tramo; el diseño usa la misma transición.
pub const TRAMO_S: f64 = 1.5;
/// Con menos que esto por delante, el tramo siguiente.
const QUEDA_S: f64 = 0.5;
/// Sin llamadas más tiempo que esto (oculto), la vuelta no avanza.
const SALTO_S: f64 = 1.0;
/// Lo que tarda en irse una pieza: se retira antes de tocar el borde.
const RETIRADA_S: f64 = 0.35;

#[derive(Clone, Copy)]
struct Tramo {
    /// Desde cuándo; una pieza recién puesta espera quieta.
    inicio: Option<f64>,
    desde: f64,
    hasta: f64,
}

impl Tramo {
    fn en(&self, t: f64) -> f64 {
        let hecho = self
            .inicio
            .map_or(0.0, |i| ((t - i) / TRAMO_S).clamp(0.0, 1.0));
        self.desde + (self.hasta - self.desde) * hecho
    }
}

#[derive(Default)]
pub struct Carrusel {
    /// Puntos recorridos desde que empezó, y cuándo se miró.
    recorrido: f64,
    antes: Option<f64>,
    /// Lo que mide una vuelta.
    periodo: f64,
    /// En pausa: cada pieza se queda donde está.
    quieto: bool,
    tramos: HashMap<String, Tramo>,
}

impl Carrusel {
    /// Avanza hasta `ahora`. Si cambia lo que mide la vuelta, sigue por la misma
    /// parte de ella.
    pub fn avanzar(&mut self, ahora: f64, periodo: f64, quieto: bool) {
        if self.periodo > 0.0 && (self.periodo - periodo).abs() > 0.01 {
            self.recorrido *= periodo / self.periodo;
            self.tramos.clear();
        }
        self.periodo = periodo;
        self.quieto = quieto;
        let paso = self
            .antes
            .filter(|_| !quieto)
            .map_or(0.0, |antes| (ahora - antes).clamp(0.0, SALTO_S));
        self.recorrido += paso * self.velocidad();
        self.antes = Some(ahora);
    }

    fn velocidad(&self) -> f64 {
        self.periodo / VUELTA_S
    }

    /// Otra escena: las piezas nacen en su sitio, no donde iban a llegar.
    pub fn recolocar(&mut self) {
        self.tramos.clear();
    }

    /// Sin girar: el tiempo de ahora no contará al volver.
    pub fn parar(&mut self) {
        self.antes = None;
        self.tramos.clear();
    }

    /// La pieza que en reposo va de `x` a `x + ancho`: su nombre en esta vuelta y
    /// a dónde mandarla. Nada si no se vería entera.
    pub fn pieza(&mut self, id: &str, x: f32, ancho: f32, fin: f32) -> Option<(String, f32)> {
        let (ahora, v) = (self.antes?, self.velocidad());
        let (izquierda, derecha) = (f64::from(VISIBLE), f64::from(fin));
        let (x, ancho) = (f64::from(x), f64::from(ancho));
        // La primera vuelta en la que aún no se ha ido por la izquierda.
        let vuelta = ((izquierda + self.recorrido + v * RETIRADA_S - x) / self.periodo).ceil();
        let en = x + vuelta * self.periodo - self.recorrido;
        let nombre = format!("{id}/{}", vuelta.rem_euclid(1000.0));
        if en + ancho > derecha {
            self.tramos.remove(&nombre);
            return None;
        }
        let nuevo = Tramo {
            inicio: None,
            desde: en,
            hasta: en,
        };
        let tramo = self.tramos.entry(nombre.clone()).or_insert(nuevo);
        let llegando = tramo.hasta >= en - 0.001;
        let queda = tramo.inicio.map_or(0.0, |i| i + TRAMO_S - ahora);
        let en_su_sitio = (tramo.hasta - en).abs() < 0.001;
        let recien = en_su_sitio && tramo.inicio.is_none();
        let sigue = if self.quieto {
            en_su_sitio
        } else {
            recien || (!llegando && queda >= QUEDA_S)
        };
        if !sigue {
            *tramo = Tramo {
                inicio: Some(ahora),
                desde: tramo.en(ahora),
                hasta: en - if self.quieto { 0.0 } else { v * TRAMO_S },
            };
        }
        #[allow(clippy::cast_possible_truncation)] // Puntos de la pantalla.
        Some((nombre, tramo.hasta as f32))
    }

    /// Olvida las piezas que ya no salen.
    pub fn limpiar(&mut self, vivas: &[String]) {
        self.tramos.retain(|id, _| vivas.contains(id));
    }
}
