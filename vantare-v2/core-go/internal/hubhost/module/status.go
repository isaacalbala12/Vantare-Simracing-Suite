package module

// LinkState es el estado de un enlace con el núcleo.
type LinkState string

const (
	Connected    LinkState = "connected"
	Incompatible LinkState = "incompatible"
	Unavailable  LinkState = "unavailable"
)

// AccessView son las capacidades copiadas de una Policy vigente del núcleo.
type AccessView struct {
	Verified bool `json:"verified"`
	Blocked  bool `json:"blocked"`
	Tester   bool `json:"tester"`
	Calendar bool `json:"calendar"`
	Engineer bool `json:"engineer"`
	Strategy bool `json:"strategy"`
	Analysis bool `json:"analysis"`
}

// CoreStatus es comparable: AccountGeneration vacía es null.
type CoreStatus struct {
	AccountGeneration Generation `json:"accountGeneration"`
	Photos            LinkState  `json:"photos"`
	Rights            LinkState  `json:"rights"`
	Services          LinkState  `json:"services"`
	Access            AccessView `json:"access"`
	Live              bool       `json:"live"`
}

// Generation es un Option<String>: "" se escribe null.
type Generation string

func (g Generation) MarshalJSON() ([]byte, error) {
	if g == "" {
		return []byte("null"), nil
	}
	return []byte(`"` + string(g) + `"`), nil // hexadecimal: nada que escapar
}

func (g *Generation) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*g = ""
		return nil
	}
	if len(data) < 2 || data[0] != '"' {
		return &Error{Kind: "rejected"}
	}
	*g = Generation(data[1 : len(data)-1])
	return nil
}

// CloseReason dice por qué se cierra el Hub.
type CloseReason string

const (
	CloseRestart    CloseReason = "restart"
	CloseWindow     CloseReason = "window"
	CloseLive       CloseReason = "live"
	CloseControlEOF CloseReason = "controlEof"
)
