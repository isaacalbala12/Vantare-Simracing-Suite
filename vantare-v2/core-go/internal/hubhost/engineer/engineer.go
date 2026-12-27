// Package engineer atiende las pantallas del Ingeniero. No lo arranca ni habla
// con él por tubería: escribe sus ajustes, lee su estado y su historial y le
// deja peticiones en un buzón. Los errores no llevan rutas ni historial.
package engineer

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	core "vantare/core/internal/engineer"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/launcher"
)

const (
	controlLimit  = 64 * 1024
	launcherLimit = 5 << 20
	topic         = "engineer"
	// answerWait supera lo que el Ingeniero admite como vigente (5 s).
	answerWait = 6 * time.Second
	pollEvery  = time.Second
	// startWait: encendido y con derecho, lo que se espera su primera señal, con
	// los tres reinicios del supervisor dentro. Después, no arranca.
	startWait = 15 * time.Second
)

var results = map[ipc.PreviewResult]string{
	ipc.PreviewPlayed: "played", ipc.PreviewNoAccess: "noAccess", ipc.PreviewDisabled: "disabled",
	ipc.PreviewNoVolume: "volumeZero", ipc.PreviewMuted: "muted", ipc.PreviewBusy: "busy", ipc.PreviewOld: "old",
	ipc.PreviewUnknown: "unknownIntent", ipc.PreviewMissing: "missing", ipc.PreviewFailed: "failed",
}

type preview struct {
	id       uint32
	request  string
	deadline time.Time
}

// Module atiende engineer.*.
type Module struct {
	files      module.Files
	path       string // engineer.json (v1); el resto cuelga de su carpeta
	launcher   string
	statusPath string
	probe      func(launcher.Hotkey) error
	stat       func(string) (fs.FileInfo, error)
	cache      map[string]cached
	pending    *preview
	polled     time.Time
	sent       []byte    // última vista emitida
	since      time.Time // desde cuándo se espera que arranque; cero, no se espera
	packs      core.Packs
}

// New sirve los ajustes de path y avisa de las teclas de los perfiles de
// launcherPath.
func New(files module.Files, path, launcherPath string) *Module {
	return &Module{files: files, path: path, launcher: launcherPath,
		statusPath: filepath.Join(filepath.Dir(path), "engineer-status.json"), probe: core.ProbeKey, stat: os.Lstat,
		packs: core.NewPacks(core.DefaultCacheRoot())}
}

func (*Module) Methods() []string {
	return []string{"engineer.get", "engineer.save", "engineer.restart", "engineer.preview", "engineer.history.list", "engineer.history.get"}
}
func (*Module) Topics() []string { return []string{topic} }

// Rejection dice por qué no se guardó la tecla.
type Rejection struct {
	Reason string  `json:"reason"` // invalid, profile o windows
	Name   *string `json:"name,omitempty"`
}

type saveReply struct {
	Value    View       `json:"value"`
	Rejected *Rejection `json:"rejected"`
}

type conflict struct {
	Current View `json:"current"`
}

// allowed exige el derecho firmado: el menú solo decide qué enseña.
func allowed(h module.Host) bool {
	a := h.Status().Access
	return a.Verified && !a.Blocked && a.Engineer
}

func (m *Module) Request(h module.Host, id uint32, method string, params json.RawMessage) (any, error) {
	if !allowed(h) {
		return nil, module.ErrDenied
	}
	switch method {
	case "engineer.get":
		if err := module.Decode(params, &struct{}{}, "method"); err != nil {
			return nil, err
		}
		return module.ValueOf(m.view(h)), nil
	case "engineer.save":
		var p struct {
			Settings     Prefs  `json:"settings"`
			BaseRevision string `json:"baseRevision"`
		}
		if err := module.Decode(params, &p, "method"); err != nil {
			return nil, err
		}
		return m.save(h, p.Settings, p.BaseRevision)
	case "engineer.restart":
		if err := module.Decode(params, &struct{}{}, "method"); err != nil {
			return nil, err
		}
		return m.restart(h)
	case "engineer.preview":
		var p struct {
			Intent string `json:"intent"`
		}
		if err := module.Decode(params, &p, "method"); err != nil {
			return nil, err
		}
		return m.preview(h.Now(), id, p.Intent)
	case "engineer.history.list":
		if err := module.Decode(params, &struct{}{}, "method"); err != nil {
			return nil, err
		}
		races, err := m.races()
		if err != nil {
			return nil, module.ErrIO
		}
		return struct {
			Races []Race `json:"races"`
		}{races}, nil
	default:
		var p struct {
			ID string `json:"id"`
		}
		if err := module.Decode(params, &p, "method"); err != nil {
			return nil, err
		}
		detail, ok := m.race(p.ID)
		if !ok {
			return nil, module.ErrRejected
		}
		return module.ValueOf(detail), nil
	}
}

// save escribe engineer-2.json solo si los ajustes siguen como se leyeron.
func (m *Module) save(h module.Host, prefs Prefs, base string) (any, error) {
	d := m.read()
	changed := func() error {
		return &module.Error{Kind: "engineerConflict", Data: conflict{m.view(h)}}
	}
	if d.revision != base {
		return nil, changed()
	}
	next := prefs.apply(d.settings)
	if next.Validate() != nil {
		return nil, module.ErrRejected
	}
	if rejected := m.checkKey(d.settings.MuteKey, next.MuteKey); rejected != nil {
		return saveReply{m.view(h), rejected}, nil
	}
	if err := m.write(d, next); err != nil {
		if errors.Is(err, module.ErrFileConflict) {
			return nil, changed()
		}
		return nil, module.FileError(err)
	}
	return saveReply{Value: m.view(h)}, nil
}

// restart sube el contador que mira el supervisor: lo vuelve a intentar de cero.
func (m *Module) restart(h module.Host) (any, error) {
	d := m.read()
	if d.unreadable || !d.settings.Enabled {
		return nil, module.ErrRejected
	}
	d.settings.Restart++
	if err := m.write(d, d.settings); err != nil {
		return nil, module.FileError(err)
	}
	m.since = time.Time{}
	return module.ValueOf(m.view(h)), nil
}

// write sustituye engineer-2.json si sigue como se leyó en d.
func (m *Module) write(d document, next ipc.EngineerSettings2) error {
	path := ipc.EngineerSettings2Path(m.path)
	options := module.SaveOptions{Limit: controlLimit}
	// Roto: se deja una copia antes de sustituirlo.
	if d.unreadable && d.v2 != nil {
		copyPath := filepath.Join(filepath.Dir(path), "engineer-2.rota.json")
		previous, err := m.files.ReadOptional(copyPath, controlLimit)
		if err == nil {
			err = m.files.Save(copyPath, d.v2, previous, options)
		}
		if err != nil {
			return err
		}
	}
	data, err := jsonx.Marshal(next)
	if err != nil {
		return err
	}
	var indented bytes.Buffer
	if err := json.Indent(&indented, data, "", "  "); err != nil {
		return err
	}
	return m.files.Save(path, indented.Bytes(), d.v2, options)
}

// checkKey comprueba una tecla recién elegida contra los perfiles del Lanzador y
// Windows. Los atajos del Hub los mira la interfaz, que es donde están.
func (m *Module) checkKey(before, after string) *Rejection {
	key, err := core.ParseMuteKey(after)
	if err != nil {
		return &Rejection{Reason: "invalid"}
	}
	if key == nil {
		return nil
	}
	if old, err := core.ParseMuteKey(before); err == nil && old != nil && *old == *key {
		return nil
	}
	if data, err := m.files.ReadOptional(m.launcher, launcherLimit); err == nil && data != nil {
		if document, err := launcher.DocumentFromBytes(data); err == nil {
			for _, p := range document.Profiles {
				if other, err := launcher.ParseHotkey(p.Hotkey); err == nil && other != nil && *other == *key {
					return &Rejection{Reason: "profile", Name: &p.Name}
				}
			}
		}
	}
	if m.probe(*key) != nil {
		return &Rejection{Reason: "windows"}
	}
	return nil
}

type previewReply struct {
	Result string `json:"result"`
}

// preview deja la petición en el buzón y contesta cuando el estado la recoja.
func (m *Module) preview(now time.Time, id uint32, intent string) (any, error) {
	if m.pending != nil {
		return nil, module.ErrBusy
	}
	// Sin Ingeniero no se deja nada: nadie lo recogería.
	if m.readStatus(now) == nil {
		return previewReply{"notRunning"}, nil
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, err
	}
	request := hex.EncodeToString(random[:])
	data, err := jsonx.Marshal(struct {
		ID     string `json:"id"`
		Intent string `json:"intent"`
	}{request, intent})
	if err != nil {
		return nil, err
	}
	path := filepath.Join(filepath.Dir(m.path), "engineer-request.json")
	previous, err := m.files.ReadOptional(path, controlLimit)
	if err == nil {
		err = m.files.Save(path, data, previous, module.SaveOptions{Limit: controlLimit})
	}
	if err != nil {
		return nil, module.FileError(err)
	}
	m.pending = &preview{id, request, now.Add(answerWait)}
	return nil, module.ErrLater
}

func (m *Module) answer(h module.Host, result string) error {
	id := m.pending.id
	m.pending = nil
	return h.Reply(id, "engineer.preview", previewReply{result}, nil)
}

func (m *Module) emit(h module.Host, force bool) error {
	if !allowed(h) {
		// Al volver el derecho se manda de nuevo, y arrancar se cuenta desde ahí.
		m.sent, m.since = nil, time.Time{}
		return nil
	}
	view := m.view(h)
	data, err := jsonx.Marshal(view)
	if err != nil {
		return err
	}
	if !force && bytes.Equal(data, m.sent) {
		return nil
	}
	m.sent = data
	return h.Emit(topic, module.ValueOf(view))
}

// Subscribe manda el estado actual.
func (m *Module) Subscribe(h module.Host, _ string) error { return m.emit(h, true) }

// Tick contesta la prueba pendiente y avisa de lo que cambie.
func (m *Module) Tick(h module.Host) error {
	now := h.Now()
	if m.pending != nil {
		s := m.readStatus(now)
		switch {
		case s != nil && s.Request != nil && s.Request.ID == m.pending.request:
			result, ok := results[s.Request.Result]
			if !ok {
				result = "failed"
			}
			return m.answer(h, result)
		case now.After(m.pending.deadline):
			return m.answer(h, "noAnswer")
		}
	}
	if !h.Subscribed(topic) || now.Sub(m.polled) < pollEvery {
		return nil
	}
	m.polled = now
	return m.emit(h, false)
}

// Closing contesta lo pendiente.
func (m *Module) Closing(h module.Host) error {
	if m.pending == nil {
		return nil
	}
	return m.answer(h, "noAnswer")
}
