// Grabaciones sin cronómetro (las que no tienen nota junto a la base): su tiempo
// dentro de la vuelta es la estimación del simulador según la posición. Al leer
// se rehace con la secuencia de cada foto, que sí avanza con el tiempo. No se
// reescribe nada.

package analysis

import (
	"time"

	"vantare/core/internal/hubhost/module"
)

const (
	// Con fotos más separadas que esto no hay nada que rehacer.
	densePeriodS = 0.5
	// Avance que delata un salto entre dos fotos seguidas.
	stepLimitM = 200.0
	// Lo más lejos de meta que puede empezar una vuelta vista entera.
	lineMarginM = 10.0
)

type tick struct {
	sample   *Sample
	sequence uint64
}

func value(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v
}

// Fotos calcadas en movimiento a partir de las que el juego estaba en pausa;
// menos son la misma lectura repetida.
const pausePhotos = 30

func copies(a, b *Sample) bool {
	return value(a.Speed) > 1 && value(a.Speed) == value(b.Speed) && value(a.Distance) == value(b.Distance) &&
		value(a.Throttle) == value(b.Throttle) && value(a.Brake) == value(b.Brake)
}

// steps son, para cada foto, los pasos de secuencia desde la anterior en los
// que corrió el tiempo.
func steps(ticks []tick) []float64 {
	out := make([]float64, len(ticks))
	for i := 1; i < len(ticks); i++ {
		out[i] = float64(ticks[i].sequence - ticks[i-1].sequence)
	}
	for i := 1; i < len(ticks); {
		j := i
		for j < len(ticks) && copies(ticks[j-1].sample, ticks[j].sample) {
			j++
		}
		if j-i >= pausePhotos {
			clear(out[i:j])
		}
		i = max(j, i+1)
	}
	return out
}

// period son los segundos por paso de secuencia: la distancia avanzada frente a
// la velocidad sumada en cada paso. Cero si no se puede medir o no es densa.
func period(ticks []tick) float64 {
	var distance, travel float64
	from := 0 // primera foto de la posición vigente
	var pending float64
	ran := steps(ticks)
	for i := 1; i < len(ticks); i++ {
		pending += value(ticks[i-1].sample.Speed) * ran[i]
		step := value(ticks[i].sample.Distance) - value(ticks[from].sample.Distance)
		if step == 0 {
			continue
		}
		if step > 0 && step <= stepLimitM {
			distance, travel = distance+step, travel+pending
		}
		from, pending = i, 0
	}
	if travel <= 0 || distance/travel > densePeriodS {
		return 0
	}
	return distance / travel
}

// sinceLine es lo que tardó en llegar de meta a la primera foto; false si la
// vuelta no empieza en meta.
func sinceLine(s *Sample) (float64, bool) {
	d, v := value(s.Distance), value(s.Speed)
	if s.Distance == nil || d > max(v/2, lineMarginM) {
		return 0, false
	}
	if v <= 1 {
		return 0, true
	}
	return d / v, true
}

// rebuild rehace los tiempos de una vuelta. Cada posición lleva la hora de la
// primera foto que la trae: las repetidas son la misma lectura del simulador.
func rebuild(ticks []tick) {
	seconds := period(ticks)
	if seconds == 0 {
		return
	}
	elapsed, ok := sinceLine(ticks[0].sample)
	if !ok {
		return
	}
	at, distance := elapsed, value(ticks[0].sample.Distance)
	ran := steps(ticks)
	for i, t := range ticks {
		elapsed += ran[i] * seconds
		if d := value(t.sample.Distance); d != distance {
			at, distance = elapsed, d
		}
		own := at
		t.sample.Elapsed = &own
	}
}

// ticks empareja las fotos de una vuelta con su secuencia. Devuelve nil si el
// ayudante no la da o no coincide con lo leído.
func (r *Reader) ticks(lap Lap, samples []*Sample, deadline time.Time, alive func() *module.Error) ([]tick, *module.Error) {
	var out []tick
	var stopped *module.Error
	at := 0
	err := r.stable(deadline, func() error {
		for after := lap.FirstChunk - 1; ; {
			if stopped = alive(); stopped != nil {
				return nil
			}
			chunks, err := r.chunks(after, pageChunks, deadline)
			if err != nil || len(chunks) == 0 {
				return err
			}
			for i := range chunks {
				c := &chunks[i]
				if lap.NextChunk != nil && c.index >= *lap.NextChunk {
					return nil
				}
				after = c.index
				for _, raw := range c.samples {
					for at < len(samples) && samples[at] == nil {
						at++
					}
					if at == len(samples) {
						return nil
					}
					out = append(out, tick{samples[at], raw.sequence})
					at++
				}
			}
		}
	})
	if err != nil {
		return nil, hostError(err)
	}
	return out, stopped
}

// lapSeconds es la duración de una vuelta por sus secuencias de inicio y cierre.
func (r *Reader) lapSeconds(lap Lap, seconds float64, deadline time.Time) (float64, bool, error) {
	if lap.NextChunk == nil {
		return 0, false, nil
	}
	first, err := r.chunks(lap.FirstChunk-1, 1, deadline)
	if err != nil || len(first) == 0 || len(first[0].samples) == 0 {
		return 0, false, err
	}
	last, err := r.chunks(*lap.NextChunk-2, 1, deadline)
	if err != nil || len(last) == 0 || last[0].sealedAt <= first[0].samples[0].sequence {
		return 0, false, err
	}
	s := first[0].samples[0]
	offset := 0.0
	if s.speed.Value > 1 {
		offset = s.distance.Value / s.speed.Value
	}
	return offset + float64(last[0].sealedAt-first[0].samples[0].sequence)*seconds, true, nil
}

// retime corrige el tiempo aproximado de las vueltas de una grabación sin
// cronómetro: el oficial donde lo hay y, donde no, el de sus secuencias.
func (r *Reader) retime(laps []Lap, deadline time.Time, alive func() *module.Error) *module.Error {
	if r.timed {
		return nil
	}
	seconds, measured := 0.0, false
	for i := range laps {
		lap := &laps[i]
		if lap.LapTimeApproxS() == nil || lap.NextChunk == nil {
			continue
		}
		if err := alive(); err != nil {
			return err
		}
		if lap.OfficialMs != nil && *lap.OfficialMs > 0 {
			official := float64(*lap.OfficialMs) / 1000
			lap.LastElapsedS = &official
			continue
		}
		if !measured { // una vez: el periodo es el de toda la grabación
			samples, failed := r.samples(*lap, deadline, alive)
			if failed != nil {
				return failed
			}
			ticks, failed := r.ticks(*lap, samples, deadline, alive)
			if failed != nil {
				return failed
			}
			seconds, measured = period(ticks), true
		}
		if seconds == 0 {
			continue
		}
		err := r.stable(deadline, func() error {
			total, ok, err := r.lapSeconds(*lap, seconds, deadline)
			if ok {
				lap.LastElapsedS = &total
			}
			return err
		})
		if err != nil {
			return hostError(err)
		}
	}
	return nil
}
