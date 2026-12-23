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

func (SourceKindDTO) variants() []string {
	return []string{string(SourceKindDTOLive), string(SourceKindDTOReplay)}
}

type CapabilityDTO string

const (
	CapabilityDTOUnsupported CapabilityDTO = "unsupported"
	CapabilityDTOSupported   CapabilityDTO = "supported"
	CapabilityDTOWithData    CapabilityDTO = "with_data"
	CapabilityDTOFresh       CapabilityDTO = "fresh"
)

func (CapabilityDTO) variants() []string {
	return []string{string(CapabilityDTOUnsupported), string(CapabilityDTOSupported), string(CapabilityDTOWithData), string(CapabilityDTOFresh)}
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

func (SourceStateDTO) variants() []string {
	return []string{string(SourceStateDTOWaiting), string(SourceStateDTOLive), string(SourceStateDTOPaused), string(SourceStateDTOStale), string(SourceStateDTOLost)}
}

type StateDTO struct {
	SourceState      SourceStateDTO         `json:"source_state" required:"true"`
	DrivingSituation DrivingSituationDTO    `json:"driving_situation"`
	Capabilities     CapabilitiesDTO        `json:"capabilities" required:"true"`
	Session          SessionDTO             `json:"session" required:"true"`
	Flags            WireQuality[[]FlagDTO] `json:"flags,omitzero" signal:"flags"`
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

func (DrivingSituationDTO) variants() []string {
	return []string{string(DrivingSituationDTOUnknown), string(DrivingSituationDTOOnTrack), string(DrivingSituationDTOGarage), string(DrivingSituationDTOPaused), string(DrivingSituationDTOReplay)}
}

type SessionDTO struct {
	ID                       uint64                       `json:"id" required:"true"`
	Kind                     WireQuality[SessionKindDTO]  `json:"kind,omitzero" signal:"session_info"`
	State                    WireQuality[SessionStateDTO] `json:"state,omitzero" signal:"session_info"`
	ElapsedS                 WireQuality[jsonx.F64]       `json:"elapsed_s,omitzero" signal:"session_clock"`
	RemainingS               WireQuality[jsonx.F64]       `json:"remaining_s,omitzero" signal:"session_clock"`
	TrackName                WireQuality[string]          `json:"track_name,omitzero" signal:"track_name"`
	LapsRemaining            WireQuality[uint32]          `json:"laps_remaining,omitzero" signal:"laps_remaining"`
	LapsTotal                WireQuality[uint32]          `json:"laps_total,omitzero" signal:"session_info"`
	TrackLengthM             WireQuality[jsonx.F64]       `json:"track_length_m,omitzero" signal:"track_length"`
	StartedAtS               WireQuality[jsonx.F64]       `json:"started_at_s,omitzero" signal:"session_info"`
	FinishedAtS              WireQuality[jsonx.F64]       `json:"finished_at_s,omitzero" signal:"session_info"`
	ScheduledEndS            WireQuality[jsonx.F64]       `json:"scheduled_end_s,omitzero" signal:"session_info"`
	StartPhase               WireQuality[StartPhaseDTO]   `json:"start_phase,omitzero" signal:"session_info"`
	DistanceToStartLineM     WireQuality[jsonx.F64]       `json:"distance_to_start_line_m,omitzero" signal:"session_info"`
	NextKind                 WireQuality[SessionKindDTO]  `json:"next_kind,omitzero" signal:"session_info"`
	NextStartsAtS            WireQuality[jsonx.F64]       `json:"next_starts_at_s,omitzero" signal:"session_info"`
	WeatherAirTemperatureK   WireQuality[jsonx.F64]       `json:"weather_air_temperature_k,omitzero" signal:"weather"`
	WeatherTrackTemperatureK WireQuality[jsonx.F64]       `json:"weather_track_temperature_k,omitzero" signal:"weather"`
	WeatherWindSpeedMps      WireQuality[jsonx.F64]       `json:"weather_wind_speed_mps,omitzero" signal:"weather"`
	WeatherWindDirectionRad  WireQuality[jsonx.F64]       `json:"weather_wind_direction_rad,omitzero" signal:"weather"`
	WeatherRain              WireQuality[jsonx.F64]       `json:"weather_rain,omitzero" signal:"weather"`
	WeatherTrackWetness      WireQuality[jsonx.F64]       `json:"weather_track_wetness,omitzero" signal:"weather"`
	WeatherPressurePa        WireQuality[jsonx.F64]       `json:"weather_pressure_pa,omitzero" signal:"weather"`
}

type SessionKindDTO struct {
	Practice   *struct{} `json:"practice"`
	Qualifying *struct{} `json:"qualifying"`
	Race       *struct{} `json:"race"`
	Other      *string   `json:"other"`
}

func (SessionKindDTO) externalEnum() {}

type SessionStateDTO string

const (
	SessionStateDTOPreparing   SessionStateDTO = "preparing"
	SessionStateDTORunning     SessionStateDTO = "running"
	SessionStateDTOInterrupted SessionStateDTO = "interrupted"
	SessionStateDTOFinished    SessionStateDTO = "finished"
)

func (SessionStateDTO) variants() []string {
	return []string{string(SessionStateDTOPreparing), string(SessionStateDTORunning), string(SessionStateDTOInterrupted), string(SessionStateDTOFinished)}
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

func (FlagKindDTO) externalEnum() {}

type FlagScopeDTO struct {
	Session *struct{} `json:"session"`
	Sector  *uint8    `json:"sector"`
	Car     *uint32   `json:"car"`
}

func (FlagScopeDTO) externalEnum() {}

type CarDTO struct {
	ID                   uint32                       `json:"id" required:"true"`
	Number               string                       `json:"number,omitempty" signal:"cars"`
	Vehicle              string                       `json:"vehicle,omitempty" signal:"cars"`
	DriverID             uint32                       `json:"driver_id,omitempty" signal:"cars"`
	DriverName           string                       `json:"driver_name,omitempty" signal:"cars"`
	Class                *CarClassDTO                 `json:"class,omitzero" signal:"cars"`
	Position             WireQuality[uint32]          `json:"position,omitzero" signal:"positions"`
	ClassPosition        WireQuality[uint32]          `json:"class_position,omitzero" signal:"positions"`
	Laps                 WireQuality[uint32]          `json:"laps,omitzero" signal:"lap_count"`
	LastLapS             WireQuality[jsonx.F64]       `json:"last_lap_s,omitzero" signal:"lap_times"`
	BestLapS             WireQuality[jsonx.F64]       `json:"best_lap_s,omitzero" signal:"lap_times"`
	EstimatedLapS        WireQuality[jsonx.F64]       `json:"estimated_lap_s,omitzero" signal:"lap_times"`
	LastSectorsS         []WireQuality[jsonx.F64]     `json:"last_sectors_s,omitempty" signal:"sectors"`
	GapLeader            WireQuality[GapDTO]          `json:"gap_leader,omitzero" signal:"gaps"`
	GapAhead             WireQuality[GapDTO]          `json:"gap_ahead,omitzero" signal:"gaps"`
	GapClassLeader       WireQuality[GapDTO]          `json:"gap_class_leader,omitzero" signal:"class_gaps"`
	GapClassAhead        WireQuality[GapDTO]          `json:"gap_class_ahead,omitzero" signal:"class_gaps"`
	RelativeS            WireQuality[jsonx.F64]       `json:"relative_s,omitzero" signal:"relative"`
	RelativeLaps         WireQuality[int32]           `json:"relative_laps,omitzero" signal:"relative"`
	LapDistanceM         WireQuality[jsonx.F64]       `json:"lap_distance_m,omitzero" signal:"lap_progress"`
	LapElapsedS          WireQuality[jsonx.F64]       `json:"lap_elapsed_s,omitzero" signal:"lap_progress"`
	CurrentSector        WireQuality[uint8]           `json:"current_sector,omitzero" signal:"sectors"`
	InPits               WireQuality[bool]            `json:"in_pits,omitzero" signal:"pit_status"`
	Pose                 WireQuality[PoseDTO]         `json:"pose,omitzero" signal:"spatial"`
	VelocityMps          WireQuality[[2]jsonx.F64]    `json:"velocity_mps,omitzero" signal:"velocity"`
	PendingPenalties     WireQuality[uint32]          `json:"pending_penalties,omitzero" signal:"penalties"`
	GridPosition         WireQuality[uint32]          `json:"grid_position,omitzero" absent:"true" signal:"positions"`
	PitStops             WireQuality[uint32]          `json:"pit_stops,omitzero" absent:"true" signal:"pit_status"`
	TyreCompound         WireQuality[TyreCompoundDTO] `json:"tyre_compound,omitzero" absent:"true" signal:"pit_status"`
	BestSectorsS         []WireQuality[jsonx.F64]     `json:"best_sectors_s,omitempty" signal:"sectors"`
	CurrentSectorsS      []WireQuality[jsonx.F64]     `json:"current_sectors_s,omitempty" signal:"sectors"`
	DriverRating         WireQuality[DriverRatingDTO] `json:"driver_rating,omitzero" absent:"true" signal:"cars"`
	SafetyRating         WireQuality[jsonx.F64]       `json:"safety_rating,omitzero" absent:"true" signal:"cars"`
	RelativeTrendSPerLap WireQuality[jsonx.F64]       `json:"relative_trend_s_per_lap,omitzero" absent:"true" signal:"relative"`
}

type DriverRatingDTO string

const (
	DriverRatingDTOBronze   DriverRatingDTO = "bronze"
	DriverRatingDTOSilver   DriverRatingDTO = "silver"
	DriverRatingDTOGold     DriverRatingDTO = "gold"
	DriverRatingDTOPlatinum DriverRatingDTO = "platinum"
)

func (DriverRatingDTO) variants() []string {
	return []string{string(DriverRatingDTOBronze), string(DriverRatingDTOSilver), string(DriverRatingDTOGold), string(DriverRatingDTOPlatinum)}
}

type TyreCompoundDTO string

const (
	TyreCompoundDTOSoft   TyreCompoundDTO = "soft"
	TyreCompoundDTOMedium TyreCompoundDTO = "medium"
	TyreCompoundDTOHard   TyreCompoundDTO = "hard"
	TyreCompoundDTOWet    TyreCompoundDTO = "wet"
)

func (TyreCompoundDTO) variants() []string {
	return []string{string(TyreCompoundDTOSoft), string(TyreCompoundDTOMedium), string(TyreCompoundDTOHard), string(TyreCompoundDTOWet)}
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

func (GapDTO) externalEnum() {}

type PoseDTO struct {
	XM     jsonx.F64 `json:"x_m" required:"true"`
	YM     jsonx.F64 `json:"y_m" required:"true"`
	YawRad jsonx.F64 `json:"yaw_rad" required:"true"`
}

type PlayerDTO struct {
	Car                  uint32                    `json:"car" required:"true"`
	Throttle             WireQuality[jsonx.F64]    `json:"throttle,omitzero" signal:"pedals"`
	Brake                WireQuality[jsonx.F64]    `json:"brake,omitzero" signal:"pedals"`
	Clutch               WireQuality[jsonx.F64]    `json:"clutch,omitzero" signal:"clutch"`
	Steering             WireQuality[jsonx.F64]    `json:"steering,omitzero" signal:"steering"`
	Gear                 WireQuality[int8]         `json:"gear,omitzero" signal:"powertrain"`
	SpeedMps             WireQuality[jsonx.F64]    `json:"speed_mps,omitzero" signal:"powertrain"`
	EngineSpeedRadS      WireQuality[jsonx.F64]    `json:"engine_speed_rad_s,omitzero" signal:"powertrain"`
	FuelLevelL           WireQuality[jsonx.F64]    `json:"fuel_level_l,omitzero" signal:"fuel_level"`
	FuelCapacityL        WireQuality[jsonx.F64]    `json:"fuel_capacity_l,omitzero" signal:"fuel_level"`
	FuelPerLapL          WireQuality[jsonx.F64]    `json:"fuel_per_lap_l,omitzero" signal:"fuel_estimate"`
	FuelLapsLeft         WireQuality[jsonx.F64]    `json:"fuel_laps_left,omitzero" signal:"fuel_estimate"`
	FuelHistory          []FuelLapDTO              `json:"fuel_history,omitempty" signal:"fuel_estimate"`
	DeltaBestS           WireQuality[jsonx.F64]    `json:"delta_best_s,omitzero" signal:"delta"`
	PitLimiterActive     WireQuality[bool]         `json:"pit_limiter_active,omitzero" signal:"pit_status"`
	PitStopStopped       WireQuality[bool]         `json:"pit_stop_stopped,omitzero" signal:"pit_status"`
	PitLossS             WireQuality[jsonx.F64]    `json:"pit_loss_s,omitzero" absent:"true" signal:"pit_status"`
	FuelEnergy           WireQuality[jsonx.F64]    `json:"fuel_energy,omitzero" absent:"true" signal:"fuel_level"`
	FuelEnergyPerLap     WireQuality[jsonx.F64]    `json:"fuel_energy_per_lap,omitzero" absent:"true" signal:"fuel_estimate"`
	FuelLapProjectionL   WireQuality[jsonx.F64]    `json:"fuel_lap_projection_l,omitzero" absent:"true" signal:"fuel_estimate"`
	PitRefuelTargetL     WireQuality[jsonx.F64]    `json:"pit_refuel_target_l,omitzero" absent:"true" signal:"pit_status"`
	PitRefuelAddedL      WireQuality[jsonx.F64]    `json:"pit_refuel_added_l,omitzero" absent:"true" signal:"pit_status"`
	PitServiceRemainingS WireQuality[jsonx.F64]    `json:"pit_service_remaining_s,omitzero" absent:"true" signal:"pit_status"`
	PitTyres             WireQuality[uint8]        `json:"pit_tyres,omitzero" absent:"true" signal:"pit_status"`
	StintLaps            WireQuality[uint32]       `json:"stint_laps,omitzero" absent:"true" signal:"pit_status"`
	StintElapsedS        WireQuality[jsonx.F64]    `json:"stint_elapsed_s,omitzero" absent:"true" signal:"pit_status"`
	DeltaOptimalS        WireQuality[jsonx.F64]    `json:"delta_optimal_s,omitzero" absent:"true" signal:"delta"`
	DeltaLeaderS         WireQuality[jsonx.F64]    `json:"delta_leader_s,omitzero" absent:"true" signal:"delta"`
	LapInvalid           WireQuality[bool]         `json:"lap_invalid,omitzero" absent:"true" signal:"delta"`
	DamageAero           WireQuality[jsonx.F64]    `json:"damage_aero,omitzero" signal:"damage"`
	DamageBody           WireQuality[jsonx.F64]    `json:"damage_body,omitzero" signal:"damage"`
	DamageSuspension     WireQuality[jsonx.F64]    `json:"damage_suspension,omitzero" signal:"damage"`
	DamageTyreWear       [4]WireQuality[jsonx.F64] `json:"damage_tyre_wear,omitzero" signal:"damage"`
}

type StartPhaseDTO string

const (
	StartPhaseDTOGrid      StartPhaseDTO = "grid"
	StartPhaseDTOFormation StartPhaseDTO = "formation"
	StartPhaseDTOCountdown StartPhaseDTO = "countdown"
	StartPhaseDTORacing    StartPhaseDTO = "racing"
)

func (StartPhaseDTO) variants() []string {
	return []string{string(StartPhaseDTOGrid), string(StartPhaseDTOFormation), string(StartPhaseDTOCountdown), string(StartPhaseDTORacing)}
}

func (v *SnapshotDTO) UnmarshalJSON(data []byte) error { return decode(data, v, false) }
