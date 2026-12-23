// Package settings: los ajustes del Hub y la disposición de overlays.
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"vantare/core/internal/hubhost/module"
)

// Startup es el arranque con Windows de la instalación (lo aplica el instalador).
type Startup interface {
	// Enabled: ok false si esta instalación no lo admite.
	Enabled() (enabled, ok bool)
	Set(enabled bool) error
}

type AutostartMotor interface {
	Autostart(root string) (enabled, known bool, err error)
	SetAutostart(root string, enabled bool) error
}

type installedStartup struct {
	root  string
	motor AutostartMotor
}

// InstalledStartup adapta el motor a los ajustes de una instalación.
func InstalledStartup(root string, motor AutostartMotor) Startup {
	if !filepath.IsAbs(root) {
		return nil
	}
	return installedStartup{root: root, motor: motor}
}

func (s installedStartup) Enabled() (bool, bool) {
	enabled, known, err := s.motor.Autostart(s.root)
	if err != nil || !known {
		return false, false
	}
	return enabled, true
}

func (s installedStartup) Set(enabled bool) error {
	return s.motor.SetAutostart(s.root, enabled)
}

// Settings son los ajustes abiertos. Los demás módulos que los necesitan
// reciben este puntero.
type Settings struct {
	files     module.Files
	root      string
	version   string
	store     store
	layout    layout
	preexists bool
	startup   Startup
	widgets   Widgets
}

// Widgets da los ajustes de fábrica de un widget (studio.Defaults); false si no
// existe. Se inyecta: studio usa este paquete.
type Widgets func(kind string) (json.RawMessage, bool)

// Load abre los ajustes de env. startup puede ser nil.
func Load(files module.Files, env module.Env, version string, startup Startup, widgets Widgets) *Settings {
	_, err := os.Lstat(env.Layout)
	preexists := !errors.Is(err, os.ErrNotExist)
	return &Settings{
		files: files, root: env.DataDir, version: version, preexists: preexists, startup: startup, widgets: widgets,
		store:  loadStore(files, env.DataDir, preexists),
		layout: openLayout(files, env.Layout),
	}
}

// NotificationsEnabled es la preferencia ya guardada, sin tocar el disco.
func (s *Settings) NotificationsEnabled() bool {
	return !s.store.protected && s.store.value.general.Toasts
}

// View es la vista actual, sin releer.
func (s *Settings) View() View {
	appearance := s.store.value.appearance
	if motion := s.layout.motion(); motion != nil {
		appearance.ReducedMotion = *motion
	}
	view := View{
		Version: s.version, General: s.store.value.general, Appearance: appearance, Zoom: s.store.value.zoom,
		Revision: s.store.revision(), Protected: s.store.protected,
		CanRetry: s.store.pending != nil || s.layout.pending != nil,
		Warning:  s.store.hasWarning(), Track: s.layout.track(),
	}
	if s.startup != nil {
		view.Startup.Enabled, view.Startup.Supported = s.startup.Enabled()
	}
	return view
}

// Refresh relee del disco (salvo lo pendiente de reintentar).
func (s *Settings) Refresh() View {
	s.layout.refresh(false)
	if s.store.pending == nil {
		s.store = loadStore(s.files, s.root, s.preexists)
	}
	return s.View()
}

// Discard olvida lo pendiente y relee.
func (s *Settings) Discard() View {
	s.layout.refresh(true)
	s.store = loadStore(s.files, s.root, s.preexists)
	return s.View()
}

func (s *Settings) conflict() *module.Error {
	return &module.Error{Kind: "conflict", Data: Current{s.View()}}
}

// Current es lo que acompaña al error "conflict".
type Current struct {
	Current View `json:"current"`
}

func (s *Settings) layoutResult(o outcome) (handled bool, err error) {
	switch o {
	case fallback:
		return false, nil
	case saved:
		return true, nil
	case conflict:
		return true, s.conflict()
	case protected:
		return true, module.ErrProtected
	case busy:
		return true, module.ErrBusy
	}
	return true, module.ErrIO
}

func (s *Settings) saved(err error) (View, error) {
	switch {
	case err == nil:
		return s.View(), nil
	case s.store.pending != nil:
		return View{}, s.conflict()
	case s.store.protected || len(s.store.value.migrationPending) > 0:
		return View{}, module.ErrProtected
	}
	return View{}, module.ErrIO
}

// Patch es SettingsPatch: {"field":…,"value":…}.
type Patch struct {
	Field string          `json:"field"`
	Value json.RawMessage `json:"value"`
}

var errPatch = errors.New("hub: invalid settings patch")

// UnmarshalJSON valida el valor según el campo.
func (p *Patch) UnmarshalJSON(data []byte) error {
	type raw Patch
	if err := module.Decode(data, (*raw)(p)); err != nil {
		return err
	}
	var next Settings
	var err error
	_, err = next.apply(*p, &store{})
	return err
}

// apply interpreta el parche sobre una copia de general y appearance, o dice
// que va a otro documento (nil).
func (s *Settings) apply(p Patch, current *store) (func() error, error) {
	general, appearance := current.value.general, current.value.appearance
	decode := func(v any) error { return module.Decode(p.Value, v) }
	choice := func(v *string, options []string) error {
		if err := decode(v); err != nil {
			return err
		}
		if !slices.Contains(options, *v) {
			return errPatch
		}
		return nil
	}
	var err error
	switch p.Field {
	case "density":
		err = choice(&general.Density, densities)
	case "minimized":
		err = decode(&general.Minimized)
	case "updates":
		err = decode(&general.Updates)
	case "launcher":
		err = decode(&general.Launcher)
	case "toasts":
		err = decode(&general.Toasts)
	case "grabacion":
		err = decode(&general.Grabacion)
	case "analisisBeta":
		err = decode(&general.AnalisisBeta)
	case "palette":
		err = choice(&appearance.Palette, palettes)
	case "scheme":
		err = choice(&appearance.Scheme, schemes)
	case "contrast":
		err = decode(&appearance.Contrast)
	case "glassOpacity":
		err = decode(&appearance.GlassOpacity)
	case "interfaceFont":
		err = choice(&appearance.InterfaceFont, uiFonts)
	case "monoFont":
		err = choice(&appearance.MonoFont, monoFonts)
	case "reducedMotion":
		err = decode(&appearance.ReducedMotion)
	case "zoom":
		var zoom uint16
		if err := decode(&zoom); err != nil {
			return nil, err
		}
		return func() error { return s.store.saveZoom(zoom) }, nil
	case "startup", "hideOffTrack":
		var enabled bool
		return nil, decode(&enabled)
	case "performance":
		var level PerformanceLevel
		if err := choiceLevel(p.Value, &level); err != nil {
			return nil, err
		}
		return nil, nil
	default:
		return nil, errPatch
	}
	if err != nil {
		return nil, err
	}
	return func() error {
		switch {
		case general != s.store.value.general:
			return s.store.saveGeneral(general)
		case appearance != s.store.value.appearance:
			return s.store.saveAppearance(appearance)
		}
		return nil
	}, nil
}

func choiceLevel(data []byte, level *PerformanceLevel) error {
	if json.Unmarshal(data, level) != nil || !slices.Contains(levels, *level) {
		return errPatch
	}
	return nil
}

// Update aplica un parche sobre la revisión que vio la interfaz.
func (s *Settings) Update(p Patch, revision string) (View, error) {
	if revision != s.store.revision() {
		return View{}, s.conflict()
	}
	switch p.Field {
	case "startup":
		return s.setStartup(string(p.Value) == "true")
	case "reducedMotion":
		if handled, err := s.layoutResult(s.layout.save(intent{"reducedMotion", p.Value})); handled || err != nil {
			return s.viewOr(err)
		}
	case "performance", "hideOffTrack":
		change := intent{"hideOffTrack", p.Value}
		if p.Field == "performance" {
			change.key = "level"
		}
		_, err := s.layoutResult(s.layout.save(change))
		return s.viewOr(err)
	}
	save, err := s.apply(p, &s.store)
	if err != nil {
		return View{}, err
	}
	return s.saved(save())
}

func (s *Settings) viewOr(err error) (View, error) {
	if err != nil {
		return View{}, err
	}
	return s.View(), nil
}

func (s *Settings) setStartup(enabled bool) (View, error) {
	if s.startup == nil {
		return View{}, module.ErrUnsupported
	}
	if _, ok := s.startup.Enabled(); !ok {
		return View{}, module.ErrUnsupported
	}
	if err := s.startup.Set(enabled); err != nil {
		fmt.Fprintln(os.Stderr, "Startup update failed:", err)
		return View{}, module.ErrIO
	}
	return s.View(), nil
}

// Retry reintenta lo que un conflicto o un guardado en curso dejaron pendiente.
func (s *Settings) Retry() (View, error) {
	if s.layout.pending != nil {
		_, err := s.layoutResult(s.layout.save(*s.layout.pending))
		return s.viewOr(err)
	}
	return s.saved(s.store.retry())
}

// Value es la respuesta de las cuatro órdenes.
type Value struct {
	Value View `json:"value"`
}

// Module atiende settings.*.
type Module struct{ Settings *Settings }

func (Module) Methods() []string {
	return []string{"settings.get", "settings.update", "settings.retry", "settings.discard"}
}
func (Module) Topics() []string { return nil }

// UpdateParams son los parámetros de settings.update.
type UpdateParams struct {
	Patch        Patch  `json:"patch"`
	BaseRevision string `json:"baseRevision"`
}

func (m Module) Request(_ module.Host, _ uint32, method string, params json.RawMessage) (any, error) {
	var view View
	var err error
	if method == "settings.update" {
		var p UpdateParams
		if err := module.Decode(params, &p, "method"); err != nil {
			return nil, err
		}
		view, err = m.Settings.Update(p.Patch, p.BaseRevision)
	} else {
		if err := module.Decode(params, &struct{}{}, "method"); err != nil {
			return nil, err
		}
		switch method {
		case "settings.get":
			view = m.Settings.Refresh()
		case "settings.discard":
			view = m.Settings.Discard()
		default:
			view, err = m.Settings.Retry()
		}
	}
	var failure *module.Error
	if errors.As(err, &failure) {
		return nil, failure.In("settings")
	}
	if err != nil {
		return nil, err
	}
	return Value{view}, nil
}
