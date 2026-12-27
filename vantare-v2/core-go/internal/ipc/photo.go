package ipc

// El camino de cada foto: del dominio a los bytes del cable, sin reservas cuando
// el búfer ya tiene sitio.

import (
	"math"
	"strconv"
	"unicode/utf8"

	"vantare/core/internal/domain"
	"vantare/core/internal/jsonx"
)

// snapshotFrame codifica sobre dst, con el hueco de la longitud delante.
func snapshotFrame(dst []byte, s *domain.Snapshot) []byte {
	dst = AppendSnapshot(append(append(dst, 0, 0, 0, 0), `{"snapshot":`...), s, All())
	return append(dst, '}')
}

func demandFrame(dst []byte, s *domain.Snapshot, requested, delivered Demand, event *RecordingEvent) []byte {
	frame := append(append(dst, 0, 0, 0, 0), `{"demand_snapshot":{"snapshot":`...)
	frame = AppendSnapshot(frame, s, delivered)
	frame = requested.appendJSON(append(frame, `,"requested":`...))
	frame = delivered.appendJSON(append(frame, `,"delivered":`...))
	frame = appendRecordingEvent(frame, event)
	return append(frame, '}', '}')
}

func appendRecordingEvent(dst []byte, e *RecordingEvent) []byte {
	if e == nil {
		return dst
	}
	dst = strconv.AppendUint(append(dst, `,"recordingEvent":{"startedAtMs":`...), e.StartedAtMs, 10)
	dst = appendJSONString(append(dst, `,"state":`...), string(e.State))
	return append(dst, '}')
}

// AppendSnapshot añade la foto con las señales entregadas.
func AppendSnapshot(dst []byte, s *domain.Snapshot, delivered Demand) []byte {
	dst = appendUint(append(dst, `{"version":`...), uint32(DTOVersion))
	dst = appendUint(append(dst, `,"epoch":`...), s.Epoch)
	dst = appendUint(append(dst, `,"sequence":`...), s.Sequence)

	simulator := s.Origin.Source.Simulator
	if simulator == "" {
		simulator = domain.UnknownSimulator
	}
	dst = appendJSONString(append(dst, `,"origin":{"simulator":`...), simulator)
	dst = appendJSONString(append(dst, `,"kind":`...), enumName(sourceKindNames, s.Origin.Source.Kind))
	if s.Origin.HasSourceTime {
		dst = appendDuration(append(dst, `,"source_time":`...), durationToWire(s.Origin.SourceTime))
	} else {
		dst = append(dst, `,"source_time":null`...)
	}
	dst = appendDuration(append(dst, `,"received_at":`...), durationToWire(s.Origin.ReceivedAt))

	state := &s.State
	dst = appendJSONString(append(dst, `},"state":{"source_state":`...), enumName(sourceStateNames, state.SourceState))
	dst = appendJSONString(append(dst, `,"driving_situation":`...), enumName(situationNames, state.DrivingSituation))
	dst = appendCapabilities(append(dst, `,"capabilities":`...), state.Capabilities)
	dst = photoSession(append(dst, `,"session":`...), &state.Session, delivered)
	if delivered.Contains(Flags) {
		dst = photoQ(dst, `,"flags":`, state.Flags, photoFlags)
	}
	if delivered.carData() && len(state.Cars) > 0 {
		dst = append(dst, `,"cars":[`...)
		for i := range state.Cars {
			if i != 0 {
				dst = append(dst, ',')
			}
			dst = photoCar(dst, &state.Cars[i], delivered)
		}
		dst = append(dst, ']')
	}
	if delivered.playerData() && state.Player != nil {
		dst = photoPlayer(append(dst, `,"player":`...), state.Player, delivered)
	}
	return append(dst, '}', '}')
}

func photoSession(dst []byte, s *domain.Session, d Demand) []byte {
	dst = appendUint(append(dst, `{"id":`...), uint64(s.ID))
	info := d.Contains(SessionInfo)
	if info {
		dst = photoQ(dst, `,"kind":`, s.Kind, photoSessionKind)
		dst = photoQ(dst, `,"state":`, s.State, photoSessionState)
	}
	if d.Contains(SessionClock) {
		dst = photoF(dst, `,"elapsed_s":`, s.ElapsedS)
		dst = photoF(dst, `,"remaining_s":`, s.RemainingS)
	}
	if d.Contains(TrackName) {
		dst = photoQ(dst, `,"track_name":`, s.TrackName, appendJSONString)
	}
	if d.Contains(LapsRemaining) {
		dst = photoQ(dst, `,"laps_remaining":`, s.LapsRemaining, appendUint[uint32])
	}
	if info {
		dst = photoQ(dst, `,"laps_total":`, s.LapsTotal, appendUint[uint32])
	}
	if d.Contains(TrackLength) {
		dst = photoF(dst, `,"track_length_m":`, s.TrackLengthM)
	}
	if info {
		t := &s.Timing
		dst = photoF(dst, `,"started_at_s":`, t.StartedAtS)
		dst = photoF(dst, `,"finished_at_s":`, t.FinishedAtS)
		dst = photoF(dst, `,"scheduled_end_s":`, t.ScheduledEndS)
		dst = photoQ(dst, `,"start_phase":`, t.StartPhase, photoStartPhase)
		dst = photoF(dst, `,"distance_to_start_line_m":`, t.DistanceToStartLineM)
		dst = photoQ(dst, `,"next_kind":`, t.NextKind, photoSessionKind)
		dst = photoF(dst, `,"next_starts_at_s":`, t.NextStartsAtS)
	}
	if d.Contains(Weather) {
		w := &s.Weather
		dst = photoF(dst, `,"weather_air_temperature_k":`, w.AirTemperatureK)
		dst = photoF(dst, `,"weather_track_temperature_k":`, w.TrackTemperatureK)
		dst = photoF(dst, `,"weather_wind_speed_mps":`, w.WindSpeedMps)
		dst = photoF(dst, `,"weather_wind_direction_rad":`, w.WindDirectionRad)
		dst = photoF(dst, `,"weather_rain":`, w.Rain)
		dst = photoF(dst, `,"weather_track_wetness":`, w.TrackWetness)
		dst = photoF(dst, `,"weather_pressure_pa":`, w.PressurePa)
	}
	return append(dst, '}')
}

func photoCar(dst []byte, c *domain.Car, d Demand) []byte {
	dst = appendUint(append(dst, `{"id":`...), uint32(c.ID))
	cars := d.Contains(Cars)
	if cars {
		if c.Number != "" {
			dst = appendJSONString(append(dst, `,"number":`...), c.Number)
		}
		if c.Vehicle != "" {
			dst = appendJSONString(append(dst, `,"vehicle":`...), c.Vehicle)
		}
		if c.Driver.ID != 0 {
			dst = appendUint(append(dst, `,"driver_id":`...), uint32(c.Driver.ID))
		}
		if c.Driver.Name != "" {
			dst = appendJSONString(append(dst, `,"driver_name":`...), c.Driver.Name)
		}
		if c.Class != nil {
			dst = appendClass(append(dst, `,"class":`...), c.Class)
		}
	}
	positions := d.Contains(Positions)
	if positions {
		dst = photoQ(dst, `,"position":`, c.Position, appendUint[uint32])
		dst = photoQ(dst, `,"class_position":`, c.ClassPosition, appendUint[uint32])
	}
	if d.Contains(LapCount) {
		dst = photoQ(dst, `,"laps":`, c.Laps, appendUint[uint32])
	}
	if d.Contains(LapTimes) {
		dst = photoF(dst, `,"last_lap_s":`, c.LastLapS)
		dst = photoF(dst, `,"best_lap_s":`, c.BestLapS)
		dst = photoF(dst, `,"estimated_lap_s":`, c.EstimatedLapS)
	}
	sectors := d.Contains(Sectors)
	if sectors {
		dst = photoSectors(dst, `,"last_sectors_s":[`, c.LastSectorsS)
	}
	if d.Contains(Gaps) {
		dst = photoQ(dst, `,"gap_leader":`, c.GapLeader, photoGap)
		dst = photoQ(dst, `,"gap_ahead":`, c.GapAhead, photoGap)
	}
	if d.Contains(ClassGaps) {
		dst = photoQ(dst, `,"gap_class_leader":`, c.GapClassLeader, photoGap)
		dst = photoQ(dst, `,"gap_class_ahead":`, c.GapClassAhead, photoGap)
	}
	relative := d.Contains(Relative)
	if relative {
		dst = photoF(dst, `,"relative_s":`, c.RelativeS)
		dst = photoQ(dst, `,"relative_laps":`, c.RelativeLaps, appendInt[int32])
	}
	if d.Contains(LapProgress) {
		dst = photoF(dst, `,"lap_distance_m":`, c.LapDistanceM)
		dst = photoF(dst, `,"lap_elapsed_s":`, c.LapElapsedS)
	}
	if sectors {
		dst = photoQ(dst, `,"current_sector":`, c.CurrentSector, appendUint[uint8])
	}
	pit := d.Contains(PitStatus)
	if pit {
		dst = photoQ(dst, `,"in_pits":`, c.InPits, strconv.AppendBool)
	}
	if d.Contains(Spatial) {
		dst = photoQ(dst, `,"pose":`, c.Pose, photoPose)
	}
	if d.Contains(Velocity) {
		dst = photoQ(dst, `,"velocity_mps":`, c.VelocityMps, photoVelocity)
	}
	if d.Contains(Penalties) {
		dst = photoQ(dst, `,"pending_penalties":`, c.PendingPenalties, appendUint[uint32])
	}
	// Las señales opcionales no se escriben sin dato.
	if positions {
		dst = photoOpt(dst, `,"grid_position":`, c.GridPosition, appendUint[uint32])
	}
	if pit {
		dst = photoOpt(dst, `,"pit_stops":`, c.PitStops, appendUint[uint32])
		dst = photoOpt(dst, `,"tyre_compound":`, c.TyreCompound, photoCompound)
	}
	if sectors {
		dst = photoSectors(dst, `,"best_sectors_s":[`, c.BestSectorsS)
		dst = photoSectors(dst, `,"current_sectors_s":[`, c.CurrentSectorsS)
	}
	if cars {
		dst = photoOpt(dst, `,"driver_rating":`, c.DriverRating, photoRating)
		dst = photoOptF(dst, `,"safety_rating":`, c.SafetyRating)
	}
	if relative {
		dst = photoOptF(dst, `,"relative_trend_s_per_lap":`, c.RelativeTrendSPerLap)
	}
	return append(dst, '}')
}

func photoPlayer(dst []byte, p *domain.Player, d Demand) []byte {
	dst = appendUint(append(dst, `{"car":`...), uint32(p.Car))
	t, f := &p.Telemetry, &p.Fuel
	if d.Contains(Pedals) {
		dst = photoF(dst, `,"throttle":`, t.Throttle)
		dst = photoF(dst, `,"brake":`, t.Brake)
	}
	if d.Contains(Clutch) {
		dst = photoF(dst, `,"clutch":`, t.Clutch)
	}
	if d.Contains(Steering) {
		dst = photoF(dst, `,"steering":`, t.Steering)
	}
	if d.Contains(Powertrain) {
		dst = photoQ(dst, `,"gear":`, t.Gear, appendInt[int8])
		dst = photoF(dst, `,"speed_mps":`, t.SpeedMps)
		dst = photoF(dst, `,"engine_speed_rad_s":`, t.EngineSpeedRadS)
	}
	level, estimate := d.Contains(FuelLevel), d.Contains(FuelEstimate)
	if level {
		dst = photoF(dst, `,"fuel_level_l":`, f.LevelL)
		dst = photoF(dst, `,"fuel_capacity_l":`, f.CapacityL)
	}
	if estimate {
		dst = photoF(dst, `,"fuel_per_lap_l":`, f.PerLapL)
		dst = photoF(dst, `,"fuel_laps_left":`, f.LapsLeft)
		open := false
		for _, lap := range f.History {
			if !lap.Ok {
				continue
			}
			if !open {
				dst, open = append(dst, `,"fuel_history":[`...), true
			} else {
				dst = append(dst, ',')
			}
			dst = appendUint(append(dst, '['), lap.Lap)
			dst = append(photoFloat(append(dst, ','), lap.Liters), ']')
		}
		if open {
			dst = append(dst, ']')
		}
	}
	delta, pit := d.Contains(Delta), d.Contains(PitStatus)
	if delta {
		dst = photoF(dst, `,"delta_best_s":`, p.DeltaBestS)
	}
	if pit {
		dst = photoQ(dst, `,"pit_limiter_active":`, p.PitLimiterActive, strconv.AppendBool)
		dst = photoQ(dst, `,"pit_stop_stopped":`, p.PitStopStopped, strconv.AppendBool)
		dst = photoOptF(dst, `,"pit_loss_s":`, p.PitLossS)
	}
	if level {
		dst = photoOptF(dst, `,"fuel_energy":`, f.Energy)
	}
	if estimate {
		dst = photoOptF(dst, `,"fuel_energy_per_lap":`, f.EnergyPerLap)
		dst = photoOptF(dst, `,"fuel_lap_projection_l":`, f.LapProjectionL)
	}
	if pit {
		dst = photoOptF(dst, `,"pit_refuel_target_l":`, p.PitService.RefuelTargetL)
		dst = photoOptF(dst, `,"pit_refuel_added_l":`, p.PitService.RefuelAddedL)
		dst = photoOptF(dst, `,"pit_service_remaining_s":`, p.PitService.RemainingS)
		dst = photoOpt(dst, `,"pit_tyres":`, p.PitService.Tyres, appendUint[uint8])
		dst = photoOpt(dst, `,"stint_laps":`, p.Stint.Laps, appendUint[uint32])
		dst = photoOptF(dst, `,"stint_elapsed_s":`, p.Stint.ElapsedS)
	}
	if delta {
		dst = photoOptF(dst, `,"delta_optimal_s":`, p.DeltaOptimalS)
		dst = photoOptF(dst, `,"delta_leader_s":`, p.DeltaLeaderS)
		dst = photoOpt(dst, `,"lap_invalid":`, p.LapInvalid, strconv.AppendBool)
	}
	if d.Contains(Damage) {
		dst = photoF(dst, `,"damage_aero":`, p.Damage.Aero)
		dst = photoF(dst, `,"damage_body":`, p.Damage.Body)
		dst = photoF(dst, `,"damage_suspension":`, p.Damage.Suspension)
		dst = append(dst, `,"damage_tyre_wear":[`...)
		for i, wear := range p.Damage.TyreWear {
			if i != 0 {
				dst = append(dst, ',')
			}
			dst = photoF(dst, "", wear)
		}
		dst = append(dst, ']')
		dst = photoOpt(dst, `,"damage_suspension_wheels":`, p.Damage.SuspensionWheels, photoWheels)
		dst = photoOpt(dst, `,"damage_zones":`, p.Damage.Zones, photoZones)
		dst = photoOpt(dst, `,"damage_part_detached":`, p.Damage.PartDetached, strconv.AppendBool)
		dst = photoOpt(dst, `,"damage_wheels_detached":`, p.Damage.WheelsDetached, photoBools)
		dst = photoOptF(dst, `,"damage_repair_s":`, p.Damage.RepairS)
		dst = photoOpt(dst, `,"damage_vehicle_file":`, p.Damage.VehicleFile, appendJSONString)
	}
	if d.Contains(LiveStrategy) {
		dst = photoOpt(dst, `,"live_strategy":`, p.Strategy, photoStrategy)
	}
	return append(dst, '}')
}

func photoWheels(dst []byte, v [4]float64) []byte {
	dst = append(dst, '[')
	for i, f := range v {
		if i != 0 {
			dst = append(dst, ',')
		}
		dst = photoFloat(dst, f)
	}
	return append(dst, ']')
}

func photoZones(dst []byte, v [8]uint8) []byte {
	dst = append(dst, '[')
	for i, n := range v {
		if i != 0 {
			dst = append(dst, ',')
		}
		dst = appendUint(dst, n)
	}
	return append(dst, ']')
}

func photoBools(dst []byte, v [4]bool) []byte {
	dst = append(dst, '[')
	for i, b := range v {
		if i != 0 {
			dst = append(dst, ',')
		}
		dst = strconv.AppendBool(dst, b)
	}
	return append(dst, ']')
}

// photoStrategy no escribe los números a cero.
func photoStrategy(dst []byte, s domain.Strategy) []byte {
	number := func(key string, v float64) {
		if v != 0 {
			dst = photoFloat(append(dst, key...), v)
		}
	}
	count := func(key string, v uint32) {
		if v != 0 {
			dst = appendUint(append(dst, key...), v)
		}
	}
	dst = append(append(dst, `{"verdict":"`...), enumName(verdictNames, s.Verdict)...)
	dst = strconv.AppendBool(append(dst, `","held":`...), s.Held)
	dst = append(append(dst, `,"reason":"`...), enumName(strategyReasonNames, s.Reason)...)
	dst = append(append(dst, `","confidence":"`...), enumName(confidenceNames, s.Confidence)...)
	dst = append(append(append(dst, `","alert":"`...), enumName(strategyAlertNames, s.Alert)...), '"')
	number(`,"age_s":`, s.AgeS)
	number(`,"margin_laps":`, s.MarginLaps)
	count(`,"race_laps":`, s.RaceLaps)
	count(`,"first_stop_lap":`, s.FirstStopLap)
	count(`,"last_stop_lap":`, s.LastStopLap)
	count(`,"stops":`, s.Stops)
	number(`,"fuel_add_l":`, s.FuelAddL)
	number(`,"energy_add":`, s.EnergyAdd)
	number(`,"saving_per_lap":`, s.SavingPerLap)
	return append(dst, '}')
}

var qualityOpen = [...]string{
	domain.QualityReliable:  `{"reliable":`,
	domain.QualityEstimated: `{"estimated":`,
	domain.QualityStale:     `{"stale":`,
}

// photoQ escribe key y la calidad; key incluye la coma y los dos puntos.
func photoQ[T any](dst []byte, key string, q domain.Quality[T], value func([]byte, T) []byte) []byte {
	dst = append(dst, key...)
	if q.Level == domain.QualityUnavailable || int(q.Level) >= len(qualityOpen) {
		return append(dst, `"unavailable"`...)
	}
	return append(value(append(dst, qualityOpen[q.Level]...), q.Value), '}')
}

// photoF es photoQ para decimales, lo más repetido de la foto.
func photoF(dst []byte, key string, q domain.Quality[float64]) []byte {
	return photoQ(dst, key, q, photoFloat)
}

func photoOpt[T any](dst []byte, key string, q domain.Quality[T], value func([]byte, T) []byte) []byte {
	if q.Level == domain.QualityUnavailable {
		return dst
	}
	return photoQ(dst, key, q, value)
}

func photoOptF(dst []byte, key string, q domain.Quality[float64]) []byte {
	return photoOpt(dst, key, q, photoFloat)
}

// photoFloat es jsonx.AppendFloat con un solo formateo en el rango habitual.
// strconv copia los dígitos de golpe en formato 'e' y uno a uno en 'f': se pide
// el primero y se mueve la coma aquí.
func photoFloat(dst []byte, f float64) []byte {
	abs := math.Abs(f)
	if !(abs >= 1e-5 && abs < 1e16) {
		return jsonx.AppendFloat(dst, f, 64)
	}
	if abs < 1<<53 && f == math.Trunc(f) {
		return append(strconv.AppendInt(dst, int64(f), 10), '.', '0')
	}
	if f < 0 {
		dst, f = append(dst, '-'), abs
	}
	start := len(dst)
	dst = strconv.AppendFloat(dst, f, 'e', -1, 64) // d[.ddd]e±XX
	e := len(dst) - 4
	exp := int(dst[e+2]-'0')*10 + int(dst[e+3]-'0')
	negative := dst[e+1] == '-'
	digits := e - start - 1 // sin el punto
	if digits == 0 {
		digits = 1
	}
	dst = dst[:e]
	switch {
	case negative: // 0.000ddd
		var buf [24]byte
		n := copy(buf[:], dst[start:start+1])
		if digits > 1 {
			n += copy(buf[n:], dst[start+2:])
		}
		dst = append(dst[:start], "0.00000"[:exp+1]...)
		return append(dst, buf[:n]...)
	case exp+1 < digits: // la coma se desplaza a la derecha
		copy(dst[start+1:], dst[start+2:start+2+exp])
		dst[start+1+exp] = '.'
		return dst
	default: // entero mayor que 2^53
		if digits > 1 {
			copy(dst[start+1:], dst[start+2:])
			dst = dst[:len(dst)-1]
		}
		for ; digits <= exp; digits++ {
			dst = append(dst, '0')
		}
		return append(dst, '.', '0')
	}
}

func photoSectors(dst []byte, open string, sectors []domain.Quality[float64]) []byte {
	if len(sectors) == 0 {
		return dst
	}
	dst = append(dst, open...)
	for i, q := range sectors {
		if i != 0 {
			dst = append(dst, ',')
		}
		dst = photoF(dst, "", q)
	}
	return append(dst, ']')
}

func photoGap(dst []byte, g domain.Gap) []byte {
	if g.Kind == domain.GapKindLaps {
		return append(appendUint(append(dst, `{"laps":{"count":`...), g.Count), '}', '}')
	}
	return append(photoFloat(append(dst, `{"time":{"seconds":`...), g.Seconds), '}', '}')
}

func photoPose(dst []byte, p domain.Pose) []byte {
	dst = photoFloat(append(dst, `{"x_m":`...), p.XM)
	dst = photoFloat(append(dst, `,"y_m":`...), p.YM)
	return append(photoFloat(append(dst, `,"yaw_rad":`...), p.YawRad), '}')
}

func photoVelocity(dst []byte, v [2]float64) []byte {
	dst = photoFloat(append(dst, '['), v[0])
	return append(photoFloat(append(dst, ','), v[1]), ']')
}

func photoSessionKind(dst []byte, k domain.SessionKind) []byte {
	if k.Tag == domain.SessionKindOther {
		return append(appendJSONString(append(dst, `{"other":`...), k.Other), '}')
	}
	return appendJSONString(dst, enumName(sessionKindNames, k.Tag))
}

func photoFlags(dst []byte, flags []domain.Flag) []byte {
	dst = append(dst, '[')
	for i, f := range flags {
		if i != 0 {
			dst = append(dst, ',')
		}
		dst = append(dst, `{"kind":`...)
		if f.Kind.Tag < domain.FlagKindOther {
			dst = appendJSONString(dst, flagKindNames[f.Kind.Tag])
		} else {
			dst = append(appendJSONString(append(dst, `{"other":`...), f.Kind.Other), '}')
		}
		dst = append(dst, `,"scope":`...)
		switch f.Scope.Tag {
		case domain.FlagScopeSector:
			dst = append(appendUint(append(dst, `{"sector":`...), f.Scope.Sector), '}')
		case domain.FlagScopeCar:
			dst = append(appendUint(append(dst, `{"car":`...), uint32(f.Scope.Car)), '}')
		default:
			dst = append(dst, `"session"`...)
		}
		dst = append(dst, '}')
	}
	return append(dst, ']')
}

func photoSessionState(dst []byte, v domain.SessionState) []byte {
	return appendJSONString(dst, enumName(sessionStateNames, v))
}
func photoStartPhase(dst []byte, v domain.StartPhase) []byte {
	return appendJSONString(dst, enumName(startPhaseNames, v))
}
func photoRating(dst []byte, v domain.DriverRating) []byte {
	return appendJSONString(dst, enumName(ratingNames, v))
}
func photoCompound(dst []byte, v domain.TyreCompound) []byte {
	return appendJSONString(dst, enumName(compoundNames, v))
}

var capabilityKeys = [...]string{`{"session_clock":`, `,"positions":`, `,"lap_times":`, `,"gaps":`, `,"pit_status":`,
	`,"flags":`, `,"spatial":`, `,"driver_inputs":`, `,"powertrain":`, `,"fuel":`, `,"delta":`, `,"sectors":`,
	`,"lap_progress":`, `,"weather":`, `,"damage":`}

func appendCapabilities(dst []byte, c domain.Capabilities) []byte {
	for i, v := range [...]domain.Capability{c.SessionClock, c.Positions, c.LapTimes, c.Gaps, c.PitStatus,
		c.Flags, c.Spatial, c.DriverInputs, c.Powertrain, c.Fuel, c.Delta, c.Sectors,
		c.LapProgress, c.Weather, c.Damage} {
		dst = appendJSONString(append(dst, capabilityKeys[i]...), enumName(capabilityNames, v))
	}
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

func appendClass(dst []byte, v *domain.Class) []byte {
	dst = appendUint(append(dst, '['), uint32(v.ID))
	return append(appendJSONString(append(dst, ','), v.Name), ']')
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
