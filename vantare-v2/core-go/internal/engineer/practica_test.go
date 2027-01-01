package engineer

import (
	"bytes"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
)

type vozPractica struct {
	brief
	sin    map[Intent]bool
	falla  map[Intent]bool
	noFuel bool
	noVE   bool
	noHalf bool
}

func (v *vozPractica) disponible(i Intent) bool {
	if v.sin[i] {
		return false
	}
	if v.noFuel && i >= FuelLaps5 && i <= FuelLaps1 {
		return false
	}
	if v.noVE && i >= EnergyLaps5 && i <= EnergyLaps1 {
		return false
	}
	if v.noHalf && i == EnergyHalf {
		return false
	}
	return true
}

func (v *vozPractica) clip(l Locale, i Intent, take uint8) (time.Duration, error) {
	if i.fuelEnergy() && !v.disponible(i) {
		return 0, clipError{"NotFound", "sin clip"}
	}
	return v.brief.clip(l, i, take)
}

func (v *vozPractica) play(l Locale, i Intent, take, vol, noise uint8, now time.Duration) (bool, error) {
	if v.falla[i] {
		return false, clipError{"Other", "fallo de prueba"}
	}
	if i.fuelEnergy() && !v.disponible(i) {
		return false, clipError{"NotFound", "sin clip"}
	}
	return v.brief.play(l, i, take, vol, noise, now)
}

func prepararPractica(t *testing.T, sim, class string) (*Radio, *takes, *domain.Snapshot) {
	t.Helper()
	r, voice := voiced(t, LocaleEs)
	r.Seed(3049)
	r.voice = &vozPractica{brief: brief{voice}}
	s := moving()
	s.Origin.Source.Simulator = sim
	s.State.Session.ID = 1
	s.State.Session.Kind = domain.Reliable(domain.SessionKind{Tag: domain.SessionKindPractice})
	s.State.Session.State = domain.Reliable(domain.SessionStateRunning)
	s.State.Cars = s.State.Cars[:1]
	car := &s.State.Cars[0]
	car.Laps = domain.Reliable(uint32(0))
	car.InPits = domain.Reliable(false)
	if class != "" {
		car.Class = &domain.Class{ID: 1, Name: class}
	}
	s.State.Player.Telemetry.SpeedMps = domain.Reliable(50.0)
	s.State.Player.Telemetry.Brake = domain.Reliable(0.0)
	s.State.Player.Telemetry.Throttle = domain.Reliable(1.0)
	s.State.Player.Fuel = domain.Fuel{
		LevelL:    domain.Reliable(90.0),
		CapacityL: domain.Reliable(100.0),
	}
	return r, voice, s
}

func setHistory(f *domain.Fuel, burns ...float64) {
	f.History = [10]domain.FuelLap{}
	for i, b := range burns {
		f.History[i] = domain.FuelLap{Lap: uint32(i + 1), Liters: b, Ok: true}
	}
}

func stepPhoto(t *testing.T, r *Radio, s *domain.Snapshot, at time.Duration, out *bytes.Buffer) {
	t.Helper()
	if r.revision != nil && at-r.latestAt >= staleAfter && s.State.SourceState == domain.SourceStateLive {
		// Mantiene la señal viva entre instantes de prueba separados > 500 ms.
		for cur := r.latestAt + 200*time.Millisecond; cur < at; cur += 200 * time.Millisecond {
			s.Sequence++
			ingest(t, r, s, Applied{}, cur, out)
		}
	}
	s.Sequence++
	ingest(t, r, s, Applied{}, at, out)
}

func keysOf(intents []Intent) []string {
	out := make([]string, len(intents))
	for i, it := range intents {
		out[i] = it.Key()
	}
	return out
}

func TestPracticaCatalogoTextosYClaves(t *testing.T) {
	want := map[Intent]struct {
		key   string
		texts [Variants]string
	}{
		FuelLaps5: {"fuel.laps_5", [Variants]string{
			"Te queda combustible para cinco vueltas.",
			"Te queda combustible para cinco vueltas.",
			"Tienes combustible para cinco vueltas.",
			"Queda combustible para cinco vueltas.",
			"Combustible para cinco vueltas.",
		}},
		FuelLaps3: {"fuel.laps_3", [Variants]string{
			"Te queda combustible para tres vueltas.",
			"Te queda combustible para tres vueltas.",
			"Tienes combustible para tres vueltas.",
			"Queda combustible para tres vueltas.",
			"Combustible para tres vueltas.",
		}},
		FuelLaps2: {"fuel.laps_2", [Variants]string{
			"Te queda combustible para dos vueltas.",
			"Te queda combustible para dos vueltas.",
			"Tienes combustible para dos vueltas.",
			"Queda combustible para dos vueltas.",
			"Combustible para dos vueltas.",
		}},
		FuelLaps1: {"fuel.laps_1", [Variants]string{
			"Te queda combustible para una vuelta.",
			"Te queda combustible para una vuelta.",
			"Tienes combustible para una vuelta.",
			"Queda combustible para una vuelta.",
			"Solo te queda combustible para una vuelta.",
		}},
		EnergyLaps5: {"energy.laps_5", [Variants]string{
			"Te queda energía para cinco vueltas.",
			"Te queda energía para cinco vueltas.",
			"Tienes energía para cinco vueltas.",
			"Queda energía para cinco vueltas.",
			"Energía para cinco vueltas.",
		}},
		EnergyLaps3: {"energy.laps_3", [Variants]string{
			"Te queda energía para tres vueltas.",
			"Te queda energía para tres vueltas.",
			"Tienes energía para tres vueltas.",
			"Queda energía para tres vueltas.",
			"Energía para tres vueltas.",
		}},
		EnergyLaps2: {"energy.laps_2", [Variants]string{
			"Te queda energía para dos vueltas.",
			"Te queda energía para dos vueltas.",
			"Tienes energía para dos vueltas.",
			"Queda energía para dos vueltas.",
			"Energía para dos vueltas.",
		}},
		EnergyLaps1: {"energy.laps_1", [Variants]string{
			"Te queda energía para una vuelta.",
			"Te queda energía para una vuelta.",
			"Tienes energía para una vuelta.",
			"Queda energía para una vuelta.",
			"Solo te queda energía para una vuelta.",
		}},
		EnergyHalf: {"energy.half", [Variants]string{
			"Te queda la mitad de la energía.",
			"Te queda la mitad de la energía.",
			"Vas por la mitad de la energía.",
			"Queda media energía.",
			"Ya has gastado la mitad de la energía.",
		}},
	}
	for i := FuelLaps5; i <= EnergyHalf; i++ {
		spec, ok := want[i]
		if !ok {
			t.Fatalf("falta especificación para intent %d", i)
		}
		if i.Key() != spec.key {
			t.Errorf("%d: clave %q, quería %q", i, i.Key(), spec.key)
		}
		if intents[i].es != spec.texts {
			t.Errorf("%s: textos %q, quería %q", i.Key(), intents[i].es, spec.texts)
		}
		if !i.requiresClip() || !i.fuelEnergy() || intents[i].class != classMedium {
			t.Errorf("%s: flags/clase incorrectos", i.Key())
		}
	}
}

func TestPracticaVueltasCombustible5321YSinInventar(t *testing.T) {
	r, voice, s := prepararPractica(t, "lmu", "LMP2")
	var out bytes.Buffer
	setHistory(&s.State.Player.Fuel, 4.0, 4.0, 4.0)
	s.State.Player.Fuel.LevelL = domain.Reliable(30.0)
	// Arranque en vuelta 3 (sin cruce todavía): no habla.
	s.State.Cars[0].Laps.Value = 3
	stepPhoto(t, r, s, time.Second, &out)
	if len(voice.intents) != 0 {
		t.Fatalf("habló sin cruzar meta: %v", voice.intents)
	}
	// Cruce con ~6.3 vueltas reales -> dice 5.
	s.State.Cars[0].Laps.Value = 4
	s.State.Player.Fuel.LevelL = domain.Reliable(23.0) // 23/4 = 5.75, seguro = 5
	stepPhoto(t, r, s, 2*time.Second, &out)
	// Cruce con 4.25 -> 4 (se salta 4, no inventa).
	s.State.Cars[0].Laps.Value = 5
	s.State.Player.Fuel.LevelL = domain.Reliable(19.0)
	stepPhoto(t, r, s, 3*time.Second, &out)
	// Cruce con 15.0 -> 3.
	s.State.Cars[0].Laps.Value = 6
	s.State.Player.Fuel.LevelL = domain.Reliable(15.0)
	stepPhoto(t, r, s, 4*time.Second, &out)
	// Repetir 3 (ahorro): no repite.
	s.State.Cars[0].Laps.Value = 7
	s.State.Player.Fuel.LevelL = domain.Reliable(14.5)
	stepPhoto(t, r, s, 5*time.Second, &out)
	// Subir a 5 ahorrando: no vuelve atrás.
	s.State.Cars[0].Laps.Value = 8
	s.State.Player.Fuel.LevelL = domain.Reliable(23.0)
	// ¡Eso es un repostaje (+8.5 L)! Rearma los avisos.
	stepPhoto(t, r, s, 6*time.Second, &out)
	// Ahora tras repostar, vuelve a decir 5, 3, 2, 1 (2 s por vuelta para acabar cada clip de 1,5 s).
	for i, lvl := range []float64{23.0, 15.0, 11.0, 6.0} {
		s.State.Cars[0].Laps.Value = uint32(9 + i)
		s.State.Player.Fuel.LevelL = domain.Reliable(lvl)
		stepPhoto(t, r, s, time.Duration(8+2*i)*time.Second, &out)
	}
	want := []string{
		"fuel.laps_5", "fuel.laps_3",
		"fuel.laps_5", "fuel.laps_3", "fuel.laps_2", "fuel.laps_1",
	}
	if got := keysOf(voice.intents); !slices.Equal(got, want) {
		t.Fatalf("avisos %v, quería %v", got, want)
	}
}

func TestPracticaSaltaNumeroNoInventa(t *testing.T) {
	r, voice, s := prepararPractica(t, "lmu", "LMP2")
	var out bytes.Buffer
	setHistory(&s.State.Player.Fuel, 4.0, 4.0, 4.0)
	s.State.Cars[0].Laps.Value = 3
	s.State.Player.Fuel.LevelL = domain.Reliable(30.0)
	stepPhoto(t, r, s, time.Second, &out)
	// Salta de 6+ directamente a 4 (19/4 = 4.75 -> safe 4).
	s.State.Cars[0].Laps.Value = 4
	s.State.Player.Fuel.LevelL = domain.Reliable(19.0)
	stepPhoto(t, r, s, 2*time.Second, &out)
	if len(voice.intents) != 0 {
		t.Fatalf("inventó aviso al saltar a 4: %v", voice.intents)
	}
	// Salta de 4 directamente a 2.
	s.State.Cars[0].Laps.Value = 5
	s.State.Player.Fuel.LevelL = domain.Reliable(10.5)
	stepPhoto(t, r, s, 3*time.Second, &out)
	if got := keysOf(voice.intents); !slices.Equal(got, []string{"fuel.laps_2"}) {
		t.Fatalf("avisos %v, quería [fuel.laps_2]", got)
	}
}

func TestPracticaSinDosVueltasNoHablaYDejaLitros(t *testing.T) {
	r, voice, s := prepararPractica(t, "lmu", "LMP2")
	var out bytes.Buffer
	setHistory(&s.State.Player.Fuel, 4.0) // solo 1 vuelta buena
	s.State.Cars[0].Laps.Value = 1
	s.State.Player.Fuel.LevelL = domain.Reliable(5.0)
	stepPhoto(t, r, s, time.Second, &out)
	s.State.Cars[0].Laps.Value = 2
	s.State.Player.Fuel.LevelL = domain.Reliable(2.0)
	stepPhoto(t, r, s, 2*time.Second, &out)
	if got := keysOf(voice.intents); !slices.Equal(got, []string{"fuel.low_2l"}) {
		t.Fatalf("sin 2 vueltas buenas debía sonar fuel.low_2l, sonó %v", got)
	}
}

func TestPracticaCallaLitrosCuandoTieneVueltas(t *testing.T) {
	r, voice, s := prepararPractica(t, "lmu", "LMP2")
	var out bytes.Buffer
	setHistory(&s.State.Player.Fuel, 1.0, 1.0, 1.0)
	s.State.Cars[0].Laps.Value = 3
	s.State.Player.Fuel.LevelL = domain.Reliable(2.0)
	stepPhoto(t, r, s, time.Second, &out)
	s.State.Player.Fuel.LevelL = domain.Reliable(1.0)
	stepPhoto(t, r, s, 2*time.Second, &out)
	for _, it := range voice.intents {
		if it == FuelOne || it == FuelTwo {
			t.Fatalf("no debía sonar aviso por litros con vueltas activas: %v", voice.intents)
		}
	}
}

func TestPracticaSinClipDejaLitrosYNoEscribeNada(t *testing.T) {
	r, voice, s := prepararPractica(t, "lmu", "LMP2")
	r.voice = &vozPractica{brief: brief{voice}, noFuel: true, noVE: true, noHalf: true}
	var out bytes.Buffer
	setHistory(&s.State.Player.Fuel, 1.0, 1.0, 1.0)
	s.State.Cars[0].Laps.Value = 3
	s.State.Player.Fuel.LevelL = domain.Reliable(5.0)
	stepPhoto(t, r, s, time.Second, &out)
	s.State.Cars[0].Laps.Value = 4
	s.State.Player.Fuel.LevelL = domain.Reliable(2.0)
	stepPhoto(t, r, s, 2*time.Second, &out)
	if got := keysOf(voice.intents); !slices.Equal(got, []string{"fuel.low_2l"}) {
		t.Fatalf("sin clips nuevos debía sonar fuel.low_2l, sonó %v", got)
	}
	if bytes.Contains(out.Bytes(), []byte("fuel.laps_")) || bytes.Contains(out.Bytes(), []byte("energy.")) {
		t.Fatalf("escribió aviso sin clip: %s", out.String())
	}
}

func TestPracticaNoSuenaEnCarreraNiClasificacion(t *testing.T) {
	for _, kind := range []domain.SessionKindTag{domain.SessionKindRace, domain.SessionKindQualifying} {
		r, voice, s := prepararPractica(t, "lmu", "LMP2")
		s.State.Session.Kind.Value.Tag = kind
		var out bytes.Buffer
		setHistory(&s.State.Player.Fuel, 4.0, 4.0, 4.0)
		s.State.Cars[0].Laps.Value = 3
		s.State.Player.Fuel.LevelL = domain.Reliable(20.0)
		stepPhoto(t, r, s, time.Second, &out)
		s.State.Cars[0].Laps.Value = 4
		s.State.Player.Fuel.LevelL = domain.Reliable(15.0)
		stepPhoto(t, r, s, 2*time.Second, &out)
		for _, it := range voice.intents {
			if it >= FuelLaps5 && it <= EnergyLaps1 {
				t.Fatalf("sesión %d no debía decir %s", kind, it.Key())
			}
		}
	}
}

func TestPracticaReiniciaEnBoxesGarajeSesionYCoche(t *testing.T) {
	for name, reset := range map[string]func(*domain.Snapshot){
		"boxes":  func(s *domain.Snapshot) { s.State.Cars[0].InPits.Value = true },
		"garaje": func(s *domain.Snapshot) { s.State.DrivingSituation = domain.DrivingSituationGarage },
		"sesión": func(s *domain.Snapshot) { s.State.Session.ID = 2 },
		"coche":  func(s *domain.Snapshot) { s.State.Player.Car = 99; s.State.Cars[0].ID = 99 },
	} {
		t.Run(name, func(t *testing.T) {
			r, voice, s := prepararPractica(t, "lmu", "LMP2")
			var out bytes.Buffer
			setHistory(&s.State.Player.Fuel, 4.0, 4.0, 4.0)
			s.State.Cars[0].Laps.Value = 3
			s.State.Player.Fuel.LevelL = domain.Reliable(20.0)
			stepPhoto(t, r, s, time.Second, &out)
			s.State.Cars[0].Laps.Value = 4
			s.State.Player.Fuel.LevelL = domain.Reliable(15.0)
			stepPhoto(t, r, s, 2*time.Second, &out)
			if got := keysOf(voice.intents); !slices.Equal(got, []string{"fuel.laps_3"}) {
				t.Fatalf("antes del reinicio: %v", got)
			}
			reset(s)
			stepPhoto(t, r, s, 3*time.Second, &out)
			s.State.Cars[0].InPits.Value = false
			s.State.DrivingSituation = domain.DrivingSituationOnTrack
			s.State.Cars[0].Laps.Value = 5
			s.State.Player.Fuel.LevelL = domain.Reliable(15.0)
			stepPhoto(t, r, s, 4*time.Second, &out)
			s.State.Cars[0].Laps.Value = 6
			s.State.Player.Fuel.LevelL = domain.Reliable(15.0)
			stepPhoto(t, r, s, 5*time.Second, &out)
			if got := keysOf(voice.intents); !slices.Equal(got, []string{"fuel.laps_3", "fuel.laps_3"}) {
				t.Fatalf("tras %s no se rearmó: %v", name, got)
			}
		})
	}
}

func TestPracticaEnergiaMandaSobreCombustibleYNuncaAmbos(t *testing.T) {
	r, voice, s := prepararPractica(t, "lmu", "Hypercar")
	var out bytes.Buffer
	setHistory(&s.State.Player.Fuel, 4.0, 4.0, 4.0)
	// Combustible holgado (40 L -> ~9 vueltas), energía justa (0.05/vuelta).
	s.State.Player.Fuel.LevelL = domain.Reliable(40.0)
	s.State.Player.Fuel.Energy = domain.Reliable(0.30)
	s.State.Player.Fuel.EnergyPerLap = domain.Estimated(0.05)
	s.State.Cars[0].Laps.Value = 3
	stepPhoto(t, r, s, time.Second, &out)
	// 2 vueltas limpias de energía medidas vía EnergyPerLap (0.05/vuelta), por
	// debajo de la mitad para no mezclar energy.half con este caso.
	s.State.Player.Fuel.Energy = domain.Reliable(0.39)
	s.State.Player.Fuel.EnergyPerLap = domain.Estimated(0.05)
	s.State.Cars[0].Laps.Value = 4
	stepPhoto(t, r, s, 2*time.Second, &out)
	s.State.Player.Fuel.Energy = domain.Reliable(0.34)
	s.State.Cars[0].Laps.Value = 5
	stepPhoto(t, r, s, 4*time.Second, &out)
	s.State.Player.Fuel.Energy = domain.Reliable(0.29)
	s.State.Cars[0].Laps.Value = 6
	stepPhoto(t, r, s, 6*time.Second, &out)
	// Vuelta 6->7: energía 0.29 -> 0.24 (4.8 vueltas -> safe 4, no se dice),
	// vuelta 7->8: energía 0.24 -> 0.19 (3.8 vueltas -> safe 3 -> energy.laps_3).
	// Mientras combustible está en 19 L (4.75 -> safe 4).
	s.State.Cars[0].Laps.Value = 7
	s.State.Player.Fuel.Energy = domain.Reliable(0.24)
	s.State.Player.Fuel.LevelL = domain.Reliable(23.0)
	stepPhoto(t, r, s, 8*time.Second, &out)
	s.State.Cars[0].Laps.Value = 8
	s.State.Player.Fuel.Energy = domain.Reliable(0.19)
	s.State.Player.Fuel.LevelL = domain.Reliable(19.0)
	stepPhoto(t, r, s, 10*time.Second, &out)
	var lapKeys []string
	for _, it := range voice.intents {
		if it >= FuelLaps5 && it <= EnergyLaps1 {
			lapKeys = append(lapKeys, it.Key())
		}
	}
	if !slices.Equal(lapKeys, []string{"energy.laps_5", "energy.laps_3"}) {
		t.Fatalf("debía mandar solo energía: %v (todos=%v)", lapKeys, voice.intents)
	}
}

func TestPracticaEnergiaNoCuentaEnACCNiSinClaseNiSinConsumo(t *testing.T) {
	for _, c := range []struct {
		name, sim, class string
		energyPerLap     float64
	}{
		{"ACC aunque llegue energía", "acc", "GT3", 0.05},
		{"LMU LMP2 no usa energía", "lmu", "LMP2", 0.05},
		{"LMU Hypercar sin consumo de energía", "lmu", "Hypercar", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, voice, s := prepararPractica(t, c.sim, c.class)
			var out bytes.Buffer
			setHistory(&s.State.Player.Fuel, 4.0, 4.0, 4.0)
			s.State.Player.Fuel.LevelL = domain.Reliable(40.0)
			s.State.Player.Fuel.Energy = domain.Reliable(0.19)
			if c.energyPerLap > 0 {
				s.State.Player.Fuel.EnergyPerLap = domain.Estimated(c.energyPerLap)
			}
			s.State.Cars[0].Laps.Value = 3
			stepPhoto(t, r, s, time.Second, &out)
			s.State.Cars[0].Laps.Value = 4
			s.State.Player.Fuel.Energy = domain.Reliable(0.14)
			stepPhoto(t, r, s, 2*time.Second, &out)
			for _, it := range voice.intents {
				if it >= EnergyLaps5 && it <= EnergyHalf {
					t.Fatalf("no debía sonar energía: %v", voice.intents)
				}
			}
		})
	}
}

func TestPracticaEnergiaSinNivelOConsumoCallaVueltasYDejaLitros(t *testing.T) {
	for name, setup := range map[string]func(*domain.Fuel){
		"sin consumo de energía": func(f *domain.Fuel) {
			f.Energy = domain.Reliable(0.15)
			f.EnergyPerLap = domain.Quality[float64]{}
		},
		"sin nivel de energía": func(f *domain.Fuel) {
			f.Energy = domain.Quality[float64]{}
			f.EnergyPerLap = domain.Estimated(0.05)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, voice, s := prepararPractica(t, "lmu", "Hypercar")
			var out bytes.Buffer
			setHistory(&s.State.Player.Fuel, 4.0, 4.0, 4.0)
			setup(&s.State.Player.Fuel)
			s.State.Cars[0].Laps.Value = 3
			s.State.Player.Fuel.LevelL = domain.Reliable(23.0)
			stepPhoto(t, r, s, time.Second, &out)
			s.State.Cars[0].Laps.Value = 4
			s.State.Player.Fuel.LevelL = domain.Reliable(23.0)
			stepPhoto(t, r, s, 3*time.Second, &out)
			for _, it := range voice.intents {
				if it >= FuelLaps5 && it <= EnergyLaps1 {
					t.Fatalf("no debía decir vueltas sin datos de energía: %v", voice.intents)
				}
			}
			// Y los avisos por litros siguen activos.
			s.State.Player.Fuel.LevelL = domain.Reliable(2.0)
			stepPhoto(t, r, s, 5*time.Second, &out)
			if !slices.Contains(voice.intents, FuelTwo) {
				t.Fatalf("debía mantener fuel.low_2l: %v", voice.intents)
			}
		})
	}
}

func TestEnergiaMitadCruceYInicioDeTramo(t *testing.T) {
	for name, tc := range map[string]struct {
		kind  domain.SessionKindTag
		sim   string
		class string
		steps []struct {
			e       float64
			pits    bool
			paused  bool
			missing bool
			grid    bool
			want    bool
		}
	}{
		"empezar por debajo en carrera": {
			kind: domain.SessionKindRace, sim: "lmu", class: "Hypercar",
			steps: []struct {
				e                                 float64
				pits, paused, missing, grid, want bool
			}{{e: 0.45}, {e: 0.44}},
		},
		"cruzar la mitad desde 1.0 en práctica": {
			kind: domain.SessionKindPractice, sim: "lmu", class: "LMGT3",
			steps: []struct {
				e                                 float64
				pits, paused, missing, grid, want bool
			}{{e: 0.55}, {e: 0.50, want: true}, {e: 0.49}},
		},
		"salir de boxes con 0.80 cruza en 0.40": {
			kind: domain.SessionKindRace, sim: "lmu", class: "Hypercar",
			steps: []struct {
				e                                 float64
				pits, paused, missing, grid, want bool
			}{{e: 0.80, pits: true}, {e: 0.60}, {e: 0.41}, {e: 0.40, want: true}, {e: 0.39}},
		},
		"parrilla con 0.80 cruza en 0.40": {
			kind: domain.SessionKindRace, sim: "lmu", class: "Hypercar",
			steps: []struct {
				e                                 float64
				pits, paused, missing, grid, want bool
			}{{e: 0.80, grid: true}, {e: 0.41}, {e: 0.40, want: true}, {e: 0.39}},
		},
		"pausa mientras cruza no dispara": {
			kind: domain.SessionKindRace, sim: "lmu", class: "Hypercar",
			steps: []struct {
				e                                 float64
				pits, paused, missing, grid, want bool
			}{{e: 0.60}, {e: 0.45, paused: true}, {e: 0.44}},
		},
		"dato perdido mientras cruza no dispara": {
			kind: domain.SessionKindRace, sim: "lmu", class: "Hypercar",
			steps: []struct {
				e                                 float64
				pits, paused, missing, grid, want bool
			}{{e: 0.60}, {missing: true}, {e: 0.45}},
		},
		"clasificación nunca": {
			kind: domain.SessionKindQualifying, sim: "lmu", class: "Hypercar",
			steps: []struct {
				e                                 float64
				pits, paused, missing, grid, want bool
			}{{e: 0.60}, {e: 0.45}},
		},
		"ACC nunca": {
			kind: domain.SessionKindRace, sim: "acc", class: "GT3",
			steps: []struct {
				e                                 float64
				pits, paused, missing, grid, want bool
			}{{e: 0.60}, {e: 0.45}},
		},
		"LMP2 nunca": {
			kind: domain.SessionKindRace, sim: "lmu", class: "LMP2",
			steps: []struct {
				e                                 float64
				pits, paused, missing, grid, want bool
			}{{e: 0.60}, {e: 0.45}},
		},
		"repostar en boxes rearma con el nuevo nivel": {
			kind: domain.SessionKindRace, sim: "lmu", class: "Hypercar",
			steps: []struct {
				e                                 float64
				pits, paused, missing, grid, want bool
			}{
				{e: 0.60}, {e: 0.49, want: true},
				{e: 0.40, pits: true}, {e: 0.60, pits: true},
				{e: 0.59}, {e: 0.31}, {e: 0.29, want: true},
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, voice, s := prepararPractica(t, tc.sim, tc.class)
			s.State.Session.Kind.Value.Tag = tc.kind
			var out bytes.Buffer
			at := time.Duration(0)
			for i, st := range tc.steps {
				at += 2 * time.Second
				if st.paused {
					s.State.SourceState = domain.SourceStateStale
					stepPhoto(t, r, s, at, &out)
					s.State.SourceState = domain.SourceStateLive
					at += 100 * time.Millisecond
				}
				s.State.Cars[0].InPits = domain.Reliable(st.pits)
				if st.grid {
					s.State.Session.Timing.StartPhase = domain.Reliable(domain.StartPhaseFormation)
				} else {
					s.State.Session.Timing.StartPhase = domain.Reliable(domain.StartPhaseRacing)
				}
				if st.missing {
					s.State.Player.Fuel.Energy = domain.Quality[float64]{}
				} else {
					s.State.Player.Fuel.Energy = domain.Reliable(st.e)
				}
				before := len(voice.intents)
				stepPhoto(t, r, s, at, &out)
				got := slices.Contains(voice.intents[before:], EnergyHalf)
				if got != st.want {
					t.Errorf("paso %d: energy.half=%v, quería %v (todos=%v)", i, got, st.want, voice.intents)
				}
			}
		})
	}
}

func TestMitadDepositoYMitadEnergiaCerca(t *testing.T) {
	t.Run("gana energía con consumos conocidos (misma foto)", func(t *testing.T) {
		r, voice, s := prepararPractica(t, "lmu", "Hypercar")
		s.State.Session.Kind.Value.Tag = domain.SessionKindRace
		var out bytes.Buffer
		s.State.Player.Fuel = domain.Fuel{
			LevelL: domain.Reliable(52.0), CapacityL: domain.Reliable(100.0), PerLapL: domain.Reliable(4.0),
			Energy: domain.Reliable(0.52), EnergyPerLap: domain.Estimated(0.05),
		}
		stepPhoto(t, r, s, time.Second, &out)
		s.State.Player.Fuel.LevelL.Value = 49.0 // 12.25 vueltas
		s.State.Player.Fuel.Energy.Value = 0.49 // 9.8 vueltas -> gana energía
		stepPhoto(t, r, s, 2*time.Second, &out)
		s.State.Player.Fuel.LevelL.Value = 30.0
		s.State.Player.Fuel.Energy.Value = 0.30
		stepPhoto(t, r, s, 90*time.Second, &out)
		if got := keysOf(voice.intents); !slices.Equal(got, []string{"energy.half"}) {
			t.Fatalf("avisos %v, quería [energy.half]", got)
		}
	})
	t.Run("gana combustible con consumos conocidos (energía cruza después)", func(t *testing.T) {
		r, voice, s := prepararPractica(t, "lmu", "Hypercar")
		s.State.Session.Kind.Value.Tag = domain.SessionKindRace
		var out bytes.Buffer
		s.State.Player.Fuel = domain.Fuel{
			LevelL: domain.Reliable(52.0), CapacityL: domain.Reliable(100.0), PerLapL: domain.Reliable(5.0),
			Energy: domain.Reliable(0.53), EnergyPerLap: domain.Estimated(0.04),
		}
		stepPhoto(t, r, s, time.Second, &out)
		s.State.Player.Fuel.LevelL.Value = 49.0 // 9.8 vueltas -> gana combustible
		s.State.Player.Fuel.Energy.Value = 0.51 // 12.75 vueltas
		stepPhoto(t, r, s, 2*time.Second, &out)
		s.State.Player.Fuel.LevelL.Value = 45.0
		s.State.Player.Fuel.Energy.Value = 0.49
		stepPhoto(t, r, s, 5*time.Second, &out)
		if got := keysOf(voice.intents); !slices.Equal(got, []string{"fuel.low_half_tank"}) {
			t.Fatalf("avisos %v, quería [fuel.low_half_tank]", got)
		}
	})
	t.Run("gana energía si combustible cruza antes pero energía se acaba antes", func(t *testing.T) {
		r, voice, s := prepararPractica(t, "lmu", "Hypercar")
		s.State.Session.Kind.Value.Tag = domain.SessionKindRace
		var out bytes.Buffer
		s.State.Player.Fuel = domain.Fuel{
			LevelL: domain.Reliable(52.0), CapacityL: domain.Reliable(100.0), PerLapL: domain.Reliable(4.0),
			Energy: domain.Reliable(0.54), EnergyPerLap: domain.Estimated(0.05),
		}
		stepPhoto(t, r, s, time.Second, &out)
		s.State.Player.Fuel.LevelL.Value = 49.0 // 12.25 vueltas
		s.State.Player.Fuel.Energy.Value = 0.52 // 10.4 vueltas -> manda energía
		stepPhoto(t, r, s, 2*time.Second, &out)
		if len(voice.intents) != 0 {
			t.Fatalf("debía esperar a energía, sonó %v", voice.intents)
		}
		s.State.Player.Fuel.Energy.Value = 0.49
		stepPhoto(t, r, s, 5*time.Second, &out)
		if got := keysOf(voice.intents); !slices.Equal(got, []string{"energy.half"}) {
			t.Fatalf("avisos %v, quería [energy.half]", got)
		}
	})
	t.Run("sin consumos compara nivel/capacidad con energía", func(t *testing.T) {
		for _, c := range []struct {
			name         string
			fuel, energy float64
			want         string
		}{
			{"empate para combustible", 0.49, 0.49, "fuel.low_half_tank"},
			{"energía menor gana energía", 0.49, 0.47, "energy.half"},
			{"combustible menor gana combustible", 0.47, 0.49, "fuel.low_half_tank"},
		} {
			t.Run(c.name, func(t *testing.T) {
				r, voice, s := prepararPractica(t, "lmu", "Hypercar")
				s.State.Session.Kind.Value.Tag = domain.SessionKindRace
				var out bytes.Buffer
				s.State.Player.Fuel = domain.Fuel{
					LevelL: domain.Reliable(52.0), CapacityL: domain.Reliable(100.0),
					Energy: domain.Reliable(0.52),
				}
				stepPhoto(t, r, s, time.Second, &out)
				s.State.Player.Fuel.LevelL.Value = c.fuel * 100
				s.State.Player.Fuel.Energy.Value = c.energy
				stepPhoto(t, r, s, 2*time.Second, &out)
				if got := keysOf(voice.intents); !slices.Equal(got, []string{c.want}) {
					t.Fatalf("avisos %v, quería [%s]", got, c.want)
				}
			})
		}
	})
}

func TestPracticaRespetaAjusteCombustibleYPeleaYNoCortaSeguridad(t *testing.T) {
	t.Run("respeta Families.Fuel, no Strategy", func(t *testing.T) {
		r, voice, s := prepararPractica(t, "lmu", "LMP2")
		configure(t, r, func(cfg *ipc.EngineerSettings2) {
			cfg.Volume = 100
			cfg.Strategy = false
			cfg.Families.Fuel = true
		})
		r.voice = &vozPractica{brief: brief{voice}}
		var out bytes.Buffer
		setHistory(&s.State.Player.Fuel, 4.0, 4.0, 4.0)
		s.State.Cars[0].Laps.Value = 3
		s.State.Player.Fuel.LevelL = domain.Reliable(20.0)
		stepPhoto(t, r, s, time.Second, &out)
		s.State.Cars[0].Laps.Value = 4
		s.State.Player.Fuel.LevelL = domain.Reliable(15.0)
		stepPhoto(t, r, s, 2*time.Second, &out)
		if got := keysOf(voice.intents); !slices.Equal(got, []string{"fuel.laps_3"}) {
			t.Fatalf("con Strategy=false y Fuel=true debía sonar fuel.laps_3, sonó %v", got)
		}
		configure(t, r, func(cfg *ipc.EngineerSettings2) {
			cfg.Volume = 100
			cfg.Strategy = true
			cfg.Families.Fuel = false
		})
		r.voice = &vozPractica{brief: brief{voice}}
		voice.intents = nil
		s.State.Cars[0].Laps.Value = 5
		s.State.Player.Fuel.LevelL = domain.Reliable(11.0)
		stepPhoto(t, r, s, 3*time.Second, &out)
		if len(voice.intents) != 0 {
			t.Fatalf("con Fuel=false no debía sonar nada: %v", voice.intents)
		}
	})
	t.Run("importancia media: callado en pelea <1 s y sin cortar seguridad", func(t *testing.T) {
		r, _, s := prepararPractica(t, "lmu", "Hypercar")
		s.State.Session.Kind.Value.Tag = domain.SessionKindRace
		race(s, 0.8, 9)
		var out bytes.Buffer
		stepPhoto(t, r, s, time.Second, &out)
		for it := FuelLaps5; it <= EnergyHalf; it++ {
			if r.allows(&Message{Intent: it, ExpiresAt: time.Hour}, time.Second) {
				t.Errorf("%s no debía permitirse a 0,8 s", it.Key())
			}
			if preempts(it, BoxThisLap) || preempts(it, Yellow) || preempts(it, CarLeft) {
				t.Errorf("%s no debía cortar seguridad ni órdenes", it.Key())
			}
			if !preempts(BoxThisLap, it) || !preempts(Yellow, it) || !preempts(CarLeft, it) {
				t.Errorf("%s debía ceder ante seguridad y órdenes", it.Key())
			}
		}
	})
}

func TestBarajaPracticaNoAlteraOtrasBarajas(t *testing.T) {
	a := newDecks(3049)
	b := newDecks(3049)
	for range 20 {
		v, _ := b.peek(FuelLaps3, 0)
		b.spend(FuelLaps3, v)
		v, _ = b.peek(EnergyHalf, 0)
		b.spend(EnergyHalf, v)
	}
	for _, it := range []Intent{Blue, WindowOpens, PitExitNoRefuel} {
		va, _ := a.peek(it, 0)
		vb, _ := b.peek(it, 0)
		if va != vb {
			t.Errorf("%s cambió variante: %d vs %d", it.Key(), va, vb)
		}
	}
}
