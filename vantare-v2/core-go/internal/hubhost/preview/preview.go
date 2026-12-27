// Package preview pide las fotos de los widgets al programa de overlays (Rust),
// de una en una: con datos de ejemplo o los del simulador, nunca con archivos
// elegidos por el renderer.
package preview

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/ipc"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/studio"
	"vantare/core/internal/hubhost/workshop"
)

const (
	PNGLimit  = 512 * 1024
	AxisLimit = 4096
	TimeoutMs = 15_000
	// liveWait: lo que se espera a la primera foto completa al encender «En vivo».
	liveWait = 3 * time.Second
)

// Las razones de previewFailed.
const (
	InvalidInput     = "invalidInput"
	NoDemo           = "noDemo"
	GPUUnavailable   = "gpuUnavailable"
	CaptureFailed    = "captureFailed"
	GraphicsDisabled = "graphicsDisabled"
	Timeout          = "timeout"
	TooLarge         = "tooLarge"
	Unavailable      = "unavailable"
	Unsupported      = "unsupportedWidget" // interna: el motor no tiene ese widget
)

type reason struct {
	Reason string `json:"reason"`
}

func failed(r string) *module.Error { return &module.Error{Kind: "previewFailed", Data: reason{r}} }

// Target es qué pintar: una instancia del diseño, un widget del catálogo o una escena.
type Target struct {
	Kind         string             `json:"kind"`
	ID           *string            `json:"id,omitempty"`
	BaseRevision *string            `json:"baseRevision,omitempty"`
	Widget       *studio.WidgetKind `json:"widget,omitempty"`
	SceneID      *string            `json:"sceneId,omitempty"`
	Frame        *uint32            `json:"frame,omitempty"`
}

func (t *Target) shape() bool {
	has := [5]bool{t.ID != nil, t.BaseRevision != nil, t.Widget != nil, t.SceneID != nil, t.Frame != nil}
	want := map[string][5]bool{
		"instance": {true, true, false, false, false},
		"catalog":  {false, false, true, false, false},
		"scene":    {false, false, true, true, true},
	}
	w, ok := want[t.Kind]
	return ok && w == has
}

func (t *Target) valid() bool {
	switch t.Kind {
	case "catalog":
		for _, k := range studio.CatalogKinds {
			if k == *t.Widget {
				return true
			}
		}
		return false
	case "scene":
		return workshop.ValidSceneID(*t.SceneID) && *t.Frame < workshop.FrameLimit
	}
	return *t.ID != "" && len(*t.ID) <= studio.IDLimit && !strings.Contains(*t.ID, "\x00") && strict.LowerHex(*t.BaseRevision, 64)
}

// Request es preview.render.
type Request struct {
	Target Target `json:"target"`
	Scene  string `json:"scene"` // demo o live (solo instance)
	Scale  string `json:"scale"` // 1, 1.25 o 1.5: es el argumento --scale
}

// Source es la respuesta de preview.live.
type Source struct {
	Available bool `json:"available"`
}

// liveCore es lo que se usa del enlace con el núcleo para «En vivo».
type liveCore interface {
	SourceConnected(now time.Time) bool
	LiveFrames(now time.Time) []module.LiveFrame
}

// source es el enlace con el núcleo si hay un simulador dando datos.
func source(h module.Host) (liveCore, bool) {
	core, ok := h.Core().(liveCore)
	return core, ok && core.SourceConnected(h.Now())
}

// Image es la respuesta.
type Image struct {
	Width     uint32 `json:"width"`
	Height    uint32 `json:"height"`
	PNGBase64 string `json:"pngBase64"`
}

// image solo comprueba el envoltorio PNG y el tamaño: quien escribe el archivo
// es el programa hermano y no se rechazan imágenes planas o transparentes.
func image(data []byte) (Image, *module.Error) {
	if len(data) > PNGLimit {
		return Image{}, failed(TooLarge)
	}
	if len(data) < 57 || !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")) ||
		!bytes.HasSuffix(data, []byte("\x00\x00\x00\x00IEND\xaeB`\x82")) {
		return Image{}, failed(CaptureFailed)
	}
	width, height := binary.BigEndian.Uint32(data[16:]), binary.BigEndian.Uint32(data[20:])
	if width < 1 || width > AxisLimit || height < 1 || height > AxisLimit {
		return Image{}, failed(CaptureFailed)
	}
	return Image{width, height, base64.StdEncoding.EncodeToString(data)}, nil
}

// exitError traduce el código de salida y la primera palabra de stderr.
func exitError(code int, stderr []byte) *module.Error {
	token := stderr
	if i := bytes.IndexAny(stderr, " \t\r\n\f"); i >= 0 {
		token = stderr[:i]
	}
	switch {
	case code == 0 && string(token) == "OK":
		return nil
	case code == 2 && string(token) == "INVALID_INPUT":
		return failed(InvalidInput)
	case code == 3 && string(token) == "NO_DEMO":
		return failed(NoDemo)
	case code == 4 && string(token) == "GPU_UNAVAILABLE":
		return failed(GPUUnavailable)
	case code == 6 && string(token) == "GRAPHICS_DISABLED":
		return failed(GraphicsDisabled)
	case code == 7 && string(token) == "UNSUPPORTED_WIDGET":
		return failed(Unsupported)
	}
	return failed(CaptureFailed)
}

// Instances es lo que se necesita de Studio para pintar una instancia del
// diseño: su widget y sus ajustes. err es un *module.Error.
type Instances interface {
	PreviewSettings(h module.Host, id, baseRevision string) (studio.WidgetKind, []byte, error)
}

// waitLimit: cada pantalla pide de una en una; en la cola solo coinciden la que
// se deja y la que se abre.
const waitLimit = 4

// order es una petición aceptada que todavía no se ha contestado.
type order struct {
	id      uint32
	account string
	job     Job
	key     photoKey
	live    bool      // con datos del simulador: no se guarda
	since   time.Time // cuándo se pidió
}

// Module atiende preview.render.
type Module struct {
	Studio   Instances
	Workshop func() *workshop.Scenes
	Fixtures string // carpeta con los datos de ejemplo
	Capturer Capturer
	active   order
	waiting  []order
	done     cache
}

func (*Module) Methods() []string { return []string{"preview.live", "preview.render"} }
func (*Module) Topics() []string  { return nil }

func (m *Module) Request(h module.Host, id uint32, method string, params json.RawMessage) (any, error) {
	if method == "preview.live" {
		var empty struct{}
		if err := module.Decode(params, &empty, "method"); err != nil {
			return nil, err
		}
		_, available := source(h)
		return module.ValueOf(Source{available && studio.Access(h) != nil && !h.Closing()}), nil
	}
	var r Request
	if err := module.Decode(params, &r, "method"); err != nil {
		return nil, err
	}
	live := r.Scene == "live" && r.Target.Kind == "instance"
	if !r.Target.shape() || (r.Scene != "demo" && !live) || (r.Scale != "1" && r.Scale != "1.25" && r.Scale != "1.5") {
		return nil, module.ErrRejected
	}
	access := studio.Access(h)
	// Con datos de ejemplo no se pinta en pista; en vivo sí, al ritmo que pide el Hub.
	if (h.Status().Live && !live) || access == nil || h.Closing() {
		return nil, module.ErrDenied
	}
	if !r.Target.valid() {
		return nil, failed(InvalidInput)
	}
	if len(m.waiting) >= waitLimit {
		return nil, module.ErrBusy
	}
	generation := h.Status().Account()
	if generation == "" {
		return nil, module.ErrCoreUnavailable
	}
	job := Job{Scale: r.Scale}
	if r.Target.Kind == "instance" {
		var err error
		if job.Kind, job.Settings, err = m.Studio.PreviewSettings(h, *r.Target.ID, *r.Target.BaseRevision); err != nil {
			return nil, err
		}
	} else {
		job.Kind = *r.Target.Widget
		if !job.Kind.Info(access).Allowed {
			return nil, module.ErrDenied
		}
		d, ok := studio.Defaults(job.Kind)
		if !ok {
			return nil, module.ErrRejected
		}
		job.Settings = d.Settings
	}
	if r.Target.Kind == "scene" {
		snapshot, err := m.Workshop().Snapshot(job.Kind, *r.Target.SceneID, *r.Target.Frame)
		switch err {
		case nil:
			job.Snapshots = []json.RawMessage{snapshot}
		case workshop.ErrNoDemo:
			return nil, failed(NoDemo)
		default:
			return nil, failed(InvalidInput)
		}
	} else if !live {
		var fail *module.Error
		if job.Snapshots, fail = exampleFrames(m.Fixtures, job.Kind); fail != nil {
			return nil, fail
		}
	}
	o := order{id: id, account: generation, job: job, key: keyOf(job), live: live, since: h.Now()}
	if live {
		core, ok := source(h)
		if !ok {
			return nil, failed(NoDemo)
		}
		// Sin pagar, lo mismo que se ve en pista.
		o.job.Basic = !access.AllowsFullWidget(string(job.Kind))
		core.LiveFrames(h.Now())
	} else if img, ok := m.done.get(o.key); ok {
		return module.ValueOf(img), nil
	}
	if m.Capturer.Busy() || len(m.waiting) > 0 {
		m.waiting = append(m.waiting, o)
		return nil, module.ErrLater
	}
	ready, err := o.fill(h)
	if err != nil {
		return nil, err
	}
	if !ready {
		m.waiting = append(m.waiting, o)
		return nil, module.ErrLater
	}
	if err := m.Capturer.Start(o.job, h.Now()); err != nil {
		return nil, err
	}
	m.active = o
	return nil, module.ErrLater
}

// fill pone en un pedido en vivo las fotos del momento, con sus tiempos reales.
// false: todavía no ha llegado ninguna.
func (o *order) fill(h module.Host) (bool, error) {
	if !o.live {
		return true, nil
	}
	core, ok := source(h)
	if !ok {
		return false, failed(NoDemo)
	}
	frames := core.LiveFrames(h.Now())
	if len(frames) == 0 {
		if h.Now().Sub(o.since) >= liveWait {
			return false, failed(NoDemo)
		}
		return false, nil
	}
	// Cada foto completa va a disco: solo se pasa la historia a los que la dibujan.
	if !examples[o.job.Kind].all {
		frames = frames[len(frames)-1:]
	}
	o.job.Snapshots, o.job.Times = nil, nil
	for _, f := range frames {
		data, err := ipc.SnapshotToJSON(f.Snapshot)
		if err != nil {
			return false, failed(CaptureFailed)
		}
		o.job.Snapshots = append(o.job.Snapshots, data)
		o.job.Times = append(o.job.Times, f.At.Sub(frames[0].At).Milliseconds())
	}
	return true, nil
}

// allowed: el permiso se mira al empezar y también mientras se hace.
func (o *order) allowed(h module.Host) bool {
	s := h.Status()
	if h.Closing() || (s.Live && !o.live) || !s.Access.Verified || s.Access.Blocked || s.Account() != o.account {
		return false
	}
	access := studio.Access(h)
	// Si el derecho completo se pierde a media foto, la entera no se entrega.
	return o.job.Kind.Info(access).Allowed &&
		(!o.live || o.job.Basic || access.AllowsFullWidget(string(o.job.Kind)))
}

// Tick entrega la foto cuando el programa acaba, caduca o se pierde el permiso,
// y empieza la siguiente.
func (m *Module) Tick(h module.Host) error {
	if m.Capturer.Busy() {
		var (
			img  Image
			fail *module.Error
		)
		if !m.active.allowed(h) {
			m.Capturer.Cancel()
			fail = module.ErrDenied
		} else {
			var done bool
			if img, done, fail = m.Capturer.Poll(h.Now()); !done {
				return nil
			}
		}
		if fail == nil && !m.active.live {
			m.done.put(m.active.key, img)
		}
		if err := reply(h, m.active.id, img, fail); err != nil {
			return err
		}
	}
	for len(m.waiting) > 0 && !m.Capturer.Busy() {
		o := m.waiting[0]
		var (
			img   Image
			ready bool
			err   error
		)
		if !o.live {
			img, ready = m.done.get(o.key)
		}
		switch {
		case !o.allowed(h):
			ready, err = false, module.ErrDenied
		case !ready:
			var filled bool
			if filled, err = o.fill(h); err == nil {
				if !filled {
					return nil // la primera foto en vivo está al llegar
				}
				if err = m.Capturer.Start(o.job, h.Now()); err == nil {
					m.active, m.waiting = o, m.waiting[1:]
					return nil
				}
			}
		}
		m.waiting = m.waiting[1:]
		if err := reply(h, o.id, img, err); err != nil {
			return err
		}
	}
	return nil
}

func reply(h module.Host, id uint32, img Image, err error) error {
	if fail, ok := err.(*module.Error); ok && fail == nil {
		err = nil
	}
	if err != nil {
		return h.Reply(id, "preview.render", nil, err)
	}
	return h.Reply(id, "preview.render", module.ValueOf(img), nil)
}

// Closing cancela la captura en curso y contesta las que esperaban.
func (m *Module) Closing(h module.Host) error {
	waiting := m.waiting
	m.waiting = nil
	if m.Capturer.Busy() {
		m.Capturer.Cancel()
		waiting = append([]order{m.active}, waiting...)
	}
	var errs []error
	for _, o := range waiting {
		errs = append(errs, reply(h, o.id, Image{}, module.ErrDenied))
	}
	return errors.Join(errs...)
}

// Close mata el proceso hijo y borra sus archivos.
func (m *Module) Close() error {
	m.Capturer.Cancel()
	return nil
}
