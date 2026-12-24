package core

// Fuzz diferencial: traducción literal de native/runtime/src/core, escrita por
// un revisor sin mirar el Go, contra el núcleo con entradas aleatorias de
// semillas fijas. domain (degradar, ámbito, motivo) no se traduce aquí.
import (
	"cmp"
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
)

type oF = *float64
type oU = *uint32

func cur[T any](q domain.Quality[T]) *T {
	if v, ok := q.Current(); ok {
		return &v
	}
	return nil
}
func fin(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
func filt(p oF, f func(float64) bool) oF {
	if p != nil && f(*p) {
		return p
	}
	return nil
}
func sm(v float64) oF { return &v }
func satSub(a, b uint32) uint32 {
	if b > a {
		return 0
	}
	return a - b
}
func next1(p oU) (uint32, bool) {
	if p == nil || *p == math.MaxUint32 {
		return 0, false
	}
	return *p + 1, true
}

// merge.rs: sanitize
func rKeep[T any](q *domain.Quality[T], ok func(T) bool) {
	if q.Level != domain.QualityUnavailable && !ok(q.Value) {
		*q = domain.Quality[T]{}
	}
}
func rSanitize(s *domain.State) {
	finite := func(q ...*domain.Quality[float64]) {
		for _, x := range q {
			rKeep(x, fin)
		}
	}
	nonneg := func(q ...*domain.Quality[float64]) {
		for _, x := range q {
			rKeep(x, func(v float64) bool { return fin(v) && v >= 0 })
		}
	}
	frac := func(q ...*domain.Quality[float64]) {
		for _, x := range q {
			rKeep(x, func(v float64) bool { return v >= 0.0 && v <= 1.0 })
		}
	}
	gap := func(g domain.Gap) bool { return !(g.Kind == domain.GapKindTime && !fin(g.Seconds)) }
	ss, t, w := &s.Session, &s.Session.Timing, &s.Session.Weather
	finite(&ss.ElapsedS, &ss.RemainingS, &ss.TrackLengthM)
	nonneg(&t.StartedAtS, &t.FinishedAtS, &t.ScheduledEndS, &t.DistanceToStartLineM, &t.NextStartsAtS)
	nonneg(&w.AirTemperatureK, &w.TrackTemperatureK, &w.WindSpeedMps, &w.PressurePa)
	rKeep(&w.WindDirectionRad, func(v float64) bool { return v >= 0 && v < 6.283185307179586 })
	frac(&w.Rain, &w.TrackWetness)
	for i := range s.Cars {
		c := &s.Cars[i]
		finite(&c.LastLapS, &c.BestLapS, &c.RelativeTrendSPerLap, &c.RelativeS)
		rKeep(&c.EstimatedLapS, func(v float64) bool { return fin(v) && v > 0 })
		for _, list := range [][]domain.Quality[float64]{c.LastSectorsS, c.BestSectorsS, c.CurrentSectorsS} {
			for j := range list {
				finite(&list[j])
			}
		}
		rKeep(&c.SafetyRating, func(v float64) bool { return fin(v) && v >= 0 && v <= 100 })
		rKeep(&c.GapLeader, gap)
		rKeep(&c.GapAhead, gap)
		rKeep(&c.GapClassLeader, gap)
		rKeep(&c.GapClassAhead, gap)
		wrapDistance(&c.LapDistanceM, s.Session.TrackLengthM) // revisión 10, ver frenterust
		nonneg(&c.LapDistanceM, &c.LapElapsedS)
		finite(&c.TrackTimeS)
		rKeep(&c.Pose, func(p domain.Pose) bool { return fin(p.XM) && fin(p.YM) && fin(p.YawRad) })
		rKeep(&c.VelocityMps, func(v [2]float64) bool { return fin(v[0]) && fin(v[1]) })
	}
	p := s.Player
	if p == nil {
		return
	}
	finite(&p.DeltaOptimalS, &p.DeltaLeaderS, &p.DeltaBestS)
	tm, f, ps := &p.Telemetry, &p.Fuel, &p.PitService
	frac(&tm.Throttle, &tm.Brake, &tm.Clutch)
	nonneg(&tm.SpeedMps, &tm.EngineSpeedRadS)
	rKeep(&tm.Steering, func(v float64) bool { return v >= -1.0 && v <= 1.0 })
	finite(&f.LevelL, &f.CapacityL, &f.PerLapL, &f.LapsLeft)
	frac(&f.Energy, &f.EnergyPerLap)
	nonneg(&f.LapProjectionL, &ps.RefuelTargetL, &ps.RefuelAddedL, &ps.RemainingS, &p.Stint.ElapsedS, &p.PitLossS)
	rKeep(&ps.Tyres, func(v uint8) bool { return v <= 4 })
	for i, e := range f.History {
		if e.Ok && (!fin(e.Liters) || e.Liters <= 0) {
			f.History[i] = domain.FuelLap{}
		}
	}
	d := &p.Damage
	frac(&d.Aero, &d.Body, &d.Suspension, &d.TyreWear[0], &d.TyreWear[1], &d.TyreWear[2], &d.TyreWear[3])
}

// derive.rs
func rDerive(s *domain.State) {
	rRelative(s)
	rClassPos(s.Cars)
	rGaps(s.Cars)
	rClassGaps(s.Cars)
	if cur(s.Session.LapsRemaining) != nil {
		return
	}
	total := cur(s.Session.LapsTotal)
	if total == nil {
		return
	}
	i := slices.IndexFunc(s.Cars, func(c domain.Car) bool { p := cur(c.Position); return p != nil && *p == 1 })
	if i < 0 {
		return
	}
	l := cur(s.Cars[i].Laps)
	if l == nil {
		return
	}
	s.Session.LapsRemaining = est(satSub(*total, *l))
}
func rRelative(s *domain.State) {
	pi := -1
	if s.Player != nil {
		pi = slices.IndexFunc(s.Cars, func(c domain.Car) bool { return c.ID == s.Player.Car })
	}
	if pi < 0 {
		for i := range s.Cars {
			s.Cars[i].RelativeS = domain.Quality[float64]{}
			s.Cars[i].RelativeLaps = domain.Quality[int32]{}
		}
		return
	}
	p := s.Cars[pi]
	laps, dist, el := cur(p.Laps), cur(p.LapDistanceM), cur(p.TrackTimeS)
	above := func(q domain.Quality[float64]) oF {
		return filt(cur(q), func(v float64) bool { return fin(v) && v > 0 })
	}
	mine := above(p.EstimatedLapS)
	period := mine
	for _, q := range []domain.Quality[float64]{p.BestLapS, p.LastLapS} {
		if period == nil {
			period = above(q)
		}
	}
	length := above(s.Session.TrackLengthM)
	for i := range s.Cars {
		c := &s.Cars[i]
		c.RelativeLaps = domain.Quality[int32]{}
		if length != nil {
			in := func(v float64) bool { return v >= 0 && v < *length }
			pd, d, cl := filt(dist, in), filt(cur(c.LapDistanceM), in), cur(c.Laps)
			if pd != nil && d != nil && cl != nil && laps != nil {
				pr := (float64(*cl) - float64(*laps)) + (*d-*pd)/(*length)
				if math.Round(pr) >= math.MinInt32 && math.Round(pr) <= math.MaxInt32 {
					c.RelativeLaps = est(int32(math.Round(pr)))
				}
			}
		}
		if cur(c.RelativeS) != nil {
			continue
		}
		c.RelativeS = domain.Quality[float64]{}
		if c.InPits == rel(true) {
			continue
		}
		rt, their := filt(cur(c.TrackTimeS), fin), above(c.EstimatedLapS)
		x := math.NaN()
		if el != nil && fin(*el) && mine != nil && rt != nil && their != nil {
			diff := float64(*rt*(*mine / *their)) - *el
			x = diff - float64(math.Round(diff/(*mine))*(*mine))
		} else if length != nil && period != nil {
			on := func(v float64) bool { return v >= 0 && v <= *length }
			if a, b := filt(dist, on), filt(cur(c.LapDistanceM), on); a != nil && b != nil {
				m := *b - *a
				m -= float64(math.Round(m / *length) * *length)
				x = float64(m / *length * *period)
			}
		}
		if fin(x) {
			c.RelativeS = est(x)
		}
	}
}

type tup struct {
	a, b uint32
	i    int
}

func sortT(o []tup) {
	slices.SortFunc(o, func(x, y tup) int {
		return cmp.Or(cmp.Compare(x.a, y.a), cmp.Compare(x.b, y.b), cmp.Compare(x.i, y.i))
	})
}
func rClassPos(cars []domain.Car) {
	inc := map[uint32]bool{}
	var o []tup
	for i, c := range cars {
		if c.Class == nil {
			continue
		}
		if p := cur(c.Position); p == nil {
			inc[uint32(c.Class.ID)] = true
		} else {
			o = append(o, tup{uint32(c.Class.ID), *p, i})
		}
	}
	sortT(o)
	var class oU
	rank := uint32(0)
	for _, t := range o {
		if class == nil || *class != t.a {
			k := t.a
			class, rank = &k, 0
		}
		rank++
		if !inc[t.a] && cur(cars[t.i].ClassPosition) == nil {
			cars[t.i].ClassPosition = est(rank)
		}
	}
}
func sec(q domain.Quality[domain.Gap]) oF {
	if g := cur(q); g != nil && g.Kind == domain.GapKindTime {
		return sm(g.Seconds)
	}
	return nil
}
func eg(v float64) domain.Quality[domain.Gap] { return est(domain.GapTime(v)) }
func rGaps(cars []domain.Car) {
	var o []tup
	for i, c := range cars {
		if p := cur(c.Position); p != nil {
			o = append(o, tup{0, *p, i})
		}
	}
	sortT(o)
	var pp oU
	var pl oF
	for _, t := range o {
		c, pos := &cars[t.i], t.b
		if c.Position == rel(uint32(1)) && cur(c.GapLeader) == nil {
			c.GapLeader = rel(domain.GapTime(0))
		}
		var l oF
		if pos == 1 {
			l = sm(0)
		} else {
			l = sec(c.GapLeader)
		}
		if n, ok := next1(pp); ok && pl != nil && n == pos {
			if a := sec(c.GapAhead); l == nil && a != nil && cur(c.GapLeader) == nil {
				l = sm(*pl + *a)
				c.GapLeader = eg(*l)
			}
			if l != nil && cur(c.GapAhead) == nil && *l >= *pl {
				c.GapAhead = eg(*l - *pl)
			}
		}
		pp, pl = &pos, l
	}
}
func rClassGaps(cars []domain.Car) {
	var o []tup
	for i, c := range cars {
		if p := cur(c.ClassPosition); c.Class != nil && p != nil {
			o = append(o, tup{uint32(c.Class.ID), *p, i})
		}
	}
	sortT(o)
	type prev struct {
		c, r  uint32
		ov, l oF
	}
	var p *prev
	type bas struct {
		c uint32
		g oF
	}
	var b *bas
	for _, t := range o {
		c := &cars[t.i]
		ov := sec(c.GapLeader)
		if t.b == 1 {
			if cur(c.GapClassLeader) == nil {
				c.GapClassLeader = eg(0)
			}
			b = &bas{t.a, ov}
			p = &prev{t.a, 1, ov, sm(0)}
			continue
		}
		l := sec(c.GapClassLeader)
		if p != nil && p.l != nil && p.c == t.a && p.r != math.MaxUint32 && p.r+1 == t.b {
			var lo oF
			if b != nil && b.c == t.a {
				lo = b.g
			}
			if l == nil && cur(c.GapClassLeader) == nil {
				var d oF
				if ov != nil && lo != nil && *ov >= *lo {
					d = sm(*ov - *lo)
				} else if a := sec(c.GapClassAhead); a != nil {
					d = sm(*p.l + *a)
				}
				if d != nil {
					l = d
					c.GapClassLeader = eg(*d)
				}
			}
			if cur(c.GapClassAhead) == nil {
				var d oF
				if ov != nil && p.ov != nil && *ov >= *p.ov {
					d = sm(*ov - *p.ov)
				} else if l != nil && *l >= *p.l {
					d = sm(*l - *p.l)
				}
				if d != nil {
					c.GapClassAhead = eg(*d)
				}
			}
		}
		p = &prev{t.a, t.b, ov, l}
	}
}

// fuel.rs
type rOpen struct {
	lap        uint32
	open, last float64
	invalid    bool
}
type rFuel struct {
	open    *rOpen
	samples []domain.FuelLap
	last    oU
}

func (f *rFuel) inval() { f.open, f.last = nil, nil }
func (f *rFuel) observe(c *domain.Car, lq, cq domain.Quality[float64], eps float64, neutral bool) {
	lap, lv, pit := cur(c.Laps), cur(lq), cur(c.InPits)
	if lap == nil || lv == nil || pit == nil {
		f.inval()
		return
	}
	cp := cur(cq)
	if *lv < 0 || (cp != nil && *lv > *cp) {
		f.inval()
		return
	}
	if f.open == nil {
		if n, ok := next1(f.last); ok && n == *lap {
			f.open = &rOpen{*lap, *lv, *lv, *pit || neutral}
		}
		f.last = lap
		return
	}
	f.last = lap
	o := *f.open
	if *lv > o.last+eps || *pit || neutral {
		o.invalid = true
	}
	switch int64(*lap) - int64(o.lap) {
	case 0:
		o.last = *lv
		f.open = &o
	case 1:
		if used := o.open - *lv; !o.invalid && fin(used) && used > 0 && (f.per() == nil || used >= float64(0.7**f.per())) {
			if len(f.samples) == 10 {
				f.samples = slices.Clone(f.samples[1:])
			}
			f.samples = append(f.samples, domain.FuelLap{Lap: o.lap, Liters: used, Ok: true})
		}
		f.open = &rOpen{*lap, *lv, *lv, *pit || neutral}
	default:
		f.open = nil
	}
}
func (f *rFuel) per() oF {
	if len(f.samples) == 0 {
		return nil
	}
	sum, n := 0.0, 0
	for i := len(f.samples) - 1; i >= 0 && n < 3; i-- {
		sum += f.samples[i].Liters
		n++
	}
	return filt(sm(sum/float64(n)), fin)
}
func (f *rFuel) derive(p *domain.Player, c *domain.Car, neutral bool) {
	f.observe(c, p.Fuel.LevelL, p.Fuel.CapacityL, 0.05, neutral)
	p.Fuel.History = [10]domain.FuelLap{}
	copy(p.Fuel.History[:], f.samples)
	if a := f.per(); cur(p.Fuel.PerLapL) == nil && a != nil {
		p.Fuel.PerLapL = est(*a)
	}
	l, pl := cur(p.Fuel.LevelL), cur(p.Fuel.PerLapL)
	if l == nil || pl == nil {
		return
	}
	if cur(p.Fuel.LapsLeft) == nil && *pl > 0 {
		if x := *l / *pl; fin(x) {
			p.Fuel.LapsLeft = est(x)
		}
	}
}
func (f *rFuel) energy(p *domain.Player, c *domain.Car, neutral bool) {
	f.observe(c, p.Fuel.Energy, rel(1.0), 0.005, neutral)
	if a := f.per(); cur(p.Fuel.Energy) != nil && cur(p.Fuel.EnergyPerLap) == nil && a != nil {
		p.Fuel.EnergyPerLap = est(*a)
	}
}

// delta.rs
type rRead struct {
	lap     uint32
	d, e, l float64
}
type rPt struct{ d, e float64 }
type rRef struct {
	dur float64
	s   []rPt
}
type rDelta struct {
	last           *rRead
	cand           []rPt
	ref            *rRef
	wr, tr, atLine bool
}

func (t *rDelta) inval() { r := t.ref; *t = rDelta{ref: r} }
func (t *rDelta) start(r rRead, c bool) {
	t.atLine, t.cand, t.wr, t.tr = c, []rPt{{r.d, r.e}}, false, false
}
func (t *rDelta) derive(p *domain.Player, c *domain.Car, tl domain.Quality[float64]) {
	L, lap, d, e := cur(tl), cur(c.Laps), cur(c.LapDistanceM), cur(c.LapElapsedS)
	if L == nil || lap == nil || d == nil || e == nil || !fin(*L) || !(*L > 0) || !fin(*d) || !fin(*e) || !(*d >= 0 && *d <= *L) || !(*e >= 0) {
		t.inval()
		return
	}
	if x := cur(c.InPits); x != nil && *x {
		t.inval()
		return
	}
	r := rRead{*lap, *d, *e, *L}
	t.advance(r)
	if cur(p.DeltaBestS) != nil || t.ref == nil {
		return
	}
	s := t.ref.s
	if len(s) < 2 || r.d < s[0].d || r.d > s[len(s)-1].d {
		return
	}
	i := 0
	for i+1 < len(s) && s[i+1].d < r.d {
		i++
	}
	if i+1 >= len(s) {
		return
	}
	span := s[i+1].d - s[i].d
	if span <= 0 {
		return
	}
	ratio := (r.d - s[i].d) / span
	v := s[i].e + float64(ratio*(s[i+1].e-s[i].e))
	if !fin(v) {
		return
	}
	if x := r.e - v; fin(x) {
		p.DeltaBestS = est(x)
	}
}
func (t *rDelta) advance(r rRead) {
	if t.last == nil {
		t.last = &r
		t.start(r, false)
		return
	}
	last := *t.last
	step := int64(r.lap) - int64(last.lap)
	cross := func() bool { return last.d >= float64(0.98*last.l) && r.d <= float64(0.02*r.l) }
	if step < 0 {
		*t = rDelta{}
		t.last = &r
		t.start(r, false)
	} else if step == 0 {
		if r.d+100 <= last.d {
			t.wr = cross()
			if !t.wr {
				t.cand, t.atLine = nil, false
			}
			t.last = &r
		} else if t.wr {
			t.last = &r
		} else if r.d < last.d {
			t.cand, t.atLine = nil, false
			t.last = &r
		} else if r.e >= last.e {
			if n := len(t.cand); n == 0 {
				t.cand = append(t.cand, rPt{r.d, r.e})
			} else if q := &t.cand[n-1]; r.e-q.e < 0.1 {
			} else if math.Abs(r.d-q.d) < 2.220446049250313e-16 {
				*q = rPt{r.d, r.e}
			} else if n < 18000 {
				t.cand = append(t.cand, rPt{r.d, r.e})
			} else {
				t.tr = true
			}
			t.last = &r
		}
	} else {
		c := t.wr || cross()
		if n := len(t.cand); step == 1 && c && n > 0 {
			q := t.cand[n-1]
			cov := t.atLine && t.cand[0].d <= float64(0.02*last.l) && q.d >= float64(0.98*last.l)
			if !(t.tr || !cov || n < 2 || q.e <= 0) && (t.ref == nil || q.e < t.ref.dur) {
				t.ref = &rRef{q.e, t.cand}
			}
			t.cand = nil
		}
		t.last = &r
		t.start(r, step == 1 && c)
	}
}
func rRefs(p *domain.Player, c *domain.Car, cars []domain.Car) {
	pos := func(q domain.Quality[float64]) oF {
		return filt(filt(cur(q), fin), func(v float64) bool { return v > 0 })
	}
	d := filt(cur(p.DeltaBestS), fin)
	e := filt(filt(cur(c.LapElapsedS), fin), func(v float64) bool { return v >= 0 })
	b := pos(c.BestLapS)
	if d == nil || e == nil || b == nil {
		return
	}
	if x := cur(c.InPits); x != nil && *x {
		return
	}
	sc := func(ref float64) domain.Quality[float64] {
		r := ref / *b
		return est(float64(*e*(1-r)) + float64(*d*r))
	}
	if cur(p.DeltaOptimalS) == nil && len(c.BestSectorsS) > 0 {
		sum, ok := 0.0, true
		for _, s := range c.BestSectorsS {
			v := pos(s)
			if v == nil {
				ok = false
				break
			}
			sum += *v
		}
		if ok {
			p.DeltaOptimalS = sc(sum)
		}
	}
	if cur(p.DeltaLeaderS) == nil {
		id := func(c *domain.Car) int64 {
			if c.Class == nil {
				return -1
			}
			return int64(c.Class.ID)
		}
		for i := range cars {
			o := &cars[i]
			if x := cur(o.ClassPosition); id(o) == id(c) && x != nil && *x == 1 {
				if l := pos(o.BestLapS); l != nil {
					p.DeltaLeaderS = sc(*l)
				}
				break
			}
		}
	}
}

// stint.rs
type rStint struct {
	start *struct {
		l uint32
		e oF
	}
	pits *bool
	lap  *struct {
		l    uint32
		v, m float64
	}
	last, stop oF
}

func (t *rStint) derive(p *domain.Player, c *domain.Car, s *domain.Session) {
	f := func(q domain.Quality[float64]) oF { return filt(cur(q), fin) }
	laps, pits, lv, el, L := cur(c.Laps), cur(c.InPits), f(p.Fuel.LevelL), f(s.ElapsedS), f(s.TrackLengthM)
	if laps != nil {
		left := t.pits != nil && *t.pits && pits != nil && !*pits
		if left || (t.start == nil && *laps == 0) {
			t.start = &struct {
				l uint32
				e oF
			}{*laps, el}
		}
		if t.start != nil {
			if cur(p.Stint.Laps) == nil {
				p.Stint.Laps = est(satSub(*laps, t.start.l))
			}
			if cur(p.Stint.ElapsedS) == nil && el != nil && t.start.e != nil {
				p.Stint.ElapsedS = est(math.Max(*el-*t.start.e, 0))
			}
		}
	}
	func() {
		d := f(c.LapDistanceM)
		if laps == nil || lv == nil || d == nil || L == nil || !(*L > 0) {
			t.lap = nil
			return
		}
		re := t.last != nil && *lv > *t.last+0.05
		if !(t.lap != nil && t.lap.l == *laps && !re) {
			from := *d
			if from > float64(0.98**L) {
				from -= *L
			}
			t.lap = &struct {
				l    uint32
				v, m float64
			}{*laps, *lv, from}
		}
		if cur(p.Fuel.LapProjectionL) != nil {
			return
		}
		fr, used := (*d-t.lap.m) / *L, t.lap.v-*lv
		if fr >= 0.1 && fr <= 1 && used > 0 {
			p.Fuel.LapProjectionL = est(used / fr)
		}
	}()
	func() {
		if pits == nil || !*pits {
			t.stop = nil
			return
		}
		if lv == nil {
			return
		}
		if t.stop == nil {
			t.stop = lv
		}
		if a := *lv - *t.stop; a > 0.05 && cur(p.PitService.RefuelAddedL) == nil {
			p.PitService.RefuelAddedL = est(a)
		}
	}()
	if pits != nil {
		t.pits = pits
	}
	if lv != nil {
		t.last = lv
	}
}

// trend.rs
type rSit struct {
	pend *struct {
		c domain.DrivingSituation
		s time.Duration
	}
	conf domain.DrivingSituation
	last *time.Duration
}

func sat(a, b time.Duration) time.Duration {
	if b > a {
		return 0
	}
	return a - b
}

// mod.rs + merge.rs
type rCore struct {
	cur            domain.Snapshot
	live           *domain.Snapshot
	adv            time.Duration
	src            *time.Duration
	stale          bool
	reason         domain.Reason
	scope          *domain.Scope
	fuel, en       rFuel
	delta          rDelta
	stint          rStint
	sit            rSit
	track          progress // sin equivalente en Rust: se prueba aparte
	demand         bool
	events, series int
}

func (c *rCore) trackers(src domain.Source, s *domain.State) {
	if s.Player != nil {
		sc := domain.ScopeOf(src, s)
		if c.scope == nil || *c.scope != sc {
			c.fuel, c.en, c.delta, c.stint = rFuel{}, rFuel{}, rDelta{}, rStint{}
		}
		c.scope = &sc
	}
	iv := func() { c.fuel.inval(); c.en.inval(); c.delta.inval() }
	if s.Player == nil {
		iv()
		return
	}
	i := slices.IndexFunc(s.Cars, func(x domain.Car) bool { return x.ID == s.Player.Car })
	if i < 0 {
		iv()
		return
	}
	car := &s.Cars[i]
	neutral := s.Session.GamePhase == domain.PhaseFullCourseYellow || slices.ContainsFunc(s.Flags.Value, func(x domain.Flag) bool {
		return s.Flags.Level != domain.QualityUnavailable && s.Flags.Level != domain.QualityStale &&
			x.Kind.Tag == domain.FlagKindYellow && x.Scope.Tag == domain.FlagScopeSession
	})
	c.fuel.derive(s.Player, car, neutral)
	c.en.energy(s.Player, car, neutral)
	c.delta.derive(s.Player, car, s.Session.TrackLengthM)
	rRefs(s.Player, car, s.Cars)
	c.stint.derive(s.Player, car, &s.Session)
}
func rScope(a, b *domain.Snapshot) bool {
	return domain.ScopeOf(a.Origin.Source, &a.State) == domain.ScopeOf(b.Origin.Source, &b.State)
}
func (c *rCore) observe(o *domain.Observation) bool {
	seen := map[domain.CarID]bool{}
	for _, x := range o.State.Cars {
		if seen[x.ID] {
			return false
		}
		seen[x.ID] = true
	}
	or := o.Origin
	paused := o.State.SourceState == domain.SourceStatePaused
	advanced := !or.HasSourceTime || c.src == nil || *c.src != or.SourceTime
	n := domain.Snapshot{Epoch: 1, Sequence: c.cur.Sequence + 1, Origin: or, State: o.State.Clone()}
	rSanitize(&n.State)
	if !paused {
		c.track.update(or.Source, &n.State)
	}
	rDerive(&n.State)
	if !paused {
		c.trackers(or.Source, &n.State)
	}
	c.demand = false
	if paused || advanced {
		c.adv = or.ReceivedAt
	}
	c.src = nil
	if or.HasSourceTime {
		v := or.SourceTime
		c.src = &v
	}
	if paused && c.live != nil && rScope(c.live, &n) {
		n.State = c.live.State.Clone()
		n.State.SourceState = domain.SourceStatePaused
	}
	c.stale = sat(or.ReceivedAt, c.adv) >= 500*time.Millisecond
	c.reason = domain.ReasonOfSource(n.State.SourceState)
	if n.State.SourceState == domain.SourceStateStale && advanced && or.HasSourceTime {
		c.reason = domain.ReasonAdapterStaleWithAdvance
	}
	if c.stale {
		domain.Degrade(&n.State)
		n.State.SourceState = domain.SourceStateStale
		c.reason = domain.ReasonSilence
	}
	if !rScope(&c.cur, &n) {
		c.sit = rSit{}
	}
	c.situate(&n)
	c.publish(n)
	return true
}
func (c *rCore) situate(n *domain.Snapshot) {
	s, k := &n.State, domain.DrivingSituationUnknown
	switch s.SourceState {
	case domain.SourceStatePaused:
		k = domain.DrivingSituationPaused
	case domain.SourceStateLive:
		if d := s.DrivingSituation; d == domain.DrivingSituationGarage || d == domain.DrivingSituationReplay || d == domain.DrivingSituationOnTrack {
			k = d
		} else {
			if p := s.Player; p != nil && p.Telemetry.SpeedMps.Level == domain.QualityReliable && p.Telemetry.SpeedMps.Value > 0.5 {
				k = domain.DrivingSituationOnTrack
			} else if x := s.PlayerCar(); x != nil && x.InPits == rel(false) {
				k = domain.DrivingSituationOnTrack
			}
		}
	}
	t, now := &c.sit, n.Origin.ReceivedAt
	if t.last != nil && (now < *t.last || sat(now, *t.last) >= 500*time.Millisecond) {
		*t = rSit{}
	}
	t.last = &now
	if k.OffTrack() {
		since := now
		if t.pend != nil && t.pend.c == k && now >= t.pend.s {
			since = t.pend.s
		} else {
			t.pend = &struct {
				c domain.DrivingSituation
				s time.Duration
			}{k, now}
		}
		if sat(now, since) >= 250*time.Millisecond {
			t.conf = k
		}
	} else {
		t.pend, t.conf = nil, k
	}
	s.DrivingSituation = t.conf
}
func (c *rCore) tick(now time.Duration) {
	if sat(now, c.adv) >= 500*time.Millisecond {
		r := domain.ReasonSilence
		if c.cur.State.SourceState == domain.SourceStatePaused {
			r = domain.ReasonPauseSilence
		}
		c.pubStale(r)
		return
	}
	t := &c.sit
	if t.pend != nil && t.last != nil && now >= *t.last && sat(now, *t.last) < 500*time.Millisecond && sat(now, t.pend.s) >= 250*time.Millisecond && t.pend.c != t.conf {
		t.conf = t.pend.c
		n := c.cur.Clone()
		n.Sequence++
		n.State.DrivingSituation = t.conf
		c.cur = n
	}
}
func (c *rCore) pubStale(r domain.Reason) {
	c.sit = rSit{}
	if c.stale || c.cur.Sequence == 0 {
		return
	}
	c.stale, c.reason = true, r
	n := c.cur.Clone()
	n.Sequence++
	domain.Degrade(&n.State)
	n.State.SourceState = domain.SourceStateStale
	c.publish(n)
}
func (c *rCore) publish(n domain.Snapshot) {
	c.events++
	if n.State.SourceState != domain.SourceStatePaused {
		c.series++
	}
	c.cur = n
	if n.State.SourceState == domain.SourceStateLive {
		l := n.Clone()
		if n.State.Capabilities.DriverInputs == domain.CapabilityWithData && c.live != nil && rScope(c.live, &n) {
			prev := c.live.State.Clone()
			l.State.Player = prev.Player
			f, t := prev.Capabilities, &l.State.Capabilities
			t.DriverInputs, t.Powertrain, t.Fuel, t.Delta, t.Damage = f.DriverInputs, f.Powertrain, f.Fuel, f.Delta, f.Damage
		}
		c.live = &l
	}
}
func (c *rCore) deadline() (time.Duration, bool) {
	if c.stale || c.cur.Sequence == 0 {
		return 0, false
	}
	d := c.adv + 500*time.Millisecond
	if p := c.sit.pend; p != nil && p.c != c.sit.conf {
		d = min(d, p.s+250*time.Millisecond)
	}
	return d, true
}

// equalPhotos compara campo a campo; nil y lista vacía son lo mismo salvo en
// la parrilla.
// changed borra lo que Go calcula distinto de Rust a propósito (seguimiento de
// avance, consumo previsto, stint, mejores sectores y vueltas restantes, que en Go
// son las del piloto): tiene sus propias pruebas.
func changed(s domain.Snapshot) *domain.Snapshot {
	s.State = s.State.Clone()
	s.State.Session.LapsRemaining = domain.Quality[uint32]{}
	for i := range s.State.Cars {
		c := &s.State.Cars[i]
		c.RelativeLaps, c.GapClassLeader, c.GapClassAhead, c.RelativeTrendSPerLap = domain.Quality[int32]{}, domain.Quality[domain.Gap]{}, domain.Quality[domain.Gap]{}, f64Zero
		for n := 1; n < len(c.BestSectorsS); n++ {
			c.BestSectorsS[n] = f64Zero
		}
	}
	if p := s.State.Player; p != nil {
		p.Fuel.LapProjectionL, p.DeltaOptimalS = f64Zero, f64Zero
		p.Stint = domain.Stint{}
	}
	return &s
}

var f64Zero domain.Quality[float64]

func equalPhotos(a, b *domain.Snapshot) bool {
	x, y := &a.State, &b.State
	if a.Epoch != b.Epoch || a.Sequence != b.Sequence || a.Origin != b.Origin ||
		x.SourceState != y.SourceState || x.DrivingSituation != y.DrivingSituation ||
		x.Capabilities != y.Capabilities || x.Session != y.Session || x.Flags.Level != y.Flags.Level ||
		!slices.Equal(x.Flags.Value, y.Flags.Value) || (x.Cars == nil) != (y.Cars == nil) ||
		len(x.Cars) != len(y.Cars) || (x.Player == nil) != (y.Player == nil) ||
		(x.Player != nil && *x.Player != *y.Player) {
		return false
	}
	for i := range x.Cars {
		c, d := x.Cars[i], y.Cars[i]
		if !slices.Equal(c.LastSectorsS, d.LastSectorsS) || !slices.Equal(c.BestSectorsS, d.BestSectorsS) ||
			!slices.Equal(c.CurrentSectorsS, d.CurrentSectorsS) || (c.Class == nil) != (d.Class == nil) ||
			(c.Class != nil && *c.Class != *d.Class) {
			return false
		}
		c.LastSectorsS, c.BestSectorsS, c.CurrentSectorsS, c.Class = nil, nil, nil, nil
		d.LastSectorsS, d.BestSectorsS, d.CurrentSectorsS, d.Class = nil, nil, nil, nil
		if !reflect.DeepEqual(c, d) {
			return false
		}
	}
	return true
}

func dump(s *domain.Snapshot) string {
	b := fmt.Sprintf("%d %d %+v|%v %v %+v %+v %v %v|", s.Epoch, s.Sequence, s.Origin, s.State.SourceState, s.State.DrivingSituation, s.State.Capabilities, s.State.Session, s.State.Flags, s.State.Cars == nil)
	for _, c := range s.State.Cars {
		if c.Class != nil {
			b += fmt.Sprintf("{class %v}", *c.Class)
			c.Class = nil
		}
		b += fmt.Sprintf("%+v\n", c)
	}
	if s.State.Player != nil {
		b += fmt.Sprintf("P%+v", *s.State.Player)
	}
	return b
}

type countE struct{ n *int }

func (c countE) Observe(_, _ *domain.Snapshot) { *c.n++ }

type countS struct{ n *int }

func (c countS) Observe(_ *domain.Snapshot) { *c.n++ }

// 300 secuencias de 400 fotos: unos segundos, y siempre las mismas.
func TestMatchesTheLiteralRustTranslation(t *testing.T) {
	const sequences, workers = 300, 4
	results := make(chan [9]int, workers)
	for w := range workers {
		go func() {
			var h [9]int
			defer func() { results <- h }()
			for seed := int64(w); seed < sequences && !t.Failed(); seed += workers {
				one(t, seed, &h)
			}
		}()
	}
	var total [9]int
	for range workers {
		for i, v := range <-results {
			total[i] += v
		}
	}
	// El fuzz tiene que llegar a las derivaciones con memoria; si no, no prueba nada.
	names := [9]string{"", "fotos", "delta", "consumo", "stint", "tendencia", "", "obsoletas", "pausas"}
	for i, name := range names {
		if name != "" && total[i] < 500 {
			t.Errorf("poca cobertura de %s: %d", name, total[i])
		}
	}
}

func one(t *testing.T, seed int64, h *[9]int) {
	r := rand.New(rand.NewSource(seed))
	noise := []float64{0, 0.002, 0.02, 0.2}[r.Intn(4)]
	chance := func(p float64) bool { return r.Float64() < p }
	mess := func(q *domain.Quality[float64]) {
		if !chance(noise) {
			return
		}
		v := []float64{nan, inf, ninf, -1, 0, math.Copysign(0, -1), 1e300, 5e-324, q.Value, q.Value + 0.05}[r.Intn(10)]
		*q = domain.Quality[float64]{Level: domain.QualityLevel(r.Intn(4)), Value: v}
		if q.Level == 0 {
			q.Value = 0
		}
	}
	g, ref := New(1), &rCore{cur: domain.DefaultSnapshot()}
	ref.cur.Epoch = 1
	var ge, gs int
	g.Events, g.Series = countE{&ge}, countS{&gs}
	n := 1 + r.Intn(7)
	type st struct {
		lap     uint32
		d, e, v float64
		pit     bool
	}
	cs := make([]st, n)
	base := uint32(0)
	if chance(0.05) {
		base = math.MaxUint32 - 3
	}
	for i := range cs {
		cs[i] = st{lap: base, d: r.Float64() * 1000, v: 200 + r.Float64()*100}
		cs[i].e = cs[i].d / cs[i].v
	}
	now, src, fuel, energy := time.Duration(0), time.Duration(0), 80.0, 1.0
	session, player := domain.SessionID(1), domain.CarID(1)
	paused, situation := false, domain.DrivingSituationUnknown
	for k := range 400 {
		dt := []float64{0.05, 0.1, 0.12, 0.3}[r.Intn(4)]
		now += time.Duration(dt * 1e9)
		if chance(noise / 4) {
			now -= time.Duration(r.Intn(700)) * time.Millisecond
			now = max(now, 0)
		}
		if chance(0.01) {
			now += 600 * time.Millisecond
		}
		if !chance(0.05) && !paused {
			src += time.Duration(dt * 1e9)
		}
		if chance(0.02) {
			paused = !paused
		}
		if chance(0.005) {
			session++
		}
		if chance(0.005) {
			player = domain.CarID(1 + r.Intn(n+1))
		}
		if chance(0.02) {
			situation = domain.DrivingSituation(r.Intn(5))
		}
		if !paused {
			for i := range cs {
				c := &cs[i]
				if chance(0.005) {
					c.pit = !c.pit
				}
				c.v += r.Float64()*4 - 2
				c.d += c.v * dt
				c.e += dt
				if c.d >= 1000 {
					c.d -= 1000
					c.e = c.d / c.v
					if !chance(noise) {
						c.lap++
					}
				}
			}
			fuel -= dt * 0.7
			energy -= dt * 0.006
			if fuel < 5 || chance(0.004) {
				fuel, energy = min(fuel+30, 90), 1
			}
			energy = max(energy, 0)
		}
		o := domain.DefaultObservation()
		o.Origin.Source.Simulator = "lmu"
		if chance(noise / 5) {
			o.Origin.Source.Simulator = "acc"
		}
		o.Origin.ReceivedAt, o.Origin.SourceTime, o.Origin.HasSourceTime = now, src, !chance(0.02)
		if !o.Origin.HasSourceTime {
			o.Origin.SourceTime = 0
		}
		s := &o.State
		s.SourceState, s.DrivingSituation = domain.SourceStateLive, situation
		if paused {
			s.SourceState = domain.SourceStatePaused
		} else if chance(noise / 2) {
			s.SourceState = domain.SourceState(r.Intn(5))
		}
		s.Capabilities.DriverInputs, s.Capabilities.Fuel = domain.CapabilityFresh, domain.Capability(r.Intn(4))
		if chance(0.05) {
			s.Capabilities.DriverInputs = domain.CapabilityWithData
		}
		s.Session.ID = session
		s.Session.TrackLengthM, s.Session.ElapsedS = rel(1000.0), rel(src.Seconds())
		mess(&s.Session.TrackLengthM)
		mess(&s.Session.ElapsedS)
		if chance(0.5) {
			s.Session.LapsTotal = rel(uint32(r.Intn(40)))
		}
		if chance(0.3) {
			s.Flags = rel(make([]domain.Flag, r.Intn(3)))
		}
		if chance(0.01) {
			s.Flags = rel([]domain.Flag{{Kind: domain.FlagKind{Tag: domain.FlagKindYellow}}})
		}
		if chance(0.01) {
			s.Session.GamePhase = domain.PhaseFullCourseYellow
		}
		perm := r.Perm(n)
		for _, i := range perm {
			if chance(noise / 3) {
				continue
			}
			c := domain.Car{ID: domain.CarID(i + 1), Laps: rel(cs[i].lap), LapDistanceM: rel(cs[i].d), LapElapsedS: rel(cs[i].e), TrackTimeS: rel(cs[i].e), InPits: rel(cs[i].pit), Position: rel(uint32(i + 1))}
			if i%3 != 2 || chance(0.5) {
				c.Class = &domain.Class{ID: domain.ClassID(i % 2), Name: "x"}
			}
			if chance(0.7) {
				c.EstimatedLapS = rel(5.0 + float64(i%3)/4)
			}
			if chance(0.8) {
				c.BestLapS = rel(4.0 + float64(i)/10)
				c.BestSectorsS = []domain.Quality[float64]{rel(1.3), rel(1.4), est(1.1 + r.Float64())}
				for j := range c.BestSectorsS {
					mess(&c.BestSectorsS[j])
				}
			}
			gap := func(q *domain.Quality[domain.Gap], v float64) {
				switch r.Intn(6) {
				case 0, 1:
					*q = rel(domain.GapTime(v))
				case 2:
					*q = domain.Quality[domain.Gap]{Level: domain.QualityLevel(1 + r.Intn(3)), Value: domain.GapLaps(uint32(r.Intn(3)))}
				case 3:
					*q = old(domain.GapTime(v))
				}
				if chance(noise) {
					*q = est(domain.GapTime(nan))
				}
			}
			gap(&c.GapLeader, float64(i)*1.7+r.Float64())
			gap(&c.GapAhead, r.Float64()*3)
			gap(&c.GapClassLeader, float64(i)*1.1)
			gap(&c.GapClassAhead, r.Float64())
			for _, q := range []*domain.Quality[float64]{&c.LapDistanceM, &c.LapElapsedS, &c.TrackTimeS, &c.BestLapS, &c.RelativeS, &c.EstimatedLapS, &c.LastLapS, &c.RelativeTrendSPerLap} {
				mess(q)
			}
			if chance(noise) {
				c.Laps = domain.Quality[uint32]{Level: domain.QualityLevel(1 + r.Intn(3)), Value: cs[i].lap + uint32(r.Intn(3)) - 1}
			}
			if chance(noise) {
				c.Position = []domain.Quality[uint32]{{}, old(uint32(1)), est(uint32(1)), rel(uint32(math.MaxUint32)), rel(uint32(math.MaxUint32 - 1)), rel(uint32(2))}[r.Intn(6)]
			}
			if chance(noise) {
				c.ClassPosition = domain.Quality[uint32]{Level: domain.QualityLevel(1 + r.Intn(3)), Value: uint32(r.Intn(4))}
			}
			if chance(noise) {
				c.InPits = []domain.Quality[bool]{{}, old(true), est(true), est(false)}[r.Intn(4)]
			}
			s.Cars = append(s.Cars, c)
		}
		if chance(noise/8) && len(s.Cars) > 0 {
			s.Cars = append(s.Cars, s.Cars[0])
		}
		if !chance(noise / 3) {
			p := &domain.Player{Car: player}
			p.Fuel.LevelL, p.Fuel.Energy, p.Fuel.CapacityL = rel(fuel), rel(energy), rel(90.0)
			p.Telemetry.SpeedMps, p.Telemetry.Throttle = rel(r.Float64()), rel(r.Float64())
			for _, q := range []*domain.Quality[float64]{&p.Fuel.LevelL, &p.Fuel.Energy, &p.Fuel.CapacityL, &p.Telemetry.SpeedMps, &p.DeltaBestS, &p.DeltaLeaderS, &p.DeltaOptimalS, &p.Fuel.PerLapL, &p.Fuel.LapsLeft, &p.Fuel.LapProjectionL, &p.Stint.ElapsedS, &p.PitService.RefuelAddedL, &p.Fuel.EnergyPerLap} {
				mess(q)
			}
			s.Player = p
		}
		switch x := r.Float64(); {
		case x < 0.02:
			a := &script{}
			a.fail(domain.ErrDisconnected)
			_ = g.Step(a, now)
			ref.pubStale(domain.ReasonDisconnected)
			ref.tick(now)
			if ref.demand && ref.cur.Sequence != 0 {
				ref.demand = false
				ref.cur.Sequence++
			}
		case x < 0.05:
			g.SetDemandMask(1)
			_ = g.Step(&script{}, now)
			ref.demand = true
			ref.tick(now)
			if ref.cur.Sequence != 0 {
				ref.demand = false
				ref.cur.Sequence++
			}
		default:
			ok := ref.observe(&o)
			if (g.Observe(&o) == nil) != ok {
				t.Errorf("semilla %d foto %d: rechazo distinto", seed, k)
				return
			}
		}
		check := func(when string) bool {
			d1, o1 := g.FreshnessDeadline()
			d2, o2 := ref.deadline()
			a, b := changed(*g.snapshot()), changed(ref.cur)
			if (!equalPhotos(a, b) && dump(a) != dump(b)) || o1 != o2 || (o1 && d1 != d2) || g.reason != ref.reason || ge != ref.events || gs != ref.series {
				t.Errorf("semilla %d foto %d %s: plazo %v/%v motivo %v/%v\nGO   %s\nRUST %s", seed, k, when, d1, d2, g.reason, ref.reason, dump(a), dump(b))
				return false
			}
			return true
		}
		if !check("observe") {
			return
		}
		h[1]++
		cs0 := &g.snapshot().State
		if p := cs0.Player; p != nil {
			if p.DeltaBestS.Level == domain.QualityEstimated {
				h[2]++
			}
			if p.Fuel.PerLapL.Level == domain.QualityEstimated {
				h[3]++
			}
			if p.Stint.Laps.Level == domain.QualityEstimated {
				h[4]++
			}
		}
		for _, c := range cs0.Cars {
			if c.RelativeTrendSPerLap.Level == domain.QualityEstimated {
				h[5]++
				break
			}
		}
		if cs0.SourceState == domain.SourceStateStale {
			h[7]++
		}
		if cs0.SourceState == domain.SourceStatePaused {
			h[8]++
		}
		if chance(0.3) {
			at := now + time.Duration(r.Intn(600))*time.Millisecond
			g.Tick(at)
			ref.tick(at)
			if !check("tick") {
				return
			}
		}
	}
}
