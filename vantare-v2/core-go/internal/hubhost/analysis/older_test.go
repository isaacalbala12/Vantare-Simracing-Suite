package analysis

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
)

// bloque es un bloque en bruto de dos fotos; la segunda, sin tiempo fiable.
func rawJSON(index, lap int, sealed string) string {
	return fmt.Sprintf(`["vantare.series-chunk.v1",%d,0,0,["vantare.player-lap.v1",1,1,7,%d,%s,false,[`+
		`[%d0,[1,0.0],[1,0.0],[1,10.0],[1,0.5],[0,null]],[%d1,[1,5.0],[2,1.0],[1,30.0],[2,0.5],[3,0.5]]]]]`,
		index, lap, sealed, index, index)
}

func TestLapsBeyondTheHelperWindowAreSummarizedHere(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := recording(t, t.TempDir(), "series-1-1.duckdb", map[string]string{
		"ready": `["ready",3,true,3]`, "status": `["status",3,true,3]`,
		"summaries": `["summaries","series-summary.v1",3,[` + lapJSON(2, 3, "null") + `],0]`,
		"page":      `["page",[` + rawJSON(1, 0, "15") + "," + rawJSON(2, 1, "null") + "," + rawJSON(3, 2, "35") + `]]`,
		"page#2":    `["page",[]]`,
	})
	r, err := Open(t.Context(), exe, path, time.Now().Add(helperTimeout))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	s, err := r.Summaries(time.Now().Add(helperTimeout))
	if err != nil {
		t.Fatal(err)
	}
	if failed := r.older(&s, time.Now().Add(helperTimeout), func() *module.Error { return nil }); failed != nil {
		t.Fatal(failed)
	}
	got, _ := json.Marshal(s.Laps[:2])
	if len(s.Laps) != 3 || s.Laps[0].Lap != 0 || !s.Laps[0].Sealed || !s.Laps[0].Gap || s.Laps[0].Samples != 2 ||
		*s.Laps[0].NextChunk != 2 || *s.Laps[1].NextChunk != 3 || s.Laps[0].Speed.Reliable != 2 || *s.Laps[0].Speed.Mean != 20 ||
		s.Laps[0].Throttle.Estimated != 1 || s.Laps[0].Brake.Stale != 1 || s.Laps[0].Brake.Unavailable != 1 ||
		s.Laps[1].Sealed || s.Laps[2].Lap != 2 {
		t.Fatalf("%s %+v", got, s.Laps)
	}
}

func TestTheLongestOpenReplyFitsOneMessage(t *testing.T) {
	big := uint32(4_000_000)
	signal := SignalView{Reliable: 20000, Min: ptr(number(12.345678901234567)), Mean: ptr(number(61.234567890123456)), Max: ptr(number(92.123456789012345))}
	laps := make([]LapView, maxOpenLaps)
	for i := range laps {
		laps[i] = LapView{Index: uint32(i), Lap: uint32(i), Car: 100, Sealed: true, Samples: 20000, LapTimeApproxMs: &big,
			Session: &big, LapTimeMs: &big, SectorsMs: &[]uint32{big, big, big}, Speed: signal, Throttle: signal, Brake: signal}
	}
	if _, err := bounded(1, "analysis.open", openReply{Session: strings.Repeat("a", 64), Laps: laps}); err != nil {
		t.Fatal(err)
	}
}

func ptr[T any](v T) *T { return &v }

// Con un ayudante que no contesta a mitad de la lectura larga, el Hub sigue
// atendiendo y tanto cancelar como salir a pista la cortan al momento.
func TestALongOpenIsCutByCancelAndByGoingOnTrack(t *testing.T) {
	for _, how := range []string{"cancelar", "a pista"} {
		m, h, root := setup(t)
		recording(t, root, recordingName1, map[string]string{
			"ready": `["ready",3,true,3]`, "status": `["status",3,true,3]`,
			"summaries": `["summaries","series-summary.v1",3,[` + lapJSON(2, 3, "null") + `],0]`,
			"page":      `"hang"`,
		})
		id := ids(t, m, h)[0]
		if _, err := call(t, m, h, 4, "analysis.open", `,"id":"`+id+`"`); err != module.ErrLater {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(10 * time.Second); !m.pending.long.Load(); time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("no llegó a la lectura larga")
			}
		}
		time.Sleep(50 * time.Millisecond)
		if _, err := call(t, m, h, 5, "analysis.status", ""); err != nil {
			t.Fatal(err)
		}
		cut := time.Now()
		if how == "cancelar" {
			if _, err := call(t, m, h, 6, "analysis.cancel", ""); err != nil {
				t.Fatal(err)
			}
		} else {
			h.status.Live = true
		}
		for m.pending != nil && time.Since(cut) < 5*time.Second {
			if err := m.Tick(h); err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Millisecond)
		}
		if m.pending != nil || len(h.replies) != 1 || kind(h.replies[0].err) != "analysisCancelled" {
			t.Fatalf("%s: %+v", how, h.replies)
		}
		t.Logf("%s: cortada en %s", how, time.Since(cut))
	}
}

// Una lista de vueltas anteriores incompleta o descolocada no se enseña.
func TestOlderLapsFromTheHelperAreChecked(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	reply := func(laps ...string) string {
		return `["older-laps","series-summary.v1",[` + strings.Join(laps, ",") + `]]`
	}
	for name, c := range map[string]struct {
		older string
		ok    bool
	}{
		"bien":        {reply(lapJSON(0, 1, "2"), lapJSON(1, 2, "3")), true},
		"falta una":   {reply(lapJSON(1, 2, "3")), false},
		"salto":       {reply(lapJSON(0, 1, "2"), lapJSON(1, 2, "4")), false},
		"desorden":    {reply(lapJSON(1, 2, "1"), lapJSON(0, 1, "3")), false},
		"otra orden":  {`["status",3,true,3]`, false},
		"otra cuenta": {strings.Replace(reply(lapJSON(0, 1, "2"), lapJSON(1, 2, "3")), "v1", "v2", 1), false},
	} {
		path := recording(t, t.TempDir(), "series-1-1.duckdb", map[string]string{
			"ready": `["ready",3,true,3]`, "status": `["status",3,true,3]`,
			"summaries":  `["summaries","series-summary.v1",3,[` + lapJSON(2, 3, "null") + `],0]`,
			"older-laps": c.older,
		})
		r, err := Open(t.Context(), exe, path, time.Now().Add(helperTimeout))
		if err != nil {
			t.Fatal(err)
		}
		s, err := r.Summaries(time.Now().Add(helperTimeout))
		if err != nil {
			t.Fatal(err)
		}
		failed := r.older(&s, time.Now().Add(helperTimeout), func() *module.Error { return nil })
		r.Close()
		if (failed == nil) != c.ok || c.ok && (len(s.Laps) != 3 || s.Laps[0].Lap != 0 || s.Laps[2].Lap != 2) {
			t.Errorf("%s: %v, %d vueltas", name, failed, len(s.Laps))
		}
	}
}
