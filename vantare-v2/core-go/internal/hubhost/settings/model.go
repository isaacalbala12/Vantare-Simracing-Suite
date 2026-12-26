package settings

import (
	"encoding/json"
	"fmt"
	"slices"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/strict"
)

// Preferences son las preferencias generales, tal como se guardan y se ven.
type Preferences struct {
	OnboardingCompleted bool   `json:"onboarding_completed" strict:"default"`
	Density             string `json:"density" strict:"default"`
	Minimized           bool   `json:"minimized" strict:"default"`
	Updates             bool   `json:"updates" strict:"default"`
	Launcher            bool   `json:"launcher" strict:"default"`
	Toasts              bool   `json:"toasts" strict:"default"`
	Grabacion           bool   `json:"grabacion" strict:"default"`
	AnalisisBeta        bool   `json:"analisisBeta" strict:"default"`
	Obs                 bool   `json:"obs" strict:"default"`
}

// Appearance es la apariencia; un documento puede traer solo parte.
type Appearance struct {
	Palette       string `json:"palette" strict:"default"`
	Scheme        string `json:"scheme" strict:"default"`
	Contrast      uint8  `json:"contrast" strict:"default"`
	GlassOpacity  uint8  `json:"glassOpacity" strict:"default"`
	InterfaceFont string `json:"interfaceFont" strict:"default"`
	MonoFont      string `json:"monoFont" strict:"default"`
	ReducedMotion bool   `json:"reducedMotion" strict:"default"`
}

var (
	palettes   = []string{"vantare", "classic", "deepseek", "rose", "grove", "ocean", "ember", "iris", "mono"}
	schemes    = []string{"system", "light", "dark"}
	densities  = []string{"compact", "balanced", "comfortable"}
	uiFonts    = []string{"inter", "segoe", "arial"}
	monoFonts  = []string{"cascadia", "consolas", "courier"}
	zoomLevels = []uint16{90, 100, 110, 125}
)

const defaultZoom = 100

// Antes del onboarding no existía el campo: esos documentos son de
// instalaciones ya en uso.
func defaultPreferences() Preferences {
	return Preferences{OnboardingCompleted: true, Density: "balanced", Updates: true, Launcher: true, Toasts: true, Grabacion: true}
}

func defaultAppearance() Appearance {
	return Appearance{Palette: "vantare", Scheme: "dark", Contrast: 100, GlassOpacity: 80, InterfaceFont: "inter", MonoFont: "cascadia"}
}

// parsePreferences: sin campos de más; los que faltan toman su valor, y
// "toasts" el antiguo (apagado).
func parsePreferences(data []byte) (Preferences, error) {
	p := defaultPreferences()
	p.Toasts = false
	if err := strict.Unmarshal(data, &p); err != nil {
		return Preferences{}, fmt.Errorf("%w: %v", module.ErrFileInvalid, err)
	}
	if !slices.Contains(densities, p.Density) {
		return Preferences{}, fmt.Errorf("%w: densidad", module.ErrFileInvalid)
	}
	return p, nil
}

func (a Appearance) valid() bool {
	return slices.Contains(palettes, a.Palette) && slices.Contains(schemes, a.Scheme) &&
		slices.Contains(uiFonts, a.InterfaceFont) && slices.Contains(monoFonts, a.MonoFont)
}

func (a *Appearance) clamp() {
	a.Contrast = min(max(a.Contrast, 80), 120)
	a.GlassOpacity = min(max(a.GlassOpacity, 50), 100)
}

// parseAppearance ignora las claves que no conoce y rechaza tipos erróneos.
func parseAppearance(fields map[string]json.RawMessage) (Appearance, error) {
	known := map[string]json.RawMessage{}
	for _, key := range keysOf(defaultAppearance()) {
		if value, ok := fields[key]; ok {
			known[key] = value
		}
	}
	a := defaultAppearance()
	data, err := json.Marshal(known)
	if err == nil {
		err = strict.Unmarshal(data, &a)
	}
	if err != nil || !a.valid() {
		return Appearance{}, fmt.Errorf("%w: apariencia", module.ErrFileInvalid)
	}
	return a, nil
}

// readStoredAppearance lee appearance.json. Sin paletteVersion, «vantare» y
// «classic» significaban lo contrario (feedback 7).
func readStoredAppearance(data []byte) (Appearance, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return Appearance{}, fmt.Errorf("%w: apariencia", module.ErrFileInvalid)
	}
	version, versioned := fields["paletteVersion"]
	if versioned {
		if err := futureVersion(version, 1); err != nil {
			return Appearance{}, err
		}
	}
	a, err := parseAppearance(fields)
	if err != nil {
		return Appearance{}, err
	}
	if _, named := fields["palette"]; !versioned && named {
		switch a.Palette {
		case "vantare":
			a.Palette = "classic"
		case "classic":
			a.Palette = "vantare"
		}
	}
	a.clamp()
	return a, nil
}

// futureVersion: otra versión entera se conserva; no es corrupción.
func futureVersion(raw json.RawMessage, current uint64) error {
	var version uint64
	if string(raw) == "null" || json.Unmarshal(raw, &version) != nil {
		return fmt.Errorf("%w: la versión debe ser un entero", module.ErrFileInvalid)
	}
	if version != current {
		return fmt.Errorf("%w (%d, actual %d)", module.ErrFileUnsupported, version, current)
	}
	return nil
}

// PerformanceLevel: maximum, high, balanced, economy o minimum.
type PerformanceLevel = string

// TrackView resume el rendimiento guardado en la disposición.
type TrackView struct {
	Exists        bool             `json:"exists"`
	Level         PerformanceLevel `json:"level"`
	Customized    bool             `json:"customized"`
	CustomWidgets int              `json:"customWidgets"`
	HideOffTrack  bool             `json:"hideOffTrack"`
	Protected     bool             `json:"protected"`
}

// StartupView: arrancar con Windows.
type StartupView struct {
	Supported bool `json:"supported"`
	Enabled   bool `json:"enabled"`
}

// View es SettingsView.
type View struct {
	Version    string      `json:"version"`
	General    Preferences `json:"general"`
	Appearance Appearance  `json:"appearance"`
	Zoom       uint16      `json:"zoom"`
	Revision   string      `json:"revision"`
	Protected  bool        `json:"protected"`
	CanRetry   bool        `json:"canRetry"`
	Warning    bool        `json:"warning"`
	Startup    StartupView `json:"startup"`
	Track      TrackView   `json:"track"`
}
