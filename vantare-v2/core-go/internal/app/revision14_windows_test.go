package app

import (
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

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

// La reserva de un plan de resistencia no vale para un sprint en el mismo
// circuito: con gasolina para 12,5 vueltas de 10 no se lee «no llegas».
func TestR14ReservaDiceNoLlegasLlegando(t *testing.T) {
	bad, first, stop := 0, 0.0, domain.Strategy{}
	r14Race{laps: 10, tank: 60, start: 50, class: "LMP2", demand: wantsStrategy, reserves: r14Reserve(3, 40), see: func(lap, _ float64, p *domain.Photo) {
		if v := p.State.Player.Strategy.Value; v.Verdict == domain.VerdictStop {
			if bad == 0 {
				first, stop = lap, v
			}
			bad++
		}
	}}.run(t)
	if bad > 0 {
		t.Fatalf("sobran 2,5 vueltas y %d fotos dicen «no llegas», desde la vuelta %.1f: %+v", bad, first, stop)
	}
}

// Una reserva casi como el depósito no manda a boxes desde la salida.
func TestR14ReservaCasiComoElDeposito(t *testing.T) {
	r14Race{laps: 40, until: 6, tank: 60, start: 60, class: "LMP2", demand: wantsStrategy, reserves: r14Reserve(14, 40), see: func(lap, litres float64, p *domain.Photo) {
		if v := p.State.Player.Strategy.Value; v.Reason == domain.StrategyNoWindow {
			t.Fatalf("en la vuelta %.1f, con %.0f L (%.0f vueltas): «entra en boxes cuanto antes» %+v", lap, litres, litres/4, v)
		}
	}}.run(t)
}

// Y una mayor que el depósito no calla el consejo; el registro lo dice una vez por
// sesión.
func TestR14ReservaMayorQueElDeposito(t *testing.T) {
	last, said, out := domain.Strategy{}, false, logged(t)
	r14Race{laps: 14, tank: 60, start: 60, class: "LMP2", demand: wantsStrategy, reserves: r14Reserve(16, 14), each: func(lap float64, s *domain.State) {
		if lap >= 7 {
			s.Session.ID = 2
		}
	}, see: func(_, _ float64, p *domain.Photo) {
		last = p.State.Player.Strategy.Value
		said = said || last.Verdict != domain.VerdictNone
	}}.run(t)
	if !said {
		t.Fatalf("ni un consejo en toda la carrera; lo último: %+v (Other = «Calculando»)", last)
	}
	if n := strings.Count(out.String(), "no cabe en el depósito"); n != 2 {
		t.Fatalf("lo dice %d veces: %s", n, out)
	}
}

// «No está» y «ahora no se puede mirar» no son lo mismo: aquí, una ruta que
// Windows rechaza hace de carpeta que no contesta.
func TestR14SinPoderMirarSePierdeLaReserva(t *testing.T) {
	path := filepath.Join(t.TempDir(), planreserve.Name)
	writePlans(t, path, onePlan("Spa", "GT3", 2))
	out := logged(t)
	r := &planReserves{path: path}
	r.refresh()
	r.path = path + "?"
	if _, err := os.Stat(r.path); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Skip("no imita el fallo:", err)
	}
	r.refresh()
	if len(*r.plans.Load()) == 0 {
		t.Fatalf("la reserva desaparece; registro: %q", out)
	}
}

// Si el archivo está pero no se deja leer, vale lo último y se dice una vez.
func TestR14ArchivoOcupado(t *testing.T) {
	path := filepath.Join(t.TempDir(), planreserve.Name)
	writePlans(t, path, onePlan("Spa", "GT3", 2))
	r := &planReserves{path: path}
	r.refresh()
	writePlans(t, path, onePlan("Spa", "GT3", 3)) // mismo tamaño
	if err := os.Chtimes(path, time.Time{}, time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	held, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := logged(t)
	r.refresh()
	r.refresh()
	if plans := *r.plans.Load(); len(plans) != 1 || plans[0].FuelLaps != 2 || strings.Count(out.String(), "se reintenta") != 1 {
		t.Errorf("%+v, registro %q", plans, out)
	}
	_ = windows.CloseHandle(held)
	if r.refresh(); len(*r.plans.Load()) != 1 || (*r.plans.Load())[0].FuelLaps != 3 {
		t.Errorf("al soltarlo: %+v", *r.plans.Load())
	}
}

// Lo que cambia entre dos cálculos no espera a los 200 ms.
func TestR14CambioEntreDosCalculos(t *testing.T) {
	ready := func() (*strategyRun, *r14Mask) {
		m := &r14Mask{uint64(wantsStrategy)}
		r := newStrategyRun(t, m)
		if r.step(20*60*9+1).Value.Verdict != domain.VerdictStop {
			t.Fatal("no había consejo")
		}
		return r, m
	}
	r, m := ready()
	m.mask = 0
	if got := r.step(1); got.Level != domain.QualityUnavailable {
		t.Errorf("sin pedirlo: %+v", got)
	}
	m.mask = uint64(wantsStrategy)
	calls := r.calls
	if r.step(1); r.calls != calls+1 {
		t.Error("al volver a pedirlo se repite el consejo viejo")
	}

	r, _ = ready()
	s := r.photo.Snapshot
	s.State.Player.Car, s.State.Cars[0].ID = 9, 9
	if r.s.Derive(&s); s.State.Player.Strategy.Value.Verdict != domain.VerdictNone {
		t.Errorf("otro coche hereda %+v", s.State.Player.Strategy)
	}

	r, _ = ready()
	s, calls = r.photo.Snapshot, r.calls
	s.Origin.ReceivedAt -= time.Second
	if r.s.Derive(&s); r.calls != calls+1 {
		t.Error("con el reloj hacia atrás no se calcula hasta alcanzar al de antes")
	}
}
