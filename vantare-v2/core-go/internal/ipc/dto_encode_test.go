package ipc

// El DTO y su codificador son el oráculo de las pruebas, independiente del
// producto: este lee y escribe la foto directamente del dominio.

import (
	"io"
	"strconv"

	"vantare/core/internal/domain"
	"vantare/core/internal/jsonx"
)

type SnapshotDTO struct {
	Version  uint32    `json:"version"`
	Epoch    uint64    `json:"epoch"`
	Sequence uint64    `json:"sequence"`
	Origin   OriginDTO `json:"origin"`
	State    StateDTO  `json:"state"`
}

type OriginDTO struct {
	Simulator  string        `json:"simulator"`
	Kind       SourceKindDTO `json:"kind"`
	SourceTime *WireDuration `json:"source_time"`
	ReceivedAt WireDuration  `json:"received_at"`
}

type SourceKindDTO string

const (
	SourceKindDTOLive   SourceKindDTO = "live"
	SourceKindDTOReplay SourceKindDTO = "replay"
)

type CapabilityDTO string

const (
	CapabilityDTOUnsupported CapabilityDTO = "unsupported"
	CapabilityDTOSupported   CapabilityDTO = "supported"
	CapabilityDTOWithData    CapabilityDTO = "with_data"
	CapabilityDTOFresh       CapabilityDTO = "fresh"
)

type CapabilitiesDTO struct {
	SessionClock CapabilityDTO `json:"session_clock"`
	Positions    CapabilityDTO `json:"positions"`
	LapTimes     CapabilityDTO `json:"lap_times"`
	Gaps         CapabilityDTO `json:"gaps"`
	PitStatus    CapabilityDTO `json:"pit_status"`
	Flags        CapabilityDTO `json:"flags"`
	Spatial      CapabilityDTO `json:"spatial"`
	DriverInputs CapabilityDTO `json:"driver_inputs"`
	Powertrain   CapabilityDTO `json:"powertrain"`
	Fuel         CapabilityDTO `json:"fuel"`
	Delta        CapabilityDTO `json:"delta"`
	Sectors      CapabilityDTO `json:"sectors"`
	LapProgress  CapabilityDTO `json:"lap_progress"`
	Weather      CapabilityDTO `json:"weather"`
	Damage       CapabilityDTO `json:"damage"`
}

type SourceStateDTO string

const (
	SourceStateDTOWaiting SourceStateDTO = "waiting"
	SourceStateDTOLive    SourceStateDTO = "live"
	SourceStateDTOPaused  SourceStateDTO = "paused"
	SourceStateDTOStale   SourceStateDTO = "stale"
	SourceStateDTOLost    SourceStateDTO = "lost"
)

type StateDTO struct {
	SourceState      SourceStateDTO         `json:"source_state"`
	DrivingSituation DrivingSituationDTO    `json:"driving_situation"`
	Capabilities     CapabilitiesDTO        `json:"capabilities"`
	Session          SessionDTO             `json:"session"`
	Flags            WireQuality[[]FlagDTO] `json:"flags,omitzero"`
	Cars             []CarDTO               `json:"cars,omitempty"`
	Player           *PlayerDTO             `json:"player,omitzero"`
}

type DrivingSituationDTO string

const (
	DrivingSituationDTOUnknown DrivingSituationDTO = "unknown"
	DrivingSituationDTOOnTrack DrivingSituationDTO = "on_track"
	DrivingSituationDTOGarage  DrivingSituationDTO = "garage"
	DrivingSituationDTOPaused  DrivingSituationDTO = "paused"
	DrivingSituationDTOReplay  DrivingSituationDTO = "replay"
)

type SessionDTO struct {
	ID                       uint64                       `json:"id"`
	Kind                     WireQuality[SessionKindDTO]  `json:"kind,omitzero"`
	State                    WireQuality[SessionStateDTO] `json:"state,omitzero"`
	ElapsedS                 WireQuality[jsonx.F64]       `json:"elapsed_s,omitzero"`
	RemainingS               WireQuality[jsonx.F64]       `json:"remaining_s,omitzero"`
	TrackName                WireQuality[string]          `json:"track_name,omitzero"`
	LapsRemaining            WireQuality[uint32]          `json:"laps_remaining,omitzero"`
	LapsTotal                WireQuality[uint32]          `json:"laps_total,omitzero"`
	TrackLengthM             WireQuality[jsonx.F64]       `json:"track_length_m,omitzero"`
	StartedAtS               WireQuality[jsonx.F64]       `json:"started_at_s,omitzero"`
	FinishedAtS              WireQuality[jsonx.F64]       `json:"finished_at_s,omitzero"`
	ScheduledEndS            WireQuality[jsonx.F64]       `json:"scheduled_end_s,omitzero"`
	StartPhase               WireQuality[StartPhaseDTO]   `json:"start_phase,omitzero"`
	DistanceToStartLineM     WireQuality[jsonx.F64]       `json:"distance_to_start_line_m,omitzero"`
	NextKind                 WireQuality[SessionKindDTO]  `json:"next_kind,omitzero"`
	NextStartsAtS            WireQuality[jsonx.F64]       `json:"next_starts_at_s,omitzero"`
	WeatherAirTemperatureK   WireQuality[jsonx.F64]       `json:"weather_air_temperature_k,omitzero"`
	WeatherTrackTemperatureK WireQuality[jsonx.F64]       `json:"weather_track_temperature_k,omitzero"`
	WeatherWindSpeedMps      WireQuality[jsonx.F64]       `json:"weather_wind_speed_mps,omitzero"`
	WeatherWindDirectionRad  WireQuality[jsonx.F64]       `json:"weather_wind_direction_rad,omitzero"`
	WeatherRain              WireQuality[jsonx.F64]       `json:"weather_rain,omitzero"`
	WeatherTrackWetness      WireQuality[jsonx.F64]       `json:"weather_track_wetness,omitzero"`
	WeatherPressurePa        WireQuality[jsonx.F64]       `json:"weather_pressure_pa,omitzero"`
}

type SessionKindDTO struct {
	Practice   *struct{} `json:"practice"`
	Qualifying *struct{} `json:"qualifying"`
	Race       *struct{} `json:"race"`
	Other      *string   `json:"other"`
}

type SessionStateDTO string

const (
	SessionStateDTOPreparing   SessionStateDTO = "preparing"
	SessionStateDTORunning     SessionStateDTO = "running"
	SessionStateDTOInterrupted SessionStateDTO = "interrupted"
	SessionStateDTOFinished    SessionStateDTO = "finished"
)

type FlagDTO struct {
	Kind  FlagKindDTO  `json:"kind"`
	Scope FlagScopeDTO `json:"scope"`
}

type FlagKindDTO struct {
	Green     *struct{} `json:"green"`
	Yellow    *struct{} `json:"yellow"`
	Blue      *struct{} `json:"blue"`
	Red       *struct{} `json:"red"`
	White     *struct{} `json:"white"`
	Black     *struct{} `json:"black"`
	Checkered *struct{} `json:"checkered"`
	Other     *string   `json:"other"`
}

type FlagScopeDTO struct {
	Session *struct{} `json:"session"`
	Sector  *uint8    `json:"sector"`
	Car     *uint32   `json:"car"`
}

type CarDTO struct {
	ID                   uint32                       `json:"id"`
	Number               string                       `json:"number,omitempty"`
	Vehicle              string                       `json:"vehicle,omitempty"`
	DriverID             uint32                       `json:"driver_id,omitempty"`
	DriverName           string                       `json:"driver_name,omitempty"`
	Class                *CarClassDTO                 `json:"class,omitzero"`
	Position             WireQuality[uint32]          `json:"position,omitzero"`
	ClassPosition        WireQuality[uint32]          `json:"class_position,omitzero"`
	Laps                 WireQuality[uint32]          `json:"laps,omitzero"`
	LastLapS             WireQuality[jsonx.F64]       `json:"last_lap_s,omitzero"`
	BestLapS             WireQuality[jsonx.F64]       `json:"best_lap_s,omitzero"`
	EstimatedLapS        WireQuality[jsonx.F64]       `json:"estimated_lap_s,omitzero"`
	LastSectorsS         []WireQuality[jsonx.F64]     `json:"last_sectors_s,omitempty"`
	GapLeader            WireQuality[GapDTO]          `json:"gap_leader,omitzero"`
	GapAhead             WireQuality[GapDTO]          `json:"gap_ahead,omitzero"`
	GapClassLeader       WireQuality[GapDTO]          `json:"gap_class_leader,omitzero"`
	GapClassAhead        WireQuality[GapDTO]          `json:"gap_class_ahead,omitzero"`
	RelativeS            WireQuality[jsonx.F64]       `json:"relative_s,omitzero"`
	RelativeLaps         WireQuality[int32]           `json:"relative_laps,omitzero"`
	LapDistanceM         WireQuality[jsonx.F64]       `json:"lap_distance_m,omitzero"`
	LapElapsedS          WireQuality[jsonx.F64]       `json:"lap_elapsed_s,omitzero"`
	CurrentSector        WireQuality[uint8]           `json:"current_sector,omitzero"`
	InPits               WireQuality[bool]            `json:"in_pits,omitzero"`
	Pose                 WireQuality[PoseDTO]         `json:"pose,omitzero"`
	VelocityMps          WireQuality[[2]jsonx.F64]    `json:"velocity_mps,omitzero"`
	PendingPenalties     WireQuality[uint32]          `json:"pending_penalties,omitzero"`
	GridPosition         WireQuality[uint32]          `json:"grid_position,omitzero"`
	PitStops             WireQuality[uint32]          `json:"pit_stops,omitzero"`
	TyreCompound         WireQuality[TyreCompoundDTO] `json:"tyre_compound,omitzero"`
	BestSectorsS         []WireQuality[jsonx.F64]     `json:"best_sectors_s,omitempty"`
	CurrentSectorsS      []WireQuality[jsonx.F64]     `json:"current_sectors_s,omitempty"`
	DriverRating         WireQuality[DriverRatingDTO] `json:"driver_rating,omitzero"`
	SafetyRating         WireQuality[jsonx.F64]       `json:"safety_rating,omitzero"`
	RelativeTrendSPerLap WireQuality[jsonx.F64]       `json:"relative_trend_s_per_lap,omitzero"`
}

type DriverRatingDTO string

const (
	DriverRatingDTOBronze   DriverRatingDTO = "bronze"
	DriverRatingDTOSilver   DriverRatingDTO = "silver"
	DriverRatingDTOGold     DriverRatingDTO = "gold"
	DriverRatingDTOPlatinum DriverRatingDTO = "platinum"
)

type TyreCompoundDTO string

const (
	TyreCompoundDTOSoft   TyreCompoundDTO = "soft"
	TyreCompoundDTOMedium TyreCompoundDTO = "medium"
	TyreCompoundDTOHard   TyreCompoundDTO = "hard"
	TyreCompoundDTOWet    TyreCompoundDTO = "wet"
)

type GapDTOTime struct {
	Seconds jsonx.F64 `json:"seconds"`
}

type GapDTOLaps struct {
	Count uint32 `json:"count"`
}

type GapDTO struct {
	Time *GapDTOTime `json:"time"`
	Laps *GapDTOLaps `json:"laps"`
}

type PoseDTO struct {
	XM     jsonx.F64 `json:"x_m"`
	YM     jsonx.F64 `json:"y_m"`
	YawRad jsonx.F64 `json:"yaw_rad"`
}

type PlayerDTO struct {
	Car                  uint32                    `json:"car"`
	Throttle             WireQuality[jsonx.F64]    `json:"throttle,omitzero"`
	Brake                WireQuality[jsonx.F64]    `json:"brake,omitzero"`
	Clutch               WireQuality[jsonx.F64]    `json:"clutch,omitzero"`
	Steering             WireQuality[jsonx.F64]    `json:"steering,omitzero"`
	Gear                 WireQuality[int8]         `json:"gear,omitzero"`
	SpeedMps             WireQuality[jsonx.F64]    `json:"speed_mps,omitzero"`
	EngineSpeedRadS      WireQuality[jsonx.F64]    `json:"engine_speed_rad_s,omitzero"`
	FuelLevelL           WireQuality[jsonx.F64]    `json:"fuel_level_l,omitzero"`
	FuelCapacityL        WireQuality[jsonx.F64]    `json:"fuel_capacity_l,omitzero"`
	FuelPerLapL          WireQuality[jsonx.F64]    `json:"fuel_per_lap_l,omitzero"`
	FuelLapsLeft         WireQuality[jsonx.F64]    `json:"fuel_laps_left,omitzero"`
	FuelHistory          []FuelLapDTO              `json:"fuel_history,omitempty"`
	DeltaBestS           WireQuality[jsonx.F64]    `json:"delta_best_s,omitzero"`
	PitLimiterActive     WireQuality[bool]         `json:"pit_limiter_active,omitzero"`
	PitStopStopped       WireQuality[bool]         `json:"pit_stop_stopped,omitzero"`
	PitLossS             WireQuality[jsonx.F64]    `json:"pit_loss_s,omitzero"`
	FuelEnergy           WireQuality[jsonx.F64]    `json:"fuel_energy,omitzero"`
	FuelEnergyPerLap     WireQuality[jsonx.F64]    `json:"fuel_energy_per_lap,omitzero"`
	FuelLapProjectionL   WireQuality[jsonx.F64]    `json:"fuel_lap_projection_l,omitzero"`
	PitRefuelTargetL     WireQuality[jsonx.F64]    `json:"pit_refuel_target_l,omitzero"`
	PitRefuelAddedL      WireQuality[jsonx.F64]    `json:"pit_refuel_added_l,omitzero"`
	PitServiceRemainingS WireQuality[jsonx.F64]    `json:"pit_service_remaining_s,omitzero"`
	PitTyres             WireQuality[uint8]        `json:"pit_tyres,omitzero"`
	StintLaps            WireQuality[uint32]       `json:"stint_laps,omitzero"`
	StintElapsedS        WireQuality[jsonx.F64]    `json:"stint_elapsed_s,omitzero"`
	DeltaOptimalS        WireQuality[jsonx.F64]    `json:"delta_optimal_s,omitzero"`
	DeltaLeaderS         WireQuality[jsonx.F64]    `json:"delta_leader_s,omitzero"`
	LapInvalid           WireQuality[bool]         `json:"lap_invalid,omitzero"`
	DamageAero           WireQuality[jsonx.F64]    `json:"damage_aero,omitzero"`
	DamageBody           WireQuality[jsonx.F64]    `json:"damage_body,omitzero"`
	DamageSuspension     WireQuality[jsonx.F64]    `json:"damage_suspension,omitzero"`
	DamageTyreWear       [4]WireQuality[jsonx.F64] `json:"damage_tyre_wear,omitzero"`
	DamageSuspWheels     WireQuality[[4]jsonx.F64] `json:"damage_suspension_wheels,omitzero"`
	DamageZones          WireQuality[[8]uint8]     `json:"damage_zones,omitzero"`
	DamagePartDetached   WireQuality[bool]         `json:"damage_part_detached,omitzero"`
	DamageWheelsDetached WireQuality[[4]bool]      `json:"damage_wheels_detached,omitzero"`
	DamageRepairS        WireQuality[jsonx.F64]    `json:"damage_repair_s,omitzero"`
	DamageVehicleFile    WireQuality[string]       `json:"damage_vehicle_file,omitzero"`
	LiveStrategy         WireQuality[StrategyDTO]  `json:"live_strategy,omitzero"`
}

type StrategyDTO struct {
	Verdict      string    `json:"verdict"`
	Held         bool      `json:"held"`
	Reason       string    `json:"reason"`
	Confidence   string    `json:"confidence"`
	Alert        string    `json:"alert"`
	AgeS         jsonx.F64 `json:"age_s,omitzero"`
	MarginLaps   jsonx.F64 `json:"margin_laps,omitzero"`
	RaceLaps     uint32    `json:"race_laps,omitzero"`
	FirstStopLap uint32    `json:"first_stop_lap,omitzero"`
	LastStopLap  uint32    `json:"last_stop_lap,omitzero"`
	Stops        uint32    `json:"stops,omitzero"`
	FuelAddL     jsonx.F64 `json:"fuel_add_l,omitzero"`
	EnergyAdd    jsonx.F64 `json:"energy_add,omitzero"`
	SavingPerLap jsonx.F64 `json:"saving_per_lap,omitzero"`
}

type StartPhaseDTO string

const (
	StartPhaseDTOGrid      StartPhaseDTO = "grid"
	StartPhaseDTOFormation StartPhaseDTO = "formation"
	StartPhaseDTOCountdown StartPhaseDTO = "countdown"
	StartPhaseDTORacing    StartPhaseDTO = "racing"
)

// sentMessage es Message con la foto escrita por el oráculo.
type sentMessage struct {
	Hello          *HelloMessage   `wire:"hello"`
	Welcome        *WelcomeMessage `wire:"welcome"`
	Reject         *RejectMessage  `wire:"reject"`
	Ping           *struct{}       `wire:"ping"`
	Snapshot       *SnapshotDTO    `wire:"snapshot"`
	DemandSnapshot *sentDemand     `wire:"demand_snapshot"`
}

func (m sentMessage) MarshalJSON() ([]byte, error) { return marshalExternal(m) }

type sentDemand struct {
	Snapshot       SnapshotDTO     `json:"snapshot"`
	Requested      Demand          `json:"requested"`
	Delivered      Demand          `json:"delivered"`
	RecordingEvent *RecordingEvent `json:"recordingEvent,omitempty"`
}

type CarClassDTO struct {
	ID   uint32
	Name string
}

type FuelLapDTO struct {
	Lap    uint32
	Liters jsonx.F64
}

type QualityTag uint8

const (
	QualityNotRequested QualityTag = iota
	QualityUnavailable
	QualityReliable
	QualityEstimated
	QualityStale
)

type WireQuality[T any] struct {
	Tag   QualityTag
	Value T
}

func (q WireQuality[T]) IsZero() bool { return q.Tag == QualityNotRequested }

func wireEnum[T ~uint8, U ~string](v T, values []U) U {
	if int(v) >= len(values) {
		return values[0]
	}
	return values[v]
}

var capabilities = []CapabilityDTO{CapabilityDTOUnsupported, CapabilityDTOSupported, CapabilityDTOWithData, CapabilityDTOFresh}
var situations = []DrivingSituationDTO{DrivingSituationDTOUnknown, DrivingSituationDTOOnTrack, DrivingSituationDTOGarage, DrivingSituationDTOPaused, DrivingSituationDTOReplay}
var sourceStates = []SourceStateDTO{SourceStateDTOWaiting, SourceStateDTOLive, SourceStateDTOPaused, SourceStateDTOStale, SourceStateDTOLost}
var sourceKinds = []SourceKindDTO{SourceKindDTOLive, SourceKindDTOReplay}
var sessionStates = []SessionStateDTO{SessionStateDTOPreparing, SessionStateDTORunning, SessionStateDTOInterrupted, SessionStateDTOFinished}
var startPhases = []StartPhaseDTO{StartPhaseDTOGrid, StartPhaseDTOFormation, StartPhaseDTOCountdown, StartPhaseDTORacing}
var ratings = []DriverRatingDTO{DriverRatingDTOBronze, DriverRatingDTOSilver, DriverRatingDTOGold, DriverRatingDTOPlatinum}
var compounds = []TyreCompoundDTO{TyreCompoundDTOSoft, TyreCompoundDTOMedium, TyreCompoundDTOHard, TyreCompoundDTOWet}
var flagKinds = [...]FlagKindDTO{
	{Green: unitVariant}, {Yellow: unitVariant}, {Blue: unitVariant}, {Red: unitVariant},
	{White: unitVariant}, {Black: unitVariant}, {Checkered: unitVariant},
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
		d := src.Damage
		if d.SuspensionWheels.Level != domain.QualityUnavailable {
			dst.DamageSuspWheels = toQuality(d.SuspensionWheels, func(v [4]float64) [4]jsonx.F64 {
				return [4]jsonx.F64{jsonx.F64(v[0]), jsonx.F64(v[1]), jsonx.F64(v[2]), jsonx.F64(v[3])}
			})
		}
		if d.Zones.Level != domain.QualityUnavailable {
			dst.DamageZones = toQuality(d.Zones, unchanged[[8]uint8])
		}
		if d.PartDetached.Level != domain.QualityUnavailable {
			dst.DamagePartDetached = toQuality(d.PartDetached, unchanged[bool])
		}
		if d.WheelsDetached.Level != domain.QualityUnavailable {
			dst.DamageWheelsDetached = toQuality(d.WheelsDetached, unchanged[[4]bool])
		}
		if d.RepairS.Level != domain.QualityUnavailable {
			dst.DamageRepairS = toQuality(d.RepairS, toWireFloat)
		}
		if d.VehicleFile.Level != domain.QualityUnavailable {
			dst.DamageVehicleFile = toQuality(d.VehicleFile, unchanged[string])
		}
	}
	if delivered.Contains(LiveStrategy) && src.Strategy.Level != domain.QualityUnavailable {
		dst.LiveStrategy = toQuality(src.Strategy, func(s domain.Strategy) StrategyDTO {
			return StrategyDTO{enumName(verdictNames, s.Verdict), s.Held, enumName(strategyReasonNames, s.Reason),
				enumName(confidenceNames, s.Confidence), enumName(strategyAlertNames, s.Alert), jsonx.F64(s.AgeS), jsonx.F64(s.MarginLaps),
				s.RaceLaps, s.FirstStopLap, s.LastStopLap, s.Stops, jsonx.F64(s.FuelAddL), jsonx.F64(s.EnergyAdd), jsonx.F64(s.SavingPerLap)}
		})
	}
	return dst
}
func toWireFloat(v float64) jsonx.F64 { return jsonx.F64(v) }

func unchanged[T any](v T) T { return v }

// WriteSnapshot envía el mensaje «snapshot» con la foto completa.
func WriteSnapshot(w io.Writer, s *domain.Snapshot, scratch *[]byte) error {
	return sendFrame(w, snapshotFrame((*scratch)[:0], s), scratch)
}

// WriteDemandSnapshot envía «demand_snapshot» con solo lo entregado.
func WriteDemandSnapshot(w io.Writer, s *domain.Snapshot, requested, delivered Demand, event *RecordingEvent, scratch *[]byte) error {
	return sendFrame(w, demandFrame((*scratch)[:0], s, requested, delivered, event), scratch)
}
