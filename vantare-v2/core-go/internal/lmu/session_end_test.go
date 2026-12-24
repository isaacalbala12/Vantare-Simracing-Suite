package lmu

import (
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
)

// moment es lo que cambia de una imagen a otra en una sesión.
type moment struct {
	clock    float64
	phase    byte
	laps     uint16 // las del primero de la lista
	finished bool   // el primero ya vio la bandera a cuadros
	garage   bool
	onTrack  bool // el piloto, fuera de boxes
	mine     byte // mFinishStatus del piloto
	empty    bool // menú: sin coches
}

type limits struct {
	number int32
	end    float64
	laps   int32
}

// watch pasa las imágenes por el traductor, una cada 200 ms salvo gaps.
func watch(t *testing.T, s limits, gaps map[int]time.Duration, moments []moment) []domain.Session {
	t.Helper()
	base, build := frame47(t)
	var tr translator
	var out []domain.Session
	at := time.Duration(0)
	for i, m := range moments {
		b := slices.Clone(base)
		put32(b, 1696, s.number)
		put64(b, 1700, m.clock)
		put64(b, 1708, s.end)
		put32(b, 1716, s.laps)
		b[gamePhaseOffset] = m.phase
		for row := range 47 {
			r := b[scoringBase+row*scoringStride:]
			r[100], r[101] = 0, 0
			if m.garage && r[196] == 1 {
				r[507] = 1
			}
			if m.onTrack && r[196] == 1 {
				r[198] = 0
				r[103] = m.mine
			}
		}
		b[scoringBase+100] = byte(m.laps)
		if m.finished {
			b[scoringBase+103] = 1
		}
		if m.empty {
			put32(b, 1736, 0)
		}
		at += 200*time.Millisecond + gaps[i]
		o, err := tr.observe(b, build, at)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, o.State.Session)
	}
	return out
}

func finishes(sessions []domain.Session) (out []domain.Quality[float64]) {
	for _, s := range sessions {
		out = append(out, s.Timing.FinishedAtS)
	}
	return
}

const timed = 1<<31 - 1

// El final sale una vez, con el reloj de la imagen que lo dice, y ya no cambia.
func TestSessionEndIsPublishedOnce(t *testing.T) {
	none := domain.Quality[float64]{}
	practiceLimits := limits{1, 600, timed}
	for name, tc := range map[string]struct {
		s       limits
		gaps    map[int]time.Duration
		moments []moment
		want    []domain.Quality[float64]
	}{
		"práctica": {practiceLimits, nil,
			[]moment{{clock: 599.9, phase: 5}, {clock: 600.1, phase: 5}, {clock: 600.3, phase: 8}, {clock: 600.5, phase: 8}, {clock: 640, phase: 9}},
			[]domain.Quality[float64]{none, none, domain.Reliable(600.3), domain.Reliable(600.3), domain.Reliable(600.3)}},
		"clasificación": {limits{5, 900, timed}, nil,
			[]moment{{clock: 899.9, phase: 5}, {clock: 900.1, phase: 8}},
			[]domain.Quality[float64]{none, domain.Reliable(900.1)}},
		"clasificación con el piloto en su vuelta": {limits{5, 900, timed}, nil,
			[]moment{{clock: 899.9, phase: 5, onTrack: true}, {clock: 900.1, phase: 5, onTrack: true, finished: true}, {clock: 900.3, phase: 8, onTrack: true}, {clock: 900.5, phase: 8, onTrack: true, mine: 1}, {clock: 900.7, phase: 8, onTrack: true, mine: 1}},
			[]domain.Quality[float64]{none, none, none, domain.Reliable(900.5), domain.Reliable(900.5)}},
		"práctica, y entra en boxes tras la bandera": {practiceLimits, nil,
			[]moment{{clock: 599.9, phase: 5, onTrack: true}, {clock: 600.1, phase: 8, onTrack: true}, {clock: 600.3, phase: 8}},
			[]domain.Quality[float64]{none, none, domain.Reliable(600.3)}},
		"clasificación, el piloto abandona": {limits{5, 900, timed}, nil,
			[]moment{{clock: 899.9, phase: 5, onTrack: true}, {clock: 900.1, phase: 8, onTrack: true, mine: 2}},
			[]domain.Quality[float64]{none, domain.Reliable(900.1)}},
		"carrera, el líder antes que el piloto": {limits{10, 3600, timed}, nil,
			[]moment{{clock: 3601, phase: 5, laps: 20, onTrack: true}, {clock: 3601.2, phase: 8, laps: 21, finished: true, onTrack: true}},
			[]domain.Quality[float64]{none, domain.Reliable(3601.2)}},
		"carrera por tiempo, por la bandera": {limits{10, 3600, timed}, nil,
			[]moment{{clock: 3601, phase: 5, laps: 20}, {clock: 3601.2, phase: 5, laps: 21, finished: true}, {clock: 3601.4, phase: 8, laps: 21, finished: true}},
			[]domain.Quality[float64]{none, domain.Reliable(3601.2), domain.Reliable(3601.2)}},
		"carrera por vueltas": {limits{10, 0, 12}, nil,
			[]moment{{clock: 1500, phase: 5, laps: 11}, {clock: 1500.2, phase: 5, laps: 12, finished: true}},
			[]domain.Quality[float64]{none, domain.Reliable(1500.2)}},
		"bandera roja, garaje y vuelta de coche de seguridad": {limits{10, 3600, timed}, nil,
			[]moment{{clock: 700, phase: 5, laps: 3}, {clock: 700.2, phase: 7, laps: 3}, {clock: 700.4, phase: 7, laps: 3, garage: true}, {clock: 700.6, phase: 3, laps: 3}, {clock: 700.8, phase: 6, laps: 3}},
			[]domain.Quality[float64]{none, none, none, none, none}},
		"un rival marcado como acabado sin que toque": {limits{10, 3600, 40}, nil,
			[]moment{{clock: 700, phase: 5, laps: 3}, {clock: 700.2, phase: 5, laps: 3, finished: true}},
			[]domain.Quality[float64]{none, none}},
		"tiempo agotado sin bandera": {practiceLimits, nil,
			[]moment{{clock: 599, phase: 5}, {clock: 620, phase: 5}},
			[]domain.Quality[float64]{none, none}},
		"corte de diez segundos": {practiceLimits, map[int]time.Duration{1: 10 * time.Second},
			[]moment{{clock: 300, phase: 5}, {clock: 310, phase: 5}, {clock: 310.2, phase: 5}},
			[]domain.Quality[float64]{none, none, none}},
		"acaba durante un corte": {practiceLimits, map[int]time.Duration{1: 10 * time.Second},
			[]moment{{clock: 595, phase: 5}, {clock: 605, phase: 8}, {clock: 605.2, phase: 8}, {clock: 605.4, phase: 8}},
			// Tras el corte, la primera imagen aún no es de fiar.
			[]domain.Quality[float64]{none, domain.Stale(605.0), domain.Estimated(605.0), domain.Estimated(605.0)}},
		"reiniciada": {practiceLimits, nil,
			[]moment{{clock: 599.9, phase: 5}, {clock: 600.1, phase: 8}, {clock: 0.2, phase: 5}, {clock: 600, phase: 5}, {clock: 600.2, phase: 8}},
			[]domain.Quality[float64]{none, domain.Reliable(600.1), none, none, domain.Reliable(600.2)}},
		"reiniciada antes de acabar": {practiceLimits, nil,
			[]moment{{clock: 300, phase: 5}, {clock: 0.2, phase: 0}, {clock: 0.4, phase: 5}},
			[]domain.Quality[float64]{none, none, none}},
		"conectarse con la sesión acabada": {practiceLimits, nil,
			[]moment{{clock: 650, phase: 8}, {clock: 650.2, phase: 8}},
			[]domain.Quality[float64]{none, none}},
		"la nueva hereda la fase un instante": {practiceLimits, nil,
			[]moment{{clock: 0.2, phase: 8}, {clock: 0.4, phase: 5}, {clock: 600.2, phase: 8}},
			[]domain.Quality[float64]{none, none, domain.Estimated(600.2)}},
		"menú": {practiceLimits, nil,
			[]moment{{clock: 300, phase: 5}, {clock: 300.2, phase: 8, empty: true}},
			[]domain.Quality[float64]{none, none}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := finishes(watch(t, tc.s, tc.gaps, tc.moments)); !slices.Equal(got, tc.want) {
				t.Errorf("finales %v\nse esperaba %v", got, tc.want)
			}
		})
	}
}

func TestStartPhaseOnlyExistsBeforeTheFirstLapOfARace(t *testing.T) {
	moments := []moment{{phase: 0}, {phase: 1}, {phase: 2}, {phase: 3}, {phase: 4}, {phase: 5}, {phase: 6}, {phase: 7}, {phase: 3, laps: 2}, {phase: 5, laps: 2}, {phase: 8, laps: 2}}
	for i := range moments {
		moments[i].clock = 1 + float64(i)/5
	}
	none := domain.Quality[domain.StartPhase]{}
	want := []domain.Quality[domain.StartPhase]{none, domain.Reliable(domain.StartPhaseGrid), domain.Reliable(domain.StartPhaseGrid),
		domain.Reliable(domain.StartPhaseFormation), domain.Reliable(domain.StartPhaseCountdown), domain.Reliable(domain.StartPhaseRacing),
		domain.Reliable(domain.StartPhaseRacing), none, none, domain.Reliable(domain.StartPhaseRacing), none}
	for i, s := range watch(t, limits{10, 3600, timed}, nil, moments) {
		if s.Timing.StartPhase != want[i] {
			t.Errorf("fase %d con %d vueltas: %+v, se esperaba %+v", moments[i].phase, moments[i].laps, s.Timing.StartPhase, want[i])
		}
	}
	for _, s := range watch(t, limits{1, 3600, timed}, nil, moments) {
		if s.Timing.StartPhase != none {
			t.Fatalf("práctica con fase de salida %+v", s.Timing.StartPhase)
		}
	}
}

// La posición de salida sale solo en carrera y si cada coche trae la suya. La
// grabación sin limpiar trae del 1 al 44 sin repetir.
func TestGridPosition(t *testing.T) {
	observe := func(change func([]byte)) []domain.Car {
		b := real44(t)
		change(b)
		var tr translator
		o, err := tr.observe(b, "1.3.0.0", ms(1))
		if err != nil {
			t.Fatal(err)
		}
		return o.State.Cars
	}
	race := func(b []byte) { put32(b, 1696, 10) }
	seen := map[uint32]bool{}
	for _, c := range observe(race) {
		if c.GridPosition.Level != domain.QualityEstimated {
			t.Fatalf("sin posición de salida: %+v", c.GridPosition)
		}
		seen[c.GridPosition.Value] = true
	}
	if len(seen) != 44 || !seen[1] || !seen[44] {
		t.Errorf("posiciones de salida %v", seen)
	}
	for name, change := range map[string]func([]byte){
		"práctica": func([]byte) {},
		"repetida": func(b []byte) { race(b); put32(b, scoringBase+460, 7); put32(b, scoringBase+scoringStride+460, 7) },
	} {
		if q := observe(change)[2].GridPosition; q != (domain.Quality[uint32]{}) {
			t.Errorf("%s: %+v", name, q)
		}
	}
	last := observe(func(b []byte) { race(b); put32(b, scoringBase+460, 104) })
	if last[0].GridPosition != domain.Estimated(uint32(104)) {
		t.Errorf("la última de la parrilla: %+v", last[0].GridPosition)
	}
	cars := observe(func(b []byte) { race(b); put32(b, scoringBase+460, -1) })
	if cars[0].GridPosition.Level != domain.QualityUnavailable || cars[1].GridPosition.Level != domain.QualityEstimated {
		t.Errorf("sin clasificar: %+v %+v", cars[0].GridPosition, cars[1].GridPosition)
	}
}

// El compuesto llega por la vista recortada, también el de los rivales.
func TestTyreCompound(t *testing.T) {
	raw, build := frame47(t)
	put := func(row int, front, rear string) {
		tele := raw[telemetryBase+slotRow(raw, row)*telemetryStride+compoundOffset:]
		copy(tele[:18], front+"\x00")
		copy(tele[18:36], rear+"\x00")
	}
	put(0, "Medium", "Medium")
	put(1, "WET", "WET")
	put(2, "Soft", "Hard")
	put(3, "P2M", "P2M")
	put(4, "Hard", "Hard")
	// Un rival con otro compuesto solo en la rueda trasera derecha.
	put(5, "Soft", "Soft")
	raw[telemetryBase+slotRow(raw, 5)*telemetryStride+wheelCompoundOffset+3*wheelStride] = 2
	partial := make([]byte, objectOutSize)
	if err := readUsed(partial, raw); err != nil {
		t.Fatal(err)
	}
	var tr translator
	o, err := tr.observe(partial, build, ms(1))
	if err != nil {
		t.Fatal(err)
	}
	none := domain.Quality[domain.TyreCompound]{}
	for i, want := range []domain.Quality[domain.TyreCompound]{domain.Reliable(domain.TyreCompoundMedium), domain.Reliable(domain.TyreCompoundWet), none, none, domain.Reliable(domain.TyreCompoundHard), none} {
		if got := o.State.Cars[i].TyreCompound; got != want {
			t.Errorf("coche %d: %+v, se esperaba %+v", i, got, want)
		}
	}
}

// slotRow es la fila de telemetría del coche de una fila de clasificación.
func slotRow(b []byte, row int) int {
	for i := range 47 {
		if i32(b, telemetryBase+i*telemetryStride) == i32(b, scoringBase+row*scoringStride) {
			return i
		}
	}
	panic("sin telemetría")
}

// La integridad de la carrocería sale de los golpes; en el garaje, donde LMU no
// refresca la telemetría, o con un valor imposible, hueco.
func TestBodyIntegrity(t *testing.T) {
	raw, build := frame47(t)
	row := 0
	for raw[scoringBase+row*scoringStride+196] != 1 {
		row++
	}
	tele := raw[telemetryBase+slotRow(raw, row)*telemetryStride:]
	none := domain.Quality[float64]{}
	for _, tc := range []struct {
		dents    [8]byte
		detached byte
		clock    float64
		want     domain.Quality[float64]
	}{
		{[8]byte{}, 0, 50, domain.Estimated(1.0)},
		{[8]byte{1}, 0, 50, domain.Estimated(0.9375)},
		{[8]byte{2, 0, 0, 2}, 0, 50, domain.Estimated(0.75)},
		{[8]byte{2, 2, 2, 2, 2, 2, 2, 2}, 1, 50, domain.Estimated(0.0)},
		{[8]byte{}, 1, 50, domain.Estimated(0.875)},
		{[8]byte{3}, 0, 50, none},
		{[8]byte{}, 2, 50, none},
		{[8]byte{}, 0, 0, none},
	} {
		copy(tele[544:552], tc.dents[:])
		tele[542] = tc.detached
		put64(tele, 12, tc.clock)
		var tr translator
		o, err := tr.observe(raw, build, ms(1))
		if err != nil {
			t.Fatal(err)
		}
		d := o.State.Player.Damage
		if d.Body != tc.want || d.Aero != none || d.Suspension != none {
			t.Errorf("golpes %v, pieza suelta %d, reloj %v: %+v, se esperaba %+v", tc.dents, tc.detached, tc.clock, d, tc.want)
		}
	}
}
