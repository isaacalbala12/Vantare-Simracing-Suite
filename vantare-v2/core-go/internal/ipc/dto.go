package ipc

import (
	"vantare/core/internal/jsonx"
)

type SnapshotDTO struct {
	Version  uint32    `json:"version" required:"true"`
	Epoch    uint64    `json:"epoch" required:"true"`
	Sequence uint64    `json:"sequence" required:"true"`
	Origin   OriginDTO `json:"origin" required:"true"`
	State    StateDTO  `json:"state" required:"true"`
}

type OriginDTO struct {
	Simulator  string        `json:"simulator" required:"true"`
	Kind       SourceKindDTO `json:"kind" required:"true"`
	SourceTime *WireDuration `json:"source_time"`
	ReceivedAt WireDuration  `json:"received_at" required:"true"`
}

type SourceKindDTO string

const (
	SourceKindDTOLive   SourceKindDTO = "live"
	SourceKindDTOReplay SourceKindDTO = "replay"
)

func (v *SourceKindDTO) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", SourceKindDTOLive, SourceKindDTOReplay)
}

type CapabilityDTO string

const (
	CapabilityDTOUnsupported CapabilityDTO = "unsupported"
	CapabilityDTOSupported   CapabilityDTO = "supported"
	CapabilityDTOWithData    CapabilityDTO = "with_data"
	CapabilityDTOFresh       CapabilityDTO = "fresh"
)

func (v *CapabilityDTO) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", CapabilityDTOUnsupported, CapabilityDTOSupported, CapabilityDTOWithData, CapabilityDTOFresh)
}

type CapabilitiesDTO struct {
	SessionClock CapabilityDTO `json:"session_clock" required:"true"`
	Positions    CapabilityDTO `json:"positions" required:"true"`
	LapTimes     CapabilityDTO `json:"lap_times" required:"true"`
	Gaps         CapabilityDTO `json:"gaps" required:"true"`
	PitStatus    CapabilityDTO `json:"pit_status" required:"true"`
	Flags        CapabilityDTO `json:"flags" required:"true"`
	Spatial      CapabilityDTO `json:"spatial" required:"true"`
	DriverInputs CapabilityDTO `json:"driver_inputs" required:"true"`
	Powertrain   CapabilityDTO `json:"powertrain" required:"true"`
	Fuel         CapabilityDTO `json:"fuel" required:"true"`
	Delta        CapabilityDTO `json:"delta" required:"true"`
	Sectors      CapabilityDTO `json:"sectors" required:"true"`
	LapProgress  CapabilityDTO `json:"lap_progress" required:"true"`
	Weather      CapabilityDTO `json:"weather" required:"true"`
	Damage       CapabilityDTO `json:"damage" required:"true"`
}

type SourceStateDTO string

const (
	SourceStateDTOWaiting SourceStateDTO = "waiting"
	SourceStateDTOLive    SourceStateDTO = "live"
	SourceStateDTOPaused  SourceStateDTO = "paused"
	SourceStateDTOStale   SourceStateDTO = "stale"
	SourceStateDTOLost    SourceStateDTO = "lost"
)

func (v *SourceStateDTO) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", SourceStateDTOWaiting, SourceStateDTOLive, SourceStateDTOPaused, SourceStateDTOStale, SourceStateDTOLost)
}

type StateDTO struct {
	SourceState      SourceStateDTO         `json:"source_state" required:"true"`
	DrivingSituation DrivingSituationDTO    `json:"driving_situation"`
	Capabilities     CapabilitiesDTO        `json:"capabilities" required:"true"`
	Session          SessionDTO             `json:"session" required:"true"`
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

func (v *DrivingSituationDTO) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", DrivingSituationDTOUnknown, DrivingSituationDTOOnTrack, DrivingSituationDTOGarage, DrivingSituationDTOPaused, DrivingSituationDTOReplay)
}

type SessionDTO struct {
	ID                       uint64                       `json:"id" required:"true"`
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

func (v SessionKindDTO) MarshalJSON() ([]byte, error)     { return marshalExternal(v) }
func (v *SessionKindDTO) UnmarshalJSON(data []byte) error { return unmarshalExternal(data, v) }

type SessionStateDTO string

const (
	SessionStateDTOPreparing   SessionStateDTO = "preparing"
	SessionStateDTORunning     SessionStateDTO = "running"
	SessionStateDTOInterrupted SessionStateDTO = "interrupted"
	SessionStateDTOFinished    SessionStateDTO = "finished"
)

func (v *SessionStateDTO) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", SessionStateDTOPreparing, SessionStateDTORunning, SessionStateDTOInterrupted, SessionStateDTOFinished)
}

type FlagDTO struct {
	Kind  FlagKindDTO  `json:"kind" required:"true"`
	Scope FlagScopeDTO `json:"scope" required:"true"`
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

func (v FlagKindDTO) MarshalJSON() ([]byte, error)     { return marshalExternal(v) }
func (v *FlagKindDTO) UnmarshalJSON(data []byte) error { return unmarshalExternal(data, v) }

type FlagScopeDTO struct {
	Session *struct{} `json:"session"`
	Sector  *uint8    `json:"sector"`
	Car     *uint32   `json:"car"`
}

func (v FlagScopeDTO) MarshalJSON() ([]byte, error)     { return marshalExternal(v) }
func (v *FlagScopeDTO) UnmarshalJSON(data []byte) error { return unmarshalExternal(data, v) }

type CarDTO struct {
	ID                   uint32                       `json:"id" required:"true"`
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
	GridPosition         WireQuality[uint32]          `json:"grid_position,omitzero" absent:"true"`
	PitStops             WireQuality[uint32]          `json:"pit_stops,omitzero" absent:"true"`
	TyreCompound         WireQuality[TyreCompoundDTO] `json:"tyre_compound,omitzero" absent:"true"`
	BestSectorsS         []WireQuality[jsonx.F64]     `json:"best_sectors_s,omitempty"`
	CurrentSectorsS      []WireQuality[jsonx.F64]     `json:"current_sectors_s,omitempty"`
	DriverRating         WireQuality[DriverRatingDTO] `json:"driver_rating,omitzero" absent:"true"`
	SafetyRating         WireQuality[jsonx.F64]       `json:"safety_rating,omitzero" absent:"true"`
	RelativeTrendSPerLap WireQuality[jsonx.F64]       `json:"relative_trend_s_per_lap,omitzero" absent:"true"`
}

type DriverRatingDTO string

const (
	DriverRatingDTOBronze   DriverRatingDTO = "bronze"
	DriverRatingDTOSilver   DriverRatingDTO = "silver"
	DriverRatingDTOGold     DriverRatingDTO = "gold"
	DriverRatingDTOPlatinum DriverRatingDTO = "platinum"
)

func (v *DriverRatingDTO) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", DriverRatingDTOBronze, DriverRatingDTOSilver, DriverRatingDTOGold, DriverRatingDTOPlatinum)
}

type TyreCompoundDTO string

const (
	TyreCompoundDTOSoft   TyreCompoundDTO = "soft"
	TyreCompoundDTOMedium TyreCompoundDTO = "medium"
	TyreCompoundDTOHard   TyreCompoundDTO = "hard"
	TyreCompoundDTOWet    TyreCompoundDTO = "wet"
)

func (v *TyreCompoundDTO) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", TyreCompoundDTOSoft, TyreCompoundDTOMedium, TyreCompoundDTOHard, TyreCompoundDTOWet)
}

type GapDTOTime struct {
	Seconds jsonx.F64 `json:"seconds" required:"true"`
}

type GapDTOLaps struct {
	Count uint32 `json:"count" required:"true"`
}

type GapDTO struct {
	Time *GapDTOTime `json:"time"`
	Laps *GapDTOLaps `json:"laps"`
}

func (v GapDTO) MarshalJSON() ([]byte, error)     { return marshalExternal(v) }
func (v *GapDTO) UnmarshalJSON(data []byte) error { return unmarshalExternal(data, v) }

type PoseDTO struct {
	XM     jsonx.F64 `json:"x_m" required:"true"`
	YM     jsonx.F64 `json:"y_m" required:"true"`
	YawRad jsonx.F64 `json:"yaw_rad" required:"true"`
}

type PlayerDTO struct {
	Car                  uint32                    `json:"car" required:"true"`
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
	PitLossS             WireQuality[jsonx.F64]    `json:"pit_loss_s,omitzero" absent:"true"`
	FuelEnergy           WireQuality[jsonx.F64]    `json:"fuel_energy,omitzero" absent:"true"`
	FuelEnergyPerLap     WireQuality[jsonx.F64]    `json:"fuel_energy_per_lap,omitzero" absent:"true"`
	FuelLapProjectionL   WireQuality[jsonx.F64]    `json:"fuel_lap_projection_l,omitzero" absent:"true"`
	PitRefuelTargetL     WireQuality[jsonx.F64]    `json:"pit_refuel_target_l,omitzero" absent:"true"`
	PitRefuelAddedL      WireQuality[jsonx.F64]    `json:"pit_refuel_added_l,omitzero" absent:"true"`
	PitServiceRemainingS WireQuality[jsonx.F64]    `json:"pit_service_remaining_s,omitzero" absent:"true"`
	PitTyres             WireQuality[uint8]        `json:"pit_tyres,omitzero" absent:"true"`
	StintLaps            WireQuality[uint32]       `json:"stint_laps,omitzero" absent:"true"`
	StintElapsedS        WireQuality[jsonx.F64]    `json:"stint_elapsed_s,omitzero" absent:"true"`
	DeltaOptimalS        WireQuality[jsonx.F64]    `json:"delta_optimal_s,omitzero" absent:"true"`
	DeltaLeaderS         WireQuality[jsonx.F64]    `json:"delta_leader_s,omitzero" absent:"true"`
	LapInvalid           WireQuality[bool]         `json:"lap_invalid,omitzero" absent:"true"`
	DamageAero           WireQuality[jsonx.F64]    `json:"damage_aero,omitzero"`
	DamageBody           WireQuality[jsonx.F64]    `json:"damage_body,omitzero"`
	DamageSuspension     WireQuality[jsonx.F64]    `json:"damage_suspension,omitzero"`
	DamageTyreWear       [4]WireQuality[jsonx.F64] `json:"damage_tyre_wear,omitzero"`
}

type StartPhaseDTO string

const (
	StartPhaseDTOGrid      StartPhaseDTO = "grid"
	StartPhaseDTOFormation StartPhaseDTO = "formation"
	StartPhaseDTOCountdown StartPhaseDTO = "countdown"
	StartPhaseDTORacing    StartPhaseDTO = "racing"
)

func (v *StartPhaseDTO) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", StartPhaseDTOGrid, StartPhaseDTOFormation, StartPhaseDTOCountdown, StartPhaseDTORacing)
}

func (v *SnapshotDTO) UnmarshalJSON(data []byte) error {
	type wire SnapshotDTO
	return decodeObject(data, (*wire)(v), false)
}

func (v *OriginDTO) UnmarshalJSON(data []byte) error {
	type wire OriginDTO
	return decodeObject(data, (*wire)(v), false)
}

func (v *CapabilitiesDTO) UnmarshalJSON(data []byte) error {
	type wire CapabilitiesDTO
	return decodeObject(data, (*wire)(v), false)
}

func (v *StateDTO) UnmarshalJSON(data []byte) error {
	type wire StateDTO
	return decodeObject(data, (*wire)(v), false)
}

func (v *SessionDTO) UnmarshalJSON(data []byte) error {
	type wire SessionDTO
	return decodeObject(data, (*wire)(v), false)
}

func (v *FlagDTO) UnmarshalJSON(data []byte) error {
	type wire FlagDTO
	return decodeObject(data, (*wire)(v), false)
}

func (v *CarDTO) UnmarshalJSON(data []byte) error {
	type wire CarDTO
	return decodeObject(data, (*wire)(v), false)
}

func (v *PoseDTO) UnmarshalJSON(data []byte) error {
	type wire PoseDTO
	return decodeObject(data, (*wire)(v), false)
}

func (v *PlayerDTO) UnmarshalJSON(data []byte) error {
	type wire PlayerDTO
	return decodeObject(data, (*wire)(v), false)
}
