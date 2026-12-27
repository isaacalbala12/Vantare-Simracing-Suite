package corelink

// Si la fuente de la sesión está conectada: cerrar entonces solo suelta el Hub
// (#2935).

import "time"

// unwatched: más que esto entre dos miradas y nadie estaba mirando (equipo
// suspendido); ese tiempo no es silencio.
const unwatched = 2 * time.Second

// heard: un canal callado durante su propio plazo de E/S mientras se mira es una
// fuente perdida hasta que una foto diga otra cosa (#2940).
type heard struct {
	connected bool
	activity  uint64
	silence   time.Duration
	looked    time.Time
}

// observe recibe la actividad del canal y, si ha llegado foto, si su fuente
// sigue siendo una sesión en directo.
func (h *heard) observe(activity uint64, photo, live bool, now time.Time) bool {
	var since time.Duration
	if !h.looked.IsZero() {
		since = now.Sub(h.looked)
	}
	h.looked = now
	if activity != h.activity {
		h.activity, h.silence = activity, 0
	} else if since < unwatched {
		h.silence += since
		if h.silence >= ioTimeout {
			h.connected = false
		}
	}
	if photo {
		h.connected, h.silence = live, 0
	}
	return h.connected
}
