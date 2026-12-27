package domain

import "vantare/core/internal/jsonx"

// Opciones de columnas de los widgets de tabla.
const (
	ColumnNameFull     = "full"
	ColumnNameInitial  = "initial"
	ColumnNameSurname  = "surname"
	ColumnNameTruncate = "truncate"

	ColumnWidthXs   = "xs"
	ColumnWidthSm   = "sm"
	ColumnWidthMd   = "md"
	ColumnWidthLg   = "lg"
	ColumnWidthAuto = "auto"

	ColumnAlignLeft   = "left"
	ColumnAlignCenter = "center"
	ColumnAlignRight  = "right"

	ColumnMetricPosition        = "position"
	ColumnMetricPositionsGained = "positionsGained"
	ColumnMetricDriverNumber    = "driverNumber"
	ColumnMetricDriverName      = "driverName"
	ColumnMetricVehicle         = "vehicle"
	ColumnMetricTireCompound    = "tireCompound"
	ColumnMetricPit             = "pit"
	ColumnMetricSectors         = "sectors"
	ColumnMetricLastLap         = "lastLap"
	ColumnMetricBestLap         = "bestLap"
	ColumnMetricInterval        = "interval"
	ColumnMetricGap             = "gap"
	ColumnMetricCarNumber       = "carNumber"
	ColumnMetricLapDelta        = "lapDelta"
	ColumnMetricDriverRating    = "driverRating"
	ColumnMetricSafetyRating    = "safetyRating"
	ColumnMetricTrend           = "trend"
	ColumnMetricTrackStrip      = "trackStrip"
	ColumnMetricVehicleClass    = "vehicleClass"
	ColumnMetricClass           = "class"
	ColumnMetricCurrentLap      = "currentLap"

	MaxCharsLimit = 64
)

var (
	LegacyTableColumns = []string{
		ColumnMetricPosition, ColumnMetricDriverNumber, ColumnMetricCarNumber, ColumnMetricDriverName,
		ColumnMetricVehicleClass, ColumnMetricClass, ColumnMetricGap, ColumnMetricInterval,
		ColumnMetricCurrentLap, ColumnMetricLastLap, ColumnMetricBestLap, ColumnMetricPit,
	}
	ColumnNameModes = []string{ColumnNameFull, ColumnNameInitial, ColumnNameSurname, ColumnNameTruncate}
	ColumnAligns    = []string{ColumnAlignLeft, ColumnAlignCenter, ColumnAlignRight}
	ColumnWidths    = []string{ColumnWidthXs, ColumnWidthSm, ColumnWidthMd, ColumnWidthLg, ColumnWidthAuto}
)

type ColumnFormat struct {
	Mode     string  `json:"mode"`
	MaxChars *uint   `json:"maxChars"`
	Display  *string `json:"display"`
	Decimals *uint8  `json:"decimals"`
}

type ColumnStyle struct {
	Align *string `json:"align"`
}

type ColumnSetting struct {
	ID          string       `json:"id"`
	MetricID    string       `json:"metricId"`
	Enabled     bool         `json:"enabled"`
	WidthPreset string       `json:"widthPreset"`
	Format      ColumnFormat `json:"format"`
	Style       ColumnStyle  `json:"style"`
}

// DefaultColumnSetting es una columna activa de anchura automática.
func DefaultColumnSetting() ColumnSetting {
	return ColumnSetting{Enabled: true, WidthPreset: ColumnWidthAuto}
}

func (c *ColumnSetting) SetDefaults() { *c = DefaultColumnSetting() }

func (c *ColumnSetting) UnmarshalJSON(data []byte) error { return jsonx.Unmarshal(data, c) }
