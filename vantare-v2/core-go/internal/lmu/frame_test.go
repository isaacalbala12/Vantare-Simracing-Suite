package lmu

import (
	"encoding/binary"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"vantare/core/internal/domain"
)

func admitted(t testing.TB, b []byte, build string) *frame {
	t.Helper()
	f := new(frame)
	if err := f.admit(b, build); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestStartLineDistance(t *testing.T) {
	b := real44(t)
	row := scoringBase + 43*scoringStride
	put64(b, 1720, 5000)
	for _, test := range []struct {
		raw  float64
		want optional[float64]
	}{
		{-30, when(30.0, true)}, {0, when(0.0, true)}, {20, when(4980.0, true)}, {5000, when(0.0, true)},
		{5001, optional[float64]{}}, {-5001, optional[float64]{}},
	} {
		put64(b, row+104, test.raw)
		same(t, "distancia", admitted(t, b, "1.3.0.0").toStart, test.want)
	}
	put64(b, row+104, 20)
	b[row+198] = 1
	same(t, "en boxes", admitted(t, b, "1.3.0.0").toStart, optional[float64]{})
	b[row+198] = 0
	put64(b, 1720, 0)
	same(t, "sin longitud", admitted(t, b, "1.3.0.0").toStart, optional[float64]{})
}

func TestPlayerInputsFollowSlotIdentity(t *testing.T) {
	original := admitted(t, real44(t), "1.3.0.0")
	b := real44(t)
	for offset := range telemetryStride {
		b[telemetryBase+offset], b[playerTelemetry+offset] = b[playerTelemetry+offset], b[telemetryBase+offset]
	}
	b[128465] = 0
	b[scoringBase+197] = 0
	b[scoringBase+43*scoringStride+197] = 1
	f := admitted(t, b, "1.3.0.0")
	same(t, "jugador", f.player, 43)
	same(t, "entradas", f.inputs, original.inputs)
	if f.inputs.speed.value <= 15 {
		t.Errorf("velocidad: %v", f.inputs.speed)
	}
}

func TestPlayerHeadingMatchesTheGroundPlane(t *testing.T) {
	pose := admitted(t, real44(t), "1.3.0.0").vehicles[43].pose.value
	sin, cos := math.Sincos(pose.YawRad)
	for name, delta := range map[string]float64{"x": pose.XM + 487.81, "y": pose.YM + 482.82, "cos": cos + 0.867, "sin": sin + 0.497} {
		if math.Abs(delta) >= 0.01 {
			t.Errorf("%s fuera: %v", name, delta)
		}
	}
}

func TestAtypicalSessionScalarsDropOnlyTheField(t *testing.T) {
	b := real44(t)
	put64(b, 1700, -1)
	put32(b, 1696, 99)
	f := admitted(t, b, "1.3.0.0")
	same(t, "coches", f.count, 44)
	same(t, "reloj", f.clock.ok, false)
	same(t, "tipo", f.kind, unknown)
	put64(b, 1708, math.NaN())
	same(t, "fin NaN", admitted(t, b, "1.3.0.0").end.ok, false)
	b = real44(t)
	put64(b, 1708, 50) // fin anterior al reloj: la vuelta que queda
	same(t, "fin recién pasado", admitted(t, b, "1.3.0.0").end.ok, true)
	put64(b, 1700, 50+maxOvertimeS+1)
	same(t, "fin de hace demasiado", admitted(t, b, "1.3.0.0").end.ok, false)
}

func TestInvalidPlayerInputsDropOneByOne(t *testing.T) {
	b := real44(t)
	put64(b, playerTelemetry+356, math.NaN())
	put64(b, playerTelemetry+420, 1.5)
	put32(b, playerTelemetry+352, 99)
	in := admitted(t, b, "1.3.0.0").inputs
	same(t, "rpm", in.rpm.ok, false)
	same(t, "acelerador", in.throttle.ok, false)
	same(t, "marcha", in.gear.ok, false)
	same(t, "freno", in.brake.ok, true)
	same(t, "velocidad", in.speed.ok, true)
}

func TestScoringLagAppliesToRivals(t *testing.T) {
	b := real44(t)
	f := admitted(t, b, "1.3.0.0")
	scoring := b[scoringBase+43*scoringStride:]
	telemetry := b[playerTelemetry:]
	own, real := readPose(scoring, 264, 336).value, readPose(telemetry, 160, 232).value
	v := worldVelocity(telemetry, 184, 232).value
	lag := ((real.XM-own.XM)*v[0] + (real.YM-own.YM)*v[1]) / (v[0]*v[0] + v[1]*v[1])
	if math.Abs(lag-0.181292787) >= 1e-6 {
		t.Fatalf("desfase %v", lag)
	}
	rival := readPose(b[scoringBase:], 264, 336).value
	rv := worldVelocity(b[scoringBase:], 288, 336).value
	got := f.vehicles[0].pose.value
	if math.Abs(got.XM-(rival.XM+rv[0]*lag)) >= 1e-9 || math.Abs(got.YM-(rival.YM+rv[1]*lag)) >= 1e-9 || got.YawRad != rival.YawRad {
		t.Errorf("rival extrapolado: %+v", got)
	}
	same(t, "jugador sin extrapolar", f.vehicles[43].pose.value, real)

	// Un salto incompatible no desplaza a los rivales.
	put64(telemetry, 160, own.XM+v[0]*60)
	put64(telemetry, 176, own.YM+v[1]*60)
	same(t, "teletransporte", admitted(t, b, "1.3.0.0").vehicles[0].pose.value, rival)
}

func TestStandingPlayerHasNoObservableLag(t *testing.T) {
	b := real44(t)
	rival := readPose(b[scoringBase:], 264, 336).value
	clear(b[playerTelemetry+184 : playerTelemetry+208])
	same(t, "parado", admitted(t, b, "1.3.0.0").vehicles[0].pose.value, rival)
}

func TestBestAndCurrentSectorsAreCumulative(t *testing.T) {
	b := real44(t)
	for at, v := range map[int]float64{128: 69.1, 136: 141.7, 144: 207.9, 176: 68.98} {
		put64(b, scoringBase+at, v)
	}
	binary.LittleEndian.PutUint32(b[scoringBase+528:], math.Float32bits(69))
	binary.LittleEndian.PutUint32(b[scoringBase+532:], math.Float32bits(141.6))
	v := admitted(t, b, "1.3.0.0").vehicles[0]
	for i, want := range []float64{69.1, float64(float32(141.6)) - 69, 207.9 - float64(float32(141.6))} {
		if math.Abs(v.bestSectors[i].value-want) >= 1e-9 {
			t.Errorf("mejor S%d: %v", i+1, v.bestSectors[i])
		}
	}
	same(t, "en curso", v.currentSectors, [2]optional[float64]{when(68.98, true), {}})
	same(t, "rival sin bandera", v.lapCounts.ok, false)
	put64(b, scoringBase+184, 141.0)
	same(t, "S2 en curso", admitted(t, b, "1.3.0.0").vehicles[0].currentSectors[1], when(141.0-68.98, true))
	untouched := admitted(t, real44(t), "1.3.0.0").vehicles[0]
	same(t, "sin vueltas", untouched.bestSectors, [3]optional[float64]{})
	same(t, "sin sectores", untouched.currentSectors, [2]optional[float64]{})
}

func TestSectorDistanceProgressAndLimits(t *testing.T) {
	f := admitted(t, real44(t), "1.3.0.0")
	same(t, "sector", f.vehicles[43].sector, uint8(0))
	for i := range f.vehicles[:f.count] {
		if !f.vehicles[i].distance.ok || f.vehicles[i].progress.ok {
			t.Fatalf("coche %d: distancia o cronómetro", i)
		}
	}
	same(t, "máximo", f.maxLaps.ok, false)
	mutate := func(edit func([]byte)) *frame {
		b := real44(t)
		edit(b)
		return admitted(t, b, "1.3.0.0")
	}
	same(t, "último sector", mutate(func(b []byte) { b[scoringBase+102] = 0 }).vehicles[0].sector, uint8(2))
	same(t, "S2", mutate(func(b []byte) { b[scoringBase+102] = 2 }).vehicles[0].sector, uint8(1))
	edited := mutate(func(b []byte) { put64(b, scoringBase+104, -1); put64(b, scoringBase+464, 12.5) })
	same(t, "distancia algo negativa: la coloca el núcleo", edited.vehicles[0].distance, when(-1.0, true))
	same(t, "muy negativa", mutate(func(b []byte) { put64(b, scoringBase+104, -100) }).vehicles[0].distance.ok, false)
	same(t, "cronómetro", edited.vehicles[0].progress, when(12.5, true))
	for laps, want := range map[int32]optional[uint32]{0: {}, -1: {}, math.MaxInt32: {}, 30: when(uint32(30), true)} {
		same(t, "vueltas máximas", mutate(func(b []byte) { put32(b, 1716, laps) }).maxLaps, want)
	}
	for _, length := range []float64{0, -1, math.NaN()} {
		same(t, "longitud", mutate(func(b []byte) { put64(b, 1720, length) }).length.ok, false)
	}
}

func TestBrokenTelemetryPoseFallsBackToScoring(t *testing.T) {
	b := real44(t)
	before := admitted(t, b, "1.3.0.0").vehicles[43].pose
	put64(b, playerTelemetry+160, math.NaN())
	f := admitted(t, b, "1.3.0.0")
	fallback := f.vehicles[43].pose
	if !fallback.ok || fallback == before || math.Abs(fallback.value.XM+485.36) >= 0.01 || math.Abs(fallback.value.YM+481.41) >= 0.01 {
		t.Errorf("pose de scoring: %+v", fallback)
	}
	same(t, "velocidad", f.inputs.speed.ok, true)
	put64(b, scoringBase+5*scoringStride+336, 2)
	same(t, "rotación rota", admitted(t, b, "1.3.0.0").vehicles[5].pose, optional[domain.Pose]{})
}

func TestNonUTF8DriverIsKeptButCarNameDropsTheRow(t *testing.T) {
	b := real44(t)
	copy(b[scoringBase+4:], []byte{'J', 0xe9, 'a', 0})
	same(t, "piloto", admitted(t, b, "1.3.0.0").vehicles[0].driver, "J\ufffda")
	b[scoringBase+36] = 0xe9
	if f := admitted(t, b, "1.3.0.0"); f.count != 43 || f.discarded != 1 {
		t.Errorf("coche: %d coches, %d descartados", f.count, f.discarded)
	}
}

func TestDisplayTextIsSanitized(t *testing.T) {
	for raw, want := range map[string]string{
		"  a\tb  ": "a b", "a\u202ebc": "abc", "No\u200bmbre": "Nombre", "\ufeffNombre": "Nombre",
		"x\u0085y\u2028z": "x y z", "a\u061cb\u2066c\u2064": "abc",
	} {
		if got, ok := readText(append([]byte(raw), 0), "", true); !ok || got != want {
			t.Errorf("%q: %q", raw, got)
		}
	}
	if _, ok := readText(append([]byte("a\tb"), 0), "", false); ok {
		t.Error("un control C0 en un campo estricto debe rechazar")
	}
}

func TestInconsistentGridsAreRejected(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func([]byte)
		want error
	}{
		{"105 coches", func(b []byte) { put32(b, 1736, 105) }, errVehicleCount},
		{"negativos", func(b []byte) { put32(b, 1736, -1) }, errVehicleCount},
		{"telemetría repetida", func(b []byte) { copy(b[telemetryBase+telemetryStride:], b[telemetryBase:telemetryBase+4]) }, nil},
		{"circuito sin fin", func(b []byte) { copy(b[1632:1696], slices.Repeat([]byte{'A'}, 64)) }, errTrack},
		{"dos jugadores", func(b []byte) { b[scoringBase+196] = 1 }, errGrid},
		{"dos líderes", func(b []byte) { b[scoringBase+scoringStride+199] = b[scoringBase+199] }, nil},
		{"mejor NaN", func(b []byte) { put64(b, scoringBase+144, math.NaN()) }, nil},
		{"posición 0", func(b []byte) { b[scoringBase+199] = 0 }, nil},
		{"posición 105", func(b []byte) { b[scoringBase+199] = 105 }, nil},
		{"sector 3", func(b []byte) { b[scoringBase+102] = 3 }, nil},
		{"vueltas negativas", func(b []byte) { copy(b[scoringBase+100:], []byte{0xff, 0xff}) }, nil},
		{"paradas negativas", func(b []byte) { copy(b[scoringBase+192:], []byte{0xff, 0xff}) }, nil},
		{"vueltas al delante negativas", func(b []byte) { put32(b, scoringBase+240, -1) }, nil},
		{"boxes 2", func(b []byte) { b[scoringBase+198] = 2 }, nil},
	} {
		b := real44(t)
		test.edit(b)
		f := new(frame)
		if err := f.admit(b, "1.3.0.0"); err != test.want {
			t.Errorf("%s: %v", test.name, err)
		} else if err == nil && (f.count != 43 || f.discarded != 1 || f.player != 42) {
			t.Errorf("%s: %d coches, %d descartados, jugador %d", test.name, f.count, f.discarded, f.player)
		}
	}
}

// El parser indexa con offsets fijos y con un contador que sale de la propia
// memoria compartida: ninguna entrada hostil puede provocar un pánico.
func TestMutatedAndTruncatedFramesNeverPanic(t *testing.T) {
	random := rand.New(rand.NewPCG(0x2545f491, 0x4f6cdd1d))
	f := new(frame)
	for file, build := range map[string]string{"lmu-fixture.bin": "1.3.0.0", track1420: "1.4.2.0"} {
		original := fixture(t, fixtureRoot+file)
		for keep := 0; keep < len(original); {
			_ = f.admit(original[:keep:keep], build)
			if keep < 4096 {
				keep++
			} else {
				keep += 1013
			}
		}
		b := slices.Clone(original)
		for range 5000 {
			var touched [8]int
			for i := range touched {
				touched[i] = random.IntN(len(b))
				b[touched[i]] = byte(random.Uint32())
			}
			_ = f.admit(b, build)
			for _, at := range touched {
				b[at] = original[at]
			}
		}
	}
}
