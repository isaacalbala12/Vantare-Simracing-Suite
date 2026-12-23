package settings

// El final del primer arranque: el kit en la disposición (sin crearla nunca), su
// presentación y, solo si todo va bien, la marca de completado.

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"vantare/core/internal/services"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/onboarding"
)

// Dónde coloca el primer arranque cada widget.
var kitPositions = map[onboarding.WidgetKind][2]int{
	"standings": {60, 70}, "relative": {690, 770}, "delta": {730, 70}, "pedals": {1580, 760}, "racing-flags": {580, 70},
	"head-to-head": {730, 480}, "fuel-strategy": {60, 550}, "track-weather": {60, 850}, "broadcast-tower": {1500, 70},
	"track-map": {1350, 550},
}

// Onboarding implementa onboarding.Settings.
func (s *Settings) Onboarding() (bool, string) {
	view := s.Refresh()
	return view.General.OnboardingCompleted, view.Revision
}

// Layout implementa onboarding.Settings: hay un diseño usable y su huella.
func (s *Settings) Layout() (bool, *string) {
	path := s.layout.path
	if info, err := os.Stat(path); err == nil && info.Size() > layoutLimit {
		return false, nil
	}
	document, err := OpenDocument(s.files, path)
	if err != nil || document.Observed == nil {
		return false, nil
	}
	if _, _, err := s.instances(document); err != nil {
		return false, nil
	}
	revision := services.ContentHash(document.Observed)
	return true, &revision
}

// instances valida los widgets colocados y devuelve sus ids.
func (s *Settings) instances(d Document) ([]Fields, map[string]bool, error) {
	var raw []json.RawMessage
	if !d.Fields.value("instances", &raw) || len(raw) > instanceLimit {
		return nil, nil, module.ErrProtected
	}
	items := make([]Fields, len(raw))
	ids := map[string]bool{}
	for i, value := range raw {
		item, err := ParseFields(value)
		var id string
		var x, y float64
		var settings struct {
			Kind *string `json:"kind"`
		}
		if err != nil || !item.value("id", &id) || strings.TrimSpace(id) == "" || len(id) > 128 || ids[id] ||
			!item.value("x", &x) || !item.value("y", &y) || !finite(x) || !finite(y) ||
			!item.value("settings", &settings) || settings.Kind == nil {
			return nil, nil, module.ErrProtected
		}
		if _, known := s.widgets(*settings.Kind); !known {
			return nil, nil, module.ErrProtected
		}
		items[i], ids[id] = item, true
	}
	return items, ids, nil
}

var errMoved = errors.New("hub: the layout moved")

// applyKit enseña el kit y oculta lo demás. false: no había diseño que tocar.
func (s *Settings) applyKit(kit []onboarding.WidgetKind, level onboarding.PerformanceLevel, revision *string) (bool, error) {
	if !onboarding.ValidKit(kit) {
		return false, module.ErrDenied
	}
	path := s.layout.path
	if revision == nil {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return false, module.ErrIO
		}
		if ready, _ := s.Layout(); ready {
			return false, errMoved
		}
		return false, nil
	}
	document, err := OpenDocument(s.files, path)
	if err != nil || services.ContentHash(document.Observed) != *revision {
		return false, errMoved
	}
	if document.Observed == nil {
		return false, nil
	}
	items, ids, err := s.instances(document)
	if err != nil {
		return false, err
	}
	present := map[onboarding.WidgetKind]bool{}
	for _, item := range items {
		var settings struct {
			Kind onboarding.WidgetKind `json:"kind"`
		}
		var head map[string]any
		if !item.value("settings", &head) {
			return false, module.ErrProtected
		}
		name, _ := head["kind"].(string)
		settings.Kind = onboarding.WidgetKind(name)
		item["visible"] = json.RawMessage(strconv.FormatBool(slices.Contains(kit, settings.Kind)))
		present[settings.Kind] = true
	}
	for _, kind := range kit {
		if present[kind] {
			continue
		}
		if len(items) >= instanceLimit {
			return false, module.ErrProtected
		}
		id := ""
		for n := 1; n <= instanceLimit && id == ""; n++ {
			if candidate := fmt.Sprintf("widget-%d", n); !ids[candidate] {
				id = candidate
			}
		}
		defaults, known := s.widgets(string(kind))
		position, placed := kitPositions[kind]
		if id == "" || !known || !placed {
			return false, module.ErrProtected
		}
		ids[id] = true
		var factory any
		if err := json.Unmarshal(defaults, &factory); err != nil {
			return false, module.ErrProtected
		}
		settings, err := json.Marshal(factory)
		if err != nil {
			return false, module.ErrProtected
		}
		items = append(items, Fields{
			"id": json.RawMessage(strconv.Quote(id)), "x": json.RawMessage(strconv.Itoa(position[0])),
			"y": json.RawMessage(strconv.Itoa(position[1])), "visible": json.RawMessage("true"),
			"opacity": json.RawMessage("1.0"), "settings": settings,
		})
	}
	list := []byte{'['}
	for i, item := range items {
		if i > 0 {
			list = append(list, ',')
		}
		list = append(list, item.Encode()...)
	}
	document.Fields["instances"] = append(list, ']')
	performance, err := document.Performance()
	if err != nil {
		return false, module.ErrProtected
	}
	performance["level"] = json.RawMessage(strconv.Quote(string(level)))
	document.Fields["performance"] = performance.Encode()
	err = s.files.Save(path, document.Fields.Encode(), document.Observed,
		module.SaveOptions{Limit: layoutLimit, Backup: true, LockBase: withExtension(path, "json")})
	switch {
	case errors.Is(err, module.ErrFileConflict):
		return false, errMoved
	case err != nil:
		return false, module.FileError(err)
	}
	return true, nil
}

func withExtension(path, extension string) string {
	return strings.TrimSuffix(path, filepath.Ext(path)) + "." + extension
}

// show avisa a los overlays con un contador compacto en <layout>.show.json.
func (s *Settings) show() error {
	path := withExtension(s.layout.path, "show.json")
	observed, err := s.files.ReadOptional(path, layoutLimit)
	if err != nil {
		return module.ErrIO
	}
	var current uint64
	if observed != nil && (json.Unmarshal(observed, &current) != nil || strings.TrimSpace(string(observed)) == "null") {
		return module.ErrProtected
	}
	if current == math.MaxUint64 {
		return module.ErrProtected
	}
	err = s.files.Save(path, strconv.AppendUint(nil, current+1, 10), observed,
		module.SaveOptions{Limit: layoutLimit, LockBase: withExtension(path, "json")})
	switch {
	case errors.Is(err, module.ErrFileConflict):
		return errMoved
	case errors.Is(err, module.ErrFileBusy):
		return module.ErrBusy
	case err != nil:
		return module.ErrIO
	}
	return nil
}

// Finish implementa onboarding.Settings. conflict pide responder con la vista
// nueva; err es un *module.Error.
func (s *Settings) Finish(choice onboarding.Finish) (conflict bool, err error) {
	current := s.Refresh()
	switch {
	case current.Protected:
		return false, module.ErrProtected
	case current.Revision != choice.BaseRevision:
		return true, nil
	case current.General.OnboardingCompleted:
		return false, module.ErrDenied
	}
	ready, err := s.applyKit(choice.Kit, choice.Level, choice.LayoutRevision)
	if err == nil && ready && choice.Show {
		err = s.show()
	}
	if errors.Is(err, errMoved) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	general := s.store.value.general
	general.OnboardingCompleted = true
	if _, err = s.saved(s.store.saveGeneral(general)); err != nil {
		var failure *module.Error
		if errors.As(err, &failure) && failure.Kind == "conflict" {
			return true, nil
		}
		return false, err
	}
	return false, nil
}

var _ onboarding.Settings = (*Settings)(nil)
