package launcher

import (
	"bytes"
	"slices"
	"strings"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/shortcuts"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/files"
	engine "vantare/core/internal/launcher"
)

// Queued: la orden está en el buzón, no que la cadena haya terminado.
type Queued struct {
	Kind    string        `json:"kind"`
	Request ipc.RequestID `json:"request"`
}

func queued(request ipc.RequestID) Queued { return Queued{"queued", request} }

// checkLaunch exige discovery de esta revisión y un perfil con todos sus pasos
// disponibles.
func (r *reader) checkLaunch(document *engine.Document, id, revision string) error {
	found := r.discovered(revision)
	if found == nil {
		return module.ErrBusy
	}
	profile, err := findProfile(document, id)
	if err != nil {
		return err
	}
	if len(profile.Steps) == 0 || len(profile.MissingSteps(found)) > 0 {
		return module.ErrDenied
	}
	return nil
}

// launchable abre el documento en la revisión mostrada y valida el perfil.
func (r *reader) launchable(id, revision string) ([]byte, error) {
	data, document, err := Open(r.path)
	switch {
	case err != nil:
		return nil, err
	case data == nil:
		return nil, module.ErrProtected
	case Revision(data) != revision:
		return nil, errConflict
	}
	return data, r.checkLaunch(&document, id, revision)
}

// launch es launch-v1: sin capacidades del residente.
func (r *reader) launch(core module.CoreStatus, id, revision string) error {
	if core.Rights != module.Connected || !core.Access.Verified || core.Access.Blocked || core.Live || !validID(id) {
		return module.ErrDenied
	}
	data, err := r.launchable(id, revision)
	if err != nil {
		return err
	}
	status := shortcuts.ReadStatus(r.path, r.now())
	if status == nil {
		return module.ErrCoreUnavailable
	}
	if status.Running {
		return module.ErrBusy
	}
	// Se relee justo antes de encolar. No es atómico con el residente (#2028).
	latest, err := files.ReadOptional(r.path, files.MaxDocument)
	if err != nil {
		return module.ErrIO
	}
	if !bytes.Equal(latest, data) {
		return errConflict
	}
	return Enqueue(r.path, ipc.LauncherRequest{Launch: &ipc.LauncherRequestLaunch{Profile: id}})
}

// launchChecked encola launch-v2 atada a la cuenta y, si instance no va vacía,
// al residente que había al armarla.
func (r *reader) launchChecked(observation *ipc.AccountObservation, armed ipc.AccountGeneration, id, revision, instance string) (Queued, error) {
	switch {
	case observation == nil:
		return Queued{}, module.ErrCoreUnavailable
	case observation.Generation != armed || !observation.Policy.PermitsLaunch(uint64(r.now().UnixMilli())) || !validID(id):
		return Queued{}, module.ErrDenied
	}
	if _, err := r.launchable(id, revision); err != nil {
		return Queued{}, err
	}
	status := shortcuts.ReadStatus(r.path, r.now())
	if status == nil {
		return Queued{}, module.ErrCoreUnavailable
	}
	extension := status.Extension
	switch {
	case extension == nil:
		return Queued{}, module.ErrUnsupported
	case instance != "" && string(extension.Instance) != instance:
		return Queued{}, module.ErrCoreUnavailable
	case !slices.Contains(extension.Capabilities, ipc.CapabilityRevisionCheckedLaunch):
		return Queued{}, module.ErrUnsupported
	case status.Running:
		return Queued{}, module.ErrBusy
	}
	request, err := NewRequestID()
	if err != nil {
		return Queued{}, err
	}
	err = Enqueue(r.path, ipc.LauncherRequest{LaunchChecked: &ipc.LaunchChecked{
		Request: request, Instance: extension.Instance, Profile: id, Revision: revision, Account: armed,
	}})
	if err != nil {
		return Queued{}, err
	}
	return queued(request), nil
}

// generation valida una generación de cuenta recibida.
func generation(text string) (ipc.AccountGeneration, error) {
	if len(text) != 64 || strings.Trim(text, "0123456789abcdef") != "" {
		return "", module.ErrDenied
	}
	return ipc.AccountGeneration(text), nil
}

// LaunchForInstance es el lanzamiento programado del Calendario.
func (m *Module) LaunchForInstance(observation *ipc.AccountObservation, armed ipc.AccountGeneration, profile, revision, instance string) (Queued, error) {
	return m.reader.launchChecked(observation, armed, profile, revision, instance)
}

// View es la vista actual, con discovery.
func (m *Module) View() View { return m.reader.view() }

// Now deja fijar el reloj de la sesión a quien monte el módulo.
func (m *Module) Now(now func() time.Time) { m.reader.now = now }
