package core_test

import (
	"math"
	"runtime"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
	"vantare/core/internal/lmu"
)

const (
	testdata = "../../../testdata/"
	lmu47    = testdata + "rust-port/lmu47-high-rate-60s.tar.gz"
)

func open(t testing.TB, path string, build ...string) *lmu.Replay {
	t.Helper()
	replay, err := lmu.OpenReplay(path, build...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { replay.Close() })
	return replay
}

// recording lee entera la grabación larga (47 coches) a través del adaptador.
func recording(t testing.TB) []domain.Observation {
	t.Helper()
	replay := open(t, lmu47)
	var out []domain.Observation
	for {
		observation, ok, err := replay.Poll(61 * time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		out = append(out, observation)
	}
	if len(out) != 3839 || len(out[0].State.Cars) != 47 {
		t.Fatalf("grabación: %d fotos", len(out))
	}
	return out
}

// driving reproduce la grabación sin fin con el reloj siempre avanzando. El
// corpus está entero en boxes, así que además pone a rodar al jugador para que
// combustible, delta, stint y tendencia trabajen de verdad.
type driving struct {
	rows []domain.Observation
	n    int
}

func (d *driving) next() *domain.Observation {
	o := &d.rows[d.n%len(d.rows)]
	at := time.Duration(d.n) * 16 * time.Millisecond
	o.Origin.ReceivedAt, o.Origin.SourceTime, o.Origin.HasSourceTime = at, at, true
	const photosPerLap = 1000
	lap, part := uint32(d.n/photosPerLap), float64(d.n%photosPerLap)/photosPerLap
	// En carrera y con el reloj andando, para que el avance, las horas de paso y
	// las diferencias de clase trabajen.
	o.State.Session.ElapsedS = domain.Reliable(at.Seconds())
	o.State.Session.Kind = domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace})
	for i := range o.State.Cars {
		car := &o.State.Cars[i]
		done := float64(d.n)/photosPerLap + float64(len(o.State.Cars)-i)*0.008
		lap, part := uint32(done), done-math.Floor(done)
		car.InPits = domain.Reliable(false)
		car.Laps = domain.Reliable(lap)
		car.LapDistanceM = domain.Reliable(part * 5000)
		car.LapElapsedS = domain.Reliable(part * 16)
		car.TrackTimeS = car.LapElapsedS
		car.RelativeS = domain.Reliable(float64(i-20) + part)
	}
	o.State.Session.TrackLengthM = domain.Reliable(5000.0)
	if player := o.State.Player; player != nil {
		player.Fuel.LevelL = domain.Reliable(100 - float64(lap%20)*3 - part*3)
	}
	d.n++
	return o
}

type sink struct{ sequence uint64 }

func (s *sink) Observe(_, next *domain.Snapshot) { s.sequence = next.Sequence }

func TestSteadyStateDoesNotAllocate(t *testing.T) {
	source := &driving{rows: grid(recording(t), 100)}
	c := core.New(1)
	c.Events = &sink{}
	reader := c.Subscribe()
	var photo domain.Photo
	step := func() {
		o := source.next()
		if err := c.Observe(o); err != nil {
			t.Fatal(err)
		}
		c.Tick(o.Origin.ReceivedAt)
		reader.Latest(&photo)
	}
	for range 3 * len(source.rows) {
		step()
	}
	if player := photo.State.Player; player == nil || player.Fuel.PerLapL.Level != domain.QualityEstimated ||
		player.DeltaBestS.Level == domain.QualityUnavailable {
		t.Fatalf("las derivaciones con memoria no están trabajando: %+v", player)
	}
	// Tres vueltas enteras, con sus cierres, sin una sola reserva.
	if n := testing.AllocsPerRun(3000, step); n != 0 {
		t.Fatalf("%v reservas por foto", n)
	}
}

// El Go antiguo perdía unos 25 MB por hora. Cien pasadas de la grabación son
// 383 900 fotos: más de hora y media a 60 Hz.
func TestMemoryDoesNotGrow(t *testing.T) {
	if testing.Short() {
		t.Skip("larga")
	}
	source := &driving{rows: recording(t)}
	c := core.New(1)
	reader := c.Subscribe()
	var photo domain.Photo
	pass := func(n int) {
		for i := range len(source.rows) {
			o := source.next()
			// Cambios de sesión y silencios, para recorrer reinicios y caducidad.
			o.State.Session.ID = domain.SessionID(n / 10)
			if err := c.Observe(o); err != nil {
				t.Fatal(err)
			}
			if i == len(source.rows)/2 {
				c.Tick(o.Origin.ReceivedAt + time.Second)
			}
			reader.Latest(&photo)
		}
	}
	heap := func() (uint64, uint64) {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc, m.HeapObjects
	}
	for n := range 10 {
		pass(n)
	}
	before, objects := heap()
	for n := 10; n < 100; n++ {
		pass(n)
	}
	after, objectsAfter := heap()
	t.Logf("heap %d → %d bytes, objetos %d → %d", before, after, objects, objectsAfter)
	if after > before+256<<10 {
		t.Fatalf("la memoria crece: %d → %d bytes", before, after)
	}
	runtime.KeepAlive(source)
	runtime.KeepAlive(c)
}

func BenchmarkPhoto47(b *testing.B) { benchmarkPhoto(b, 47) }

func BenchmarkPhoto100(b *testing.B) { benchmarkPhoto(b, 100) }

// grid completa la parrilla grabada hasta n coches.
func grid(rows []domain.Observation, n int) []domain.Observation {
	for r := range rows {
		cars := rows[r].State.Cars
		for i := len(cars); i < n; i++ {
			car := cars[i%47]
			car.ID, car.Position = domain.CarID(1000+i), domain.Reliable(uint32(i+1))
			cars = append(cars[:i:i], car)
		}
		rows[r].State.Cars = cars
	}
	return rows
}

func benchmarkPhoto(b *testing.B, cars int) {
	source := &driving{rows: grid(recording(b), cars)}
	c := core.New(1)
	reader := c.Subscribe()
	var photo domain.Photo
	for range len(source.rows) {
		if err := c.Observe(source.next()); err != nil {
			b.Fatal(err)
		}
		reader.Latest(&photo)
	}
	b.Run("nucleo", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := c.Observe(source.next()); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("copia del lector", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			reader.Latest(&photo)
		}
	})
	b.Run("codificacion", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := ipc.SnapshotToJSON(latest(c)); err != nil {
				b.Fatal(err)
			}
		}
	})
}
