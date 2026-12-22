// Package favorite es Ctrl L: usa el buzón del residente; Electron no ve rutas
// ni órdenes.
package favorite

import (
	"errors"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/shortcuts"
	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/launcher"
)

const maxDocument = 5 << 20

// Selected es el favorito que va primero por nombre, o "".
func Selected(document launcher.Document) string {
	id, name, found := "", "", false
	for _, p := range document.Profiles {
		if p.Favorite && (!found || p.Name < name) {
			id, name, found = p.ID, p.Name, true
		}
	}
	return id
}

// Launch pide lanzar el favorito; false si no hay. El error es un *module.Error.
func Launch(files module.Files, path string, core module.CoreStatus, now time.Time) (bool, error) {
	if core.Rights != module.Connected || !core.Access.Verified || core.Access.Blocked || core.Live {
		return false, module.ErrDenied
	}
	data, err := files.ReadOptional(path, maxDocument)
	if err != nil {
		return false, module.ErrIO
	}
	if data == nil {
		return false, nil
	}
	document, err := launcher.DocumentFromBytes(data)
	if err != nil {
		return false, module.ErrProtected
	}
	id := Selected(document)
	if id == "" {
		return false, nil
	}
	status := shortcuts.ReadStatus(path, now)
	switch {
	case status == nil:
		return false, module.ErrCoreUnavailable
	case status.Running:
		return false, module.ErrBusy
	}
	request, err := jsonx.Marshal(ipc.LauncherRequest{Launch: &ipc.LauncherRequestLaunch{Profile: id}})
	if err != nil {
		return false, module.ErrIO
	}
	// Una petición sin recoger no se pisa.
	err = files.Save(shortcuts.Sibling(path, "resident-request.json"), request, nil, module.SaveOptions{Limit: maxDocument})
	if err != nil {
		if errors.Is(err, module.ErrFileBusy) || errors.Is(err, module.ErrFileConflict) {
			return false, module.ErrBusy
		}
		return false, module.ErrIO
	}
	return true, nil
}
