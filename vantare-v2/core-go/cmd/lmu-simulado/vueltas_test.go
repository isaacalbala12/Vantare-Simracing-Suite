package main

import (
	"math"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/livestrategy"
	"vantare/core/internal/lmu"
)

// vueltasQueQuedan pone en las fotos lo mismo que el proceso núcleo.
type vueltasQueQuedan struct{ livestrategy.RaceLaps }

func (v *vueltasQueQuedan) Derive(s *domain.Snapshot) { s.State.Session.LapsRemaining = v.Update(s) }

// En una carrera por tiempo entera, las vueltas que se enseñan no se quedan
// nunca cortas, sobran como mucho dos, y el dato se retira con la bandera.
func TestVueltasRestantesPorTiempo(t *testing.T) {
	t.Parallel()
	for nombre, jugador := range map[string]int{"líder de su clase": 0, "Hyper": 21, "GT3 doblado": 23} {
		t.Run(nombre, func(t *testing.T) {
			t.Parallel()
			p, err := plantilla47()
			if err != nil {
				t.Fatal(err)
			}
			r := nuevaCarrera(p, 5, 10)
			r.soloED, r.jugador = true, jugador
			r.escribir(true)
			r.acabaEn(25*60, 0)
			yo := &r.coches[jugador]
			largo := p.pista.largo
			n := core.New(1)
			defer n.Close()
			n.Strategy = &vueltasQueQuedan{}
			eventos, k := make([]lmu.ReplayEvent, 2*40*60*5), 0
			lector := lmu.NewReplay("1.4.2.0", eventos)
			type visto struct {
				hechas, quedan int
				reloj          float64
			}
			var vistos []visto
			var foto domain.Photo
			huecos := 0
			for paso := 0; !yo.meta; paso++ {
				r.avanzar()
				if r.pasos%pasosPorScoring != 0 {
					continue
				}
				at := time.Duration(paso) * time.Second / 60
				copy(eventos[k:], []lmu.ReplayEvent{
					{Kind: lmu.ReplayEventRest, At: at, StandingsStarted: at, SessionStarted: at, Standings: r.parrilla, Session: r.sesionREST},
					{Kind: lmu.ReplayEventShm, At: at, Frame: r.imagen}})
				k += 2
				for range 2 {
					if err := n.Step(lector, at); err != nil {
						t.Fatal(err)
					}
				}
				n.Latest(&foto)
				q := foto.State.Session.LapsRemaining
				switch {
				case r.fase == 8:
					if q.Level != domain.QualityUnavailable {
						t.Fatalf("tras la bandera sigue %+v", q)
					}
				case q.Level == domain.QualityEstimated:
					vistos = append(vistos, visto{int(math.Floor(yo.s / largo)), int(q.Value), r.reloj})
				default:
					huecos++
				}
			}
			total := int(math.Floor(yo.s / largo))
			cuantas := [3]int{}
			for _, v := range vistos {
				sobran := v.quedan - (total - v.hechas)
				if sobran < 0 || sobran > 2 {
					t.Fatalf("reloj %.0f: quedan %d y eran %d", v.reloj, v.quedan, total-v.hechas)
				}
				cuantas[sobran]++
			}
			t.Logf("%d fotos, %d huecos; justas, con una y con dos de más: %v", len(vistos), huecos, cuantas)
			if len(vistos) < 7000 || cuantas[2] > len(vistos)/10 {
				t.Errorf("%d fotos con dato, %d huecos, %v", len(vistos), huecos, cuantas)
			}
		})
	}
}
