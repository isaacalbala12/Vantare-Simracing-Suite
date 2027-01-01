package engineer

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
)

func pitCircuit(s *domain.Snapshot) {
	s.Origin.Source.Simulator = "lmu"
	s.State.Session.ID = 1
	s.State.Session.TrackName = domain.Reliable("Spa")
	s.State.Session.TrackLengthM = domain.Reliable(5000.0)
	s.State.Session.State = domain.Reliable(domain.SessionStateRunning)
	s.State.Session.Kind = domain.Reliable(domain.SessionKind{Tag: domain.SessionKindPractice})
}

func driveOnTrack(s *domain.Snapshot, car *domain.Car, step time.Duration, target float64, send func()) {
	length := s.State.Session.TrackLengthM.Value
	run := .5 * length
	start := math.Mod(target-run+length, length)
	const speed = 50.0
	car.InPits = domain.Reliable(false)
	car.VelocityMps = domain.Reliable([2]float64{speed, 0})
	stepM := speed * step.Seconds()
	for driven := 0.0; driven < run; driven += stepM {
		car.LapDistanceM = domain.Estimated(math.Mod(start+driven, length))
		send()
	}
	car.LapDistanceM = domain.Estimated(target)
	send()
}

func TestEntradaAprendida(t *testing.T) {
	s := moving()
	pitCircuit(s)
	var w pitEntryWatch
	step := 100 * time.Millisecond
	// Los paquetes pueden llegar juntos a la radio; se mide el reloj del núcleo.
	send := func() {
		s.Origin.ReceivedAt += step
		w.see(s, 0, false)
	}
	pass := func(kind domain.SessionKindTag, a, b float64) {
		s.State.Session.Kind.Value.Tag = kind
		car := &s.State.Cars[1]
		driveOnTrack(s, car, step, a, send)
		car.InPits, car.LapDistanceM = domain.Reliable(true), domain.Estimated(b)
		send()
	}
	pass(domain.SessionKindPractice, 4246, 4250)
	if w.entry.to != 0 {
		t.Fatal("una sola observación")
	}
	pass(domain.SessionKindQualifying, 4244, 4249)
	if w.entry != (entryRange{4244, 4250}) {
		t.Fatal("dos observaciones de un rival", w.entry)
	}
	pass(domain.SessionKindRace, 4697, 4701)
	if w.entry.from != 4244 {
		t.Fatal("una muestra discrepante sustituyó lo aprendido", w.entry)
	}
	pass(domain.SessionKindRace, 4699, 4703)
	if w.entry != (entryRange{4697, 4703}) {
		t.Fatal("dos discrepantes concordantes deben sustituir lo anterior", w.entry)
	}
	s.State.Session.ID++
	w.see(s, 0, false)
	if w.entry.from != 4697 {
		t.Fatal("el mismo trazado conserva la entrada entre sesiones")
	}
	for _, layout := range []struct {
		name   string
		length float64
	}{{"Spa variante", 5000}, {"Spa", 4200}, {"", 5000}, {"Spa", 0}} {
		s.State.Session.ID++
		s.State.Session.TrackName.Value, s.State.Session.TrackLengthM.Value = layout.name, layout.length
		w.see(s, 0, false)
		if w.entry.to != 0 {
			t.Fatalf("se reutilizó la entrada en %+v", layout)
		}
	}
}

func TestEntradaDescartaSaltosYPistasNoValidas(t *testing.T) {
	for name, spoil := range map[string]func(*domain.Snapshot){
		"parado":             func(s *domain.Snapshot) { s.State.Cars[1].VelocityMps.Value = [2]float64{} },
		"salto de spline":    func(s *domain.Snapshot) { s.State.Cars[1].LapDistanceM.Value += 200 },
		"salto de posición":  func(s *domain.Snapshot) { s.State.Cars[1].Pose.Value.XM += 200 },
		"coche nuevo":        func(s *domain.Snapshot) { s.State.Cars[1].ID++ },
		"distancia caducada": func(s *domain.Snapshot) { s.State.Cars[1].LapDistanceM.Level = domain.QualityStale },
		"boxes caducado":     func(s *domain.Snapshot) { s.State.Cars[1].InPits.Level = domain.QualityStale },
		"preparación":        func(s *domain.Snapshot) { s.State.Session.State.Value = domain.SessionStatePreparing },
		"formación": func(s *domain.Snapshot) {
			s.State.Session.Timing.StartPhase = domain.Reliable(domain.StartPhaseFormation)
		},
		"sin fase de sesión":  func(s *domain.Snapshot) { s.State.Session.State = domain.Quality[domain.SessionState]{} },
		"desconectado":        func(s *domain.Snapshot) { s.State.SourceState = domain.SourceStateLost },
		"se saltó una sesión": func(s *domain.Snapshot) { s.State.Session.ID++ },
		"sin trazado":         func(s *domain.Snapshot) { s.State.Session.TrackName.Value = "" },
	} {
		t.Run(name, func(t *testing.T) {
			s := moving()
			pitCircuit(s)
			var w pitEntryWatch
			step := 100 * time.Millisecond
			at := time.Second - step
			driveOnTrack(s, &s.State.Cars[1], step, 4246.0, func() {
				at += step
				w.see(s, at, false)
			})
			s.State.Cars[1].InPits.Value = true
			s.State.Cars[1].LapDistanceM.Value = 4250
			spoil(s)
			w.see(s, at+step, false)
			if w.candidate.to != 0 {
				t.Fatalf("muestra indebida: %+v", w.candidate)
			}
		})
	}
}

func TestEntradaOrdenEnRadio(t *testing.T) {
	for _, test := range []struct {
		name                     string
		entry, distance, elapsed float64
		sector                   uint8
		last                     uint32
		want                     []Intent
	}{
		{"adelanta", 4250, 3300, 66, 1, 5, []Intent{BoxBox}},
		{"mantiene sector con margen", 4900, 3850, 77, 1, 5, []Intent{BoxThisLap}},
		{"sin aprendizaje", 0, 4300, 86, 2, 5, []Intent{BoxBox}},
		{"no ordena en primer sector tras una entrada temprana", 150, 450, 15, 0, 5, nil},
		{"no ordena en último sector tras la entrada", 4250, 4300, 86, 2, 5, nil},
		{"anuncia próxima entrada antes de meta", 150, 4200, 84, 2, 6, []Intent{BoxBox}},
	} {
		t.Run(test.name, func(t *testing.T) {
			r, voice, s := prepararOrden(t)
			pitCircuit(s)
			s.State.Session.Kind.Value.Tag = domain.SessionKindRace
			s.State.Player.Strategy.Value.LastStopLap = test.last
			s.State.Player.Telemetry.SpeedMps.Value = 50
			car := s.State.PlayerCar()
			car.LastLapS = domain.Reliable(100.0)
			car.LastSectorsS = []domain.Quality[float64]{domain.Reliable(40.0), domain.Reliable(40.0)}
			car.CurrentSector.Value, car.LapElapsedS.Value = test.sector, test.elapsed
			car.LapDistanceM = domain.Reliable(test.distance)
			if test.entry != 0 {
				r.pitEntry.track, r.pitEntry.entry = pitTrackOf(s), entryRange{test.entry, test.entry + 4}
			}
			fotosOrden(t, r, s, 0, 40)
			if test.last == 6 { // el mismo «box box» no se repite al cruzar meta
				car.Laps.Value, car.CurrentSector.Value, car.LapElapsedS.Value, car.LapDistanceM.Value = 5, 0, 0, 10
				fotosOrden(t, r, s, 40, 60)
			}
			if !slices.Equal(voice.intents, test.want) {
				t.Fatalf("oído %v, esperado %v", voice.intents, test.want)
			}
		})
	}
}

func TestEntradaNoReabreAlRetroceder(t *testing.T) {
	r, voice, s := prepararOrden(t)
	pitCircuit(s)
	s.State.Session.Kind.Value.Tag = domain.SessionKindRace
	r.pitEntry.track, r.pitEntry.entry = pitTrackOf(s), entryRange{150, 154}
	car := s.State.PlayerCar()
	car.CurrentSector.Value = 0
	car.LapDistanceM = domain.Reliable(200.0)
	fotosOrden(t, r, s, 0, 25)
	car.LapDistanceM.Value = 140
	fotosOrden(t, r, s, 25, 50)
	if len(voice.intents) != 0 {
		t.Fatalf("se volvió a ordenar en la misma vuelta: %v", voice.intents)
	}
}

func TestEntradaFaseSinEstado(t *testing.T) {
	for _, test := range []struct {
		name  string
		state domain.Quality[domain.SessionState]
		phase uint8
		want  bool
	}{
		{"LMU sin estado con verde", domain.Quality[domain.SessionState]{}, domain.PhaseGreen, true},
		{"LMU sin estado con amarilla general", domain.Quality[domain.SessionState]{}, domain.PhaseFullCourseYellow, true},
		{"LMU sin estado con fase desconocida", domain.Quality[domain.SessionState]{}, 0, false},
		{"LMU sin estado con fase de preparación", domain.Quality[domain.SessionState]{}, 3, false},
		{"LMU sin estado con fase acabada", domain.Quality[domain.SessionState]{}, 7, false},
		{"estado preparación prevalece sobre fase verde", domain.Reliable(domain.SessionStatePreparing), domain.PhaseGreen, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := moving()
			pitCircuit(s)
			s.State.Session.State = test.state
			s.State.Session.GamePhase = test.phase
			var w pitEntryWatch
			step := 100 * time.Millisecond
			var at time.Duration
			send := func() {
				at += step
				w.see(s, at, false)
			}
			car := &s.State.Cars[1]
			driveOnTrack(s, car, step, 4246, send)
			car.InPits, car.LapDistanceM = domain.Reliable(true), domain.Estimated(4250.0)
			send()
			if got := w.candidate.to != 0; got != test.want {
				t.Fatalf("candidata=%+v, esperaba aprendizaje=%v", w.candidate, test.want)
			}
		})
	}
}

func TestEntradaNoAprendeSalidaBoxes(t *testing.T) {
	s := moving()
	pitCircuit(s)
	var w pitEntryWatch
	step := 100 * time.Millisecond
	var at time.Duration
	car := &s.State.Cars[1]
	car.VelocityMps = domain.Reliable([2]float64{50, 0})
	send := func() {
		at += step
		w.see(s, at, false)
	}
	// Dos parpadeos idénticos al salir de boxes (boxes -> pista -> boxes en 5 m).
	for range 2 {
		car.InPits, car.LapDistanceM = domain.Reliable(true), domain.Estimated(300.0)
		send()
		car.InPits, car.LapDistanceM = domain.Reliable(false), domain.Estimated(305.0)
		send()
		car.InPits, car.LapDistanceM = domain.Reliable(true), domain.Estimated(310.0)
		send()
	}
	if w.entry.to != 0 || w.candidate.to != 0 {
		t.Fatalf("aprendió la salida de boxes: entrada=%+v candidata=%+v", w.entry, w.candidate)
	}
	// Dos entradas tras menos del 20 % del trazado (500 m de 5000 m) no bastan.
	for range 2 {
		car.InPits = domain.Reliable(false)
		for d := 3746.0; d <= 4246.0; d += 5 {
			car.LapDistanceM = domain.Estimated(d)
			send()
		}
		car.InPits, car.LapDistanceM = domain.Reliable(true), domain.Estimated(4250.0)
		send()
	}
	if w.entry.to != 0 || w.candidate.to != 0 {
		t.Fatalf("aprendió con menos del 20%% rodado: entrada=%+v candidata=%+v", w.entry, w.candidate)
	}
	// Dos entradas reales tras media vuelta sí se aprenden.
	for range 2 {
		driveOnTrack(s, car, step, 4246, send)
		car.InPits, car.LapDistanceM = domain.Reliable(true), domain.Estimated(4250.0)
		send()
	}
	if w.entry != (entryRange{4246, 4250}) {
		t.Fatalf("no aprendió una entrada real tras media vuelta: %+v", w.entry)
	}
}

func TestEntradaErrorMuestreo(t *testing.T) {
	for sim, hz := range map[string]int{"lmu": 5, "acc": 10} {
		for _, fraction := range []float64{.85, .94, .98, .03} {
			s := moving()
			pitCircuit(s)
			s.Origin.Source.Simulator = sim
			dt := time.Second / time.Duration(hz)
			entry := fraction * s.State.Session.TrackLengthM.Value
			car := &s.State.Cars[1]
			car.VelocityMps.Value = [2]float64{50, 0}
			var w pitEntryWatch
			var at time.Duration
			send := func() {
				at += dt
				w.see(s, at, false)
			}
			for pass := range 2 {
				before := entry + dt.Seconds()*50*(-.75+.25*float64(pass))
				after := entry + dt.Seconds()*50*(.25+.25*float64(pass))
				driveOnTrack(s, car, dt, before, send)
				car.LapDistanceM = domain.Estimated(after)
				car.InPits.Value = true
				send()
			}
			if errorM := entry - w.entry.from; w.entry.to < entry || errorM < 0 || errorM > 50*dt.Seconds() {
				t.Errorf("%s al %.0f%%: real %.2f m, intervalo %+v", sim, fraction*100, entry, w.entry)
			} else {
				t.Logf("%s al %.0f%%, %d Hz: %.2f m antes de la entrada", sim, fraction*100, hz, errorM)
			}
		}
	}
}

func TestEntradaDisco(t *testing.T) {
	for _, test := range []struct {
		name, original string
		want           bool
	}{
		{"nuevo", "", true},
		{"roto", "{", true},
		{"versión futura", `{"version":2,"entries":{"formato":"ajeno"}}`, false},
		{"carpeta inaccesible", "", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			if test.name == "carpeta inaccesible" {
				dir = filepath.Join(dir, "archivo")
				if err := os.WriteFile(dir, []byte("intacto"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(dir, "engineer-pit-entries.json")
			if test.original != "" {
				if err := os.WriteFile(path, []byte(test.original), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			s := moving()
			pitCircuit(s)
			var r Radio
			closeDisk := r.KeepPitEntries(dir)
			car := &s.State.Cars[1]
			step := 100 * time.Millisecond
			var at time.Duration
			send := func() {
				at += step
				r.updatePitEntry(s, at, false)
			}
			for range 2 {
				driveOnTrack(s, car, step, 4244.0, send)
				car.LapDistanceM = domain.Estimated(4248.0)
				car.InPits.Value = true
				send()
			}
			closeDisk()
			if r.pitEntry.entry.from != 4244 {
				t.Fatal("guardar nunca condiciona lo aprendido")
			}
			entries, _, err := readPitEntries(path)
			if test.want {
				if err != nil || len(entries) != 1 || entries[0] != (savedEntry{pitTrackOf(s).hash(), 4244, 4248}) {
					t.Fatalf("entradas=%v, error=%v", entries, err)
				}
				var again Radio
				defer again.KeepPitEntries(dir)()
				deadline := time.Now().Add(time.Second)
				for again.pitDisk.loaded.Load() == nil && time.Now().Before(deadline) {
					time.Sleep(time.Millisecond)
				}
				s.State.Session.ID++
				again.updatePitEntry(s, time.Second, false)
				if again.pitEntry.entry != r.pitEntry.entry {
					t.Fatal("la siguiente sesión no recuperó lo guardado")
				}
				s.State.Session.TrackLengthM.Value--
				again.updatePitEntry(s, 2*time.Second, false)
				if again.pitEntry.entry.to != 0 {
					t.Fatal("se cargó la entrada de otro trazado del mismo circuito")
				}
			} else if len(entries) != 0 || test.name == "versión futura" && err == nil {
				t.Fatalf("debería estar protegido: entradas=%v, error=%v", entries, err)
			}
			if test.name == "carpeta inaccesible" {
				data, err := os.ReadFile(dir)
				if err != nil || string(data) != "intacto" {
					t.Fatalf("se modificó el archivo que impedía guardar: %q, %v", data, err)
				}
			}
			if test.name == "versión futura" {
				data, err := os.ReadFile(path)
				if err != nil || string(data) != test.original {
					t.Fatalf("se modificó la versión futura: %q, %v", data, err)
				}
			}
		})
	}
}

func TestEntradaDiscoAcotado(t *testing.T) {
	dir := t.TempDir()
	var r Radio
	closeDisk := r.KeepPitEntries(dir)
	for i := range pitEntryTracks + 2 {
		r.pitDisk.jobs <- savedEntry{fmt.Sprintf("%032x", i), 4244, 4248}
	}
	closeDisk()
	entries, _, err := readPitEntries(filepath.Join(dir, "engineer-pit-entries.json"))
	if err != nil || len(entries) != pitEntryTracks || entries[0].Track != fmt.Sprintf("%032x", 2) {
		t.Fatalf("límite: %d entradas, error %v", len(entries), err)
	}
}
