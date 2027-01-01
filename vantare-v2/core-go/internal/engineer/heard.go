package engineer

import (
	"time"

	"vantare/core/internal/domain"
)

// heard es el último aviso de coche al lado que se oyó entero. No caduca: con el
// coche sin moverse de ahí no se repite. Deja de valer con cualquier corte, con
// un reinicio y en cuanto alguno de los lados que nombró queda libre
// spotterClear, porque quien vuelva entonces es otro coche.
type heard struct {
	intent Intent
	// covered es la última vez que se vio ocupado cada lado y freed la última en
	// que se dio por libre.
	covered, freed [2]time.Duration
}

// sides son los lados que nombra un aviso: izquierda y derecha.
func sides(intent Intent) [2]bool {
	return [2]bool{intent == CarLeft || intent == ThreeWide || intent == ClearLeft || intent == ClearAll,
		intent == CarRight || intent == ThreeWide || intent == ClearRight || intent == ClearAll}
}

func (h *heard) forget() { h.intent = IntentNone }

// say apunta lo que se ha acabado de decir, empezado en since. Si mientras
// sonaba alguno de sus lados quedó libre, ya no habla de quien hay ahora.
func (h *heard) say(intent Intent, since time.Duration) {
	h.intent = intent
	for side, named := range sides(intent) {
		if named && h.freed[side] > since {
			h.intent = IntentNone
		}
	}
}

// see es lo que se ve en cada foto.
func (h *heard) see(occupied Intent, now time.Duration) {
	named := sides(h.intent)
	for side, is := range sides(occupied) {
		switch {
		case is:
			h.covered[side] = now
		case now-h.covered[side] >= spotterClear:
			h.freed[side] = now
			if named[side] {
				h.intent = IntentNone
			}
		}
	}
}

func (h *heard) still(intent Intent) bool { return h.intent == intent }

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
