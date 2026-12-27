package domain

// Verdict es lo que lee el piloto.
type Verdict uint8

const (
	VerdictNone Verdict = iota // aún no hay consejo: solo el motivo
	VerdictFinish
	VerdictStop
)

// StrategyReason elige la frase que acompaña al consejo o lo sustituye.
type StrategyReason uint8

const (
	StrategyOther  StrategyReason = iota // sin frase propia
	StrategyFuel                         // limita el combustible
	StrategyEnergy                       // limita la energía virtual
	StrategyNoWindow
	StrategyFuelOnly // falta la energía: solo se mira la gasolina
	StrategyFewLaps
	StrategyNeutral
	StrategyRain
	StrategyConfirming
	StrategyLeader // reloj a cero y el líder sin cruzar
	StrategyPits
)

type StrategyConfidence uint8

const (
	ConfidenceIndicative StrategyConfidence = iota
	ConfidenceProbable
	ConfidenceSure
)

type StrategyAlert uint8

const (
	StrategyAlertNone StrategyAlert = iota
	StrategyAlertFinish
	StrategyAlertShort
	StrategyAlertSoon // boxes en dos vueltas
	StrategyAlertNow  // boxes en esta
)

// Strategy es el consejo «llego o no llego», ya listo para enseñarse. Un número
// a cero no se enseña: o no se sabe o contradiría el consejo.
type Strategy struct {
	Verdict      Verdict            `json:"verdict"`
	Held         bool               `json:"held"` // en espera: es el último afirmado, hace AgeS
	Reason       StrategyReason     `json:"reason"`
	Confidence   StrategyConfidence `json:"confidence"`
	Alert        StrategyAlert      `json:"alert"`
	AgeS         float64            `json:"age_s"`
	MarginLaps   float64            `json:"margin_laps"` // las que sobran; negativo, las que faltan
	RaceLaps     uint32             `json:"race_laps"`   // por delante, contando la que está en curso
	FirstStopLap uint32             `json:"first_stop_lap"`
	LastStopLap  uint32             `json:"last_stop_lap"` // 0, sin ventana
	Stops        uint32             `json:"stops"`
	FuelAddL     float64            `json:"fuel_add_l"`
	EnergyAdd    float64            `json:"energy_add"`     // fracción
	SavingPerLap float64            `json:"saving_per_lap"` // fracción que quita una parada
}
