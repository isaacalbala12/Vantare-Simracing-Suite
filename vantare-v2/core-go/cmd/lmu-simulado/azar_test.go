package main

// Carrera con defectos al azar, todos a la vez, contra la verdad del simulador.
// La batería pasa unas pocas semillas; para muchas:
//
//	VANTARE_SEMILLAS=500 go test ./cmd/lmu-simulado -run Azar
//
// y para repetir una: VANTARE_SEMILLA=123.

import (
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"strconv"
	"testing"

	"vantare/core/internal/domain"
)

type ausencia struct {
	desde, hasta float64
	garaje       bool // si no, desconectado
}

func TestAzar(t *testing.T) {
	p, err := cargarPlantilla("../../../testdata/rust-port/lmu47-high-rate-60s.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	semillas := []uint64{1, 2, 3, 4, 5, 6}
	if n, err := strconv.Atoi(os.Getenv("VANTARE_SEMILLAS")); err == nil {
		semillas = semillas[:0]
		for i := range n {
			semillas = append(semillas, uint64(i+1))
		}
	}
	if one, err := strconv.ParseUint(os.Getenv("VANTARE_SEMILLA"), 10, 64); err == nil {
		semillas = []uint64{one}
	}
	for _, semilla := range semillas {
		t.Run(fmt.Sprint(semilla), func(t *testing.T) {
			t.Parallel()
			carreraAlAzar(t, p, semilla)
		})
	}
}

func carreraAlAzar(t *testing.T, p *plantilla, semilla uint64) {
	azar := rand.New(rand.NewPCG(semilla, 10))
	entre := func(a, b float64) float64 { return a + (b-a)*azar.Float64() }
	r := nuevaCarrera(p, semilla, 10)
	largo := r.p.pista.largo
	salida, conFase, conInicio := azar.IntN(3) == 0, azar.IntN(2) == 0, azar.IntN(2) == 0
	if salida {
		rev9Salida(r)
		if azar.IntN(2) == 0 {
			for i := range r.coches {
				r.coches[i].v = 0
			}
		}
	}
	// Vantare se abre en cualquier momento: antes, en, o bien entrada la carrera.
	arranque := []float64{0, entre(0, 20), entre(20, 300), entre(300, 900)}[azar.IntN(4)]
	for range int(arranque * 60) {
		r.avanzar()
	}
	const segundos = 9 * 60
	n := len(r.coches)
	contador := make([]float64, n)
	for i := range contador {
		contador[i] = entre(-2, 2)
	}
	ausentes := map[int]ausencia{}
	for range 3 + azar.IntN(5) {
		i := azar.IntN(n)
		if i != r.jugador {
			desde := entre(20, segundos-60)
			ausentes[i] = ausencia{desde, desde + entre(3, 90), azar.IntN(2) == 0}
		}
	}
	var perdidas [][2]float64
	for at := entre(5, 60); at < segundos; at += entre(5, 90) {
		perdidas = append(perdidas, [2]float64{at, at + entre(0.2, 5)})
	}
	perdida := func(at float64) bool {
		for _, x := range perdidas {
			if at >= x[0] && at < x[1] {
				return true
			}
		}
		return false
	}
	posicionesTarde := azar.IntN(2) == 0
	caso := fmt.Sprintf("semilla %d (salida %v, fase %v, mLapStartET %v, arranque %.0f s, posiciones tarde %v)",
		semilla, salida, conFase, conInicio, arranque, posicionesTarde)

	// tocado[i] es cuándo dejó de estar en pista por última vez.
	tocado := make([]float64, n)
	for i := range tocado {
		tocado[i] = -1e9
	}
	var anteriores []byte
	var at float64
	var huecosCrono, fotosCrono, huecosPrevisto, fotosPrevisto, medidas, clases int
	litros := r.coches[r.jugador].gasto * largo
	verCarreraSi(t, r, segundos, func(at float64) bool { return !perdida(at) }, func(ahora float64, imagen []byte) {
		at = ahora
		puestos := make([]byte, n)
		for i := range n {
			c, fila := &r.coches[i], scoringBase+i*scoringStride
			puestos[i] = imagen[fila+199]
			if posicionesTarde && anteriores != nil {
				imagen[fila+199] = anteriores[i]
			}
			if a, ok := ausentes[i]; ok && a.garaje && at >= a.desde && at < a.hasta {
				// Al garaje: aparece en su puesto y se queda quieto.
				c.s = math.Floor(c.s/largo)*largo + puesto
				c.v, c.estado, c.quieto = 0, parado, a.hasta-at
			}
			vueltas := math.Floor(c.s / largo)
			en := c.s - vueltas*largo
			if d := contador[i]; d > 0 && r.reloj-c.inicioVuelta < d {
				vueltas--
			} else if d < 0 && c.v > 1 && (largo-en)/c.v < -d {
				vueltas++
			}
			if salida {
				vueltas = max(0, vueltas-1)
			}
			if azar.IntN(200) == 0 && en < 100 {
				en += largo // algo mayor que la longitud
			} else if azar.IntN(200) == 0 && en > largo-100 {
				en -= largo // algo negativa
			}
			escribirI16(imagen, fila+100, int16(max(0, vueltas)))
			escribirF64(imagen, fila+104, en)
			if !conInicio {
				escribirF64(imagen, fila+256, 0)
			}
		}
		anteriores = puestos
		if conFase {
			imagen[1740] = domain.PhaseGreen
		}
		for i := n - 1; i >= 0; i-- {
			if a, ok := ausentes[i]; ok && !a.garaje && at >= a.desde && at < a.hasta {
				quitar(imagen, i)
			}
		}
	}, func(_ float64, s *domain.State) {
		porNombre := map[string]int{}
		lider := map[string]int{}
		for i := range r.coches {
			c := &r.coches[i]
			porNombre[c.conductor] = i
			a, ok := ausentes[i]
			if c.estado >= entrando || ok && at >= a.desde && at < a.hasta+1 {
				tocado[i] = at
			}
		}
		// El líder que enseña el núcleo: con las posiciones tarde, el de antes.
		for k := range s.Cars {
			if p, ok := s.Cars[k].ClassPosition.Current(); ok && p == 1 {
				i := porNombre[s.Cars[k].Driver.Name]
				lider[r.coches[i].clase] = i
			}
		}
		yo := &r.coches[r.jugador]
		for k := range s.Cars {
			c := &s.Cars[k]
			i := porNombre[c.Driver.Name]
			o := &r.coches[i]
			metros := math.Remainder(o.s-yo.s, largo)
			g, ok := c.RelativeS.Current()
			if ok && math.Abs(metros) > largo/4 && math.Signbit(metros) != math.Signbit(g) {
				metros -= math.Copysign(largo, metros)
			}
			// A media vuelta justa las dos respuestas valen.
			if v, ok := c.RelativeLaps.Current(); ok && math.Abs(math.Abs(metros)-largo/2) > largo/20 {
				medidas++
				if quiero := int32(math.Round((o.s - yo.s - metros) / largo)); v != quiero {
					t.Fatalf("%s: t=%.1f %s enseña %+d vueltas, verdad %+d (%+.0f m)", caso, at, o.conductor, v, quiero, metros)
				}
			}
			// Diferencia de clase: en pista, y con dos vueltas sin salir de ella.
			l := &r.coches[lider[o.clase]]
			gap, ok := c.GapClassLeader.Current()
			if !ok || lider[o.clase] == i || gap.Kind != domain.GapKindTime || at < 520 ||
				at-tocado[i] < 500 || at-tocado[lider[o.clase]] < 500 || l.s-o.s >= largo {
				continue
			}
			clases++
			if verdad := r.reloj - l.pasoPor(o.s, r.reloj); math.Abs(gap.Seconds-verdad) > 1 {
				t.Fatalf("%s: t=%.1f %s con su líder de clase %.1f s, verdad %.1f", caso, at, o.conductor, gap.Seconds, verdad)
			}
		}
		if at < 300 || yo.estado >= entrando || s.Player == nil {
			return
		}
		// Con fotos seguidas en el cruce, 0,25 s; a través de un corte, el corte.
		margen := 0.25
		for _, x := range perdidas {
			if cruce := at - (r.reloj - yo.inicioVuelta); cruce > x[0]-0.5 && cruce < x[1]+0.5 {
				margen = x[1] - x[0] + 0.5
			}
		}
		fotosCrono++
		if v, ok := s.PlayerCar().LapElapsedS.Current(); !ok {
			huecosCrono++
		} else if verdad := r.reloj - yo.inicioVuelta; math.Abs(v-verdad) > margen && verdad > 6 {
			t.Fatalf("%s: t=%.1f cronómetro %.1f, verdad %.1f", caso, at, v, verdad)
		}
		fotosPrevisto++
		if v, ok := s.Player.Fuel.LapProjectionL.Current(); !ok {
			huecosPrevisto++
		} else if math.Abs(v-litros) > 0.3*litros {
			t.Fatalf("%s: t=%.1f previsto %.2f L, verdad %.2f", caso, at, v, litros)
		}
	})
	if medidas == 0 {
		t.Fatalf("%s: sin vueltas que mirar", caso)
	}
	if fotosCrono > 500 && (huecosCrono > fotosCrono/2 || huecosPrevisto > fotosPrevisto/2) {
		t.Fatalf("%s: cronómetro en hueco %d/%d, previsto %d/%d", caso, huecosCrono, fotosCrono, huecosPrevisto, fotosPrevisto)
	}
	t.Logf("%s: %d vueltas y %d diferencias miradas, cronómetro %d/%d, previsto %d/%d",
		caso, medidas, clases, fotosCrono-huecosCrono, fotosCrono, fotosPrevisto-huecosPrevisto, fotosPrevisto)
}
