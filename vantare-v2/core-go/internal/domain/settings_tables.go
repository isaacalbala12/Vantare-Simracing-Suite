package domain

import "vantare/core/internal/jsonx"

import "slices"

const (
	TableSizeCompact  = "compact"
	TableSizeStandard = "standard"
	TableSizeExpanded = "expanded"

	FooterTime     = "time"
	FooterLap      = "lap"
	FooterPosition = "position"
	FooterGap      = "gap"
	FooterBestLap  = "bestLap"
	FooterLastLap  = "lastLap"
	FooterTrack    = "track"
	FooterAmbient  = "ambient"
	FooterWind     = "wind"

	FooterItemsMax = 9
)

var (
	TableSizes = []string{TableSizeCompact, TableSizeStandard, TableSizeExpanded}
	FooterKeys = []string{
		FooterTime, FooterLap, FooterPosition, FooterGap, FooterBestLap, FooterLastLap, FooterTrack,
		FooterAmbient, FooterWind,
	}
)

const (
	StandingsRowsMin    = 1
	StandingsRowsMax    = 30
	StandingsRowsStep   = 1
	StandingsColumnsMax = 12

	StandingsClassificationNormal     = "normal"
	StandingsClassificationMulticlass = "multiclass"
	StandingsTemplateSignature        = "signature"
	StandingsTemplateBroadcast        = "broadcast"
	StandingsScopePlayerClass         = "player-class"
	StandingsScopeAllClasses          = "all-classes"

	StandingsInfoNone             = "none"
	StandingsInfoTrackTemperature = "trackTemperature"
	StandingsInfoAirTemperature   = "airTemperature"
	StandingsInfoEstimatedLaps    = "estimatedLaps"
	StandingsInfoTotalLaps        = "totalLaps"
	StandingsInfoTrack            = "track"
	StandingsInfoRemaining        = "remaining"
	StandingsInfoRain             = "rain"
	StandingsInfoWetness          = "wetness"
)

var (
	StandingsFooterMetrics       = []string{StandingsInfoNone, StandingsInfoTrack, StandingsInfoEstimatedLaps}
	StandingsClassificationModes = []string{StandingsClassificationNormal, StandingsClassificationMulticlass}
	StandingsScopes              = []string{StandingsScopePlayerClass, StandingsScopeAllClasses}
	StandingsTemplates           = []string{StandingsTemplateSignature, StandingsTemplateBroadcast}
	StandingsWindowAround        = []uint{0, 2, 4, 6, 8}
	StandingsVantareColumns      = []string{
		ColumnMetricPosition, ColumnMetricPositionsGained, ColumnMetricDriverNumber,
		ColumnMetricDriverName, ColumnMetricVehicle, ColumnMetricTireCompound, ColumnMetricPit,
		ColumnMetricSectors, ColumnMetricLastLap, ColumnMetricBestLap, ColumnMetricInterval,
		ColumnMetricGap,
	}
	StandingsInformationKeys = []string{
		StandingsInfoNone, StandingsInfoTrackTemperature, StandingsInfoAirTemperature,
		StandingsInfoEstimatedLaps, StandingsInfoTotalLaps, StandingsInfoTrack,
		StandingsInfoRemaining, StandingsInfoRain, StandingsInfoWetness,
	}
)

type StandingsSettings struct {
	DesignSystem   Look   `json:"designSystem"`
	ContentVersion uint8  `json:"contentVersion"` // 0: layouts antiguos
	Style          Tone   `json:"style"`
	Accent         Accent `json:"accent"`
	RowCount       uint   `json:"rowCount"`
	// Columns: carrera y, en layouts anteriores a #1564, todas las sesiones.
	Columns            *[]ColumnSetting `json:"columns"`
	PracticeColumns    *[]ColumnSetting `json:"practiceColumns,omitempty"`
	QualifyingColumns  *[]ColumnSetting `json:"qualifyingColumns,omitempty"`
	ClassScope         string           `json:"classScope"`
	ClassificationMode string           `json:"classificationMode"`
	PlayerWindow       bool             `json:"playerWindow"`
	WindowAround       uint             `json:"windowAround"`
	ShowSessionHeader  bool             `json:"showSessionHeader"`
	TemplateID         string           `json:"templateId"`
	HeaderFirst        string           `json:"headerFirst"`
	HeaderSecond       string           `json:"headerSecond"`
	ShowSessionFooter  bool             `json:"showSessionFooter"`
	FooterFirst        string           `json:"footerFirst"`
	FooterSecond       string           `json:"footerSecond"`
	ShowBrand          bool             `json:"showBrand"`
	BrandVisible       *bool            `json:"brandVisible,omitempty"`
	FooterSlots        *[]string        `json:"footerSlots,omitempty"`
}

func DefaultStandingsSettings() StandingsSettings {
	return StandingsSettings{
		DesignSystem: LookVantare, ContentVersion: 1, Style: ToneNeo, Accent: AccentRed,
		RowCount: 20, ClassScope: StandingsScopePlayerClass,
		ClassificationMode: StandingsClassificationNormal, WindowAround: 4,
		ShowSessionHeader: true, TemplateID: StandingsTemplateSignature,
		HeaderFirst: StandingsInfoNone, HeaderSecond: StandingsInfoNone,
		ShowSessionFooter: true, FooterFirst: StandingsInfoTrack,
		FooterSecond: StandingsInfoEstimatedLaps,
	}
}

func (s *StandingsSettings) SetDefaults() {
	*s = DefaultStandingsSettings()
	s.ContentVersion = 0
}
func (s *StandingsSettings) UnmarshalJSON(data []byte) error { return jsonx.Unmarshal(data, s) }
func (StandingsSettings) Kind() WidgetKind                   { return WidgetKindStandings }
func (s StandingsSettings) normalized() SettingsValue        { return s.Normalized() }

func (s StandingsSettings) Normalized() StandingsSettings {
	s = deepCopy(s)
	s.RowCount = min(max(s.RowCount, StandingsRowsMin), StandingsRowsMax)
	if s.ClassScope != StandingsScopeAllClasses {
		s.ClassScope = StandingsScopePlayerClass
	}
	if s.ClassificationMode != StandingsClassificationMulticlass {
		s.ClassificationMode = StandingsClassificationNormal
	}
	if s.ContentVersion == 0 && s.DesignSystem == LookVantare {
		s.ClassScope = StandingsScopePlayerClass
		if s.ClassificationMode == StandingsClassificationMulticlass {
			s.ClassScope = StandingsScopeAllClasses
		}
	}
	s.ContentVersion = 1
	if !slices.Contains(StandingsWindowAround, s.WindowAround) {
		s.WindowAround = 4
	}
	for _, columns := range []**[]ColumnSetting{&s.Columns, &s.PracticeColumns, &s.QualifyingColumns} {
		*columns = truncated(*columns, StandingsColumnsMax)
	}
	s.FooterSlots = truncated(s.FooterSlots, FooterItemsMax)
	if !slices.Contains(StandingsTemplates, s.TemplateID) {
		s.TemplateID = StandingsTemplateSignature
	}
	for _, v := range []struct {
		value    *string
		fallback string
	}{
		{&s.HeaderFirst, StandingsInfoNone},
		{&s.HeaderSecond, StandingsInfoNone},
		{&s.FooterFirst, StandingsInfoTrack},
		{&s.FooterSecond, StandingsInfoEstimatedLaps},
	} {
		if !slices.Contains(StandingsInformationKeys, *v.value) {
			*v.value = v.fallback
		}
	}
	return s
}

func truncated[T any](list *[]T, n int) *[]T {
	if list == nil || len(*list) <= n {
		return list
	}
	out := (*list)[:n:n]
	return &out
}

const (
	RelativeRangeMin                   = 0
	RelativeRangeMax                   = 8
	RelativeRangeStep                  = 1
	RelativeLegacyEficienciaColumnsMax = 7
	RelativeScopeAll                   = "all"
	RelativeScopeSameClass             = "sameClass"
)

var (
	RelativeScopes         = []string{RelativeScopeAll, RelativeScopeSameClass}
	RelativeVantareColumns = []string{
		ColumnMetricPosition, ColumnMetricCarNumber, ColumnMetricDriverName, ColumnMetricVehicle,
		ColumnMetricLapDelta, ColumnMetricDriverRating, ColumnMetricSafetyRating, ColumnMetricTrend,
		ColumnMetricGap, ColumnMetricTrackStrip,
	}
)

type RelativeSettings struct {
	DesignSystem   Look             `json:"designSystem"`
	ContentVersion uint8            `json:"contentVersion"`
	Style          Tone             `json:"style"`
	Accent         Accent           `json:"accent"`
	Columns        *[]ColumnSetting `json:"columns"`
	RangeAhead     uint             `json:"rangeAhead"`
	RangeBehind    uint             `json:"rangeBehind"`
	ClassScope     string           `json:"classScope"`
	IncludePlayer  bool             `json:"includePlayer"`
	RowHeightMode  string           `json:"rowHeightMode"`
	FooterSlots    []string         `json:"footerSlots"`
	// BrandVisible la inyecta el host según la licencia; sin ella no se pinta.
	BrandVisible *bool `json:"brandVisible,omitempty"`
}

func DefaultRelativeSettings() RelativeSettings {
	return RelativeSettings{
		DesignSystem: LookVantare, ContentVersion: 1, Style: ToneNeo, Accent: AccentRed,
		RangeAhead: 3, RangeBehind: 3, ClassScope: RelativeScopeSameClass, IncludePlayer: true,
		RowHeightMode: "compact", FooterSlots: []string{},
	}
}

func (s *RelativeSettings) SetDefaults() {
	*s = DefaultRelativeSettings()
	s.ContentVersion = 0
}
func (s *RelativeSettings) UnmarshalJSON(data []byte) error { return jsonx.Unmarshal(data, s) }
func (RelativeSettings) Kind() WidgetKind                   { return WidgetKindRelative }
func (s RelativeSettings) normalized() SettingsValue        { return s.Normalized() }

func (s RelativeSettings) Normalized() RelativeSettings {
	s = deepCopy(s)
	s.RangeAhead = min(s.RangeAhead, RelativeRangeMax)
	s.RangeBehind = min(s.RangeBehind, RelativeRangeMax)
	s.IncludePlayer = true
	if s.ContentVersion == 0 && s.DesignSystem == LookVantare {
		s.ClassScope = RelativeScopeSameClass
	} else if s.ClassScope != RelativeScopeSameClass {
		s.ClassScope = RelativeScopeAll
	}
	if s.RowHeightMode != "fill" {
		s.RowHeightMode = "compact"
	}
	n := min(len(s.FooterSlots), FooterItemsMax)
	s.FooterSlots = s.FooterSlots[:n:n]
	if s.FooterSlots == nil {
		s.FooterSlots = []string{}
	}
	if s.ContentVersion == 0 && s.DesignSystem == LookEficiencia && s.Columns != nil {
		kept := []ColumnSetting{}
		for _, c := range (*s.Columns)[:min(len(*s.Columns), RelativeLegacyEficienciaColumnsMax)] {
			switch c.MetricID {
			case "position", "class", "carNumber", "driverName", "gap", "bestLap", "lastLap":
				kept = append(kept, c)
			}
		}
		s.Columns = &kept
	}
	s.ContentVersion = 1
	return s
}
