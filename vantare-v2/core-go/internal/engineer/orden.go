package engineer

import (
	"math"
	"time"

	"vantare/core/internal/domain"
)

const (
	// Ni con prisa se salta: un nivel a cero un instante parece «entra ya».
	stopConfirm  = 2 * time.Second
	firstOrderS  = 10
	lastSector   = 2    // los sectores de LMU y ACC se cuentan desde cero
	noWindowLaps = 2.06 // dos vueltas y el tramo entre la entrada a boxes y meta
)

type stopWatch struct {
	lap, last             uint32
	middle                uint32 // vueltas completadas cuando el coche estaba lejos de meta
	hasMiddle             bool
	since                 time.Duration
	sector                uint8
	elapsed               float64
	midLap                bool
	urgent                bool
	entryPassed           bool
	passedEntryLap        uint32
	boxBoxDue             bool
	boxLap, earlyBoxHeard uint32
	finish                bool
	warned                bool // una vez por parada, aunque cambie la ventana
	told                  bool // el piloto ha oído que tiene que parar
	ordered               bool // el piloto ha oído la orden de parar (calla los litros)
	first                 bool
	second                bool
	ready                 bool
	open                  bool
	window                pitWindow
	missed                missedEntryWatch
	audioFailures         map[Intent]audioFailure
}

type audioFailure struct {
	attempts uint8
	at       time.Duration
}

func (w *stopWatch) interrupt() {
	w.last, w.hasMiddle, w.ready, w.finish = 0, false, false, false
	w.window.first, w.window.last = 0, 0
	w.missed.resetCrossing()
	w.missed.followUntil = 0
}

func (w *stopWatch) canRetry(intent Intent, now time.Duration) bool {
	failure := w.audioFailures[intent]
	return failure.attempts == 0 || intent.stopAdvice() && intent != NoStopNeeded &&
		failure.attempts == 1 && now-failure.at >= time.Second
}

func (w *stopWatch) audioFailed(intent Intent, now time.Duration) {
	if w.audioFailures == nil {
		w.audioFailures = make(map[Intent]audioFailure)
	}
	w.audioFailures[intent] = audioFailure{w.audioFailures[intent].attempts + 1, now}
}

func (w *stopWatch) see(s *domain.Snapshot, now time.Duration) {
	w.ready, w.finish = false, false
	var first, lastPublished uint32
	defer func() { w.window.see(first, lastPublished, now) }()
	session, car := &s.State.Session, s.State.PlayerCar()
	kind, race := session.Kind.Current()
	phase, phased := session.Timing.StartPhase.Current()
	state, running := session.State.Current()
	if s.State.SourceState != domain.SourceStateLive || car == nil {
		w.last = 0
		return
	}
	// Con el dato caducado manda el último: la pantalla también sigue.
	if pits, known := car.InPits.LastKnown(); known && pits {
		*w = stopWatch{}
		return
	}
	if s.State.DrivingSituation.OffTrack() || !race || kind.Tag != domain.SessionKindRace ||
		phased && phase != domain.StartPhaseRacing || running && state != domain.SessionStateRunning ||
		car.Done || hasFlag(s, domain.FlagKindRed) || hasFlag(s, domain.FlagKindCheckered) {
		w.last = 0
		return
	}
	a, ok := s.State.Player.Strategy.Current()
	completed, known := car.Laps.Current()
	if !known || completed == math.MaxUint32 {
		w.last = 0
		return
	}
	w.midLap = false
	distance, at := car.LapDistanceM.Current()
	length, circuit := session.TrackLengthM.Current()
	if at && circuit && finite(distance) && finite(length) && length > 0 {
		progress := distance / length
		progress -= math.Floor(progress)
		w.midLap = progress >= .45
		// Cerca de meta el contador y la posición pueden cambiar en fotos
		// distintas. Con una referencia de esa vuelta, espera a que coincidan.
		switch {
		case progress >= .15 && progress <= .85:
			w.middle, w.hasMiddle = completed, true
		case w.hasMiddle && (progress > .85 && completed != w.middle ||
			progress < .15 && completed != w.middle+1):
			w.last = 0
			return
		}
	}
	lap := completed + 1 // el motor y el widget numeran la vuelta en curso desde 1
	if lap < w.lap {
		*w = stopWatch{}
	}
	if w.lap != lap {
		w.lap, w.first, w.second = lap, false, w.earlyBoxHeard == lap
		w.audioFailures = nil
	}
	// En espera, la pantalla mantiene su orden solo si sigue publicando la vuelta:
	// con lluvia o amarilla, callarla deja seco a quien solo oye la voz.
	if !ok || a.Held && a.LastStopLap == 0 {
		w.last = 0
		return
	}
	w.finish = a.Verdict == domain.VerdictFinish && !a.Held
	last := a.LastStopLap
	if last == 0 && (a.Alert == domain.StrategyAlertNow ||
		a.Reason == domain.StrategyNoWindow && float64(a.RaceLaps)+a.MarginLaps < noWindowLaps) {
		// El mismo plazo conserva la confirmación y los avisos ya dichos
		// si el cálculo vuelve a publicar una ventana que termina aquí.
		last = lap
	}
	if a.Verdict != domain.VerdictStop || last < lap {
		w.last = 0
		return
	}
	if w.last != last {
		w.last, w.since = last, now
	}
	w.sector, known = car.CurrentSector.Current()
	if !known {
		w.sector = 255
	}
	w.elapsed, _ = car.LapElapsedS.Current()
	w.boxLap = lap
	w.boxBoxDue = w.sector == lastSector
	w.urgent = w.boxBoxDue || secondsToLastSector(car, w.elapsed) < 20
	w.open = a.FirstStopLap != 0 && a.FirstStopLap <= lap
	w.ready = now-w.since >= stopConfirm
	if !a.Held && a.Confidence >= domain.ConfidenceProbable && a.FirstStopLap != 0 && a.FirstStopLap <= a.LastStopLap {
		first, lastPublished = a.FirstStopLap, a.LastStopLap
	}
}

func (w *stopWatch) useEntry(s *domain.Snapshot, length float64, entry entryRange) {
	w.entryPassed = false
	if w.lap == 0 || entry.to == 0 {
		return
	}
	car := s.State.PlayerCar()
	if car == nil {
		return
	}
	distance, located := pitDistance(car, length)
	if located && distance >= entry.from {
		w.passedEntryLap = w.lap
	}
	w.entryPassed = !located || w.passedEntryLap == w.lap
	if !located || !w.ready {
		return
	}
	if w.entryPassed {
		// Cerca de meta puede tocar anunciar la entrada de la próxima
		// vuelta antes de cruzar la línea.
		if w.last-w.lap == 1 && secondsToEntry(s, car, length, entry.from) < 20 &&
			secondsToEntry(s, car, length, length-distance+entry.from) <= 20 {
			w.boxLap, w.boxBoxDue = w.last, true
		}
		return
	}
	eta := secondsToEntry(s, car, length, entry.from-distance)
	// Adelanta si el último sector dejaría menos de 15 s. En la primera
	// vuelta, sin parciales, manda la distancia antes de arriesgar la entrada.
	w.urgent = w.urgent || eta <= 20
	toSector := remainingToLastSector(car, w.elapsed)
	if eta <= 20 && (math.IsInf(toSector, 1) || eta-toSector < 15) {
		w.boxBoxDue = true
	}
}

func secondsToEntry(s *domain.Snapshot, car *domain.Car, length, remaining float64) float64 {
	eta := math.Inf(1)
	for _, pace := range [...]domain.Quality[float64]{car.BestLapS, car.LastLapS, car.EstimatedLapS} {
		if lap, ok := pace.Current(); ok && finite(lap) && lap > 0 {
			eta = min(eta, .9*lap*remaining/length)
		}
	}
	if speed, ok := s.State.Player.Telemetry.SpeedMps.Current(); ok && finite(speed) && speed > 0 {
		eta = min(eta, remaining/(1.1*speed))
	}
	return eta
}

// La hora del último sector viene de los parciales previos. Sin parciales,
// solo se sabe que hay prisa cuando el coche ya está en ese sector.
func secondsToLastSector(car *domain.Car, elapsed float64) float64 {
	return min(20, remainingToLastSector(car, elapsed))
}

func remainingToLastSector(car *domain.Car, elapsed float64) float64 {
	if len(car.LastSectorsS) < lastSector {
		return math.Inf(1)
	}
	s1, ok1 := car.LastSectorsS[0].Current()
	s2, ok2 := car.LastSectorsS[1].Current()
	if !ok1 || !ok2 || s1 <= 0 || s2 <= 0 || elapsed >= s1+s2 {
		return math.Inf(1)
	}
	return s1 + s2 - elapsed
}

func (w *stopWatch) due(intent Intent) bool {
	if intent == MissedEntry {
		return w.missed.ready && w.missed.heardLap != w.lap
	}
	if intent == NoStopNeeded {
		return w.finish && w.told
	}
	if !w.ready {
		return false
	}
	switch intent {
	case BoxNowOrNext, BoxNextLap:
		return (intent != BoxNowOrNext || !w.entryPassed) && w.last-w.lap == 1 && !w.warned && !w.midLap && w.sector != lastSector &&
			(intent == BoxNowOrNext) == w.open
	case BoxThisLap:
		return !w.entryPassed && w.last == w.lap && !w.first && !w.second && (w.elapsed >= firstOrderS || w.midLap || w.urgent)
	case BoxBox:
		return w.last == w.boxLap && w.boxBoxDue &&
			(w.boxLap == w.lap && !w.entryPassed && !w.second ||
				w.boxLap > w.lap && w.earlyBoxHeard != w.boxLap)
	}
	return false
}

func (w *stopWatch) silenceLitre(intent Intent) bool {
	return w.ordered && (intent == FuelOne || intent == FuelTwo)
}

func (w *stopWatch) heard(m *Message) {
	if w.lap == 0 { // ya entró en boxes mientras sonaba
		return
	}
	switch {
	case m.Intent == MissedEntry:
		w.missed.heardLap, w.ordered = m.stopLap, true
	case m.Intent == MissedEntryOneMoreLap || m.Intent == MissedEntryNotEnough:
		w.missed.followUntil, w.ordered = 0, true
	case m.Intent == PitInFive || m.Intent == PitInThree:
		w.told = true
	case m.Intent >= WindowOpens && m.Intent < WindowLast:
		w.window.openHeard = true
	case m.Intent == NoStopNeeded:
		w.told, w.ordered, w.warned, w.first, w.second = false, false, false, false, false
		w.earlyBoxHeard = 0
	case m.Intent == BoxNowOrNext || m.Intent == BoxNextLap:
		w.warned, w.told, w.ordered = true, true, true
	case m.Intent == BoxThisLap || m.Intent == BoxBox:
		w.told, w.ordered = true, true
		if m.Intent == BoxBox && m.stopLap > w.lap {
			w.earlyBoxHeard = m.stopLap
		}
		if m.stopLap == w.lap {
			w.first = w.first || m.Intent == BoxThisLap
			w.second = w.second || m.Intent == BoxBox
		}
	}
}

// WantsStrategy permite pedir el consejo aunque el widget esté cerrado.
func (r *Radio) WantsStrategy() bool {
	if !r.settings.Enabled || !r.settings.Strategy || !r.clipsConfigured || r.settings.Volume == 0 {
		return false
	}
	for intent := BoxNowOrNext; intent < WindowLast+windowClipCount; intent++ {
		if intent != NoStopNeeded && r.can(intent) {
			return true
		}
	}
	return r.can(PitExitNoRefuel)
}

func (r *Radio) stopDue(intent Intent) bool {
	// Si la primera no llegó a salir, al llegar la segunda manda «box box».
	return r.stop.due(intent) && !(intent == BoxThisLap && r.stop.boxBoxDue && r.can(BoxBox))
}

func (w *stopWatch) targetLap(intent Intent) uint32 {
	if intent == BoxBox {
		return w.boxLap
	}
	return w.lap
}

func (r *Radio) stopMessage(s *domain.Snapshot, now time.Duration) (Message, bool) {
	if intent := r.stop.missedFollowup(now); intent != IntentNone && r.can(intent) &&
		r.stop.canRetry(intent, now) && !r.hearing(intent) {
		m, ok := newMessage(intent, r.locale, s, now)
		m.stopLap = r.stop.missed.followLap
		return m, ok
	}
	for _, intent := range [...]Intent{MissedEntry, BoxBox, BoxThisLap, BoxNowOrNext, BoxNextLap, NoStopNeeded} {
		if r.stopDue(intent) && r.stop.canRetry(intent, now) && r.can(intent) && !r.hearing(intent) && !(intent == BoxBox && r.hearing(BoxThisLap)) {
			m, ok := newMessage(intent, r.locale, s, now)
			m.stopLap, m.stopLast = r.stop.targetLap(intent), r.stop.last
			return m, ok
		}
	}
	if intent := r.stop.windowDue(now); intent != IntentNone && r.stop.canRetry(intent, now) && r.can(intent) && !r.hearing(intent) {
		m, ok := newMessage(intent, r.locale, s, now)
		m.stopLap, m.stopLast = r.stop.lap, r.stop.window.last
		return m, ok
	}
	return Message{}, false
}
