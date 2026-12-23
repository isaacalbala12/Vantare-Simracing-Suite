package ipc

type AuthorityLink struct {
	Pipe  string `json:"pipe" required:"true"`
	Image string `json:"image" required:"true"`
}

type AccountGeneration string

type AccountObservation struct {
	Generation AccountGeneration `json:"generation" required:"true"`
	Policy     Policy            `json:"policy" required:"true"`
	// Person es la misma para la misma cuenta aunque el núcleo se relance; la
	// generación no. Es una huella sin datos personales: no autoriza nada y solo
	// sirve para saber si lo que se tenía a medias es de quien está ahora.
	Person string `json:"person,omitempty"`
}

func (v *AccountObservation) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type AccountControlResponse struct {
	Version     uint32              `json:"version" required:"true"`
	Sequence    uint64              `json:"sequence" required:"true"`
	Observation *AccountObservation `json:"observation"`
}

func (v *AccountControlResponse) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }
