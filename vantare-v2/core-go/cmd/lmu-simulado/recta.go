package main

// lmu-simulado recta: cuánto espera una frase que no corre prisa en cada
// circuito, con las frenadas que aprende la radio de verdad.

import (
	"fmt"
	"io"
	"math"
	"slices"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/engineer"
)

const (
	rectaPaso = 0.05
	// plazoRecta es lo que la radio espera un hueco antes de hablar en curva.
	plazoRecta = 7.0
)

// vueltaMedida es una vuelta del piloto a paso fijo y las frenadas aprendidas.
type vueltaMedida struct {
	perfil *perfil
	puntos []pedales
	mapa   engineer.BrakingMap
}

func medirVuelta(p *perfil) *vueltaMedida {
	m := &vueltaMedida{perfil: p}
	foto := &domain.Snapshot{Epoch: 1}
	foto.State.SourceState = domain.SourceStateLive
	foto.State.Player = &domain.Player{Car: 1}
	foto.State.Cars = []domain.Car{{ID: 1, InPits: domain.Reliable(false)}}
	foto.State.Session.TrackLengthM = domain.Reliable(p.largo)
	e := pedales{s: p.largo - 1, v: p.v[len(p.v)-1]}
	for k := 0; e.s < 3*p.largo; k++ {
		e = p.paso(e, rectaPaso, puntaMps)
		foto.Sequence++
		foto.State.Cars[0].LapDistanceM = domain.Reliable(math.Mod(e.s, p.largo))
		t := &foto.State.Player.Telemetry
		t.SpeedMps, t.Brake, t.Throttle = domain.Reliable(e.v), domain.Reliable(e.freno), domain.Reliable(e.gas)
		m.mapa.Observe(foto, time.Duration(k)*50*time.Millisecond)
		if e.s >= 2*p.largo {
			m.puntos = append(m.puntos, e)
		}
	}
	return m
}

func (m *vueltaMedida) en(i int) pedales { return m.puntos[i%len(m.puntos)] }

func frenando(e pedales) bool { return e.freno > 0.1 }

// regla dice si una frase de d segundos puede empezar en el punto i, pedida
// hace espero segundos.
type regla struct {
	nombre  string
	empieza func(m *vueltaMedida, i int, d, espero float64) bool
}

func zonas(m *vueltaMedida, s, v float64, d time.Duration, reserva, margen float64) bool {
	largo := m.perfil.largo
	alrededor := func(x float64) float64 { return math.Mod(math.Mod(x, largo)+largo, largo) }
	aqui := alrededor(s)
	for _, z := range m.mapa.Zones() {
		if alrededor(aqui-z[0]) <= alrededor(z[1]-z[0]) || alrededor(z[0]-aqui) < (v+reserva)*d.Seconds()+margen {
			return false
		}
	}
	return true
}

func segundos(d float64) time.Duration { return time.Duration(d * float64(time.Second)) }

// acabaLimpia: ni empieza ni acaba pisando el freno; la salida de curva vale.
func acabaLimpia(m *vueltaMedida, i int, d float64) bool {
	return !frenando(m.en(i)) && !frenando(m.en(i+int(d/rectaPaso)))
}

// deAyer es la regla anterior: fuera de la frenada entera (hasta volver a ir a
// fondo) y con (v+10)·d+50 m hasta la siguiente.
func deAyer(m *vueltaMedida, i int, d, _ float64) bool {
	return zonas(m, m.en(i).s, m.en(i).v, segundos(d), 10, 50)
}

// puesta es la de la radio de hoy: su margen de verdad, el plazo y el freno.
func puesta(m *vueltaMedida, i int, d, espero float64) bool {
	e := m.en(i)
	return !frenando(e) && (espero >= plazoRecta || m.mapa.Fits(math.Mod(e.s, m.perfil.largo), e.v, segundos(d)))
}

func conPlazo(base func(*vueltaMedida, int, float64, float64) bool) func(*vueltaMedida, int, float64, float64) bool {
	return func(m *vueltaMedida, i int, d, espero float64) bool {
		return !frenando(m.en(i)) && (espero >= plazoRecta || base(m, i, d, espero))
	}
}

var reglas = []regla{
	{"de ayer", deAyer},
	{"de ayer + plazo 7 s + nunca frenando", conPlazo(deAyer)},
	{"margen v·d+25 m, sin plazo", func(m *vueltaMedida, i int, d, _ float64) bool {
		return m.mapa.Fits(math.Mod(m.en(i).s, m.perfil.largo), m.en(i).v, segundos(d))
	}},
	{"solo no empezar ni acabar frenando", func(m *vueltaMedida, i int, d, _ float64) bool { return acabaLimpia(m, i, d) }},
	{"PUESTA: v·d+25 m + plazo 7 s + nunca frenando", puesta},
}

type medida struct {
	hueco, mediana, p95, maxima float64
	enCurva, pisa               float64 // % que sale por plazo; % que se solapa con una frenada
}

func medir(m *vueltaMedida, r regla, d float64) medida {
	var esperas []float64
	var res medida
	n := len(m.puntos)
	for i := 0; i < n; i += 4 { // una petición cada 0,2 s de vuelta
		if r.empieza(m, i, d, 0) {
			res.hueco++
		}
		k := 0
		for ; k < 2*n && !r.empieza(m, i+k, d, float64(k)*rectaPaso); k++ {
		}
		espero := float64(k) * rectaPaso
		esperas = append(esperas, espero)
		if espero >= plazoRecta {
			res.enCurva++
		}
		for j := range int(d / rectaPaso) {
			if frenando(m.en(i + k + j)) {
				res.pisa++
				break
			}
		}
	}
	slices.Sort(esperas)
	total := float64(len(esperas))
	res.hueco, res.enCurva, res.pisa = 100*res.hueco/total, 100*res.enCurva/total, 100*res.pisa/total
	res.mediana, res.p95, res.maxima = esperas[len(esperas)/2], esperas[len(esperas)*95/100], esperas[len(esperas)-1]
	return res
}

var clipsMedidos = []float64{1.5, 2.0, 2.7}

func radioRecta(salida io.Writer) error {
	var vueltas []*vueltaMedida
	fmt.Fprintln(salida, "| circuito | vuelta simulada | % frenando | % a fondo | frenadas |\n|---|---|---|---|---|")
	for _, pista := range pistasDelMapa {
		p, err := perfilDe(pista.fichero)
		if err != nil {
			return err
		}
		m := medirVuelta(p)
		freno, fondo := 0.0, 0.0
		for _, e := range m.puntos {
			if frenando(e) {
				freno++
			}
			if e.gas > 0.9 {
				fondo++
			}
		}
		n := float64(len(m.puntos))
		fmt.Fprintf(salida, "| %s | %d:%04.1f | %.0f | %.0f | %d |\n", p.nombre, int(p.vueltaSegs)/60, math.Mod(p.vueltaSegs, 60), 100*freno/n, 100*fondo/n, len(m.mapa.Zones()))
		vueltas = append(vueltas, m)
	}
	fmt.Fprintln(salida, "\nPeor circuito y mediana de circuitos.\n\n| regla | clip | % con hueco (peor / med) | espera mediana (med) | p95 (med / peor) | máxima (peor) | % sale en curva | % pisa frenada |\n|---|---|---|---|---|---|---|---|")
	mediana := func(x []float64) float64 { x = slices.Clone(x); slices.Sort(x); return x[len(x)/2] }
	for _, r := range reglas {
		for _, d := range clipsMedidos {
			var hueco, med, p95, maxima, curva, pisa []float64
			for _, m := range vueltas {
				x := medir(m, r, d)
				hueco, med, p95 = append(hueco, x.hueco), append(med, x.mediana), append(p95, x.p95)
				maxima, curva, pisa = append(maxima, x.maxima), append(curva, x.enCurva), append(pisa, x.pisa)
			}
			fmt.Fprintf(salida, "| %s | %.1f s | %.0f / %.0f | %.1f s | %.1f / %.1f s | %.1f s | %.0f | %.0f |\n", r.nombre, d,
				slices.Min(hueco), mediana(hueco), mediana(med), mediana(p95), slices.Max(p95), slices.Max(maxima), mediana(curva), mediana(pisa))
		}
	}
	return nil
}
