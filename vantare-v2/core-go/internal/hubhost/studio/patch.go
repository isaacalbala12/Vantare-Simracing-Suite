package studio

// Las órdenes cerradas de la interfaz. Lo que Rust rechaza al leer cierra la
// sesión (UnmarshalJSON); lo que rechaza al validar responde "denied".

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"

	"vantare/core/internal/domain"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/settings"
	"vantare/core/internal/hubhost/strict"
)

var errPatch = errors.New("studio: orden no válida")

// Point es una posición del lienzo.
type Point struct {
	X Coordinate `json:"x"`
	Y Coordinate `json:"y"`
}

func validCoordinate(v float64) bool { return math.Abs(v) <= math.MaxFloat32 }

// InstancePatch es {"field":…,"value":…} sobre un overlay.
type InstancePatch struct {
	Field string          `json:"field"`
	Value json.RawMessage `json:"value"`
}

// UnmarshalJSON valida la forma del valor según el campo.
func (p *InstancePatch) UnmarshalJSON(data []byte) error {
	type raw InstancePatch
	if err := strict.Unmarshal(data, (*raw)(p)); err != nil {
		return err
	}
	switch p.Field {
	case "opacity":
		var v uint8
		return strict.Unmarshal(p.Value, &v)
	case "showIn":
		var v ShowIn
		return strict.Unmarshal(p.Value, &v)
	case "offTrack":
		var v string
		if err := strict.Unmarshal(p.Value, &v); err != nil {
			return err
		}
		if v != "inherit" && v != "alwaysVisible" && v != "hide" {
			return errPatch
		}
		return nil
	case "settings":
		_, err := parseSettingsPatch(p.Value)
		return err
	case "frequency":
		var v *uint16
		if err := strict.Unmarshal(p.Value, &v); err != nil {
			return err
		}
		if v != nil && !slices.Contains(frequencyChoices, *v) {
			return errPatch
		}
		return nil
	}
	return errPatch
}

// GeometryChange es un gesto sobre un overlay, etiquetado con "kind".
type GeometryChange struct {
	Kind   string      `json:"kind"` // move, resize, anchor, autoSize o aspectLocked
	X      *Coordinate `json:"x,omitempty"`
	Y      *Coordinate `json:"y,omitempty"`
	Width  *Coordinate `json:"width,omitempty"`
	Height *Coordinate `json:"height,omitempty"`
	Column *uint8      `json:"column,omitempty"`
	Row    *uint8      `json:"row,omitempty"`
	Value  *bool       `json:"value,omitempty"`
}

// tagged exige justo los campos de la variante, sin null.
func tagged(data []byte, variants map[string][]string) error {
	f, err := settings.ParseFields(data)
	if err != nil {
		return err
	}
	var kind string
	if json.Unmarshal(f["kind"], &kind) != nil {
		return errPatch
	}
	want, ok := variants[kind]
	if !ok || len(f) != len(want)+1 {
		return errPatch
	}
	for _, name := range want {
		if raw, ok := f[name]; !ok || string(raw) == "null" {
			return errPatch
		}
	}
	return nil
}

func coordinates(values ...*Coordinate) error {
	for _, v := range values {
		if v != nil && !validCoordinate(float64(*v)) {
			return errPatch
		}
	}
	return nil
}

var geometryVariants = map[string][]string{
	"move": {"x", "y"}, "resize": {"x", "y", "width", "height"}, "anchor": {"column", "row"},
	"autoSize": {}, "aspectLocked": {"value"},
}

// UnmarshalJSON exige justo los campos de la variante.
func (g *GeometryChange) UnmarshalJSON(data []byte) error {
	if err := tagged(data, geometryVariants); err != nil {
		return err
	}
	type raw GeometryChange
	if err := strict.Unmarshal(data, (*raw)(g)); err != nil {
		return err
	}
	return coordinates(g.X, g.Y, g.Width, g.Height)
}

// CanvasChoice es el lienzo del monitor o uno propio.
type CanvasChoice struct {
	Kind   string      `json:"kind"` // monitor o custom
	Width  *Coordinate `json:"width,omitempty"`
	Height *Coordinate `json:"height,omitempty"`
}

// UnmarshalJSON exige justo los campos de la variante.
func (c *CanvasChoice) UnmarshalJSON(data []byte) error {
	if err := tagged(data, map[string][]string{"monitor": {}, "custom": {"width", "height"}}); err != nil {
		return err
	}
	type raw CanvasChoice
	if err := strict.Unmarshal(data, (*raw)(c)); err != nil {
		return err
	}
	return coordinates(c.Width, c.Height)
}

// check es un campo de un parche de ajustes: form, si Rust lo lee; limit, si
// además lo admite.
type check struct {
	form  func(json.RawMessage) bool
	limit func(json.RawMessage) bool
}

func is[T any](ok func(T) bool) func(json.RawMessage) bool {
	return func(raw json.RawMessage) bool {
		var v T
		return strict.Unmarshal(raw, &v) == nil && (ok == nil || ok(v))
	}
}

func oneOf(values ...string) check {
	return check{form: is(func(v string) bool { return slices.Contains(values, v) })}
}

func between[T uint | uint8](low, high T) check {
	return check{form: is[T](nil), limit: is(func(v T) bool { return v >= low && v <= high })}
}

var (
	boolean = check{form: is[bool](nil)}

	looks   = oneOf(string(domain.LookEficiencia), string(domain.LookVantare))
	tones   = oneOf(string(domain.ToneNeo), string(domain.ToneNeutro))
	accents = oneOf(string(domain.AccentRed), string(domain.AccentAmber), string(domain.AccentGreen), string(domain.AccentWhite))

	windowAround = check{form: is[uint](nil), limit: is(func(v uint) bool { return slices.Contains(domain.StandingsWindowAround, v) })}
	gap          = check{form: is(func(v float64) bool {
		return float32(v) >= domain.PedalsGapMin && float32(v) <= domain.PedalsGapMax
	})}
	color = check{form: is(func(v string) bool {
		return len(v) == 7 && v[0] == '#' && strings.Trim(v[1:], "0123456789abcdefABCDEF") == ""
	})}
)

type thresholdPatch struct {
	Index   uint8 `json:"index"`
	Minutes uint8 `json:"minutes"`
}

var threshold = check{form: is[thresholdPatch](nil), limit: is(func(v thresholdPatch) bool { return v.Index < 5 && v.Minutes <= 60 })}

// Las columnas: null en un campo ausente de estos objetos no cambia nada, así
// que los que Rust exige presentes-o-ausentes van sin puntero.
type columnPatch struct {
	Metric      string            `json:"metric"`
	Enabled     bool              `json:"enabled" strict:"default"`
	WidthPreset string            `json:"widthPreset" strict:"default"`
	Format      columnFormatPatch `json:"format" strict:"default"`
	Style       columnStylePatch  `json:"style" strict:"default"`
}

type columnFormatPatch struct {
	Mode     *string `json:"mode"`
	Display  *string `json:"display"`
	Decimals *uint8  `json:"decimals"`
	MaxChars *uint   `json:"maxChars"`
}

type columnStylePatch struct {
	Align *string `json:"align"`
}

func allowedName(value *string, names ...string) bool {
	return value == nil || slices.Contains(names, *value)
}

// columnForm comprueba los enumerados de una columna ya leída.
func columnForm(raw json.RawMessage) bool {
	f, err := settings.ParseFields(raw)
	var c columnPatch
	if err != nil || strict.Unmarshal(raw, &c) != nil ||
		!slices.Contains(domain.LegacyTableColumns, c.Metric) &&
			!slices.Contains(domain.StandingsVantareColumns, c.Metric) &&
			!slices.Contains(domain.RelativeVantareColumns, c.Metric) {
		return false
	}
	if _, ok := f["widthPreset"]; ok && !slices.Contains(domain.ColumnWidths, c.WidthPreset) {
		return false
	}
	return allowedName(c.Format.Mode, domain.ColumnNameModes...) &&
		allowedName(c.Format.Display, "normal", "compact") && allowedName(c.Style.Align, domain.ColumnAligns...)
}

// columns es un Option<Vec<columna>>: null vuelve a la herencia.
func columns(kind WidgetKind) check {
	table := domain.RelativeVantareColumns
	if kind == Standings {
		table = domain.StandingsVantareColumns
	}
	return check{
		form: func(raw json.RawMessage) bool {
			var items *[]json.RawMessage
			if json.Unmarshal(raw, &items) != nil {
				return false
			}
			return items == nil || !slices.ContainsFunc(*items, func(c json.RawMessage) bool { return !columnForm(c) })
		},
		limit: is(func(items *[]columnPatch) bool {
			if items == nil {
				return true
			}
			if kind == Standings && len(*items) > domain.StandingsColumnsMax {
				return false
			}
			seen := map[string]bool{}
			for _, c := range *items {
				if seen[c.Metric] || !slices.Contains(domain.LegacyTableColumns, c.Metric) && !slices.Contains(table, c.Metric) {
					return false
				}
				seen[c.Metric] = true
				f := c.Format
				if f.MaxChars != nil && *f.MaxChars > domain.MaxCharsLimit || f.Decimals != nil && *f.Decimals > 3 {
					return false
				}
			}
			return true
		}),
	}
}

// timeColumns: display y decimals, aunque vengan a null, solo en los tiempos
// de Standings.
func timeColumns(kind WidgetKind, raw json.RawMessage) bool {
	var items []map[string]json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return false
	}
	for _, c := range items {
		var format map[string]json.RawMessage
		var metric string
		if json.Unmarshal(c["metric"], &metric) != nil || c["format"] != nil && json.Unmarshal(c["format"], &format) != nil {
			return false
		}
		_, display := format["display"]
		_, decimals := format["decimals"]
		if (display || decimals) && (kind != Standings || metric != "lastLap" && metric != "bestLap") {
			return false
		}
	}
	return true
}

func footer(orNull bool) check {
	form := is(func(v []string) bool {
		return !slices.ContainsFunc(v, func(k string) bool { return !slices.Contains(domain.FooterKeys, k) })
	})
	return check{
		form: func(raw json.RawMessage) bool { return orNull && string(raw) == "null" || form(raw) },
		limit: is(func(v *[]string) bool {
			if v == nil {
				return true
			}
			sorted := slices.Sorted(slices.Values(*v))
			return len(*v) <= domain.FooterItemsMax && len(slices.Compact(sorted)) == len(*v)
		}),
	}
}

var appearance = map[string]check{"designSystem": looks, "style": tones, "accent": accents}

func with(base, fields map[string]check) map[string]check {
	for name, c := range base {
		fields[name] = c
	}
	return fields
}

// patchFields son los controles que admite cada widget, además de "kind".
var patchFields = map[WidgetKind]map[string]check{
	Standings: with(appearance, map[string]check{
		"tablePreset": oneOf(domain.TableSizes...), "rowCount": between[uint](domain.StandingsRowsMin, domain.StandingsRowsMax),
		"columns": columns(Standings), "practiceColumns": columns(Standings), "qualifyingColumns": columns(Standings),
		"classScope": oneOf(domain.StandingsScopes...), "classificationMode": oneOf(domain.StandingsClassificationModes...),
		"playerWindow": boolean, "windowAround": windowAround, "showSessionHeader": boolean,
		"templateId": oneOf(domain.StandingsTemplates...), "showSessionFooter": boolean,
		"footerFirst": oneOf(domain.StandingsFooterMetrics...), "footerSecond": oneOf(domain.StandingsFooterMetrics...),
		"footerSlots": footer(true),
	}),
	Relative: with(appearance, map[string]check{
		"tablePreset": oneOf(domain.TableSizes...), "columns": columns(Relative),
		"rangeAhead":  between[uint](domain.RelativeRangeMin, domain.RelativeRangeMax),
		"rangeBehind": between[uint](domain.RelativeRangeMin, domain.RelativeRangeMax),
		"classScope":  oneOf(domain.RelativeScopes...), "footerSlots": footer(false),
	}),
	Delta: with(appearance, map[string]check{
		"size": oneOf(domain.DeltaSizes...), "reference": oneOf(domain.DeltaReferences...),
		"templateId": oneOf(domain.DeltaTemplates...), "transparentBackground": boolean, "showBar": boolean, "showSectors": boolean,
	}),
	Pedals: with(appearance, map[string]check{"gap": gap, "transparentBackground": boolean, "showBrakePeak": boolean}),
	FuelStrategy: with(appearance, map[string]check{
		"size": oneOf(domain.TableSizes...), "historyRows": between[uint8](domain.FuelHistoryMin, domain.FuelHistoryMax),
		"showProjection": boolean,
	}),
	BroadcastTower:   {"rowCount": between[uint8](3, 11), "driverCarousel": boolean, "showWeather": boolean},
	CarDamageNumbers: {"showTyres": boolean},
	CarDamageVisual: {
		"view": oneOf("car", "numbers"), "showAero": boolean, "popupOnHit": boolean,
		"toggleKey": oneOf("", "f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10", "f11", "f12"),
	},
	DeltaTrace: {"reference": oneOf(domain.DeltaReferences...), "windowSeconds": between[uint8](1, 8)},
	FastestLap: {
		"showPersonal": boolean, "showClass": boolean, "showDriver": boolean, "durationSeconds": between[uint8](3, 15),
	},
	HeadToHead:     {"target": oneOf("ahead", "behind")},
	InputTelemetry: {"historySeconds": between[uint8](1, 8), "showClutch": boolean},
	TrackMap:       {"transparent": boolean},
	MulticlassRelative: {
		"rowCount":  {form: is[uint8](nil), limit: is(func(v uint8) bool { return v == 7 || v == 9 })},
		"classMode": oneOf("all", "same", "other"), "showClassDivider": boolean,
	},
	PedalsTelemetry: {"showClutch": boolean, "steeringWheel": oneOf(domain.PedalsWheels...)},
	Radar:           {"showPhrases": boolean},
	RacingFlags:     {"showSectorFlags": boolean, "hideWhenGreen": boolean, "textColor": color},
	TrackWeather:    {"vertical": boolean},
	SessionAlerts: {
		"soundZero": boolean, "miniFinal": boolean, "session": boolean, "calendar": boolean, "finished": boolean,
		"starts": boolean, "durationSeconds": between[uint8](4, 15), "sound": boolean,
		"volume": {form: is[uint8](nil), limit: is(func(v uint8) bool { return v <= 100 && v%5 == 0 })},
		"mini":   boolean, "miniSession": boolean, "miniCalendar": boolean, "miniStart": boolean,
		"miniLimit": between[uint8](1, 3), "miniSize": oneOf("s", "m", "l"),
		"style": oneOf("neo", "carmin", "limpio", "transparente"), "threshold": threshold,
	},
}

// settingsPatch es un parche de ajustes ya leído: solo lo que se pidió.
type settingsPatch struct {
	kind   WidgetKind
	fields map[string]json.RawMessage
}

func parseSettingsPatch(data []byte) (settingsPatch, error) {
	f, err := settings.ParseFields(data)
	if err != nil {
		return settingsPatch{}, errPatch
	}
	var kind string
	if json.Unmarshal(f["kind"], &kind) != nil {
		return settingsPatch{}, errPatch
	}
	p := settingsPatch{WidgetKind(kind), f}
	checks, ok := patchFields[p.kind]
	if !ok {
		return settingsPatch{}, errPatch
	}
	for name, raw := range f {
		if name == "kind" {
			continue
		}
		if c, ok := checks[name]; !ok || !c.form(raw) {
			return settingsPatch{}, errPatch
		}
	}
	return p, nil
}

// validate son los límites que Rust comprueba después de leer.
func (p settingsPatch) validate() error {
	// Una receta de tabla es exclusiva.
	if _, ok := p.fields["tablePreset"]; ok {
		if len(p.fields) != 2 {
			return module.ErrDenied
		}
		return nil
	}
	for name, raw := range p.fields {
		c := patchFields[p.kind][name]
		if c.limit != nil && !c.limit(raw) {
			return module.ErrDenied
		}
		if strings.HasSuffix(strings.ToLower(name), "columns") && string(raw) != "null" && !timeColumns(p.kind, raw) {
			return module.ErrDenied
		}
	}
	return nil
}
