package livestrategy

import (
	"fmt"
	"math/rand/v2"
	"os"
	"sort"
	"strconv"
	"testing"
)

// r13Base es una carrera limpia al azar; cada familia le añade un ataque.
func r13Base(seed uint64) (r13Race, *rand.Rand) {
	rng := rand.New(rand.NewPCG(seed, 77))
	u := func(a, b float64) float64 { return a + (b-a)*rng.Float64() }
	r := r13Race{seed: seed, dur: u(1500, 9000), pace: u(75, 230), noise: .03, paceNoise: .01, wet: .88}
	r.stint = u(9, 34)
	if seed%2 == 0 {
		r.laps = max(8, int(r.dur/r.pace))
	}
	for i := range 1 + rng.IntN(3) {
		r.rivals = append(r.rivals, r13Rival{pace: r.pace * u(.8, 1.02), ahead: .1 + .02*float64(i)})
	}
	return r, rng
}

type r13Family struct {
	name string
	edit func(*r13Race, *rand.Rand)
}

func r13Spans(r *r13Race, g *rand.Rand, n int, low, high float64) (out [][2]float64) {
	for range n {
		at := r.dur * g.Float64()
		out = append(out, [2]float64{at, at + low + (high-low)*g.Float64()})
	}
	return out
}

var r13Families = []r13Family{
	{"limpia", func(*r13Race, *rand.Rand) {}},
	{"consumo que crece", func(r *r13Race, g *rand.Rand) { r.growth = .002 + .004*g.Float64() }},
	{"líder que mejora", func(r *r13Race, g *rand.Rand) {
		r.laps = 0
		for i := range r.rivals {
			r.rivals[i].better = .01 + .03*g.Float64()
		}
	}},
	{"líder que se retira", func(r *r13Race, g *rand.Rand) {
		r.laps = 0
		r.rivals = append(r.rivals, r13Rival{pace: r.pace * .8, ahead: .3, retires: r.dur * (.5 + .52*g.Float64())})
	}},
	{"última vuelta del líder lenta", func(r *r13Race, g *rand.Rand) {
		r.laps = 0
		r.rivals = []r13Rival{{pace: r.pace * .85, ahead: .3, endSlow: 60 + 240*g.Float64()}}
	}},
	{"ahorra y vuelve a gastar", func(r *r13Race, g *rand.Rand) {
		from := 2 + g.IntN(8)
		r.save = [2]int{from, from + 4 + g.IntN(12)}
	}},
	{"lluvia que va y viene", func(r *r13Race, g *rand.Rand) { r.rains = r13Spans(r, g, 1+g.IntN(4), 100, 1500) }},
	{"amarillas en cadena", func(r *r13Race, g *rand.Rand) { r.yellows = r13Spans(r, g, 1+g.IntN(5), 60, 700) }},
	{"amarilla al final", func(r *r13Race, g *rand.Rand) {
		at := r.dur - r.pace*4*g.Float64()
		r.yellows = [][2]float64{{at, at + 100 + 400*g.Float64()}}
	}},
	{"repostaje parcial", func(r *r13Race, g *rand.Rand) { r.partial = 3 + g.IntN(8) }},
	{"cambio de piloto +6 %", func(r *r13Race, g *rand.Rand) { r.driver, r.partial = 1.06, 4+g.IntN(8) }},
	{"paso por boxes", func(r *r13Race, g *rand.Rand) { r.through = 3 + g.IntN(10) }},
	{"garaje a mitad", func(r *r13Race, g *rand.Rand) { r.garage = 3 + g.IntN(10) }},
	{"fotos perdidas 1-20 s", func(r *r13Race, g *rand.Rand) { r.losses = r13Spans(r, g, 20, 1, 20) }},
	{"contador adelantado", func(r *r13Race, g *rand.Rand) { r.early = .5 + 2*g.Float64(); r.step = .5 }},
	{"sin longitud y contador adelantado", func(r *r13Race, g *rand.Rand) { r.early, r.noLength, r.step = 1.5, true, .5 }},
	{"energía virtual limita", func(r *r13Race, g *rand.Rand) { r.ve = .8 + .15*g.Float64() }},
	{"abierto a mitad", func(r *r13Race, g *rand.Rand) { r.open = .2 + .6*g.Float64() }},
	{"para en cualquiera de la ventana", func(r *r13Race, g *rand.Rand) { r.sooner = g.Float64() }},
	{"para en la primera", func(r *r13Race, g *rand.Rand) { r.sooner = 1 }},
	{"reserva del Hub", func(r *r13Race, g *rand.Rand) {
		if g.IntN(2) == 0 {
			r.config.Fuel = Reserve{Laps: .5 + 2*g.Float64()}
		} else {
			r.config.Fuel = Reserve{Amount: 1 + 20*g.Float64()}
		}
	}},
	{"24 horas", func(r *r13Race, g *rand.Rand) {
		if r.laps > 0 {
			r.laps = int(86400 / r.pace)
		}
		r.dur, r.step = 86400, 5
		r.rains, r.yellows = r13Spans(r, g, 5, 300, 9000), r13Spans(r, g, 6, 200, 1500)
	}},
	{"todo a la vez", nil},
}

func r13Make(f r13Family, seed uint64) r13Race {
	r, g := r13Base(seed)
	if f.edit != nil {
		f.edit(&r, g)
		return r
	}
	for _, i := range g.Perm(18)[:2+g.IntN(4)] { // sin las dos últimas
		if i != 16 {
			r13Families[i].edit(&r, g)
		}
	}
	return r
}

// TestRevision13Medida no afirma nada: enseña la tabla del informe.
//
//	VANTARE_R13=200 go test ./internal/livestrategy -run Revision13Medida -v
func TestRevision13Medida(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("VANTARE_R13"))
	if n == 0 {
		t.Skip("VANTARE_R13=semillas por familia")
	}
	for _, f := range r13Families {
		t.Run(f.name, func(t *testing.T) {
			t.Parallel()
			var dry, blind, falseRaces, windowRaces, rescues, flips, stops int
			var worst, window, hours, quiet float64
			changes, extra := 0, 0
			silent, photos := 0, 0
			odd := map[string]int{}
			kinds := map[Change]int{}
			var examples []string
			for seed := range uint64(n) {
				r := r13Make(f, seed+1)
				s := r13Run(r)
				dry, blind, rescues, flips, stops = dry+s.dry, blind+s.dryBlind, rescues+s.rescue, flips+s.flips, stops+s.stops
				hours, quiet, changes = hours+s.hours, quiet+s.quiet, changes+s.changes
				if s.extra > 0 {
					extra++
				}
				silent, photos = silent+s.silent, photos+s.photos
				if s.falseRuns > 0 {
					falseRaces++
				}
				if s.windowBad > 0 {
					windowRaces++
				}
				worst, window = max(worst, s.worst), max(window, s.windowWorst)
				for k, v := range s.kinds {
					kinds[k&-k] += v // si coinciden varios, el más grave
				}
				if s.broken > 0 {
					odd["la parada no quitó la prometida"]++
				}
				for k := range s.odd {
					odd[k]++
				}
				if s.dry+s.dryBlind > 0 && len(examples) < 3 {
					examples = append(examples, fmt.Sprintf("  TIRADO %v\n     %s | %s", r, s.fact, s.firstFalse))
				} else if s.falseRuns > 0 && len(examples) < 2 {
					examples = append(examples, fmt.Sprintf("  %v\n     %s", r, s.firstFalse))
				}
			}
			keys := make([]string, 0, len(odd))
			for k := range odd {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			text := ""
			for _, k := range keys {
				text += fmt.Sprintf(" · %s %d", k, odd[k])
			}
			t.Logf("%s: %d carreras, tirado %d (sin consejo %d), rescate %d, «llegas» falso en %d (peor %.2f v), ventana inalcanzable en %d (peor %.2f v), llegas↔no llegas %.2f/h, todo lo percibido sin eventos %.2f/h, mudo %.1f %%, paradas %d, con alguna de más %d\n  raras (carreras):%s\n  cambios por hora: esta vuelta %.2f, ventana %.2f, aviso %.2f, aparece %.2f",
				f.name, n, dry, blind, rescues, falseRaces, worst, windowRaces, window, float64(flips)/hours, float64(changes)/quiet, 100*float64(silent)/float64(max(1, photos)), stops, extra, text,
				float64(kinds[ChangeNow])/quiet, float64(kinds[ChangeWindow])/quiet, float64(kinds[ChangeAlert])/quiet, float64(kinds[ChangeVisible])/quiet)
			for _, e := range examples {
				t.Log(e)
			}
		})
	}
}
