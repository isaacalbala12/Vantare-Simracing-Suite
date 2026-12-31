package domain

import "time"

// Identidades estables durante la sesión; las asigna el adaptador.
type (
	CarID     uint32
	DriverID  uint32
	ClassID   uint32
	SessionID uint64
)

type Driver struct {
	ID   DriverID `json:"driver_id" signal:"cars"`
	Name string   `json:"driver_name" signal:"cars"`
}

type Class struct {
	ID   ClassID
	Name string
}

// SessionKindTag es la variante de SessionKind.
type SessionKindTag uint8

const (
	SessionKindPractice SessionKindTag = iota
	SessionKindQualifying
	SessionKindRace
	SessionKindOther
)

// SessionKind es el tipo de sesión. Other conserva el valor original y solo se
// usa con Tag == SessionKindOther.
type SessionKind struct {
	Tag   SessionKindTag
	Other string
}

type SessionState uint8

const (
	SessionStatePreparing SessionState = iota // antes de la salida
	SessionStateRunning
	SessionStateInterrupted // bandera roja, neutralización
	SessionStateFinished
)

type StartPhase uint8

const (
	StartPhaseGrid StartPhase = iota
	StartPhaseFormation
	StartPhaseCountdown
	StartPhaseRacing
)

// SessionTiming: todos los instantes usan el reloj de sesión.
type SessionTiming struct {
	StartedAtS           Quality[float64]     `json:"started_at_s" signal:"session_info"`    // inicio real confirmado
	FinishedAtS          Quality[float64]     `json:"finished_at_s" signal:"session_info"`   // final real confirmado
	ScheduledEndS        Quality[float64]     `json:"scheduled_end_s" signal:"session_info"` // fin programado
	StartPhase           Quality[StartPhase]  `json:"start_phase" signal:"session_info"`
	DistanceToStartLineM Quality[float64]     `json:"distance_to_start_line_m" signal:"session_info"` // longitudinal, en pista
	NextKind             Quality[SessionKind] `json:"next_kind" signal:"session_info"`
	NextStartsAtS        Quality[float64]     `json:"next_starts_at_s" signal:"session_info"`
}

// Fases de la sesión que usa el núcleo (mGamePhase de rFactor 2 y LMU).
const (
	PhaseGreen            = 5
	PhaseFullCourseYellow = 6 // amarilla general o coche de seguridad
)

type Session struct {
	ID         SessionID             `json:"id" required:"true"` // cambia con cada sesión nueva del simulador
	Kind       Quality[SessionKind]  `json:"kind" signal:"session_info"`
	State      Quality[SessionState] `json:"state" signal:"session_info"`
	ElapsedS   Quality[float64]      `json:"elapsed_s" signal:"session_clock"`
	RemainingS Quality[float64]      `json:"remaining_s" signal:"session_clock"`
	TrackName  Quality[string]       `json:"track_name" signal:"track_name"`
	// LapsRemaining son las del piloto, contando la que está en curso, por exceso.
	LapsRemaining Quality[uint32]  `json:"laps_remaining" signal:"laps_remaining"`
	LapsTotal     Quality[uint32]  `json:"laps_total" signal:"session_info"` // Unavailable si es por tiempo
	TrackLengthM  Quality[float64] `json:"track_length_m" signal:"track_length"`
	Timing        SessionTiming    `flat:"true"`
	Weather       Weather          `flat:"true"`
	// GamePhase es la fase que declara la fuente (mGamePhase); 0, desconocida.
	// No viaja por IPC: la usan los consumos y el stint.
	GamePhase uint8 `json:"-"`
	// MissingPosition es la primera posición de la general que falta porque el
	// adaptador descartó una fila; 0 = parrilla completa. Tampoco viaja.
	MissingPosition uint32 `json:"-"`
}

type Weather struct {
	AirTemperatureK   Quality[float64] `json:"weather_air_temperature_k" signal:"weather"`
	TrackTemperatureK Quality[float64] `json:"weather_track_temperature_k" signal:"weather"`
	WindSpeedMps      Quality[float64] `json:"weather_wind_speed_mps" signal:"weather"`
	WindDirectionRad  Quality[float64] `json:"weather_wind_direction_rad" signal:"weather"` // procedencia: 0 = norte, horario, [0, 2π)
	Rain              Quality[float64] `json:"weather_rain" signal:"weather"`
	TrackWetness      Quality[float64] `json:"weather_track_wetness" signal:"weather"`
	PressurePa        Quality[float64] `json:"weather_pressure_pa" signal:"weather"`
}

type GapKind uint8

const (
	GapKindTime GapKind = iota
	GapKindLaps
)

// Gap es la distancia a otro coche: Seconds o Count según Kind.
type Gap struct {
	Kind    GapKind
	Seconds float64
	Count   uint32
}

func GapTime(seconds float64) Gap { return Gap{Kind: GapKindTime, Seconds: seconds} }
func GapLaps(count uint32) Gap    { return Gap{Kind: GapKindLaps, Count: count} }

// Pose en el plano del suelo: ejes derechos, metros; YawRad antihorario desde +x.
type Pose struct {
	XM     float64 `json:"x_m" required:"true"`
	YM     float64 `json:"y_m" required:"true"`
	YawRad float64 `json:"yaw_rad" required:"true"`
}

type DriverRating uint8

const (
	DriverRatingBronze DriverRating = iota
	DriverRatingSilver
	DriverRatingGold
	DriverRatingPlatinum
)

type TyreCompound uint8

const (
	TyreCompoundSoft TyreCompound = iota
	TyreCompoundMedium
	TyreCompoundHard
	TyreCompoundWet
)

type Car struct {
	ID            CarID              `json:"id" required:"true"`
	Number        string             `json:"number" signal:"cars"`  // como se muestra ("7", "07", "A3")
	Vehicle       string             `json:"vehicle" signal:"cars"` // modelo según la fuente; vacío si no lo publica
	Driver        Driver             `flat:"true"`
	Class         *Class             `json:"class" signal:"cars"` // nil si el simulador no informa de clases
	Position      Quality[uint32]    `json:"position" signal:"positions"`
	ClassPosition Quality[uint32]    `json:"class_position" signal:"positions"`
	Laps          Quality[uint32]    `json:"laps" signal:"lap_count"`
	LastLapS      Quality[float64]   `json:"last_lap_s" signal:"lap_times"`
	BestLapS      Quality[float64]   `json:"best_lap_s" signal:"lap_times"`
	EstimatedLapS Quality[float64]   `json:"estimated_lap_s" signal:"lap_times"` // predicción nativa, nunca medida
	LastSectorsS  []Quality[float64] `json:"last_sectors_s" signal:"sectors"`
	GapLeader     Quality[Gap]       `json:"gap_leader" signal:"gaps"`
	GapAhead      Quality[Gap]       `json:"gap_ahead" signal:"gaps"`
	// Gaps dentro de la clase.
	GapClassLeader Quality[Gap]     `json:"gap_class_leader" signal:"class_gaps"`
	GapClassAhead  Quality[Gap]     `json:"gap_class_ahead" signal:"class_gaps"`
	RelativeS      Quality[float64] `json:"relative_s" signal:"relative"` // positivo = rival delante en pista
	RelativeLaps   Quality[int32]   `json:"relative_laps" signal:"relative"`
	LapDistanceM   Quality[float64] `json:"lap_distance_m" signal:"lap_progress"`
	LapElapsedS    Quality[float64] `json:"lap_elapsed_s" signal:"lap_progress"` // cronómetro: reloj de sesión − inicio de la vuelta
	// TrackTimeS es la estimación de la fuente del tiempo de vuelta que
	// corresponde a la posición, en la escala de EstimatedLapS de este coche.
	// No es un cronómetro (un coche parado no la mueve) y no viaja por IPC.
	TrackTimeS Quality[float64] `json:"-"`
	// Done dice que este coche ya terminó: vio la bandera a cuadros o está
	// retirado. No viaja por IPC.
	Done          bool                `json:"-"`
	CurrentSector Quality[uint8]      `json:"current_sector" signal:"sectors"` // desde 0
	InPits        Quality[bool]       `json:"in_pits" signal:"pit_status"`
	Pose          Quality[Pose]       `json:"pose" signal:"spatial"`
	VelocityMps   Quality[[2]float64] `json:"velocity_mps" signal:"velocity"` // nativa, plano del mundo
	// PendingPenalties: Reliable es el contador nativo; Estimated, un mínimo.
	PendingPenalties     Quality[uint32]       `json:"pending_penalties" signal:"penalties"`
	GridPosition         Quality[uint32]       `json:"grid_position" absent:"true" signal:"positions"`
	PitStops             Quality[uint32]       `json:"pit_stops" absent:"true" signal:"pit_status"`
	TyreCompound         Quality[TyreCompound] `json:"tyre_compound" absent:"true" signal:"pit_status"`
	BestSectorsS         []Quality[float64]    `json:"best_sectors_s" signal:"sectors"`
	CurrentSectorsS      []Quality[float64]    `json:"current_sectors_s" signal:"sectors"`
	DriverRating         Quality[DriverRating] `json:"driver_rating" absent:"true" signal:"cars"`
	SafetyRating         Quality[float64]      `json:"safety_rating" absent:"true" signal:"cars"`                // 0–100
	RelativeTrendSPerLap Quality[float64]      `json:"relative_trend_s_per_lap" absent:"true" signal:"relative"` // negativo = se acerca
}

// Telemetry es la del coche del jugador.
type Telemetry struct {
	Throttle        Quality[float64] `json:"throttle" signal:"pedals"`
	Brake           Quality[float64] `json:"brake" signal:"pedals"`
	Clutch          Quality[float64] `json:"clutch" signal:"clutch"`
	Steering        Quality[float64] `json:"steering" signal:"steering"` // -1..1, negativo = izquierda
	Gear            Quality[int8]    `json:"gear" signal:"powertrain"`   // -1 atrás, 0 punto muerto
	SpeedMps        Quality[float64] `json:"speed_mps" signal:"powertrain"`
	EngineSpeedRadS Quality[float64] `json:"engine_speed_rad_s" signal:"powertrain"`
}

// FuelLap es una vuelta medida; Ok=false es una plaza vacía.
type FuelLap struct {
	Lap    uint32
	Liters float64
	Ok     bool
}

type Fuel struct {
	LevelL    Quality[float64] `json:"fuel_level_l" signal:"fuel_level"`
	CapacityL Quality[float64] `json:"fuel_capacity_l" signal:"fuel_level"`
	PerLapL   Quality[float64] `json:"fuel_per_lap_l" signal:"fuel_estimate"` // lo deriva el núcleo
	LapsLeft  Quality[float64] `json:"fuel_laps_left" signal:"fuel_estimate"` // lo deriva el núcleo
	// History: últimas diez vueltas medidas, de antigua a reciente; las plazas
	// vacías al final. Son medidas históricas: no caducan.
	History        [10]FuelLap      `json:"fuel_history" signal:"fuel_estimate"`
	Energy         Quality[float64] `json:"fuel_energy" absent:"true" signal:"fuel_level"` // energía virtual restante (#1497)
	EnergyPerLap   Quality[float64] `json:"fuel_energy_per_lap" absent:"true" signal:"fuel_estimate"`
	LapProjectionL Quality[float64] `json:"fuel_lap_projection_l" absent:"true" signal:"fuel_estimate"`
}

// PitService es la parada en curso del jugador.
type PitService struct {
	RefuelTargetL Quality[float64] `json:"pit_refuel_target_l" absent:"true" signal:"pit_status"`
	RefuelAddedL  Quality[float64] `json:"pit_refuel_added_l" absent:"true" signal:"pit_status"`
	RemainingS    Quality[float64] `json:"pit_service_remaining_s" absent:"true" signal:"pit_status"`
	Tyres         Quality[uint8]   `json:"pit_tyres" absent:"true" signal:"pit_status"` // 0–4
}

// Stint actual del jugador, desde la última salida de boxes.
type Stint struct {
	Laps     Quality[uint32]  `json:"stint_laps" absent:"true" signal:"pit_status"`
	ElapsedS Quality[float64] `json:"stint_elapsed_s" absent:"true" signal:"pit_status"`
}

type Damage struct {
	Aero       Quality[float64]    `json:"damage_aero" signal:"damage"` // integridad: 1 = intacto
	Body       Quality[float64]    `json:"damage_body" signal:"damage"`
	Suspension Quality[float64]    `json:"damage_suspension" signal:"damage"`
	TyreWear   [4]Quality[float64] `json:"damage_tyre_wear" signal:"damage"` // goma restante: DI, DD, TI, TD
	// Integridad de la suspensión de cada rueda: DI, DD, TI, TD. Suspension es la peor.
	SuspensionWheels Quality[[4]float64] `json:"damage_suspension_wheels" absent:"true" signal:"damage"`
	// Golpes de las ocho zonas, de 0 (intacta) a 2: anillo desde el morro por el
	// lado izquierdo (delante, delantera izquierda, izquierda, trasera izquierda,
	// detrás, trasera derecha, derecha, delantera derecha). Sin comprobar en pista.
	Zones          Quality[[8]uint8] `json:"damage_zones" absent:"true" signal:"damage"`
	PartDetached   Quality[bool]     `json:"damage_part_detached" absent:"true" signal:"damage"` // en LMU, el alerón trasero
	WheelsDetached Quality[[4]bool]  `json:"damage_wheels_detached" absent:"true" signal:"damage"`
	// Segundos de reparación en boxes que estima LMU. Según TinyPedal es la
	// reparación pedida en el menú: 0 no quiere decir coche intacto.
	RepairS Quality[float64] `json:"damage_repair_s" absent:"true" signal:"damage"`
	// Fichero .veh del coche, sin extensión: identifica su dibujo.
	VehicleFile Quality[string] `json:"damage_vehicle_file" absent:"true" signal:"damage"`
}

type Player struct {
	Car CarID `json:"car" required:"true"`
	// Model es el modelo del coche según la fuente. No viaja por IPC: sirve
	// para guardar el consumo.
	Model            string            `json:"-"`
	Telemetry        Telemetry         `flat:"true"`
	Fuel             Fuel              `flat:"true"`
	Damage           Damage            `flat:"true"`
	DeltaBestS       Quality[float64]  `json:"delta_best_s" signal:"delta"` // negativo = más rápido
	PitLimiterActive Quality[bool]     `json:"pit_limiter_active" signal:"pit_status"`
	PitStopStopped   Quality[bool]     `json:"pit_stop_stopped" signal:"pit_status"`
	PitLossS         Quality[float64]  `json:"pit_loss_s" absent:"true" signal:"pit_status"`
	PitService       PitService        `flat:"true"`
	Stint            Stint             `flat:"true"`
	DeltaOptimalS    Quality[float64]  `json:"delta_optimal_s" absent:"true" signal:"delta"`
	DeltaLeaderS     Quality[float64]  `json:"delta_leader_s" absent:"true" signal:"delta"`
	LapInvalid       Quality[bool]     `json:"lap_invalid" absent:"true" signal:"delta"`
	Strategy         Quality[Strategy] `json:"live_strategy" absent:"true" signal:"live_strategy"` // solo si alguien lo pide
}

type SourceKind uint8

const (
	SourceKindLive SourceKind = iota
	SourceKindReplay
)

// UnknownSimulator es el nombre de cualquier simulador no conocido.
const UnknownSimulator = "unknown"

// KnownSimulator devuelve el nombre de la tabla fija que corresponde a name, o
// "unknown": lo que hace un decodificador con un nombre recibido de fuera.
func KnownSimulator(name string) string {
	switch name {
	case "lmu":
		return "lmu"
	case "acc":
		return "acc"
	}
	return UnknownSimulator
}

// Source dice qué simulador produce los datos. Solo identifica.
// El valor por defecto es DefaultSource(), no Source{}.
type Source struct {
	Simulator string
	Kind      SourceKind
}

func DefaultSource() Source { return Source{Simulator: UnknownSimulator} }

// Origin dice de dónde y cuándo viene un instante. El valor por defecto es
// DefaultOrigin().
type Origin struct {
	Source        Source
	SourceTime    time.Duration // reloj del simulador; solo para restar
	HasSourceTime bool
	ReceivedAt    time.Duration // reloj monotónico del núcleo
}

func DefaultOrigin() Origin { return Origin{Source: DefaultSource()} }

type SourceState uint8

const (
	SourceStateWaiting SourceState = iota
	SourceStateLive
	SourceStatePaused
	SourceStateStale
	SourceStateLost
)

type DrivingSituation uint8

const (
	DrivingSituationUnknown DrivingSituation = iota // nunca oculta
	DrivingSituationOnTrack
	DrivingSituationGarage // señal explícita de garaje
	DrivingSituationPaused
	DrivingSituationReplay
)

func (d DrivingSituation) OffTrack() bool {
	return d == DrivingSituationGarage || d == DrivingSituationPaused || d == DrivingSituationReplay
}

// State es el contenido neutral de un instante.
type State struct {
	SourceState      SourceState      `json:"source_state" required:"true"`
	DrivingSituation DrivingSituation `json:"driving_situation"`
	Capabilities     Capabilities     `json:"capabilities" required:"true"`
	Session          Session          `json:"session" required:"true"`
	Flags            Quality[[]Flag]  `json:"flags" signal:"flags"`
	Cars             []Car            `json:"cars"`
	Player           *Player          `json:"player"`
}

// PlayerCar es el coche del jugador, o nil.
func (s *State) PlayerCar() *Car {
	if s.Player == nil {
		return nil
	}
	for i := range s.Cars {
		if s.Cars[i].ID == s.Player.Car {
			return &s.Cars[i]
		}
	}
	return nil
}

// Snapshot es el estado publicado por el núcleo. Inmutable por convención: para
// cambiar una copia, usa Clone. El valor por defecto es DefaultSnapshot().
type Snapshot struct {
	Epoch    uint64 `json:"epoch" required:"true"`
	Sequence uint64 `json:"sequence" required:"true"`
	Origin   Origin `json:"origin" required:"true"`
	State    State  `json:"state" required:"true"`
}

func DefaultSnapshot() Snapshot { return Snapshot{Origin: DefaultOrigin()} }

// Observation es lo que un adaptador produce en cada lectura.
type Observation struct {
	Origin Origin
	State  State
}

func DefaultObservation() Observation { return Observation{Origin: DefaultOrigin()} }
