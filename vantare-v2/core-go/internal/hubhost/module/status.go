package module

import (
	"time"

	"vantare/core/internal/domain"
)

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

// CoreStatus es la observación del núcleo. Compárese con Equal.
type CoreStatus struct {
	AccountGeneration *string    `json:"accountGeneration" strict:"required"`
	Photos            LinkState  `json:"photos"`
	Rights            LinkState  `json:"rights"`
	Services          LinkState  `json:"services"`
	Access            AccessView `json:"access"`
	// Live: conduciendo. Garaje, pausa y repetición no cuentan.
	Live bool `json:"live"`
	// Session: hay una sesión del simulador en marcha, también en el garaje. No
	// sale hacia la interfaz.
	Session bool `json:"-"`
	// Person es la huella estable de la cuenta (ipc.AccountObservation.Person).
	// No sale hacia la interfaz.
	Person string `json:"-"`
}

// Account es la generación de la cuenta, "" sin ella.
func (s CoreStatus) Account() string {
	if s.AccountGeneration == nil {
		return ""
	}
	return *s.AccountGeneration
}

// Owner dice de quién es lo que un módulo guarda entre vueltas: la persona, que
// no cambia al relanzar el núcleo, o la generación si no hay huella. "" mientras
// no se sabe: eso no es otra persona.
func (s CoreStatus) Owner() string {
	if s.Person != "" {
		return s.Person
	}
	return s.Account()
}

// Equal compara por valor.
func (s CoreStatus) Equal(o CoreStatus) bool {
	if (s.AccountGeneration == nil) != (o.AccountGeneration == nil) || s.Account() != o.Account() {
		return false
	}
	s.AccountGeneration, o.AccountGeneration = nil, nil
	return s == o
}

// LiveFrame es una foto completa del núcleo y cuándo llegó.
type LiveFrame struct {
	At       time.Time
	Snapshot *domain.Snapshot
}

// CloseReason dice por qué se cierra el Hub.
type CloseReason string

const (
	CloseRestart    CloseReason = "restart"
	CloseWindow     CloseReason = "window"
	CloseLive       CloseReason = "live"
	CloseControlEOF CloseReason = "controlEof"
)
