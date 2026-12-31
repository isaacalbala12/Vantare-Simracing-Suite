package engineer

import (
	"math"
	"time"

	"vantare/core/internal/domain"
)

// Una frase que no corre prisa solo empieza si cabe entera antes de la
// siguiente frenada. Las frenadas se aprenden de las vueltas válidas del propio
// piloto: de pisar el freno a volver a ir a fondo, por distancia de vuelta.
const (
	maxZones     = 64
	brakeOn      = 0.10
	fullThrottle = 0.90
	// La frase ocupa velocidad por duración más este margen antes de la frenada.
	// Medido en los 22 trazados de LMU (lmu-simulado recta): no pisa ninguna.
	brakeMarginM = 25
	maxStepM     = 200 // más entre dos fotos es un salto: la vuelta no vale
	backStepM    = 50
	walkingMps   = 5 // parado o casi, no hay frenada a la que llegar
)

type zone struct{ from, to float64 }

type lapZones struct {
	zones [maxZones]zone
	n     int
}

type trackKey struct {
	name, vehicle string
	length        float64
}

// straight aprende las frenadas y sabe dónde está el coche. No reserva memoria.
type straight struct {
	key              trackKey
	session          sessionKey
	learned, current lapZones
	seen             bool // prev vale
	prev             float64
	fromLine, valid  bool // la vuelta en curso empezó en meta y sigue sirviendo
	braking          bool
	flying           bool // ya se cruzó meta desde boxes: no es la vuelta de salida

	dist, speed float64
	at          time.Duration
	placed      bool // dist, speed y at valen
}

// braking dice si el piloto va frenando: parado con el pie puesto no cuenta.
func braking(snapshot *domain.Snapshot) bool {
	player := snapshot.State.Player
	if player == nil || snapshot.State.SourceState != domain.SourceStateLive {
		return false
	}
	brake, ok := player.Telemetry.Brake.Current()
	speed, moving := player.Telemetry.SpeedMps.Current()
	return ok && finite(brake) && brake > brakeOn && (!moving || speed >= walkingMps)
}

// cut tira la vuelta en curso y olvida dónde está el coche; lo aprendido sigue.
func (s *straight) cut() {
	s.seen, s.fromLine, s.valid, s.braking, s.placed = false, false, false, false, false
	s.current.n = 0
}

func (s *straight) observe(snapshot *domain.Snapshot, now time.Duration) {
	player, car := snapshot.State.Player, snapshot.State.PlayerCar()
	if player == nil || car == nil || snapshot.State.SourceState != domain.SourceStateLive {
		s.cut()
		return
	}
	if session := (sessionKey{snapshot.Epoch, snapshot.State.Session.ID}); session != s.session {
		s.cut()
		s.session, s.flying = session, false
	}
	length, hasLength := snapshot.State.Session.TrackLengthM.Current()
	d, hasDistance := car.LapDistanceM.Current()
	if !hasLength || !hasDistance || !finite(length, d) || length <= 0 || d < 0 || d > length {
		s.cut()
		return
	}
	name, _ := snapshot.State.Session.TrackName.Current()
	if key := (trackKey{name, car.Vehicle, length}); key != s.key {
		s.cut()
		s.key, s.learned.n = key, 0
	}
	if s.seen {
		step := d - s.prev
		switch {
		case step < -length/2: // meta
			if step+length > maxStepM {
				s.cut()
				break
			}
			s.finishLap(length)
		case step > maxStepM || step < -backStepM:
			s.cut()
		}
	}
	s.seen, s.prev = true, d

	inPits := car.InPits != domain.Reliable(false)
	if inPits {
		s.valid, s.flying = false, false
	}
	if invalid, ok := player.LapInvalid.Current(); ok && invalid {
		s.valid = false
	}
	throttle, hasThrottle := player.Telemetry.Throttle.Current()
	brake, hasBrake := player.Telemetry.Brake.Current()
	switch {
	case !hasThrottle || !hasBrake || !finite(throttle, brake):
		s.valid = false
	case !s.braking && brake > brakeOn:
		if s.current.n == maxZones {
			s.valid = false
			break
		}
		s.current.zones[s.current.n] = zone{from: d, to: length}
		s.current.n++
		s.braking = true
	case s.braking && brake <= brakeOn && throttle > fullThrottle:
		s.current.zones[s.current.n-1].to = d
		s.braking = false
	}
	speed, hasSpeed := player.Telemetry.SpeedMps.Current()
	s.dist, s.speed, s.at = d, speed, now
	s.placed = hasSpeed && finite(speed) && !inPits
}

// finishLap guarda las frenadas de una vuelta entera y válida y abre la
// siguiente. Una frenada que cruza meta sigue en la vuelta nueva desde cero.
func (s *straight) finishLap(length float64) {
	if s.fromLine && s.valid {
		if s.braking {
			s.current.zones[s.current.n-1].to = length
		}
		s.learned = s.current
	}
	s.fromLine, s.valid, s.flying, s.current.n = true, true, true, 0
	if s.braking {
		s.current.zones[0] = zone{from: 0, to: length}
		s.current.n = 1
	}
}

// mapped dice si hay frenadas aprendidas y se sabe dónde está el coche.
func (s *straight) mapped() bool { return s.placed && s.learned.n > 0 }

// fits dice si una frase de esa duración, empezada ahora, acaba antes de la
// siguiente frenada. Sin mapa o sin saber dónde está el coche, sí: habla normal.
func (s *straight) fits(duration, now time.Duration) bool {
	if !s.mapped() || s.speed < walkingMps {
		return true
	}
	length := s.key.length
	around := func(v float64) float64 {
		if v = math.Mod(v, length); v < 0 {
			v += length
		}
		return v
	}
	here := around(s.dist + float64(s.speed*max(now-s.at, 0).Seconds()))
	need := float64(s.speed*duration.Seconds()) + brakeMarginM
	for _, z := range s.learned.zones[:s.learned.n] {
		if around(here-z.from) <= around(z.to-z.from) || around(z.from-here) < need {
			return false
		}
	}
	return true
}
