package domain

// Degrade pasa lo actual a obsoleto: los valores siguen ahí. Modifica s en el
// sitio, así que se llama sobre una copia (Clone). degrade_test.go falla si se
// añade una señal al modelo y no se degrada aquí.
func Degrade(s *State) {
	s.DrivingSituation = DrivingSituationUnknown
	c := &s.Capabilities
	for _, p := range [...]*Capability{
		&c.SessionClock, &c.Positions, &c.LapTimes, &c.Gaps, &c.PitStatus, &c.Flags,
		&c.Spatial, &c.DriverInputs, &c.Powertrain, &c.Fuel, &c.Delta, &c.Sectors,
		&c.LapProgress, &c.Weather, &c.Damage,
	} {
		if *p == CapabilityFresh {
			*p = CapabilityWithData
		}
	}
	se := &s.Session
	se.GamePhase = 0
	stale(&se.Kind)
	stale(&se.State)
	stale(&se.ElapsedS)
	stale(&se.RemainingS)
	stale(&se.TrackName)
	stale(&se.LapsRemaining)
	stale(&se.LapsTotal)
	stale(&se.TrackLengthM)
	t := &se.Timing
	stale(&t.StartedAtS)
	stale(&t.FinishedAtS)
	stale(&t.ScheduledEndS)
	stale(&t.StartPhase)
	stale(&t.DistanceToStartLineM)
	stale(&t.NextKind)
	stale(&t.NextStartsAtS)
	w := &se.Weather
	stale(&w.AirTemperatureK)
	stale(&w.TrackTemperatureK)
	stale(&w.WindSpeedMps)
	stale(&w.WindDirectionRad)
	stale(&w.Rain)
	stale(&w.TrackWetness)
	stale(&w.PressurePa)
	stale(&s.Flags)
	for i := range s.Cars {
		degradeCar(&s.Cars[i])
	}
	if s.Player != nil {
		degradePlayer(s.Player)
	}
}

func degradeCar(c *Car) {
	stale(&c.Position)
	stale(&c.ClassPosition)
	stale(&c.Laps)
	stale(&c.LastLapS)
	stale(&c.BestLapS)
	stale(&c.EstimatedLapS)
	staleAll(c.LastSectorsS)
	stale(&c.GapLeader)
	stale(&c.GapAhead)
	stale(&c.GapClassLeader)
	stale(&c.GapClassAhead)
	stale(&c.RelativeS)
	stale(&c.RelativeLaps)
	stale(&c.LapDistanceM)
	stale(&c.LapElapsedS)
	stale(&c.TrackTimeS)
	stale(&c.CurrentSector)
	stale(&c.InPits)
	stale(&c.Pose)
	stale(&c.VelocityMps)
	stale(&c.PendingPenalties)
	stale(&c.GridPosition)
	stale(&c.PitStops)
	stale(&c.TyreCompound)
	staleAll(c.BestSectorsS)
	staleAll(c.CurrentSectorsS)
	stale(&c.DriverRating)
	stale(&c.SafetyRating)
	stale(&c.RelativeTrendSPerLap)
}

func degradePlayer(p *Player) {
	t := &p.Telemetry
	stale(&t.Throttle)
	stale(&t.Brake)
	stale(&t.Clutch)
	stale(&t.Steering)
	stale(&t.Gear)
	stale(&t.SpeedMps)
	stale(&t.EngineSpeedRadS)
	f := &p.Fuel
	stale(&f.LevelL)
	stale(&f.CapacityL)
	stale(&f.PerLapL)
	stale(&f.LapsLeft)
	stale(&f.Energy)
	stale(&f.EnergyPerLap)
	stale(&f.LapProjectionL)
	ps := &p.PitService
	stale(&ps.RefuelTargetL)
	stale(&ps.RefuelAddedL)
	stale(&ps.RemainingS)
	stale(&ps.Tyres)
	stale(&p.Stint.Laps)
	stale(&p.Stint.ElapsedS)
	d := &p.Damage
	stale(&d.Aero)
	stale(&d.Body)
	stale(&d.Suspension)
	staleAll(d.TyreWear[:])
	stale(&d.SuspensionWheels)
	stale(&d.Zones)
	stale(&d.PartDetached)
	stale(&d.WheelsDetached)
	stale(&d.RepairS)
	stale(&d.VehicleFile)
	stale(&p.DeltaBestS)
	stale(&p.PitLimiterActive)
	stale(&p.PitStopStopped)
	stale(&p.PitLossS)
	stale(&p.DeltaOptimalS)
	stale(&p.DeltaLeaderS)
	stale(&p.LapInvalid)
	stale(&p.Strategy)
}

func stale[T any](q *Quality[T]) {
	if q.Level == QualityReliable || q.Level == QualityEstimated {
		q.Level = QualityStale
	}
}

func staleAll(qs []Quality[float64]) {
	for i := range qs {
		stale(&qs[i])
	}
}
