package analysis

// De extremo a extremo con vantare-storage real: una captura de testdata
// alterada pasa por el lector, el núcleo y la serie, se guarda y la abre el Hub.

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"syscall"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/flows"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/lmu"
)

const (
	e2eLength = 4000.0
	e2eHz     = 60
)

// state es lo que el coche hace en el segundo t: vuelta, distancia, inicio de la
// vuelta y velocidad. ok false es un corte de la grabación.
func e2eState(t float64) (lap int, distance, start, speed float64, ok bool) {
	ok = true
	const v90 = e2eLength / 90
	switch {
	case t < 60: // salida de boxes a 1.300 m
		return 0, 1300 + t*45, 0, 45, true
	case t < 150: // 90 s
		return 1, (t - 60) * v90, 60, v90, true
	case t < 250: // 100 s: 5 s parado a mitad y luego más despacio
		switch into := t - 150; {
		case into < 45:
			return 2, into * v90, 150, v90, true
		case into < 50:
			return 2, e2eLength / 2, 150, 0, true
		default:
			return 2, e2eLength/2 + (into-50)*e2eLength/2/50, 150, 40, true
		}
	case t < 345: // trompo: retrocede 60 m
		d := (t - 250) * e2eLength / 95
		if t >= 290 && t < 292 {
			d = 40*e2eLength/95 - (t-290)*30
		}
		return 3, d, 250, v90, true
	case t < 435: // corte de 3 s
		return 4, (t - 345) * v90, 345, v90, t < 380 || t >= 383
	default:
		return 5, (t - 435) * v90, 435, v90, true
	}
}

func e2eRecord(t *testing.T) []flows.SeriesChunk {
	t.Helper()
	frame, err := os.ReadFile("../../../../testdata/lmu-1.4-outlap-fixture.bin")
	if err != nil {
		t.Fatal(err)
	}
	const row, tele, total = 2192, 128468, 440 * e2eHz
	put := func(at int, v float64) { binary.LittleEndian.PutUint64(frame[at:], math.Float64bits(v)) }
	put(1720, e2eLength)
	var events []lmu.ReplayEvent
	var seconds []float64
	for i := range total {
		at := float64(i) / e2eHz
		if _, _, _, _, ok := e2eState(at); ok {
			events = append(events, lmu.ReplayEvent{Kind: lmu.ReplayEventShm, At: time.Duration(i) * time.Second / e2eHz, Frame: frame})
			seconds = append(seconds, at)
		}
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
	var out []flows.SeriesChunk
	drain := func() {
		for {
			select {
			case chunk := <-queue.C:
				out = append(out, *chunk)
			default:
				return
			}
		}
	}
	scored := -1
	for i := range events {
		at := seconds[i]
		lap, distance, start, speed, _ := e2eState(at)
		put(tele+12, 1000+at)
		put(tele+184, 0)
		put(tele+192, 0)
		put(tele+200, -speed)
		put(tele+420, 0.5+0.4*math.Sin(at))
		if tick := int(at * 5); tick != scored { // la clasificación, a 5 Hz
			scored = tick
			binary.LittleEndian.PutUint16(frame[row+100:], uint16(lap))
			put(1700, 1000+at)
			put(row+104, distance)
			put(row+256, 1000+start)
			put(row+464, distance/e2eLength*90)
		}
		if err := c.Step(replay, events[i].At); err != nil {
			t.Fatal(err)
		}
		drain()
	}
	series.Flush()
	drain()
	return out
}

// asEstimated deja los bloques como los grababa Vantare sin cronómetro.
func asEstimated(chunks []flows.SeriesChunk) []flows.SeriesChunk {
	for i := range chunks {
		samples := append([]flows.LapSample(nil), chunks[i].Block.Samples...)
		for j := range samples {
			samples[j].ElapsedS = domain.Reliable(samples[j].DistanceM.Value / e2eLength * 90)
		}
		chunks[i].Block.Samples = samples
	}
	return chunks
}

// store escribe la grabación con el ayudante real y devuelve su tamaño.
func store(t *testing.T, exe, db string, chunks []flows.SeriesChunk, official map[uint32]uint32) int64 {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Minute)
	defer cancel()
	writer := exec.CommandContext(ctx, exe, db, "--create")
	writer.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	input, _ := writer.StdinPipe()
	output, _ := writer.StdoutPipe()
	if err := writer.Start(); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewScanner(output)
	say := func(order string) {
		if order != "" {
			fmt.Fprintln(input, order)
		}
		if !lines.Scan() || len(lines.Text()) > 8 && lines.Text()[:8] == `["error"` {
			t.Fatalf("%.200s: %q %v", order, lines.Text(), lines.Err())
		}
	}
	say("")
	say(`["session-open",{"epoch":1,"session":1,"kind":"race","kindText":"","trackName":"QA","vehicle":"QA","className":"GT3","startedAtMs":1700000000000}]`)
	last := uint64(0)
	for i := range chunks {
		body, err := chunks[i].Bytes()
		if err != nil {
			t.Fatal(err)
		}
		say(`["append",` + string(body) + `]`)
		last = chunks[i].Index
	}
	car := strconv.FormatUint(uint64(chunks[0].Block.Car), 10)
	for lap := uint32(0); lap < 4096; lap++ {
		if ms, ok := official[lap]; ok {
			say(fmt.Sprintf(`["lap",{"epoch":1,"session":1,"car":%s,"lap":%d,"officialMs":%d,"sectorMs":null}]`, car, lap, ms))
		}
	}
	say(fmt.Sprintf(`["finish",%d]`, last))
	input.Close()
	if err := writer.Wait(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(db)
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}

func openStored(t *testing.T, exe string, chunks []flows.SeriesChunk, official map[uint32]uint32, timed bool) (*Module, *host, openReply) {
	t.Helper()
	m, h, root := setup(t)
	m.helper = exe
	db := filepath.Join(root, "series-1700000000000-1.duckdb")
	store(t, exe, db, chunks, official)
	if timed {
		if err := os.WriteFile(db+flows.RecordingInfoSuffix, []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	id := ids(t, m, h)[0]
	started := time.Now()
	r := run(t, m, h, "analysis.open", `,"id":"`+id+`"`)
	o, ok := r.payload.(openReply)
	if !ok {
		t.Fatal(r.err)
	}
	t.Logf("abrir %d bloques, %d vueltas: %s", len(chunks), len(o.Laps), time.Since(started))
	return m, h, o
}

func realStorage(t *testing.T) string {
	exe := os.Getenv("VANTARE_ANALYSIS_STORAGE")
	if exe == "" {
		t.Skip("VANTARE_ANALYSIS_STORAGE debe apuntar a vantare-storage.exe")
	}
	return exe
}

func TestStorageAlteredCapture(t *testing.T) {
	exe := realStorage(t)
	for name, timed := range map[string]bool{"nueva": true, "antigua": false} {
		for officially, official := range map[string]map[uint32]uint32{"con oficial": {1: 90000, 2: 100000}, "sin oficial": nil} {
			t.Run(name+" "+officially, func(t *testing.T) {
				chunks := e2eRecord(t)
				if !timed {
					chunks = asEstimated(chunks)
				}
				m, h, o := openStored(t, exe, chunks, official, timed)
				laps := map[uint32]LapView{}
				for _, l := range o.Laps {
					laps[l.Lap] = l
				}
				for lap, want := range map[uint32]float64{1: 90000, 2: 100000} {
					got := laps[lap].LapTimeApproxMs
					if got == nil || math.Abs(float64(*got)-want) > 500 {
						t.Fatalf("vuelta %d: tiempo aproximado %v", lap, deref(got))
					}
					t.Logf("vuelta %d: %d ms", lap, *got)
				}
				if !laps[3].Gap || !laps[4].Gap {
					t.Errorf("trompo y corte sin marcar: %v %v", laps[3].Gap, laps[4].Gap)
				}
				r := run(t, m, h, "analysis.compare", fmt.Sprintf(`,"session":%q,"a":%d,"b":%d`, o.Session, laps[2].Index, laps[1].Index))
				c, ok := r.payload.(*Compare)
				if !ok || c.Delta == nil {
					t.Fatal(r.payload, r.err)
				}
				end := (*c.Delta)[len(*c.Delta)-1]
				delta, _ := end.Value.Float64()
				joined := 0
				for i := 1; i < len(c.Speed.A); i++ {
					if c.Speed.A[i].Segment == c.Speed.A[i-1].Segment {
						joined++
					}
				}
				t.Logf("delta final %+.3f s a %s m; velocidad: %d puntos, %d unidos", delta, end.Distance, len(c.Speed.A), joined)
				if math.Abs(delta-10) > 0.5 || joined < len(c.Speed.A)-3 {
					t.Error("delta o trazas")
				}
			})
		}
	}
}

func deref(v *uint32) any {
	if v == nil {
		return nil
	}
	return *v
}

// Más vueltas de las que resume el ayudante, escritas como una carrera larga.
func TestStorageEndurance(t *testing.T) {
	exe := realStorage(t)
	const laps, perLap = 600, 4
	var chunks []flows.SeriesChunk
	sequence := uint64(0)
	for lap := range uint32(laps) {
		for part := range perLap {
			c := flows.SeriesChunk{Index: uint64(len(chunks) + 1), Offset: uint64(part * 64),
				Block: flows.LapBlock{Epoch: 1, Session: 1, Car: 7, Lap: lap}}
			for i := range 64 {
				sequence++
				at := part*64 + i
				c.Block.Samples = append(c.Block.Samples, flows.LapSample{Sequence: sequence,
					DistanceM: domain.Reliable(float64(at / 12 * 10)), ElapsedS: domain.Reliable(float64(at) / e2eHz),
					SpeedMps: domain.Reliable(50.0), Throttle: domain.Reliable(0.5), Brake: domain.Reliable(0.0)})
			}
			if part == perLap-1 {
				c.Block.SealedAt = sequence + 1
			}
			chunks = append(chunks, c)
		}
	}
	m, h, o := openStored(t, exe, chunks, nil, true)
	if len(o.Laps) != laps || o.Total != "600" || o.Laps[0].Lap != 0 || o.Laps[0].Gap || o.Laps[0].Samples != perLap*64 {
		t.Fatalf("%d vueltas, total %s, primera %+v", len(o.Laps), o.Total, o.Laps[0])
	}
	r := run(t, m, h, "analysis.compare", fmt.Sprintf(`,"session":%q,"a":0,"b":%d`, o.Session, laps-1))
	if _, ok := r.payload.(*Compare); !ok {
		t.Fatal(r.err)
	}
}

// Las vueltas anteriores que da el ayudante son las mismas que rehace el Hub
// releyendo los bloques, también con huecos y vueltas a medias.
func TestStorageOlderLapsMatchReadingEveryBlock(t *testing.T) {
	exe := realStorage(t)
	var chunks []flows.SeriesChunk
	index, sequence := uint64(0), uint64(0)
	for lap := range uint32(400) {
		for part := range 3 {
			c := flows.SeriesChunk{Offset: uint64(part * 2),
				Block: flows.LapBlock{Epoch: 1, Session: 1, Car: 7, Lap: lap, Gap: lap%41 == 5}}
			if lap%37 == 3 && part == 1 {
				index += 2
				c.LostBefore = 2
			}
			index++
			c.Index = index
			for i := range 2 {
				sequence++
				at := float64(part*2 + i)
				s := flows.LapSample{Sequence: sequence, DistanceM: domain.Reliable(at * 10), ElapsedS: domain.Reliable(at / 7),
					SpeedMps: domain.Reliable(50 + float64(sequence%13)/3), Throttle: domain.Reliable(float64(sequence%7) / 7), Brake: domain.Reliable(0.0)}
				if lap%29 == 2 {
					s.Brake = domain.Quality[float64]{Level: domain.QualityStale, Value: 0.5}
				}
				c.Block.Samples = append(c.Block.Samples, s)
			}
			if part == 2 && lap%31 != 7 { // la 7 de cada 31 queda abandonada
				c.Block.SealedAt = sequence + 1
			}
			chunks = append(chunks, c)
		}
	}
	db := filepath.Join(t.TempDir(), "series-1700000000000-1.duckdb")
	store(t, exe, db, chunks, nil)
	deadline := time.Now().Add(time.Minute)
	reader, err := Open(t.Context(), exe, db, deadline)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	summary, err := reader.Summaries(deadline)
	if err != nil {
		t.Fatal(err)
	}
	alive := func() *module.Error { return nil }
	recent, read := len(summary.Laps), summary
	given, err := reader.stored(&summary, deadline)
	if err != nil || len(given) != 400-recent {
		t.Fatal(len(given), err)
	}
	if failed := reader.resummarize(&read, deadline, alive); failed != nil {
		t.Fatal(failed)
	}
	if failed := reader.older(&summary, deadline, alive); failed != nil {
		t.Fatal(failed)
	}
	for i := range summary.Laps {
		if i < len(given) {
			summary.Laps[i].ObservedSpanS = nil // el Hub no la calcula ni la usa
		}
	}
	if !reflect.DeepEqual(summary.Laps, read.Laps) {
		t.Fatal("las vueltas guardadas no son las releídas")
	}
}
