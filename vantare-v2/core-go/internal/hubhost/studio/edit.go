package studio

// Cada orden es una escritura comparada con lo leído y un paso de historial.

import (
	"bytes"
	"errors"
	"slices"
	"strconv"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	"vantare/core/internal/launcher"
	"vantare/core/internal/services"
)

// Edit es una orden de edición. Op es el método sin "studio.".
type Edit struct {
	Op      string
	ID      string
	Visible bool            // visibility
	Kind    WidgetKind      // add
	At      *Point          // add
	Patch   *InstancePatch  // instance
	Change  *GeometryChange // geometry
	Canvas  *CanvasChoice   // canvas
}

func (m *Module) conflict(access *ipc.CatalogAccess) *module.Error {
	return &module.Error{Kind: "studioConflict", Data: conflictData{m.view(access)}}
}

type conflictData struct {
	Current View `json:"current"`
}

// openRevision abre lo que hay en disco solo si es la revisión que vio la
// interfaz; si no, conflicto con la vista actual.
func (m *Module) openRevision(revision string, access *ipc.CatalogAccess) (*opened, error) {
	if !launcher.IsLocalPath(m.path) {
		return nil, module.ErrDenied
	}
	data, err := m.files.ReadOptional(m.path, layoutLimit)
	if err != nil {
		return nil, module.ErrProtected
	}
	if data == nil || services.ContentHash(data) != revision {
		return nil, m.conflict(access)
	}
	o, err := projectAll(data, m.Monitors, m.pinned)
	if errors.Is(err, errNoMonitor) {
		err = module.ErrProtected
	}
	return o, err
}

// Edit aplica una orden sobre la revisión dada. added es el overlay creado.
func (m *Module) Edit(edit Edit, revision string, access *ipc.CatalogAccess) (view View, added string, err error) {
	o, err := m.openRevision(revision, access)
	if err != nil {
		return view, "", err
	}
	monitor := o.monitor
	m.pinned = &monitor
	field := ""
	if edit.Patch != nil {
		field = edit.Patch.Field
	}
	settingsEdit := edit.Op == "instance" && field == "settings"
	geometry := edit.Op == "geometry" || edit.Op == "canvas" || edit.Op == "duplicate" || edit.Op == "add" && edit.At != nil
	// Una disposición que ya no cabe en una trama no se puede revisar entera.
	if (settingsEdit || geometry) && !m.fitsFrame(o, access) {
		return view, "", module.ErrProtected
	}
	if m.revision != "" && m.revision != revision {
		m.undo, m.redo = nil, nil
	}
	known, err := identities(o.instances)
	if err != nil {
		return view, "", err
	}
	after, err := m.apply(o, edit, access)
	if err != nil {
		return view, "", err
	}
	if (settingsEdit || geometry || edit.Op == "instance" && field == "frequency") && bytes.Equal(after, o.observed) {
		return m.view(access), "", nil
	}
	added, err = m.authorize(o, after, edit.Op, settingsEdit || geometry, known, access)
	if err != nil {
		return view, "", err
	}
	err = m.files.Save(m.path, after, o.observed, module.SaveOptions{Limit: layoutLimit})
	switch {
	case errors.Is(err, module.ErrFileConflict):
		return view, "", m.conflict(access)
	case errors.Is(err, module.ErrFileBusy):
		return view, "", module.ErrBusy
	case err != nil:
		return view, "", module.ErrIO
	}
	switch edit.Op {
	case "undo":
		m.undo = m.undo[:len(m.undo)-1]
		m.redo = append(m.redo, o.observed)
	case "redo":
		m.redo = m.redo[:len(m.redo)-1]
		m.undo = append(m.undo, o.observed)
	default:
		m.undo = append(m.undo, o.observed)
		m.redo = nil
		if len(m.undo) > HistoryLimit {
			m.undo = slices.Delete(m.undo, 0, 1)
		}
	}
	m.revision = services.ContentHash(after)
	return m.view(access), added, nil
}

// authorize comprueba lo que se va a escribir con los permisos de ahora:
// deshacer puede cruzar un cambio de plan y devolver un overlay de pago.
func (m *Module) authorize(o *opened, after []byte, op string, checkSize bool, known []identity, access *ipc.CatalogAccess) (string, error) {
	root, err := parseObject(after)
	if err != nil {
		return "", err
	}
	if op == "undo" || op == "redo" {
		// o.root sigue siendo lo que hay en disco: deshacer no lo toca.
		allowed := func(kind WidgetKind) bool { return kind.Info(access).Allowed }
		if err := authorizeRates(o.root, root, allowed); err != nil {
			return "", err
		}
	}
	restored, err := instancesOf(root)
	if err != nil {
		return "", err
	}
	canvas, err := canvasOf(root, o.monitor)
	if err != nil {
		return "", err
	}
	rates, err := readRates(root)
	if err != nil {
		return "", err
	}
	adding := op == "add" || op == "duplicate"
	added := ""
	var projected []Instance
	for _, f := range restored {
		item, err := project(f, access)
		if err != nil {
			return "", err
		}
		item.Frequency = rates.view(item.ID, item.Kind)
		if err := relative(&item, o.monitor, canvas); err != nil {
			return "", err
		}
		existed := slices.Contains(known, identity{item.ID, item.Kind})
		parent, err := companion(f)
		if err != nil {
			return "", err
		}
		if adding && !existed && parent == nil {
			added = item.ID
		}
		if !existed && item.Locked {
			return "", module.ErrDenied
		}
		if checkSize && parent == nil {
			projected = append(projected, item)
		}
	}
	if checkSize && !m.fits(o.sized(projected, canvas, access)) {
		return "", module.ErrProtected
	}
	return added, nil
}

// apply devuelve los bytes que quedarían; los observados si no cambia nada.
func (m *Module) apply(o *opened, edit Edit, access *ipc.CatalogAccess) ([]byte, error) {
	switch edit.Op {
	case "undo", "redo":
		history := m.undo
		if edit.Op == "redo" {
			history = m.redo
		}
		if len(history) == 0 {
			return nil, module.ErrDenied
		}
		return history[len(history)-1], nil
	case "visibility":
		return o.setVisible(edit.ID, edit.Visible)
	case "remove":
		return o.remove(edit.ID)
	case "instance":
		return o.patch(edit.ID, *edit.Patch, access)
	case "duplicate":
		return o.duplicate(edit.ID, access)
	case "add":
		return o.add(edit.Kind, edit.At, access)
	case "geometry":
		return o.changed(o.geometry(edit.ID, *edit.Change, access))
	case "canvas":
		if access == nil {
			return nil, module.ErrDenied
		}
		return o.changed(o.chooseCanvas(*edit.Canvas))
	}
	return nil, module.ErrDenied
}

func (o *opened) changed(changed bool, err error) ([]byte, error) {
	if err != nil || !changed {
		return o.observed, err
	}
	return o.bytes()
}

// setVisible arrastra a las acompañantes.
func (o *opened) setVisible(id string, visible bool) ([]byte, error) {
	if _, err := o.find(id); err != nil {
		return nil, err
	}
	for _, f := range o.instances {
		own, err := read[string](f, "id")
		if err != nil {
			return nil, err
		}
		parent, err := companion(f)
		if err != nil {
			return nil, err
		}
		if own == id || parent != nil && *parent == id {
			if err := put(f, "visible", visible); err != nil {
				return nil, err
			}
		}
	}
	return o.bytes()
}

func (o *opened) remove(id string) ([]byte, error) {
	if _, err := o.find(id); err != nil {
		return nil, err
	}
	var removed []string
	for _, f := range o.instances {
		own, err := read[string](f, "id")
		if err != nil {
			return nil, err
		}
		parent, err := companion(f)
		if err != nil {
			return nil, err
		}
		if own == id || parent != nil && *parent == id {
			removed = append(removed, own)
		}
	}
	o.instances = slices.DeleteFunc(o.instances, func(f fields) bool {
		own, err := read[string](f, "id")
		return err == nil && slices.Contains(removed, own)
	})
	if err := removeRates(o.root, removed); err != nil {
		return nil, err
	}
	return o.bytes()
}

func (o *opened) patch(id string, patch InstancePatch, access *ipc.CatalogAccess) ([]byte, error) {
	f, err := o.find(id)
	if err != nil {
		return nil, err
	}
	switch patch.Field {
	case "frequency":
		var hz *uint16
		if err := module.Decode(patch.Value, &hz); err != nil {
			return nil, err
		}
		stored, err := object(f, "settings")
		if err != nil {
			return nil, err
		}
		kind, err := read[WidgetKind](stored, "kind")
		if err != nil {
			return nil, err
		}
		if kind == RacingFlags || !kind.Info(access).Allowed {
			return nil, module.ErrDenied
		}
		return o.changed(setRate(o.root, id, hz))
	case "settings":
		parsed, err := parseSettingsPatch(patch.Value)
		if err != nil {
			return nil, module.ErrDenied
		}
		return o.changed(writeSettings(f, parsed, access))
	case "opacity":
		var v uint8
		if err := module.Decode(patch.Value, &v); err != nil || v < OpacityMin || v > OpacityMax {
			return nil, module.ErrDenied
		}
		err = put(f, "opacity", Coordinate(float64(v)/100))
	case "showIn":
		var v ShowIn
		if err := module.Decode(patch.Value, &v); err != nil {
			return nil, module.ErrDenied
		}
		stored, childErr := child(f, "showIn")
		if childErr != nil {
			return nil, childErr
		}
		err = errors.Join(put(stored, "practice", v.Practice), put(stored, "qualifying", v.Qualifying), put(stored, "race", v.Race))
		f["showIn"] = stored.Encode()
	case "offTrack":
		var v string
		if err := module.Decode(patch.Value, &v); err != nil {
			return nil, err
		}
		if v == "alwaysVisible" {
			v = "always_visible"
		}
		err = put(f, "offTrack", v)
	default:
		return nil, module.ErrDenied
	}
	if err != nil {
		return nil, module.ErrIO
	}
	return o.bytes()
}

func inCatalog(kind WidgetKind) bool { return slices.Contains(CatalogKinds, kind) }

func (o *opened) taken() []rect {
	out := make([]rect, len(o.projected))
	for i, item := range o.projected {
		out[i] = rect{float64(item.X), float64(item.Y), float64(item.Size.Width), float64(item.Size.Height)}
	}
	return out
}

// place escribe una posición dada en coordenadas de lienzo.
func (o *opened) place(f fields, at pair) error {
	x, err := coordinate(at.x + o.monitor.X)
	if err != nil {
		return err
	}
	y, err := coordinate(at.y + o.monitor.Y)
	if err != nil {
		return err
	}
	return errors.Join(put(f, "x", x), put(f, "y", y))
}

func (o *opened) add(kind WidgetKind, at *Point, access *ipc.CatalogAccess) ([]byte, error) {
	if !kind.Info(access).Allowed || !inCatalog(kind) || len(o.instances) >= InstanceLimit {
		return nil, module.ErrDenied
	}
	defaults, ok := Defaults(kind)
	if !ok {
		return nil, module.ErrProtected
	}
	used := map[string]bool{}
	for _, item := range o.projected {
		used[item.ID] = true
	}
	id := freeID(used, func(string) bool { return true })
	bounds := pair{float64(o.canvas.Width), float64(o.canvas.Height)}
	var where pair
	if at != nil {
		where = pair{float64(at.X), float64(at.Y)}
		if where.x < 0 || where.y < 0 || where.x >= bounds.x || where.y >= bounds.y {
			return nil, module.ErrRejected
		}
	} else {
		var found bool
		if where, found = freeSpot(bounds, pair{float64(defaults.Size.Width), float64(defaults.Size.Height)}, o.taken()); !found {
			return nil, module.ErrProtected
		}
	}
	f := fields{}
	if err := errors.Join(put(f, "id", id), o.place(f, where), put(f, "visible", true), put(f, "opacity", Coordinate(1))); err != nil {
		return nil, err
	}
	f["settings"] = defaults.Settings
	o.instances = append(o.instances, f)
	return o.bytes()
}

// freeID es el primer widget-N libre que además cumpla también.
func freeID(used map[string]bool, also func(string) bool) string {
	for n := 1; ; n++ {
		if id := "widget-" + strconv.Itoa(n); !used[id] && also(id) {
			return id
		}
	}
}

func (o *opened) duplicate(source string, access *ipc.CatalogAccess) ([]byte, error) {
	if len(o.instances) >= InstanceLimit {
		return nil, module.ErrDenied
	}
	f, err := o.find(source)
	if err != nil {
		return nil, err
	}
	item, err := project(f, access)
	if err != nil {
		return nil, err
	}
	if item.Locked || !inCatalog(item.Kind) {
		return nil, module.ErrDenied
	}
	rates, err := readRates(o.root)
	if err != nil {
		return nil, err
	}
	// Una frecuencia huérfana no pasa a ser la de la copia.
	used := map[string]bool{}
	for _, other := range o.projected {
		used[other.ID] = true
	}
	for id := range rates.widgets {
		used[id] = true
	}
	id := freeID(used, func(id string) bool { return item.Kind != SessionAlerts || !used[id+"-mini"] })
	size := pair{float64(item.Size.Width), float64(item.Size.Height)}
	canvas := pair{float64(o.canvas.Width), float64(o.canvas.Height)}
	if !positive(size) || !positive(canvas) {
		return nil, module.ErrProtected
	}
	// 20 px en diagonal sin salirse. Las operaciones van en el mismo orden que
	// en la interfaz: el redondeo acaba en el archivo.
	offset := func(at, origin, length, total float64) float64 {
		center := at - origin + 20 + length/2
		return clamp(center-length/2, 0, max(total-length, 0))
	}
	where := pair{
		offset(float64(item.X), o.monitor.X, size.x, canvas.x),
		offset(float64(item.Y), o.monitor.Y, size.y, canvas.y),
	}
	copied := fields{}
	for key, value := range f {
		copied[key] = value
	}
	if err := errors.Join(put(copied, "id", id), o.place(copied, where)); err != nil {
		return nil, err
	}
	var hz *uint16
	if own, ok := rates.widgets[source]; ok {
		hz = &own
	}
	if _, err := setRate(o.root, id, hz); err != nil {
		return nil, err
	}
	o.instances = append(o.instances, copied)
	return o.bytes()
}

func onlySize(f fields) bool {
	for key := range f {
		if key != "width" && key != "height" {
			return false
		}
	}
	return true
}

// chooseCanvas fija el lienzo o vuelve al del monitor. Nunca tira campos que
// no conoce.
func (o *opened) chooseCanvas(choice CanvasChoice) (bool, error) {
	old, err := nullable(o.root, "canvasResolution")
	if choice.Kind == "monitor" {
		if err != nil || old == nil {
			return false, err
		}
		if !onlySize(old) {
			return false, module.ErrProtected
		}
		delete(o.root, "canvasResolution")
	} else {
		width, height := float64(*choice.Width), float64(*choice.Height)
		for _, v := range []float64{width, height} {
			if !(v >= 64 && v <= SizeLimit) {
				return false, module.ErrRejected
			}
		}
		if o.canvas.Source == "custom" && float64(o.canvas.Width) == width && float64(o.canvas.Height) == height {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if old == nil {
			old = fields{}
		}
		if err := errors.Join(put(old, "width", *choice.Width), put(old, "height", *choice.Height)); err != nil {
			return false, err
		}
		o.root["canvasResolution"] = old.Encode()
	}
	o.canvas, err = canvasOf(o.root, o.monitor)
	return err == nil, err
}

// move escribe x e y de pantalla; false si ya estaban.
func move(f fields, at pair) (bool, error) {
	x, err := coordinate(at.x)
	if err != nil {
		return false, err
	}
	y, err := coordinate(at.y)
	if err != nil {
		return false, err
	}
	oldX, err := read[float64](f, "x")
	if err != nil {
		return false, err
	}
	oldY, err := read[float64](f, "y")
	if err != nil || near(oldX, at.x) && near(oldY, at.y) {
		return false, err
	}
	return true, errors.Join(put(f, "x", x), put(f, "y", y))
}

func (o *opened) geometry(id string, change GeometryChange, access *ipc.CatalogAccess) (bool, error) {
	if change.Kind == "move" || change.Kind == "resize" {
		for _, v := range []Coordinate{*change.X, *change.Y} {
			if !(float64(v) >= -nudgeLimit && float64(v) <= nudgeLimit) {
				return false, module.ErrRejected
			}
		}
	}
	f, err := o.find(id)
	if err != nil {
		return false, err
	}
	item, err := project(f, access)
	if err != nil {
		return false, err
	}
	if item.Locked {
		return false, module.ErrDenied
	}
	screen := func(x, y float64) pair { return pair{x + o.monitor.X, y + o.monitor.Y} }
	size := pair{float64(item.Size.Width), float64(item.Size.Height)}
	switch change.Kind {
	case "move":
		return move(f, screen(float64(*change.X), float64(*change.Y)))
	case "anchor":
		at, ok := anchor(size, pair{float64(o.canvas.Width), float64(o.canvas.Height)}, *change.Column, *change.Row)
		if !ok {
			return false, module.ErrRejected
		}
		return move(f, screen(at.x, at.y))
	case "autoSize":
		stored, err := child(f, "geometry")
		if err != nil {
			return false, err
		}
		saved, err := nullable(stored, "size")
		if err != nil || saved == nil {
			return false, err
		}
		if !onlySize(saved) {
			return false, module.ErrProtected
		}
		delete(stored, "size")
		f["geometry"] = stored.Encode()
		return true, nil
	case "aspectLocked":
		if item.AspectLocked == *change.Value {
			return false, nil
		}
		stored, err := child(f, "geometry")
		if err != nil {
			return false, err
		}
		err = put(stored, "aspectLocked", *change.Value)
		f["geometry"] = stored.Encode()
		return true, err
	case "resize":
		requested := pair{float64(*change.Width), float64(*change.Height)}
		return resize(f, size, item.AspectLocked, screen(float64(*change.X), float64(*change.Y)), requested)
	}
	return false, module.ErrDenied
}

// resize guarda un tamaño solo si es exactamente el pedido tras acotarlo.
func resize(f fields, previous pair, locked bool, at, requested pair) (bool, error) {
	if requested.x <= 0 || requested.y <= 0 {
		return false, module.ErrRejected
	}
	// Un viaje de ida y vuelta por el tamaño del pintor no es un cambio de
	// proporción; los límites no se relajan.
	if sameSize(previous.x, requested.x) && sameSize(previous.y, requested.y) &&
		requested.x >= minWidth && requested.x <= maxWidth && requested.y >= minHeight && requested.y <= maxHeight {
		requested = previous
	}
	next, ok := boundedSize(previous, requested, locked)
	if !ok || !near(next.x, requested.x) || !near(next.y, requested.y) {
		return false, module.ErrRejected
	}
	if sameSize(previous.x, next.x) && sameSize(previous.y, next.y) {
		next = previous
	}
	stored, err := child(f, "geometry")
	if err != nil {
		return false, err
	}
	size, err := nullable(stored, "size")
	if err != nil {
		return false, err
	}
	changed := size == nil
	if !changed {
		width, errWidth := read[float64](size, "width")
		height, errHeight := read[float64](size, "height")
		changed = errWidth != nil || !near(width, next.x) || errHeight != nil || !near(height, next.y)
	}
	moved, err := move(f, at)
	if err != nil || !changed {
		return moved, err
	}
	if size == nil {
		size = fields{}
	}
	err = errors.Join(put(size, "width", Coordinate(next.x)), put(size, "height", Coordinate(next.y)))
	stored["size"] = size.Encode()
	f["geometry"] = stored.Encode()
	return true, err
}
