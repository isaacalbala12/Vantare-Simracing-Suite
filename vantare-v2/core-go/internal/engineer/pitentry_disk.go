package engineer

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/guard"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/launcher"
)

const (
	pitEntryLimit   = 64 << 10
	pitEntryTracks  = 200
	pitEntryVersion = 1
)

type savedEntry struct {
	Track string  `json:"track"`
	From  float64 `json:"from_m"`
	To    float64 `json:"to_m"`
}

type pitEntryFile struct {
	Version int          `json:"version"`
	Entries []savedEntry `json:"entries"`
}

type pitEntryDisk struct {
	jobs   chan savedEntry
	done   chan struct{}
	loaded atomic.Pointer[map[string]entryRange] // copia inmutable publicada por el disco
}

// KeepPitEntries se llama antes de la primera foto. Como el historial, toda
// lectura y escritura ocurre en la goroutine de disco.
func (r *Radio) KeepPitEntries(dir string) (stop func()) {
	disk := &pitEntryDisk{jobs: make(chan savedEntry, 8), done: make(chan struct{})}
	r.pitDisk = disk
	guard.Go("entradas a boxes del Ingeniero", func() {
		defer close(disk.done)
		disk.run(filepath.Join(dir, "engineer-pit-entries.json"))
	})
	return func() {
		r.pitDisk = nil
		close(disk.jobs)
		select {
		case <-disk.done:
		case <-time.After(launcher.WriterClose):
			fmt.Fprintln(os.Stderr, "Ingeniero: entradas a boxes pendientes al cerrar")
		}
	}
}

func readPitEntries(path string) (entries []savedEntry, observed []byte, err error) {
	data, err := files.ReadOptional(path, pitEntryLimit)
	if err != nil || data == nil {
		return nil, nil, err
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(data, &object) != nil {
		return nil, data, nil
	}
	if err = files.FutureVersion(object, "version", pitEntryVersion); err != nil {
		if files.KindOf(err) == files.InvalidInput {
			return nil, data, nil
		}
		return nil, nil, err
	}
	var file pitEntryFile
	if json.Unmarshal(data, &file) != nil || file.Version != pitEntryVersion || len(file.Entries) > pitEntryTracks {
		return nil, data, nil
	}
	return slices.DeleteFunc(file.Entries, func(e savedEntry) bool {
		_, err := hex.DecodeString(e.Track)
		return len(e.Track) != 32 || err != nil || !finite(e.From, e.To) || e.From < 0 || e.To <= e.From
	}), data, nil
}

func (d *pitEntryDisk) run(path string) {
	entries, observed, readErr := readPitEntries(path)
	d.publish(entries)
	for job := range d.jobs {
		// El modo Observed protege también un archivo que cambió desde que
		// se leyó, por ejemplo si otro proceso escribió una versión nueva.
		for attempt := 0; attempt < 2; attempt++ {
			if readErr != nil {
				fmt.Fprintln(os.Stderr, "Ingeniero: entradas a boxes sin guardar:", readErr)
				break
			}
			entries = slices.DeleteFunc(entries, func(e savedEntry) bool { return e.Track == job.Track })
			entries = append(entries, job)
			entries = entries[max(0, len(entries)-pitEntryTracks):]
			data, err := json.Marshal(pitEntryFile{pitEntryVersion, entries})
			if err == nil {
				err = files.Save(path, data, files.Observed(observed), files.Options{Limit: pitEntryLimit})
			}
			if err == nil {
				observed = data
				d.publish(entries)
				break
			}
			if files.KindOf(err) != files.Conflict || attempt != 0 {
				fmt.Fprintln(os.Stderr, "Ingeniero: entradas a boxes sin guardar:", err)
				break
			}
			entries, observed, readErr = readPitEntries(path)
		}
	}
}

func (d *pitEntryDisk) publish(entries []savedEntry) {
	known := make(map[string]entryRange, len(entries))
	for _, e := range entries {
		known[e.Track] = entryRange{e.From, e.To}
	}
	d.loaded.Store(&known)
}

func (r *Radio) updatePitEntry(s *domain.Snapshot, now time.Duration, baseline bool) {
	w := &r.pitEntry
	w.see(s, now, baseline)
	if r.pitDisk == nil || w.track == (pitTrack{}) {
		return
	}
	if w.entry.to == 0 {
		if loaded := r.pitDisk.loaded.Load(); loaded != nil {
			if entry := (*loaded)[w.hash]; entry.to < w.track.length {
				w.entry = entry
			}
		}
	}
	if w.dirty {
		select {
		case r.pitDisk.jobs <- savedEntry{w.hash, w.entry.from, w.entry.to}:
			w.dirty = false
		default:
		}
	}
}
