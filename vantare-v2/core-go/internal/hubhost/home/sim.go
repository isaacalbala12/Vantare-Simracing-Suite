package home

import (
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
)

// Photos es la suscripción a las fotos del núcleo que tiene la sesión.
type Photos interface {
	SetDemand(ipc.Demand) error
	// NextPhoto no espera: la siguiente foto nueva o nil.
	NextPhoto() *ipc.Photo
}

// demand: Inicio solo pide SessionInfo y TrackName a 1 Hz mientras se ve y no
// hay sesión en vivo; un fallo se reintenta cada 500 ms.
type demand struct {
	active, tried, target bool
	at                    time.Time
}

func (d *demand) action(active, live bool, now time.Time) (wanted, act bool) {
	wanted = active && !live
	if d.active == wanted || (d.tried && d.target == wanted && now.Sub(d.at) < watchEvery) {
		return wanted, false
	}
	return wanted, true
}

func (d *demand) complete(wanted bool, now time.Time, ok bool) {
	d.tried, d.target, d.at = true, wanted, now
	if ok {
		d.active = wanted
	}
}

func wanted(on bool) (d ipc.Demand) {
	if on {
		d.Request(ipc.SessionInfo, 1000)
		d.Request(ipc.TrackName, 1000)
	}
	return d
}

// SimFromPhoto solo cree a la fuente en vivo y con la señal pedida.
func SimFromPhoto(p *ipc.Photo) Sim {
	s := p.Snapshot
	state := s.State.SourceState
	connected := s.Origin.Source.Kind == domain.SourceKindLive && state != domain.SourceStateWaiting &&
		state != domain.SourceStateLost && p.SignalState(ipc.SessionInfo) == ipc.Requested
	out := Sim{Connected: connected}
	if connected && p.SignalState(ipc.TrackName) == ipc.Requested {
		if q := s.State.Session.TrackName; q.Level != domain.QualityUnavailable {
			name := clip(q.Value, ProgressLimit)
			out.Track = &name
		}
	}
	return out
}

// watcher une la demanda con la última foto.
type watcher struct {
	demand    demand
	sim       Sim
	lastPhoto time.Time
}

func (w *watcher) status(photos Photos, active, live bool, now time.Time) Sim {
	if on, act := w.demand.action(active, live, now); act {
		ok := photos.SetDemand(wanted(on)) == nil
		w.demand.complete(on, now, ok)
		if ok {
			w.sim = Sim{}
		}
	}
	if !active || live || !w.demand.active {
		return Sim{}
	}
	if p := photos.NextPhoto(); p != nil {
		w.sim, w.lastPhoto = SimFromPhoto(p), now
	}
	if w.lastPhoto.IsZero() || now.Sub(w.lastPhoto) >= photoFresh {
		return Sim{}
	}
	return w.sim
}
