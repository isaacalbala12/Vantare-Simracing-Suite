package ipc

import (
	"strconv"
	"unicode/utf8"
	"vantare/core/internal/jsonx"
)

func appendSnapshot(dst []byte, v *SnapshotDTO) []byte {
	dst = appendUint[uint32](append(dst, "{\"version\":"...), v.Version)
	dst = appendUint[uint64](append(dst, ",\"epoch\":"...), v.Epoch)
	dst = appendUint[uint64](append(dst, ",\"sequence\":"...), v.Sequence)
	dst = appendOrigin(append(dst, ",\"origin\":"...), v.Origin)
	dst = appendState(append(dst, ",\"state\":"...), v.State)
	return append(dst, '}')
}

func appendOrigin(dst []byte, v OriginDTO) []byte {
	dst = appendJSONString(append(dst, "{\"simulator\":"...), v.Simulator)
	dst = appendEnum[SourceKindDTO](append(dst, ",\"kind\":"...), v.Kind)
	dst = appendOption(append(dst, ",\"source_time\":"...), v.SourceTime, appendDuration)
	dst = appendDuration(append(dst, ",\"received_at\":"...), v.ReceivedAt)
	return append(dst, '}')
}

func appendState(dst []byte, v StateDTO) []byte {
	dst = appendEnum[SourceStateDTO](append(dst, "{\"source_state\":"...), v.SourceState)
	dst = appendEnum[DrivingSituationDTO](append(dst, ",\"driving_situation\":"...), v.DrivingSituation)
	dst = appendCapabilities(append(dst, ",\"capabilities\":"...), v.Capabilities)
	dst = appendSession(append(dst, ",\"session\":"...), &v.Session)
	if v.Flags.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"flags\":"...), v.Flags, appendFlags)
	}
	if len(v.Cars) != 0 {
		dst = append(dst, ",\"cars\":["...)
		for i := range v.Cars {
			if i != 0 {
				dst = append(dst, ',')
			}
			dst = appendCar(dst, &v.Cars[i])
		}
		dst = append(dst, ']')
	}
	if v.Player != nil {
		dst = appendPlayer(append(dst, ",\"player\":"...), v.Player)
	}
	return append(dst, '}')
}

func appendCapabilities(dst []byte, v CapabilitiesDTO) []byte {
	dst = appendEnum[CapabilityDTO](append(dst, "{\"session_clock\":"...), v.SessionClock)
	dst = appendEnum[CapabilityDTO](append(dst, ",\"positions\":"...), v.Positions)
	dst = appendEnum[CapabilityDTO](append(dst, ",\"lap_times\":"...), v.LapTimes)
	dst = appendEnum[CapabilityDTO](append(dst, ",\"gaps\":"...), v.Gaps)
	dst = appendEnum[CapabilityDTO](append(dst, ",\"pit_status\":"...), v.PitStatus)
	dst = appendEnum[CapabilityDTO](append(dst, ",\"flags\":"...), v.Flags)
	dst = appendEnum[CapabilityDTO](append(dst, ",\"spatial\":"...), v.Spatial)
	dst = appendEnum[CapabilityDTO](append(dst, ",\"driver_inputs\":"...), v.DriverInputs)
	dst = appendEnum[CapabilityDTO](append(dst, ",\"powertrain\":"...), v.Powertrain)
	dst = appendEnum[CapabilityDTO](append(dst, ",\"fuel\":"...), v.Fuel)
	dst = appendEnum[CapabilityDTO](append(dst, ",\"delta\":"...), v.Delta)
	dst = appendEnum[CapabilityDTO](append(dst, ",\"sectors\":"...), v.Sectors)
	dst = appendEnum[CapabilityDTO](append(dst, ",\"lap_progress\":"...), v.LapProgress)
	dst = appendEnum[CapabilityDTO](append(dst, ",\"weather\":"...), v.Weather)
	dst = appendEnum[CapabilityDTO](append(dst, ",\"damage\":"...), v.Damage)
	return append(dst, '}')
}

func appendSession(dst []byte, v *SessionDTO) []byte {
	dst = appendUint[uint64](append(dst, "{\"id\":"...), v.ID)
	if v.Kind.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"kind\":"...), v.Kind, appendSessionKind)
	}
	if v.State.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"state\":"...), v.State, appendEnum[SessionStateDTO])
	}
	if v.ElapsedS.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"elapsed_s\":"...), v.ElapsedS, appendF64)
	}
	if v.RemainingS.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"remaining_s\":"...), v.RemainingS, appendF64)
	}
	if v.TrackName.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"track_name\":"...), v.TrackName, appendJSONString)
	}
	if v.LapsRemaining.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"laps_remaining\":"...), v.LapsRemaining, appendUint[uint32])
	}
	if v.LapsTotal.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"laps_total\":"...), v.LapsTotal, appendUint[uint32])
	}
	if v.TrackLengthM.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"track_length_m\":"...), v.TrackLengthM, appendF64)
	}
	if v.StartedAtS.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"started_at_s\":"...), v.StartedAtS, appendF64)
	}
	if v.FinishedAtS.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"finished_at_s\":"...), v.FinishedAtS, appendF64)
	}
	if v.ScheduledEndS.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"scheduled_end_s\":"...), v.ScheduledEndS, appendF64)
	}
	if v.StartPhase.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"start_phase\":"...), v.StartPhase, appendEnum[StartPhaseDTO])
	}
	if v.DistanceToStartLineM.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"distance_to_start_line_m\":"...), v.DistanceToStartLineM, appendF64)
	}
	if v.NextKind.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"next_kind\":"...), v.NextKind, appendSessionKind)
	}
	if v.NextStartsAtS.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"next_starts_at_s\":"...), v.NextStartsAtS, appendF64)
	}
	if v.WeatherAirTemperatureK.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"weather_air_temperature_k\":"...), v.WeatherAirTemperatureK, appendF64)
	}
	if v.WeatherTrackTemperatureK.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"weather_track_temperature_k\":"...), v.WeatherTrackTemperatureK, appendF64)
	}
	if v.WeatherWindSpeedMps.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"weather_wind_speed_mps\":"...), v.WeatherWindSpeedMps, appendF64)
	}
	if v.WeatherWindDirectionRad.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"weather_wind_direction_rad\":"...), v.WeatherWindDirectionRad, appendF64)
	}
	if v.WeatherRain.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"weather_rain\":"...), v.WeatherRain, appendF64)
	}
	if v.WeatherTrackWetness.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"weather_track_wetness\":"...), v.WeatherTrackWetness, appendF64)
	}
	if v.WeatherPressurePa.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"weather_pressure_pa\":"...), v.WeatherPressurePa, appendF64)
	}
	return append(dst, '}')
}

func appendCar(dst []byte, v *CarDTO) []byte {
	dst = appendUint[uint32](append(dst, "{\"id\":"...), v.ID)
	if len(v.Number) != 0 {
		dst = appendJSONString(append(dst, ",\"number\":"...), v.Number)
	}
	if len(v.Vehicle) != 0 {
		dst = appendJSONString(append(dst, ",\"vehicle\":"...), v.Vehicle)
	}
	if v.DriverID != 0 {
		dst = appendUint[uint32](append(dst, ",\"driver_id\":"...), v.DriverID)
	}
	if len(v.DriverName) != 0 {
		dst = appendJSONString(append(dst, ",\"driver_name\":"...), v.DriverName)
	}
	if v.Class != nil {
		dst = appendOption(append(dst, ",\"class\":"...), v.Class, appendClass)
	}
	if v.Position.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"position\":"...), v.Position, appendUint[uint32])
	}
	if v.ClassPosition.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"class_position\":"...), v.ClassPosition, appendUint[uint32])
	}
	if v.Laps.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"laps\":"...), v.Laps, appendUint[uint32])
	}
	if v.LastLapS.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"last_lap_s\":"...), v.LastLapS, appendF64)
	}
	if v.BestLapS.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"best_lap_s\":"...), v.BestLapS, appendF64)
	}
	if v.EstimatedLapS.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"estimated_lap_s\":"...), v.EstimatedLapS, appendF64)
	}
	if len(v.LastSectorsS) != 0 {
		dst = appendList(append(dst, ",\"last_sectors_s\":"...), v.LastSectorsS, appendQualityF64)
	}
	if v.GapLeader.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"gap_leader\":"...), v.GapLeader, appendGap)
	}
	if v.GapAhead.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"gap_ahead\":"...), v.GapAhead, appendGap)
	}
	if v.GapClassLeader.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"gap_class_leader\":"...), v.GapClassLeader, appendGap)
	}
	if v.GapClassAhead.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"gap_class_ahead\":"...), v.GapClassAhead, appendGap)
	}
	if v.RelativeS.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"relative_s\":"...), v.RelativeS, appendF64)
	}
	if v.RelativeLaps.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"relative_laps\":"...), v.RelativeLaps, appendInt[int32])
	}
	if v.LapDistanceM.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"lap_distance_m\":"...), v.LapDistanceM, appendF64)
	}
	if v.LapElapsedS.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"lap_elapsed_s\":"...), v.LapElapsedS, appendF64)
	}
	if v.CurrentSector.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"current_sector\":"...), v.CurrentSector, appendUint[uint8])
	}
	if v.InPits.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"in_pits\":"...), v.InPits, strconv.AppendBool)
	}
	if v.Pose.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"pose\":"...), v.Pose, appendPose)
	}
	if v.VelocityMps.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"velocity_mps\":"...), v.VelocityMps, appendVelocity)
	}
	if v.PendingPenalties.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"pending_penalties\":"...), v.PendingPenalties, appendUint[uint32])
	}
	if v.GridPosition.Tag > QualityUnavailable {
		dst = appendQuality(append(dst, ",\"grid_position\":"...), v.GridPosition, appendUint[uint32])
	}
	if v.PitStops.Tag > QualityUnavailable {
		dst = appendQuality(append(dst, ",\"pit_stops\":"...), v.PitStops, appendUint[uint32])
	}
	if v.TyreCompound.Tag > QualityUnavailable {
		dst = appendQuality(append(dst, ",\"tyre_compound\":"...), v.TyreCompound, appendEnum[TyreCompoundDTO])
	}
	if len(v.BestSectorsS) != 0 {
		dst = appendList(append(dst, ",\"best_sectors_s\":"...), v.BestSectorsS, appendQualityF64)
	}
	if len(v.CurrentSectorsS) != 0 {
		dst = appendList(append(dst, ",\"current_sectors_s\":"...), v.CurrentSectorsS, appendQualityF64)
	}
	if v.DriverRating.Tag > QualityUnavailable {
		dst = appendQuality(append(dst, ",\"driver_rating\":"...), v.DriverRating, appendEnum[DriverRatingDTO])
	}
	if v.SafetyRating.Tag > QualityUnavailable {
		dst = appendQuality(append(dst, ",\"safety_rating\":"...), v.SafetyRating, appendF64)
	}
	if v.RelativeTrendSPerLap.Tag > QualityUnavailable {
		dst = appendQuality(append(dst, ",\"relative_trend_s_per_lap\":"...), v.RelativeTrendSPerLap, appendF64)
	}
	return append(dst, '}')
}

func appendPlayer(dst []byte, v *PlayerDTO) []byte {
	dst = appendUint[uint32](append(dst, "{\"car\":"...), v.Car)
	if v.Throttle.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"throttle\":"...), v.Throttle, appendF64)
	}
	if v.Brake.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"brake\":"...), v.Brake, appendF64)
	}
	if v.Clutch.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"clutch\":"...), v.Clutch, appendF64)
	}
	if v.Steering.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"steering\":"...), v.Steering, appendF64)
	}
	if v.Gear.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"gear\":"...), v.Gear, appendInt[int8])
	}
	if v.SpeedMps.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"speed_mps\":"...), v.SpeedMps, appendF64)
	}
	if v.EngineSpeedRadS.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"engine_speed_rad_s\":"...), v.EngineSpeedRadS, appendF64)
	}
	if v.FuelLevelL.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"fuel_level_l\":"...), v.FuelLevelL, appendF64)
	}
	if v.FuelCapacityL.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"fuel_capacity_l\":"...), v.FuelCapacityL, appendF64)
	}
	if v.FuelPerLapL.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"fuel_per_lap_l\":"...), v.FuelPerLapL, appendF64)
	}
	if v.FuelLapsLeft.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"fuel_laps_left\":"...), v.FuelLapsLeft, appendF64)
	}
	if len(v.FuelHistory) != 0 {
		dst = appendList(append(dst, ",\"fuel_history\":"...), v.FuelHistory, appendFuelLap)
	}
	if v.DeltaBestS.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"delta_best_s\":"...), v.DeltaBestS, appendF64)
	}
	if v.PitLimiterActive.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"pit_limiter_active\":"...), v.PitLimiterActive, strconv.AppendBool)
	}
	if v.PitStopStopped.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"pit_stop_stopped\":"...), v.PitStopStopped, strconv.AppendBool)
	}
	if v.PitLossS.Tag > QualityUnavailable {
		dst = appendQuality(append(dst, ",\"pit_loss_s\":"...), v.PitLossS, appendF64)
	}
	if v.FuelEnergy.Tag > QualityUnavailable {
		dst = appendQuality(append(dst, ",\"fuel_energy\":"...), v.FuelEnergy, appendF64)
	}
	if v.FuelEnergyPerLap.Tag > QualityUnavailable {
		dst = appendQuality(append(dst, ",\"fuel_energy_per_lap\":"...), v.FuelEnergyPerLap, appendF64)
	}
	if v.FuelLapProjectionL.Tag > QualityUnavailable {
		dst = appendQuality(append(dst, ",\"fuel_lap_projection_l\":"...), v.FuelLapProjectionL, appendF64)
	}
	if v.PitRefuelTargetL.Tag > QualityUnavailable {
		dst = appendQuality(append(dst, ",\"pit_refuel_target_l\":"...), v.PitRefuelTargetL, appendF64)
	}
	if v.PitRefuelAddedL.Tag > QualityUnavailable {
		dst = appendQuality(append(dst, ",\"pit_refuel_added_l\":"...), v.PitRefuelAddedL, appendF64)
	}
	if v.PitServiceRemainingS.Tag > QualityUnavailable {
		dst = appendQuality(append(dst, ",\"pit_service_remaining_s\":"...), v.PitServiceRemainingS, appendF64)
	}
	if v.PitTyres.Tag > QualityUnavailable {
		dst = appendQuality(append(dst, ",\"pit_tyres\":"...), v.PitTyres, appendUint[uint8])
	}
	if v.StintLaps.Tag > QualityUnavailable {
		dst = appendQuality(append(dst, ",\"stint_laps\":"...), v.StintLaps, appendUint[uint32])
	}
	if v.StintElapsedS.Tag > QualityUnavailable {
		dst = appendQuality(append(dst, ",\"stint_elapsed_s\":"...), v.StintElapsedS, appendF64)
	}
	if v.DeltaOptimalS.Tag > QualityUnavailable {
		dst = appendQuality(append(dst, ",\"delta_optimal_s\":"...), v.DeltaOptimalS, appendF64)
	}
	if v.DeltaLeaderS.Tag > QualityUnavailable {
		dst = appendQuality(append(dst, ",\"delta_leader_s\":"...), v.DeltaLeaderS, appendF64)
	}
	if v.LapInvalid.Tag > QualityUnavailable {
		dst = appendQuality(append(dst, ",\"lap_invalid\":"...), v.LapInvalid, strconv.AppendBool)
	}
	if v.DamageAero.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"damage_aero\":"...), v.DamageAero, appendF64)
	}
	if v.DamageBody.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"damage_body\":"...), v.DamageBody, appendF64)
	}
	if v.DamageSuspension.Tag != QualityNotRequested {
		dst = appendQuality(append(dst, ",\"damage_suspension\":"...), v.DamageSuspension, appendF64)
	}
	if v.DamageTyreWear != [4]WireQuality[jsonx.F64]{} {
		dst = appendList(append(dst, ",\"damage_tyre_wear\":"...), v.DamageTyreWear[:], appendQualityF64)
	}
	return append(dst, '}')
}

func appendFlag(dst []byte, v FlagDTO) []byte {
	dst = appendFlagKind(append(dst, "{\"kind\":"...), v.Kind)
	dst = appendFlagScope(append(dst, ",\"scope\":"...), v.Scope)
	return append(dst, '}')
}

func appendPose(dst []byte, v PoseDTO) []byte {
	dst = appendF64(append(dst, "{\"x_m\":"...), v.XM)
	dst = appendF64(append(dst, ",\"y_m\":"...), v.YM)
	dst = appendF64(append(dst, ",\"yaw_rad\":"...), v.YawRad)
	return append(dst, '}')
}

func appendDuration(dst []byte, v WireDuration) []byte {
	dst = appendUint(append(dst, "{\"secs\":"...), v.Secs)
	dst = appendUint(append(dst, ",\"nanos\":"...), v.Nanos)
	return append(dst, '}')
}
func appendUint[T ~uint8 | ~uint32 | ~uint64](dst []byte, v T) []byte {
	return strconv.AppendUint(dst, uint64(v), 10)
}
func appendInt[T ~int8 | ~int32](dst []byte, v T) []byte { return strconv.AppendInt(dst, int64(v), 10) }
func appendF64(dst []byte, v jsonx.F64) []byte           { return jsonx.AppendFloat(dst, float64(v), 64) }
func appendEnum[T ~string](dst []byte, v T) []byte       { return appendJSONString(dst, string(v)) }
func appendOption[T any](dst []byte, v *T, f func([]byte, T) []byte) []byte {
	if v == nil {
		return append(dst, "null"...)
	}
	return f(dst, *v)
}
func appendList[T any](dst []byte, items []T, f func([]byte, T) []byte) []byte {
	dst = append(dst, '[')
	for i, v := range items {
		if i != 0 {
			dst = append(dst, ',')
		}
		dst = f(dst, v)
	}
	return append(dst, ']')
}
func appendQuality[T any](dst []byte, v WireQuality[T], f func([]byte, T) []byte) []byte {
	if v.Tag < QualityReliable {
		return appendJSONString(dst, qualityNames[v.Tag])
	}
	dst = appendJSONString(append(dst, '{'), qualityNames[v.Tag])
	return append(f(append(dst, ':'), v.Value), '}')
}
func appendQualityF64(dst []byte, v WireQuality[jsonx.F64]) []byte {
	return appendQuality(dst, v, appendF64)
}
func appendFlags(dst []byte, v []FlagDTO) []byte       { return appendList(dst, v, appendFlag) }
func appendVelocity(dst []byte, v [2]jsonx.F64) []byte { return appendList(dst, v[:], appendF64) }
func appendClass(dst []byte, v CarClassDTO) []byte {
	dst = appendUint(append(dst, '['), v.ID)
	return append(appendJSONString(append(dst, ','), v.Name), ']')
}
func appendFuelLap(dst []byte, v FuelLapDTO) []byte {
	dst = appendUint(append(dst, '['), v.Lap)
	return append(appendF64(append(dst, ','), v.Liters), ']')
}
func appendSessionKind(dst []byte, v SessionKindDTO) []byte {
	switch {
	case v.Qualifying != nil:
		return append(dst, "\"qualifying\""...)
	case v.Race != nil:
		return append(dst, "\"race\""...)
	case v.Other != nil:
		return append(appendJSONString(append(dst, "{\"other\":"...), *v.Other), '}')
	default:
		return append(dst, "\"practice\""...)
	}
}
func appendFlagKind(dst []byte, v FlagKindDTO) []byte {
	switch {
	case v.Yellow != nil:
		return append(dst, "\"yellow\""...)
	case v.Blue != nil:
		return append(dst, "\"blue\""...)
	case v.Red != nil:
		return append(dst, "\"red\""...)
	case v.White != nil:
		return append(dst, "\"white\""...)
	case v.Black != nil:
		return append(dst, "\"black\""...)
	case v.Checkered != nil:
		return append(dst, "\"checkered\""...)
	case v.Other != nil:
		return append(appendJSONString(append(dst, "{\"other\":"...), *v.Other), '}')
	default:
		return append(dst, "\"green\""...)
	}
}
func appendFlagScope(dst []byte, v FlagScopeDTO) []byte {
	switch {
	case v.Sector != nil:
		return append(appendUint(append(dst, "{\"sector\":"...), *v.Sector), '}')
	case v.Car != nil:
		return append(appendUint(append(dst, "{\"car\":"...), *v.Car), '}')
	default:
		return append(dst, "\"session\""...)
	}
}
func appendGap(dst []byte, v GapDTO) []byte {
	if v.Laps != nil {
		return append(appendUint(append(dst, "{\"laps\":{\"count\":"...), v.Laps.Count), '}', '}')
	}
	return append(appendF64(append(dst, "{\"time\":{\"seconds\":"...), v.Time.Seconds), '}', '}')
}
func appendJSONString(dst []byte, s string) []byte {
	dst = append(dst, '"')
	from := 0
	for i, r := range s {
		if r >= 32 && r != '"' && r != '\\' && r != utf8.RuneError {
			continue
		}
		dst = append(dst, s[from:i]...)
		from = i + 1
		switch r {
		case '"', '\\':
			dst = append(dst, '\\', byte(r))
		case '\b':
			dst = append(dst, '\\', 'b')
		case '\f':
			dst = append(dst, '\\', 'f')
		case '\n':
			dst = append(dst, '\\', 'n')
		case '\r':
			dst = append(dst, '\\', 'r')
		case '\t':
			dst = append(dst, '\\', 't')
		case utf8.RuneError:
			_, width := utf8.DecodeRuneInString(s[i:])
			from = i + width
			dst = append(dst, "�"...)
		default:
			const hex = "0123456789abcdef"
			dst = append(dst, '\\', 'u', '0', '0', hex[r>>4], hex[r&15])
		}
	}
	return append(append(dst, s[from:]...), '"')
}
