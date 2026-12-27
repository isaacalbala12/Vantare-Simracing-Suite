// Tiempos dentro de la vuelta al leer una grabación.

package analysis

import "math"

// Lo que puede separar el final de las muestras del tiempo oficial sin que sean
// de vueltas distintas.
const officialMarginS = 3.0

func farthest(samples []*Sample) float64 {
	d := 0.0
	for _, s := range samples {
		if s != nil && s.Distance != nil && finite(*s.Distance) {
			d = max(d, *s.Distance)
		}
	}
	return d
}

// official ajusta los tiempos de una vuelta entera a su tiempo oficial: la
// última muestra queda antes de meta y le falta el tramo hasta length.
func official(lap *Lap, samples []*Sample, length float64) {
	if !lap.Sealed || lap.Gap || lap.OfficialMs == nil || *lap.OfficialMs == 0 {
		return
	}
	var last *Sample
	for _, s := range samples {
		if s != nil && s.Distance != nil && s.Elapsed != nil {
			// La hora de una posición es la de la primera foto que la trae.
			if last == nil || *s.Distance != *last.Distance {
				last = s
			}
		}
	}
	if last == nil {
		return
	}
	end := *last.Elapsed
	if last.Speed != nil && *last.Speed > 1 {
		end += max(length-*last.Distance, 0) / *last.Speed
	}
	target := float64(*lap.OfficialMs) / 1000
	if end <= 0 || math.Abs(end-target) > officialMarginS {
		return
	}
	for _, s := range samples {
		if s != nil && s.Elapsed != nil {
			scaled := *s.Elapsed * (target / end)
			s.Elapsed = &scaled
		}
	}
}
