package updates

import (
	"errors"

	"golang.org/x/sys/windows"
)

// busy: otro tiene un archivo o el cerrojo. No dice nada de la instalación, así
// que nadie vuelve atrás ni pide reparar por ello.
func busy(err error) bool {
	return errors.Is(err, ErrBusy) ||
		errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
		errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}

// ErrBusy: otra operación de la instalación, o quien tiene abierto un archivo.
var ErrBusy = errors.New("Hay otra operación de la instalación en curso")

// Installed es la generación activa tal como la valida el instalador
// (Installation::read).
type Installed struct {
	Generation, Data, Version, Channel string
	Engine                             uint32
}

// Start es lo que el instalador dice que se arranque.
type Start struct {
	// Action: "start" (la sesión de Generation), "open" (ya hay una: pedirle el
	// Hub) o "repair".
	Action, Generation, Reason string
	// Trial: la versión aún no ha abierto nunca.
	Trial bool
}

// InstallEngine es la frontera con el instalador en Rust (native/installer), que
// conserva la validación, el inventario, qué versión arranca y el registro de
// Windows. La implementa Motor.
type InstallEngine interface {
	// OpenRoot: engine::write_fs::open_root(root, false).
	OpenRoot(root string) (string, error)
	// Active: engine::Installation::read.
	Active(root string) (Installed, error)
	// Boot: boot::boot. Si falla, no ha cambiado nada.
	Boot(root string) (Start, error)
	// Previous: boot::previous, la versión anterior y el día de sus datos; vacía
	// si no hay a qué volver. Con back, vuelve a ella.
	Previous(root string, back bool) (version, date string, err error)
	// Started: boot::started, se ha lanzado la sesión de generation.
	Started(root, generation string) error
	// Opened: boot::opened, esa sesión ha publicado su testigo.
	Opened(root, generation string) error
	// Closed: boot::closed, el usuario la cerró con el Hub ya abierto.
	Closed(root, generation string) error
	// SyncRegistration: shell::sync_running_with_context.
	SyncRegistration(root string) error
	// AdoptRecordings: operations::adopt_recordings(Duplicates::Keep); devuelve
	// ErrBusy si otro tiene el cerrojo.
	AdoptRecordings(root, generation string) error
	// LogOnce: write_fs::log_once.
	LogOnce(root, note string)
	// Expand: package::expand; verifica la huella del ZIP y el inventario y
	// devuelve el manifiesto y el tamaño de cada archivo.
	Expand(root, archive, sha256, destination, channel string) (Installed, []uint64, error)
	// RemoveOwnedTree: write_fs::remove_owned_tree.
	RemoveOwnedTree(root, path string) error
	// Update: operations::update sin reparar; verifica de nuevo el paquete y
	// deja la versión anterior si algo falla o se corta.
	Update(root, archive string, offer Offer) error
}
