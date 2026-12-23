package studio

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/launcher"
	"vantare/core/internal/services"
)

const (
	topic     = "studio"
	pollEvery = 500 * time.Millisecond
)

// Module atiende studio.* y el tema "studio".
type Module struct {
	files module.Files
	path  string
	// Monitors lee los monitores del equipo.
	Monitors func() []Monitor
	// El historial son disposiciones enteras y muere si otro escribe.
	undo, redo [][]byte
	revision   string
	// pinned es el monitor del lienzo, fijo durante la sesión.
	pinned *Monitor
	last   time.Time
	sent   []byte
}

var _ interface {
	module.Module
	module.Ticker
	module.Subscriber
} = (*Module)(nil)

// New edita la disposición de path.
func New(files module.Files, path string) *Module {
	return &Module{files: files, path: path, Monitors: snapshotMonitors}
}

// view es el estado actual. Si la disposición cambió por fuera, el historial se
// descarta.
func (m *Module) view(access *ipc.CatalogAccess) View {
	o, err := m.open()
	if err != nil {
		state := Protected
		if errors.Is(err, errNoMonitor) {
			state = MonitorUnavailable
		} else if _, stat := os.Stat(m.path); errors.Is(stat, os.ErrNotExist) {
			state = Missing
		}
		view := unavailable(state, access)
		view.Showing = m.showing()
		return view
	}
	revision := services.ContentHash(o.observed)
	if m.revision != "" && m.revision != revision {
		m.undo, m.redo = nil, nil
	}
	m.revision = revision
	view := unavailable(Ready, access)
	view.Revision, view.Instances, view.Showing = revision, o.selectable(access), m.showing()
	view.CanUndo, view.CanRedo = len(m.undo) > 0, len(m.redo) > 0
	view.Canvas, view.Monitor = &o.canvas, o.monitorSize()
	if m.fits(view) {
		return view
	}
	protected := unavailable(Protected, access)
	protected.Revision, protected.Monitor, protected.Showing = view.Revision, view.Monitor, view.Showing
	return protected
}

func (m *Module) open() (*opened, error) {
	if !launcher.IsLocalPath(m.path) {
		return nil, module.ErrDenied
	}
	data, err := m.files.ReadOptional(m.path, layoutLimit)
	if err != nil {
		return nil, module.ErrProtected
	}
	o, err := projectAll(data, m.Monitors, m.pinned)
	if err != nil {
		return nil, err
	}
	monitor := o.monitor
	m.pinned = &monitor
	return o, nil
}

type addedReply struct {
	Value View   `json:"value"`
	Added string `json:"added"`
}

type valueReply struct {
	Value View `json:"value"`
}

// overhead es lo que añade el mayor mensaje que puede llevar una vista. Cuenta
// "studio.duplicate", 6 bytes más largo que el "studio.add" que mide Rust: en
// ese margen Rust no podría escribir la respuesta.
var overhead = sync.OnceValue(func() int {
	empty := unavailable(Missing, nil)
	bare, err := jsonx.Marshal(empty)
	if err != nil {
		return frameLimit
	}
	message, err := module.Response(math.MaxUint32, "studio.duplicate", addedReply{empty, strings.Repeat("\x01", IDLimit)})
	if err != nil {
		return frameLimit
	}
	return len(message) - len(bare)
})

// frameLimit es el mayor mensaje de la tubería del Hub (hubhost.Limit).
const frameLimit = 1 << 20

func (m *Module) fits(view View) bool {
	data, err := jsonx.Marshal(view)
	return err == nil && len(data) <= frameLimit-overhead()
}

// sized es la vista que solo decide si unas instancias caben.
func (o *opened) sized(instances []Instance, canvas CanvasView, access *ipc.CatalogAccess) View {
	view := unavailable(Ready, access)
	view.Instances = append(view.Instances, instances...)
	view.Canvas, view.Monitor = &canvas, o.monitorSize()
	return view
}

func (m *Module) fitsFrame(o *opened, access *ipc.CatalogAccess) bool {
	return m.fits(o.sized(o.selectable(access), o.canvas, access))
}

// El contador de "mostrar en pista": los overlays lo vigilan.
func (m *Module) showPath() string {
	return strings.TrimSuffix(m.path, filepath.Ext(m.path)) + ".show.json"
}

func (m *Module) showing() bool {
	data, err := m.files.ReadOptional(m.showPath(), layoutLimit)
	return err == nil && data != nil
}

// Track pide mostrar los overlays o retira la petición. Ocultar no necesita
// permisos ni una disposición válida.
func (m *Module) Track(show bool, access *ipc.CatalogAccess) (View, error) {
	if !launcher.IsLocalPath(m.path) {
		return View{}, module.ErrDenied
	}
	if show {
		if access == nil {
			return View{}, module.ErrDenied
		}
		if _, err := m.open(); errors.Is(err, errNoMonitor) {
			return View{}, module.ErrProtected
		} else if err != nil {
			return View{}, err
		}
		if m.showing() {
			return m.view(access), nil
		}
		if err := m.askShow(); err != nil {
			return View{}, err
		}
	} else if err := m.hide(); err != nil {
		return View{}, err
	}
	return m.view(access), nil
}

func (m *Module) askShow() error {
	path := m.showPath()
	before, err := m.files.ReadOptional(path, layoutLimit)
	if err != nil {
		return module.ErrProtected
	}
	var current uint64
	if before != nil && (strict.Unmarshal(before, &current) != nil || current == math.MaxUint64) {
		return module.ErrProtected
	}
	err = m.files.Save(path, strconv.AppendUint(nil, current+1, 10), before,
		module.SaveOptions{Limit: layoutLimit, LockBase: path})
	switch {
	case errors.Is(err, module.ErrFileBusy), errors.Is(err, module.ErrFileConflict):
		return module.ErrBusy
	case err != nil:
		return module.ErrIO
	}
	return nil
}

func (m *Module) hide() error {
	path := m.showPath()
	release, busy, err := lockNow(path + ".lock")
	if busy {
		return module.ErrBusy
	}
	if err != nil {
		return module.ErrIO
	}
	defer release()
	for _, stale := range []string{path, path + ".bak"} {
		if err := os.Remove(stale); err != nil && !errors.Is(err, os.ErrNotExist) {
			return module.ErrIO
		}
	}
	return nil
}

// PreviewSettings es lo que la vista previa necesita de una instancia.
func (m *Module) PreviewSettings(h module.Host, id, revision string) (WidgetKind, []byte, error) {
	access := Access(h)
	o, err := m.openRevision(revision, access)
	if err != nil {
		return "", nil, err
	}
	f, err := o.find(id)
	if err != nil {
		return "", nil, err
	}
	item, err := project(f, access)
	if err != nil {
		return "", nil, err
	}
	if item.Locked {
		return "", nil, module.ErrDenied
	}
	stored, err := object(f, "settings")
	if err != nil {
		return "", nil, err
	}
	return item.Kind, stored.Encode(), nil
}

func (*Module) Methods() []string {
	return []string{
		"studio.get", "studio.visibility", "studio.add", "studio.duplicate", "studio.remove", "studio.instance",
		"studio.geometry", "studio.canvas", "studio.undo", "studio.redo", "studio.track",
	}
}

func (*Module) Topics() []string { return []string{topic} }

type none struct{}

type based struct {
	BaseRevision string `json:"baseRevision"`
}

type visibilityParams struct {
	ID      string `json:"id"`
	Visible bool   `json:"visible"`
	based
}

type addParams struct {
	Kind WidgetKind `json:"kind"`
	At   *Point     `json:"at,omitempty"`
	based
}

type idParams struct {
	ID string `json:"id"`
	based
}

type instanceParams struct {
	ID    string        `json:"id"`
	Patch InstancePatch `json:"patch"`
	based
}

type geometryParams struct {
	ID     string         `json:"id"`
	Change GeometryChange `json:"change"`
	based
}

type canvasParams struct {
	Resolution CanvasChoice `json:"resolution"`
	based
}

type trackParams struct {
	Show bool `json:"show"`
}

// request es una petición ya leída.
type request struct {
	edit     Edit
	revision string
	show     bool
}

// parse lee como serde: lo que no encaja no es un fallo de la orden sino una
// interfaz rota, y cierra la sesión.
func parse(method string, params []byte) (request, error) {
	out := request{edit: Edit{Op: strings.TrimPrefix(method, "studio.")}}
	decode := func(v any) error {
		if err := module.Decode(params, v, "method"); err != nil {
			return fmt.Errorf("studio: %s", err.Error())
		}
		return nil
	}
	var err error
	switch out.edit.Op {
	case "get":
		err = decode(&none{})
	case "visibility":
		var p visibilityParams
		err = decode(&p)
		out.edit.ID, out.edit.Visible, out.revision = p.ID, p.Visible, p.BaseRevision
	case "add":
		var p addParams
		var raw map[string]json.RawMessage
		if err = decode(&p); err == nil && json.Unmarshal(params, &raw) == nil && string(raw["at"]) == "null" {
			err = errPatch
		}
		if err == nil && p.At != nil && !(validCoordinate(float64(p.At.X)) && validCoordinate(float64(p.At.Y))) {
			err = errPatch
		}
		out.edit.Kind, out.edit.At, out.revision = p.Kind, p.At, p.BaseRevision
	case "duplicate", "remove":
		var p idParams
		err = decode(&p)
		out.edit.ID, out.revision = p.ID, p.BaseRevision
	case "instance":
		var p instanceParams
		err = decode(&p)
		out.edit.ID, out.edit.Patch, out.revision = p.ID, &p.Patch, p.BaseRevision
	case "geometry":
		var p geometryParams
		err = decode(&p)
		out.edit.ID, out.edit.Change, out.revision = p.ID, &p.Change, p.BaseRevision
	case "canvas":
		var p canvasParams
		err = decode(&p)
		out.edit.Canvas, out.revision = &p.Resolution, p.BaseRevision
	case "undo", "redo":
		var p based
		err = decode(&p)
		out.revision = p.BaseRevision
	case "track":
		var p trackParams
		err = decode(&p)
		out.show = p.Show
	default:
		err = errPatch
	}
	return out, err
}

// Request: en pista o sin permisos verificados solo se puede mirar y ocultar.
func (m *Module) Request(h module.Host, _ uint32, method string, params json.RawMessage) (any, error) {
	r, err := parse(method, params)
	if err != nil {
		return nil, err
	}
	access := Access(h)
	harmless := r.edit.Op == "get" || r.edit.Op == "track" && !r.show
	if !harmless && (h.Status().Live || access == nil) {
		return nil, module.ErrDenied
	}
	var view View
	var added string
	switch r.edit.Op {
	case "get":
		view = m.view(access)
	case "track":
		view, err = m.Track(r.show, access)
	default:
		view, added, err = m.Edit(r.edit, r.revision, access)
	}
	if err != nil {
		return nil, err
	}
	if r.edit.Op == "add" || r.edit.Op == "duplicate" {
		if added == "" {
			return nil, module.ErrIO
		}
		return addedReply{view, added}, nil
	}
	return valueReply{view}, nil
}

func (m *Module) forget() { m.last, m.sent = time.Time{}, nil }

// Subscribe manda el estado actual; en pista no se manda nada.
func (m *Module) Subscribe(h module.Host, _ string) error {
	if h.Status().Live {
		m.forget()
		return nil
	}
	view := m.view(Access(h))
	data, err := jsonx.Marshal(view)
	if err != nil {
		return err
	}
	m.last, m.sent = h.Now(), data
	return h.Emit(topic, valueReply{view})
}

// Tick vigila la disposición mientras alguien mira y no se está en pista.
func (m *Module) Tick(h module.Host) error {
	if h.Status().Live || !h.Subscribed(topic) {
		m.forget()
		return nil
	}
	if !m.last.IsZero() && h.Now().Sub(m.last) < pollEvery {
		return nil
	}
	view := m.view(Access(h))
	data, err := jsonx.Marshal(view)
	if err != nil {
		return err
	}
	changed := !bytes.Equal(m.sent, data)
	m.last, m.sent = h.Now(), data
	if !changed {
		return nil
	}
	return h.Emit(topic, valueReply{view})
}
