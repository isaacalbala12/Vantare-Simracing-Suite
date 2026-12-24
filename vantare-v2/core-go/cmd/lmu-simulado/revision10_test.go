package main

// Revisión 10: la carrera simulada con las imperfecciones de LMU (contador que
// llega antes o después que la distancia, distancia fuera de [0, L], fotos
// perdidas, posiciones y diferencias nativas atrasadas) contra la verdad.

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"testing"

	"vantare/core/internal/domain"
)

// rev10Fallos son las imperfecciones de una carrera. El valor cero es la limpia.
type rev10Fallos struct {
	contador   func(i int) float64 // segundos: + llega tarde, − llega pronto
	fuera      bool                // en meta, una foto con la distancia en L+4 m
	perdidas   func(at float64) bool
	posiciones int // fotos de retraso de la clasificación
	nativo     func(at float64, imagen []byte, fila, i int)
	sinInicio  bool // mLapStartET a 0
	salida     bool // la primera pasada por meta es la del semáforo y no suma
}

type rev10Campo struct {
	fotos, huecos, parpadeos, malos int
	salto, error                    float64
	donde, dondeError               string
	peorRacha                       int // fotos seguidas mal
	dondeRacha                      string
	cambios                         int // segundos <-> vueltas
}

type rev10Previo struct {
	v      float64
	vuelta bool
	ok     bool
	racha  int
	huecos int // fotos de hueco desde el último valor
	visto  bool
	at     float64 // última foto en que se midió
}

type rev10Medida struct {
	campos map[string]*rev10Campo
	previo map[string]*rev10Previo
}

func (m *rev10Medida) anotar(campo, quien string, at, v float64, vuelta, ok bool, verdad float64, verdadVuelta bool, margen float64) {
	c := m.campos[campo]
	if c == nil {
		c = &rev10Campo{}
		m.campos[campo] = c
	}
	k := campo + quien
	p := m.previo[k]
	if p == nil {
		p = &rev10Previo{}
		m.previo[k] = p
	}
	if at-p.at > 0.5 { // esta pareja no se medía en la foto anterior
		*p = rev10Previo{}
	}
	p.at = at
	c.fotos++
	if !ok {
		c.huecos++
		p.huecos++
		p.ok = false
		return
	}
	if p.visto {
		if p.huecos > 0 && p.huecos <= 10 {
			c.parpadeos++
		}
		if p.huecos == 0 {
			if p.vuelta != vuelta {
				c.cambios++
			} else if d := math.Abs(v - p.v); d > c.salto {
				c.salto, c.donde = d, fmt.Sprintf("t=%.1f %s %.1f→%.1f (verdad %.1f)", at, quien, p.v, v, verdad)
			}
		}
	}
	malo := vuelta != verdadVuelta
	if !malo {
		d := math.Abs(v - verdad)
		malo = d > margen
		if d > c.error {
			c.error, c.dondeError = d, fmt.Sprintf("t=%.1f %s enseña %.1f, verdad %.1f", at, quien, v, verdad)
		}
	}
	if malo {
		c.malos++
		p.racha++
		if p.racha > c.peorRacha {
			c.peorRacha, c.dondeRacha = p.racha, fmt.Sprintf("t=%.1f %s enseña %.1f, verdad %.1f", at, quien, v, verdad)
		}
	} else {
		p.racha = 0
	}
	p.v, p.vuelta, p.ok, p.visto, p.huecos = v, vuelta, true, true, 0
}

func (m *rev10Medida) String() string {
	var b strings.Builder
	var claves []string
	for k := range m.campos {
		claves = append(claves, k)
	}
	sort.Strings(claves)
	for _, k := range claves {
		c := m.campos[k]
		fmt.Fprintf(&b, "\n%-14s fotos %d huecos %d parpadeos %d malos %d s<->v %d salto %.2f [%s] error %.2f [%s] racha %.1f s [%s]",
			k, c.fotos, c.huecos, c.parpadeos, c.malos, c.cambios, c.salto, c.donde, c.error, c.dondeError, float64(c.peorRacha)/5, c.dondeRacha)
	}
	return b.String()
}

// rev10Correr mide todos los campos de todos los coches desde el segundo dado.
func rev10Correr(t *testing.T, r *carrera, segundos int, desde float64, f rev10Fallos, extra func(at float64, s *domain.State)) *rev10Medida {
	t.Helper()
	largo := r.p.pista.largo
	m := &rev10Medida{campos: map[string]*rev10Campo{}, previo: map[string]*rev10Previo{}}
	var cola [][]int
	fuera := make([]float64, len(r.coches))
	verCarrera10(t, r, segundos, f.perdidas, func(at float64, imagen []byte) {
		puestos := make([]int, len(r.coches))
		for i := range r.coches {
			puestos[i] = r.coches[i].posicion
		}
		cola = append(cola, puestos)
		if len(cola) > f.posiciones+1 {
			cola = cola[1:]
		}
		for i := range r.coches {
			c, fila := &r.coches[i], scoringBase+i*scoringStride
			vueltas := math.Floor(c.s / largo)
			en := c.s - vueltas*largo
			if f.contador != nil {
				d := f.contador(i)
				if d > 0 && r.reloj-c.inicioVuelta < d {
					vueltas--
				}
				if d < 0 && c.v > 1 && (largo-en)/c.v < -d {
					vueltas++
				}
			}
			if f.fuera && en < 20 && fuera[i] != vueltas {
				fuera[i] = vueltas // la foto del cruce aún no ha dado la vuelta
				vueltas, en = vueltas-1, largo+4
			}
			if f.salida {
				vueltas = max(0, vueltas-1)
				imagen[1740] = domain.PhaseGreen
			}
			escribirI16(imagen, fila+100, int16(vueltas))
			escribirF64(imagen, fila+104, en)
			imagen[fila+199] = byte(cola[0][i])
			if f.sinInicio {
				escribirF64(imagen, fila+256, 0)
			}
			if f.nativo != nil {
				f.nativo(at, imagen, fila, i)
			}
		}
	}, func(at float64, s *domain.State) {
		if extra != nil {
			extra(at, s)
		}
		if at < desde {
			return
		}
		yo := &r.coches[r.jugador]
		clases := map[string][]int{}
		for i := range r.coches {
			clases[r.coches[i].clase] = append(clases[r.coches[i].clase], i)
		}
		delante := map[int]int{}
		lider := map[string]int{}
		for k, lista := range clases {
			sort.Slice(lista, func(a, b int) bool { return r.coches[lista[a]].posicion < r.coches[lista[b]].posicion })
			lider[k] = lista[0]
			for n := 1; n < len(lista); n++ {
				delante[lista[n]] = lista[n-1]
			}
		}
		for i := range s.Cars {
			c, o := &s.Cars[i], &r.coches[i]
			if v, ok := c.LapElapsedS.Current(); true {
				m.anotar("cronometro", o.conductor, at, v, false, ok, r.reloj-o.inicioVuelta, false, 0.3)
			}
			if i != r.jugador && o.estado < entrando {
				metros := math.Remainder(o.s-yo.s, largo)
				g, ok := c.RelativeS.Current()
				if ok && math.Abs(metros) > largo/4 && math.Signbit(metros) != math.Signbit(g) {
					metros -= math.Copysign(largo, metros)
				}
				if ok && math.Abs(metros) < 0.35*largo {
					m.anotar("relativo_s", o.conductor, at, g, false, ok, (r.tiempoEn(math.Mod(o.s, largo))-r.tiempoEn(math.Mod(yo.s, largo)))/yo.ritmo, false, 1e9)
				} else {
					delete(m.previo, "relativo_s"+o.conductor)
				}
				v, ok := c.RelativeLaps.Current()
				m.anotar("relativo_vtas", o.conductor, at, float64(v), false, ok, math.Round((o.s-yo.s-metros)/largo), false, 0.5)
			}
			for _, x := range []struct {
				campo string
				q     domain.Quality[domain.Gap]
				otro  int
			}{{"clase_lider", c.GapClassLeader, lider[o.clase]}, {"clase_delante", c.GapClassAhead, -1}} {
				if x.otro < 0 {
					d, hay := delante[i]
					if !hay {
						continue
					}
					x.otro = d
				}
				if x.otro == i {
					delete(m.previo, x.campo+o.conductor)
					continue
				}
				l := &r.coches[x.otro]
				k := l.conductor + ">" + o.conductor // un par nuevo no es un salto
				g, ok := x.q.Current()
				v := g.Seconds
				if g.Kind != domain.GapKindTime {
					v = float64(g.Count)
				}
				dv := math.Floor((l.s - o.s) / largo)
				verdad := dv
				if dv < 1 {
					verdad = r.reloj - l.pasoPor(o.s, r.reloj)
				}
				m.anotar(x.campo, k, at, v, g.Kind != domain.GapKindTime, ok, verdad, dv >= 1, 1)
			}
		}
		if s.Player != nil {
			f := &s.Player.Fuel
			for campo, q := range map[string]domain.Quality[float64]{"litros_vuelta": f.PerLapL, "vueltas_quedan": f.LapsLeft, "previsto": f.LapProjectionL} {
				v, ok := q.Current()
				m.anotar(campo, "yo", at, v, false, ok, v, false, 1)
			}
		}
	})
	return m
}

// verCarrera10 es verCarrera con fotos que no llegan.
func verCarrera10(t *testing.T, r *carrera, segundos int, perdidas func(float64) bool, retocar func(float64, []byte), ver func(float64, *domain.State)) {
	t.Helper()
	verCarreraSi(t, r, segundos, func(at float64) bool { return perdidas == nil || !perdidas(at) }, retocar, ver)
}
