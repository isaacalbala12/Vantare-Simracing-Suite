package engineer

import (
	"math"
	"slices"
	"time"

	"vantare/core/internal/domain"
)

const (
	// Mismo margen por dispersión que livestrategy/resources.go: cubre una
	// variación de ±5 % con muestras cortas y 0,15 vueltas de colchón.
	practiceLapSpread   = 0.029
	practiceLeastSpread = 0.015
	practiceSpreadLaps  = 8
	practiceCushionLaps = 0.15
	practiceMinLaps     = 2
	// Mismos umbrales de subida que core/fuel.go y livestrategy.
	practiceFuelEpsilon   = 0.05
	practiceEnergyEpsilon = 0.005
	halfTieEps            = 1e-6
)

var lapTargets = [...]int{5, 3, 2, 1}

// safePracticeLaps devuelve las vueltas ENTERAS que caben en level con margen
// de tres desviaciones (igual que livestrategy/resources.go), o -1 sin datos.
func safePracticeLaps(level, mean, sigma float64, count int) int {
	if count < 1 || !finite(level, mean, sigma) || level <= 0 || mean <= 0 {
		return -1
	}
	for n := min(64, int(level/mean)); n >= 1; n-- {
		fn := float64(n)
		if level >= lapResource(fn, mean, sigma, count) {
			return n
		}
	}
	return 0
}

func lapResource(laps, mean, sigma float64, count int) float64 {
	return (laps+practiceCushionLaps)*mean + 3*sigma*math.Sqrt(laps+laps*laps/float64(count))
}

// fuelStats resume Fuel.History con la dispersión y el ajuste reciente de
// livestrategy/resources.go.
func fuelStats(f *domain.Fuel) (mean, sigma float64, count int, ok bool) {
	var sum, sq float64
	var recent [5]float64
	for _, entry := range f.History {
		if entry.Ok && finite(entry.Liters) && entry.Liters > 0 {
			recent[count%len(recent)] = entry.Liters
			count++
			sum, sq = sum+entry.Liters, sq+entry.Liters*entry.Liters
		}
	}
	if count < practiceMinLaps {
		return 0, 0, count, false
	}
	share := practiceLapSpread
	if count >= practiceSpreadLaps {
		share = practiceLeastSpread
	}
	mean = sum / float64(count)
	sigma = max(share*mean, math.Sqrt(max(0, sq/float64(count)-mean*mean)))
	if n := min(count, len(recent)); n >= 3 {
		last := 0.0
		for i := range n {
			last += recent[i]
		}
		mean = max(mean, last/float64(n)-0.9*sigma)
	}
	if rate, okRate := reliable(f.PerLapL); okRate && finite(rate) && rate > mean {
		mean = rate
	}
	return mean, sigma, count, mean > 0
}

func energyUsed(s *domain.Snapshot) bool {
	car := s.State.PlayerCar()
	return s.Origin.Source.Simulator != "acc" && car != nil && car.Class != nil &&
		domain.VirtualEnergy(car.Class.Name) == domain.EnergyUsed
}

// energyRules dice si manda la energía en los avisos de mitad. Con ambos
// consumos conocidos gana el que antes se acaba (empate para combustible); si
// falta alguno, compara energía restante con nivel/capacidad.
func energyRules(s *domain.Snapshot) bool {
	player := s.State.Player
	if player == nil {
		return false
	}
	energy, eOK := reliable(player.Fuel.Energy)
	if !eOK || !finite(energy) || energy <= 0 || energy > 1 {
		return false
	}
	fuel, fOK := reliable(player.Fuel.LevelL)
	capacity, cOK := reliable(player.Fuel.CapacityL)
	if !fOK || !cOK || !finite(fuel, capacity) || capacity <= 0 {
		return true
	}
	fRate, hasF := player.Fuel.PerLapL.Current()
	eRate, hasE := player.Fuel.EnergyPerLap.Current()
	if hasF && hasE && finite(fRate, eRate) && fRate > 0 && eRate > 0 {
		return energy/eRate < fuel/fRate-halfTieEps
	}
	return energy < fuel/capacity-halfTieEps
}

func lapIntent(energy bool, n int) Intent {
	i := slices.Index(lapTargets[:], n)
	if i < 0 {
		return IntentNone
	}
	if energy {
		return EnergyLaps5 + Intent(i)
	}
	return FuelLaps5 + Intent(i)
}

func allClips(can func(Intent) bool, base Intent) bool {
	for i := range lapTargets {
		if can == nil || !can(base+Intent(i)) {
			return false
		}
	}
	return true
}

type practiceFuel struct {
	context                                        subject
	hasContext, inPits, hasPits, silenceFuel       bool
	lap, pendingLap                                uint32
	hasLap, hasFuelLast, hasEnergyLast             bool
	fuelLast, energyLast, energyStart              float64
	lastSaid                                       uint8 // 0 = ninguno; si no, 5, 3, 2 o 1
	pending                                        Intent
	energyStartSet, energyHalfSeen, energyHalfSaid bool
	energyHalfDue                                  bool
	audioFailed                                    map[Intent]bool
}

func (p *practiceFuel) interrupt() {
	p.hasLap, p.hasFuelLast, p.hasEnergyLast = false, false, false
	p.energyHalfSeen, p.energyHalfDue, p.pending = false, false, IntentNone
}

func (p *practiceFuel) resetStint() {
	p.interrupt()
	p.silenceFuel, p.lastSaid, p.energyHalfSaid, p.audioFailed = false, 0, false, nil
}

func (p *practiceFuel) trackRefill(last *float64, has *bool, level float64, valid bool, eps float64) {
	if !valid {
		*has = false
		return
	}
	if *has && level > *last+eps {
		p.lastSaid, p.pending, p.audioFailed = 0, IntentNone, nil
	}
	*last, *has = level, true
}

func (p *practiceFuel) see(s *domain.Snapshot, can func(Intent) bool, enabled bool) {
	p.silenceFuel, p.energyHalfDue = false, false
	player, car := s.State.Player, s.State.PlayerCar()
	if s.State.SourceState != domain.SourceStateLive || player == nil || car == nil {
		p.interrupt()
		return
	}
	if ctx := (subject{s.Epoch, s.State.Session.ID, player.Car}); !p.hasContext || p.context != ctx {
		*p = practiceFuel{context: ctx, hasContext: true}
	}
	kind, hasKind := s.State.Session.Kind.Current()
	practice, race := hasKind && kind.Tag == domain.SessionKindPractice, hasKind && kind.Tag == domain.SessionKindRace
	if !practice && !race {
		p.resetStint()
		return
	}
	inPits, pitsKnown := car.InPits.Current()
	offTrack := s.State.DrivingSituation.OffTrack()
	usesVE := energyUsed(s)
	energy, energyOK := reliable(player.Fuel.Energy)
	energyValid := usesVE && energyOK && finite(energy) && energy > 0 && energy <= 1
	phase, hasPhase := s.State.Session.Timing.StartPhase.Current()
	onGrid := race && hasPhase && phase != domain.StartPhaseRacing
	if !pitsKnown || inPits || offTrack {
		p.resetStint()
		p.inPits, p.hasPits = pitsKnown && inPits, pitsKnown && inPits
		if p.inPits && energyValid {
			p.energyStart, p.energyStartSet = energy, true
		} else if offTrack {
			p.energyStart, p.energyStartSet = 0, false
		}
		return
	}
	if p.hasPits && p.inPits {
		p.resetStint()
		if energyValid && (!p.energyStartSet || energy > p.energyStart) {
			p.energyStart, p.energyStartSet = energy, true
		}
	} else if onGrid && energyValid {
		p.energyStart, p.energyStartSet = energy, true
	}
	p.inPits, p.hasPits = false, true
	p.seeEnergyHalf(s, usesVE, energy, energyValid, onGrid, can, enabled)
	if !practice || !enabled {
		p.hasLap, p.pending = false, IntentNone
		return
	}
	fuel, fuelOK := reliable(player.Fuel.LevelL)
	fuelValid := fuelOK && finite(fuel) && fuel > 0
	p.trackRefill(&p.fuelLast, &p.hasFuelLast, fuel, fuelValid, practiceFuelEpsilon)
	p.trackRefill(&p.energyLast, &p.hasEnergyLast, energy, energyValid, practiceEnergyEpsilon)
	lap, lapKnown := car.Laps.Current()
	if !lapKnown || lap == math.MaxUint32 {
		p.hasLap = false
		return
	}
	crossed := p.hasLap && lap == p.lap+1
	p.lap, p.hasLap = lap, true
	if crossed {
		p.pending = IntentNone
	}
	fMean, fSigma, fCount, hasFuel := fuelStats(&player.Fuel)
	eRate, hasERate := player.Fuel.EnergyPerLap.Current()
	hasEnergy := energyValid && hasERate && finite(eRate) && eRate > 0
	// En coches con energía virtual sin nivel o consumo conocidos no se dicen
	// vueltas (ni de combustible) y los litros siguen como hoy.
	if !hasFuel || usesVE && !hasEnergy {
		p.pending = IntentNone
		return
	}
	fuelClips, energyClips := allClips(can, FuelLaps5), allClips(can, EnergyLaps5)
	p.silenceFuel = fuelClips && (!usesVE || energyClips)
	if !crossed || !fuelValid {
		return
	}
	fuelSafe, energySafe := safePracticeLaps(fuel, fMean, fSigma, fCount), -1
	if usesVE {
		energySafe = safePracticeLaps(energy, eRate, practiceLapSpread*eRate, fCount)
	}
	limitEnergy := usesVE && (energySafe < fuelSafe || energySafe == fuelSafe && energy/eRate < fuel/fMean)
	n := fuelSafe
	if limitEnergy {
		n = energySafe
	}
	if limitEnergy && !energyClips || !limitEnergy && !fuelClips {
		return
	}
	if intent := lapIntent(limitEnergy, n); intent != IntentNone && (p.lastSaid == 0 || uint8(n) < p.lastSaid) && !p.audioFailed[intent] && can(intent) {
		p.pending, p.pendingLap = intent, lap
	}
}

func (p *practiceFuel) seeEnergyHalf(s *domain.Snapshot, usesVE bool, energy float64, valid, onGrid bool, can func(Intent) bool, enabled bool) {
	if !usesVE {
		p.energyStartSet, p.energyHalfSeen, p.energyHalfSaid = false, false, false
		return
	}
	if !enabled || can == nil || !can(EnergyHalf) || onGrid {
		return
	}
	half := 0.5
	if p.energyStartSet && p.energyStart > 0 {
		half = p.energyStart / 2
	}
	if !valid {
		p.energyHalfSeen = false
		return
	}
	if energy > half+practiceEnergyEpsilon {
		p.energyHalfSaid = false
	}
	if energy > half {
		p.energyHalfSeen = true
		return
	}
	if p.energyHalfSeen && !p.energyHalfSaid && !p.audioFailed[EnergyHalf] && energyRules(s) {
		p.energyHalfDue = true
	}
}

func (p *practiceFuel) silenceHalf(s *domain.Snapshot, can func(Intent) bool, enabled bool) bool {
	return enabled && can != nil && can(EnergyHalf) && energyUsed(s) && energyRules(s)
}

func (p *practiceFuel) silenceLitre(intent Intent) bool {
	return p.silenceFuel && (intent == FuelOne || intent == FuelTwo)
}

func (p *practiceFuel) messages(s *domain.Snapshot, now time.Duration, locale Locale, can func(Intent) bool) (out []Message) {
	if p.pending != IntentNone && can(p.pending) {
		if m, ok := newMessage(p.pending, locale, s, now); ok {
			m.stopLap = p.pendingLap
			out = append(out, m)
		}
	}
	if p.energyHalfDue && can(EnergyHalf) {
		if m, ok := newMessage(EnergyHalf, locale, s, now); ok {
			out = append(out, m)
		}
	}
	return out
}

func (p *practiceFuel) holds(m Message, s *domain.Snapshot) bool {
	if m.Intent == EnergyHalf {
		return p.energyHalfDue && energyRules(s)
	}
	return p.pending == m.Intent && m.stopLap == p.pendingLap
}

func (p *practiceFuel) started(m *Message) {
	if m.Intent == EnergyHalf {
		p.energyHalfSaid, p.energyHalfDue = true, false
		return
	}
	var n uint8
	if m.Intent >= FuelLaps5 && m.Intent <= FuelLaps1 {
		n = uint8(lapTargets[m.Intent-FuelLaps5])
	} else if m.Intent >= EnergyLaps5 && m.Intent <= EnergyLaps1 {
		n = uint8(lapTargets[m.Intent-EnergyLaps5])
	}
	if n > 0 {
		p.lastSaid = n
		if p.pending == m.Intent {
			p.pending = IntentNone
		}
	}
}

func (p *practiceFuel) markAudioFailed(intent Intent) {
	if p.audioFailed == nil {
		p.audioFailed = map[Intent]bool{}
	}
	p.audioFailed[intent] = true
	if intent == EnergyHalf {
		p.energyHalfDue = false
	} else if p.pending == intent {
		p.pending = IntentNone
	}
}
