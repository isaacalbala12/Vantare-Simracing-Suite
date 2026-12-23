// El ayudante resume solo las 256 últimas vueltas. Las anteriores se resumen
// aquí leyendo sus bloques, con las mismas reglas que él (ipc/series/analysis.rs).

package analysis

import (
	"encoding/json"
	"math"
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

func (c *rawChunk) UnmarshalJSON(data []byte) error {
	var outer, block []json.RawMessage
	var rows [][]json.RawMessage
	var tag, blockTag string
	var sealed *uint64
	if json.Unmarshal(data, &outer) != nil || !scan(outer, 0, &tag, &c.index, &c.lostBefore, &c.offset) ||
		len(outer) != 5 || tag != "vantare.series-chunk.v1" || json.Unmarshal(outer[4], &block) != nil ||
		len(block) != 8 || !scan(block, 0, &blockTag, &c.epoch, &c.session, &c.car, &c.lap) ||
		blockTag != "vantare.player-lap.v1" || json.Unmarshal(block[5], &sealed) != nil ||
		!scan(block, 6, &c.gap, &rows) || len(rows) > maxChunkSamples {
		return invalid("Bloque inválido")
	}
	if sealed != nil {
		c.sealedAt = *sealed
	}
	c.samples = make([]rawSample, len(rows))
	for i, row := range rows {
		s := &c.samples[i]
		if len(row) != 6 || json.Unmarshal(row[0], &s.sequence) != nil {
			return invalid("Foto inválida")
		}
		for j, q := range []*domain.Quality[float64]{&s.distance, &s.elapsed, &s.speed, &s.throttle, &s.brake} {
			var pair []*float64
			if json.Unmarshal(row[j+1], &pair) != nil || len(pair) != 2 || pair[0] == nil {
				return invalid("Canal inválido")
			}
			q.Level = domain.QualityLevel(*pair[0])
			if pair[1] != nil {
				q.Value = *pair[1]
			}
		}
	}
	return nil
}

// chunks da hasta limit bloques en bruto a partir de after.
func (r *Reader) chunks(after uint64, limit int, deadline time.Time) ([]rawChunk, error) {
	fields, err := r.request(deadline, "page", after, limit)
	if err != nil || text(fields, 0) == "unsupported" {
		return nil, err
	}
	var out []rawChunk
	if text(fields, 0) != "page" || !scan(fields, 1, &out) || len(out) > limit {
		return nil, invalid("Página de bloques inválida")
	}
	for i := range out {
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

// older antepone las vueltas que el resumen del ayudante deja fuera y conserva
// como mucho las maxOpenLaps últimas.
func (r *Reader) older(summary *Summary, deadline time.Time, alive func() *module.Error) *module.Error {
	if summary.Total <= uint64(len(summary.Laps)) || len(summary.Laps) == 0 {
		return nil
	}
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
