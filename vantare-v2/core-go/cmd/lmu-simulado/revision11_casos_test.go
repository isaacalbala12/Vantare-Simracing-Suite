package main

// Revisión 11: los fallos hallados al azar, cada uno en su caso más corto y sin
// más defectos que el que lo causa.

import (
	"math"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/lmu"
)

// r11Limpia es una carrera sin imperfecciones de LMU con n coches en largo metros.
func r11Limpia(largo float64, n, salida int, tocar func(*r11)) *r11 {
	for semilla := uint64(1); ; semilla++ {
		r := r11Nueva(semilla, r11Ajustes{limpio: true, tocar: func(r *r11) {
			if len(r.coches) < n {
				return
			}
			r.largo, r.v0, r.salida, r.verdeS = largo, 55, salida, -50
			r.puesto, r.fin = 30, 380
			r.nativo, r.conInicio, r.rapidas, r.abre, r.sc = 0, false, false, 0, nil
			r.coches, r.orden, r.jugador = r.coches[:n], r.orden[:n], 0
			for i := range r.coches {
				c := &r.coches[i]
				c.desdeBoxes, c.estado, c.enBoxes, c.sancion, c.trompo, c.garaje = false, r11Pista, false, 0, 0, 0
				c.clase, c.ritmo, c.quieto = "GT3", 1-0.0005*float64(i), 0
				c.litros, c.cap, c.porVuelta = 60, 100, 3
				c.parrilla = -20 - 8*float64(i)
				c.s = c.parrilla
				if salida != 1 {
					c.s -= largo
				}
			}
			tocar(r)
		}})
		if len(r.coches) == n && r.largo == largo {
			return r
		}
	}
}

// r11Mira corre hasta el segundo dado y entrega cada foto a 5 Hz desde r.abre.
func r11Mira(t *testing.T, r *r11, hasta float64, ver func(s *domain.State)) {
	t.Helper()
	c := core.New(1)
	defer c.Close()
	eventos := make([]lmu.ReplayEvent, int(hasta*5)+10)
	lector := lmu.NewReplay("1.4.2.0", eventos)
	var foto domain.Photo
	for k := 0; r.t < hasta; {
		r.paso()
		if r.pasos%r11Scoring != 0 {
			continue
		}
		r.escribir(true)
		if r.t < r.abre {
			continue
		}
		at := time.Duration(math.Round(r.t*1000)) * time.Millisecond
		eventos[k] = lmu.ReplayEvent{Kind: lmu.ReplayEventShm, At: at, Frame: r.b}
		k++
		if err := c.Step(lector, at); err != nil {
			t.Fatal(err)
		}
		c.Latest(&foto)
		ver(&foto.State)
	}
}

// Salida lanzada en 4309 m (Interlagos) con 40 coches a 20 m: la cola está a
// unos 700 m de meta, más del 15 % de la vuelta. Al darse el verde esos coches ganan una
// vuelta que no han dado hasta que pasan el 15 %.
func TestRevision11VerdeConParrillaLarga(t *testing.T) {
	t.Parallel()
	r := r11Limpia(4309, 40, 0, func(r *r11) { r.hueco = 20 })
	r.verdeS = 0
	var malos, huecos int
	var desde, hasta, colaAlVerde float64
	coches := map[int]bool{}
	r11Mira(t, r, 400, func(s *domain.State) {
		if r.fase < 5 || r.t > r.verde+90 {
			return
		}
		if colaAlVerde == 0 {
			colaAlVerde = r.coches[39].foto
		}
		for i := range s.Cars {
			if v, ok := s.Cars[i].RelativeLaps.Current(); ok && v != 0 {
				malos++
				coches[i] = true
				if desde == 0 {
					desde = r.t - r.verde
				}
				hasta = r.t - r.verde
			}
			if _, ok := s.Cars[i].GapClassLeader.Current(); !ok {
				huecos++
			}
		}
	})
	t.Logf("verde a los %.1f s, el último a %.0f m", r.verde, colaAlVerde)
	if malos > 0 {
		t.Errorf("salida en verde: %d coches con una vuelta de diferencia que no existe, de %.1f a %.1f s tras el verde (%d fotos-coche); %d sin diferencia con el líder de clase",
			len(coches), desde, hasta, malos, huecos)
	}
}

// Lo mismo visto por quien sale el último: todos los demás, doblados.
func TestRevision11VerdeVistoDesdeLaCola(t *testing.T) {
	t.Parallel()
	r := r11Limpia(4309, 40, 0, func(r *r11) { r.hueco, r.jugador = 20, 39 })
	r.verdeS = 0
	peor, fotos := 0, 0
	r11Mira(t, r, 400, func(s *domain.State) {
		if r.fase < 5 || r.t > r.verde+90 {
			return
		}
		malos := 0
		for i := range s.Cars {
			if v, ok := s.Cars[i].RelativeLaps.Current(); ok && v != 0 {
				malos++
			}
		}
		if malos > 0 {
			fotos++
		}
		peor = max(peor, malos)
	})
	if peor > 0 {
		t.Errorf("el último ve a %d de 39 rivales con otra vuelta durante %.1f s", peor, float64(fotos)/5)
	}
}

// Vantare se abre 60 s después del verde: la tanda empieza a contar al abrirlo, y
// el tiempo sigue corto hasta la primera parada.
func TestRevision11TandaAbiertoEnLaPrimeraVuelta(t *testing.T) {
	t.Parallel()
	r := r11Limpia(7000, 10, 1, func(r *r11) { r.abre = 75 })
	var peor, enseña, verdad float64
	r11Mira(t, r, 600, func(s *domain.State) {
		if v, ok := s.Player.Stint.ElapsedS.Current(); ok {
			if d := math.Abs(v - (r.t - r.verde)); d >= peor {
				peor, enseña, verdad = d, v, r.t-r.verde
			}
		}
	})
	if peor > 3 {
		t.Errorf("a los %.0f s de carrera la tanda dice %.0f s: %.0f s de menos, y no se corrige", verdad, enseña, peor)
	}
}

// Dos coches de la misma clase paran a la vez, el de detrás en un box 25 m antes.
// Las marcas de paso van cada 1 % de vuelta y la parada del de delante se reparte
// por igual entre las dos que la rodean.
func TestRevision11LosDosEnBoxes(t *testing.T) {
	t.Parallel()
	r := r11Limpia(7000, 2, 1, func(r *r11) {
		r.jugador = 1
		// El de delante para a unos 45 m de meta y el de detrás a 20.
		r.puesto = 20
		for i := range r.coches {
			c := &r.coches[i]
			c.litros, c.porVuelta = 4.4, 3
			c.box = 25 * float64(1-i)
		}
		r.coches[1].parrilla = -120
		r.coches[1].s = -120
	})
	var peor, enseña, verdad, segundos float64
	r11Mira(t, r, 420, func(s *domain.State) {
		a, b := &r.coches[0], &r.coches[1]
		if a.foto <= b.foto || !a.enBoxes && !b.enBoxes {
			return
		}
		g, ok := s.Cars[1].GapAhead.Current()
		paso, hay := a.pasoPor(b.foto)
		if !ok || !hay || g.Kind != domain.GapKindTime {
			return
		}
		d := math.Abs(g.Seconds - (r.t - paso))
		if d > 1 {
			segundos += 0.2
		}
		if d > peor {
			peor, enseña, verdad = d, g.Seconds, r.t-paso
		}
	})
	t.Logf("peor: enseña %.1f s, verdad %.1f s; %.1f s con más de 1 s de error", enseña, verdad, segundos)
	if segundos > 2 { // al arrancar y parar, un momento
		t.Errorf("los dos parados en boxes: enseña %.1f s y son %.1f; más de 1 s de error durante %.1f s", enseña, verdad, segundos)
	}
}

// Un coche cruza meta, se queda parado y recula 3 m: la distancia vuelve a la
// vuelta anterior. Si LMU no descuenta la vuelta (no comprobado), la regla de
// «parado 3 s» junta las dos y le da una de más.
func TestRevision11ReculaSobreMeta(t *testing.T) {
	t.Parallel()
	r := r11Limpia(5000, 6, 1, func(r *r11) {})
	fase, desde := 0, 0.0
	var malas float64
	r11Mira(t, r, 400, func(s *domain.State) {
		c := &r.coches[1]
		switch {
		case fase == 0 && c.s > 2*r.largo:
			fase, desde = 1, r.t
			c.contadorMinimo = 2
			c.s, c.v, c.trompo = 2*r.largo+2, 0, 20
		case fase == 1 && r.t > desde+2:
			fase = 2
			c.s -= 3
		}
		metros := math.Remainder(c.foto-r.coches[0].foto, r.largo)
		if v, ok := s.Cars[1].RelativeLaps.Current(); ok && fase == 2 && math.Abs(metros) < 0.4*r.largo {
			if quiero := int32(math.Round((c.foto - r.coches[0].foto - metros) / r.largo)); v != quiero {
				malas += 0.2
			}
		}
	})
	if fase != 2 {
		t.Fatal("no llegó a recular")
	}
	if malas > 0 {
		t.Errorf("tras recular sobre meta, una vuelta de más durante %.1f s", malas)
	}
}
