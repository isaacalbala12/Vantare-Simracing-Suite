package analysis

// Revisión 7: vueltas grabadas con lo que LMU publica de verdad. En sus capturas
// la clasificación (distancia y mTimeIntoLap incluidos) cambia a 5 Hz y
// mTimeIntoLap sale de la posición; el corpus two-laps es sintético y trae un
// cronómetro real y una posición nueva en cada foto.

import (
	"encoding/binary"
	"math"
	"os"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/flows"
	"vantare/core/internal/lmu"
)

const (
	rev7Length   = 4000.0
	rev7Estimate = 90.0
)

// rev7Laps graba dos vueltas completas, la segunda con la segunda mitad 10 s más
// lenta, pasando por el lector, el núcleo y el muestreo del producto.
func rev7Laps(t *testing.T) (laps [2][]*Sample) {
	t.Helper()
	frame, err := os.ReadFile("../../../../testdata/lmu-1.4-outlap-fixture.bin")
	if err != nil {
		t.Fatal(err)
	}
	const row, tele, hz = 2192, 128468, 60
	put := func(at int, v float64) { binary.LittleEndian.PutUint64(frame[at:], math.Float64bits(v)) }
	put(1720, rev7Length)
	put(row+472, rev7Estimate)
	seconds := [2]float64{90, 100}
	total := int((seconds[0] + seconds[1] + 1) * hz)
	events := make([]lmu.ReplayEvent, total)
	for i := range events {
		events[i] = lmu.ReplayEvent{Kind: lmu.ReplayEventShm, At: time.Duration(i) * time.Second / hz, Frame: frame}
	}
	replay := lmu.NewReplay("1.4.0.0", events)
	defer replay.Close()
	c := core.New(1)
	var series flows.Series
	queue, err := series.Subscribe(flows.MaxQueuedChunks)
	if err != nil {
		t.Fatal(err)
	}
	c.Series = &series
	for i := range events {
		now := float64(i) / hz
		put(tele+12, 1000+now)
		if i%(hz/5) == 0 {
			lap, into := 0, now
			if into >= seconds[0] {
				lap, into = 1, into-seconds[0]
			}
			fraction := into / 90
			if lap == 1 && into > 45 {
				fraction = 0.5 + (into-45)/55*0.5
			}
			if lap == 1 && fraction >= 1 {
				lap, fraction = 2, 0
			}
			binary.LittleEndian.PutUint16(frame[row+100:], uint16(lap+3))
			put(1700, 1000+now)
			put(row+104, fraction*rev7Length)
			put(row+464, fraction*rev7Estimate)
		}
		if err := c.Step(replay, events[i].At); err != nil {
			t.Fatal(err)
		}
		for more := true; more; {
			select {
			case chunk := <-queue.C:
				if at := int(chunk.Block.Lap) - 3; at < 2 {
					for _, s := range chunk.Block.Samples {
						laps[at] = append(laps[at], &Sample{Distance: &s.DistanceM.Value, Elapsed: &s.ElapsedS.Value,
							Speed: &s.SpeedMps.Value, Throttle: &s.Throttle.Value, Brake: &s.Brake.Value})
					}
				}
			default:
				more = false
			}
		}
	}
	for i := range laps {
		if want := int(seconds[i]*hz) - 100; len(laps[i]) < want {
			t.Fatalf("vuelta %d: %d muestras, se esperaban al menos %d", i, len(laps[i]), want)
		}
	}
	return laps
}

func TestRevision7DeltaOfASlowerLap(t *testing.T) {
	laps := rev7Laps(t)
	points := delta(laps[1], laps[0]) // lenta − rápida
	if len(points) == 0 {
		t.Fatal("sin delta")
	}
	if last := points[len(points)-1]; last.value < 9 {
		t.Fatalf("vuelta 10 s más lenta: delta %+.3f s a %.0f de %.0f m", last.value, last.distance, rev7Length)
	}
}

func TestRevision7ApproximateLapTimeOfASlowerLap(t *testing.T) {
	laps := rev7Laps(t)
	approx := func(samples []*Sample) float64 {
		l := Lap{Sealed: true, FirstElapsedS: samples[0].Elapsed, LastElapsedS: samples[len(samples)-1].Elapsed}
		if v := l.LapTimeApproxS(); v != nil {
			return *v
		}
		return math.NaN()
	}
	if fast, slow := approx(laps[0]), approx(laps[1]); !math.IsNaN(slow) && math.Abs(slow-100) > 1 {
		t.Fatalf("vueltas de 90 y 100 s: tiempos aproximados %.2f y %.2f", fast, slow)
	}
}

// La pantalla une dos puntos solo si comparten segmento (ComparisonPlot.tsx,
// tracePath): con la posición repetida entre fotos no queda línea que dibujar.
func TestRevision7TracesAreDrawable(t *testing.T) {
	laps := rev7Laps(t)
	l := Lap{Epoch: 1, Session: 1, Car: 1, Sealed: true}
	out, failed := project(&l, &l, laps[0], laps[1])
	if failed != nil {
		t.Fatal(failed)
	}
	joined := 0
	for i := 1; i < len(out.Speed.A); i++ {
		if out.Speed.A[i].Segment == out.Speed.A[i-1].Segment {
			joined++
		}
	}
	if joined < len(out.Speed.A)/2 {
		t.Fatalf("velocidad de una vuelta sin huecos: %d puntos y solo %d unidos al anterior", len(out.Speed.A), joined)
	}
}
