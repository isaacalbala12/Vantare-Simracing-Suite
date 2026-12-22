package studio

// Lectura de la disposición y su proyección sobre el monitor y el lienzo.

import (
	"errors"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/settings"
	"vantare/core/internal/ipc"
)

const layoutLimit = 1 << 20

var errNoMonitor = errors.New("studio: monitor no disponible")

// readBytes hace que settings valide unos bytes ya leídos, sin releer.
type readBytes struct {
	module.Files
	data []byte
}

func (r readBytes) ReadOptional(string, int64) ([]byte, error) { return r.data, nil }

func openDocument(data []byte) (settings.Document, error) {
	document, err := settings.OpenDocument(readBytes{data: data}, "")
	if err != nil || !utf8.Valid(data) {
		return document, module.ErrProtected
	}
	return document, nil
}

type identity struct {
	id   string
	kind WidgetKind
}

func instancesOf(root fields) ([]fields, error) {
	raw, ok := root["instances"]
	if !ok {
		return nil, module.ErrProtected
	}
	return objects(raw)
}

func identities(instances []fields) ([]identity, error) {
	out := make([]identity, len(instances))
	for i, f := range instances {
		settings, err := object(f, "settings")
		if err != nil {
			return nil, err
		}
		if out[i].kind, err = read[WidgetKind](settings, "kind"); err != nil {
			return nil, err
		}
		if out[i].id, err = read[string](f, "id"); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// companion es el overlay al que acompaña una instancia interna (la mini de
// los avisos); nil en las demás.
func companion(instance fields) (*string, error) {
	settings, err := object(instance, "settings")
	if err != nil {
		return nil, err
	}
	return optional[*string](settings, "companionFor", nil)
}

func coordinate(v float64) (Coordinate, error) {
	if math.IsNaN(v) || !validCoordinate(v) {
		return 0, module.ErrProtected
	}
	return Coordinate(v), nil
}

func readCoordinate(f fields, key string) (Coordinate, error) {
	v, err := read[float64](f, key)
	if err != nil {
		return 0, err
	}
	return coordinate(v)
}

// project lee una instancia en coordenadas de pantalla y sin frecuencia.
func project(f fields, access *ipc.CatalogAccess) (Instance, error) {
	var out Instance
	var err error
	fail := func() (Instance, error) { return Instance{}, module.ErrProtected }
	out.ID, err = read[string](f, "id")
	if err != nil || out.ID == "" || len(out.ID) > IDLimit || strings.ContainsRune(out.ID, 0) {
		return fail()
	}
	if out.X, err = readCoordinate(f, "x"); err != nil {
		return fail()
	}
	if out.Y, err = readCoordinate(f, "y"); err != nil {
		return fail()
	}
	stored, err := object(f, "settings")
	if err != nil {
		return fail()
	}
	if out.Kind, err = read[WidgetKind](stored, "kind"); err != nil {
		return fail()
	}
	opacity, err := optional(f, "opacity", 1.0)
	if err != nil {
		return fail()
	}
	out.Opacity = uint8(math.Round(clamp(opacity, 0, 1) * 100))
	geometry, err := child(f, "geometry")
	if err != nil {
		return fail()
	}
	size, err := nullable(geometry, "size")
	if err != nil {
		return fail()
	}
	defaults, ok := Defaults(out.Kind)
	if !ok {
		return fail()
	}
	width, height := float64(defaults.Size.Width), float64(defaults.Size.Height)
	out.SizeMode = "auto"
	if size != nil {
		if width, err = read[float64](size, "width"); err != nil {
			return fail()
		}
		if height, err = read[float64](size, "height"); err != nil {
			return fail()
		}
		out.SizeMode = "explicit"
	}
	for _, v := range []float64{width, height} {
		if !(v > 0 && v <= math.MaxFloat32) {
			return fail()
		}
	}
	if size != nil {
		width, height = clamp(width, minWidth, maxWidth), clamp(height, minHeight, maxHeight)
	}
	out.Size = OverlaySize{Coordinate(width), Coordinate(height)}
	offTrack, err := optional(f, "offTrack", "inherit")
	if err != nil {
		return fail()
	}
	switch offTrack {
	case "inherit", "hide":
		out.OffTrack = offTrack
	case "always_visible":
		out.OffTrack = "alwaysVisible"
	default:
		return fail()
	}
	typed, err := typedSettings(out.Kind, stored)
	if err != nil {
		return fail()
	}
	out.Settings = &typed
	if out.Visible, err = optional(f, "visible", true); err != nil {
		return fail()
	}
	out.Locked = !out.Kind.Info(access).Allowed
	showIn, err := child(f, "showIn")
	if err != nil {
		return fail()
	}
	for _, v := range []struct {
		key string
		to  *bool
	}{{"practice", &out.ShowIn.Practice}, {"qualifying", &out.ShowIn.Qualifying}, {"race", &out.ShowIn.Race}} {
		if *v.to, err = optional(showIn, v.key, true); err != nil {
			return fail()
		}
	}
	if out.AspectLocked, err = optional(geometry, "aspectLocked", true); err != nil {
		return fail()
	}
	out.Frequency = frequencyView(out.Kind, "balanced", nil)
	out.CanvasPlacement = "inside"
	return out, nil
}

// relative pasa la posición al lienzo.
func relative(item *Instance, monitor Monitor, canvas CanvasView) error {
	x, err := coordinate(float64(item.X) - monitor.X)
	if err != nil {
		return err
	}
	y, err := coordinate(float64(item.Y) - monitor.Y)
	if err != nil {
		return err
	}
	item.X, item.Y = x, y
	item.CanvasPlacement = "inside"
	if x < 0 || y < 0 || float64(x)+float64(item.Size.Width) > float64(canvas.Width) ||
		float64(y)+float64(item.Size.Height) > float64(canvas.Height) {
		item.CanvasPlacement = "outside"
	}
	return nil
}

func canvasOf(root fields, monitor Monitor) (CanvasView, error) {
	custom, err := nullable(root, "canvasResolution")
	if err != nil {
		return CanvasView{}, err
	}
	width, height, source := monitor.Width, monitor.Height, "monitor"
	if custom != nil {
		if width, err = read[float64](custom, "width"); err != nil {
			return CanvasView{}, err
		}
		if height, err = read[float64](custom, "height"); err != nil {
			return CanvasView{}, err
		}
		source = "custom"
	}
	if !(width >= 64 && width <= SizeLimit && height >= 64 && height <= SizeLimit) {
		return CanvasView{}, module.ErrProtected
	}
	return CanvasView{Coordinate(width), Coordinate(height), source}, nil
}

// opened es una disposición válida ya proyectada.
type opened struct {
	observed  []byte
	root      fields
	instances []fields
	projected []Instance // una por instancia, acompañantes incluidas
	monitor   Monitor
	canvas    CanvasView
}

func (o *opened) monitorSize() *OverlaySize {
	return &OverlaySize{Coordinate(o.monitor.Width), Coordinate(o.monitor.Height)}
}

// projectAll valida la disposición entera. pinned es el monitor ya elegido en
// esta sesión: si desaparece no se elige otro.
func projectAll(data []byte, monitors func() []Monitor, pinned *Monitor) (*opened, error) {
	document, err := openDocument(data)
	if err != nil || document.Observed == nil {
		return nil, module.ErrProtected
	}
	o := &opened{observed: document.Observed, root: document.Fields}
	if o.instances, err = instancesOf(o.root); err != nil || len(o.instances) > InstanceLimit {
		return nil, module.ErrProtected
	}
	rates, err := readRates(o.root)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	positions := make([]position, 0, len(o.instances))
	for _, f := range o.instances {
		item, err := project(f, nil)
		if err != nil {
			return nil, err
		}
		item.Frequency = rates.view(item.ID, item.Kind)
		if _, err := companion(f); err != nil || seen[item.ID] {
			return nil, module.ErrProtected
		}
		seen[item.ID] = true
		o.projected = append(o.projected, item)
		positions = append(positions, position{pair{float64(item.X), float64(item.Y)}, item.Visible})
	}
	available := monitors()
	if pinned != nil {
		if !slices.Contains(available, *pinned) {
			return nil, errNoMonitor
		}
		o.monitor = *pinned
	} else {
		var ok bool
		if o.monitor, ok = chooseMonitor(available, positions); !ok {
			return nil, errNoMonitor
		}
	}
	if !positive(pair{o.monitor.Width, o.monitor.Height}) {
		return nil, errNoMonitor
	}
	if o.canvas, err = canvasOf(o.root, o.monitor); err != nil {
		return nil, err
	}
	for i := range o.projected {
		if err := relative(&o.projected[i], o.monitor, o.canvas); err != nil {
			return nil, err
		}
	}
	return o, nil
}

// selectable son las instancias que ve la interfaz, con lo que permite el plan.
func (o *opened) selectable(access *ipc.CatalogAccess) []Instance {
	out := []Instance{}
	for i, item := range o.projected {
		if parent, err := companion(o.instances[i]); err != nil || parent != nil {
			continue
		}
		item.Locked = !item.Kind.Info(access).Allowed
		out = append(out, item)
	}
	return out
}

func (o *opened) bytes() ([]byte, error) {
	o.root["instances"] = encodeList(o.instances)
	data := o.root.Encode()
	if len(data) > layoutLimit {
		return nil, module.ErrProtected
	}
	return data, nil
}

// find da la instancia id; las acompañantes no se editan.
func (o *opened) find(id string) (fields, error) {
	for _, f := range o.instances {
		if found, err := read[string](f, "id"); err == nil && found == id {
			if parent, err := companion(f); err != nil || parent != nil {
				break
			}
			return f, nil
		}
	}
	return nil, module.ErrDenied
}
