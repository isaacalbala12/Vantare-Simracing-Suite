package corelink

// Fotos completas para «En vivo» de Studio. No se abre otra conexión: la
// suscripción que vigila la fuente pide la foto entera mientras alguien la use.

import (
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
)

const (
	// liveIdle: sin pedir fotos en este tiempo, «En vivo» está apagado. Cubre
	// de sobra el ritmo en pista (una foto cada 3 s).
	liveIdle = 10 * time.Second
	// liveWindow y liveFrames son la historia que ven las trazas y las rachas.
	liveWindow = 10 * time.Second
	liveFrames = 64
)

// SourceDemand es lo que la vigilancia de la fuente pide de ordinario. La
// cadencia solo limita las fotos seguidas: un cambio de estado llega ya.
func SourceDemand() (d ipc.Demand) {
	d.Request(ipc.SessionInfo, 1000)
	return d
}

// liveDemand: todo, con sitio para liveFrames en liveWindow.
func liveDemand() (d ipc.Demand) {
	for signal := ipc.Cars; signal <= ipc.LiveStrategy; signal++ {
		d.Request(signal, uint16(liveWindow/liveFrames/time.Millisecond)+1)
	}
	return d
}

type live struct {
	on     bool
	asked  time.Time
	frames []module.LiveFrame
}

func (l *Link) setSourceDemand(d ipc.Demand) bool {
	s, ok := l.source.(interface{ SetDemand(ipc.Demand) error })
	return ok && s.SetDemand(d) == nil
}

// LiveFrames enciende (o mantiene) las fotos completas y devuelve las guardadas,
// de la más antigua a la más nueva. Vacío hasta que llega la primera.
func (l *Link) LiveFrames(now time.Time) []module.LiveFrame {
	l.live.asked = now
	if !l.live.on {
		l.live.on = l.setSourceDemand(liveDemand())
	}
	l.SourceConnected(now)
	return l.live.frames
}

// keep guarda la foto recién llegada sin copiarla, o apaga «En vivo».
func (l *Link) keep(photo *domain.Snapshot, connected bool, now time.Time) {
	if !l.live.on {
		return
	}
	if now.Sub(l.live.asked) > liveIdle {
		if l.setSourceDemand(SourceDemand()) {
			l.live = live{}
		}
		return
	}
	// Sin fuente, los datos de antes no son «en vivo».
	if !connected {
		l.live.frames = nil
		return
	}
	// Con la demanda de siempre aún en camino no hay coches: no sirve.
	if photo == nil || len(photo.State.Cars) == 0 {
		return
	}
	frames := append(l.live.frames, module.LiveFrame{At: now, Snapshot: photo})
	old := max(0, len(frames)-liveFrames)
	for now.Sub(frames[old].At) > liveWindow {
		old++
	}
	l.live.frames = append(frames[:0], frames[old:]...)
}
