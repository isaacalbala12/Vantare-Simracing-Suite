package main

// Revisión 9: lo que ve el piloto en la carrera simulada contra la verdad, en
// los momentos que verdad_test.go no pisa. Cada prueba falla con el código
// revisado.

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/lmu"
)

func rev9Carrera(t *testing.T, semilla uint64) *carrera {
	t.Helper()
	p, err := plantilla47()
	if err != nil {
		t.Fatal(err)
	}
	return nuevaCarrera(p, semilla, 10)
}

// rev9Ver avanza la carrera y entrega cada foto de la clasificación (5 Hz). Con
// salida, la primera pasada por meta es la del semáforo.
func rev9Ver(t *testing.T, r *carrera, segundos int, salida bool, ver func(at float64, s *domain.State)) {
	t.Helper()
	c := core.New(1)
	defer c.Close()
	var foto domain.Photo
	r.soloED = true
	for paso := range segundos * 60 {
		r.avanzar()
		if r.pasos%pasosPorScoring != 0 {
			continue
		}
		imagen := bytes.Clone(r.imagen)
		for i := range r.coches {
			// mTotalLaps son vueltas cerradas: cruzar meta en la salida no suma.
			if salida {
				escribirI16(imagen, scoringBase+i*scoringStride+100, int16(max(0, math.Floor(r.coches[i].s/r.p.pista.largo)-1)))
			}
		}
		at := time.Duration(paso) * time.Second / 60
		eventos := []lmu.ReplayEvent{
			{Kind: lmu.ReplayEventRest, At: at, StandingsStarted: at, SessionStarted: at, Standings: r.parrilla, Session: r.sesionREST},
			{Kind: lmu.ReplayEventShm, At: at, Frame: imagen}}
		lector := lmu.NewReplay("1.4.2.0", eventos)
		for _, e := range eventos {
			if err := c.Step(lector, e.At); err != nil {
				t.Fatal(err)
			}
		}
		c.Latest(&foto)
		if s := &foto.State; s.Player == nil || len(s.Cars) != len(r.coches) {
			t.Fatalf("paso %d: %d coches", paso, len(s.Cars))
		}
		ver(at.Seconds(), &foto.State)
	}
}

// rev9Salida coloca la parrilla lanzada, por clases, detrás de la meta.
func rev9Salida(r *carrera) {
	var orden []int
	for resto := range 3 {
		for i := range r.coches {
			if i%3 == resto {
				orden = append(orden, i)
			}
		}
	}
	for puesto, i := range orden {
		c := &r.coches[i]
		c.s, c.v, c.combustible = r.p.pista.largo-30-16*float64(puesto), 40, c.capacidad
		c.inicioVuelta = r.reloj
	}
}

// Salida lanzada: los primeros cruzan meta y los de detrás aún no. Nadie ha
// cerrado una vuelta, así que nadie está doblado ni dobla.
func TestRevision9NobodyIsLappedAtTheStart(t *testing.T) {
	t.Parallel()
	r := rev9Carrera(t, 11)
	rev9Salida(r)
	desde, hasta, peor := math.Inf(1), 0.0, 0
	rev9Ver(t, r, 60, true, func(at float64, s *domain.State) {
		malos := 0
		for i := range s.Cars {
			if v, ok := s.Cars[i].RelativeLaps.Current(); ok && v != 0 {
				malos++
			}
		}
		if malos > 0 {
			desde, hasta, peor = min(desde, at), max(hasta, at), max(peor, malos)
		}
	})
	if peor > 0 {
		t.Fatalf("salida: hasta %d de %d rivales con una vuelta de diferencia, de t=%.1f a %.1f s; verdad: 0", peor, len(r.coches)-1, desde, hasta)
	}
}

// El segundo de GT3 rueda a segundos del primero, pero los dos ya tienen una
// vuelta menos que el líder general. ¿Cuánto tiempo se queda sin diferencias?
func TestRevision9ClassGapsOnceTheClassIsLapped(t *testing.T) {
	t.Parallel()
	r := rev9Carrera(t, 11)
	fotos, huecos, conNativo := 0, 0, 0
	rev9Ver(t, r, 300, false, func(_ float64, s *domain.State) {
		porPuesto := map[uint32]*domain.Car{}
		for i := range s.Cars {
			p, _ := s.Cars[i].Position.Current()
			porPuesto[p] = &s.Cars[i]
		}
		for i := range s.Cars {
			c, o := &s.Cars[i], &r.coches[i]
			puesto, _ := c.ClassPosition.Current()
			if o.clase != "GT3" || puesto < 2 {
				continue
			}
			fotos++
			if _, ok := c.GapClassAhead.Current(); ok {
				continue
			}
			huecos++
			// El de delante en la general es de su clase: el dato nativo ya está.
			p, _ := c.Position.Current()
			delante := porPuesto[p-1]
			if g, ok := c.GapAhead.Current(); ok && g.Kind == domain.GapKindTime && delante.Class.ID == c.Class.ID {
				conNativo++
			}
		}
	})
	if conNativo > 0 {
		t.Fatalf("GT3 doblados por el líder: intervalo de clase vacío en %d de %d (%.0f %%); en %d de ellos LMU da los segundos con el mismo coche",
			huecos, fotos, 100*float64(huecos)/float64(fotos), conNativo)
	}
}

// Antes de ser doblados, las diferencias de clase salen de restar tiempos al
// líder general, que pasa por ahí a otro ritmo.
func TestRevision9ClassGapsBeforeBeingLapped(t *testing.T) {
	t.Parallel()
	r := rev9Carrera(t, 11)
	// Media carrera: los GT3 separados, todos en la vuelta del líder.
	puesto := 0
	for i := range r.coches {
		c := &r.coches[i]
		c.combustible = c.capacidad
		c.s = 8*r.p.pista.largo - 50*float64(i)
		if c.clase == "GT3" {
			c.s = 7.7*r.p.pista.largo - 300*float64(puesto)
			puesto++
		}
	}
	reloj := r.reloj
	for i := range r.coches { // pasos anteriores coherentes con su ritmo
		c := &r.coches[i]
		ahora := int(c.s / marcaCada)
		for k := ahora; k > ahora-marcas; k-- {
			tramo := r.tiempoEn(math.Mod(c.s, r.p.pista.largo)) - r.tiempoEn(math.Mod(float64(k)*marcaCada, r.p.pista.largo))
			vueltas := math.Floor(c.s/r.p.pista.largo) - math.Floor(float64(k)*marcaCada/r.p.pista.largo)
			c.t[mod(k, marcas)] = reloj - (tramo+225*vueltas)/c.ritmo
		}
	}
	var peor, enseñado, real float64
	fotos, malas := 0, 0
	rev9Ver(t, r, 240, false, func(_ float64, s *domain.State) {
		var orden []int
		for i := range r.coches {
			if r.coches[i].clase == "GT3" {
				orden = append(orden, i)
			}
		}
		slices.SortFunc(orden, func(a, b int) int { return r.coches[a].posicion - r.coches[b].posicion })
		lider := &r.coches[orden[0]]
		for _, i := range orden[1:] {
			g, ok := s.Cars[i].GapClassLeader.Current()
			if !ok || g.Kind != domain.GapKindTime {
				continue
			}
			verdad := r.reloj - lider.pasoPor(r.coches[i].s, r.reloj)
			fotos++
			if d := math.Abs(g.Seconds - verdad); d > 1 {
				malas++
				if d > peor {
					peor, enseñado, real = d, g.Seconds, verdad
				}
			}
		}
	})
	if fotos == 0 {
		t.Fatal("sin diferencias de clase que comparar")
	}
	if malas > 0 {
		t.Fatalf("diferencia con el líder de clase: más de 1 s de error en %d de %d; la peor enseña %.1f s y son %.1f s", malas, fotos, enseñado, real)
	}
}

// Al adelantar no hay tendencia (trend.go): la de la última meta se midió con el
// rival al otro lado y ahora dice lo contrario de lo que pasa.
func TestRevision9TrendAfterAnOvertake(t *testing.T) {
	t.Parallel()
	r := rev9Carrera(t, 11)
	yo := &r.coches[r.jugador]
	largo := r.p.pista.largo
	enMeta := map[domain.CarID]float64{} // relativo en la última meta del jugador
	vuelta := math.Floor(yo.s / largo)
	malas, segundosPeor := 0, 0.0
	seguidas := map[domain.CarID]int{}
	historia := map[domain.CarID][]float64{} // relativo de los últimos 10 s
	coches := map[domain.CarID]bool{}
	rev9Ver(t, r, 20*60, false, func(_ float64, s *domain.State) {
		cruza := math.Floor(yo.s/largo) != vuelta
		vuelta = math.Floor(yo.s / largo)
		for i := range s.Cars {
			c := &s.Cars[i]
			g, ok := c.RelativeS.Current()
			if i == r.jugador || !ok {
				continue
			}
			if cruza {
				enMeta[c.ID] = g
			}
			h := append(historia[c.ID], g)
			h = h[max(0, len(h)-51):]
			historia[c.ID] = h
			seAleja := math.Signbit(h[0]) == math.Signbit(g) && math.Abs(g) > math.Abs(h[0])
			tendencia, hay := c.RelativeTrendSPerLap.Current()
			antes, medido := enMeta[c.ID]
			// Cruzado de verdad en pista: cerca y con más de 1 s al otro lado.
			if hay && medido && seAleja && math.Abs(g) < 30 && math.Abs(antes) < 30 && math.Abs(g) > 1 && math.Signbit(g) != math.Signbit(antes) && tendencia < -0.5 {
				malas++
				coches[c.ID] = true
				seguidas[c.ID]++
				segundosPeor = max(segundosPeor, float64(seguidas[c.ID])*0.2)
			} else {
				seguidas[c.ID] = 0
			}
		}
	})
	if malas > 0 {
		t.Fatalf("20 min: %d rivales ya pasados siguen con «se acerca» y se alejan; el que más, %.0f s seguidos", len(coches), segundosPeor)
	}
}

// Rivales a media vuelta: los segundos se envuelven por tiempo y las vueltas por
// distancia. Juntos tienen que contar la misma carrera.
func TestRevision9LapsAndSecondsAgreeHalfALapAway(t *testing.T) {
	t.Parallel()
	r := rev9Carrera(t, 11)
	yo := &r.coches[r.jugador]
	largo := r.p.pista.largo
	fotos, malas := 0, 0
	seguidas, peor := map[domain.CarID]int{}, 0
	var ejemplo string
	rev9Ver(t, r, 10*60, false, func(at float64, s *domain.State) {
		for i := range s.Cars {
			o, c := &r.coches[i], &s.Cars[i]
			g, ok := c.RelativeS.Current()
			v, ok2 := c.RelativeLaps.Current()
			if i == r.jugador || !ok || !ok2 {
				continue
			}
			fotos++
			// Metros hacia el lado que dicen los segundos.
			metros := math.Remainder(o.s-yo.s, largo)
			if math.Abs(metros) > largo/4 && math.Signbit(metros) != math.Signbit(g) {
				metros -= math.Copysign(largo, metros)
			}
			if verdad := int32(math.Round((o.s - yo.s - metros) / largo)); verdad != v {
				malas++
				seguidas[c.ID]++
				if seguidas[c.ID] > peor {
					peor = seguidas[c.ID]
					ejemplo = fmt.Sprintf("t=%.0f %s: %+.1f s y %+d vueltas, verdad %+d", at, o.conductor, g, v, verdad)
				}
			} else {
				seguidas[c.ID] = 0
			}
		}
	})
	if malas > 0 {
		t.Fatalf("%d de %d relativos (%.1f %%) con una vuelta de más o de menos para el lado que enseñan; %s, %.0f s seguidos", malas, fotos, 100*float64(malas)/float64(fotos), ejemplo, float64(peor)*0.2)
	}
}

// Lo que enseña el relativo contra el tiempo que hace que el jugador pasó por
// donde va ahora cada rival de detrás. La segunda variante es la duda conocida
// de mEstimatedLapTime por coche con mTimeIntoLap en una sola escala: no es un
// fallo del núcleo, solo mide qué se vería.
func TestRevision9RelativeAgainstTheTruth(t *testing.T) {
	t.Parallel()
	for _, unaEscala := range []bool{false, true} {
		r := rev9Carrera(t, 11)
		yo := &r.coches[r.jugador]
		c := core.New(1)
		var foto domain.Photo
		var suma, peor float64
		fotos, signo := 0, 0
		for paso := range 8 * 60 * 60 {
			r.avanzar()
			if r.pasos%pasosPorScoring != 0 {
				continue
			}
			imagen := bytes.Clone(r.imagen)
			if unaEscala {
				for i := range r.coches {
					escribirF64(imagen, scoringBase+i*scoringStride+464, r.tiempoEn(math.Mod(r.coches[i].s, r.p.pista.largo))/yo.ritmo)
				}
			}
			at := time.Duration(paso) * time.Second / 60
			if err := c.Step(lmu.NewReplay("1.4.2.0", []lmu.ReplayEvent{{Kind: lmu.ReplayEventShm, At: at, Frame: imagen}}), at); err != nil {
				t.Fatal(err)
			}
			c.Latest(&foto)
			for i := range r.coches {
				o := &r.coches[i]
				metros := math.Remainder(o.s-yo.s, r.p.pista.largo)
				g, ok := foto.State.Cars[i].RelativeS.Current()
				if i == r.jugador || o.estado >= entrando || yo.estado >= entrando || metros > -5 || metros < -1500 {
					continue
				}
				if !ok {
					t.Fatalf("t=%v: %s sin relativo", at, o.conductor)
				}
				verdad := yo.pasoPor(yo.s+metros, r.reloj) - r.reloj
				fotos++
				suma += math.Abs(g - verdad)
				peor = max(peor, math.Abs(g-verdad))
				if g > 0 {
					signo++
				}
			}
		}
		c.Close()
		t.Logf("una escala=%v: %d relativos, error medio %.2f s, peor %.1f s, %d al otro lado", unaEscala, fotos, suma/float64(fotos), peor, signo)
		if !unaEscala && (fotos == 0 || signo > 0 || suma/float64(fotos) > 0.5) {
			t.Errorf("relativo a menos de 1500 m: error medio %.2f s, peor %.1f s", suma/float64(fotos), peor)
		}
	}
}
