package engineer

import (
	"time"

	"vantare/core/internal/domain"
)

// spotterRecent es cuánto dura «lo acabo de oír»: dentro, lo que sigue siendo
// verdad no se repite.
const spotterRecent = 5 * time.Second

// heard es el último aviso de coche al lado que le llegó al piloto. Deja de
// valer en cuanto alguno de los lados que nombró queda libre spotterClear: quien
// vuelva entonces es otro coche.
type heard struct {
	intent  Intent
	at      time.Duration
	covered [2]time.Duration // última vez que se vio ocupado cada lado
}

func sides(intent Intent) [2]bool {
	return [2]bool{intent == CarLeft || intent == ThreeWide, intent == CarRight || intent == ThreeWide}
}

func (h *heard) say(intent Intent, now time.Duration) {
	h.intent, h.at, h.covered = intent, now, [2]time.Duration{now, now}
}

// see es lo que se ve en cada foto.
func (h *heard) see(occupied Intent, now time.Duration) {
	is, was := sides(occupied), sides(h.intent)
	for side := range is {
		switch {
		case is[side]:
			h.covered[side] = now
		case was[side] && now-h.covered[side] >= spotterClear:
			h.intent = IntentNone
		}
	}
}

func (h *heard) still(intent Intent, now time.Duration) bool {
	return h.intent == intent && now-h.at < spotterRecent
}

// closedAfter: el núcleo publica «congelada» tanto si el juego se para como si se
// cierra, así que pasado este tiempo sin fotos en marcha se da por cerrado.
const closedAfter = 30 * time.Second

// raceWatch recuerda si puede haber una carrera en marcha, para la prueba de
// radio. No lo borra Clear: cambiar un ajuste o congelarse la fuente no la acaba.
type raceWatch struct {
	on bool
	at time.Duration
}

func (w *raceWatch) see(snapshot *domain.Snapshot, now time.Duration) {
	switch snapshot.State.SourceState {
	case domain.SourceStateLive, domain.SourceStatePaused:
		// Sin saber la sesión puede ser una carrera.
		kind, known := snapshot.State.Session.Kind.Current()
		w.on, w.at = !known || kind.Tag == domain.SessionKindRace, now
	case domain.SourceStateWaiting, domain.SourceStateLost:
		w.on = false
	}
}

func (w *raceWatch) blocks(now time.Duration) bool { return w.on && now-w.at < closedAfter }
