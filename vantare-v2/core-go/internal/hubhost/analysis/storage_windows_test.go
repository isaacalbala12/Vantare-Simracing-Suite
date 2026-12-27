package analysis

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/flows"
)

func replayBlocks(t *testing.T) []flows.SeriesChunk {
	t.Helper()
	corpus, err := os.Open(filepath.Join("..", "..", "..", "..", "native", "hub-host", "testdata", "analysis", "two-laps.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer corpus.Close()
	compressed, err := gzip.NewReader(corpus)
	if err != nil {
		t.Fatal(err)
	}
	defer compressed.Close()
	archive := tar.NewReader(compressed)
	var blocks []flows.SeriesChunk
	var sequence uint64
	for {
		entry, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(entry.Name, "shm-") {
			continue
		}
		body, err := io.ReadAll(archive)
		if err != nil || len(body) != 324820 {
			t.Fatalf("%s: %d bytes, %v", entry.Name, len(body), err)
		}
		sequence++
		const scoring, telemetry = 2192, 128468 // LMU 1.3.0.0, como generate.py
		lap := uint32(binary.LittleEndian.Uint16(body[scoring+100:]))
		if len(blocks) == 0 || blocks[len(blocks)-1].Block.Lap != lap {
			if len(blocks) > 0 {
				blocks[len(blocks)-1].Block.SealedAt = sequence
			}
			blocks = append(blocks, flows.SeriesChunk{Index: uint64(len(blocks) + 1),
				Block: flows.LapBlock{Epoch: 1, Session: 1, Car: 0, Lap: lap}})
		}
		read := func(offset int) domain.Quality[float64] {
			return domain.Reliable(math.Float64frombits(binary.LittleEndian.Uint64(body[offset:])))
		}
		block := &blocks[len(blocks)-1].Block
		block.Samples = append(block.Samples, flows.LapSample{
			Sequence: sequence, DistanceM: read(scoring + 104), ElapsedS: read(scoring + 464),
			SpeedMps: read(telemetry + 184), Throttle: read(telemetry + 420), Brake: read(telemetry + 428),
		})
	}
	return blocks
}

func TestStorageReplay(t *testing.T) {
	exe := os.Getenv("VANTARE_ANALYSIS_STORAGE")
	if exe == "" {
		t.Skip("VANTARE_ANALYSIS_STORAGE debe apuntar a vantare-storage.exe")
	}
	blocks := replayBlocks(t)
	if len(blocks) != 3 {
		t.Fatalf("el corpus produjo %d bloques", len(blocks))
	}
	for _, clean := range []bool{true, false} {
		t.Run(fmt.Sprintf("clean=%t", clean), func(t *testing.T) {
			m, h, root := setup(t)
			m.helper = exe
			const name = "series-1700000000000-1.duckdb"
			db := filepath.Join(root, name)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			writer := exec.CommandContext(ctx, exe, db, "--create")
			writer.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
			input, err := writer.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			output, err := writer.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			writer.Stderr = os.Stderr
			if err := writer.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				cancel()
				if writer.ProcessState == nil {
					_ = writer.Wait()
				}
			}()
			lines := bufio.NewScanner(output)
			say := func(order, expected string) {
				t.Helper()
				if order != "" {
					if _, err := fmt.Fprintln(input, order); err != nil {
						t.Fatal(err)
					}
				}
				if !lines.Scan() || lines.Text() != expected {
					t.Fatalf("%s: got %q (%v), want %s", order, lines.Text(), lines.Err(), expected)
				}
			}
			say("", `["ready",0,false,0]`)
			say(`["session-open",{"epoch":1,"session":1,"kind":"practice","kindText":"","trackName":"Circuito QA","vehicle":"Coche QA","className":"GT3","startedAtMs":1700000000000}]`, `["ack-session","open",1,1]`)
			official := []uint32{91000, 89000}
			count := len(blocks)
			if !clean {
				count = 1
			}
			for i, chunk := range blocks[:count] {
				body, err := chunk.Bytes()
				if err != nil {
					t.Fatal(err)
				}
				say(`["append",`+string(body)+`]`, fmt.Sprintf(`["ack",%d]`, chunk.Index))
				if i < len(official) && (clean || i == 0) {
					say(fmt.Sprintf(`["lap",{"epoch":1,"session":1,"car":0,"lap":%d,"officialMs":%d,"sectorMs":null}]`, i, official[i]),
						fmt.Sprintf(`["ack-lap",1,1,0,%d]`, i))
				}
			}

			status := func(state string, live bool, durables string) {
				t.Helper()
				data := fmt.Sprintf(`{"schema":"vantare.recording-status.v1","state":%q,"file":%q,"cause":null,"startedAtMs":1700000000000,"limits":{"maxRecordings":20,"maxBytes":1000},"lastPrune":{"atMs":0,"items":[]},%s}`, state, name, durables)
				if err := os.WriteFile(filepath.Join(root, "recording-status.json"), []byte(data), 0o600); err != nil {
					t.Fatal(err)
				}
				m.alive = func(string) bool { return live }
			}
			status("recording", true, `"durableWatermark":null,"attempted":null`)
			p, err := call(t, m, h, 1, "analysis.catalog", "")
			if err != nil {
				t.Fatal(err)
			}
			rows := p.(catalogReply).Recordings
			if len(rows) != 1 || !rows[0].Recording || rows[0].SizeBytes == 0 {
				t.Fatal(rows)
			}
			fields := `,"id":"` + rows[0].ID + `"`
			for _, method := range []string{"analysis.inspect", "analysis.open"} {
				if _, err := call(t, m, h, 2, method, fields); kind(err) != "analysisLocked" {
					t.Fatal(method, err)
				}
			}
			readStatus := func(want string) *RecordingStatus {
				t.Helper()
				p, err := call(t, m, h, 3, "analysis.status", "")
				if err != nil {
					t.Fatal(err)
				}
				s := p.(statusReply).Status
				if s == nil || s.State != want || s.Cause != nil || s.RowID == nil || *s.RowID != rows[0].ID {
					t.Fatalf("status: %+v", s)
				}
				return s
			}
			readStatus("recording")

			if clean {
				say(`["session-close",{"epoch":1,"session":1,"endedAtMs":1700000001000,"simElapsedS":190,"finalPosition":1,"finalClassPosition":null,"lapsCompleted":2,"bestLapMs":89000,"endReason":"coreStopped"}]`, `["ack-session","close",1,1]`)
				say(`["finish",3]`, `["finished",3,true,3]`)
				if err := input.Close(); err != nil {
					t.Fatal(err)
				}
				if err := writer.Wait(); err != nil {
					t.Fatal(err)
				}
				status("stopped", false, `"durableWatermark":"3","attempted":"3"`)
			} else {
				if err := writer.Process.Kill(); err != nil {
					t.Fatal(err)
				}
				if err := writer.Wait(); err == nil {
					t.Fatal("el escritor terminó con éxito tras el corte")
				}
				status("recording", false, `"durableWatermark":null,"attempted":null`)
			}
			readStatus("stopped")
			finished := ids(t, m, h)
			if len(finished) != 1 {
				t.Fatal("faltó la grabación cerrada")
			}
			checkReplay(t, m, h, `,"id":"`+finished[0]+`"`, clean, official)
		})
	}
}

func checkReplay(t *testing.T, m *Module, h *host, fields string, clean bool, official []uint32) {
	t.Helper()
	inspected := run(t, m, h, "analysis.inspect", fields)
	i, ok := inspected.payload.(inspectReply)
	wantState, wantLaps, best := "unconfirmed", uint32(1), uint32(90990)
	if clean {
		wantState, wantLaps, best = "complete", 3, 88990
	}
	if !ok || i.State != wantState || i.Laps != wantLaps || i.BestLapApproxMs == nil || *i.BestLapApproxMs != best || len(i.Sessions) != 1 {
		t.Fatalf("inspect: %+v, %v", inspected.payload, inspected.err)
	}
	s := i.Sessions[0]
	if s.Index != 0 || s.Kind != "practice" || s.TrackName == nil || *s.TrackName != "Circuito QA" || s.Vehicle == nil || *s.Vehicle != "Coche QA" || s.Sealed != clean {
		t.Fatalf("sesión: %+v", s)
	}
	if clean {
		if s.EndReason == nil || *s.EndReason != "coreStopped" || s.EndedAtMs == nil || *s.EndedAtMs < s.StartedAtMs ||
			s.LapsCompleted == nil || *s.LapsCompleted != 2 || s.BestLapMs == nil || *s.BestLapMs != 89000 {
			t.Fatalf("cierre: %+v", s)
		}
	} else if s.EndReason != nil || s.EndedAtMs != nil {
		t.Fatalf("corte: %+v", s)
	}
	opened := run(t, m, h, "analysis.open", fields)
	o, ok := opened.payload.(openReply)
	if !ok || len(o.Laps) != int(wantLaps) || o.Total != fmt.Sprint(wantLaps) || o.Finished != clean ||
		o.LostBlocks != "0" || o.LostTailBlocks != "0" || o.LossCause != nil || !reflect.DeepEqual(i.Sessions, o.Sessions) {
		t.Fatalf("open: %+v, %v", opened.payload, opened.err)
	}
	for _, lap := range o.Laps {
		if lap.Session == nil || *lap.Session != 0 || lap.Gap {
			t.Fatalf("vuelta: %+v", lap)
		}
		if lap.Lap == 2 && clean {
			if lap.Sealed || lap.LapTimeMs != nil || lap.LapTimeApproxMs != nil {
				t.Fatalf("vuelta incompleta: %+v", lap)
			}
		} else if lap.Lap >= uint32(len(official)) || !lap.Sealed || lap.Samples != 12 ||
			lap.LapTimeMs == nil || *lap.LapTimeMs != official[lap.Lap] ||
			lap.LapTimeApproxMs == nil || *lap.LapTimeApproxMs != official[lap.Lap]-10 {
			t.Fatalf("vuelta sellada: %+v", lap)
		}
	}
	session := `,"session":` + fmt.Sprintf("%q", o.Session)
	if clean {
		var indices [2]uint32
		for _, lap := range o.Laps {
			if lap.Lap < 2 {
				indices[lap.Lap] = lap.Index
			}
		}
		r := run(t, m, h, "analysis.compare", session+fmt.Sprintf(`,"a":%d,"b":%d`, indices[0], indices[1]))
		c, ok := r.payload.(*Compare)
		if !ok {
			t.Fatal(r.err)
		}
		checkReplayPlots(t, c)
	}
	if clean {
		p, err := call(t, m, h, 3, "analysis.status", "")
		if st := p.(statusReply).Status; err != nil || st.DurableWatermark == nil || *st.DurableWatermark != o.Watermark ||
			st.Attempted == nil || *st.Attempted != o.Attempted || o.Watermark != o.Attempted {
			t.Fatalf("marcas: %+v %v", st, err)
		}
	}
	if r := run(t, m, h, "analysis.close", session); r.err != nil {
		t.Fatal(r.err)
	}
}

func checkReplayPlots(t *testing.T, c *Compare) {
	t.Helper()
	encoded, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var plots struct {
		Speed, Throttle, Brake struct {
			A, B []struct{ Value float64 }
		}
		Delta            []struct{ Value float64 }
		DeltaUnavailable *string
		Gaps             struct{ A, B []json.RawMessage }
	}
	if err := json.Unmarshal(encoded, &plots); err != nil {
		t.Fatal(err)
	}
	for _, pair := range []struct {
		actual struct{ A, B []struct{ Value float64 } }
		a, b   float64
	}{{plots.Speed, 180, 144}, {plots.Throttle, 75, 50}, {plots.Brake, 25, 50}} {
		if len(pair.actual.A) != 12 || len(pair.actual.B) != 12 || pair.actual.A[0].Value != pair.a || pair.actual.B[0].Value != pair.b {
			t.Fatal(pair)
		}
	}
	if len(plots.Gaps.A) != 0 || len(plots.Gaps.B) != 0 || plots.DeltaUnavailable != nil ||
		len(plots.Delta) != 12 || plots.Delta[11].Value != 2 {
		t.Fatalf("gaps/delta: %+v", plots)
	}
}
