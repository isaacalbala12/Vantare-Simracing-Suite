//! Por qué se perdió cada bloque (#2916). Lo anota quien descarta
//! (adquisición) y el pump lo manda a storage en la misma orden que hace
//! visible la pérdida. Ante la duda, `Unknown`: nunca se inventa una causa.

use std::sync::{Arc, Mutex, MutexGuard, PoisonError};

/// Motivo de las pérdidas de una grabación, con los nombres que se guardan.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum LossCause {
    /// La cola se llenó con storage vivo: el escritor no daba abasto.
    CaptureBackpressure,
    /// Storage estaba caído o relanzándose.
    WriterDown,
    /// Hay pérdidas confirmadas de las dos causas.
    Mixed,
    /// Alguna pérdida no tiene causa confirmada.
    Unknown,
}

impl LossCause {
    #[must_use]
    pub const fn name(self) -> &'static str {
        match self {
            Self::CaptureBackpressure => "captureBackpressure",
            Self::WriterDown => "writerDown",
            Self::Mixed => "mixed",
            Self::Unknown => "unknown",
        }
    }

    #[must_use]
    pub fn from_name(name: &str) -> Option<Self> {
        [
            Self::CaptureBackpressure,
            Self::WriterDown,
            Self::Mixed,
            Self::Unknown,
        ]
        .into_iter()
        .find(|cause| cause.name() == name)
    }

    /// La causa de dos grupos de pérdidas juntos. Una duda lo deja todo en
    /// duda; dos causas confirmadas distintas son `Mixed`.
    #[must_use]
    pub fn merge(self, other: Self) -> Self {
        match (self, other) {
            (first, second) if first == second => first,
            (Self::Unknown, _) | (_, Self::Unknown) => Self::Unknown,
            _ => Self::Mixed,
        }
    }
}

/// Qué hacía el escritor cuando se descarta un bloque.
#[derive(Clone, Copy, Default, PartialEq, Eq)]
enum Writer {
    /// Arrancando o poniéndose al día tras una caída: una cola llena ahora no
    /// se puede atribuir a nada.
    #[default]
    CatchingUp,
    /// Vació la cola al menos una vez y no ha caído desde entonces.
    Writing,
    /// Caído o relanzándose.
    Down,
}

/// Primer índice descartado por cada motivo. Los índices solo crecen: basta el
/// primero para saber qué motivos hay antes de cualquier bloque.
#[derive(Default)]
struct Ledger {
    writer: Writer,
    /// Veces que ha cambiado `writer`.
    changes: u64,
    capture: Option<u64>,
    writer_down: Option<u64>,
    unknown: Option<u64>,
    /// Cola llena con storage escribiendo, todavía sin una respuesta posterior
    /// que pruebe que seguía vivo (podía estar colgado y a punto de caer).
    unanswered: Option<u64>,
}

impl Ledger {
    fn set(&mut self, writer: Writer) {
        if self.writer != writer {
            self.writer = writer;
            self.changes += 1;
        }
    }
}

fn earliest(first: &mut Option<u64>, index: u64) {
    *first = Some(first.map_or(index, |previous| previous.min(index)));
}

/// El estado del escritor leído antes de intentar una entrega (#2958).
#[derive(Clone, Copy)]
pub(super) struct Seen(u64);

/// Registro compartido entre una suscripción de series y su escritor. Se toca
/// antes de cada envío, al descartar y en el hilo del pump: el candado dura
/// unas asignaciones.
#[derive(Clone, Default)]
pub struct SeriesLosses(Arc<Mutex<Ledger>>);

impl SeriesLosses {
    fn ledger(&self) -> MutexGuard<'_, Ledger> {
        // Solo guarda índices: tras un panic ajeno siguen siendo válidos.
        self.0.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Se pide antes de enviar: al descartar, el escritor ya puede ser otro.
    pub(super) fn seen(&self) -> Seen {
        Seen(self.ledger().changes)
    }

    /// El productor no pudo entregar `index`. `seen`: lo leído antes de
    /// intentarlo; si el escritor ha cambiado desde entonces, no se sabe qué
    /// hacía al descartar. `disconnected`: ya no hay pump.
    pub(super) fn dropped(&self, index: u64, seen: Seen, disconnected: bool) {
        let mut ledger = self.ledger();
        let ledger = &mut *ledger;
        let first = if disconnected {
            &mut ledger.writer_down
        } else if ledger.changes != seen.0 {
            &mut ledger.unknown
        } else {
            match ledger.writer {
                Writer::CatchingUp => &mut ledger.unknown,
                Writer::Writing => &mut ledger.unanswered,
                Writer::Down => &mut ledger.writer_down,
            }
        };
        earliest(first, index);
    }

    /// El pump ha visto caer a storage. Lo descartado sin respuesta posterior
    /// queda en duda: no se sabe si la cola se llenó por carga o por la caída.
    pub(super) fn down(&self) {
        let mut ledger = self.ledger();
        ledger.set(Writer::Down);
        if let Some(index) = ledger.unanswered.take() {
            earliest(&mut ledger.unknown, index);
        }
    }

    /// Storage ha vuelto, con la cola aún por vaciar.
    pub(super) fn resumed(&self) {
        self.ledger().set(Writer::CatchingUp);
    }

    /// El pump ha encontrado la cola vacía: va al día.
    pub(super) fn caught_up(&self) {
        let mut ledger = self.ledger();
        if matches!(ledger.writer, Writer::CatchingUp) {
            ledger.set(Writer::Writing);
        }
    }

    /// Storage ha respondido: lo descartado con la cola llena fue por carga.
    pub(super) fn answered(&self) {
        let mut ledger = self.ledger();
        if let Some(index) = ledger.unanswered.take() {
            earliest(&mut ledger.capture, index);
        }
    }

    /// Motivo de todo lo descartado antes de `limit`; `None` si no hubo nada.
    /// Es para la orden que va a storage: solo se guarda si storage la
    /// confirma, y eso ya prueba que seguía vivo tras lo que no tenía
    /// respuesta, así que aquí cuenta como carga.
    #[must_use]
    pub(super) fn before(&self, limit: u64) -> Option<LossCause> {
        let ledger = self.ledger();
        [
            (ledger.capture, LossCause::CaptureBackpressure),
            (ledger.unanswered, LossCause::CaptureBackpressure),
            (ledger.writer_down, LossCause::WriterDown),
            (ledger.unknown, LossCause::Unknown),
        ]
        .into_iter()
        .filter(|(first, _)| first.is_some_and(|index| index < limit))
        .map(|(_, cause)| cause)
        .reduce(LossCause::merge)
    }
}

#[cfg(test)]
#[path = "series_loss_tests.rs"]
pub(super) mod tests;
