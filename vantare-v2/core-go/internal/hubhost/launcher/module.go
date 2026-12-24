package launcher

import (
	"encoding/json"
	"errors"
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
	owner    string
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

func (*Module) Methods() []string { return orders.Methods() }
func (*Module) Topics() []string  { return []string{"launcher"} }
func (*Module) Kinds() []string   { return []string{"pickedExecutable"} }

func (m *Module) Subscribe(h module.Host, _ string) error {
	return h.Emit("launcher", module.ValueOf(m.reader.view()))
}

// observeOwner retira las lecturas del editor al cambiar de persona.
func (m *Module) observeOwner(h module.Host) bool {
	owner := h.Status().Owner()
	if owner == "" || owner == m.owner {
		return false
	}
	m.keys, m.reserved, m.owner = stepKeys{}, "", owner
	return true
}

func (m *Module) Tick(h module.Host) error {
	m.observeOwner(h)
	if view := m.reader.changed(h.Subscribed("launcher")); view != nil {
		return h.Emit("launcher", module.ValueOf(*view))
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
	return h.Reply(selection.ID, "launcher.app.pick", module.ValueOf(value), err)
}

type revised struct {
	ID string `json:"id"`
	based
}

type target struct {
	ID *string `json:"id"`
}

type based struct {
	BaseRevision string `json:"baseRevision"`
}

type favoriteParams struct {
	ID       string `json:"id"`
	Favorite bool   `json:"favorite"`
	based
}

// orUnseen cambia un conflicto por el fallo que lleva la vista de current.
func orUnseen(err error, current func() View) error {
	if errors.Is(err, errConflict) {
		return Conflict(current())
	}
	return err
}

// written responde con la vista nueva; un conflicto lleva la de current.
func (m *Module) written(err error, current func() View) (any, error) {
	if err := orUnseen(err, current); err != nil {
		return nil, err
	}
	return module.Reply(m.reader.view(), nil)
}

// afterApp es written para las apps: sus conflictos van sin discovery, como al leer.
func (m *Module) afterApp(c module.Call, err error) (any, error) {
	return m.written(err, func() View { return Read(m.reader.path, c.Now()) })
}

// act cambia el documento sobre la revisión que vio la interfaz.
func (m *Module) act(c module.Call, revision string, change func(*engine.Document) error) (any, error) {
	return m.written(action(m.reader.path, revision, c.Now(), change), m.reader.view)
}

var orders = module.Orders[*Module]{
	"launcher.get": module.Plain(func(m *Module, _ module.Call) (any, error) {
		m.reader.rescan()
		return module.Reply(m.reader.view(), nil)
	}),
	"launcher.scan": module.Plain(func(m *Module, _ module.Call) (any, error) {
		return module.Reply(m.reader.scanNow())
	}),
	"launcher.catalog": module.Plain(func(m *Module, _ module.Call) (any, error) {
		view := m.reader.view()
		value, err := catalog(m.reader.path, m.reader.discovered(view.Revision))
		value.LastScan = m.reader.completed
		return module.Reply(value, err)
	}),
	"launcher.app.get": module.On(func(m *Module, _ module.Call, p *target) (any, error) {
		return module.Reply(getApp(m.reader.path, p.ID))
	}),
	"launcher.app.pick": module.On(func(m *Module, c module.Call, p *target) (any, error) {
		if _, err := getApp(m.reader.path, p.ID); err != nil {
			return nil, err
		}
		// El proceso principal abre su diálogo al ver este acuse vacío.
		return module.Reply[*PickedApp](nil, m.picker.request(c.ID, p.ID, c.Now()))
	}),
	"launcher.app.save": module.On(func(m *Module, c module.Call, p *struct {
		Draft     AppDraft `json:"draft"`
		PickToken *string  `json:"pickToken"`
		based
	}) (any, error) {
		return m.afterApp(c, m.picker.save(m.reader.path, &p.Draft, p.PickToken, p.BaseRevision, c.Now()))
	}),
	"launcher.app.remove": module.On(func(m *Module, c module.Call, p *revised) (any, error) {
		return m.afterApp(c, removeApp(m.reader.path, p.ID, p.BaseRevision))
	}),
	"launcher.app.favorite": module.On(func(m *Module, c module.Call, p *favoriteParams) (any, error) {
		return m.afterApp(c, favoriteApp(m.reader.path, p.ID, p.Favorite, p.BaseRevision))
	}),
	"launcher.profile.delete": module.On(func(_ *Module, _ module.Call, p *revised) (any, error) {
		// Borrar exige que el residente compruebe sus procesos: removeChecked.
		if !validID(p.ID) {
			return nil, module.ErrDenied
		}
		return nil, module.ErrUnsupported
	}),
	"launcher.profile.duplicate": module.On(func(m *Module, c module.Call, p *revised) (any, error) {
		return m.act(c, p.BaseRevision, func(d *engine.Document) error { return duplicate(d, p.ID) })
	}),
	"launcher.profile.favorite": module.On(func(m *Module, c module.Call, p *favoriteParams) (any, error) {
		return m.act(c, p.BaseRevision, func(d *engine.Document) error {
			saved, err := findProfile(d, p.ID)
			if err != nil {
				return err
			}
			saved.Favorite = p.Favorite
			return saveProfile(d, saved)
		})
	}),
	"launcher.profile.option": module.On(func(m *Module, c module.Call, p *struct {
		ID    string `json:"id"`
		Patch Option `json:"patch"`
		based
	}) (any, error) {
		return m.act(c, p.BaseRevision, func(d *engine.Document) error { return setOption(d, p.ID, p.Patch) })
	}),
	"launcher.trigger": module.On(func(m *Module, c module.Call, p *struct {
		ID *string `json:"id"`
		based
	}) (any, error) {
		return m.act(c, p.BaseRevision, func(d *engine.Document) error {
			if p.ID != nil {
				if _, err := findProfile(d, *p.ID); err != nil {
					return err
				}
			}
			d.LmuTriggerProfile = p.ID
			return nil
		})
	}),
	"launcher.profile.get": module.On(func(m *Module, c module.Call, p *target) (any, error) {
		m.observeOwner(c)
		value, err := m.keys.read(m.reader.path, p.ID)
		if err == nil && p.ID == nil {
			m.reserved = *value.Draft.ID
		}
		return module.Reply(value, err)
	}),
	"launcher.profile.prepareDuplicate": module.On(func(m *Module, c module.Call, p *revised) (any, error) {
		m.observeOwner(c)
		m.reserved, m.keys = "", stepKeys{}
		if m.reader.discovered(p.BaseRevision) == nil {
			return nil, module.ErrBusy
		}
		value, err := m.keys.prepare(m.reader.path, p.ID, p.BaseRevision)
		if err == nil {
			m.reserved = *value.Draft.ID
		}
		return module.Reply(value, err)
	}),
	"launcher.profile.save": module.On(func(m *Module, c module.Call, p *struct {
		Draft Draft `json:"draft"`
		based
	}) (any, error) {
		err := m.saveDraft(c, &p.Draft, p.BaseRevision)
		// Cada intento consume la lectura, también el que choca.
		m.keys = stepKeys{}
		return m.written(err, m.reader.view)
	}),
	"launcher.launch": module.On(func(m *Module, c module.Call, p *struct {
		Profile string `json:"profile"`
		based
	}) (any, error) {
		if err := orUnseen(m.reader.launch(c.Status(), p.Profile, p.BaseRevision), m.reader.view); err != nil {
			return nil, err
		}
		// Aceptado es encolado.
		return accepted{true}, nil
	}),
	"launcher.launchChecked": module.On(func(m *Module, c module.Call, p *struct {
		Profile         string `json:"profile"`
		ArmedGeneration string `json:"armedGeneration"`
		based
	}) (any, error) {
		armed, err := generation(p.ArmedGeneration)
		if err != nil {
			return nil, err
		}
		var observation *ipc.AccountObservation
		if current, ok := c.AccountObservation().(ipc.AccountObservation); ok {
			observation = &current
		}
		value, err := m.reader.launchChecked(observation, armed, p.Profile, p.BaseRevision, "")
		return module.Reply(value, orUnseen(err, m.reader.view))
	}),
	"launcher.favorite": module.Plain(func(m *Module, c module.Call) (any, error) {
		ok, err := favorite.Launch(m.files, m.reader.path, c.Status(), c.Now())
		if err != nil {
			return nil, err
		}
		return accepted{ok}, nil
	}),
}

func (m *Module) Request(h module.Host, id uint32, method string, params json.RawMessage) (any, error) {
	return orders.Request(m, h, id, method, params)
}

func (m *Module) saveDraft(h module.Host, draft *Draft, revision string) error {
	if m.observeOwner(h) {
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
