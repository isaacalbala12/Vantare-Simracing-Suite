// Package preview pide una sola imagen al programa de overlays (Rust): sin
// caché, sin datos en vivo y sin archivos elegidos por el renderer.
package preview

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"strings"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/studio"
	"vantare/core/internal/hubhost/workshop"
)

const (
	PNGLimit  = 512 * 1024
	AxisLimit = 4096
	TimeoutMs = 15_000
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

func hex64(s string) bool {
	return len(s) == 64 && !strings.ContainsFunc(s, func(r rune) bool {
		return (r < '0' || r > '9') && (r < 'a' || r > 'f')
	})
}

// shape exige justo los campos de la variante (deny_unknown_fields de Rust).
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
	return *t.ID != "" && len(*t.ID) <= studio.IDLimit && !strings.Contains(*t.ID, "\x00") && hex64(*t.BaseRevision)
}

// Request es preview.render.
type Request struct {
	Target Target `json:"target"`
	Scene  string `json:"scene"` // demo
	Scale  string `json:"scale"` // 1, 1.25 o 1.5: es el argumento --scale
}

// Image es la respuesta.
type Image struct {
	Width     uint32 `json:"width"`
	Height    uint32 `json:"height"`
	PNGBase64 string `json:"pngBase64"`
}

type imageReply struct {
	Value Image `json:"value"`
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
	}
	return failed(CaptureFailed)
}

// Instances es lo que se necesita de Studio para pintar una instancia del
// diseño: su widget y sus ajustes. err es un *module.Error.
type Instances interface {
	PreviewSettings(h module.Host, id, baseRevision string) (studio.WidgetKind, []byte, error)
}

// Module atiende preview.render.
type Module struct {
	Studio   Instances
	Workshop func() *workshop.Scenes
	Capturer Capturer
	id       uint32
	kind     studio.WidgetKind
	account  string
}

func (*Module) Methods() []string { return []string{"preview.render"} }
func (*Module) Topics() []string  { return nil }

func (m *Module) Request(h module.Host, id uint32, _ string, params json.RawMessage) (any, error) {
	var r Request
	if err := module.Decode(params, &r, "method"); err != nil {
		return nil, err
	}
	if !r.Target.shape() || r.Scene != "demo" || (r.Scale != "1" && r.Scale != "1.25" && r.Scale != "1.5") {
		return nil, module.ErrRejected
	}
	access := studio.Access(h)
	if h.Status().Live || access == nil || closing(h) {
		return nil, module.ErrDenied
	}
	if !r.Target.valid() {
		return nil, failed(InvalidInput)
	}
	if m.Capturer.Busy() {
		return nil, module.ErrBusy
	}
	generation := h.Status().Account()
	if generation == "" {
		return nil, module.ErrCoreUnavailable
	}
	var (
		kind     studio.WidgetKind
		settings []byte
		snapshot []byte
		err      error
	)
	if r.Target.Kind == "instance" {
		if kind, settings, err = m.Studio.PreviewSettings(h, *r.Target.ID, *r.Target.BaseRevision); err != nil {
			return nil, err
		}
	} else {
		kind = *r.Target.Widget
		if !kind.Info(access).Allowed {
			return nil, module.ErrDenied
		}
		if r.Target.Kind == "scene" {
			snapshot, err = m.Workshop().Snapshot(kind, *r.Target.SceneID, *r.Target.Frame)
			switch err {
			case nil:
			case workshop.ErrNoDemo:
				return nil, failed(NoDemo)
			default:
				return nil, failed(InvalidInput)
			}
		}
		d, ok := studio.Defaults(kind)
		if !ok {
			return nil, module.ErrRejected
		}
		settings = d.Settings
	}
	if err := m.Capturer.Start(Job{Kind: kind, Scale: r.Scale, Settings: settings, Snapshot: snapshot}, h.Now()); err != nil {
		return nil, err
	}
	m.id, m.kind, m.account = id, kind, generation
	return nil, module.ErrLater
}

// Tick entrega la respuesta cuando el programa acaba, caduca o se pierde el permiso.
func (m *Module) Tick(h module.Host) error {
	if !m.Capturer.Busy() {
		return nil
	}
	s := h.Status()
	allowed := !closing(h) && !s.Live && s.Access.Verified && !s.Access.Blocked &&
		s.Account() == m.account && m.kind.Info(studio.Access(h)).Allowed
	var (
		img  Image
		fail *module.Error
	)
	if !allowed {
		m.Capturer.Cancel()
		fail = module.ErrDenied
	} else {
		var done bool
		if img, done, fail = m.Capturer.Poll(h.Now()); !done {
			return nil
		}
	}
	if fail != nil {
		return h.Reply(m.id, "preview.render", nil, fail)
	}
	return h.Reply(m.id, "preview.render", imageReply{img}, nil)
}

// closing pregunta al anfitrión si hay un cierre pendiente; el usuario puede
// cancelarlo, así que no se recuerda.
func closing(h module.Host) bool {
	c, ok := h.(interface{ Closing() bool })
	return ok && c.Closing()
}

// Closing cancela la captura en curso y la contesta.
func (m *Module) Closing(h module.Host) error {
	if !m.Capturer.Busy() {
		return nil
	}
	m.Capturer.Cancel()
	return h.Reply(m.id, "preview.render", nil, module.ErrDenied)
}

// Close mata el proceso hijo y borra sus archivos.
func (m *Module) Close() error {
	m.Capturer.Cancel()
	return nil
}
