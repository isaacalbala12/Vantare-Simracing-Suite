// Package module es el contrato entre el anfitrión del Hub y cada pantalla.
//
// Para añadir un módulo <m> (ejemplo completo: ../window):
//  1. Paquete internal/hubhost/<m> con un tipo que cumpla [Module] y, si lo
//     necesita, [Ticker], [Subscriber], [Messenger], [Closer] o io.Closer.
//  2. Una struct por parámetros, respuesta y evento, con etiquetas json
//     exactas. Sin "method" ni "topic": los pone el anfitrión. Decimales con
//     jsonx.F64/F32. Puntero = Option de Rust; `strict:"default"` = puede faltar.
//  3. Una prueba con corpustest.Messages(t, "<m>") y corpustest.Roundtrip: cada mensaje de
//     hub-web/src/contract/generated/corpus debe leerse y escribirse igual.
//     Name es el método, el tema o el kind; un nombre sin tipo es un fallo.
//  4. Una línea en cmd/vantare-hub-host/modules.go.
//
// Todas las llamadas llegan en la goroutine de la sesión, una detrás de otra:
// el módulo no necesita cerrojos. El trabajo lento va en una goroutine propia
// (con dueño y cierre) que devuelve el resultado con [Host.Post].
package module

import (
	"encoding/json"
	"time"
)

// Module atiende las peticiones de una pantalla.
type Module interface {
	// Methods y Topics son los nombres que este módulo atiende, sin repetidos
	// entre módulos.
	Methods() []string
	Topics() []string
	// Request responde de una de estas formas:
	//   payload, nil        → "response" (payload: struct u objeto, sin "method")
	//   nil, *Error         → "failure"
	//   *Remote, nil        → pide algo a los servicios; responde Remote.Done
	//   nil, ErrLater       → responderá después con Host.Reply
	// params es el objeto "request" entero: léase con [Decode]. Cualquier otro
	// error cierra la sesión (lo que en Rust es un io::Error).
	Request(h Host, id uint32, method string, params json.RawMessage) (any, error)
}

// Ticker se llama en cada vuelta de la sesión (~100 ms como mucho).
type Ticker interface{ Tick(h Host) error }

// Subscriber recibe la suscripción a uno de sus temas, para mandar el estado actual.
type Subscriber interface {
	Subscribe(h Host, topic string) error
}

// Messenger atiende mensajes del proceso principal que no son "request"
// (pickedExecutable, pickedStrategyFile, reviewContentRequest, reviewDecision).
type Messenger interface {
	Kinds() []string
	Message(h Host, kind string, message json.RawMessage) error
}

// Closer se entera de que se va a cerrar el Hub, antes de avisar a la interfaz:
// contesta lo pendiente. El cierre puede cancelarse, así que no suelta nada de
// lo que la persona tenga; soltar es cosa de io.Closer.
type Closer interface{ Closing(h Host) error }

// Remote es una petición a los servicios del núcleo.
type Remote struct {
	// Kind identifica la operación: mientras hay una en curso, otra del mismo
	// Kind se responde "busy". Vacío = el método.
	Kind string
	// Command es un ipc.ServicesCommand.
	Command any
	// Deferred caduca a los 45 s o si se pierden los servicios (solo Testing).
	Deferred bool
	// Done traduce la respuesta del servicio. err es un *Error. Devuelve lo
	// mismo que Request; para encadenar (Testing), otro *Remote: hereda id y
	// plazo. reply es un ipc.ServicesReply.
	Done func(h Host, reply any, err error) (any, error)
}

// Host es lo que un módulo puede pedirle al anfitrión.
type Host interface {
	// Status es la última observación del núcleo.
	Status() CoreStatus
	// Policy y AccountObservation son control::Policy y
	// account_session::AccountObservation de Rust (paquete ipc); nil sin datos.
	Policy() any
	AccountObservation() any
	Subscribed(topic string) bool
	// Emit manda un evento; payload sin "topic". No mira la suscripción.
	Emit(topic string, payload any) error
	// Send manda otro mensaje al Hub ("reviewContent", "reviewFailure"…).
	Send(kind string, payload any) error
	// Ask encola r ya, para saber si se acepta (un *Error si no). Quien lo use
	// devuelve ErrLater: la respuesta la da r.Done.
	Ask(id uint32, method string, r *Remote) error
	// Core es el enlace con el núcleo, para lo que solo usa un módulo (Inicio,
	// catálogo del Taller…): aserción a una interfaz propia del módulo.
	Core() any
	// Reply contesta una petición que devolvió ErrLater.
	Reply(id uint32, method string, payload any, err error) error
	// Background es una petición de sondeo propia, sin respuesta al Hub.
	Background(command any, done func(h Host, reply any, err error) error) error
	// Post ejecuta f en la goroutine de la sesión. Es lo único que se puede
	// llamar desde otra goroutine; tras cerrar la sesión no hace nada.
	Post(f func(h Host) error)
	RequestClose(reason CloseReason) error
	// Closing: hay un cierre pendiente de respuesta. No se empieza nada nuevo;
	// la interfaz aún puede rechazarlo.
	Closing() bool
	// Observed es el registro de fallos que enseña Diagnóstico.
	Observed() *Observed
	Now() time.Time
}

// Env son las rutas de la sesión (todas absolutas).
type Env struct {
	DataDir    string // hub
	Layout     string
	Launcher   string
	Engineer   string
	Recordings string
}
