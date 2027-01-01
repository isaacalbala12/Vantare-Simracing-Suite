package engineer

import (
	"crypto/sha256"
	"fmt"
	"math"
	"time"

	"vantare/core/internal/domain"
)

type pitTrack struct {
	sim, name string
	length    float64
}

func pitTrackOf(s *domain.Snapshot) pitTrack {
	sim := domain.KnownSimulator(s.Origin.Source.Simulator)
	name, named := s.State.Session.TrackName.Current()
	length, measured := s.State.Session.TrackLengthM.Current()
	if sim == domain.UnknownSimulator || !named || name == "" || !measured || !finite(length) || length <= 0 {
		return pitTrack{}
	}
	// TrackName es el identificador de trazado de la fuente. La longitud
	// distingue también variantes que la fuente publica con el mismo nombre.
	return pitTrack{sim, name, length}
}

func (k pitTrack) hash() string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%q/%q/%g", k.sim, k.name, k.length))
	return fmt.Sprintf("%x", sum[:16])
}

const pitEntrySlackM = 10

type entryRange struct {
	from float64 // más temprana de las últimas posiciones en pista
	to   float64 // primera posición en boxes (extremo superior de la incertidumbre)
}

type pitSample struct {
	distance, speed float64
	pose            domain.Quality[domain.Pose]
	pits            bool
	onTrackM        float64 // metros seguidos vistos rodando fuera de boxes
}

type pitEntryWatch struct {
	hash             string
	track            pitTrack
	session          sessionKey
	at               time.Duration
	seen, next       map[domain.CarID]pitSample
	entry, candidate entryRange
	dirty            bool
}

func (w *pitEntryWatch) see(s *domain.Snapshot, now time.Duration, baseline bool) {
	track := pitTrackOf(s)
	session := sessionKey{s.Epoch, s.State.Session.ID}
	// Una pérdida de metadatos dentro de la sesión no borra lo aprendido.
	// Las muestras nuevas sí requieren que el trazado esté identificado.
	if track != w.track && (track != (pitTrack{}) || session != w.session) {
		w.track, w.entry, w.candidate, w.dirty = track, entryRange{}, entryRange{}, false
		w.hash = ""
		if track != (pitTrack{}) {
			w.hash = track.hash()
		}
		clear(w.seen)
	}
	if baseline || w.session != session {
		w.session, w.candidate = session, entryRange{}
		clear(w.seen)
	}
	state := &s.State
	kind, identified := state.Session.Kind.Current()
	phase, phased := state.Session.Timing.StartPhase.Current()
	if track == (pitTrack{}) || state.SourceState != domain.SourceStateLive ||
		state.DrivingSituation == domain.DrivingSituationReplay || !sessionRunning(&state.Session) ||
		!identified || kind.Tag > domain.SessionKindRace || phased && phase != domain.StartPhaseRacing ||
		hasFlag(s, domain.FlagKindRed) || hasFlag(s, domain.FlagKindCheckered) {
		clear(w.seen)
		return
	}
	// El reloj del núcleo conserva la cadencia aun al recibir varias fotos juntas.
	if s.Origin.ReceivedAt > 0 {
		now = s.Origin.ReceivedAt
	}
	dt := (now - w.at).Seconds()
	w.at = now
	if w.next == nil {
		w.seen, w.next = make(map[domain.CarID]pitSample), make(map[domain.CarID]pitSample)
	}
	clear(w.next)
	for i := range state.Cars {
		car := &state.Cars[i]
		distance, located := pitDistance(car, track.length)
		pits, pitKnown := car.InPits.Current()
		velocity, moving := car.VelocityMps.Current()
		speed := math.Hypot(velocity[0], velocity[1])
		if state.Player != nil && car.ID == state.Player.Car {
			if state.DrivingSituation.OffTrack() {
				continue
			}
			if own, ok := state.Player.Telemetry.SpeedMps.Current(); ok {
				speed, moving = own, true
			}
		}
		if car.Done || !located || !pitKnown || !moving || !finite(speed) || speed < 5 || speed > 120 {
			continue
		}
		sample := pitSample{distance: distance, speed: speed, pose: car.Pose, pits: pits}
		old, continuous := w.seen[car.ID]
		if continuous && dt > 0 && dt <= .5 {
			if delta, ok := old.step(sample, dt, track.length); ok {
				if !old.pits && !pits {
					sample.onTrackM = old.onTrackM + delta
				} else if !old.pits && pits && distance > old.distance && old.onTrackM >= .2*track.length {
					w.observe(entryRange{old.distance, distance})
				}
			}
		}
		w.next[car.ID] = sample
	}
	w.seen, w.next = w.next, w.seen
}

func pitDistance(car *domain.Car, length float64) (float64, bool) {
	d, ok := car.LapDistanceM.Current()
	return d, ok && finite(d) && d >= 0 && d < length
}

func sessionRunning(s *domain.Session) bool {
	if state, ok := s.State.Current(); ok {
		return state == domain.SessionStateRunning
	}
	return s.GamePhase == domain.PhaseGreen || s.GamePhase == domain.PhaseFullCourseYellow
}

func (p pitSample) step(next pitSample, dt, length float64) (float64, bool) {
	// El máximo recorrido en el intervalo deja margen para la desalineación
	// de velocidad y spline. Si la transición cruza meta, la llamada descarta
	// esa observación; el tramo seguido en pista sí sigue sumando.
	maxMove := 1.5*max(p.speed, next.speed)*dt + 5
	delta := next.distance - p.distance
	if delta < 0 {
		delta += length
	}
	if delta < 0 || delta > maxMove {
		return 0, false
	}
	a, at := p.pose.Current()
	b, there := next.pose.Current()
	if at && there && math.Hypot(a.XM-b.XM, a.YM-b.YM) > maxMove {
		return 0, false
	}
	return delta, true
}

func (w *pitEntryWatch) observe(sample entryRange) {
	// Los intervalos expresan el error de muestreo. 10 m de tolerancia
	// permiten distintas trazadas y el desfase entre canales del simulador.
	matches := func(a, b entryRange) bool {
		return a.to > 0 && max(a.from, b.from) <= min(a.to, b.to)+pitEntrySlackM
	}
	if matches(w.entry, sample) {
		w.candidate = entryRange{}
		return
	}
	if !matches(w.candidate, sample) {
		w.candidate = sample
		return
	}
	w.entry = entryRange{min(w.candidate.from, sample.from), max(w.candidate.to, sample.to)}
	w.candidate, w.dirty = entryRange{}, true
}
