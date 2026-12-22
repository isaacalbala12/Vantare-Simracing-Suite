// Package analysis lee las grabaciones de series con el ayudante de
// almacenamiento (vantare-storage) y atiende la pantalla de Análisis.
package analysis

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode"

	"vantare/core/internal/hubhost/strict"
)

const lapStartMaxElapsedS = 0.25

// Signal es el resumen de un canal en una vuelta.
type Signal struct {
	Reliable    uint32   `json:"reliable"`
	Estimated   uint32   `json:"estimated"`
	Stale       uint32   `json:"stale"`
	Unavailable uint32   `json:"unavailable"`
	Mean        *float64 `json:"mean"`
	Min         *float64 `json:"min"`
	Max         *float64 `json:"max"`
}

// Lap es el resumen de una vuelta que da el ayudante.
type Lap struct {
	Epoch         uint64   `json:"epoch"`
	Session       uint64   `json:"session"`
	Car           uint32   `json:"car"`
	Lap           uint32   `json:"lap"`
	FirstChunk    uint64   `json:"first_chunk"`
	NextChunk     *uint64  `json:"next_chunk"`
	Sealed        bool     `json:"sealed"`
	Gap           bool     `json:"gap"`
	Samples       uint32   `json:"samples"`
	ObservedSpanS *float64 `json:"observed_span_s"`
	FirstElapsedS *float64 `json:"first_elapsed_s"`
	LastElapsedS  *float64 `json:"last_elapsed_s"`
	Speed         Signal   `json:"speed"`
	Throttle      Signal   `json:"throttle"`
	Brake         Signal   `json:"brake"`
}

// LapTimeApproxS es el tiempo de la última foto antes de meta, no el oficial.
func (l *Lap) LapTimeApproxS() *float64 {
	if l.Sealed && !l.Gap && l.FirstElapsedS != nil && *l.FirstElapsedS <= lapStartMaxElapsedS {
		return l.LastElapsedS
	}
	return nil
}

// Sample es una foto; los canales que faltan son nil.
type Sample struct {
	Distance *float64 `json:"distance"`
	Elapsed  *float64 `json:"elapsed"`
	Speed    *float64 `json:"speed"`
	Throttle *float64 `json:"throttle"`
	Brake    *float64 `json:"brake"`
}

type chunk struct {
	Index   uint64   `json:"index"`
	Epoch   uint64   `json:"epoch"`
	Session uint64   `json:"session"`
	Car     uint32   `json:"car"`
	Lap     uint32   `json:"lap"`
	Offset  uint64   `json:"offset"`
	Gap     bool     `json:"gap"`
	Samples []Sample `json:"samples"`
}

// SessionKind es el tipo de sesión, interno del ayudante.
type SessionKind string

// SessionEndReason dice por qué se cerró una sesión.
type SessionEndReason string

func (k *SessionKind) UnmarshalJSON(data []byte) error {
	return enum(data, k, "practice", "qualifying", "race", "other", "unknown")
}

func (r *SessionEndReason) UnmarshalJSON(data []byte) error {
	return enum(data, r, "sessionChanged", "coreStopped")
}

func enum[T ~string](data []byte, v *T, allowed ...T) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	for _, a := range allowed {
		if T(s) == a {
			*v = a
			return nil
		}
	}
	return errors.New("analysis: valor desconocido")
}

// boundedText corta en 256 bytes y neutraliza controles, que crecerían al
// escaparse en la tubería.
type boundedText string

func (b *boundedText) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	if len(s) > 256 {
		return errors.New("analysis: texto de sesión fuera de límites")
	}
	*b = boundedText(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, s))
	return nil
}

// SessionSummary es una sesión guardada; todos los campos deben venir, aun en null.
type SessionSummary struct {
	Epoch              uint64            `json:"epoch"`
	Session            uint64            `json:"session"`
	Kind               SessionKind       `json:"kind"`
	KindText           boundedText       `json:"kindText"`
	TrackName          boundedText       `json:"trackName"`
	Vehicle            boundedText       `json:"vehicle"`
	ClassName          boundedText       `json:"className"`
	StartedAtMs        uint64            `json:"startedAtMs"`
	EndedAtMs          *uint64           `json:"endedAtMs" strict:"required"`
	SimElapsedS        *float64          `json:"simElapsedS" strict:"required"`
	FinalPosition      *uint32           `json:"finalPosition" strict:"required"`
	FinalClassPosition *uint32           `json:"finalClassPosition" strict:"required"`
	LapsCompleted      *uint32           `json:"lapsCompleted" strict:"required"`
	BestLapMs          *uint32           `json:"bestLapMs" strict:"required"`
	EndReason          *SessionEndReason `json:"endReason" strict:"required"`
	Sealed             bool              `json:"sealed"`
}

// LapTime es el tiempo oficial de una vuelta.
type LapTime struct {
	Epoch      uint64    `json:"epoch"`
	Session    uint64    `json:"session"`
	Car        uint32    `json:"car"`
	Lap        uint32    `json:"lap"`
	OfficialMs *uint32   `json:"officialMs" strict:"required"`
	SectorMs   *[]uint32 `json:"sectorMs" strict:"required"`
}

func (s *SessionSummary) UnmarshalJSON(data []byte) error {
	type wire SessionSummary
	if err := strict.Unmarshal(data, (*wire)(s)); err != nil {
		return err
	}
	if s.SimElapsedS != nil && *s.SimElapsedS < 0 {
		return errors.New("analysis: tiempo de sesión inválido")
	}
	return nil
}

func (l *LapTime) UnmarshalJSON(data []byte) error {
	type wire LapTime
	if err := strict.Unmarshal(data, (*wire)(l)); err != nil {
		return err
	}
	if l.SectorMs != nil && len(*l.SectorMs) > 16 {
		return errors.New("analysis: sectores fuera de límites")
	}
	return nil
}
