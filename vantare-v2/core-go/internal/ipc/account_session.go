package ipc

type AuthorityLink struct {
	Pipe  string `json:"pipe" required:"true"`
	Image string `json:"image" required:"true"`
}

type AccountGeneration string

type AccountObservation struct {
	Generation AccountGeneration `json:"generation" required:"true"`
	Policy     Policy            `json:"policy" required:"true"`
}

func (v *AccountObservation) UnmarshalJSON(data []byte) error {
	type wire AccountObservation
	return decodeObject(data, (*wire)(v), true)
}

type AccountControlResponse struct {
	Version     uint32              `json:"version" required:"true"`
	Sequence    uint64              `json:"sequence" required:"true"`
	Observation *AccountObservation `json:"observation"`
}

func (v *AccountControlResponse) UnmarshalJSON(data []byte) error {
	type wire AccountControlResponse
	return decodeObject(data, (*wire)(v), true)
}
