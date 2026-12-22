package domain

import (
	"encoding/json"

	"vantare/core/internal/jsonx"
)

// Look, Tone y Accent son identificadores de diseño. Un nombre desconocido se
// lee como el valor principal.
type (
	Look   string
	Tone   string
	Accent string
)

const (
	LookEficiencia Look = "eficiencia"
	LookVantare    Look = "vantare" // por defecto

	ToneNeutro Tone = "neutro"
	ToneNeo    Tone = "neo" // por defecto

	AccentAmber Accent = "amber"
	AccentGreen Accent = "green"
	AccentWhite Accent = "white"
	AccentRed   Accent = "red" // por defecto
)

// Looks son todos los sistemas de diseño.
var Looks = []Look{LookEficiencia, LookVantare}

func (l *Look) UnmarshalJSON(data []byte) error {
	return oneOf(data, l, LookVantare, LookEficiencia)
}

func (t *Tone) UnmarshalJSON(data []byte) error { return oneOf(data, t, ToneNeo, ToneNeutro) }

func (a *Accent) UnmarshalJSON(data []byte) error {
	return oneOf(data, a, AccentRed, AccentAmber, AccentGreen, AccentWhite)
}

func oneOf[T ~string](data []byte, dst *T, fallback T, others ...T) error {
	var s string
	if string(data) == "null" {
		return errNull
	}
	if err := jsonx.Validate(data); err != nil {
		return err
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	*dst = fallback
	for _, other := range others {
		if s == string(other) {
			*dst = other
		}
	}
	return nil
}
