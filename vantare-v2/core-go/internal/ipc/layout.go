package ipc

// La disposición guardada de los overlays. Aquí están su lectura y su
// normalización, que repara lo editado por fuera y crea la mini de los avisos.

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/jsonx"
)

// CanvasResolution es la resolución lógica del cliente.
type CanvasResolution struct {
	Width  jsonx.F32 `json:"width" required:"true"`
	Height jsonx.F32 `json:"height" required:"true"`
}

func (c *CanvasResolution) UnmarshalJSON(data []byte) error {
	type wire CanvasResolution
	return decodeObject(data, (*wire)(c), true)
}

func (c CanvasResolution) Valid() bool {
	in := func(v jsonx.F32) bool { return v >= 64 && v <= 32768 }
	return in(c.Width) && in(c.Height)
}

// LayoutPreferences son las unidades y el idioma tal como se guardan.
type LayoutPreferences struct{ domain.FormatPreferences }

var (
	layoutUnits     = []string{domain.UnitsMetric: "metric", domain.UnitsImperial: "imperial"}
	layoutLanguages = []string{domain.LanguageEs: "es", domain.LanguageEn: "en"}
)

func (p LayoutPreferences) MarshalJSON() ([]byte, error) {
	if int(p.Units) >= len(layoutUnits) || int(p.Language) >= len(layoutLanguages) {
		return nil, protocol("preferencias desconocidas")
	}
	return jsonx.Marshal(struct {
		Units    string `json:"units"`
		Language string `json:"language"`
	}{layoutUnits[p.Units], layoutLanguages[p.Language]})
}

func (p *LayoutPreferences) UnmarshalJSON(data []byte) error {
	var stored struct {
		Units    string `json:"units" required:"true"`
		Language string `json:"language" required:"true"`
	}
	if err := decodeObject(data, &stored, true); err != nil {
		return err
	}
	units, language := slices.Index(layoutUnits, stored.Units), slices.Index(layoutLanguages, stored.Language)
	if units < 0 || language < 0 {
		return protocol("preferencias desconocidas")
	}
	p.Units, p.Language = domain.Units(units), domain.Language(language)
	return nil
}

type OffTrack string

const (
	OffTrackInherit       OffTrack = "inherit"
	OffTrackAlwaysVisible OffTrack = "always_visible"
	OffTrackHide          OffTrack = "hide"
)

func (v *OffTrack) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", OffTrackInherit, OffTrackAlwaysVisible, OffTrackHide)
}

type Instance struct {
	ID      string    `json:"id" required:"true"`
	X       jsonx.F32 `json:"x" required:"true"`
	Y       jsonx.F32 `json:"y" required:"true"`
	Visible bool      `json:"visible"`
	// ShowIn: sesiones en las que se dibuja; todas si falta.
	ShowIn   domain.ShowIn         `json:"showIn"`
	Opacity  jsonx.F32             `json:"opacity"`
	Geometry domain.Geometry       `json:"geometry"`
	Settings domain.WidgetSettings `json:"settings" required:"true"`
	OffTrack OffTrack              `json:"offTrack"`
}

func (i *Instance) UnmarshalJSON(data []byte) error {
	type wire Instance
	v := wire{Visible: true, ShowIn: domain.DefaultShowIn(), Opacity: 1, Geometry: domain.DefaultGeometry(), OffTrack: OffTrackInherit}
	if err := decodeOver(data, &v, true); err != nil {
		return err
	}
	*i = Instance(v)
	return nil
}

func (i Instance) MarshalJSON() ([]byte, error) {
	out := struct {
		ID       string                `json:"id"`
		X        jsonx.F32             `json:"x"`
		Y        jsonx.F32             `json:"y"`
		Visible  bool                  `json:"visible"`
		ShowIn   *domain.ShowIn        `json:"showIn,omitempty"`
		Opacity  jsonx.F32             `json:"opacity"`
		Geometry *domain.Geometry      `json:"geometry,omitempty"`
		Settings domain.WidgetSettings `json:"settings"`
		OffTrack OffTrack              `json:"offTrack,omitempty"`
	}{ID: i.ID, X: i.X, Y: i.Y, Visible: i.Visible, Opacity: i.Opacity, Settings: i.Settings}
	if !i.ShowIn.IsAll() {
		out.ShowIn = &i.ShowIn
	}
	if !i.Geometry.IsDefault() {
		out.Geometry = &i.Geometry
	}
	if i.OffTrack != OffTrackInherit {
		out.OffTrack = i.OffTrack
	}
	return jsonx.Marshal(out)
}

type Layout struct {
	Version   uint32     `json:"version" required:"true"`
	Instances []Instance `json:"instances" required:"true"`
	// ReducedMotion y Extensions solo existen desde la versión 2.
	ReducedMotion    *bool                         `json:"reducedMotion"`
	Extensions       map[string]json.RawMessage    `json:"extensions"`
	CanvasResolution *CanvasResolution             `json:"canvasResolution"`
	Preferences      LayoutPreferences             `json:"preferences"`
	Performance      domain.PerformancePreferences `json:"performance"`
	HideOffTrack     bool                          `json:"hideOffTrack"`
}

func DefaultLayout() Layout {
	return Layout{Version: LayoutVersion, Performance: domain.DefaultPerformancePreferences()}
}

func (l *Layout) UnmarshalJSON(data []byte) error {
	type wire Layout
	v := wire(DefaultLayout())
	members, err := objectMembers(data)
	if err != nil {
		return err
	}
	// Un mapa no es opcional: null no vale.
	if string(members["extensions"]) == "null" {
		return protocol("valor nulo")
	}
	if err := decodeOver(data, &v, true); err != nil {
		return err
	}
	*l = Layout(v)
	return nil
}

func (l Layout) MarshalJSON() ([]byte, error) {
	out := struct {
		Version          uint32                         `json:"version"`
		Instances        []Instance                     `json:"instances"`
		ReducedMotion    *bool                          `json:"reducedMotion,omitempty"`
		Extensions       map[string]json.RawMessage     `json:"extensions,omitempty"`
		CanvasResolution *CanvasResolution              `json:"canvasResolution,omitempty"`
		Preferences      LayoutPreferences              `json:"preferences"`
		Performance      *domain.PerformancePreferences `json:"performance,omitempty"`
		HideOffTrack     bool                           `json:"hideOffTrack,omitempty"`
	}{Version: l.Version, Instances: orEmpty(l.Instances), ReducedMotion: l.ReducedMotion, Extensions: l.Extensions,
		CanvasResolution: l.CanvasResolution, Preferences: l.Preferences, HideOffTrack: l.HideOffTrack}
	if !l.Performance.IsDefault() {
		out.Performance = &l.Performance
	}
	return jsonx.Marshal(out)
}

// LayoutFromJSON lee y normaliza. Una versión no admitida es
// files.UnsupportedError: el original queda protegido.
func LayoutFromJSON(data []byte) (Layout, error) {
	if len(data) > LayoutMaxBytes {
		return Layout{}, errors.New("layout supera 1 MiB")
	}
	var layout Layout
	if !utf8.Valid(data) || loneSurrogate(data) {
		return Layout{}, fmt.Errorf("JSON de layout: %w", ErrInvalidData)
	}
	if err := json.Unmarshal(data, &layout); err != nil {
		return Layout{}, fmt.Errorf("JSON de layout: %w", err)
	}
	return layout.Normalized()
}

// Normalized acota lo editado sin guardar tamaños calculados por los widgets.
// No modifica el original.
func (l Layout) Normalized() (Layout, error) {
	unsupported := files.UnsupportedError{Message: fmt.Sprintf("versión de layout %d no compatible; original protegido", l.Version)}
	if l.Version < LayoutVersion || l.Version > LayoutReadVersion ||
		l.Version == LayoutVersion && (l.ReducedMotion != nil || len(l.Extensions) > 0) {
		return Layout{}, unsupported
	}
	if !l.Performance.Valid() {
		return Layout{}, errors.New("frecuencia de widget no válida")
	}
	if l.CanvasResolution != nil && !l.CanvasResolution.Valid() {
		return Layout{}, errors.New("resolución de lienzo no válida")
	}
	// Como un Value de serde: compactas y con las claves ordenadas.
	l.Extensions = maps.Clone(l.Extensions)
	for key, raw := range l.Extensions {
		value, err := normalizeValue(raw)
		if err != nil {
			return Layout{}, err
		}
		l.Extensions[key] = value
	}
	l.Instances = slices.Clone(l.Instances)
	ids := map[string]bool{}
	for n := range l.Instances {
		i := &l.Instances[n]
		if strings.TrimSpace(i.ID) == "" || ids[i.ID] {
			return Layout{}, errors.New("ID de instancia vacío o duplicado")
		}
		ids[i.ID] = true
		for _, position := range []*jsonx.F32{&i.X, &i.Y} {
			*position = bounded(*position, -100_000, 100_000, 0)
		}
		i.Opacity = bounded(i.Opacity, 0, 1, 1)
		if i.Geometry.Size != nil {
			if !i.Geometry.Size.Valid() {
				return Layout{}, errors.New("tamaño del frame no finito o no positivo")
			}
			size := i.Geometry.Size.Bounded()
			i.Geometry.Size = &size
		}
		i.Settings = i.Settings.Normalized()
	}
	l.normalizeCompanions()
	return l, nil
}

// bounded acota; lo que no es finito pasa a otherwise.
func bounded(v, low, high, otherwise jsonx.F32) jsonx.F32 {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
		return otherwise
	}
	return min(max(v, low), high)
}

func alertsOf(i *Instance) (domain.SessionAlertsSettings, bool) {
	switch s := i.Settings.Value.(type) {
	case domain.SessionAlertsSettings:
		return s, true
	case *domain.SessionAlertsSettings:
		return *s, true
	}
	return domain.SessionAlertsSettings{}, false
}

// normalizeCompanions deja una mini por cada aviso, igual que él salvo en
// posición y tamaño, y retira las huérfanas.
func (l *Layout) normalizeCompanions() {
	var parents []Instance
	for n := range l.Instances {
		if s, ok := alertsOf(&l.Instances[n]); ok && s.CompanionFor == nil {
			parents = append(parents, l.Instances[n])
		}
	}
	l.Instances = slices.DeleteFunc(l.Instances, func(i Instance) bool {
		s, ok := alertsOf(&i)
		return ok && s.CompanionFor != nil && !slices.ContainsFunc(parents, func(p Instance) bool { return p.ID == *s.CompanionFor })
	})
	for _, parent := range parents {
		settings, _ := alertsOf(&parent)
		settings = settings.Normalized()
		settings.CompanionFor = &parent.ID
		value := domain.WidgetSettings{Value: settings}
		n := slices.IndexFunc(l.Instances, func(i Instance) bool {
			s, ok := alertsOf(&i)
			return ok && s.CompanionFor != nil && *s.CompanionFor == parent.ID
		})
		if n >= 0 {
			mini := &l.Instances[n]
			mini.Settings, mini.Visible, mini.ShowIn, mini.OffTrack, mini.Opacity =
				value, parent.Visible, parent.ShowIn, parent.OffTrack, parent.Opacity
			continue
		}
		mini := parent
		mini.ID = parent.ID + "-mini"
		if slices.ContainsFunc(l.Instances, func(i Instance) bool { return i.ID == mini.ID }) {
			continue
		}
		width := jsonx.F32(1920)
		if l.CanvasResolution != nil {
			width = l.CanvasResolution.Width
		}
		mini.X, mini.Y = width-226, 92
		mini.Geometry = domain.DefaultGeometry()
		mini.Settings = value
		l.Instances = append(l.Instances, mini)
	}
}
