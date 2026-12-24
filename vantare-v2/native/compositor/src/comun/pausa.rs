//! La memoria de la pausa («EN PAUSA», `ui/src/app.rs`): congela lo último que se
//! veía en marcha, tuviera o no contenido, y solo vale para su sesión.
use std::ops::Deref;
use std::sync::Arc;

use serde_json::Value;
use vantare_domain::format::Preferences;
use vantare_domain::freshness::shows_last_live;
use vantare_domain::{Snapshot, SourceState};

/// Una foto que se puede guardar. La del anfitrión ya viene compartida y no se
/// copia (son cien coches); una suelta, sí.
pub trait Foto {
    fn ver(&self) -> &Snapshot;
    fn guardar(&self) -> Arc<Snapshot>;
}

impl Foto for Snapshot {
    fn ver(&self) -> &Snapshot {
        self
    }
    fn guardar(&self) -> Arc<Snapshot> {
        Arc::new(self.clone())
    }
}

impl Foto for Arc<Snapshot> {
    fn ver(&self) -> &Snapshot {
        self
    }
    fn guardar(&self) -> Arc<Snapshot> {
        self.clone()
    }
}

impl Deref for dyn Foto + '_ {
    type Target = Snapshot;
    fn deref(&self) -> &Snapshot {
        self.ver()
    }
}

/// Sin fuente más que esto, lo congelado ya no vale.
const CADUCA_S: f64 = 30.0;

/// Lo último que se vio en marcha.
struct Congelada<A, T> {
    /// Época (fuente y núcleo) y sesión.
    sesion: (u64, u64),
    foto: Arc<Snapshot>,
    ajustes: A,
    contenido: T,
}

/// `A`, los ajustes del widget; `T`, lo que calcula de cada foto.
pub struct Pausa<A, T> {
    congelada: Option<Congelada<A, T>>,
    /// Desde cuándo se espera o se ha perdido la fuente.
    sin_fuente: Option<f64>,
}

impl<A, T> Default for Pausa<A, T> {
    fn default() -> Self {
        Self {
            congelada: None,
            sin_fuente: None,
        }
    }
}

/// Lo que va en `pausa_texto`.
pub fn letrero(pausa: bool, prefs: Preferences) -> &'static str {
    if pausa {
        prefs.dice("EN PAUSA", "PAUSED")
    } else {
        ""
    }
}

/// Un modelo ya hecho pasa a decir que está en pausa.
pub fn en_pausa(m: &mut Value, prefs: Preferences) {
    m["pausa"] = Value::Bool(true);
    m["pausa_texto"] = letrero(true, prefs).into();
}

impl<A: Clone + PartialEq, T: Clone> Pausa<A, T> {
    /// Qué se enseña con esta foto y si es lo de la pausa. `calcular` es puro: con
    /// otros ajustes se repite sobre la foto congelada.
    ///
    /// La regla es una para todos: vale lo último visto, aunque fuera «sin coche».
    /// Volver a lo último con números resucitaría los de cuando conducías.
    pub fn pintar(
        &mut self,
        foto: &dyn Foto,
        ajustes: &A,
        ahora: f64,
        calcular: impl Fn(&Snapshot, &A) -> T,
    ) -> (T, bool) {
        let sesion = (foto.epoch, foto.state.session.id.0);
        self.caducar(foto, sesion, ahora);
        let congelar = |foto: Arc<Snapshot>, contenido: &T| Congelada {
            sesion,
            foto,
            ajustes: ajustes.clone(),
            contenido: contenido.clone(),
        };
        if foto.state.source_state != SourceState::Paused {
            let contenido = calcular(foto, ajustes);
            if foto.state.source_state == SourceState::Live {
                // Justo antes de la pausa llegan fotos con los relojes parados: como
                // en el programa actual, entonces vale la de la propia pausa.
                self.congelada =
                    shows_last_live(foto).then(|| congelar(foto.guardar(), &contenido));
            }
            return (contenido, false);
        }
        if let Some(c) = &mut self.congelada {
            // Con otros ajustes se rehace con la misma foto.
            if c.ajustes != *ajustes {
                c.contenido = calcular(&c.foto, ajustes);
                c.ajustes = ajustes.clone();
            }
            return (c.contenido.clone(), true);
        }
        // Sin nada congelado, lo que trae la propia foto de pausa.
        let mut viva = foto.ver().clone();
        viva.state.source_state = SourceState::Live;
        let contenido = calcular(&viva, ajustes);
        self.congelada = Some(congelar(Arc::new(viva), &contenido));
        (contenido, true)
    }

    /// Tira lo congelado si ya no es de esta carrera.
    fn caducar(&mut self, foto: &Snapshot, sesion: (u64, u64), ahora: f64) {
        let estado = foto.state.source_state;
        if matches!(estado, SourceState::Waiting | SourceState::Lost) {
            self.sin_fuente.get_or_insert(ahora);
            return;
        }
        let larga = self
            .sin_fuente
            .take()
            .is_some_and(|desde| ahora - desde > CADUCA_S);
        let otra = matches!(estado, SourceState::Live | SourceState::Paused)
            && self.congelada.as_ref().is_some_and(|c| c.sesion != sesion);
        if larga || otra {
            self.congelada = None;
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn foto(estado: SourceState, secuencia: u64, epoca: u64) -> Snapshot {
        let mut foto = Snapshot {
            epoch: epoca,
            sequence: secuencia,
            ..Snapshot::default()
        };
        foto.state.source_state = estado;
        foto
    }

    /// Contenido: secuencia por el ajuste, y si es el de la pausa.
    fn pintar(p: &mut Pausa<u64, u64>, f: &Snapshot, ajuste: u64, t: f64) -> (u64, bool) {
        p.pintar(f, &ajuste, t, |f, a| f.sequence * a)
    }

    #[test]
    fn congela_lo_ultimo_visto_y_lo_rehace_con_otros_ajustes() {
        use SourceState::{Live, Paused};
        let mut p = Pausa::default();
        assert_eq!(pintar(&mut p, &foto(Live, 7, 1), 1, 0.0), (7, false));
        assert_eq!(pintar(&mut p, &foto(Paused, 9, 1), 1, 0.2), (7, true));
        assert_eq!(pintar(&mut p, &foto(Paused, 9, 1), 3, 0.3), (21, true));
        // Otra sesión o fuente: lo que traiga la foto.
        assert_eq!(pintar(&mut p, &foto(Paused, 9, 2), 1, 0.4), (9, true));
        // Quedarse sin contenido también es lo último visto.
        assert_eq!(pintar(&mut p, &foto(Live, 0, 2), 1, 0.5), (0, false));
        assert_eq!(pintar(&mut p, &foto(Paused, 9, 2), 1, 0.6), (0, true));
    }

    #[test]
    fn con_los_relojes_parados_vale_la_foto_de_la_pausa() {
        use SourceState::{Live, Paused};
        let mut p = Pausa::default();
        pintar(&mut p, &foto(Live, 7, 1), 1, 0.0);
        let mut parada = foto(Live, 8, 1);
        parada.state.capabilities.driver_inputs = vantare_domain::Capability::WithData;
        assert_eq!(pintar(&mut p, &parada, 1, 0.1), (8, false));
        assert_eq!(pintar(&mut p, &foto(Paused, 9, 1), 1, 0.2), (9, true));
    }

    #[test]
    fn la_foto_del_anfitrion_no_se_copia() {
        let compartida = Arc::new(foto(SourceState::Live, 7, 1));
        let mut p = Pausa::default();
        p.pintar(&compartida, &1, 0.0, |f, a| f.sequence * a);
        assert_eq!(Arc::strong_count(&compartida), 2);
    }

    #[test]
    fn un_bache_corto_no_la_pierde_y_uno_largo_si() {
        use SourceState::{Live, Lost, Paused};
        for (vuelve, esperado) in [(20.0, 7), (40.0, 9)] {
            let mut p = Pausa::default();
            pintar(&mut p, &foto(Live, 7, 1), 1, 0.0);
            pintar(&mut p, &foto(Lost, 0, 1), 1, 1.0);
            pintar(&mut p, &foto(Lost, 0, 1), 1, vuelve - 0.1);
            assert_eq!(
                pintar(&mut p, &foto(Paused, 9, 1), 1, vuelve),
                (esperado, true)
            );
        }
    }
}
