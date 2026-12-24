package domain

import (
	_ "embed"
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

//go:embed energia-virtual.txt
var energyList string

var energyWords = func() map[string]EnergyUse {
	words := map[string]EnergyUse{}
	for line := range strings.Lines(energyList) {
		switch word, uses, _ := strings.Cut(strings.TrimSpace(line), " "); uses {
		case "si":
			words[word] = EnergyUsed
		case "no":
			words[word] = EnergyUnused
		}
	}
	return words
}()

// VirtualEnergy mira la clase, y no si llega el dato, porque LMU publica
// también el de los coches que no la usan: LMU la da a Hypercar y a LMGT3.
func VirtualEnergy(class string) (use EnergyUse) {
	for word := range strings.FieldsFuncSeq(class, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		found := energyWords[strings.ToUpper(word)]
		if found != EnergyUnknown && use != EnergyUnknown && found != use {
			return EnergyUnknown
		}
		use = max(use, found)
	}
	return use
}
