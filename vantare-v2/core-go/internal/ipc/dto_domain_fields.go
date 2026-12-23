package ipc

import (
	"vantare/core/internal/domain"
	"vantare/core/internal/jsonx"
)

func sessionFromWire(src *SessionDTO) domain.Session {
	var dst domain.Session
	dst.ID = domain.SessionID(src.ID)
	dst.Kind = fromQuality(src.Kind, sessionKindFromWire)
	dst.State = fromQuality(src.State, sessionStateFromWire)
	dst.LapsTotal = fromQuality(src.LapsTotal, unchanged[uint32])
	dst.Timing.StartedAtS = fromQuality(src.StartedAtS, fromWireFloat)
	dst.Timing.FinishedAtS = fromQuality(src.FinishedAtS, fromWireFloat)
	dst.Timing.ScheduledEndS = fromQuality(src.ScheduledEndS, fromWireFloat)
	dst.Timing.StartPhase = fromQuality(src.StartPhase, startPhaseFromWire)
	dst.Timing.DistanceToStartLineM = fromQuality(src.DistanceToStartLineM, fromWireFloat)
	dst.Timing.NextKind = fromQuality(src.NextKind, sessionKindFromWire)
	dst.Timing.NextStartsAtS = fromQuality(src.NextStartsAtS, fromWireFloat)
	dst.ElapsedS = fromQuality(src.ElapsedS, fromWireFloat)
	dst.RemainingS = fromQuality(src.RemainingS, fromWireFloat)
	dst.TrackName = fromQuality(src.TrackName, unchanged[string])
	dst.TrackLengthM = fromQuality(src.TrackLengthM, fromWireFloat)
	dst.LapsRemaining = fromQuality(src.LapsRemaining, unchanged[uint32])
	dst.Weather.AirTemperatureK = fromQuality(src.WeatherAirTemperatureK, fromWireFloat)
	dst.Weather.TrackTemperatureK = fromQuality(src.WeatherTrackTemperatureK, fromWireFloat)
	dst.Weather.WindSpeedMps = fromQuality(src.WeatherWindSpeedMps, fromWireFloat)
	dst.Weather.WindDirectionRad = fromQuality(src.WeatherWindDirectionRad, fromWireFloat)
	dst.Weather.Rain = fromQuality(src.WeatherRain, fromWireFloat)
	dst.Weather.TrackWetness = fromQuality(src.WeatherTrackWetness, fromWireFloat)
	dst.Weather.PressurePa = fromQuality(src.WeatherPressurePa, fromWireFloat)
	return dst
}
func carFromWire(src *CarDTO) domain.Car {
	var dst domain.Car
	dst.ID = domain.CarID(src.ID)
	dst.Number = src.Number
	dst.Vehicle = src.Vehicle
	dst.Driver.ID = domain.DriverID(src.DriverID)
	dst.Driver.Name = src.DriverName
	if src.Class != nil {
		dst.Class = &domain.Class{ID: domain.ClassID(src.Class.ID), Name: src.Class.Name}
	}
	dst.DriverRating = fromQuality(src.DriverRating, driverRatingFromWire)
	dst.SafetyRating = fromQuality(src.SafetyRating, fromWireFloat)
	dst.Position = fromQuality(src.Position, unchanged[uint32])
	dst.ClassPosition = fromQuality(src.ClassPosition, unchanged[uint32])
	dst.GridPosition = fromQuality(src.GridPosition, unchanged[uint32])
	dst.Laps = fromQuality(src.Laps, unchanged[uint32])
	dst.LastLapS = fromQuality(src.LastLapS, fromWireFloat)
	dst.BestLapS = fromQuality(src.BestLapS, fromWireFloat)
	dst.EstimatedLapS = fromQuality(src.EstimatedLapS, fromWireFloat)
	dst.LastSectorsS = fromQualitySlice(src.LastSectorsS, fromWireFloat)
	dst.CurrentSector = fromQuality(src.CurrentSector, unchanged[uint8])
	dst.BestSectorsS = fromQualitySlice(src.BestSectorsS, fromWireFloat)
	dst.CurrentSectorsS = fromQualitySlice(src.CurrentSectorsS, fromWireFloat)
	dst.GapLeader = fromQuality(src.GapLeader, gapFromWire)
	dst.GapAhead = fromQuality(src.GapAhead, gapFromWire)
	dst.GapClassLeader = fromQuality(src.GapClassLeader, gapFromWire)
	dst.GapClassAhead = fromQuality(src.GapClassAhead, gapFromWire)
	dst.RelativeS = fromQuality(src.RelativeS, fromWireFloat)
	dst.RelativeLaps = fromQuality(src.RelativeLaps, unchanged[int32])
	dst.RelativeTrendSPerLap = fromQuality(src.RelativeTrendSPerLap, fromWireFloat)
	dst.LapDistanceM = fromQuality(src.LapDistanceM, fromWireFloat)
	dst.LapElapsedS = fromQuality(src.LapElapsedS, fromWireFloat)
	dst.InPits = fromQuality(src.InPits, unchanged[bool])
	dst.PitStops = fromQuality(src.PitStops, unchanged[uint32])
	dst.TyreCompound = fromQuality(src.TyreCompound, tyreCompoundFromWire)
	dst.Pose = fromQuality(src.Pose, poseFromWire)
	dst.VelocityMps = fromQuality(src.VelocityMps, velocityFromWire)
	dst.PendingPenalties = fromQuality(src.PendingPenalties, unchanged[uint32])
	return dst
}
func playerFromWire(src *PlayerDTO) domain.Player {
	var dst domain.Player
	dst.Car = domain.CarID(src.Car)
	dst.Telemetry.Throttle = fromQuality(src.Throttle, fromWireFloat)
	dst.Telemetry.Brake = fromQuality(src.Brake, fromWireFloat)
	dst.Telemetry.Clutch = fromQuality(src.Clutch, fromWireFloat)
	dst.Telemetry.Steering = fromQuality(src.Steering, fromWireFloat)
	dst.Telemetry.Gear = fromQuality(src.Gear, unchanged[int8])
	dst.Telemetry.SpeedMps = fromQuality(src.SpeedMps, fromWireFloat)
	dst.Telemetry.EngineSpeedRadS = fromQuality(src.EngineSpeedRadS, fromWireFloat)
	dst.Fuel.LevelL = fromQuality(src.FuelLevelL, fromWireFloat)
	dst.Fuel.CapacityL = fromQuality(src.FuelCapacityL, fromWireFloat)
	dst.Fuel.Energy = fromQuality(src.FuelEnergy, fromWireFloat)
	dst.Fuel.PerLapL = fromQuality(src.FuelPerLapL, fromWireFloat)
	dst.Fuel.LapsLeft = fromQuality(src.FuelLapsLeft, fromWireFloat)
	for i, lap := range src.FuelHistory {
		dst.Fuel.History[i] = domain.FuelLap{Lap: lap.Lap, Liters: float64(lap.Liters), Ok: true}
	}
	dst.Fuel.EnergyPerLap = fromQuality(src.FuelEnergyPerLap, fromWireFloat)
	dst.Fuel.LapProjectionL = fromQuality(src.FuelLapProjectionL, fromWireFloat)
	dst.DeltaBestS = fromQuality(src.DeltaBestS, fromWireFloat)
	dst.DeltaOptimalS = fromQuality(src.DeltaOptimalS, fromWireFloat)
	dst.DeltaLeaderS = fromQuality(src.DeltaLeaderS, fromWireFloat)
	dst.LapInvalid = fromQuality(src.LapInvalid, unchanged[bool])
	dst.PitLimiterActive = fromQuality(src.PitLimiterActive, unchanged[bool])
	dst.PitStopStopped = fromQuality(src.PitStopStopped, unchanged[bool])
	dst.PitLossS = fromQuality(src.PitLossS, fromWireFloat)
	dst.PitService.RefuelTargetL = fromQuality(src.PitRefuelTargetL, fromWireFloat)
	dst.PitService.RefuelAddedL = fromQuality(src.PitRefuelAddedL, fromWireFloat)
	dst.PitService.RemainingS = fromQuality(src.PitServiceRemainingS, fromWireFloat)
	dst.PitService.Tyres = fromQuality(src.PitTyres, unchanged[uint8])
	dst.Stint.Laps = fromQuality(src.StintLaps, unchanged[uint32])
	dst.Stint.ElapsedS = fromQuality(src.StintElapsedS, fromWireFloat)
	dst.Damage.Aero = fromQuality(src.DamageAero, fromWireFloat)
	dst.Damage.Body = fromQuality(src.DamageBody, fromWireFloat)
	dst.Damage.Suspension = fromQuality(src.DamageSuspension, fromWireFloat)
	for i, q := range src.DamageTyreWear {
		dst.Damage.TyreWear[i] = fromQuality(q, fromWireFloat)
	}
	return dst
}

func capabilitiesToWire(c domain.Capabilities) CapabilitiesDTO {
	return CapabilitiesDTO{
		SessionClock: wireEnum(c.SessionClock, capabilities),
		Positions:    wireEnum(c.Positions, capabilities),
		LapTimes:     wireEnum(c.LapTimes, capabilities),
		Gaps:         wireEnum(c.Gaps, capabilities),
		PitStatus:    wireEnum(c.PitStatus, capabilities),
		Flags:        wireEnum(c.Flags, capabilities),
		Spatial:      wireEnum(c.Spatial, capabilities),
		DriverInputs: wireEnum(c.DriverInputs, capabilities),
		Powertrain:   wireEnum(c.Powertrain, capabilities),
		Fuel:         wireEnum(c.Fuel, capabilities),
		Delta:        wireEnum(c.Delta, capabilities),
		Sectors:      wireEnum(c.Sectors, capabilities),
		LapProgress:  wireEnum(c.LapProgress, capabilities),
		Weather:      wireEnum(c.Weather, capabilities),
		Damage:       wireEnum(c.Damage, capabilities),
	}
}

func capabilitiesFromWire(c CapabilitiesDTO) domain.Capabilities {
	return domain.Capabilities{
		SessionClock: domainEnum[domain.Capability](c.SessionClock, capabilities),
		Positions:    domainEnum[domain.Capability](c.Positions, capabilities),
		LapTimes:     domainEnum[domain.Capability](c.LapTimes, capabilities),
		Gaps:         domainEnum[domain.Capability](c.Gaps, capabilities),
		PitStatus:    domainEnum[domain.Capability](c.PitStatus, capabilities),
		Flags:        domainEnum[domain.Capability](c.Flags, capabilities),
		Spatial:      domainEnum[domain.Capability](c.Spatial, capabilities),
		DriverInputs: domainEnum[domain.Capability](c.DriverInputs, capabilities),
		Powertrain:   domainEnum[domain.Capability](c.Powertrain, capabilities),
		Fuel:         domainEnum[domain.Capability](c.Fuel, capabilities),
		Delta:        domainEnum[domain.Capability](c.Delta, capabilities),
		Sectors:      domainEnum[domain.Capability](c.Sectors, capabilities),
		LapProgress:  domainEnum[domain.Capability](c.LapProgress, capabilities),
		Weather:      domainEnum[domain.Capability](c.Weather, capabilities),
		Damage:       domainEnum[domain.Capability](c.Damage, capabilities),
	}
}

func fromWireFloat(v jsonx.F64) float64 { return float64(v) }
