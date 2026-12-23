// Package shortcuts proyecta los atajos de los perfiles. Leerlos nunca registra
// ni lanza nada.
package shortcuts

import (
	"cmp"
	"encoding/json"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/launcher"
)

// Profile es un atajo y su estado de registro: unconfirmed, registered,
// inactive o error.
type Profile struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Hotkey string `json:"hotkey"`
	State  string `json:"state"`
}

// View es ShortcutsView.
type View struct {
	Profiles  []Profile `json:"profiles"`
	Protected bool      `json:"protected"`
}

const maxDocument = 5 << 20 // files::MAX_DOCUMENT

// Value es la respuesta de shortcuts.get.
type Value struct {
	Value View `json:"value"`
}

// Sibling es la ruta hermana de los ajustes del lanzador con otra extensión
// ("resident-status.json", "resident-request.json").
func Sibling(settings, extension string) string {
	return strings.TrimSuffix(settings, filepath.Ext(settings)) + "." + extension
}

// ReadStatus es el estado del residente, solo si es reciente.
func ReadStatus(settings string, now time.Time) *ipc.LauncherStatus {
	file, err := files.OpenShared(Sibling(settings, "resident-status.json"))
	if err != nil {
		return nil
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, ipc.MaxStatusBytes+1))
	var status ipc.LauncherStatus
	if err != nil || len(data) > ipc.MaxStatusBytes || json.Unmarshal(data, &status) != nil || !Fresh(&status, now) {
		return nil
	}
	return &status
}

// Fresh: escrito en los últimos 3 s por un residente de esta versión.
func Fresh(status *ipc.LauncherStatus, now time.Time) bool {
	age := now.UnixMilli() - int64(status.UpdatedMs)
	return status.Version == ipc.LauncherVersion && age >= 0 && age < 3000
}

// State es el registro de un perfil con su combinación exacta.
func State(id, hotkey string, status *ipc.LauncherStatus) string {
	if status != nil {
		for _, item := range status.Profiles {
			if item.Profile == id && item.Hotkey == hotkey {
				switch {
				case item.Error != nil:
					return "error"
				case item.Registered:
					return "registered"
				}
				return "inactive"
			}
		}
	}
	return "unconfirmed"
}

// Project lista los perfiles con atajo, por nombre.
func Project(document launcher.Document, status *ipc.LauncherStatus) View {
	view := View{Profiles: []Profile{}}
	for _, p := range document.Profiles {
		if p.Hotkey != "" {
			view.Profiles = append(view.Profiles, Profile{p.ID, p.Name, p.Hotkey, State(p.ID, p.Hotkey, status)})
		}
	}
	slices.SortStableFunc(view.Profiles, func(a, b Profile) int { return cmp.Compare(a.Name, b.Name) })
	return view
}

// Read lee el documento del lanzador sin tocarlo.
func Read(files module.Files, path string, now time.Time) View {
	protected := View{Profiles: []Profile{}, Protected: true}
	data, err := files.ReadOptional(path, maxDocument)
	if err != nil {
		return protected
	}
	if data == nil {
		return View{Profiles: []Profile{}}
	}
	document, err := launcher.DocumentFromBytes(data)
	if err != nil {
		return protected
	}
	return Project(document, ReadStatus(path, now))
}

// Module atiende shortcuts.get.
type Module struct {
	Files module.Files
	Path  string // ajustes del lanzador
}

func (Module) Methods() []string { return []string{"shortcuts.get"} }
func (Module) Topics() []string  { return nil }

func (m Module) Request(h module.Host, _ uint32, _ string, params json.RawMessage) (any, error) {
	if err := module.Decode(params, &struct{}{}, "method"); err != nil {
		return nil, err
	}
	return Value{Read(m.Files, m.Path, h.Now())}, nil
}
