package domain

import "testing"

// «Hyper», «LMP2», «LMP2_ELMS», «LMP3» y «GT3» salen tal cual en las memorias
// de LMU de testdata; «LMGT3» y «GTE», en su calendario.
func TestVirtualEnergy(t *testing.T) {
	for class, want := range map[string]EnergyUse{
		"Hyper": EnergyUsed, "HYPER": EnergyUsed, "Hypercar": EnergyUsed, "WEC Hypercar 2026": EnergyUsed, "LMH": EnergyUsed, "lmdh": EnergyUsed,
		"GT3": EnergyUsed, "LMGT3": EnergyUsed, "lmgt3": EnergyUsed, "LMGT3 Class": EnergyUsed, "LM GT3": EnergyUsed, "GT3_ELMS": EnergyUsed,
		"LMP2": EnergyUnused, "LMP2_ELMS": EnergyUnused, "LMP3": EnergyUnused, "GTE": EnergyUnused, "LMGTE": EnergyUnused, "LM GTE": EnergyUnused,
		"": EnergyUnknown, "Class-001": EnergyUnknown, "SuperHyperGT": EnergyUnknown, "GT4": EnergyUnknown, "Hypercar & LMP2": EnergyUnknown,
	} {
		if got := VirtualEnergy(class); got != want {
			t.Errorf("%q: %d, se esperaba %d", class, got, want)
		}
	}
}
