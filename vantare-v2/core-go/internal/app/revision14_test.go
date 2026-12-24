package app

import (
	"math/rand/v2"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/planreserve"
)

type r14Mask struct{ mask uint64 }

func (m *r14Mask) Mask() uint64   { return m.mask }
func (*r14Mask) Revision() uint64 { return 1 }

// La demanda va y viene al azar: nunca un «llegas» que no lo sea, ni consejo sin
// pedirlo.
func TestR14DemandaQueVaYViene(t *testing.T) {
	for seed := range uint64(20) {
		rng, m := rand.New(rand.NewPCG(seed, 14)), &r14Mask{uint64(wantsStrategy)}
		stops := 0
		r14Race{laps: 20, until: 14, tank: 60, start: 60, class: "LMP2", demand: m, each: func(float64, *domain.State) {
			if rng.IntN(40) == 0 {
				m.mask ^= uint64(wantsStrategy)
			}
		}, see: func(lap, _ float64, p *domain.Photo) {
			q := p.State.Player.Strategy
			if m.mask == 0 && q.Level != domain.QualityUnavailable {
				t.Fatalf("semilla %d, vuelta %.1f: consejo sin pedirlo %+v", seed, lap, q)
			}
			if q.Value.Verdict == domain.VerdictFinish {
				t.Fatalf("semilla %d, vuelta %.1f: «llegas» con gasolina para 15 de 20: %+v", seed, lap, q.Value)
			}
			if q.Value.Verdict == domain.VerdictStop {
				stops++
			}
		}}.run(t)
		if stops == 0 {
			t.Fatalf("semilla %d: nunca dio consejo", seed)
		}
	}
}

// Cambio de coche y de sesión: la primera foto no lleva el consejo de antes.
func TestR14ConsejoDeOtroCocheOSesion(t *testing.T) {
	for name, change := range map[string]func(*domain.State){
		"sesión": func(s *domain.State) { s.Session.ID = 2 },
		"coche":  func(s *domain.State) { s.Player.Car, s.Cars[0].ID = 9, 9 },
	} {
		before := false
		r14Race{laps: 40, until: 8, tank: 60, start: 60, class: "LMP2", demand: wantsStrategy, each: func(lap float64, s *domain.State) {
			if lap >= 7.5 {
				change(s)
			}
		}, see: func(lap, _ float64, p *domain.Photo) {
			v := p.State.Player.Strategy.Value.Verdict
			if lap < 7.5 {
				before = v != domain.VerdictNone
			} else if v != domain.VerdictNone {
				t.Fatalf("%s: hereda %v", name, v)
			}
		}}.run(t)
		if !before {
			t.Fatalf("%s: no había consejo que heredar", name)
		}
	}
}

// Dos clientes: quien no lo pide no lo recibe aunque otro sí.
func TestR14CadaClienteLoSuyo(t *testing.T) {
	r := newStrategyRun(t, wantsStrategy)
	r.step(20 * 60 * 9)
	for name, d := range map[string]ipc.Demand{"sin pedirlo": ipc.DemandFromMask(ipc.All().Mask() &^ uint64(wantsStrategy)), "pidiéndolo": ipc.DemandFromMask(uint64(wantsStrategy))} {
		data := string(ipc.AppendSnapshot(nil, &r.photo.Snapshot, d))
		if got, want := strings.Contains(data, `"live_strategy"`), name == "pidiéndolo"; got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// El Hub escribe sin parar mientras el núcleo mira: nunca se queda sin reserva.
func TestR14ArchivoCambiadoSinParar(t *testing.T) {
	path := filepath.Join(t.TempDir(), planreserve.Name)
	logged(t)
	write := func(i int) error {
		return files.Save(path, []byte(onePlan("Spa", "GT3", float64(1+i%9))), files.Replace, files.Options{Limit: planreserve.Limit})
	}
	if err := write(0); err != nil {
		t.Fatal(err)
	}
	r := &planReserves{path: path}
	r.refresh()
	done, writes := make(chan error, 1), 0
	go func() {
		for end := time.Now().Add(4 * time.Second); time.Now().Before(end); writes++ {
			if err := write(writes); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	for reads := 0; ; reads++ {
		r.refresh()
		if n := len(*r.plans.Load()); n != 1 {
			t.Errorf("lectura %d: %d planes", reads, n)
			<-done
			return
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			r.refresh()
			if got := (*r.plans.Load())[0].FuelLaps; got != float64(1+(writes-1)%9) {
				t.Fatalf("se queda con %v tras %d escrituras", got, writes)
			}
			t.Logf("%d escrituras, %d lecturas", writes, reads)
			return
		default:
		}
	}
}
