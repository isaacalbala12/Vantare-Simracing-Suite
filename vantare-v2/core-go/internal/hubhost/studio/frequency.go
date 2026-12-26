package studio

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/settings"
	"vantare/core/internal/jsonx"
)

const (
	maxOverrides = 256
	maxRateID    = 128
)

var (
	frequencyChoices = []uint16{1, 4, 5, 10, 15, 20, 30, 60}
	storedHz         = []uint16{0, 1, 4, 5, 10, 15, 20, 30, 40, 60}
	// Cadencias congeladas de los overlays, de maximum a minimum.
	levels   = []settings.PerformanceLevel{"maximum", "high", "balanced", "economy", "minimum"}
	widgetHz = [...]uint16{0, 60, 40, 30, 20}
	tableHz  = [...]uint16{30, 20, 15, 10, 5}
)

func frequencyView(kind WidgetKind, level settings.PerformanceLevel, override *uint16) FrequencyView {
	view := FrequencyView{OverrideHz: override, Level: level, Source: "level"}
	switch {
	case kind == RacingFlags:
		view.Source = "snapshot"
	case override != nil:
		view.AppliedHz, view.Source = *override, "override"
	default:
		index := slices.Index(levels, level)
		switch kind {
		case Standings, Relative, MulticlassRelative, BroadcastTower:
			view.AppliedHz = tableHz[index]
		default:
			view.AppliedHz = widgetHz[index]
		}
	}
	return view
}

// rates son el nivel y las frecuencias propias guardadas.
type rates struct {
	level   settings.PerformanceLevel
	widgets map[string]uint16
}

func readRates(root fields) (rates, error) {
	out := rates{level: "balanced", widgets: map[string]uint16{}}
	performance, err := child(root, "performance")
	if err != nil {
		return out, err
	}
	out.level, err = optional(performance, "level", out.level)
	if err != nil || !slices.Contains(levels, out.level) {
		return out, module.ErrProtected
	}
	raw, ok := performance["widgets"]
	if !ok {
		return out, nil
	}
	list, err := parseOrdered(raw)
	if err != nil {
		return out, err
	}
	for _, m := range list {
		var hz uint16
		if string(m.raw) == "null" || json.Unmarshal(m.raw, &hz) != nil || m.key == "" || len(m.key) > maxRateID ||
			!slices.Contains(storedHz, hz) {
			return out, module.ErrProtected
		}
		out.widgets[m.key] = hz
	}
	return out, nil
}

func (r rates) view(id string, kind WidgetKind) FrequencyView {
	if hz, ok := r.widgets[id]; ok {
		return frequencyView(kind, r.level, &hz)
	}
	return frequencyView(kind, r.level, nil)
}

// editRates reescribe performance.widgets sin reordenar lo demás; change dice
// si hubo cambio.
func editRates(root fields, change func(ordered) (ordered, bool, error)) (bool, error) {
	performance := ordered{}
	if raw, ok := root["performance"]; ok {
		var err error
		if performance, err = parseOrdered(raw); err != nil {
			return false, err
		}
	}
	at := performance.index("widgets")
	widgets := ordered{}
	if at >= 0 {
		var err error
		if widgets, err = parseOrdered(performance[at].raw); err != nil {
			return false, err
		}
	}
	widgets, changed, err := change(widgets)
	if err != nil || !changed {
		return false, err
	}
	raw, err := widgets.encode()
	if err != nil {
		return false, err
	}
	if at >= 0 {
		performance[at].raw = raw
	} else {
		performance = append(performance, member{"widgets", raw})
	}
	if root["performance"], err = performance.encode(); err != nil {
		return false, err
	}
	return true, nil
}

// setRate pone o quita (hz nil) la frecuencia propia de un overlay. Al copiar
// se conservan también las antiguas que la interfaz ya no ofrece.
func setRate(root fields, id string, hz *uint16) (bool, error) {
	if id == "" || len(id) > maxRateID || strings.ContainsRune(id, 0) || hz != nil && !slices.Contains(storedHz, *hz) {
		return false, module.ErrDenied
	}
	return editRates(root, func(widgets ordered) (ordered, bool, error) {
		at := widgets.index(id)
		if hz == nil {
			if at < 0 {
				return nil, false, nil
			}
			return slices.Delete(widgets, at, at+1), true, nil
		}
		raw, err := jsonx.Marshal(*hz)
		if err != nil {
			return nil, false, module.ErrIO
		}
		if at >= 0 {
			var old uint16
			if json.Unmarshal(widgets[at].raw, &old) != nil {
				return nil, false, module.ErrProtected
			}
			widgets[at].raw = raw
			return widgets, old != *hz, nil
		}
		if len(widgets) >= maxOverrides {
			return nil, false, module.ErrDenied
		}
		return append(widgets, member{id, raw}), true, nil
	})
}

func removeRates(root fields, ids []string) error {
	if _, ok := root["performance"]; !ok {
		return nil
	}
	_, err := editRates(root, func(widgets ordered) (ordered, bool, error) {
		before := len(widgets)
		widgets = slices.DeleteFunc(widgets, func(m member) bool { return slices.Contains(ids, m.key) })
		return widgets, len(widgets) != before, nil
	})
	return err
}

// authorizeRates impide que deshacer o rehacer cambie la frecuencia de un
// widget que el plan ya no permite. Las huérfanas no tienen a quién autorizar.
func authorizeRates(before, after fields, allowed func(WidgetKind) bool) error {
	old, err := readRates(before)
	if err != nil {
		return err
	}
	next, err := readRates(after)
	if err != nil {
		return err
	}
	var all []identity
	for _, root := range []fields{before, after} {
		list, err := instancesOf(root)
		if err != nil {
			return err
		}
		kinds, err := identities(list)
		if err != nil {
			return err
		}
		all = append(all, kinds...)
	}
	changed := maps.Clone(old.widgets)
	maps.Copy(changed, next.widgets)
	for id := range changed {
		a, inOld := old.widgets[id]
		b, inNew := next.widgets[id]
		if inOld == inNew && a == b {
			continue
		}
		if slices.ContainsFunc(all, func(i identity) bool { return i.id == id && !allowed(i.kind) }) {
			return module.ErrDenied
		}
	}
	return nil
}
