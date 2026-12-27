package engineer

import (
	"path/filepath"
	"slices"
	"strings"
	"time"

	core "vantare/core/internal/engineer"
	"vantare/core/internal/ipc"
)

// alertLimit mantiene la respuesta lejos del tope de la tubería (1 MiB).
const alertLimit = 2000

// Race es una sesión guardada.
type Race struct {
	ID         string `json:"id"`
	Track      string `json:"track"`
	Kind       string `json:"kind"`
	StartedMs  uint64 `json:"startedMs"`
	Alerts     uint32 `json:"alerts"`
	Voiced     uint32 `json:"voiced"`
	Incomplete bool   `json:"incomplete"`
}

// Alert es un aviso guardado.
type Alert struct {
	ClockS *uint32 `json:"clockS"`
	Lap    *uint32 `json:"lap"`
	Family string  `json:"family"`
	Text   string  `json:"text"`
	Sound  string  `json:"sound"` // voice, text o muted
}

// Gap es un rato sin Ingeniero.
type Gap struct {
	FromS uint32 `json:"fromS"`
	ToS   uint32 `json:"toS"`
}

// Detail es EngineerRaceDetail.
type Detail struct {
	Race   Race    `json:"race"`
	Alerts []Alert `json:"alerts"`
	Gaps   []Gap   `json:"gaps"`
}

// family es el tipo de un aviso: el prefijo de su intención.
func family(intent string) (string, bool) {
	name, _, _ := strings.Cut(intent, ".")
	return name, slices.Contains([]string{"spotter", "flags", "fuel", "pitstops", "laps"}, name)
}

func seconds(clock *float64) *uint32 {
	if clock == nil || *clock < 0 || *clock > 1<<31 {
		return nil
	}
	value := uint32(*clock)
	return &value
}

func project(id string, s core.HistorySession) Detail {
	d := Detail{Alerts: []Alert{}, Gaps: []Gap{}, Race: Race{ID: id, Track: strings.ToValidUTF8(s.Header.Track, ""),
		Kind: s.Header.Type, StartedMs: s.Header.AtMs, Incomplete: s.Broken > 0 || s.Cut}}
	if !slices.Contains([]string{"practice", "qualifying", "race", "other"}, d.Race.Kind) {
		d.Race.Kind = "unknown"
	}
	// Los identificadores vuelven a empezar con cada reinicio del Ingeniero: el
	// final de un sonido es el del último aviso con ese id.
	last := map[uint64]int{}
	var clock *uint32 // del último aviso
	for _, line := range s.Lines {
		switch line.Kind {
		case "alert":
			family, known := family(line.Intent)
			if !known {
				d.Race.Incomplete = true
				continue
			}
			alert := Alert{ClockS: seconds(line.ClockS), Family: family, Text: line.Text, Sound: sound(line)}
			if line.Laps != nil {
				lap := *line.Laps + 1
				alert.Lap = &lap
			}
			clock = alert.ClockS
			last[line.ID] = len(d.Alerts)
			d.Alerts = append(d.Alerts, alert)
		case "audio":
			// Empezado y cortado sigue siendo «con voz»; lo que no llegó a sonar, no.
			if i, ok := last[line.ID]; ok && line.Audio == ipc.AudioOutcomeFailed {
				d.Alerts[i].Sound = "text"
			}
		case "restart":
			d.Race.Incomplete = true
			if to := seconds(line.ClockS); clock != nil && to != nil && *to > *clock {
				d.Gaps = append(d.Gaps, Gap{*clock, *to})
			}
		case "lost":
			d.Race.Incomplete = true
		}
	}
	d.Race.Alerts = uint32(len(d.Alerts))
	for _, alert := range d.Alerts {
		if alert.Sound == "voice" {
			d.Race.Voiced++
		}
	}
	if extra := len(d.Alerts) - alertLimit; extra > 0 {
		d.Alerts, d.Race.Incomplete = d.Alerts[extra:], true
	}
	return d
}

func sound(line core.HistoryLine) string {
	switch {
	case line.Muted:
		return "muted"
	case line.Audio == ipc.AudioOutcomeStarted:
		return "voice"
	}
	return "text"
}

type cached struct {
	size     int64
	modified time.Time
	race     Race
	ok       bool
}

func (m *Module) historyDir() string {
	return filepath.Join(filepath.Dir(m.path), "engineer-history")
}

// races lista las sesiones, la más nueva primero. Solo relee las que cambiaron:
// cuarenta llenas son 20 MiB.
func (m *Module) races() ([]Race, error) {
	names, err := core.HistoryFiles(m.historyDir())
	if err != nil {
		return nil, err
	}
	races := []Race{}
	seen := map[string]cached{}
	for _, name := range slices.Backward(names) {
		path := filepath.Join(m.historyDir(), name)
		info, err := m.stat(path)
		if err != nil {
			continue // borrada mientras se listaba
		}
		entry, ok := m.cache[name]
		if !ok || entry.size != info.Size() || !entry.modified.Equal(info.ModTime()) {
			entry = cached{size: info.Size(), modified: info.ModTime()}
			if session, err := core.ReadHistory(path); err == nil {
				entry.race, entry.ok = project(strings.TrimSuffix(name, ".jsonl"), session).Race, true
			}
		}
		seen[name] = entry
		if entry.ok {
			races = append(races, entry.race)
		}
	}
	m.cache = seen
	return races, nil
}

// race lee una sesión; el identificador solo vale si es el de un archivo suyo.
func (m *Module) race(id string) (Detail, bool) {
	names, err := core.HistoryFiles(m.historyDir())
	if err != nil || !slices.Contains(names, id+".jsonl") {
		return Detail{}, false
	}
	session, err := core.ReadHistory(filepath.Join(m.historyDir(), id+".jsonl"))
	if err != nil {
		return Detail{}, false
	}
	return project(id, session), true
}
