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
	SessionClock Capability
	Positions    Capability
	LapTimes     Capability
	Gaps         Capability
	PitStatus    Capability
	Flags        Capability
	Spatial      Capability // posición en pista de los coches (radar)
	DriverInputs Capability // acelerador, freno y embrague
	Powertrain   Capability // marcha, velocidad y régimen
	Fuel         Capability
	Delta        Capability // delta frente a la mejor vuelta propia
	Sectors      Capability
	LapProgress  Capability
	Weather      Capability
	Damage       Capability
}
