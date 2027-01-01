package engineer

import "vantare/core/internal/domain"

type pitResource uint8

const (
	noResource pitResource = iota
	pitFuel
	pitEnergy
)

// El núcleo ya usa 0,05 L para detectar carga. El simulador de LMU
// ensaya hasta 0,002 de oscilación de energía; en ACC el nivel llega en float32.
const fuelRefillMargin = 0.05
const energyRefillMargin = 0.002

type pitRefuel struct {
	in       bool
	resource pitResource
	low      float64
	fuelLow  float64
	exit     uint64
	inside   uint64
}

func refuelRace(s *domain.Snapshot, car *domain.Car) bool {
	session := &s.State.Session
	kind, race := session.Kind.Current()
	phase, phased := session.Timing.StartPhase.Current()
	state, running := session.State.Current()
	return car != nil && s.State.SourceState == domain.SourceStateLive && !s.State.DrivingSituation.OffTrack() &&
		race && kind.Tag == domain.SessionKindRace && (!phased || phase == domain.StartPhaseRacing) &&
		(!running || state == domain.SessionStateRunning) && !car.Done &&
		!hasFlag(s, domain.FlagKindRed) && !hasFlag(s, domain.FlagKindCheckered)
}

func (p *pitRefuel) see(s *domain.Snapshot) {
	car := s.State.PlayerCar()
	if !refuelRace(s, car) {
		*p = pitRefuel{}
		return
	}
	in, known := car.InPits.Current()
	if !known {
		*p = pitRefuel{}
		return
	}
	player := s.State.Player
	penalties, _ := car.PendingPenalties.LastKnown()
	penalized := penalties > 0 || hasFlag(s, domain.FlagKindBlack)
	if !in && !p.in {
		p.resource = noResource
		if !penalized {
			p.resource = resourceToRefill(s, car)
		}
		p.low, _ = refillLevel(player, p.resource)
		p.fuelLow, _ = refillLevel(player, pitFuel)
		return
	}
	if in {
		p.exit = 0
		p.inside = s.Sequence
		// El tipo de sanción no viaja. Una pendiente o una bandera negra
		// en la entrada bastan para callar durante todo el paso.
		if penalized {
			p.resource = noResource
		}
	}
	if p.resource != noResource {
		level, ok := refillLevel(player, p.resource)
		added, _ := player.PitService.RefuelAddedL.Current()
		margin := fuelRefillMargin
		if p.resource == pitEnergy {
			margin = energyRefillMargin
		}
		fuel, fuelOK := refillLevel(player, pitFuel)
		fueled := added > 0 || p.fuelLow > 0 && fuelOK && fuel-p.fuelLow > fuelRefillMargin
		if !ok || p.low == 0 || level-p.low > margin || fueled {
			p.resource = noResource
		} else {
			p.low = min(p.low, level)
			if fuelOK {
				p.fuelLow = fuel
			}
		}
	}
	if !in && p.resource != noResource {
		p.exit = s.Sequence
	}
	p.in = in
}

func refillLevel(player *domain.Player, resource pitResource) (float64, bool) {
	q := player.Fuel.LevelL
	if resource == pitEnergy {
		q = player.Fuel.Energy
	}
	level, ok := q.Current()
	if !ok || !finite(level) || level <= 0 || resource == pitEnergy && level > 1 {
		return 0, false
	}
	return level, true
}

func resourceToRefill(s *domain.Snapshot, car *domain.Car) pitResource {
	a, ok := s.State.Player.Strategy.Current()
	if !ok || a.Verdict != domain.VerdictStop || (a.LastStopLap == 0 && a.Alert != domain.StrategyAlertNow) {
		return noResource
	}
	switch a.Reason {
	case domain.StrategyEnergy:
		return pitEnergy
	case domain.StrategyFuel:
		return pitFuel
	}
	if s.Origin.Source.Simulator == "acc" || car.Class != nil && domain.VirtualEnergy(car.Class.Name) == domain.EnergyUnused {
		return pitFuel
	}
	return noResource
}
