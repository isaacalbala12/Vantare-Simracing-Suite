package analysis

import (
	"cmp"
	"encoding/json"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
)

func sample(distance, elapsed float64) *Sample {
	speed, zero := 50.0, 0.0
	return &Sample{Distance: &distance, Elapsed: &elapsed, Speed: &speed, Throttle: &zero}
}

func lap() Lap { return Lap{Epoch: 1, Session: 3, Car: 7, Lap: 5, FirstChunk: 1, Sealed: true} }

func pairs(points []point) (out [][2]float64) {
	for _, p := range points {
		out = append(out, [2]float64{p.distance, p.value})
	}
	return out
}

func series(v ...float64) (out []*Sample) {
	for i := 0; i < len(v); i += 2 {
		out = append(out, sample(v[i], v[i+1]))
	}
	return out
}

// Vectores de projection_tests.rs.
func TestDeltaVectors(t *testing.T) {
	b := series(0, 0, 10, 1, 20, 2, 30, 3, 40, 4)
	for name, c := range map[string]struct {
		a, b []*Sample
		want [][2]float64
	}{
		"A retrocede": {series(0, 0, 10, 20, 20, 40, 30, 60, 40, 80, 15, 30, 25, 50, 35, 70), b,
			[][2]float64{{0, 0}, {10, 19}, {20, 38}, {30, 57}, {40, 76}, {15, 28.5}, {25, 47.5}, {35, 66.5}}},
		"B se reinicia": {series(0, 0, 10, 20, 20, 40, 30, 60, 40, 80), append(slices.Clone(b), series(0, 10, 10, 11)...),
			[][2]float64{{0, 0}, {10, 19}, {20, 38}, {30, 57}, {40, 76}}},
		"sin extrapolar":   {series(-5, -0.5, 50, 6, 100, 11, 105, 12), series(0, 0, 100, 10), [][2]float64{{50, 1}, {100, 1}}},
		"primero repetido": {series(50, 20), series(50, 10, 50, 10.5, 60, 11.5), [][2]float64{{50, 9.5}}},
		"sin posterior":    {series(50, 20), series(50, 10, 50, 10.5), nil},
		"B de un punto":    {series(0, 0, 10, 1), series(0, 0), nil},
		"A de un punto":    {series(0, 0), series(0, 0, 10, 1), [][2]float64{{0, 0}}},
		"vacías":           {nil, nil, nil},
	} {
		if got := pairs(delta(c.a, c.b)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, se esperaba %v", name, got, c.want)
		}
	}
}

// naive es el oráculo O(n·m) de la semántica documentada.
func naive(a, b []*Sample) (out [][2]float64) {
	ref := channel(b, elapsedOf)
	var runs [][2]int
	for i, p := range ref {
		if n := len(runs); n > 0 && p.distance >= ref[runs[n-1][1]].distance {
			runs[n-1][1] = i
		} else {
			runs = append(runs, [2]int{i, i})
		}
	}
	slices.SortStableFunc(runs, func(x, y [2]int) int { return cmp.Compare(ref[x[0]].distance, ref[y[0]].distance) })
	for _, p := range channel(a, elapsedOf) {
		for _, run := range runs {
			if ref[run[0]].distance > p.distance || p.distance > ref[run[1]].distance {
				continue
			}
			for i := run[1] - 1; i >= run[0]; i-- {
				if l, r := ref[i], ref[i+1]; l.distance <= p.distance {
					if l.segment == r.segment && r.distance > l.distance && p.distance <= r.distance {
						f := (p.distance - l.distance) / (r.distance - l.distance)
						out = append(out, [2]float64{p.distance, p.value - (l.value + float64(f*(r.value-l.value)))})
					}
					break
				}
			}
			break
		}
	}
	return out
}

func TestDeltaMatchesNaive(t *testing.T) {
	r := rand.New(rand.NewPCG(0x5EED, 2543))
	generate := func(steps int, distance, step, jump float64) (out []*Sample) {
		elapsed := 0.0
		for range steps {
			out = append(out, sample(distance, elapsed))
			switch roll := r.Float64(); {
			case roll < 0.25:
			case roll < 0.8:
				distance += step * (1 + r.Float64())
			default:
				distance -= jump * r.Float64()
			}
			elapsed += 0.2 + r.Float64()
		}
		return out
	}
	for i := range 240 {
		b, a := generate(1+i%18, 0, 2.5, 40), generate(1+i%23, -5, 3.5, 30)
		if got, want := pairs(delta(a, b)), naive(a, b); !reflect.DeepEqual(got, want) {
			t.Fatalf("caso %d: %v / %v", i, got, want)
		}
	}
}

func TestProject(t *testing.T) {
	a := series(0, 0, 50, 6, 100, 12, 200, 24)
	l := lap()
	c, err := project(&l, &l, a, series(0, 0, 100, 10))
	if err != nil {
		t.Fatal(err)
	}
	var values []json.Number
	for _, p := range *c.Delta {
		values = append(values, p.Value)
	}
	if !reflect.DeepEqual(values, []json.Number{"0.0", "1.0", "2.0"}) || c.Speed.A[0].Value != "180.0" || len(c.Brake.A) != 0 ||
		c.DistanceRange != [2]json.Number{"0.0", "200.0"} {
		t.Fatalf("%+v", c)
	}
	for name, change := range map[string]func(*Lap){
		"época": func(l *Lap) { l.Epoch++ }, "sesión": func(l *Lap) { l.Session++ }, "coche": func(l *Lap) { l.Car++ },
	} {
		other := lap()
		change(&other)
		if _, err := project(&l, &other, a, a); err != error(errIncomparable) {
			t.Errorf("%s: %v", name, err)
		}
	}
	gap := lap()
	gap.Gap = true
	short := series(0, 0, 100, 10)
	noElapsed := series(0, 0, 50, 5, 100, 10)
	noElapsed[1].Elapsed = nil
	for name, c := range map[string]struct {
		a, b   Lap
		sa, sb []*Sample
		want   DeltaUnavailable
	}{
		"sin rango común": {l, l, short, series(200, 20, 300, 30), NoCommonRange},
		"hueco en B":      {l, gap, short, short, GapInB},
		"hueco en A":      {gap, gap, short, short, GapInA},
		"foto perdida":    {l, l, []*Sample{sample(0, 0), nil, sample(30, 3)}, short, GapInA},
		"sin tiempo":      {l, l, series(0, 0, 50, 6, 100, 12), noElapsed, NoCommonRange},
	} {
		out, err := project(&c.a, &c.b, c.sa, c.sb)
		if err != nil || out.Delta != nil || out.DeltaUnavailable == nil || *out.DeltaUnavailable != c.want {
			t.Errorf("%s: %v %+v", name, err, out)
		}
	}
	if _, err := project(&l, &l, nil, a); err != error(errIncomparable) {
		t.Errorf("vacía: %v", err)
	}
}

func TestGaps(t *testing.T) {
	s := func(v ...float64) (out []*Sample) {
		for _, d := range v {
			if math.IsNaN(d) {
				out = append(out, nil)
			} else {
				out = append(out, sample(d, d))
			}
		}
		return out
	}
	n := math.NaN()
	for name, c := range map[string]struct {
		in   []*Sample
		want []Range
	}{
		"contiguos":  {s(0, n, 10, n, 20, n), []Range{{"0.0", "20.0"}}},
		"disjuntos":  {s(0, n, 20, 10, n, 30, 40, n, 50), []Range{{"0.0", "30.0"}, {"40.0", "50.0"}}},
		"sin huecos": {s(0, 1), []Range{}},
	} {
		if got := gaps(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestThinAndLimits(t *testing.T) {
	a := make([]*Sample, 60_000)
	for i := range a {
		a[i] = sample(float64(i), float64(i)/100)
	}
	a[30_000] = nil
	l := lap()
	c, err := project(&l, &l, a, a)
	if err != nil {
		t.Fatal(err)
	}
	s := c.Speed.A
	if len(s) != MaxPoints || s[0].Distance != "0.0" || s[len(s)-1].Distance != "59999.0" || s[0].Segment == s[len(s)-1].Segment {
		t.Fatal("adelgazado")
	}
	full := make([]*Sample, MaxSamples)
	for i := range full {
		full[i] = sample(0, 0)
	}
	if _, err := project(&l, &l, full, full); err != nil {
		t.Fatal(err)
	}
	full = append(full, nil)
	if _, err := project(&l, &l, full, full); err != error(errTooLarge) {
		t.Fatal(err)
	}
}

func TestSectorsAndApproximateTime(t *testing.T) {
	ms := func(v uint32) *uint32 { return &v }
	for name, c := range map[string]struct {
		lap     *uint32
		sectors []uint32
		ok      bool
	}{
		"exactos":    {ms(90125), []uint32{31000, 30000, 29125}, true},
		"redondeo 2": {ms(90127), []uint32{31000, 30000, 29125}, true},
		"redondeo 3": {ms(90128), []uint32{31000, 30000, 29125}, false},
		"dos":        {ms(90125), []uint32{60000, 30125}, false},
		"cuatro":     {ms(4), []uint32{1, 1, 1, 1}, false},
		"cero":       {ms(90125), []uint32{60000, 30125, 0}, false},
		"sin tiempo": {nil, []uint32{1, 1, 1}, false},
		"enormes":    {ms(math.MaxUint32), []uint32{math.MaxUint32, math.MaxUint32, math.MaxUint32}, false},
	} {
		if got := validSectors(c.lap, &c.sectors); (got != nil) != c.ok {
			t.Errorf("%s: %v", name, got)
		}
	}
	first, last := 0.25, 90.5
	l := lap()
	l.FirstElapsedS, l.LastElapsedS = &first, &last
	if v := approxMs(&l); v == nil || *v != 90500 {
		t.Fatal(v)
	}
	first = 0.26
	if approxMs(&l) != nil {
		t.Fatal("empezó lejos de meta")
	}
}
