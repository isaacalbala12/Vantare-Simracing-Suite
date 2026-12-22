package ipc

import (
	"vantare/core/internal/domain"
	"vantare/core/internal/jsonx"
)

func sessionToWire(src *domain.Session, delivered Demand) SessionDTO {
	var dst SessionDTO
	dst.ID = uint64(src.ID)
	if delivered.Contains(SessionInfo) {
		dst.Kind = toQuality(src.Kind, sessionKindToWire)
		dst.State = toQuality(src.State, sessionStateToWire)
		dst.LapsTotal = toQuality(src.LapsTotal, unchanged[uint32])
		dst.StartedAtS = toQuality(src.Timing.StartedAtS, toWireFloat)
		dst.FinishedAtS = toQuality(src.Timing.FinishedAtS, toWireFloat)
		dst.ScheduledEndS = toQuality(src.Timing.ScheduledEndS, toWireFloat)
		dst.StartPhase = toQuality(src.Timing.StartPhase, startPhaseToWire)
		dst.DistanceToStartLineM = toQuality(src.Timing.DistanceToStartLineM, toWireFloat)
		dst.NextKind = toQuality(src.Timing.NextKind, sessionKindToWire)
		dst.NextStartsAtS = toQuality(src.Timing.NextStartsAtS, toWireFloat)
	}
	if delivered.Contains(SessionClock) {
		dst.ElapsedS = toQuality(src.ElapsedS, toWireFloat)
		dst.RemainingS = toQuality(src.RemainingS, toWireFloat)
	}
	if delivered.Contains(TrackName) {
		dst.TrackName = toQuality(src.TrackName, unchanged[string])
	}
	if delivered.Contains(TrackLength) {
		dst.TrackLengthM = toQuality(src.TrackLengthM, toWireFloat)
	}
	if delivered.Contains(LapsRemaining) {
		dst.LapsRemaining = toQuality(src.LapsRemaining, unchanged[uint32])
	}
	if delivered.Contains(Weather) {
		dst.WeatherAirTemperatureK = toQuality(src.Weather.AirTemperatureK, toWireFloat)
		dst.WeatherTrackTemperatureK = toQuality(src.Weather.TrackTemperatureK, toWireFloat)
		dst.WeatherWindSpeedMps = toQuality(src.Weather.WindSpeedMps, toWireFloat)
		dst.WeatherWindDirectionRad = toQuality(src.Weather.WindDirectionRad, toWireFloat)
		dst.WeatherRain = toQuality(src.Weather.Rain, toWireFloat)
		dst.WeatherTrackWetness = toQuality(src.Weather.TrackWetness, toWireFloat)
		dst.WeatherPressurePa = toQuality(src.Weather.PressurePa, toWireFloat)
	}
	return dst
}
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
func carToWire(src *domain.Car, delivered Demand) CarDTO {
	var dst CarDTO
	dst.ID = uint32(src.ID)
	if delivered.Contains(Cars) {
		dst.Number = src.Number
		dst.Vehicle = src.Vehicle
		dst.DriverID = uint32(src.Driver.ID)
		dst.DriverName = src.Driver.Name
		if src.Class != nil {
			dst.Class = &CarClassDTO{uint32(src.Class.ID), src.Class.Name}
		}
		if src.DriverRating.Level != domain.QualityUnavailable {
			dst.DriverRating = toQuality(src.DriverRating, driverRatingToWire)
		}
		if src.SafetyRating.Level != domain.QualityUnavailable {
			dst.SafetyRating = toQuality(src.SafetyRating, toWireFloat)
		}
	}
	if delivered.Contains(Positions) {
		dst.Position = toQuality(src.Position, unchanged[uint32])
		dst.ClassPosition = toQuality(src.ClassPosition, unchanged[uint32])
		if src.GridPosition.Level != domain.QualityUnavailable {
			dst.GridPosition = toQuality(src.GridPosition, unchanged[uint32])
		}
	}
	if delivered.Contains(LapCount) {
		dst.Laps = toQuality(src.Laps, unchanged[uint32])
	}
	if delivered.Contains(LapTimes) {
		dst.LastLapS = toQuality(src.LastLapS, toWireFloat)
		dst.BestLapS = toQuality(src.BestLapS, toWireFloat)
		dst.EstimatedLapS = toQuality(src.EstimatedLapS, toWireFloat)
	}
	if delivered.Contains(Sectors) {
		dst.LastSectorsS = toQualitySlice(src.LastSectorsS, toWireFloat)
		dst.CurrentSector = toQuality(src.CurrentSector, unchanged[uint8])
		dst.BestSectorsS = toQualitySlice(src.BestSectorsS, toWireFloat)
		dst.CurrentSectorsS = toQualitySlice(src.CurrentSectorsS, toWireFloat)
	}
	if delivered.Contains(Gaps) {
		dst.GapLeader = toQuality(src.GapLeader, gapToWire)
		dst.GapAhead = toQuality(src.GapAhead, gapToWire)
	}
	if delivered.Contains(ClassGaps) {
		dst.GapClassLeader = toQuality(src.GapClassLeader, gapToWire)
		dst.GapClassAhead = toQuality(src.GapClassAhead, gapToWire)
	}
	if delivered.Contains(Relative) {
		dst.RelativeS = toQuality(src.RelativeS, toWireFloat)
		dst.RelativeLaps = toQuality(src.RelativeLaps, unchanged[int32])
		if src.RelativeTrendSPerLap.Level != domain.QualityUnavailable {
			dst.RelativeTrendSPerLap = toQuality(src.RelativeTrendSPerLap, toWireFloat)
		}
	}
	if delivered.Contains(LapProgress) {
		dst.LapDistanceM = toQuality(src.LapDistanceM, toWireFloat)
		dst.LapElapsedS = toQuality(src.LapElapsedS, toWireFloat)
	}
	if delivered.Contains(PitStatus) {
		dst.InPits = toQuality(src.InPits, unchanged[bool])
		if src.PitStops.Level != domain.QualityUnavailable {
			dst.PitStops = toQuality(src.PitStops, unchanged[uint32])
		}
		if src.TyreCompound.Level != domain.QualityUnavailable {
			dst.TyreCompound = toQuality(src.TyreCompound, tyreCompoundToWire)
		}
	}
	if delivered.Contains(Spatial) {
		dst.Pose = toQuality(src.Pose, poseToWire)
	}
	if delivered.Contains(Velocity) {
		dst.VelocityMps = toQuality(src.VelocityMps, velocityToWire)
	}
	if delivered.Contains(Penalties) {
		dst.PendingPenalties = toQuality(src.PendingPenalties, unchanged[uint32])
	}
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
func playerToWire(src *domain.Player, delivered Demand) PlayerDTO {
	var dst PlayerDTO
	dst.Car = uint32(src.Car)
	if delivered.Contains(Pedals) {
		dst.Throttle = toQuality(src.Telemetry.Throttle, toWireFloat)
		dst.Brake = toQuality(src.Telemetry.Brake, toWireFloat)
	}
	if delivered.Contains(Clutch) {
		dst.Clutch = toQuality(src.Telemetry.Clutch, toWireFloat)
	}
	if delivered.Contains(Steering) {
		dst.Steering = toQuality(src.Telemetry.Steering, toWireFloat)
	}
	if delivered.Contains(Powertrain) {
		dst.Gear = toQuality(src.Telemetry.Gear, unchanged[int8])
		dst.SpeedMps = toQuality(src.Telemetry.SpeedMps, toWireFloat)
		dst.EngineSpeedRadS = toQuality(src.Telemetry.EngineSpeedRadS, toWireFloat)
	}
	if delivered.Contains(FuelLevel) {
		dst.FuelLevelL = toQuality(src.Fuel.LevelL, toWireFloat)
		dst.FuelCapacityL = toQuality(src.Fuel.CapacityL, toWireFloat)
		if src.Fuel.Energy.Level != domain.QualityUnavailable {
			dst.FuelEnergy = toQuality(src.Fuel.Energy, toWireFloat)
		}
	}
	if delivered.Contains(FuelEstimate) {
		dst.FuelPerLapL = toQuality(src.Fuel.PerLapL, toWireFloat)
		dst.FuelLapsLeft = toQuality(src.Fuel.LapsLeft, toWireFloat)
		for _, lap := range src.Fuel.History {
			if lap.Ok {
				dst.FuelHistory = append(dst.FuelHistory, FuelLapDTO{lap.Lap, jsonx.F64(lap.Liters)})
			}
		}
		if src.Fuel.EnergyPerLap.Level != domain.QualityUnavailable {
			dst.FuelEnergyPerLap = toQuality(src.Fuel.EnergyPerLap, toWireFloat)
		}
		if src.Fuel.LapProjectionL.Level != domain.QualityUnavailable {
			dst.FuelLapProjectionL = toQuality(src.Fuel.LapProjectionL, toWireFloat)
		}
	}
	if delivered.Contains(Delta) {
		dst.DeltaBestS = toQuality(src.DeltaBestS, toWireFloat)
		if src.DeltaOptimalS.Level != domain.QualityUnavailable {
			dst.DeltaOptimalS = toQuality(src.DeltaOptimalS, toWireFloat)
		}
		if src.DeltaLeaderS.Level != domain.QualityUnavailable {
			dst.DeltaLeaderS = toQuality(src.DeltaLeaderS, toWireFloat)
		}
		if src.LapInvalid.Level != domain.QualityUnavailable {
			dst.LapInvalid = toQuality(src.LapInvalid, unchanged[bool])
		}
	}
	if delivered.Contains(PitStatus) {
		dst.PitLimiterActive = toQuality(src.PitLimiterActive, unchanged[bool])
		dst.PitStopStopped = toQuality(src.PitStopStopped, unchanged[bool])
		if src.PitLossS.Level != domain.QualityUnavailable {
			dst.PitLossS = toQuality(src.PitLossS, toWireFloat)
		}
		if src.PitService.RefuelTargetL.Level != domain.QualityUnavailable {
			dst.PitRefuelTargetL = toQuality(src.PitService.RefuelTargetL, toWireFloat)
		}
		if src.PitService.RefuelAddedL.Level != domain.QualityUnavailable {
			dst.PitRefuelAddedL = toQuality(src.PitService.RefuelAddedL, toWireFloat)
		}
		if src.PitService.RemainingS.Level != domain.QualityUnavailable {
			dst.PitServiceRemainingS = toQuality(src.PitService.RemainingS, toWireFloat)
		}
		if src.PitService.Tyres.Level != domain.QualityUnavailable {
			dst.PitTyres = toQuality(src.PitService.Tyres, unchanged[uint8])
		}
		if src.Stint.Laps.Level != domain.QualityUnavailable {
			dst.StintLaps = toQuality(src.Stint.Laps, unchanged[uint32])
		}
		if src.Stint.ElapsedS.Level != domain.QualityUnavailable {
			dst.StintElapsedS = toQuality(src.Stint.ElapsedS, toWireFloat)
		}
	}
	if delivered.Contains(Damage) {
		dst.DamageAero = toQuality(src.Damage.Aero, toWireFloat)
		dst.DamageBody = toQuality(src.Damage.Body, toWireFloat)
		dst.DamageSuspension = toQuality(src.Damage.Suspension, toWireFloat)
		for i, q := range src.Damage.TyreWear {
			dst.DamageTyreWear[i] = toQuality(q, toWireFloat)
		}
	}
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

func toWireFloat(v float64) jsonx.F64   { return jsonx.F64(v) }
func fromWireFloat(v jsonx.F64) float64 { return float64(v) }
