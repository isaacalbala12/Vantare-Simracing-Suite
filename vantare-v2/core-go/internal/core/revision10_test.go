package core_test

// Revisión 10: 24 horas aceleradas con coches que entran y salen, y consumo.

import (
	"math"
	"runtime"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
)

// Cada reconexión estrena id. Al pasar de 256 ids en la sesión el seguimiento se
// vacía entero, también el de los coches que no se han movido.
func TestRevision10VeinticuatroHorasConEntradasYSalidas(t *testing.T) {
	if testing.Short() {
		t.Skip("24 h simuladas")
	}
	const (
		coches = 60
		largo  = 13600.0
		dt     = 0.2
		cambio = 360.0 // s entre reconexiones: 240 en 24 h
	)
	c := core.New(1)
	defer c.Close()
	ids := make([]domain.CarID, coches)
	for i := range ids {
		ids[i] = domain.CarID(i + 1)
	}
	siguiente, cambiados := coches+1, 0
	clase := &domain.Class{ID: 1, Name: "GT3"}
	o := &domain.Observation{State: domain.State{SourceState: domain.SourceStateLive, Cars: make([]domain.Car, coches), Player: &domain.Player{Car: 2}}}
	var foto domain.Photo
	var antes, despues runtime.MemStats
	var tirones, sinMejor int
	previo, peor := map[domain.CarID]float64{}, 0.0
	mejorAntes := 0.0
	empieza := time.Now()
	fotos := int(24 * 3600 / dt)
	for n := range fotos {
		at := float64(n+1) * dt
		if n == fotos/8 {
			runtime.GC()
			runtime.ReadMemStats(&antes)
		}
		if at > float64(cambiados+1)*cambio {
			cambiados++
			// Solo entran y salen los de la segunda mitad.
			ids[coches/2+cambiados%(coches/2)] = domain.CarID(siguiente)
			siguiente++
		}
		o.Origin = domain.Origin{SourceTime: time.Duration(at * 1e9), HasSourceTime: true, ReceivedAt: time.Duration(at * 1e9)}
		o.State.Session = domain.Session{ID: 1, TrackLengthM: domain.Reliable(largo), ElapsedS: domain.Reliable(at), GamePhase: domain.PhaseGreen,
			Kind: domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace})}
		for i := range o.State.Cars {
			// Todos al mismo ritmo, a 3 s, y con la vuelta estimada exacta: sin
			// historia la diferencia de clase no salta. Lo que cuesta con paradas y
			// amarillas lo mide TestRevision10UnTironBorraLaHistoria.
			s := 60*at - float64(i)*180 + 20000
			vuelta := math.Floor(s / largo)
			o.State.Cars[i] = domain.Car{ID: ids[i], Class: clase, Position: domain.Reliable(uint32(i + 1)), Laps: domain.Reliable(uint32(max(0, vuelta))),
				LapDistanceM: domain.Reliable(s - vuelta*largo), InPits: domain.Reliable(false), EstimatedLapS: domain.Reliable(largo / 60)}
			if i == 1 {
				s2 := 70.0
				if at < 3600 {
					s2 = 68
				}
				o.State.Cars[i].LastSectorsS = []domain.Quality[float64]{domain.Reliable(60.0), domain.Reliable(s2), domain.Reliable(80.0)}
				o.State.Cars[i].BestSectorsS = []domain.Quality[float64]{domain.Reliable(60.0), {}, {}}
			}
		}
		if err := c.Observe(o); err != nil {
			t.Fatal(err)
		}
		c.Latest(&foto)
		if at < 1800 {
			continue
		}
		for i := range coches / 2 { // los que nunca se han ido
			car := &foto.State.Cars[i]
			if g, ok := car.GapClassLeader.Current(); ok && g.Kind == domain.GapKindTime {
				if p, visto := previo[car.ID]; visto && math.Abs(g.Seconds-p) > 1 {
					tirones++
					peor = max(peor, math.Abs(g.Seconds-p))
				}
				previo[car.ID] = g.Seconds
			} else {
				tirones++
			}
		}
		v, _ := foto.State.Cars[1].BestSectorsS[1].Current()
		if mejorAntes > 0 && v > mejorAntes+0.01 {
			sinMejor++
			t.Logf("t=%.1f h: el mejor S2 pasa de %.1f a %.1f tras %d ids", at/3600, mejorAntes, v, siguiente-1)
		}
		mejorAntes = v
	}
	tardo := time.Since(empieza)
	runtime.GC()
	runtime.ReadMemStats(&despues)
	t.Logf("%d fotos, %.1f µs por foto, memoria viva %+d KB desde la hora 3, %d reservas", fotos, float64(tardo.Microseconds())/float64(fotos),
		(int64(despues.HeapAlloc)-int64(antes.HeapAlloc))/1024, despues.Mallocs-antes.Mallocs)
	if grew := int64(despues.HeapAlloc) - int64(antes.HeapAlloc); grew > 1<<20 {
		t.Errorf("la memoria crece %d KB", grew/1024)
	}
	if tirones > 0 || sinMejor > 0 {
		t.Errorf("coches que nunca se fueron: %d saltos o huecos de clase (peor %.1f s) y %d mejores sectores perdidos", tirones, peor, sinMejor)
	}
}

// Ahorro real del 20 % y coche de seguridad sin señalar: lo que tarda en verse.
func TestRevision10AhorroYCocheDeSeguridadSinSenalar(t *testing.T) {
	s := &rev9Sim{t: t, c: core.New(1), fuel: 95}
	var medias []float64
	vuelta := func(litros float64) {
		for d := 0.0; d < rev9Track; d += 100 {
			s.fuel -= litros * 100 / rev9Track
			s.photo(d)
		}
		s.lap++
		v, _ := s.photo(1).Player.Fuel.PerLapL.Current()
		medias = append(medias, v)
	}
	for _, l := range []float64{3, 3, 3, 3, 2.4, 2.4, 2.4} {
		vuelta(l)
	}
	if v := medias[len(medias)-1]; math.Abs(v-2.4) > 0.05 {
		t.Errorf("tres vueltas ahorrando un 20 %% y la media dice %.2f L (real 2,40)", v)
	}
	medias = nil
	for _, l := range []float64{3, 3, 3, 1, 1, 1, 1, 1, 3, 3, 3} {
		vuelta(l)
	}
	t.Logf("tres verdes, cinco a 1 L sin bandera y tres verdes: medias %.2f", medias)
}
