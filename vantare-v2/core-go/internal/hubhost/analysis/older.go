// El ayudante resume solo las 256 últimas vueltas. Las anteriores las da aparte,
// ya guardadas; si la grabación no las tiene, se resumen aquí leyendo sus
// bloques, con las mismas reglas que él (ipc/series/analysis.rs).

package analysis

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/hubhost/module"
)

// maxOpenLaps cubre 24 h de vueltas de 66 s y cabe en un mensaje del puente.
const maxOpenLaps = 1300

// rawSample es una foto tal como se grabó: secuencia y cada canal con calidad.
type rawSample struct {
	sequence                                  uint64
	distance, elapsed, speed, throttle, brake domain.Quality[float64]
}

type rawChunk struct {
	index, lostBefore, offset, epoch, session uint64
	car, lap                                  uint32
	sealedAt                                  uint64 // 0 = abierta
	gap                                       bool
	samples                                   []rawSample
}

// El bloque son listas de valores en orden fijo: se leen seguidos, sin montar el
// árbol, que en una carrera de 24 h costaba minutos. Delante de las fotos van
// chunkHead valores y cada foto son sampleValues.
const (
	chunkHead    = 11
	sampleValues = 11 // secuencia y cinco pares [calidad, valor]
)

func separator(r rune) bool { return r == '[' || r == ']' || r == ',' }

func (c *rawChunk) UnmarshalJSON(data []byte) error {
	v := bytes.FieldsFunc(data, separator)
	if len(v) < chunkHead || (len(v)-chunkHead)%sampleValues != 0 || (len(v)-chunkHead)/sampleValues > maxChunkSamples ||
		string(v[0]) != `"vantare.series-chunk.v1"` || string(v[4]) != `"vantare.player-lap.v1"` {
		return invalid("Bloque inválido")
	}
	bad := false
	number := func(b []byte) uint64 {
		n, err := strconv.ParseUint(string(b), 10, 64)
		bad = bad || err != nil
		return n
	}
	c.index, c.lostBefore, c.offset = number(v[1]), number(v[2]), number(v[3])
	c.epoch, c.session = number(v[5]), number(v[6])
	c.car, c.lap = uint32(number(v[7])), uint32(number(v[8]))
	if string(v[9]) != "null" {
		c.sealedAt = number(v[9])
	}
	c.gap = string(v[10]) == "true"
	c.samples = make([]rawSample, (len(v)-chunkHead)/sampleValues)
	for i := range c.samples {
		s, row := &c.samples[i], v[chunkHead+i*sampleValues:]
		s.sequence = number(row[0])
		for j, q := range [...]*domain.Quality[float64]{&s.distance, &s.elapsed, &s.speed, &s.throttle, &s.brake} {
			q.Level = domain.QualityLevel(number(row[1+2*j]))
			if value := row[2+2*j]; string(value) != "null" {
				f, err := strconv.ParseFloat(string(value), 64)
				q.Value, bad = f, bad || err != nil
			}
		}
	}
	if bad {
		return invalid("Foto inválida")
	}
	return nil
}

// chunks da hasta limit bloques en bruto a partir de after.
func (r *Reader) chunks(after uint64, limit int, deadline time.Time) ([]rawChunk, error) {
	fields, err := r.request(deadline, "page", after, limit)
	if err != nil || text(fields, 0) == "unsupported" {
		return nil, err
	}
	var blocks []json.RawMessage
	if text(fields, 0) != "page" || !scan(fields, 1, &blocks) || len(blocks) > limit {
		return nil, invalid("Página de bloques inválida")
	}
	out := make([]rawChunk, len(blocks))
	for i := range out {
		if err := out[i].UnmarshalJSON(blocks[i]); err != nil {
			return nil, err
		}
		if out[i].index <= after {
			return nil, invalid("Orden de bloques")
		}
		after = out[i].index
	}
	return out, nil
}

func (s *Signal) add(q domain.Quality[float64]) {
	switch q.Level {
	case domain.QualityReliable:
		s.Reliable++
		if s.Mean == nil {
			mean, low, high := q.Value, q.Value, q.Value
			s.Mean, s.Min, s.Max = &mean, &low, &high
		}
		*s.Mean += (q.Value - *s.Mean) / float64(s.Reliable)
		*s.Min, *s.Max = math.Min(*s.Min, q.Value), math.Max(*s.Max, q.Value)
	case domain.QualityEstimated:
		s.Estimated++
	case domain.QualityStale:
		s.Stale++
	default:
		s.Unavailable++
	}
}

// summarizer acumula vueltas bloque a bloque.
type summarizer struct {
	laps         []Lap
	open         bool // la última vuelta sigue en curso
	last, offset uint64
}

func (z *summarizer) consume(c *rawChunk) {
	streamGap := c.index != z.last+1 || c.lostBefore > 0
	z.last = c.index
	var lap *Lap
	if z.open {
		lap = &z.laps[len(z.laps)-1]
		if lap.Epoch != c.epoch || lap.Session != c.session || lap.Car != c.car || lap.Lap != c.lap {
			lap.Gap, lap = true, nil // abandonada
		}
	}
	if lap == nil {
		if len(z.laps) > 0 {
			next := c.index
			z.laps[len(z.laps)-1].NextChunk = &next
		}
		z.laps = append(z.laps, Lap{Epoch: c.epoch, Session: c.session, Car: c.car, Lap: c.lap,
			FirstChunk: c.index, Gap: streamGap || c.offset != 0})
		lap, z.offset, z.open = &z.laps[len(z.laps)-1], 0, true
	}
	lap.Gap = lap.Gap || streamGap || c.gap || c.offset != z.offset
	z.offset = c.offset + uint64(len(c.samples))
	for i := range c.samples {
		s := &c.samples[i]
		lap.Samples++
		if s.elapsed.Level == domain.QualityReliable {
			elapsed := s.elapsed.Value
			if lap.FirstElapsedS == nil {
				lap.FirstElapsedS = &elapsed
			}
			lap.LastElapsedS = &elapsed
		} else {
			lap.Gap = true
		}
		lap.Speed.add(s.speed)
		lap.Throttle.add(s.throttle)
		lap.Brake.add(s.brake)
	}
	if c.sealedAt != 0 {
		lap.Sealed, z.open = true, false
	}
}

// stored pide las vueltas anteriores ya guardadas. Nil: el ayudante no las tiene.
func (r *Reader) stored(summary *Summary, deadline time.Time) ([]Lap, error) {
	first, limit := summary.Laps[0].FirstChunk, maxOpenLaps-len(summary.Laps)
	var laps []Lap
	err := r.stable(deadline, func() error {
		fields, err := r.request(deadline, "older-laps", first, limit)
		if err != nil || text(fields, 0) == "unsupported" {
			return err
		}
		if text(fields, 0) != "older-laps" || text(fields, 1) != analysisVersion || !scan(fields, 2, &laps) ||
			uint64(len(laps)) != min(summary.Total-uint64(len(summary.Laps)), uint64(limit)) {
			return invalid("Vueltas anteriores inválidas")
		}
		// Encadenadas hasta la primera del resumen: ni saltos ni desorden.
		for i, lap := range laps {
			next := first
			if i+1 < len(laps) {
				next = laps[i+1].FirstChunk
			}
			if lap.FirstChunk >= next || lap.NextChunk == nil || *lap.NextChunk != next {
				return invalid("Orden de vueltas")
			}
		}
		return nil
	})
	return laps, err
}

// older antepone las vueltas que el resumen del ayudante deja fuera y conserva
// como mucho las maxOpenLaps últimas.
func (r *Reader) older(summary *Summary, deadline time.Time, alive func() *module.Error) *module.Error {
	if summary.Total <= uint64(len(summary.Laps)) || len(summary.Laps) == 0 {
		return nil
	}
	laps, err := r.stored(summary, deadline)
	if err != nil {
		return hostError(err)
	}
	if laps != nil {
		summary.Laps = append(laps, summary.Laps...)
		return nil
	}
	return r.resummarize(summary, deadline, alive)
}

// resummarize es older releyendo todos los bloques: minutos en 24 h.
func (r *Reader) resummarize(summary *Summary, deadline time.Time, alive func() *module.Error) *module.Error {
	first := summary.Laps[0].FirstChunk
	var z summarizer
	var stopped *module.Error
	err := r.stable(deadline, func() error {
		for after := uint64(0); ; {
			if stopped = alive(); stopped != nil {
				return nil
			}
			chunks, err := r.chunks(after, pageChunks, deadline)
			if err != nil || len(chunks) == 0 {
				return err
			}
			for i := range chunks {
				if chunks[i].index >= first {
					return nil
				}
				z.consume(&chunks[i])
				after = chunks[i].index
			}
			// Sin recortar, una base de semanas no tendría tope de memoria.
			if extra := len(z.laps) - maxOpenLaps; extra > 0 {
				z.laps = z.laps[:copy(z.laps, z.laps[extra:])]
			}
		}
	})
	if err != nil {
		return hostError(err)
	}
	if stopped != nil {
		return stopped
	}
	if n := len(z.laps); n > 0 {
		if z.open {
			z.laps[n-1].Gap = true
		}
		z.laps[n-1].NextChunk = &first
	}
	laps := append(z.laps, summary.Laps...)
	summary.Laps = laps[max(len(laps)-maxOpenLaps, 0):]
	return nil
}
