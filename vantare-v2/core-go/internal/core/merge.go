package core

import (
	"math"
	"slices"
	"strconv"

	"vantare/core/internal/domain"
)

// Reject es una observación que el núcleo no admite: no se publica y la
// revisión no avanza.
type Reject struct {
	// DuplicateCar es el id repetido: las búsquedas por id serían ambiguas.
	DuplicateCar domain.CarID
}

func (r Reject) Error() string {
	return "coche duplicado: " + strconv.FormatUint(uint64(r.DuplicateCar), 10)
}

// merge valida, sanea, deriva y numera la observación sobre next. No arrastra
// valores de la foto previa: cada observación es el estado completo.
func (c *Core) merge(next *domain.Photo, observation *domain.Observation) error {
	clear(c.seen)
	for i := range observation.State.Cars {
		id := observation.State.Cars[i].ID
		if _, dup := c.seen[id]; dup {
			return Reject{DuplicateCar: id}
		}
		c.seen[id] = struct{}{}
	}
	next.CopyState(&observation.State)
	next.Origin = observation.Origin
	state := &next.State
	sanitize(state)
	paused := state.SourceState == domain.SourceStatePaused
	if !paused {
		c.progress.update(observation.Origin.Source, state)
	}
	c.derive.run(state, &c.progress)
	if !paused {
		c.trackers.derive(observation.Origin.Source, state, &c.progress)
	}
	next.Epoch, next.Sequence = c.epoch, 1
	if c.current.Epoch == c.epoch {
		next.Sequence = c.current.Sequence + 1
	}
	return nil
}

// trackers es la memoria entre fotos de las derivaciones; no es señal publicada.
type trackers struct {
	scope    domain.Scope // fuente, sesión y coche de lo acumulado
	hasScope bool
	fuel     fuelTracker
	energy   fuelTracker
	delta    deltaTracker
	stint    stintTracker
}

func (t *trackers) invalidate() {
	t.fuel.invalidate()
	t.energy.invalidate()
	t.delta.invalidate()
}

func (t *trackers) derive(source domain.Source, state *domain.State, track *progress) {
	player := state.Player
	if player == nil {
		t.invalidate()
		return
	}
	if scope := domain.ScopeOf(source, state); !t.hasScope || t.scope != scope {
		// Fuente, sesión o coche nuevos: nada es comparable.
		t.fuel.reset()
		t.energy.reset()
		t.delta.reset()
		t.stint.reset()
		t.scope, t.hasScope = scope, true
	}
	track.trends(state.Cars, player.Car)
	car := state.PlayerCar()
	if car == nil {
		t.invalidate()
		return
	}
	neutral := neutralized(state)
	t.fuel.derive(player, car, neutral)
	t.energy.deriveEnergy(player, car, neutral)
	t.delta.derive(player, car, state.Session.TrackLengthM)
	deltaReferences(player, car, state.Cars)
	_, driven, ok, _ := track.of(car, state.Session.TrackLengthM)
	line := 0.0
	if own := track.cars[car.ID]; own != nil {
		line = own.line
	}
	t.stint.derive(player, car, &state.Session, option{driven, ok}, line)
}

// sanitize es la frontera de confianza: un NaN, un infinito o un valor
// imposible del simulador se vuelve ausente.
func sanitize(state *domain.State) {
	session := &state.Session
	finite(&session.ElapsedS)
	finite(&session.RemainingS)
	finite(&session.TrackLengthM)
	timing := &session.Timing
	nonNegative(&timing.StartedAtS)
	nonNegative(&timing.FinishedAtS)
	nonNegative(&timing.ScheduledEndS)
	nonNegative(&timing.DistanceToStartLineM)
	nonNegative(&timing.NextStartsAtS)
	weather := &session.Weather
	nonNegative(&weather.AirTemperatureK)
	nonNegative(&weather.TrackTemperatureK)
	nonNegative(&weather.WindSpeedMps)
	nonNegative(&weather.PressurePa)
	keepIf(&weather.WindDirectionRad, func(v float64) bool { return v >= 0 && v < 2*math.Pi })
	fraction(&weather.Rain)
	fraction(&weather.TrackWetness)

	for i := range state.Cars {
		car := &state.Cars[i]
		finite(&car.LastLapS)
		finite(&car.BestLapS)
		keepIf(&car.EstimatedLapS, func(v float64) bool { return isFinite(v) && v > 0 })
		for _, sectors := range [...][]domain.Quality[float64]{car.LastSectorsS, car.BestSectorsS, car.CurrentSectorsS} {
			for j := range sectors {
				finite(&sectors[j])
			}
		}
		keepIf(&car.SafetyRating, func(v float64) bool { return v >= 0 && v <= 100 })
		finite(&car.RelativeTrendSPerLap)
		keepIf(&car.GapLeader, finiteGap)
		keepIf(&car.GapAhead, finiteGap)
		keepIf(&car.GapClassLeader, finiteGap)
		keepIf(&car.GapClassAhead, finiteGap)
		finite(&car.RelativeS)
		wrapDistance(&car.LapDistanceM, session.TrackLengthM)
		nonNegative(&car.LapDistanceM)
		nonNegative(&car.LapElapsedS)
		finite(&car.TrackTimeS)
		keepIf(&car.Pose, func(p domain.Pose) bool { return isFinite(p.XM) && isFinite(p.YM) && isFinite(p.YawRad) })
		keepIf(&car.VelocityMps, func(v [2]float64) bool { return isFinite(v[0]) && isFinite(v[1]) })
	}
	if state.Player != nil {
		sanitizePlayer(state.Player)
	}
}

// wrapDistance lleva a su sitio de la vuelta una distancia que se pasa hasta un
// 1 % por cualquiera de los dos extremos.
func wrapDistance(q *domain.Quality[float64], trackLength domain.Quality[float64]) {
	length, ok := positive(trackLength)
	switch {
	case !ok || q.Level == domain.QualityUnavailable:
	case q.Value < 0 && q.Value >= -0.01*length:
		q.Value += length
	case q.Value > length && q.Value <= 1.01*length:
		q.Value -= length
	}
}

func sanitizePlayer(p *domain.Player) {
	finite(&p.DeltaOptimalS)
	finite(&p.DeltaLeaderS)
	t := &p.Telemetry
	fraction(&t.Throttle)
	fraction(&t.Brake)
	fraction(&t.Clutch)
	nonNegative(&t.SpeedMps)
	nonNegative(&t.EngineSpeedRadS)
	keepIf(&t.Steering, func(v float64) bool { return v >= -1 && v <= 1 })
	f := &p.Fuel
	finite(&f.LevelL)
	finite(&f.CapacityL)
	finite(&f.PerLapL)
	finite(&f.LapsLeft)
	fraction(&f.Energy)
	fraction(&f.EnergyPerLap)
	nonNegative(&f.LapProjectionL)
	nonNegative(&p.PitService.RefuelTargetL)
	nonNegative(&p.PitService.RefuelAddedL)
	nonNegative(&p.PitService.RemainingS)
	keepIf(&p.PitService.Tyres, func(v uint8) bool { return v <= 4 })
	nonNegative(&p.Stint.ElapsedS)
	for i, lap := range f.History {
		if lap.Ok && !(isFinite(lap.Liters) && lap.Liters > 0) {
			f.History[i] = domain.FuelLap{}
		}
	}
	finite(&p.DeltaBestS)
	nonNegative(&p.PitLossS)
	fraction(&p.Damage.Aero)
	fraction(&p.Damage.Body)
	fraction(&p.Damage.Suspension)
	for i := range p.Damage.TyreWear {
		fraction(&p.Damage.TyreWear[i])
	}
	keepIf(&p.Damage.SuspensionWheels, func(v [4]float64) bool {
		return !slices.ContainsFunc(v[:], func(w float64) bool { return !(w >= 0 && w <= 1) })
	})
	nonNegative(&p.Damage.RepairS)
	keepIf(&p.Damage.Zones, func(v [8]uint8) bool { return slices.Max(v[:]) <= 2 })
}

func isFinite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func finiteGap(g domain.Gap) bool { return g.Kind != domain.GapKindTime || isFinite(g.Seconds) }

func finite(q *domain.Quality[float64]) { keepIf(q, isFinite) }
func nonNegative(q *domain.Quality[float64]) {
	keepIf(q, func(v float64) bool { return isFinite(v) && v >= 0 })
}
func fraction(q *domain.Quality[float64]) {
	keepIf(q, func(v float64) bool { return v >= 0 && v <= 1 })
}

func keepIf[T any](q *domain.Quality[T], ok func(T) bool) {
	if q.Level != domain.QualityUnavailable && !ok(q.Value) {
		*q = domain.Quality[T]{}
	}
}
