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
	ID   DriverID
	Name string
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

// RanksByBestLap: todo lo que no es carrera se mide por mejor vuelta (#1564).
func (k SessionKind) RanksByBestLap() bool { return k.Tag != SessionKindRace }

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
	StartedAtS           Quality[float64] // inicio real confirmado
	FinishedAtS          Quality[float64] // final real confirmado
	ScheduledEndS        Quality[float64] // fin programado
	StartPhase           Quality[StartPhase]
	DistanceToStartLineM Quality[float64] // longitudinal, en pista
	NextKind             Quality[SessionKind]
	NextStartsAtS        Quality[float64]
}

type Session struct {
	ID            SessionID // cambia con cada sesión nueva del simulador
	Kind          Quality[SessionKind]
	State         Quality[SessionState]
	ElapsedS      Quality[float64]
	RemainingS    Quality[float64]
	TrackName     Quality[string]
	LapsRemaining Quality[uint32] // normalmente Estimated
	LapsTotal     Quality[uint32] // Unavailable si es por tiempo
	TrackLengthM  Quality[float64]
	Timing        SessionTiming
	Weather       Weather
}

type Weather struct {
	AirTemperatureK   Quality[float64]
	TrackTemperatureK Quality[float64]
	WindSpeedMps      Quality[float64]
	WindDirectionRad  Quality[float64] // procedencia: 0 = norte, horario, [0, 2π)
	Rain              Quality[float64]
	TrackWetness      Quality[float64]
	PressurePa        Quality[float64]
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
	XM     float64
	YM     float64
	YawRad float64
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
	ID            CarID
	Number        string // como se muestra ("7", "07", "A3")
	Vehicle       string // modelo según la fuente; vacío si no lo publica
	Driver        Driver
	Class         *Class // nil si el simulador no informa de clases
	Position      Quality[uint32]
	ClassPosition Quality[uint32]
	Laps          Quality[uint32]
	LastLapS      Quality[float64]
	BestLapS      Quality[float64]
	EstimatedLapS Quality[float64] // predicción nativa, nunca medida
	LastSectorsS  []Quality[float64]
	GapLeader     Quality[Gap]
	GapAhead      Quality[Gap]
	// Gaps dentro de la clase.
	GapClassLeader Quality[Gap]
	GapClassAhead  Quality[Gap]
	RelativeS      Quality[float64] // positivo = rival delante en pista
	RelativeLaps   Quality[int32]
	LapDistanceM   Quality[float64]
	LapElapsedS    Quality[float64]
	CurrentSector  Quality[uint8] // desde 0
	InPits         Quality[bool]
	Pose           Quality[Pose]
	VelocityMps    Quality[[2]float64] // nativa, plano del mundo
	// PendingPenalties: Reliable es el contador nativo; Estimated, un mínimo.
	PendingPenalties     Quality[uint32]
	GridPosition         Quality[uint32]
	PitStops             Quality[uint32]
	TyreCompound         Quality[TyreCompound]
	BestSectorsS         []Quality[float64]
	CurrentSectorsS      []Quality[float64]
	DriverRating         Quality[DriverRating]
	SafetyRating         Quality[float64] // 0–100
	RelativeTrendSPerLap Quality[float64] // negativo = se acerca
}

// Telemetry es la del coche del jugador.
type Telemetry struct {
	Throttle        Quality[float64]
	Brake           Quality[float64]
	Clutch          Quality[float64]
	Steering        Quality[float64] // -1..1, negativo = izquierda
	Gear            Quality[int8]    // -1 atrás, 0 punto muerto
	SpeedMps        Quality[float64]
	EngineSpeedRadS Quality[float64]
}

// FuelLap es una vuelta medida; Ok=false es una plaza vacía.
type FuelLap struct {
	Lap    uint32
	Liters float64
	Ok     bool
}

type Fuel struct {
	LevelL    Quality[float64]
	CapacityL Quality[float64]
	PerLapL   Quality[float64] // lo deriva el núcleo
	LapsLeft  Quality[float64] // lo deriva el núcleo
	// History: últimas diez vueltas medidas, de antigua a reciente; las plazas
	// vacías al final. Son medidas históricas: no caducan.
	History        [10]FuelLap
	Energy         Quality[float64] // energía virtual restante (#1497)
	EnergyPerLap   Quality[float64]
	LapProjectionL Quality[float64]
}

// PitService es la parada en curso del jugador.
type PitService struct {
	RefuelTargetL Quality[float64]
	RefuelAddedL  Quality[float64]
	RemainingS    Quality[float64]
	Tyres         Quality[uint8] // 0–4
}

// Stint actual del jugador, desde la última salida de boxes.
type Stint struct {
	Laps     Quality[uint32]
	ElapsedS Quality[float64]
}

type Damage struct {
	Aero       Quality[float64] // integridad: 1 = intacto
	Body       Quality[float64]
	Suspension Quality[float64]
	TyreWear   [4]Quality[float64] // goma restante: DI, DD, TI, TD
}

type Player struct {
	Car              CarID
	Telemetry        Telemetry
	Fuel             Fuel
	Damage           Damage
	DeltaBestS       Quality[float64] // negativo = más rápido
	PitLimiterActive Quality[bool]
	PitStopStopped   Quality[bool]
	PitLossS         Quality[float64]
	PitService       PitService
	Stint            Stint
	DeltaOptimalS    Quality[float64]
	DeltaLeaderS     Quality[float64]
	LapInvalid       Quality[bool]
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
	SourceState      SourceState
	DrivingSituation DrivingSituation
	Capabilities     Capabilities
	Session          Session
	Flags            Quality[[]Flag]
	Cars             []Car
	Player           *Player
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
	Epoch    uint64
	Sequence uint64
	Origin   Origin
	State    State
}

func DefaultSnapshot() Snapshot { return Snapshot{Origin: DefaultOrigin()} }

// Observation es lo que un adaptador produce en cada lectura.
type Observation struct {
	Origin Origin
	State  State
}

func DefaultObservation() Observation { return Observation{Origin: DefaultOrigin()} }
