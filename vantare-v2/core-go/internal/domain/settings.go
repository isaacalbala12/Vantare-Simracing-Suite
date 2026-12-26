package domain

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"

	"vantare/core/internal/jsonx"
)

const (
	DeltaSizePill           = "pill"
	DeltaSizeBar            = "bar"
	DeltaSizeExpanded       = "expanded"
	DeltaReferenceBest      = "best"
	DeltaReferenceOptimal   = "optimal"
	DeltaReferenceLeader    = "leader"
	DeltaTemplateInstrument = "instrument"
	DeltaTemplateCapsule    = "capsule"
)

var (
	DeltaTemplates  = []string{DeltaTemplateInstrument, DeltaTemplateCapsule}
	DeltaReferences = []string{DeltaReferenceBest, DeltaReferenceOptimal, DeltaReferenceLeader}
	DeltaSizes      = []string{DeltaSizePill, DeltaSizeBar, DeltaSizeExpanded}
)

type DeltaSettings struct {
	DesignSystem   Look   `json:"designSystem"`
	ContentVersion uint8  `json:"contentVersion"`
	Style          Tone   `json:"style"`
	Accent         Accent `json:"accent"`
	Size           string `json:"size"`      // pill, bar o expanded
	Reference      string `json:"reference"` // best, optimal o leader
	ShowBar        bool   `json:"showBar"`
	ShowSectors    bool   `json:"showSectors"`
	// Solo se guarda activo: los layouts anteriores no cambian de bytes.
	TransparentBackground bool   `json:"transparentBackground,omitempty"`
	BrandVisible          *bool  `json:"brandVisible,omitempty"`
	TemplateID            string `json:"templateId"`
}

func DefaultDeltaSettings() DeltaSettings {
	return DeltaSettings{
		DesignSystem: LookVantare, ContentVersion: 1, Style: ToneNeo, Accent: AccentRed,
		Size: DeltaSizePill, Reference: DeltaReferenceBest, ShowBar: true, ShowSectors: true,
		TemplateID: DeltaTemplateInstrument,
	}
}

func (s *DeltaSettings) SetDefaults() {
	*s = DefaultDeltaSettings()
	s.ContentVersion = 0
}
func (s *DeltaSettings) UnmarshalJSON(data []byte) error { return jsonx.Unmarshal(data, s) }
func (DeltaSettings) Kind() WidgetKind                   { return WidgetKindDelta }
func (s DeltaSettings) normalized() SettingsValue        { return s.Normalized() }

func (s DeltaSettings) Normalized() DeltaSettings {
	s = deepCopy(s)
	if s.ContentVersion == 0 && s.DesignSystem == LookEficiencia {
		s.Reference = DeltaReferenceBest
	}
	s.ContentVersion = 1
	s.TemplateID = allowed(s.TemplateID, DeltaTemplateInstrument, DeltaTemplateCapsule)
	s.Size = allowed(s.Size, DeltaSizePill, DeltaSizeBar, DeltaSizeExpanded)
	s.Reference = allowed(s.Reference, DeltaReferenceBest, DeltaReferenceOptimal, DeltaReferenceLeader)
	return s
}

// allowed devuelve value si es uno de los admitidos, o fallback.
func allowed(value, fallback string, others ...string) string {
	if slices.Contains(others, value) {
		return value
	}
	return fallback
}

type DeltaTraceSettings struct {
	Reference     string    `json:"reference"`
	WindowSeconds jsonx.F64 `json:"windowSeconds"`
	ShowSectors   bool      `json:"showSectors"`
	ShowTrackMap  bool      `json:"showTrackMap"`
}

func (s *DeltaTraceSettings) SetDefaults() {
	*s = DeltaTraceSettings{"best", 4, true, true}
}
func (s *DeltaTraceSettings) UnmarshalJSON(data []byte) error { return jsonx.Unmarshal(data, s) }
func (DeltaTraceSettings) Kind() WidgetKind                   { return WidgetKindDeltaTrace }
func (s DeltaTraceSettings) normalized() SettingsValue        { return s.Normalized() }

func (s DeltaTraceSettings) Normalized() DeltaTraceSettings {
	s.Reference = allowed(s.Reference, "best", "optimal", "leader")
	if w := float64(s.WindowSeconds); math.IsNaN(w) || math.IsInf(w, 0) {
		s.WindowSeconds = 4
	} else {
		s.WindowSeconds = jsonx.F64(min(max(w, 1), 8))
	}
	return s
}

const (
	FuelHistoryMin  = 1
	FuelHistoryMax  = 8
	FuelHistoryStep = 1
)

type FuelStrategySettings struct {
	DesignSystem   Look   `json:"designSystem"`
	Style          Tone   `json:"style"`
	Accent         Accent `json:"accent"`
	Size           string `json:"size"` // compact, standard o expanded
	BrandVisible   *bool  `json:"brandVisible,omitempty"`
	ContentVersion uint8  `json:"contentVersion"`
	HistoryRows    uint8  `json:"historyRows"`
	ShowProjection bool   `json:"showProjection"`
	Source         string `json:"source"`
	Units          string `json:"units"`
}

func DefaultFuelStrategySettings() FuelStrategySettings {
	return FuelStrategySettings{
		DesignSystem: LookVantare, Style: ToneNeo, Accent: AccentRed, Size: TableSizeStandard,
		ContentVersion: 1, HistoryRows: 4, ShowProjection: true, Source: "fuel", Units: "liters",
	}
}

func (s *FuelStrategySettings) SetDefaults() {
	*s = DefaultFuelStrategySettings()
	s.ContentVersion = 0
}
func (s *FuelStrategySettings) UnmarshalJSON(data []byte) error { return jsonx.Unmarshal(data, s) }
func (FuelStrategySettings) Kind() WidgetKind                   { return WidgetKindFuelStrategy }
func (s FuelStrategySettings) normalized() SettingsValue        { return s.Normalized() }

func (s FuelStrategySettings) Normalized() FuelStrategySettings {
	s = deepCopy(s)
	if s.ContentVersion == 0 && s.DesignSystem == LookVantare {
		s.HistoryRows, s.ShowProjection, s.Source = 4, true, "fuel"
	} else {
		s.HistoryRows = min(max(s.HistoryRows, FuelHistoryMin), FuelHistoryMax)
		s.Source = allowed(s.Source, "fuel", "virtual-energy")
	}
	s.ContentVersion = 1
	s.Units = "liters"
	s.Size = allowed(s.Size, TableSizeStandard, TableSizeCompact, TableSizeExpanded)
	return s
}

const (
	PedalsGapStep    float32 = 1
	PedalsGapMin     float32 = 0
	PedalsGapMax     float32 = 12
	PedalsDefaultGap float32 = 2
)

type PedalsSettings struct {
	// Los layouts anteriores a #1566 no lo guardan y siguen en Eficiencia.
	DesignSystem          Look      `json:"designSystem"`
	Style                 Tone      `json:"style"`
	Accent                Accent    `json:"accent"`
	BrandVisible          *bool     `json:"brandVisible,omitempty"`
	TransparentBackground bool      `json:"transparentBackground"`
	ShowBrakePeak         bool      `json:"showBrakePeak"`
	Gap                   jsonx.F32 `json:"gap"`
}

func (s *PedalsSettings) SetDefaults() {
	*s = PedalsSettings{
		DesignSystem: LookEficiencia, Style: ToneNeo, Accent: AccentRed,
		ShowBrakePeak: true, Gap: jsonx.F32(PedalsDefaultGap),
	}
}
func (s *PedalsSettings) UnmarshalJSON(data []byte) error { return jsonx.Unmarshal(data, s) }
func (PedalsSettings) Kind() WidgetKind                   { return WidgetKindPedals }
func (s PedalsSettings) normalized() SettingsValue        { return s.Normalized() }

func (s PedalsSettings) Normalized() PedalsSettings {
	s = deepCopy(s)
	if g := float64(s.Gap); math.IsNaN(g) || math.IsInf(g, 0) {
		s.Gap = jsonx.F32(PedalsDefaultGap)
	} else {
		// Como f32::clamp: -0.0 no es menor que 0 y se conserva.
		if s.Gap < jsonx.F32(PedalsGapMin) {
			s.Gap = jsonx.F32(PedalsGapMin)
		} else if s.Gap > jsonx.F32(PedalsGapMax) {
			s.Gap = jsonx.F32(PedalsGapMax)
		}
	}
	return s
}

// PedalsWheels son los volantes dibujables.
var PedalsWheels = []string{
	"generic", "alpine-a424", "aston-martin-valkyrie", "bmw-m-hybrid-v8-pre-le-mans",
	"bmw-m-hybrid-v8", "cadillac-v-series-r", "ferrari-499p", "genesis-gmr-001",
	"glickenhaus-scg007", "isotta-fraschini-tipo6", "lamborghini-sc63", "peugeot-9x8",
	"peugeot-9x8-2024", "porsche-963", "toyota-gr010", "toyota-tr010", "vanwall-vandervell-680",
	"aston-martin-vantage-gt3", "bmw-m4-gt3", "corvette-z06-gt3", "ferrari-296-gt3",
	"ford-mustang-gt3", "lamborghini-huracan-gt3", "lexus-rc-f-gt3", "mclaren-720s-gt3",
	"mercedes-amg-gt3", "porsche-911-gt3-r", "oreca-07", "adess-ad25", "duqueine-d09",
	"ginetta-g61-lt-p3-evo", "ligier-js-p325",
}

type PedalsTelemetrySettings struct {
	SteeringWheel string `json:"steeringWheel"`
	ShowClutch    bool   `json:"showClutch"`
	ShowPosition  bool   `json:"showPosition"`
}

func (s *PedalsTelemetrySettings) SetDefaults() {
	*s = PedalsTelemetrySettings{"generic", true, true}
}
func (s *PedalsTelemetrySettings) UnmarshalJSON(data []byte) error { return jsonx.Unmarshal(data, s) }
func (PedalsTelemetrySettings) Kind() WidgetKind                   { return WidgetKindPedalsTelemetry }
func (s PedalsTelemetrySettings) normalized() SettingsValue        { return s.Normalized() }

func (s PedalsTelemetrySettings) Normalized() PedalsTelemetrySettings {
	s.SteeringWheel = allowed(s.SteeringWheel, "generic", PedalsWheels...)
	return s
}

type SessionAlertsSettings struct {
	Thresholds      Uint8List `json:"thresholds"`
	Session         bool      `json:"session"`
	Calendar        bool      `json:"calendar"`
	Finished        bool      `json:"finished"`
	Starts          bool      `json:"starts"`
	DurationSeconds uint8     `json:"durationSeconds"`
	Sound           bool      `json:"sound"`
	Volume          uint8     `json:"volume"`
	SoundZero       bool      `json:"soundZero"`
	Mini            bool      `json:"mini"`
	MiniSession     bool      `json:"miniSession"`
	MiniFinal       bool      `json:"miniFinal"`
	MiniCalendar    bool      `json:"miniCalendar"`
	MiniStart       bool      `json:"miniStart"`
	MiniLimit       uint8     `json:"miniLimit"`
	MiniSize        string    `json:"miniSize"`
	// CompanionFor: la mini es otra instancia unida al aviso por ID.
	CompanionFor *string `json:"companionFor"`
	Style        string  `json:"style"`
}

// Uint8List se escribe como lista de números (encoding/json usaría base64).
type Uint8List []uint8

func (l Uint8List) MarshalJSON() ([]byte, error) {
	out := []byte{'['}
	for i, n := range l {
		if i > 0 {
			out = append(out, ',')
		}
		out = strconv.AppendUint(out, uint64(n), 10)
	}
	return append(out, ']'), nil
}

func (s *SessionAlertsSettings) SetDefaults() {
	*s = SessionAlertsSettings{
		Thresholds: Uint8List{5, 1}, Session: true, Calendar: true, Finished: true, Starts: true,
		DurationSeconds: 8, Sound: true, Volume: 70, Mini: true, MiniSession: true,
		MiniFinal: true, MiniCalendar: true, MiniStart: true, MiniLimit: 3, MiniSize: "m",
		Style: "neo",
	}
}
func (s *SessionAlertsSettings) UnmarshalJSON(data []byte) error { return jsonx.Unmarshal(data, s) }
func (SessionAlertsSettings) Kind() WidgetKind                   { return WidgetKindSessionAlerts }
func (s SessionAlertsSettings) normalized() SettingsValue        { return s.Normalized() }

func (s SessionAlertsSettings) Normalized() SessionAlertsSettings {
	s = deepCopy(s)
	t := Uint8List{}
	for _, n := range s.Thresholds {
		if n >= 1 && n <= 60 {
			t = append(t, n)
		}
	}
	slices.SortFunc(t, func(a, b uint8) int { return cmp.Compare(b, a) })
	t = slices.Compact(t)
	n := min(len(t), 5)
	s.Thresholds = t[:n:n]
	s.DurationSeconds = min(max(s.DurationSeconds, 4), 15)
	s.Volume = min(s.Volume, 100)
	s.MiniLimit = min(max(s.MiniLimit, 1), 3)
	s.Style = allowed(s.Style, "neo", "carmin", "limpio", "transparente")
	s.MiniSize = allowed(s.MiniSize, "m", "s", "l")
	return s
}

// SetThreshold cambia un umbral y normaliza.
func (s *SessionAlertsSettings) SetThreshold(index int, minutes uint8) {
	t := make(Uint8List, max(index, len(s.Thresholds)-1)+1)
	copy(t, s.Thresholds)
	t[index] = minutes
	s.Thresholds = t
	*s = s.Normalized()
}

type RacingFlagsSettings struct {
	ContentVersion  uint8  `json:"contentVersion"` // 0: negro heredado, antes ignorado
	TextColor       string `json:"textColor"`
	ShowSectorFlags bool   `json:"showSectorFlags"`
	HideWhenGreen   bool   `json:"hideWhenGreen"`
}

func DefaultRacingFlagsSettings() RacingFlagsSettings {
	return RacingFlagsSettings{ContentVersion: 1, TextColor: "#ece6e7", ShowSectorFlags: true}
}

func (s *RacingFlagsSettings) SetDefaults() {
	*s = DefaultRacingFlagsSettings()
	s.ContentVersion = 0
}
func (s *RacingFlagsSettings) UnmarshalJSON(data []byte) error { return jsonx.Unmarshal(data, s) }
func (RacingFlagsSettings) Kind() WidgetKind                   { return WidgetKindRacingFlags }
func (s RacingFlagsSettings) normalized() SettingsValue        { return s.Normalized() }

func (s RacingFlagsSettings) Normalized() RacingFlagsSettings {
	legacyBlack := s.ContentVersion == 0 && s.TextColor == "#000000"
	s.ContentVersion = max(s.ContentVersion, 1)
	valid := len(s.TextColor) == 7 && s.TextColor[0] == '#' &&
		strings.Trim(s.TextColor[1:], "0123456789abcdefABCDEF") == ""
	if !legacyBlack && valid {
		s.TextColor = strings.ToLower(s.TextColor)
	} else {
		s.TextColor = DefaultRacingFlagsSettings().TextColor
	}
	return s
}

type BroadcastTowerSettings struct {
	DriverCarousel bool `json:"driverCarousel"`
	RowCount       uint `json:"rowCount"`
	ShowWeather    bool `json:"showWeather"`
	ShowSof        bool `json:"showSof"` // desactivado en el contrato productivo
}

func (s *BroadcastTowerSettings) SetDefaults()                    { *s = BroadcastTowerSettings{RowCount: 11} }
func (s *BroadcastTowerSettings) UnmarshalJSON(data []byte) error { return jsonx.Unmarshal(data, s) }
func (BroadcastTowerSettings) Kind() WidgetKind                   { return WidgetKindBroadcastTower }
func (s BroadcastTowerSettings) normalized() SettingsValue        { return s.Normalized() }

func (s BroadcastTowerSettings) Normalized() BroadcastTowerSettings {
	s.RowCount = min(max(s.RowCount, 3), 11)
	s.ShowSof = false
	return s
}

type CarDamageNumbersSettings struct {
	ShowTyres bool   `json:"showTyres"`
	Format    string `json:"format"`
}

func (s *CarDamageNumbersSettings) SetDefaults() {
	*s = CarDamageNumbersSettings{true, "percent"}
}
func (s *CarDamageNumbersSettings) UnmarshalJSON(data []byte) error { return jsonx.Unmarshal(data, s) }
func (CarDamageNumbersSettings) Kind() WidgetKind                   { return WidgetKindCarDamageNumbers }
func (s CarDamageNumbersSettings) normalized() SettingsValue        { return s.Normalized() }

func (s CarDamageNumbersSettings) Normalized() CarDamageNumbersSettings {
	s.Format = "percent"
	return s
}

type CarDamageVisualSettings struct {
	ShowAero    bool   `json:"showAero"`
	View        string `json:"view"`
	ToggleKey   string `json:"toggleKey"` // f1–f12 o vacío
	ShowPercent bool   `json:"showPercent"`
	PopupOnHit  bool   `json:"popupOnHit"` // desplegable al recibir un golpe
}

func (s *CarDamageVisualSettings) SetDefaults() {
	*s = CarDamageVisualSettings{ShowAero: true, View: "car", ShowPercent: true, PopupOnHit: true}
}
func (s *CarDamageVisualSettings) UnmarshalJSON(data []byte) error { return jsonx.Unmarshal(data, s) }
func (CarDamageVisualSettings) Kind() WidgetKind                   { return WidgetKindCarDamageVisual }
func (s CarDamageVisualSettings) normalized() SettingsValue        { return s.Normalized() }

func (s CarDamageVisualSettings) Normalized() CarDamageVisualSettings {
	s.View = allowed(s.View, "car", "numbers")
	s.ToggleKey = strings.ToLower(s.ToggleKey)
	digits, found := strings.CutPrefix(s.ToggleKey, "f")
	n, err := strconv.ParseUint(strings.TrimPrefix(digits, "+"), 10, 8)
	if !found || err != nil || n < 1 || n > 12 {
		s.ToggleKey = ""
	}
	return s
}

type FastestLapSettings struct {
	ShowPersonal    bool  `json:"showPersonal"`
	ShowClass       bool  `json:"showClass"`
	DurationSeconds uint8 `json:"durationSeconds"`
	ShowDriver      bool  `json:"showDriver"`
}

func (s *FastestLapSettings) SetDefaults()                    { *s = FastestLapSettings{true, true, 6, true} }
func (s *FastestLapSettings) UnmarshalJSON(data []byte) error { return jsonx.Unmarshal(data, s) }
func (FastestLapSettings) Kind() WidgetKind                   { return WidgetKindFastestLap }
func (s FastestLapSettings) normalized() SettingsValue        { return s.Normalized() }

func (s FastestLapSettings) Normalized() FastestLapSettings {
	s.DurationSeconds = min(max(s.DurationSeconds, 3), 15)
	return s
}

type HeadToHeadSettings struct {
	Target      string `json:"target"`
	ShowSectors bool   `json:"showSectors"`
}

func (s *HeadToHeadSettings) SetDefaults()                    { *s = HeadToHeadSettings{"ahead", true} }
func (s *HeadToHeadSettings) UnmarshalJSON(data []byte) error { return jsonx.Unmarshal(data, s) }
func (HeadToHeadSettings) Kind() WidgetKind                   { return WidgetKindHeadToHead }
func (s HeadToHeadSettings) normalized() SettingsValue        { return s.Normalized() }

func (s HeadToHeadSettings) Normalized() HeadToHeadSettings {
	s.Target = allowed(s.Target, "ahead", "behind")
	return s
}

type InputTelemetrySettings struct {
	HistorySeconds uint8 `json:"historySeconds"`
	ShowClutch     bool  `json:"showClutch"`
}

func (s *InputTelemetrySettings) SetDefaults()                    { *s = InputTelemetrySettings{HistorySeconds: 6} }
func (s *InputTelemetrySettings) UnmarshalJSON(data []byte) error { return jsonx.Unmarshal(data, s) }
func (InputTelemetrySettings) Kind() WidgetKind                   { return WidgetKindInputTelemetry }
func (s InputTelemetrySettings) normalized() SettingsValue        { return s.Normalized() }

func (s InputTelemetrySettings) Normalized() InputTelemetrySettings {
	s.HistorySeconds = min(max(s.HistorySeconds, 1), 8)
	return s
}

type MulticlassRelativeSettings struct {
	RowCount         uint   `json:"rowCount"`
	ClassMode        string `json:"classMode"`
	ShowClassDivider bool   `json:"showClassDivider"`
}

func (s *MulticlassRelativeSettings) SetDefaults() {
	*s = MulticlassRelativeSettings{RowCount: 7, ClassMode: "all"}
}
func (s *MulticlassRelativeSettings) UnmarshalJSON(data []byte) error {
	return jsonx.Unmarshal(data, s)
}
func (MulticlassRelativeSettings) Kind() WidgetKind            { return WidgetKindMulticlassRelative }
func (s MulticlassRelativeSettings) normalized() SettingsValue { return s.Normalized() }

func (s MulticlassRelativeSettings) Normalized() MulticlassRelativeSettings {
	if s.RowCount >= 9 {
		s.RowCount = 9
	} else {
		s.RowCount = 7
	}
	s.ClassMode = allowed(s.ClassMode, "all", "same", "other")
	return s
}

type RadarSettings struct {
	ShowPhrases bool `json:"showPhrases"`
}

func (s *RadarSettings) SetDefaults()                    { *s = RadarSettings{true} }
func (s *RadarSettings) UnmarshalJSON(data []byte) error { return jsonx.Unmarshal(data, s) }
func (RadarSettings) Kind() WidgetKind                   { return WidgetKindRadar }
func (s RadarSettings) normalized() SettingsValue        { return s }
func (s RadarSettings) Normalized() RadarSettings        { return s }

type TrackMapSettings struct {
	ShowTrackLabel bool `json:"showTrackLabel"`
	Transparent    bool `json:"transparent"`
}

func (s *TrackMapSettings) SetDefaults()                    { *s = TrackMapSettings{ShowTrackLabel: true} }
func (s *TrackMapSettings) UnmarshalJSON(data []byte) error { return jsonx.Unmarshal(data, s) }
func (TrackMapSettings) Kind() WidgetKind                   { return WidgetKindTrackMap }
func (s TrackMapSettings) normalized() SettingsValue        { return s }
func (s TrackMapSettings) Normalized() TrackMapSettings     { return s }

type TrackWeatherSettings struct {
	Vertical    bool `json:"vertical"`
	ShowAmbient bool `json:"showAmbient"`
	ShowTrack   bool `json:"showTrack"`
	ShowRain    bool `json:"showRain"`
	ShowWind    bool `json:"showWind"`
}

func (s *TrackWeatherSettings) SetDefaults() {
	*s = TrackWeatherSettings{ShowAmbient: true, ShowTrack: true, ShowRain: true, ShowWind: true}
}
func (s *TrackWeatherSettings) UnmarshalJSON(data []byte) error { return jsonx.Unmarshal(data, s) }
func (TrackWeatherSettings) Kind() WidgetKind                   { return WidgetKindTrackWeather }
func (s TrackWeatherSettings) normalized() SettingsValue        { return s }
func (s TrackWeatherSettings) Normalized() TrackWeatherSettings { return s }
