package domain

// Capability es el nivel de una señal. Los niveles están anidados y ordenados.
type Capability uint8

const (
	CapabilityUnsupported Capability = iota // el simulador no la ofrece
	CapabilitySupported                     // la ofrece, pero ahora no hay dato
	CapabilityWithData                      // hay dato, pero no fresco
	CapabilityFresh                         // hay dato fresco
)

// Capabilities son las que declara el adaptador.
type Capabilities struct {
	SessionClock Capability `json:"session_clock" required:"true"`
	Positions    Capability `json:"positions" required:"true"`
	LapTimes     Capability `json:"lap_times" required:"true"`
	Gaps         Capability `json:"gaps" required:"true"`
	PitStatus    Capability `json:"pit_status" required:"true"`
	Flags        Capability `json:"flags" required:"true"`
	Spatial      Capability `json:"spatial" required:"true"`       // posición en pista de los coches (radar)
	DriverInputs Capability `json:"driver_inputs" required:"true"` // acelerador, freno y embrague
	Powertrain   Capability `json:"powertrain" required:"true"`    // marcha, velocidad y régimen
	Fuel         Capability `json:"fuel" required:"true"`
	Delta        Capability `json:"delta" required:"true"` // delta frente a la mejor vuelta propia
	Sectors      Capability `json:"sectors" required:"true"`
	LapProgress  Capability `json:"lap_progress" required:"true"`
	Weather      Capability `json:"weather" required:"true"`
	Damage       Capability `json:"damage" required:"true"`
}
