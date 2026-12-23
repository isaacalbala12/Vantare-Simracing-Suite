package main

// Salida de Go sobre los corpus de los golden LMU de Rust
// (runtime/tests/telemetry_golden.rs): época 1463 y reloj de la grabación.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
	"vantare/core/internal/lmu"
)

// once entrega una observación ya leída.
type once struct{ observation *domain.Observation }

func (o once) Poll(time.Duration) (domain.Observation, bool, error) { return *o.observation, true, nil }
func (once) FreshnessDetail(*domain.Snapshot) string                { return "" }
func (once) NextPoll() (time.Duration, bool)                        { return 0, false }

// replayPhotos pasa por el núcleo todo lo que el replay entregue hasta now.
func replayPhotos(path string, build []string, now time.Duration, c *core.Core, photo func(*domain.Snapshot) error) error {
	replay, err := lmu.OpenReplay(path, build...)
	if err != nil {
		return err
	}
	defer replay.Close()
	var latest domain.Photo
	for {
		observation, ok, err := replay.Poll(now)
		if err != nil || !ok {
			return err
		}
		if err := c.Step(once{&observation}, observation.Origin.ReceivedAt); err != nil {
			return err
		}
		c.Latest(&latest)
		if err := photo(&latest.Snapshot); err != nil {
			return err
		}
	}
}

// corpus escribe en JSONL las fotos Go del golden name («lmu» o «lmu47»).
func corpus(name, testdata string) (io.Reader, error) {
	var out bytes.Buffer
	emit := func(s *domain.Snapshot) error {
		line, err := goldenView(s)
		out.Write(line)
		out.WriteByte('\n')
		return err
	}
	switch name {
	case "lmu":
		for _, fixture := range [][2]string{
			{"lmu-fixture.bin", "1.3.0.0"},
			{"lmu-menu-fixture.bin", "1.3.0.0"},
			{"lmu-1.4-menu-fixture.bin", "1.4.0.0"},
			{"lmu-1.4.1.3-menu-fixture.bin", "1.4.1.3"},
			{"lmu-1.4.2.0-menu-fixture.bin", "1.4.2.0"},
		} {
			c := core.New(1463)
			if err := replayPhotos(filepath.Join(testdata, fixture[0]), []string{fixture[1]}, 0, c, emit); err != nil {
				return nil, err
			}
			c.Tick(500 * time.Millisecond)
			var stale domain.Photo
			c.Latest(&stale)
			if err := emit(&stale.Snapshot); err != nil {
				return nil, err
			}
		}
	case "lmu47":
		path := filepath.Join(testdata, "rust-port", "lmu47-high-rate-60s.tar.gz")
		if err := replayPhotos(path, nil, 61*time.Second, core.New(1463), emit); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("corpus desconocido: %s (lmu o lmu47)", name)
	}
	return &out, nil
}

// goldenView es la foto como la ve el golden, congelado en la versión 9 del
// DTO: sin vehículo, paradas, ceros REST de viento y agua, situación de
// conducción ni los tiempos de sesión posteriores.
func goldenView(snapshot *domain.Snapshot) ([]byte, error) {
	view := snapshot.Clone()
	for i := range view.State.Cars {
		view.State.Cars[i].Vehicle = ""
		view.State.Cars[i].PitStops = domain.Quality[uint32]{}
	}
	weather := &view.State.Session.Weather
	for _, value := range []*domain.Quality[float64]{&weather.WindSpeedMps, &weather.TrackWetness} {
		if *value == domain.Reliable(0.0) || *value == domain.Stale(0.0) {
			*value = domain.Quality[float64]{}
		}
	}
	data, err := ipc.SnapshotToJSON(&view)
	if err != nil {
		return nil, err
	}
	return edit(data, func(key string, value json.RawMessage) (json.RawMessage, error) {
		switch key {
		case "version":
			if string(value) != "11" {
				return nil, fmt.Errorf("revisar la vista al cambiar el DTO: versión %s", value)
			}
			return json.RawMessage("9"), nil
		case "state":
			return edit(value, func(key string, value json.RawMessage) (json.RawMessage, error) {
				switch key {
				case "driving_situation":
					return nil, nil
				case "session":
					return edit(value, func(key string, value json.RawMessage) (json.RawMessage, error) {
						if slices.Contains(sessionTiming, key) {
							return nil, nil
						}
						return value, nil
					})
				}
				return value, nil
			})
		}
		return value, nil
	})
}

var sessionTiming = []string{"started_at_s", "finished_at_s", "scheduled_end_s", "start_phase", "distance_to_start_line_m", "next_kind", "next_starts_at_s"}

// edit reescribe un objeto JSON conservando el orden y los bytes de sus
// valores; change devuelve nil para quitar el campo.
func edit(data []byte, change func(string, json.RawMessage) (json.RawMessage, error)) (json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	out := []byte{'{'}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		name, ok := token.(string)
		if !ok {
			return nil, fmt.Errorf("se esperaba un objeto")
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		if value, err = change(name, value); err != nil {
			return nil, err
		}
		if value == nil {
			continue
		}
		key, err := json.Marshal(name)
		if err != nil {
			return nil, err
		}
		if len(out) > 1 {
			out = append(out, ',')
		}
		out = append(append(append(out, key...), ':'), value...)
	}
	return append(out, '}'), nil
}
