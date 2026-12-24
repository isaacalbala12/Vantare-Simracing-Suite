package strategy

// Los límites por parada contra el propio recálculo y contra fuerza bruta.

import (
	"context"
	"math"
	"reflect"
	"testing"
)

type boundsRace struct {
	input    Input
	edited   EditedPlan
	fixed    []FixedStop
	fuel, ve *tank
}

// boundsCase: carrera pequeña con calendario y cosas fijadas al azar; false si
// lo sorteado no es una entrada escalar válida.
func boundsCase(t testing.TB, r *rng) (boundsRace, bool) {
	var c boundsRace
	laps := uint32(6 + r.below(9))
	input := baseBounds(t)
	input.RaceLaps = laps
	reserve := func(template any) any {
		value := object(deepCopy(template))
		object(value["laps"])["value"] = F64(pick(r, 0.0, 0.0, 0.5, 0.8, 1.2))
		return value
	}
	capacity, perLap, step := pick(r, 8.0, 10.0, 10.5, 12.0, 20.0), pick(r, 1.0, 1.5, 2.0, 2.5, 3.0), pick(r, 0.5, 1.0, 2.0, 4.0)
	input.FuelReserve = reserve(input.FuelReserve)
	input.FuelCapacityLiters, input.FuelPerLapLiters = ManualScalar(capacity), ManualScalar(perLap)
	input.Discretization.FuelLiters = F64(step)
	c.fuel = &tank{capacity: micro(capacity), perLap: micro(perLap), step: micro(step)}
	if r.below(2) == 0 {
		perLap, step := pick(r, 12.5, 20.0, 33.0), pick(r, 10.0, 25.0)
		input.VirtualEnergyReserve = reserve(input.VirtualEnergyReserve)
		input.VECapacityPercent, input.VEPerLapPercent = ManualScalar(100), ManualScalar(perLap)
		input.Discretization.VEPercent = F64(step)
		c.ve = &tank{capacity: micro(100), perLap: micro(perLap), step: micro(step)}
	} else {
		input.VECapacityPercent, input.VEPerLapPercent = ManualScalar(0), ManualScalar(0)
		input.VirtualEnergyReserve = nil
	}
	input.TyreLifeLaps = ManualScalar(pick(r, 0.0, 0.0, 0.0, 5.0, 8.0))
	input.Budget.MaxCandidates = pick(r, 50, 1_000_000)
	if input.Validate() != nil || RunsExtendedSearch(&input) {
		return c, false
	}
	var stints []uint32
	if r.below(3) == 0 {
		stops := map[uint32]bool{}
		for range 1 + r.below(3) {
			stops[uint32(1+r.below(uint64(laps)-1))] = true
		}
		last := uint32(0)
		for lap := uint32(1); lap < laps; lap++ {
			if stops[lap] {
				stints = append(stints, lap-last)
				last = lap
			}
		}
		stints = append(stints, laps-last)
	} else {
		reach := uint64(c.fuel.capacity / c.fuel.perLap)
		if c.ve != nil {
			reach = min(reach, uint64(c.ve.capacity/c.ve.perLap))
		}
		for left := uint64(laps); left > 0; {
			n := 1 + r.below(min(reach, left))
			stints = append(stints, uint32(n))
			left -= n
		}
		if len(stints) < 2 || len(stints) > 5 {
			return c, false
		}
	}
	some := func(t *tank) *F64 {
		if t == nil || r.below(3) != 0 {
			return nil
		}
		return f64p(plain(int64(r.below(uint64(t.capacity/t.step)+1)) * t.step))
	}
	for range len(stints) - 1 {
		c.fixed = append(c.fixed, FixedStop{FuelLiters: some(c.fuel), VEPercent: some(c.ve)})
	}
	c.input, c.edited = input, editedSchedule(stints...)
	return c, true
}

func feasibleWith(t testing.TB, input *Input, edited EditedPlan, fixed []FixedStop) (bool, *int) {
	t.Helper()
	r := recalculate(t, input, edited, fixed...)
	return r.Outcome.Result.Feasible, r.UnreachableStop
}

func boundsOf(t testing.TB, input *Input, edited EditedPlan, fixed []FixedStop) []StopBounds {
	t.Helper()
	b, err := FixedStopBounds(input, &edited, fixed)
	if err != nil || b == nil {
		t.Fatal("límites", err)
	}
	return b
}

// kinds recorre combustible y energía.
func (c *boundsRace) kinds() []struct {
	tank *tank
	of   func(StopBounds) ResourceBounds
	fix  func(*FixedStop) **F64
} {
	type kind = struct {
		tank *tank
		of   func(StopBounds) ResourceBounds
		fix  func(*FixedStop) **F64
	}
	out := []kind{{c.fuel, func(b StopBounds) ResourceBounds { return b.Fuel }, func(f *FixedStop) **F64 { return &f.FuelLiters }}}
	if c.ve != nil {
		out = append(out, kind{c.ve, func(b StopBounds) ResourceBounds { return b.VE }, func(f *FixedStop) **F64 { return &f.VEPercent }})
	}
	return out
}

func contains(r *AmountRange, v float64) bool {
	return r != nil && micro(r.Min) <= micro(v) && micro(v) <= micro(r.Max)
}

func clone(fixed []FixedStop) []FixedStop { return append([]FixedStop(nil), fixed...) }

// Ni los límites niegan algo que el recálculo acepta, ni prometen lo que niega.
func TestBoundsAgreeWithRecalculation(t *testing.T) {
	t.Parallel()
	r := &rng{0xE5F_2709}
	races, inside, outside, empty, blocked := 0, 0, 0, 0, 0
	for races < 220 {
		c, ok := boundsCase(t, r)
		if !ok {
			continue
		}
		races++
		found := boundsOf(t, &c.input, c.edited, c.fixed)
		for _, k := range c.kinds() {
			cleared := clone(c.fixed)
			for i := range cleared {
				*k.fix(&cleared[i]) = nil
			}
			restAllows, _ := feasibleWith(t, &c.input, c.edited, cleared)
			if !restAllows {
				blocked++
			}
			for stop := range c.fixed {
				service := k.of(found[stop]).Service
				if service == nil {
					empty++
				}
				for n := int64(0); n <= k.tank.capacity/k.tank.step; n++ {
					v := plain(n * k.tank.step)
					tried := clone(c.fixed)
					*k.fix(&tried[stop]) = f64p(v)
					real, _ := feasibleWith(t, &c.input, c.edited, tried)
					said := contains(service, v)
					if (real && !said) || (said && restAllows && !real) || (!restAllows && real) {
						t.Fatalf("parada %d cantidad %v: límites %v, real %v, tramos %v", stop, v, service, real, c.edited.Stints)
					}
					if said {
						inside++
					} else {
						outside++
					}
				}
			}
		}
	}
	if inside < 1_000 || outside < 3_000 || empty < 100 || blocked < 20 {
		t.Fatal("corpus pobre", inside, outside, empty, blocked)
	}
}

// Hay plan exactamente cuando el calendario lo tiene sin fijar nada y ninguna
// cantidad lleva aviso; los límites de una parada no dependen de lo fijado en ella.
func TestBoundsProblems(t *testing.T) {
	t.Parallel()
	r := &rng{0xE5F_0002}
	races, plans, refused := 0, 0, 0
	count := map[FixedProblemKind]int{}
	for races < 600 {
		c, ok := boundsCase(t, r)
		if !ok {
			continue
		}
		races++
		found := boundsOf(t, &c.input, c.edited, c.fixed)
		problems := 0
		for stop, b := range found {
			without := clone(c.fixed)
			without[stop] = FixedStop{}
			free := boundsOf(t, &c.input, c.edited, without)[stop]
			for _, k := range c.kinds() {
				got, alone := k.of(b), k.of(free)
				if !reflect.DeepEqual(got.Service, alone.Service) || !reflect.DeepEqual(got.Arrival, alone.Arrival) || alone.Problem != nil {
					t.Fatal("depende de lo fijado en la parada", stop)
				}
				want := FixedProblemKind("")
				if v := *k.fix(&c.fixed[stop]); v != nil {
					switch s := got.Service; {
					case s == nil:
						want = NoRange
					case micro(float64(*v)) < micro(s.Min):
						want = BelowMin
					case micro(float64(*v)) > micro(s.Max):
						want = AboveMax
					}
				}
				said := FixedProblemKind("")
				if got.Problem != nil {
					said = got.Problem.Kind
					count[said]++
					problems++
				}
				if said != want {
					t.Fatal(stop, said, want)
				}
			}
		}
		automatic, _ := feasibleWith(t, &c.input, c.edited, make([]FixedStop, len(c.fixed)))
		real, _ := feasibleWith(t, &c.input, c.edited, c.fixed)
		if real != (automatic && problems == 0) {
			t.Fatal("avisos", c.edited.Stints, problems, automatic, real)
		}
		if real {
			plans++
		} else {
			refused++
		}
	}
	if plans < 50 || refused < 50 || count[BelowMin] < 30 || count[AboveMax] < 30 || count[NoRange] < 30 {
		t.Fatal("corpus pobre", plans, refused, count)
	}
}

// farthest es la primera vuelta que no se completa en el mejor reparto de la
// rejilla; 0 si algún reparto completa todas.
func farthest(tk tank, stints []uint32, fixed []*int64) uint32 {
	const finishes = math.MaxUint32
	type key struct {
		stint int
		level int64
	}
	seen := map[key]uint32{}
	var from func(stint int, level int64) uint32
	from = func(stint int, level int64) uint32 {
		k := key{stint, level}
		if v, ok := seen[k]; ok {
			return v
		}
		done := uint32(0)
		for _, n := range stints[:stint] {
			done += n
		}
		after := level - int64(stints[stint])*tk.perLap
		var answer uint32
		switch {
		case after < 0:
			answer = done + uint32(level/tk.perLap) + 1
		case stint+1 == len(stints):
			answer = finishes
		default:
			most := (tk.capacity - after) / tk.step * tk.step
			if fixed[stint] == nil {
				for n := int64(0); n <= most/tk.step; n++ {
					answer = max(answer, from(stint+1, after+n*tk.step))
				}
			} else if *fixed[stint] <= most {
				answer = from(stint+1, after+*fixed[stint])
			}
		}
		seen[k] = answer
		return answer
	}
	if v := from(0, tk.capacity); v != finishes {
		return v
	}
	return 0
}

func TestFailingLapIsTheFarthestReachable(t *testing.T) {
	t.Parallel()
	r := &rng{0xE5F_0003}
	races, laps, reserve := 0, 0, 0
	for races < 6_000 {
		c, ok := boundsCase(t, r)
		if !ok {
			continue
		}
		races++
		found := boundsOf(t, &c.input, c.edited, c.fixed)
		for _, k := range c.kinds() {
			fixed := make([]*int64, len(c.fixed))
			for i := range c.fixed {
				if v := *k.fix(&c.fixed[i]); v != nil {
					n := micro(float64(*v))
					fixed[i] = &n
				}
			}
			for stop, b := range found {
				p := k.of(b).Problem
				if p == nil || p.Kind != BelowMin {
					continue
				}
				got := uint32(0)
				if p.FailLap != nil {
					got = *p.FailLap
					laps++
				} else {
					reserve++
				}
				if want := farthest(*k.tank, c.edited.Stints, fixed); got != want {
					t.Fatal("parada", stop, got, want, c.edited.Stints)
				}
			}
		}
	}
	if laps < 150 || reserve < 40 {
		t.Fatal("corpus pobre", laps, reserve)
	}
}

func TestFujiBounds(t *testing.T) {
	input := baseBounds(t)
	edited := *witness(-1, 0)
	found := boundsOf(t, &input, edited, nil)
	want := [][4]float64{
		{3.3048, 3.3048, 74, 78}, {0.4398, 4.4398, 73, 81}, {0.5748, 4.5748, 75, 81},
		{0.8796, 2.8796, 74, 81}, {0.0146, 5.0146, 41, 81},
	}
	if len(found) != len(want) {
		t.Fatal(len(found))
	}
	for i, b := range found {
		w := want[i]
		a := b.Fuel.Arrival
		if a == nil || math.Abs(a.Min-w[0]) > 1e-4 || math.Abs(a.Max-w[1]) > 1e-4 || b.Fuel.Service == nil ||
			*b.Fuel.Service != (AmountRange{w[2], w[3]}) || b.Fuel.Problem != nil || b.VE.Problem != nil {
			t.Error("parada", i+1, a, b.Fuel.Service)
		}
	}
	four := []FixedStop{{}, liters(73)}
	if ok, _ := feasibleWith(t, &input, edited, four); !ok || boundsOf(t, &input, edited, four)[1].Fuel.Problem != nil {
		t.Error("73 L")
	}
	five := []FixedStop{{}, liters(72)}
	b := boundsOf(t, &input, edited, five)
	if p := b[1].Fuel.Problem; p == nil || p.Kind != BelowMin || p.FailLap == nil || *p.FailLap != 127 {
		t.Error("72 L", p)
	}
	if b[0].Fuel.Service != nil || b[0].Fuel.Problem != nil {
		t.Error("parada 1")
	}
	if ok, stop := feasibleWith(t, &input, edited, five); ok || stop == nil || *stop != 1 {
		t.Error("culpable", stop)
	}
	much := []FixedStop{{}, liters(82)}
	if p := boundsOf(t, &input, edited, much)[1].Fuel.Problem; p == nil || p.Kind != AboveMax {
		t.Error("82 L", p)
	}
	// Energía en la última parada, valor a valor contra el recálculo.
	fixed := make([]FixedStop, 5)
	fixed[3].VEPercent = f64p(99)
	service := boundsOf(t, &input, edited, fixed)[4].VE.Service
	if service == nil {
		t.Fatal("sin energía admisible")
	}
	for percent := range 101 {
		tried := clone(fixed)
		tried[4].VEPercent = f64p(float64(percent))
		if ok, _ := feasibleWith(t, &input, edited, tried); ok != contains(service, float64(percent)) {
			t.Fatal(percent, service)
		}
	}
}

func TestBoundsEdges(t *testing.T) {
	fine := twelveLaps(t)
	fine.FuelCapacityLiters = ManualScalar(15)
	fine.Discretization.FuelLiters = 0.05
	if b, err := FixedStopBounds(&fine, &EditedPlan{Stints: []uint32{6, 6}, PitStopLaps: []uint32{6}}, nil); err != nil || b != nil {
		t.Error("pasos finos", err)
	}
	input := twelveLaps(t)
	b := boundsOf(t, &input, editedSchedule(6, 6), nil)
	zero := &AmountRange{}
	if !reflect.DeepEqual(b[0].VE.Arrival, zero) || !reflect.DeepEqual(b[0].VE.Service, zero) ||
		*b[0].Fuel.Arrival != (AmountRange{8, 8}) || *b[0].Fuel.Service != (AmountRange{4, 12}) {
		t.Error("recurso sin usar", b)
	}
	eight := twelveLaps(t)
	eight.RaceLaps = 8
	if len(boundsOf(t, &eight, editedSchedule(8), nil)) != 0 {
		t.Error("sin paradas")
	}
	long := twelveLaps(t)
	long.RaceLaps = 13
	b = boundsOf(t, &long, editedSchedule(1, 11, 1), nil)
	p := boundsOf(t, &long, editedSchedule(1, 11, 1), []FixedStop{{}, liters(2)})[1].Fuel.Problem
	if b[0].Fuel.Service != nil || b[0].Fuel.Arrival == nil || b[1].Fuel.Arrival != nil || p == nil || p.Kind != NoRange {
		t.Error("tramo imposible")
	}
	reserved := twelveLaps(t)
	reserved.FuelReserve = object(deepCopy(baseBounds(t).FuelReserve))
	object(get(reserved.FuelReserve, "laps"))["value"] = F64(1)
	if *boundsOf(t, &reserved, editedSchedule(6, 6), nil)[0].Fuel.Service != (AmountRange{6, 12}) {
		t.Error("reserva")
	}
	if p := boundsOf(t, &reserved, editedSchedule(6, 6), []FixedStop{liters(5)})[0].Fuel.Problem; p == nil || p.Kind != BelowMin || p.FailLap != nil {
		t.Error("5 L", p)
	}
	if p := boundsOf(t, &reserved, editedSchedule(6, 6), []FixedStop{liters(3)})[0].Fuel.Problem; p == nil || p.FailLap == nil || *p.FailLap != 12 {
		t.Error("3 L", p)
	}
	// El mejor caso pasa por otra parada fijada.
	for _, c := range []struct {
		first, second float64
		lap           uint32
	}{{0, 5, 0}, {0, 3, 12}} {
		found := boundsOf(t, &reserved, editedSchedule(4, 4, 4), []FixedStop{liters(c.first), liters(c.second)})
		for _, s := range found {
			p := s.Fuel.Problem
			if p == nil || p.Kind != BelowMin || (p.FailLap == nil) != (c.lap == 0) || (p.FailLap != nil && *p.FailLap != c.lap) {
				t.Error("por dos paradas", c, p)
			}
		}
	}
}

// Las negativas de límites y ruedas son las del recálculo, con el mismo texto.
func TestBoundsAndTyresRefuseLikeRecalculation(t *testing.T) {
	input := twelveLaps(t)
	input.TyreLifeLaps = ManualScalar(8)
	input.Discretization.FuelLiters = 2
	input.FuelCapacityLiters = ManualScalar(12)
	good := editedSchedule(4, 4, 4)
	rules := input
	one := 1
	rules.EventRules.MaxPitStops = &one
	empty := input
	empty.RaceLaps = 0
	reserve := func(change func(map[string]any), ve bool) Input {
		out := input
		value := object(deepCopy(baseBounds(t).FuelReserve))
		change(value)
		if ve {
			out.VirtualEnergyReserve = value
		} else {
			out.FuelReserve = value
		}
		return out
	}
	keep := FixedStop{ChangeTyres: boolp(false)}
	for name, c := range map[string]struct {
		input  Input
		edited EditedPlan
		fixed  []FixedStop
	}{
		"entrada":  {empty, good, nil},
		"suma":     {input, editedSchedule(4, 4, 5), nil},
		"vuelta":   {input, EditedPlan{[]uint32{4, 4, 4}, []uint32{4, 9}}, nil},
		"reglas":   {rules, good, nil},
		"fuera":    {input, good, []FixedStop{keep, keep, keep}},
		"rejilla":  {input, good, []FixedStop{liters(3)}},
		"depósito": {input, good, []FixedStop{keep, liters(14)}},
		"negativa": {input, good, []FixedStop{liters(-1)}},
		"nan":      {input, good, []FixedStop{liters(math.NaN())}},
		"tipo":     {reserve(func(v map[string]any) { v["kind"] = "bogus" }, false), good, []FixedStop{keep}},
		"reserva":  {reserve(func(v map[string]any) { object(v["laps"])["value"] = int64(-1) }, false), good, nil},
		"por ciento": {reserve(func(v map[string]any) {
			v["kind"], v["percent"] = "percent", map[string]any{"value": int64(150), "evidence": v["selection"]}
		}, true), good, []FixedStop{keep}},
		"origen": {reserve(func(v map[string]any) { object(get(v, "selection", "provenance"))["kind"] = "bogus" }, true), good, nil},
	} {
		_, want := RecalculateEditedPlanFixed(context.Background(), &c.input, &c.edited, c.fixed)
		if want == nil {
			t.Error(name, "el recálculo lo acepta")
			continue
		}
		if _, err := FixedStopTyres(&c.input, &c.edited, c.fixed); err == nil || err.Error() != want.Error() {
			t.Error(name, "ruedas", err, want)
		}
		if _, err := FixedStopBounds(&c.input, &c.edited, c.fixed); err == nil || err.Error() != want.Error() {
			t.Error(name, "límites", err, want)
		}
	}
}

func TestTyreBounds(t *testing.T) {
	race := func(life float64) Input {
		input := twelveLaps(t)
		input.TyreLifeLaps = ManualScalar(life)
		input.DegradationPerLapSeconds = ManualScalar(0.25)
		input.FuelCapacityLiters = ManualScalar(12)
		input.Discretization.FuelLiters = 2
		input.Budget.MaxCandidates = 1
		return input
	}
	keep, change, auto := FixedStop{ChangeTyres: boolp(false)}, FixedStop{ChangeTyres: boolp(true)}, FixedStop{}
	eight := uint32(8)
	b := func(life *uint32, arrival, kept uint32, beyond bool) TyreBounds {
		return TyreBounds{life, arrival, kept, beyond}
	}
	for _, c := range []struct {
		life   float64
		stints []uint32
		fixed  []FixedStop
		want   []TyreBounds
		plan   bool
		blame  int // -1: ninguna
	}{
		{8, []uint32{4, 4, 4}, nil, []TyreBounds{b(&eight, 4, 8, false), b(&eight, 4, 8, false)}, true, -1},
		{8, []uint32{4, 4, 4}, []FixedStop{keep}, []TyreBounds{b(&eight, 4, 8, false), b(&eight, 8, 12, false)}, true, -1},
		{8, []uint32{4, 4, 4}, []FixedStop{keep, keep}, []TyreBounds{b(&eight, 4, 8, false), b(&eight, 8, 12, true)}, false, 1},
		{8, []uint32{4, 5, 3}, []FixedStop{keep}, []TyreBounds{b(&eight, 4, 9, true), b(&eight, 9, 12, false)}, false, 0},
		{0, []uint32{4, 4, 4}, []FixedStop{keep, keep}, []TyreBounds{b(nil, 4, 8, false), b(nil, 8, 12, false)}, true, -1},
		{8, []uint32{3, 3, 3, 3}, []FixedStop{change, change, change}, []TyreBounds{b(&eight, 3, 6, false), b(&eight, 3, 6, false), b(&eight, 3, 6, false)}, true, -1},
		{8, []uint32{3, 3, 3, 3}, []FixedStop{keep, auto, keep}, []TyreBounds{b(&eight, 3, 6, false), b(&eight, 6, 9, false), b(&eight, 3, 6, false)}, true, -1},
	} {
		input, edited := race(c.life), editedSchedule(c.stints...)
		got, err := FixedStopTyres(&input, &edited, c.fixed)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Error(c.stints, c.fixed, err, got)
		}
		ok, stop := feasibleWith(t, &input, edited, c.fixed)
		if ok != c.plan || (stop == nil) != (c.blame < 0) || (stop != nil && *stop != c.blame) {
			t.Error(c.stints, c.fixed, ok, stop)
		}
	}
	// Con solo ruedas fijadas hay plan exactamente cuando ninguna pasa de la vida.
	r := &rng{0x2743}
	for index := 0; index < 400; index++ {
		input := race(float64(pick(r, 0, 3, 4, 5, 6, 8)))
		input.FuelPerLapLiters = ManualScalar(1)
		var stints []uint32
		for left := uint32(12); left > 0; {
			n := 1 + uint32(r.below(uint64(min(left, 5))))
			stints = append(stints, n)
			left -= n
		}
		edited := editedSchedule(stints...)
		fixed := make([]FixedStop, len(stints)-1)
		for i := range fixed {
			switch r.below(3) {
			case 0:
				fixed[i] = keep
			case 1:
				fixed[i] = change
			}
		}
		found, err := FixedStopTyres(&input, &edited, fixed)
		if err != nil {
			t.Fatal(err)
		}
		if free, _ := feasibleWith(t, &input, edited, nil); !free {
			continue
		}
		first := -1
		for i, s := range found {
			if s.BeyondLife && first < 0 {
				first = i
			}
		}
		ok, stop := feasibleWith(t, &input, edited, fixed)
		if ok != (first < 0) || (stop != nil && *stop != first) || (stop == nil && first >= 0) {
			t.Fatal(index, stints, ok, stop, first)
		}
	}
}
