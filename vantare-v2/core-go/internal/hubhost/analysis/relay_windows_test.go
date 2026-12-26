package analysis_test

// Sin reiniciar Vantare: la grabación de la sesión recién acabada pasa en
// Análisis de «Grabando ahora» a legible, y su mejor vuelta llega a Inicio.
// Núcleo y Hub de verdad sobre vantare-storage real.

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/hubhost/analysis"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/runtimeservice"
)

type relayHost struct {
	module.Host
	skew  time.Duration
	marks []byte
}

func (h *relayHost) Status() module.CoreStatus { return analysis.AllowedStatus() }
func (h *relayHost) Closing() bool             { return false }
func (h *relayHost) Now() time.Time            { return time.Now().Add(h.skew) }
func (h *relayHost) Subscribed(string) bool    { return true }
func (h *relayHost) Emit(_ string, payload any) error {
	h.marks, _ = json.Marshal(payload)
	return nil
}

func TestAFinishedSessionIsReadableAndMarkedWithoutRestarting(t *testing.T) {
	exe := os.Getenv("VANTARE_ANALYSIS_STORAGE")
	if exe == "" {
		t.Skip("VANTARE_ANALYSIS_STORAGE debe apuntar a vantare-storage.exe")
	}
	dir := t.TempDir()
	core := runtimeservice.StartSessions(dir, uint64(time.Now().UnixMilli()),
		func() (string, error) { return exe, nil }, true)
	core.SetGone(2 * time.Second)
	var sequence uint64
	turn := func(cars bool, i int) {
		sequence++
		s := &domain.Snapshot{Epoch: 17, Sequence: sequence}
		if cars {
			car := domain.Car{ID: 7, Laps: domain.Reliable(uint32(i / 100)),
				LapDistanceM: domain.Reliable(float64(i%100) * 10), LapElapsedS: domain.Reliable(float64(i%100) / 10)}
			if i >= 100 {
				car.LastLapS, car.BestLapS = domain.Reliable(90+float64(i/100)), domain.Reliable(91.0)
			}
			s.State = domain.State{SourceState: domain.SourceStateLive, Cars: []domain.Car{car}, Player: &domain.Player{Car: 7},
				Session: domain.Session{ID: 1, TrackName: domain.Reliable("Spa")}}
		}
		core.Observe(s)
		core.Check(s)
	}
	for i := range 450 {
		turn(true, i)
	}

	hub := analysis.New(dir)
	analysis.ForTests(hub, exe)
	marks := analysis.NewMarks(hub, t.TempDir())
	h := &relayHost{}
	defer marks.Close()
	defer hub.Close()
	row := func() (analysis.Row, bool) {
		payload, err := hub.Request(h, 1, "analysis.catalog", json.RawMessage(`{"method":"analysis.catalog"}`))
		if err != nil {
			t.Fatal(err)
		}
		rows := analysis.Rows(payload)
		if len(rows) != 1 {
			return analysis.Row{}, false
		}
		return rows[0], true
	}
	until := func(what string, done func() bool) {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); !done(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal(what, string(h.marks))
			}
			core.CheckStorage()
		}
	}
	until("no aparece grabando", func() bool { r, ok := row(); return ok && r.Recording })
	// El juego se cierra: pasada la espera, la toma se releva sola.
	core.SetDisconnected(true)
	until("no queda legible", func() bool { r, ok := row(); return ok && !r.Recording })
	until("sin marca en Inicio", func() bool {
		h.skew += time.Second
		if err := marks.Tick(h); err != nil {
			t.Fatal(err)
		}
		return strings.Contains(string(h.marks), `"Spa"`) && strings.Contains(string(h.marks), `91000`)
	})
	core.Finish()
}
