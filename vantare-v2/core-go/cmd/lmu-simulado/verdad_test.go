package main

import (
	"bytes"
	"math"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/lmu"
)

// Cuarenta minutos de carrera con boxes, doblados y dos coches de seguridad: lo
// que ve el piloto se compara con la verdad del simulador a cada paso de la
// clasificación.
func TestLoQueVeElPilotoEnCarrera(t *testing.T) {
	t.Run("con inicio de vuelta", func(t *testing.T) { carreraVista(t, true) })
	t.Run("sin mLapStartET", func(t *testing.T) { carreraVista(t, false) })
}

func carreraVista(t *testing.T, conInicio bool) {
	p, err := cargarPlantilla("../../../testdata/rust-port/lmu47-high-rate-60s.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	r := nuevaCarrera(p, 11, 10)
	largo := p.pista.largo
	nominal := make([]float64, len(r.coches))
	for i := range r.coches {
		nominal[i] = r.coches[i].gasto
	}
	c := core.New(1)
	defer c.Close()
	eventos := make([]lmu.ReplayEvent, 0, 2)
	var foto domain.Photo
	var medidas, doblados, conCoche, cronometradas int
	primera := uint32(math.Floor(r.coches[r.jugador].s / largo))
	previo := map[domain.CarID]float64{}
	// El jugador sale con gasolina para seis vueltas: tiene que parar.
	r.coches[r.jugador].combustible = nominal[r.jugador] * largo * 6
	for paso := range 40 * 60 * 60 {
		// Dos coches de seguridad: todos gastan un tercio.
		seguridad := paso > 17*60*60 && paso < 24*60*60 || paso > 33*60*60 && paso < 36*60*60
		for i := range r.coches {
			r.coches[i].gasto = nominal[i]
			if seguridad {
				r.coches[i].gasto = nominal[i] / 3
			}
		}
		r.avanzar()
		if r.pasos%pasosPorScoring != 0 {
			continue
		}
		imagen := bytes.Clone(r.imagen)
		if !conInicio {
			for i := range r.coches {
				escribirF64(imagen, scoringBase+i*scoringStride+256, 0)
			}
		}
		if seguridad {
			imagen[1740] = 6
			conCoche++
		}
		at := time.Duration(paso) * time.Second / 60
		eventos = append(eventos[:0],
			lmu.ReplayEvent{Kind: lmu.ReplayEventRest, At: at, StandingsStarted: at, SessionStarted: at, Standings: r.parrilla, Session: r.sesionREST},
			lmu.ReplayEvent{Kind: lmu.ReplayEventShm, At: at, Frame: imagen})
		lector := lmu.NewReplay("1.4.2.0", eventos)
		for _, e := range eventos {
			if err := c.Step(lector, e.At); err != nil {
				t.Fatal(err)
			}
		}
		c.Latest(&foto)
		s := &foto.State
		if s.Player == nil || len(s.Cars) != len(r.coches) {
			t.Fatalf("paso %d: %d coches", paso, len(s.Cars))
		}
		yo := &r.coches[r.jugador]
		propio := s.PlayerCar()
		v, ok := propio.LapElapsedS.Current()
		margen := 1e-6
		if !conInicio {
			margen = 0.2
			// Hasta el primer cruce visto hay hueco.
			if uint32(math.Floor(yo.s/largo)) != primera {
				cronometradas++
			} else if ok {
				t.Fatalf("paso %d: cronómetro %v sin haber visto el cruce", paso, v)
			}
		}
		if verdad := r.reloj - yo.inicioVuelta; ok && math.Abs(v-verdad) > margen ||
			!ok && (conInicio || uint32(math.Floor(yo.s/largo)) != primera) {
			t.Fatalf("paso %d: cronómetro %v ok=%v, verdad %v", paso, v, ok, verdad)
		}
		// El consumo que se enseña es el de las vueltas en verde.
		verde := nominal[r.jugador] * largo
		if v, ok := s.Player.Fuel.PerLapL.Current(); ok {
			medidas++
			if math.Abs(v-verde) > 0.03*verde {
				t.Fatalf("paso %d: %.3f L/vuelta con un gasto en verde de %.3f", paso, v, verde)
			}
		}
		estimada := 225 / yo.ritmo
		for i := range s.Cars {
			coche, o := &s.Cars[i], &r.coches[i]
			if i == r.jugador || o.estado >= entrando {
				delete(previo, coche.ID)
				continue
			}
			segundos, ok := coche.RelativeS.Current()
			vueltas, ok2 := coche.RelativeLaps.Current()
			// Quien se ve por primera vez junto a meta no tiene vueltas hasta que
			// llega lejos de ella: a los cinco minutos todos las tienen.
			if !ok || !ok2 && paso > 5*60*60 {
				t.Fatalf("paso %d: %s sin relativo", paso, o.conductor)
			}
			metros := math.Remainder(o.s-yo.s, largo)
			if math.Abs(metros) < 0.4*largo && math.Abs(metros) > 1 && math.Signbit(metros) != math.Signbit(segundos) {
				t.Fatalf("paso %d: %s a %+.0f m y %+.1f s", paso, o.conductor, metros, segundos)
			}
			// Las vueltas son las enteras que separan la carrera de lo que se ve.
			if quiero := int32(math.Round((o.s - yo.s - metros) / largo)); ok2 && math.Abs(metros) < 0.45*largo {
				if vueltas != quiero {
					t.Fatalf("paso %d: %s con %+d vueltas, verdad %+d (%+.0f m)", paso, o.conductor, vueltas, quiero, metros)
				}
				if quiero != 0 {
					doblados++
				}
			}
			if antes, ok := previo[coche.ID]; ok && math.Abs(segundos) < 0.4*estimada && math.Abs(segundos-antes) > 1.5 {
				t.Fatalf("paso %d: %s salta de %+.1f a %+.1f s en 0,2 s", paso, o.conductor, antes, segundos)
			}
			previo[coche.ID] = segundos
		}
	}
	if !conInicio && cronometradas == 0 || medidas == 0 || doblados == 0 || conCoche == 0 || yoParadas(r) == 0 {
		t.Fatalf("medidas %d, doblados %d, coche de seguridad %d, paradas %d", medidas, doblados, conCoche, yoParadas(r))
	}
	t.Logf("%d fotos con consumo, %d con doblados, %d con coche de seguridad, %d paradas", medidas, doblados, conCoche, yoParadas(r))
}

func yoParadas(r *carrera) int { return r.coches[r.jugador].paradas }
