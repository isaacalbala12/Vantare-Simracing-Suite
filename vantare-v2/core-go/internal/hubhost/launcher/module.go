package launcher

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"vantare/core/internal/hubhost/favorite"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	engine "vantare/core/internal/launcher"
)

// Module atiende launcher.* salvo lo del residente, el tema "launcher" y la
// elección de ejecutable del proceso principal.
type Module struct {
	reader *reader
	files  module.Files // solo Ctrl L
	picker picker
	keys   stepKeys
	// reserved es el único ID nuevo que un guardado puede crear.
	reserved string
	account  string
}

// New atiende el documento path.
func New(path string, files module.Files) *Module {
	return &Module{reader: &reader{path: path, now: time.Now, discover: systemDiscovery}, files: files}
}

// Close cancela el discovery en curso y lo espera.
func (m *Module) Close() error {
	m.reader.close()
	return nil
}

// Simulators dice a la bienvenida si están LMU y ACC.
func (m *Module) Simulators() (installed [2]bool, scanning bool) {
	view := m.reader.view()
	if found := m.reader.discovered(view.Revision); found != nil {
		lmu := found.App("lmu")
		installed = [2]bool{lmu != nil && lmu.Availability.Installed, found.OnboardingAccInstalled}
	}
	return installed, view.Scanning
}

func (*Module) Methods() []string {
	return []string{
		"launcher.catalog", "launcher.scan", "launcher.app.get", "launcher.app.pick", "launcher.app.save",
		"launcher.app.remove", "launcher.app.favorite", "launcher.profile.delete", "launcher.profile.duplicate",
		"launcher.profile.favorite", "launcher.profile.option", "launcher.trigger", "launcher.profile.prepareDuplicate",
		"launcher.profile.get", "launcher.profile.save", "launcher.get", "launcher.launch", "launcher.launchChecked",
		"launcher.favorite",
	}
}
func (*Module) Topics() []string { return []string{"launcher"} }
func (*Module) Kinds() []string  { return []string{"pickedExecutable"} }

func (m *Module) Subscribe(h module.Host, _ string) error {
	return h.Emit("launcher", valueOf[View]{m.reader.view()})
}

// observeAccount retira las lecturas del editor al cambiar de cuenta.
func (m *Module) observeAccount(h module.Host) bool {
	account := h.Status().Account()
	if account == m.account {
		return false
	}
	m.keys, m.reserved, m.account = stepKeys{}, "", account
	return true
}

func (m *Module) Tick(h module.Host) error {
	m.observeAccount(h)
	if view := m.reader.changed(h.Subscribed("launcher")); view != nil {
		return h.Emit("launcher", valueOf[View]{*view})
	}
	return nil
}

func (m *Module) Message(h module.Host, _ string, message json.RawMessage) error {
	var selection struct {
		ID   uint32  `json:"id"`
		Path *string `json:"path"`
	}
	if err := module.Decode(message, &selection, "kind"); err != nil {
		return err
	}
	value, err := m.picker.complete(selection.ID, selection.Path, h.Now())
	return h.Reply(selection.ID, "launcher.app.pick", valueOf[*PickedApp]{value}, err)
}

type revised struct {
	ID           string `json:"id"`
	BaseRevision string `json:"baseRevision"`
}

type target struct {
	ID *string `json:"id"`
}

// read decodifica los parámetros y sigue con ellos; un parámetro que no es de
// este contrato cierra la sesión.
func read[T any](params json.RawMessage, f func(T) (any, error)) (any, error) {
	var value T
	if err := module.Decode(params, &value, "method"); err != nil {
		return nil, err
	}
	return f(value)
}

// written responde con la vista nueva; un conflicto lleva current.
func written(err error, current func() View) (any, error) {
	if errors.Is(err, errConflict) {
		return nil, Conflict(current())
	}
	if err != nil {
		return nil, err
	}
	return valueOf[View]{current()}, nil
}

func (m *Module) Request(h module.Host, id uint32, method string, params json.RawMessage) (any, error) {
	path := m.reader.path
	// Los conflictos de las ediciones de apps van sin discovery, como al leer.
	afterApp := func(err error) (any, error) {
		if errors.Is(err, errConflict) {
			return nil, Conflict(Read(path, h.Now()))
		}
		return written(err, m.reader.view)
	}
	switch method {
	case "launcher.get":
		return read(params, func(struct{}) (any, error) {
			m.reader.rescan()
			return valueOf[View]{m.reader.view()}, nil
		})
	case "launcher.scan":
		return read(params, func(struct{}) (any, error) {
			view, err := m.reader.scanNow()
			if err != nil {
				return nil, err
			}
			return valueOf[View]{view}, nil
		})
	case "launcher.catalog":
		return read(params, func(struct{}) (any, error) {
			view := m.reader.view()
			value, err := catalog(path, m.reader.discovered(view.Revision))
			if err != nil {
				return nil, err
			}
			value.LastScan = m.reader.completed
			return valueOf[catalogView]{value}, nil
		})
	case "launcher.app.get":
		return read(params, func(p target) (any, error) {
			value, err := getApp(path, p.ID)
			if err != nil {
				return nil, err
			}
			return valueOf[appEditor]{value}, nil
		})
	case "launcher.app.pick":
		return read(params, func(p target) (any, error) {
			if _, err := getApp(path, p.ID); err != nil {
				return nil, err
			}
			if err := m.picker.request(id, p.ID, h.Now()); err != nil {
				return nil, err
			}
			// El proceso principal abre su diálogo al ver este acuse vacío.
			return valueOf[*PickedApp]{}, nil
		})
	case "launcher.app.save":
		return read(params, func(p struct {
			Draft        AppDraft `json:"draft"`
			PickToken    *string  `json:"pickToken"`
			BaseRevision string   `json:"baseRevision"`
		}) (any, error) {
			return afterApp(m.picker.save(path, &p.Draft, p.PickToken, p.BaseRevision, h.Now()))
		})
	case "launcher.app.remove":
		return read(params, func(p revised) (any, error) { return afterApp(removeApp(path, p.ID, p.BaseRevision)) })
	case "launcher.app.favorite":
		return read(params, func(p struct {
			ID           string `json:"id"`
			Favorite     bool   `json:"favorite"`
			BaseRevision string `json:"baseRevision"`
		}) (any, error) {
			return afterApp(favoriteApp(path, p.ID, p.Favorite, p.BaseRevision))
		})
	case "launcher.profile.delete":
		return read(params, func(p revised) (any, error) {
			// Borrar exige que el residente compruebe sus procesos: removeChecked.
			if !validID(p.ID) {
				return nil, module.ErrDenied
			}
			return nil, module.ErrUnsupported
		})
	case "launcher.profile.duplicate":
		return read(params, func(p revised) (any, error) {
			return written(action(path, p.BaseRevision, h.Now(), func(d *engine.Document) error { return duplicate(d, p.ID) }), m.reader.view)
		})
	}
	return m.profileRequest(h, method, params)
}

func (m *Module) profileRequest(h module.Host, method string, params json.RawMessage) (any, error) {
	path, view := m.reader.path, m.reader.view
	act := func(revision string, change func(*engine.Document) error) (any, error) {
		return written(action(path, revision, h.Now(), change), view)
	}
	switch method {
	case "launcher.profile.favorite":
		return read(params, func(p struct {
			ID           string `json:"id"`
			Favorite     bool   `json:"favorite"`
			BaseRevision string `json:"baseRevision"`
		}) (any, error) {
			return act(p.BaseRevision, func(d *engine.Document) error {
				saved, err := findProfile(d, p.ID)
				if err != nil {
					return err
				}
				saved.Favorite = p.Favorite
				return saveProfile(d, saved)
			})
		})
	case "launcher.profile.option":
		return read(params, func(p struct {
			ID           string `json:"id"`
			Patch        Option `json:"patch"`
			BaseRevision string `json:"baseRevision"`
		}) (any, error) {
			return act(p.BaseRevision, func(d *engine.Document) error { return setOption(d, p.ID, p.Patch) })
		})
	case "launcher.trigger":
		return read(params, func(p struct {
			ID           *string `json:"id"`
			BaseRevision string  `json:"baseRevision"`
		}) (any, error) {
			return act(p.BaseRevision, func(d *engine.Document) error {
				if p.ID != nil {
					if _, err := findProfile(d, *p.ID); err != nil {
						return err
					}
				}
				d.LmuTriggerProfile = p.ID
				return nil
			})
		})
	case "launcher.profile.get":
		return read(params, func(p target) (any, error) {
			m.observeAccount(h)
			value, err := m.keys.read(path, p.ID)
			if err != nil {
				return nil, err
			}
			if p.ID == nil {
				m.reserved = *value.Draft.ID
			}
			return valueOf[editorView]{value}, nil
		})
	case "launcher.profile.prepareDuplicate":
		return read(params, func(p revised) (any, error) {
			m.observeAccount(h)
			m.reserved, m.keys = "", stepKeys{}
			if m.reader.discovered(p.BaseRevision) == nil {
				return nil, module.ErrBusy
			}
			value, err := m.keys.prepare(path, p.ID, p.BaseRevision)
			if err != nil {
				return nil, err
			}
			m.reserved = *value.Draft.ID
			return valueOf[prepared]{value}, nil
		})
	case "launcher.profile.save":
		return read(params, func(p struct {
			Draft        Draft  `json:"draft"`
			BaseRevision string `json:"baseRevision"`
		}) (any, error) {
			err := m.saveDraft(h, &p.Draft, p.BaseRevision)
			// Cada intento consume la lectura, también el que choca.
			m.keys = stepKeys{}
			return written(err, view)
		})
	case "launcher.launch":
		return read(params, func(p struct {
			Profile      string `json:"profile"`
			BaseRevision string `json:"baseRevision"`
		}) (any, error) {
			err := m.reader.launch(h.Status(), p.Profile, p.BaseRevision)
			if errors.Is(err, errConflict) {
				return nil, Conflict(view())
			}
			if err != nil {
				return nil, err
			}
			// Aceptado es encolado.
			return accepted{true}, nil
		})
	case "launcher.launchChecked":
		return read(params, func(p struct {
			Profile         string `json:"profile"`
			BaseRevision    string `json:"baseRevision"`
			ArmedGeneration string `json:"armedGeneration"`
		}) (any, error) {
			armed, err := generation(p.ArmedGeneration)
			if err != nil {
				return nil, err
			}
			var observation *ipc.AccountObservation
			if current, ok := h.AccountObservation().(ipc.AccountObservation); ok {
				observation = &current
			}
			value, err := m.reader.launchChecked(observation, armed, p.Profile, p.BaseRevision, "")
			if errors.Is(err, errConflict) {
				return nil, Conflict(view())
			}
			if err != nil {
				return nil, err
			}
			return valueOf[Queued]{value}, nil
		})
	case "launcher.favorite":
		return read(params, func(struct{}) (any, error) {
			ok, err := favorite.Launch(m.files, path, h.Status(), h.Now())
			if err != nil {
				return nil, err
			}
			return accepted{ok}, nil
		})
	}
	return nil, fmt.Errorf("launcher: unknown method %q", method)
}

func (m *Module) saveDraft(h module.Host, draft *Draft, revision string) error {
	if m.observeAccount(h) {
		return module.ErrDenied
	}
	path := m.reader.path
	if m.keys.prepared != nil {
		if _, err := duplicateBytes(path, revision); err != nil {
			return err
		}
	} else {
		current := Read(path, h.Now())
		if !current.Exists || current.Protected {
			return module.ErrProtected
		}
		if current.Revision != revision {
			return errConflict
		}
	}
	found := m.reader.discovered(revision)
	if found == nil {
		return module.ErrBusy
	}
	return save(path, draft, revision, found, m.reserved, &m.keys)
}
