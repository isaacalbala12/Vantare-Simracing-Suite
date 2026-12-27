package main

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/lmu"
)

// verCarrera entrega cada foto de la clasificación, con la imagen retocada antes
// de publicarse.
func verCarrera(t *testing.T, r *carrera, segundos int, retocar func(at float64, imagen []byte), ver func(at float64, s *domain.State)) {
	t.Helper()
	c := core.New(1)
	defer c.Close()
	var foto domain.Photo
	var player domain.CarID
	ids := map[string]domain.CarID{}
	r.soloED = true
	for paso := range segundos * 60 {
		r.avanzar()
		if r.pasos%pasosPorScoring != 0 {
			continue
		}
		imagen := bytes.Clone(r.imagen)
		at := time.Duration(paso) * time.Second / 60
		retocar(at.Seconds(), imagen)
		o, ok, err := lmu.NewReplay("1.4.2.0", []lmu.ReplayEvent{{Kind: lmu.ReplayEventShm, At: at, Frame: imagen}}).Poll(at)
		if !ok || err != nil {
			t.Fatal(ok, err)
		}
		// Cada foto estrena traductor, que numera por fila: se fija el número de
		// cada piloto como lo haría el de verdad por su hueco.
		jugador := o.State.Player.Car
		for i := range o.State.Cars {
			car := &o.State.Cars[i]
			id, visto := ids[car.Driver.Name]
			if !visto {
				id = domain.CarID(len(ids) + 1)
				ids[car.Driver.Name] = id
			}
			if jugador == car.ID {
				player = id
			}
			car.ID = id
		}
		o.State.Player.Car = player
		if err := c.Observe(&o); err != nil {
			t.Fatal(err)
		}
		c.Latest(&foto)
		ver(at.Seconds(), &foto.State)
	}
}

// quitar saca el coche k de la imagen, como quien se desconecta.
func quitar(imagen []byte, k int) {
	n := int(leerI32(imagen, 1736))
	id := leerI32(imagen, scoringBase+k*scoringStride)
	copy(imagen[scoringBase+k*scoringStride:], imagen[scoringBase+(k+1)*scoringStride:scoringBase+n*scoringStride])
	for i := range n {
		if leerI32(imagen, telemetriaBase+i*telemetriaPaso) == id {
			copy(imagen[telemetriaBase+i*telemetriaPaso:], imagen[telemetriaBase+(i+1)*telemetriaPaso:telemetriaBase+n*telemetriaPaso])
			break
		}
	}
	escribirI32(imagen, 1736, int32(n-1))
}

// Cien coches durante ocho minutos, con un rival que se cae dos y vuelve: nadie
// gana ni pierde una vuelta y las diferencias de clase siguen siendo verdad.
func TestCienCochesYUnRivalQueVuelve(t *testing.T) {
	t.Parallel()
	p, err := plantilla47()
	if err != nil {
		t.Fatal(err)
	}
	mia := *p // la plantilla es de todas las pruebas
	p = &mia
	p.base, p.numeros, p.vehiculos = slices.Clone(p.base), slices.Clone(p.numeros), slices.Clone(p.vehiculos)
	for i := len(p.numeros); i < 100; i++ {
		binary.LittleEndian.PutUint32(p.base[scoringBase+i*scoringStride:], uint32(1000+i))
		p.numeros = append(p.numeros, p.numeros[i%47])
		p.vehiculos = append(p.vehiculos, p.vehiculos[i%47])
	}
	escribirI32(p.base, 1736, 100)
	r := nuevaCarrera(p, 5, 10)
	largo := r.p.pista.largo
	const caido = 40
	ausente := func(at float64) bool { return at > 180 && at < 300 }
	var at float64
	var medidas, malas int
	peor := 0.0
	verCarrera(t, r, 8*60, func(ahora float64, imagen []byte) {
		at = ahora
		if ausente(at) {
			quitar(imagen, caido)
		}
	}, func(_ float64, s *domain.State) {
		quedan := len(r.coches)
		if ausente(at) {
			quedan--
		}
		if len(s.Cars) != quedan {
			t.Fatalf("t=%.0f: %d coches", at, len(s.Cars))
		}
		yo := &r.coches[r.jugador]
		porClase := map[string]int{} // líder de cada clase
		for i := range r.coches {
			c := &r.coches[i]
			if l, ok := porClase[c.clase]; !ok || c.posicion < r.coches[l].posicion {
				porClase[c.clase] = i
			}
		}
		porNombre := map[string]int{}
		for i := range r.coches {
			porNombre[r.coches[i].conductor] = i
		}
		for n := range s.Cars {
			i := porNombre[s.Cars[n].Driver.Name]
			coche, o := &s.Cars[n], &r.coches[i]
			metros := math.Remainder(o.s-yo.s, largo)
			// Cerca de media vuelta manda el lado que enseñan los segundos.
			if g, ok := coche.RelativeS.Current(); ok && math.Abs(metros) > largo/4 && math.Signbit(metros) != math.Signbit(g) {
				metros -= math.Copysign(largo, metros)
			}
			if v, ok := coche.RelativeLaps.Current(); ok {
				if quiero := int32(math.Round((o.s - yo.s - metros) / largo)); v != quiero {
					t.Fatalf("t=%.1f %s: %+d vueltas, verdad %+d (%+.0f m)", at, o.conductor, v, quiero, metros)
				}
			}
			// Tras dos vueltas hay historia real de todos (la previa es aproximada).
			lider := &r.coches[porClase[o.clase]]
			g, ok := coche.GapClassLeader.Current()
			if at < 360 || !ok || i == porClase[o.clase] || g.Kind != domain.GapKindTime || lider.estado >= entrando {
				continue
			}
			medidas++
			d := math.Abs(g.Seconds - (r.reloj - lider.pasoPor(o.s, r.reloj)))
			peor = max(peor, d)
			if d > 1 {
				malas++
			}
		}
	})
	t.Logf("%d diferencias de clase medidas, %d a más de 1 s, la peor %.2f s", medidas, malas, peor)
	if medidas == 0 || float64(malas) > 0.01*float64(medidas) {
		t.Fatalf("%d de %d diferencias de clase a más de 1 s (peor %.1f)", malas, medidas, peor)
	}
}

// Si LMU diera distancia negativa antes de la meta en la salida, hueco: nunca una
// vuelta de diferencia.
func TestSalidaConDistanciaNegativa(t *testing.T) {
	t.Parallel()
	r := rev9Carrera(t, 11)
	rev9Salida(r)
	largo := r.p.pista.largo
	vistos := 0
	verCarrera(t, r, 60, func(_ float64, imagen []byte) {
		for i := range r.coches {
			fila := scoringBase + i*scoringStride
			escribirI16(imagen, fila+100, int16(max(0, math.Floor(r.coches[i].s/largo)-1)))
			if r.coches[i].s < largo {
				escribirF64(imagen, fila+104, r.coches[i].s-largo)
			}
		}
	}, func(at float64, s *domain.State) {
		for i := range s.Cars {
			if v, ok := s.Cars[i].RelativeLaps.Current(); ok {
				vistos++
				if v != 0 {
					t.Fatalf("t=%.1f coche %d: %+d vueltas", at, i, v)
				}
			}
		}
	})
	if vistos == 0 {
		t.Fatal("sin vueltas que mirar")
	}
}
