package ipc

// El codificador del DTO es el oráculo de las pruebas: el producto escribe la
// foto directamente desde el dominio (photo.go).

import (
	"strconv"

	"vantare/core/internal/domain"
	"vantare/core/internal/jsonx"
)

func (v SessionKindDTO) MarshalJSON() ([]byte, error) { return marshalExternal(v) }
func (v FlagKindDTO) MarshalJSON() ([]byte, error)    { return marshalExternal(v) }
func (v FlagScopeDTO) MarshalJSON() ([]byte, error)   { return marshalExternal(v) }
func (v GapDTO) MarshalJSON() ([]byte, error)         { return marshalExternal(v) }
func toQuality[T, U any](q domain.Quality[T], f func(T) U) WireQuality[U] {
	if q.Level == domain.QualityUnavailable {
		return WireQuality[U]{Tag: QualityUnavailable}
	}
	return WireQuality[U]{Tag: QualityTag(q.Level) + 1, Value: f(q.Value)}
}
func toQualitySlice[T, U any](src []domain.Quality[T], f func(T) U) []WireQuality[U] {
	if len(src) == 0 {
		return nil
	}
	out := make([]WireQuality[U], len(src))
	for i, q := range src {
		out[i] = toQuality(q, f)
	}
	return out
}
func sessionStateToWire(v domain.SessionState) SessionStateDTO { return wireEnum(v, sessionStates) }
func startPhaseToWire(v domain.StartPhase) StartPhaseDTO       { return wireEnum(v, startPhases) }
func driverRatingToWire(v domain.DriverRating) DriverRatingDTO { return wireEnum(v, ratings) }
func tyreCompoundToWire(v domain.TyreCompound) TyreCompoundDTO { return wireEnum(v, compounds) }
func poseToWire(v domain.Pose) PoseDTO {
	return PoseDTO{jsonx.F64(v.XM), jsonx.F64(v.YM), jsonx.F64(v.YawRad)}
}
func velocityToWire(v [2]float64) [2]jsonx.F64 { return [2]jsonx.F64{jsonx.F64(v[0]), jsonx.F64(v[1])} }
func gapToWire(v domain.Gap) GapDTO {
	if v.Kind == domain.GapKindLaps {
		return GapDTO{Laps: &GapDTOLaps{v.Count}}
	}
	return GapDTO{Time: &GapDTOTime{jsonx.F64(v.Seconds)}}
}
func sessionKindToWire(v domain.SessionKind) SessionKindDTO {
	switch v.Tag {
	case domain.SessionKindQualifying:
		return SessionKindDTO{Qualifying: unitVariant}
	case domain.SessionKindRace:
		return SessionKindDTO{Race: unitVariant}
	case domain.SessionKindOther:
		return SessionKindDTO{Other: pointer(v.Other)}
	default:
		return SessionKindDTO{Practice: unitVariant}
	}
}
func flagsToWire(flags []domain.Flag) []FlagDTO {
	result := make([]FlagDTO, len(flags))
	for i, f := range flags {
		if int(f.Kind.Tag) < len(flagKinds) {
			result[i].Kind = flagKinds[f.Kind.Tag]
		} else {
			result[i].Kind.Other = pointer(f.Kind.Other)
		}
		switch f.Scope.Tag {
		case domain.FlagScopeSector:
			result[i].Scope.Sector = pointer(f.Scope.Sector)
		case domain.FlagScopeCar:
			result[i].Scope.Car = pointer(uint32(f.Scope.Car))
		default:
			result[i].Scope.Session = unitVariant
		}
	}
	return result
}
func SnapshotToDTO(s *domain.Snapshot, delivered Demand) SnapshotDTO {
	origin := OriginDTO{Simulator: s.Origin.Source.Simulator, Kind: wireEnum(s.Origin.Source.Kind, sourceKinds), ReceivedAt: durationToWire(s.Origin.ReceivedAt)}
	if origin.Simulator == "" {
		origin.Simulator = domain.UnknownSimulator
	}
	if s.Origin.HasSourceTime {
		origin.SourceTime = pointer(durationToWire(s.Origin.SourceTime))
	}
	state := StateDTO{
		SourceState:      wireEnum(s.State.SourceState, sourceStates),
		DrivingSituation: wireEnum(s.State.DrivingSituation, situations),
		Capabilities:     capabilitiesToWire(s.State.Capabilities),
		Session:          sessionToWire(&s.State.Session, delivered),
	}
	if delivered.Contains(Flags) {
		state.Flags = toQuality(s.State.Flags, flagsToWire)
	}
	if delivered.carData() && len(s.State.Cars) > 0 {
		state.Cars = make([]CarDTO, len(s.State.Cars))
		for i := range s.State.Cars {
			state.Cars[i] = carToWire(&s.State.Cars[i], delivered)
		}
	}
	if delivered.playerData() && s.State.Player != nil {
		state.Player = pointer(playerToWire(s.State.Player, delivered))
	}
	return SnapshotDTO{Version: DTOVersion, Epoch: s.Epoch, Sequence: s.Sequence, Origin: origin, State: state}
}
func (q WireQuality[T]) MarshalJSON() ([]byte, error) {
	if q.Tag > QualityStale {
		return nil, protocol("calidad desconocida")
	}
	if q.Tag < QualityReliable {
		return strconv.AppendQuote(nil, qualityNames[q.Tag]), nil
	}
	switch value := any(q.Value).(type) {
	case jsonx.F64:
		return append(jsonx.AppendFloat(append([]byte{'{'}, strconv.Quote(qualityNames[q.Tag])+":"...), float64(value), 64), '}'), nil
	default:
		body, err := jsonx.Marshal(q.Value)
		if err != nil {
			return nil, err
		}
		return append(append(append([]byte{'{'}, strconv.Quote(qualityNames[q.Tag])+":"...), body...), '}'), nil
	}
}
func (c CarClassDTO) MarshalJSON() ([]byte, error) { return jsonx.Marshal([2]any{c.ID, c.Name}) }
func (f FuelLapDTO) MarshalJSON() ([]byte, error)  { return jsonx.Marshal([2]any{f.Lap, f.Liters}) }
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
func toWireFloat(v float64) jsonx.F64 { return jsonx.F64(v) }
