package domain

import (
	"strings"
	"unicode"
)

// EnergyUse dice si un coche gasta energía virtual, por su clase.
type EnergyUse uint8

const (
	EnergyUnknown EnergyUse = iota
	EnergyUsed
	EnergyUnused
)

// VirtualEnergy mira la clase, y no si llega el dato, porque LMU publica
// también el de los coches que no la usan: LMU la da a Hypercar y a LMGT3.
func VirtualEnergy(class string) (use EnergyUse) {
	for word := range strings.FieldsFuncSeq(class, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		found := EnergyUnknown
		switch strings.ToUpper(word) {
		case "HYPER", "HYPERCAR", "LMH", "LMDH", "GT3", "LMGT3":
			found = EnergyUsed
		case "LMP2", "LMP3", "GTE", "LMGTE":
			found = EnergyUnused
		}
		if found != EnergyUnknown && use != EnergyUnknown && found != use {
			return EnergyUnknown
		}
		use = max(use, found)
	}
	return use
}
