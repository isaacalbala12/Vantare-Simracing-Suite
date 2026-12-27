package main

// El motor dentro de las carreras de la revisión 11, con los defectos de LMU:
// contador adelantado o atrasado, fotos perdidas, garaje, posiciones tarde y
// Vantare abierto en cualquier momento. Muchas semillas, por partes:
//
//	VANTARE_SEMILLAS=400 VANTARE_ESTRATEGIA_PARTE=0/4 go test ./cmd/lmu-simulado -run EstrategiaDefectos -v

import (
	"math"
	"math/rand/v2"
	"sort"
	"sync"
	"testing"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/livestrategy"
	"vantare/core/internal/lmu"
)

type reasonCount struct {
	mu sync.Mutex
	n  map[string]int
}

func (c *reasonCount) log(t *testing.T, title string) {
	var keys []string
	for k := range c.n {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(a, b int) bool { return c.n[keys[a]] > c.n[keys[b]] })
	for _, k := range keys {
		t.Logf("%s: %d fotos, %s", title, c.n[k], k)
	}
}

func TestEstrategiaDefectos(t *testing.T) {
	silences := &reasonCount{n: map[string]int{}}
	score := scoreAll(t, strategySeeds(t, 12), func(seed uint64) (strategyScore, error) {
		return defectiveRace(seed, silences)
	})
	t.Log(&score)
	silences.log(t, "sin consejo")
	strategyFailures(t, &score)
}

func defectiveRace(seed uint64, silences *reasonCount) (strategyScore, error) {
	r := r11Nueva(seed, r11Ajustes{})
	rng := rand.New(rand.NewPCG(seed, 5))
	byLaps, energy := seed%3 == 0, seed%2 == 0
	meter := strategyMeter{reserveLaps: .25, fuelOnly: true} // la energía va con los litros
	me := &r.coches[r.jugador]
	limit := r.abre + r.dura*(.7+.25*rng.Float64())
	lapLimit := int32(6 + rng.IntN(7))
	engine := livestrategy.New(quarterLap)
	nucleus := core.New(1)
	defer nucleus.Close()
	events := make([]lmu.ReplayEvent, 0, int(3*(r.abre+r.dura)/r11Paso))
	events = events[:cap(events)]
	source := lmu.NewReplay("1.4.2.0", events)
	k, cut := 0, 0
	var photo domain.Photo
	var used, veShown float64
	litres := me.litros
	crossings := make([]float64, len(r.coches))
	flag, neutralLap, laps := 0.0, false, 0
	eventEnds, event, lastCut := -1.0, "", -1e9
	opened := -1
	for r.t < 3*(r.abre+r.dura) {
		leader := r.orden[0]
		r.paso()
		classified := r.pasos%r11Scoring == 0
		if classified || r.rapidas {
			r.escribir(classified)
			if classified {
				if byLaps {
					escribirI32(r.b, 1716, lapLimit)
				} else {
					escribirF64(r.b, 1708, limit)
				}
			}
		}
		used += max(0, litres-me.litros)
		litres = me.litros
		neutralLap = neutralLap || r.fase == 6
		if flag == 0 && r.coches[leader].cruce != crossings[leader] && r.verde > 0 &&
			(!byLaps && r.t >= limit || byLaps && math.Floor(r.coches[leader].s/r.largo) >= float64(lapLimit)) {
			flag = r.coches[leader].cruce
		}
		for i := range r.coches {
			crossings[i] = r.coches[i].cruce
		}
		if now := int(math.Floor(me.s / r.largo)); now > laps {
			laps = now
			meter.lap([2]float64{used, 0}, neutralLap)
			neutralLap = r.fase == 6
			if flag > 0 && me.cruce >= flag {
				break
			}
		}
		if r.t < r.abre || !classified && !r.rapidas {
			continue
		}
		at := seconds(math.Round(r.t*1000) / 1000)
		for cut < len(r.cortes) && r.t >= r.cortes[cut][1] {
			cut++
		}
		if cut < len(r.cortes) && r.t >= r.cortes[cut][0] {
			nucleus.Tick(at)
			lastCut = r.t
		} else {
			events[k] = lmu.ReplayEvent{Kind: lmu.ReplayEventShm, At: at, Frame: r.b}
			k++
			if err := nucleus.Step(source, at); err != nil {
				return strategyScore{}, err
			}
		}
		if !classified {
			continue
		}
		nucleus.Latest(&photo)
		if car := photo.State.PlayerCar(); car != nil { // el piloto sale de cualquier clase
			car.Class = &domain.Class{Name: "LMP2"}
			if energy {
				car.Class.Name = "LMGT3"
			}
		}
		if energy && photo.State.Player != nil {
			if r.pasos%(5*r11Scoring) == 0 { // la REST va por su cuenta y baila
				veShown = min(1, me.litros/me.cap+.002*rng.Float64())
			}
			photo.State.Player.Fuel.Energy = domain.Reliable(veShown)
		}
		advice := engine.Update(&photo.Snapshot, at)
		switch {
		case me.enBoxes:
			event, eventEnds = "boxes", r.t+r.largo/r.v0
		case r.fase == 6:
			event, eventEnds = "neutral", r.t+r.largo/r.v0
		case r.t-lastCut < 1:
			event, eventEnds = "corte", r.t+5
		case r.t-me.tocadoVuelta < 1:
			event, eventEnds = "trompo", r.t+r.largo/r.v0
		case r.t > eventEnds:
			event = ""
		case event == "neutral":
			event = "tras neutral"
		}
		if r.fase < 5 || me.s < 0 {
			continue
		}
		if opened < 0 {
			opened = laps
		}
		m := strategyMoment{at: r.t, laps: laps, used: [2]float64{used}, level: [2]float64{me.litros}, event: event,
			pits: me.enBoxes, warmup: laps < max(2, opened+5), advice: advice}
		meter.seen = append(meter.seen, m)
		if !m.pits && !m.warmup && advice.Shown() == "" {
			silences.mu.Lock()
			silences.n[advice.Reason]++
			silences.mu.Unlock()
		}
	}
	if len(meter.lapUsed) < 2 {
		return strategyScore{}, nil
	}
	return meter.score(), nil
}
