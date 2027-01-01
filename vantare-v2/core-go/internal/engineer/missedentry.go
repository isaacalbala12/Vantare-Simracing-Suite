package engineer

import (
	"math"
	"time"

	"vantare/core/internal/domain"
)

// La última posición observada en boxes cubre el error de aprendizaje.
// Medio segundo adicional en pista deja llegar el indicador de boxes.
const missedEntryDelay = 500 * time.Millisecond

// Desviaciones favorables antes de asegurar que no llegas a otra vuelta.
// Medido con 30 semillas por caso (720 carreras + 360 cortas): menor K con 0 falsos.
const missedEntryFavorableK = 2.0

type missedEntryWatch struct {
	lap, heardLap, followLap uint32
	at, pastSince            time.Duration
	sample                   pitSample
	entry                    entryRange
	tracking                 bool
	past, ready              bool
	follow                   Intent
	followUntil              time.Duration
}

func (m *missedEntryWatch) resetCrossing() {
	m.lap, m.tracking, m.past, m.ready = 0, false, false, false
}

func (w *stopWatch) seeMissedEntry(s *domain.Snapshot, now time.Duration, length float64, entry entryRange) {
	m := &w.missed
	m.ready, m.follow = false, IntentNone
	car := s.State.PlayerCar()
	if !refuelRace(s, car) || entry.to == 0 {
		m.resetCrossing()
		return
	}
	pits, pitKnown := car.InPits.Current()
	distance, located := pitDistance(car, length)
	speed, moving := s.State.Player.Telemetry.SpeedMps.Current()
	if !pitKnown || pits || !located || !moving || !finite(speed) || speed < 5 || speed > 120 {
		m.resetCrossing()
		return
	}
	latestEntry := entry.to + pitEntrySlackM
	if completed, ok := car.Laps.Current(); ok && now < m.followUntil {
		remaining := float64(int64(m.followLap)-int64(completed))*length + latestEntry - distance
		if remaining > 0 && remaining <= length {
			m.follow = missedEntryResource(s, remaining/length)
		}
	}
	if !w.ready || w.last != w.lap || m.heardLap == w.lap {
		m.resetCrossing()
		return
	}
	if s.Origin.ReceivedAt > 0 {
		now = s.Origin.ReceivedAt
	}
	next := pitSample{distance: distance, speed: speed, pose: car.Pose}
	dt := (now - m.at).Seconds()
	_, step := m.sample.step(next, dt, length)
	if !m.tracking || m.lap != w.lap || m.entry != entry || dt <= 0 ||
		dt > missedEntryDelay.Seconds() || !step || distance < m.sample.distance {
		m.resetCrossing()
		// Hace falta haber visto esta misma orden antes de la entrada.
		m.tracking = distance <= entry.from
	}
	m.lap, m.at, m.sample, m.entry = w.lap, now, next, entry
	if !m.tracking || distance <= latestEntry {
		m.past = false
		return
	}
	if !m.past {
		m.past, m.pastSince = true, now
	}
	m.ready = now-m.pastSince >= missedEntryDelay && (w.first || w.second)
}

func missedEntryResource(s *domain.Snapshot, laps float64) Intent {
	f := &s.State.Player.Fuel
	level, hasLevel := reliable(f.LevelL)
	mean, sigma, count, hasFuel := fuelStats(f)
	if !hasLevel || !hasFuel || !finite(level) || level < 0 {
		return IntentNone
	}
	enough := level >= lapResource(laps, mean, sigma, count)
	short := level < favorableLapResource(laps, mean, sigma, count)
	if energyUsed(s) {
		energy, hasEnergy := reliable(f.Energy)
		rate, hasRate := f.EnergyPerLap.Current()
		if !hasEnergy || !hasRate || !finite(energy, rate) || energy < 0 || energy > 1 || rate <= 0 {
			return IntentNone
		}
		eSigma := practiceLapSpread * rate
		enough = enough && energy >= lapResource(laps, rate, eSigma, count)
		short = short || energy < favorableLapResource(laps, rate, eSigma, count)
	}
	if enough {
		return MissedEntryOneMoreLap
	}
	if short {
		return MissedEntryNotEnough
	}
	return IntentNone
}

func favorableLapResource(laps, mean, sigma float64, count int) float64 {
	return laps*mean - missedEntryFavorableK*sigma*math.Sqrt(laps+laps*laps/float64(count))
}

func (w *stopWatch) missedFollowup(now time.Duration) Intent {
	m := &w.missed
	if now < m.followUntil && m.heardLap == m.followLap {
		return m.follow
	}
	return IntentNone
}

// El segundo clip solo entra en cola cuando el piloto ha oído el primero.
func (r *Radio) queueMissedEntryFollowup(now time.Duration) {
	m := r.sounding
	follow := r.stop.missedFollowup(now)
	if r.activeDelivery == 0 || m.Intent != MissedEntry || follow == IntentNone || !r.can(follow) {
		return
	}
	r.queue.submit(Message{
		Intent: follow, Locale: m.Locale, subject: m.subject, Sequence: m.Sequence,
		CreatedAt: now, ExpiresAt: now + follow.TTL(), stopLap: m.stopLap,
	})
}
