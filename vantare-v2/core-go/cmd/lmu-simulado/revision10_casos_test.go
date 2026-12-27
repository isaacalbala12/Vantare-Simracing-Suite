package main

import (
	"math"
	"testing"

	"vantare/core/internal/domain"
)

func rev10Fijo(d float64) func(int) float64 { return func(int) float64 { return d } }

// rev10Limpio exige que un campo no falle más que en la carrera sin imperfecciones.
func rev10Limpio(t *testing.T, m *rev10Medida, campo string, malos, parpadeos int) {
	t.Helper()
	c := m.campos[campo]
	if c == nil || c.fotos == 0 {
		t.Fatalf("%s sin medir", campo)
	}
	if c.malos > malos || c.parpadeos > parpadeos {
		t.Errorf("%s: %d fotos mal de %d (racha %.1f s: %s; peor error: %s), %d parpadeos y %d cambios segundos/vueltas; se admiten %d y %d",
			campo, c.malos, c.fotos, float64(c.peorRacha)/5, c.dondeRacha, c.dondeError, c.parpadeos, c.cambios, malos, parpadeos)
	}
}

// La tabla de saltos: carrera sin imperfecciones.
func TestRevision10LimpiaTablaDeSaltos(t *testing.T) {
	t.Parallel()
	m := rev10Correr(t, rev9Carrera(t, 11), 20*60, 240, rev10Fallos{sinInicio: true}, nil)
	t.Log(m)
	rev10Limpio(t, m, "relativo_vtas", 0, 0)
	rev10Limpio(t, m, "clase_lider", 40, 0)
	rev10Limpio(t, m, "clase_delante", 310, 0)
}

// Lo mismo con el contador hasta 0,6 s tarde o pronto: no se nota.
func TestRevision10ContadorDentroDelSegundo(t *testing.T) {
	t.Parallel()
	for _, d := range []float64{0.6, -0.6} {
		m := rev10Correr(t, rev9Carrera(t, 11), 10*60, 240, rev10Fallos{sinInicio: true, contador: rev10Fijo(d)}, nil)
		rev10Limpio(t, m, "relativo_vtas", 0, 0)
		rev10Limpio(t, m, "clase_lider", 40, 0)
	}
}

// El contador llega 1,3 s tarde (LMU: 0,2-1,5 s). Pasado 1 s se le cree y el
// coche pierde una vuelta entera y toda su historia en cada paso por meta.
func TestRevision10ContadorMasDeUnSegundoTarde(t *testing.T) {
	t.Parallel()
	for _, d := range []float64{1.3, -1.3} {
		m := rev10Correr(t, rev9Carrera(t, 11), 20*60, 240, rev10Fallos{sinInicio: true, contador: rev10Fijo(d)}, nil)
		t.Logf("contador %+.1f s: %v", d, m)
		rev10Limpio(t, m, "relativo_vtas", 0, 0)
		rev10Limpio(t, m, "clase_lider", 40, 0)
		if d < 0 {
			continue // el previsto solo se pierde si llega tarde
		}
		for _, campo := range []string{"cronometro", "previsto"} {
			if c := m.campos[campo]; c.huecos > c.fotos/2 {
				t.Errorf("%s: hueco en %d de %d fotos", campo, c.huecos, c.fotos)
			}
		}
	}
}

// Solo el líder se retrasa 1,3 s al cerrar la primera vuelta: todo el que aún no
// ha cerrado la suya pierde una vuelta hasta que la cierra.
func TestRevision10LiderTardeAlCerrarLaPrimeraVuelta(t *testing.T) {
	t.Parallel()
	r := rev9Carrera(t, 11)
	rev9Salida(r)
	m := rev10Correr(t, r, 400, 60, rev10Fallos{sinInicio: true, salida: true, contador: func(i int) float64 {
		if r.coches[i].posicion == 1 {
			return 1.3
		}
		return 0
	}}, nil)
	rev10Limpio(t, m, "relativo_vtas", 0, 0)
	rev10Limpio(t, m, "clase_lider", 40, 0)
}

// Vantare se abre durante la primera vuelta: basta un retraso de 0,2 s, porque
// nadie consta como salido en verde.
func TestRevision10AbiertoEnLaPrimeraVuelta(t *testing.T) {
	t.Parallel()
	r := rev9Carrera(t, 11)
	rev9Salida(r)
	for range 100 * 60 {
		r.avanzar()
	}
	m := rev10Correr(t, r, 400, 5, rev10Fallos{sinInicio: true, salida: true, contador: rev10Fijo(0.2)}, nil)
	rev10Limpio(t, m, "relativo_vtas", 0, 0)
	if c := m.campos["previsto"]; c.huecos > c.fotos/2 {
		t.Errorf("previsto: hueco en %d de %d fotos", c.huecos, c.fotos)
	}
}

// El primero se estrella en la primera vuelta y vuelve a boxes; su posición tarda
// una foto en caer. Quien va a más de media vuelta de él pierde una vuelta.
func TestRevision10LiderABoxesEnLaPrimeraVuelta(t *testing.T) {
	t.Parallel()
	for _, retraso := range []int{0, 1} {
		r := rev9Carrera(t, 11)
		rev9Salida(r)
		hecho := false
		m := rev10Correr(t, r, 400, 100, rev10Fallos{sinInicio: true, salida: true, posiciones: retraso, nativo: func(at float64, _ []byte, _, _ int) {
			if at > 150 && !hecho {
				hecho = true
				c := &r.coches[r.orden[0]]
				c.s, c.v, c.estado, c.quieto = r.p.pista.largo+200, 0, parado, 60
			}
		}}, nil)
		t.Logf("posición %d fotos tarde", retraso)
		rev10Limpio(t, m, "relativo_vtas", 0, 0)
	}
}

// Dos segundos sin fotos, una vez: se borra la historia de todos y las
// diferencias de clase pasan a la posición hasta que cada uno la rehace.
func TestRevision10UnTironBorraLaHistoria(t *testing.T) {
	t.Parallel()
	r := rev9Carrera(t, 11)
	m := rev10Correr(t, r, 20*60, 602, rev10Fallos{sinInicio: true, perdidas: func(at float64) bool { return at > 600 && at < 602 }}, nil)
	limpia := rev10Correr(t, rev9Carrera(t, 11), 20*60, 602, rev10Fallos{sinInicio: true}, nil)
	for _, campo := range []string{"clase_lider", "clase_delante"} {
		rev10Limpio(t, m, campo, limpia.campos[campo].malos+10, 0)
	}
}

// La distancia pasa 4 m de la longitud en la foto del cruce: esa foto queda sin
// muestra y se apagan las vueltas de todos y la diferencia de quien le sigue.
func TestRevision10DistanciaMayorQueLaLongitud(t *testing.T) {
	t.Parallel()
	m := rev10Correr(t, rev9Carrera(t, 11), 20*60, 240, rev10Fallos{sinInicio: true, fuera: true}, nil)
	for _, campo := range []string{"relativo_vtas", "clase_lider", "clase_delante", "cronometro"} {
		rev10Limpio(t, m, campo, 320, 0)
	}
}

// mTimeBehind* a 0 durante la primera vuelta: el núcleo sabe la diferencia por
// el paso de cada coche y aun así enseña 0,0 s como dato fiable.
func TestRevision10NativoACero(t *testing.T) {
	t.Parallel()
	r := rev9Carrera(t, 11)
	rev9Salida(r)
	fiables := 0
	m := rev10Correr(t, r, 220, 60, rev10Fallos{sinInicio: true, salida: true, nativo: func(_ float64, imagen []byte, fila, _ int) {
		escribirF64(imagen, fila+232, 0)
		escribirF64(imagen, fila+244, 0)
	}}, func(_ float64, s *domain.State) {
		for i := range s.Cars {
			if q := s.Cars[i].GapClassLeader; r.coches[i].posicion > 1 && q == domain.Reliable(domain.GapTime(0)) {
				fiables++
			}
		}
	})
	t.Logf("%d diferencias a 0,0 s fiables", fiables)
	rev10Limpio(t, m, "clase_lider", 40, 0)
}

// Un líder de clase hace un trompo, está 15 s parado y recula 20 m sobre una de
// las marcas de paso (una cada 136 m): pierde su historia entera.
func TestRevision10TrompoMarchaAtras(t *testing.T) {
	t.Parallel()
	t.Run("sin recular", func(t *testing.T) { rev10Trompo(t, 0) })
	t.Run("reculando", func(t *testing.T) { rev10Trompo(t, 20) })
}

func rev10Trompo(t *testing.T, recula float64) {
	t.Helper()
	r := rev9Carrera(t, 11)
	largo := r.p.pista.largo
	fase, k, desde := 0, -1, 0.0
	var peor, enseñado, real, donde float64
	malas, medidas := 0, 0
	rev10Correr(t, r, 600, 599, rev10Fallos{sinInicio: true, nativo: func(at float64, _ []byte, _, i int) {
		if at < 420 || i != 0 {
			return
		}
		if k < 0 {
			for j := range r.coches {
				if c := &r.coches[j]; c.clase == "GT3" && (k < 0 || c.posicion < r.coches[k].posicion) {
					k = j
				}
			}
			t.Logf("%s, estado %d", r.coches[k].conductor, r.coches[k].estado)
		}
		c := &r.coches[k]
		switch {
		case fase == 0 && c.estado <= pideBoxes && math.Mod(c.s, largo/100) < 18:
			fase, desde = 1, at
			donde = c.s
			c.v = 0
		case fase == 1:
			c.s, c.v = donde, 0
			if at > desde+15 {
				c.s, fase = c.s-recula, 2
			}
		case fase == 2 && at > desde+16:
			fase = 3
		}
	}}, func(at float64, s *domain.State) {
		if fase < 3 || r.coches[k].estado > pideBoxes {
			return
		}
		x := &r.coches[k]
		if p, _ := s.Cars[k].ClassPosition.Current(); p != 1 {
			return
		}
		for i := range s.Cars {
			o := &r.coches[i]
			g, ok := s.Cars[i].GapClassLeader.Current()
			// Solo por donde el líder pasó antes del trompo y con buena historia.
			if i == k || o.clase != "GT3" || o.estado > pideBoxes || !ok || g.Kind != domain.GapKindTime || o.s > donde-300 {
				continue
			}
			medidas++
			verdad := r.reloj - x.pasoPor(o.s, r.reloj)
			if d := math.Abs(g.Seconds - verdad); d > 1 {
				malas++
				if d > peor {
					peor, enseñado, real = d, g.Seconds, verdad
				}
			}
		}
	})
	t.Logf("%d diferencias medidas", medidas)
	if fase != 3 || medidas == 0 {
		t.Fatal("sin trompo que medir")
	}
	if malas > 5 {
		t.Errorf("quien sigue al del trompo ve %.1f s y son %.1f; %d de %d fotos-coche mal", enseñado, real, malas, medidas)
	}
}

// El líder de una clase parado 90 s en pista, otro abandonado y el jugador con
// varias vueltas perdidas: aguanta.
func TestRevision10LideresParadosYJugadorDoblado(t *testing.T) {
	t.Parallel()
	r := rev9Carrera(t, 7)
	r.jugador = 20
	k, q, doblado := -1, -1, 0.0
	m := rev10Correr(t, r, 1500, 300, rev10Fallos{sinInicio: true, nativo: func(at float64, _ []byte, _, i int) {
		if i != 0 || at < 420 {
			return
		}
		if k < 0 {
			for j := range r.coches {
				c := &r.coches[j]
				if c.clase == "GT3" && c.estado == enPista && (k < 0 || c.posicion < r.coches[k].posicion) {
					k = j
				}
				if c.clase == "LMP2" && c.estado == enPista && (q < 0 || c.posicion < r.coches[q].posicion) {
					q = j
				}
			}
		}
		if at < 510 {
			r.coches[k].v = 0
		}
		r.coches[q].v = 0
		doblado = max(doblado, (r.coches[r.orden[0]].s-r.coches[r.jugador].s)/r.p.pista.largo)
	}}, nil)
	t.Logf("jugador a %.1f vueltas", doblado)
	rev10Limpio(t, m, "relativo_vtas", 0, 0)
	rev10Limpio(t, m, "clase_lider", 40, 0)
	rev10Limpio(t, m, "clase_delante", 310, 0)
}

// Salida lanzada y parada, desde boxes incluida: nadie doblado.
func TestRevision10Salidas(t *testing.T) {
	t.Parallel()
	for _, parada := range []bool{false, true} {
		r := rev9Carrera(t, 11)
		rev9Salida(r)
		if parada {
			for i := range r.coches {
				r.coches[i].v = 0
			}
		}
		// El último sale de boxes, con el puesto pasada la meta.
		c := &r.coches[46]
		c.s, c.v, c.estado, c.quieto = r.p.pista.largo+puesto, 0, parado, 40
		m := rev10Correr(t, r, 200, 30, rev10Fallos{sinInicio: true, salida: true}, nil)
		rev10Limpio(t, m, "relativo_vtas", 0, 0)
		rev10Limpio(t, m, "clase_lider", 40, 0)
	}
}
