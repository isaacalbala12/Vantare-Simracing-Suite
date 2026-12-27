//! Los pitidos de los avisos de sesión y el calendario que los da
//! (`native/ui/src/session_alerts/{sound,calendar}.rs`).
use std::path::{Path, PathBuf};

use vantare_domain::session_alerts::{CalendarInput, wave};
use vantare_ipc::session_alerts::{Feed, calendar_path};

use crate::widgets::Sonido;

#[link(name = "winmm")]
unsafe extern "system" {
    fn PlaySoundA(sonido: *const u8, modulo: isize, modo: u32) -> i32;
}

/// `SND_ASYNC | SND_NODEFAULT | SND_MEMORY`.
const EN_MEMORIA: u32 = 0x0001 | 0x0002 | 0x0004;

/// Guarda lo que suena hasta el siguiente pitido o hasta destruirse: Windows lo
/// lee mientras tanto.
#[derive(Default)]
pub struct Altavoz(Vec<u8>);

impl Altavoz {
    pub fn tocar(&mut self, s: &Sonido) {
        self.callar();
        self.0 = wave(s.tono, s.volumen);
        // SAFETY: WAV completo en memoria; el Vec no cambia hasta `callar`.
        let suena = unsafe { PlaySoundA(self.0.as_ptr(), 0, EN_MEMORIA) };
        if suena == 0 {
            eprintln!("avisos: Windows no ha tocado el pitido");
        }
    }

    fn callar(&mut self) {
        if !self.0.is_empty() {
            // SAFETY: un puntero nulo para lo que suene de este proceso; al
            // volver, Windows ya no lee el Vec.
            unsafe { PlaySoundA(std::ptr::null(), 0, 0) };
        }
    }
}

impl Drop for Altavoz {
    fn drop(&mut self) {
        self.callar();
    }
}

/// La agenda que deja el Hub junto a la disposición.
pub struct Calendario(PathBuf);

impl Calendario {
    pub fn junto_a(disposicion: &Path) -> Self {
        Self(calendar_path(disposicion))
    }

    /// Las carreras que vienen, con la hora pasada al reloj del bucle.
    pub fn carreras(&self, ahora: f64) -> Vec<CalendarInput> {
        let pared = vantare_ipc::control::wall_ms().unwrap_or(0);
        en_el_reloj(Feed::read_file(&self.0, pared), pared, ahora)
    }
}

/// De la hora del equipo a milisegundos de `ahora` (segundos de otro reloj).
fn en_el_reloj(mut carreras: Vec<CalendarInput>, pared: u64, ahora: f64) -> Vec<CalendarInput> {
    let ahora = (ahora.max(0.0) * 1000.0).round() as u64;
    for c in &mut carreras {
        c.starts_at_ms = if c.starts_at_ms >= pared {
            ahora.saturating_add(c.starts_at_ms - pared)
        } else {
            ahora.saturating_sub(pared - c.starts_at_ms)
        };
    }
    carreras
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn la_hora_pasa_al_reloj_del_bucle() {
        let carrera = |starts_at_ms| CalendarInput {
            id: "a".into(),
            label: "Spa".into(),
            starts_at_ms,
        };
        let pared = 1_790_000_000_000;
        let en = |hora| en_el_reloj(vec![carrera(hora)], pared, 100.0)[0].starts_at_ms;
        assert_eq!(en(pared + 60_000), 160_000);
        assert_eq!(en(pared - 1_000), 99_000);
        assert_eq!(en(pared - 200_000), 0);
        // Sin fichero no hay carreras.
        let nada = Calendario::junto_a(Path::new("C:/no/existe/layout.json"));
        assert_eq!(nada.carreras(1.0).len(), 0);
    }
}
