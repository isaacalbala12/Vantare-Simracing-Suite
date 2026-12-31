package livestrategy

import (
	"math/rand/v2"
	"testing"
)

// storedFor es lo que habrían guardado cinco sesiones de esta carrera,
// escalado: 1, acertado.
func storedFor(r r13Race, scale float64) Stored {
	rng := rand.New(rand.NewPCG(r.seed, 49))
	base := 90 / r.stint
	var laps []Lap
	for range 100 {
		lap := Lap{Fuel: scale * base * (1 - r.noise + 2*r.noise*rng.Float64())}
		if r.ve > 0 {
			lap.Energy = lap.Fuel / 90 / r.ve
		}
		laps = append(laps, lap)
	}
	return High(laps)
}

// casiSeco abre Vantare cuando quedan estas vueltas y el piloto solo entra si
// se lo dicen. Cuenta cuántos se quedan tirados con él abierto.
func casiSeco(laps, scale float64) (dry int) {
	for _, f := range r13Families {
		if f.name != "limpia" && f.name != "abierto a mitad" && f.name != "consumo que crece" {
			continue
		}
		for seed := range uint64(150) {
			r := r13Make(f, seed+1)
			r.open, r.openLaps, r.alone = 0.2, laps, true
			if scale > 0 {
				r.stored = storedFor(r, scale)
			}
			s := r13Run(r)
			dry += s.dry + s.dryBlind - s.dryClosed
		}
	}
	return dry
}

func TestGuardadoCasiSeco(t *testing.T) {
	// Con 1,3 vueltas quedan 2 de 450: se abren con el reloj ya a cero y sin
	// reloj el motor no aconseja, haya o no consumo guardado.
	for _, laps := range []float64{2, 3} {
		for _, scale := range []float64{0, 0.85, 1, 1.15} {
			dry := casiSeco(laps, scale)
			t.Logf("abierto con %.1f vueltas, guardado x%.2f: %d tirados de 450", laps, scale, dry)
			if scale > 0 && dry > 0 {
				t.Errorf("abierto con %.1f vueltas, guardado x%.2f: %d tirados", laps, scale, dry)
			}
		}
	}
}

// Con consumo guardado, acertado o un 15 % errado, nadie se queda tirado al
// abrir Vantare a mitad de carrera.
func TestGuardadoAbiertoAMitad(t *testing.T) {
	for _, f := range r13Families {
		if f.name != "abierto a mitad" {
			continue
		}
		for _, scale := range []float64{0.85, 1, 1.15} {
			dry := 0
			for seed := range uint64(150) {
				r := r13Make(f, seed+1)
				r.stored = storedFor(r, scale)
				s := r13Run(r)
				dry += s.dry + s.dryBlind - s.dryClosed
			}
			if dry > 0 {
				t.Errorf("guardado x%.2f: %d tirados", scale, dry)
			}
		}
	}
}

// El consumo guardado no hace que el consejo se desdiga más que sin él.
func TestGuardadoNoSeDesdice(t *testing.T) {
	flips := map[float64]int{}
	for _, f := range r13Families {
		if f.name != "limpia" && f.name != "consumo que crece" && f.name != "para en la primera" {
			continue
		}
		for _, scale := range []float64{0, 1, 1.15} {
			for seed := range uint64(150) {
				r := r13Make(f, seed+1)
				if scale > 0 {
					r.stored = storedFor(r, scale)
				}
				flips[scale] += r13Run(r).flips
			}
		}
	}
	t.Log(flips)
	for _, scale := range []float64{1, 1.15} {
		if flips[scale] > flips[0] {
			t.Errorf("guardado x%.2f: %d cambios de consejo; sin guardado, %d", scale, flips[scale], flips[0])
		}
	}
}
