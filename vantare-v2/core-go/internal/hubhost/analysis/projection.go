package analysis

import (
	"cmp"
	"encoding/json"
	"math"
	"slices"
	"sort"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/jsonx"
)

// Topes de la comparación.
const (
	MaxPoints  = 1024
	MaxSamples = 100_000
)

// number escribe un f64 como serde_json::Number; al leer conserva el texto.
func number(v float64) json.Number { return json.Number(jsonx.AppendFloat(nil, v, 64)) }

// Point es un punto de una serie.
type Point struct {
	Distance json.Number  `json:"distance"`
	Elapsed  *json.Number `json:"elapsed" strict:"required"`
	Value    json.Number  `json:"value"`
	Segment  uint64       `json:"segment"`
}

// Series son las dos vueltas de un canal.
type Series struct {
	A []Point `json:"a"`
	B []Point `json:"b"`
}

// Range es un tramo de distancia sin datos.
type Range struct {
	From json.Number `json:"from"`
	To   json.Number `json:"to"`
}

// Gaps son los huecos de grabación de cada vuelta.
type Gaps struct {
	A []Range `json:"a"`
	B []Range `json:"b"`
}

// DeltaUnavailable dice por qué no hay delta.
type DeltaUnavailable string

// Motivos.
const (
	GapInA        DeltaUnavailable = "gapInA"
	GapInB        DeltaUnavailable = "gapInB"
	NoCommonRange DeltaUnavailable = "noCommonRange"
)

// Compare es la respuesta de analysis.compare.
type Compare struct {
	DistanceRange    [2]json.Number    `json:"distanceRange"`
	Speed            Series            `json:"speed"`
	Throttle         Series            `json:"throttle"`
	Brake            Series            `json:"brake"`
	Delta            *[]Point          `json:"delta" strict:"required"`
	DeltaUnavailable *DeltaUnavailable `json:"deltaUnavailable,omitempty"`
	Gaps             Gaps              `json:"gaps"`
}

var (
	errIncomparable = &module.Error{Kind: "analysisIncomparable"}
	errTooLarge     = &module.Error{Kind: "analysisTooLarge"}
)

type point struct {
	distance, value float64
	elapsed         *float64
	segment         uint64
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// Un salto es avanzar más de lo que se puede correr entre dos posiciones; sin
// tiempos que comparar, jumpM.
const (
	maxSpeedMps = 100.0
	jumpMarginM = 100.0
	jumpM       = 500.0
)

// track da un punto por foto válida. El segmento cambia solo donde la traza se
// corta de verdad: un hueco, un retroceso o un salto. Repetir posición no lo es:
// el simulador la publica más despacio de lo que se graba.
func track(samples []*Sample, value func(*Sample) *float64) []point {
	points := make([]point, 0, len(samples))
	var segment uint64
	var last point // primera foto de la posición vigente
	broken := true
	for _, s := range samples {
		if s == nil || s.Distance == nil || value(s) == nil || !finite(*s.Distance) || !finite(*value(s)) {
			broken = true
			continue
		}
		p := point{distance: *s.Distance, value: *value(s)}
		if s.Elapsed != nil && finite(*s.Elapsed) {
			p.elapsed = s.Elapsed
		}
		if !broken {
			limit := jumpM
			if p.elapsed != nil && last.elapsed != nil {
				limit = jumpMarginM + maxSpeedMps*(*p.elapsed-*last.elapsed)
			}
			step := p.distance - last.distance
			broken = step < 0 || step > limit
		}
		if broken && len(points) > 0 {
			segment++
		}
		p.segment = segment
		if broken || p.distance != last.distance {
			last = p
		}
		broken = false
		points = append(points, p)
	}
	return points
}

// repeated es el final de las fotos que repiten la posición de points[i].
func repeated(points []point, i int) int {
	j := i + 1
	for j < len(points) && points[j].segment == points[i].segment && points[j].distance == points[i].distance {
		j++
	}
	return j
}

// channel reparte las fotos que repiten posición hasta la siguiente del mismo
// tramo. Sin siguiente no hay hacia dónde: quedan en un solo punto.
func channel(samples []*Sample, value func(*Sample) *float64) []point {
	points := track(samples, value)
	out := points[:0]
	for i := 0; i < len(points); {
		j := repeated(points, i)
		if j < len(points) && points[j].segment == points[i].segment {
			from, step := points[i].distance, (points[j].distance-points[i].distance)/float64(j-i)
			for k := i; k < j; k++ {
				p := points[k]
				p.distance = from + float64(step*float64(k-i))
				out = append(out, p)
			}
		} else {
			out = append(out, points[i])
		}
		i = j
	}
	return out
}

func elapsedOf(s *Sample) *float64 { return s.Elapsed }

// delta es A − B a igual distancia, interpolando solo entre tiempos fiables
// contiguos de B. B se parte en tramos donde la distancia no baja; cada punto de
// A usa el tramo de menor distancia inicial que lo cubre (una salida de boxes a
// 300 m pierde contra la vuelta completa que empieza en 0) y no prueba otro.
func delta(a, b []*Sample) []point {
	ref := track(b, elapsedOf)
	type pass struct{ start, end int }
	var passes []pass
	for i, p := range ref {
		if n := len(passes); n > 0 && p.distance >= ref[passes[n-1].end].distance {
			passes[n-1].end = i
		} else {
			passes = append(passes, pass{i, i})
		}
	}
	slices.SortStableFunc(passes, func(x, y pass) int {
		return cmp.Or(cmp.Compare(ref[x.start].distance, ref[y.start].distance), cmp.Compare(x.start, y.start))
	})
	reach := make([]float64, len(passes))
	furthest := math.Inf(-1)
	for i, p := range passes {
		furthest = max(furthest, ref[p.end].distance)
		reach[i] = furthest
	}
	var result []point
	for _, p := range track(a, elapsedOf) {
		position := sort.SearchFloat64s(reach, p.distance)
		if position >= len(passes) || ref[passes[position].start].distance > p.distance {
			continue
		}
		run := ref[passes[position].start : passes[position].end+1]
		if len(run) < 2 {
			continue
		}
		after := sort.Search(len(run), func(i int) bool { return run[i].distance > p.distance })
		index := min(max(after-1, 0), len(run)-2)
		left, right := run[index], run[index+1]
		if left.segment != right.segment || right.distance <= left.distance ||
			p.distance < left.distance || p.distance > right.distance {
			continue
		}
		fraction := (p.distance - left.distance) / (right.distance - left.distance)
		p.value -= left.value + float64(fraction*(right.value-left.value))
		p.segment = p.segment*(uint64(len(b))+1) + left.segment
		result = append(result, p)
	}
	return result
}

func thin(points []point) ([]Point, error) {
	count := min(len(points), MaxPoints)
	out := make([]Point, count)
	for i := range out {
		at := i
		if len(points) > MaxPoints {
			at = i * (len(points) - 1) / (MaxPoints - 1)
		}
		p := points[at]
		if !finite(p.value) {
			return nil, errIncomparable
		}
		out[i] = Point{Distance: number(p.distance), Value: number(p.value), Segment: p.segment}
		if p.elapsed != nil {
			elapsed := number(*p.elapsed)
			out[i].Elapsed = &elapsed
		}
	}
	return out, nil
}

// gaps: solo las entradas nil son huecos de grabación; una foto sin distancia
// parte la serie, pero no es un hueco.
func gaps(samples []*Sample) []Range {
	var ranges [][2]float64
	var previous *float64
	broken := false
	for _, s := range samples {
		if s == nil {
			broken = true
			continue
		}
		if s.Distance == nil || !finite(*s.Distance) {
			continue
		}
		d := *s.Distance
		if broken {
			from := d
			if previous != nil {
				from = *previous
			}
			ranges = append(ranges, [2]float64{min(from, d), max(from, d)})
		}
		broken = false
		previous = s.Distance
	}
	if broken && previous != nil {
		ranges = append(ranges, [2]float64{*previous, *previous})
	}
	slices.SortStableFunc(ranges, func(a, b [2]float64) int { return cmp.Compare(a[0], b[0]) })
	var merged [][2]float64
	for _, r := range ranges {
		if n := len(merged); n > 0 && r[0] <= merged[n-1][1] {
			merged[n-1][1] = max(merged[n-1][1], r[1])
		} else {
			merged = append(merged, r)
		}
	}
	out := make([]Range, len(merged))
	for i, r := range merged {
		out[i] = Range{number(r[0]), number(r[1])}
	}
	return out
}

func project(a, b *Lap, sa, sb []*Sample) (*Compare, *module.Error) {
	if len(sa) > MaxSamples || len(sb) > MaxSamples {
		return nil, errTooLarge
	}
	present := func(s *Sample) bool { return s != nil }
	absent := func(s *Sample) bool { return s == nil }
	if a.Epoch != b.Epoch || a.Session != b.Session || a.Car != b.Car ||
		!slices.ContainsFunc(sa, present) || !slices.ContainsFunc(sb, present) {
		return nil, errIncomparable
	}
	low, high := math.Inf(1), math.Inf(-1)
	for _, samples := range [][]*Sample{sa, sb} {
		for _, s := range samples {
			if s != nil && s.Distance != nil && finite(*s.Distance) {
				low, high = min(low, *s.Distance), max(high, *s.Distance)
			}
		}
	}
	if low > high {
		return nil, errIncomparable
	}
	var reason DeltaUnavailable
	if a.Gap || slices.ContainsFunc(sa, absent) {
		reason = GapInA
	} else if b.Gap || slices.ContainsFunc(sb, absent) {
		reason = GapInB
	}
	out := &Compare{DistanceRange: [2]json.Number{number(low), number(high)}, Gaps: Gaps{gaps(sa), gaps(sb)}}
	if reason == "" {
		points, err := thin(delta(sa, sb))
		if err != nil {
			return nil, errIncomparable
		}
		if len(points) == 0 {
			reason = NoCommonRange
		} else {
			out.Delta = &points
		}
	}
	if reason != "" {
		out.DeltaUnavailable = &reason
	}
	scaled := func(field func(*Sample) *float64, factor float64) func(*Sample) *float64 {
		return func(s *Sample) *float64 {
			if v := field(s); v != nil {
				scaled := *v * factor
				return &scaled
			}
			return nil
		}
	}
	for _, series := range []struct {
		out   *Series
		value func(*Sample) *float64
	}{
		{&out.Speed, scaled(func(s *Sample) *float64 { return s.Speed }, 3.6)},
		{&out.Throttle, scaled(func(s *Sample) *float64 { return s.Throttle }, 100)},
		{&out.Brake, scaled(func(s *Sample) *float64 { return s.Brake }, 100)},
	} {
		var err error
		if series.out.A, err = thin(channel(sa, series.value)); err != nil {
			return nil, errIncomparable
		}
		if series.out.B, err = thin(channel(sb, series.value)); err != nil {
			return nil, errIncomparable
		}
	}
	return out, nil
}
