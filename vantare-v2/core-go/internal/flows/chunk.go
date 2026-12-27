// Bloque de series v1 en el cable (contrato de `ipc/series` de Rust): JSON
// compacto, sin mapas ni reloj de pared. Lo guarda el proceso de storage.

package flows

import (
	"math"
	"slices"
	"strconv"

	"vantare/core/internal/domain"
	"vantare/core/internal/jsonx"
)

const (
	MaxChunkBytes   = 32 * 1024
	MaxChunkSamples = 64
)

// LapSample es una muestra observada del jugador.
type LapSample struct {
	Sequence  uint64
	DistanceM domain.Quality[float64]
	ElapsedS  domain.Quality[float64]
	SpeedMps  domain.Quality[float64]
	Throttle  domain.Quality[float64]
	Brake     domain.Quality[float64]
}

// LapBlock son solo las muestras observadas: nunca interpola ni promete una
// vuelta entera.
type LapBlock struct {
	Epoch   uint64
	Session domain.SessionID
	Car     domain.CarID
	// Lap es el contador de vueltas completadas al abrir la vuelta.
	Lap      uint32
	SealedAt uint64 // 0 = abierta
	// Gap: datos ausentes u obsoletos, retroceso o saturación en el bloque.
	Gap     bool
	Samples []LapSample
}

// SeriesChunk es una porción de vuelta a partir de Offset. Index cuenta los
// intentos, incluidos los perdidos; no es un ACK durable.
type SeriesChunk struct {
	Index      uint64
	LostBefore uint64
	Offset     uint64
	Block      LapBlock
}

var errChunk = invalidData("bloque de series inválido")

func validSignal(q domain.Quality[float64], limit float64) bool {
	return q.Level == domain.QualityUnavailable || (q.Value >= 0 && q.Value <= limit)
}

func regressed(previous, next domain.Quality[float64]) bool {
	return previous.Level == domain.QualityReliable && next.Level == domain.QualityReliable && next.Value < previous.Value
}

func (c *SeriesChunk) validate() error {
	b := &c.Block
	if c.Index == 0 || c.LostBefore >= c.Index || b.Epoch == 0 || len(b.Samples) > MaxChunkSamples ||
		c.Offset > math.MaxUint64-uint64(len(b.Samples)) {
		return errChunk
	}
	for i := range b.Samples {
		s := &b.Samples[i]
		if s.Sequence == 0 || (b.SealedAt != 0 && b.SealedAt <= s.Sequence) ||
			!validSignal(s.DistanceM, math.MaxFloat64) || !validSignal(s.ElapsedS, math.MaxFloat64) ||
			!validSignal(s.SpeedMps, math.MaxFloat64) || !validSignal(s.Throttle, 1) || !validSignal(s.Brake, 1) {
			return errChunk
		}
		if i > 0 {
			p := &b.Samples[i-1]
			if s.Sequence <= p.Sequence || regressed(p.ElapsedS, s.ElapsedS) || regressed(p.DistanceM, s.DistanceM) {
				return errChunk
			}
		}
	}
	return nil
}

func appendSignal(dst []byte, q domain.Quality[float64]) []byte {
	if q.Level == domain.QualityUnavailable {
		return append(dst, ",[0,null]"...)
	}
	dst = strconv.AppendUint(append(dst, ",["...), uint64(q.Level), 10)
	return append(jsonx.AppendFloat(append(dst, ','), q.Value, 64), ']')
}

// Bytes es el chunk validado tal como viaja a storage.
func (c *SeriesChunk) Bytes() ([]byte, error) {
	return c.appendBytes(nil)
}

func (c *SeriesChunk) appendBytes(dst []byte) ([]byte, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	number := func(dst []byte, n uint64) []byte { return strconv.AppendUint(append(dst, ','), n, 10) }
	b := &c.Block
	start := len(dst)
	dst = slices.Grow(dst, 128+len(b.Samples)*128)
	dst = append(dst, `["vantare.series-chunk.v1"`...)
	dst = number(number(number(dst, c.Index), c.LostBefore), c.Offset)
	dst = append(dst, `,["vantare.player-lap.v1"`...)
	dst = number(number(number(number(dst, b.Epoch), uint64(b.Session)), uint64(b.Car)), uint64(b.Lap))
	if b.SealedAt == 0 {
		dst = append(dst, ",null"...)
	} else {
		dst = number(dst, b.SealedAt)
	}
	dst = append(strconv.AppendBool(append(dst, ','), b.Gap), ",["...)
	for i := range b.Samples {
		s := &b.Samples[i]
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = strconv.AppendUint(append(dst, '['), s.Sequence, 10)
		for _, q := range [...]domain.Quality[float64]{s.DistanceM, s.ElapsedS, s.SpeedMps, s.Throttle, s.Brake} {
			dst = appendSignal(dst, q)
		}
		dst = append(dst, ']')
	}
	dst = append(dst, "]]]"...)
	if len(dst)-start > MaxChunkBytes {
		return nil, errChunk
	}
	return dst, nil
}
