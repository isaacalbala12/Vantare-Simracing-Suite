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

// InstallEngine es la frontera con el instalador en Rust (native/installer), que
// conserva la validación, el inventario, la vuelta atrás y el registro de Windows.
// La implementa Motor.
type InstallEngine interface {
	// OpenRoot: engine::write_fs::open_root(root, false).
	OpenRoot(root string) (string, error)
	// Active: engine::Installation::read.
	Active(root string) (Installed, error)
	// RecoverLauncher: operations::recover_launcher.
	RecoverLauncher(root string) error
	// DiscardStaleBootMarker: operations::discard_stale_boot_marker.
	DiscardStaleBootMarker(root string) (bool, error)
	// Confirm: operations::confirm.
	Confirm(root string) error
	// Rollback: operations::rollback (rejectVersion) o rollback_retryable;
	// restored es falso cuando hay que reparar.
	Rollback(root string, rejectVersion bool) (restored bool, err error)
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
