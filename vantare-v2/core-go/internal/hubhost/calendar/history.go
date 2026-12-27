package calendar

// Proyección de solo lectura de calendar-history.json; nunca lo repara.

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"

	"vantare/core/internal/ipc/files"
)

const historyWeeksLimit = 8

// Track es el circuito de una serie en una semana pasada.
type Track struct {
	SeriesID string `json:"seriesId" req:""`
	Name     string `json:"name" req:""`
	Track    string `json:"track" req:""`
}

// Week es una semana vista.
type Week struct {
	From   int64   `json:"from" req:""`
	Until  int64   `json:"until" req:""`
	SeenAt int64   `json:"seenAt" req:""`
	Tracks []Track `json:"tracks" req:""`
}

// History es el historial acotado.
type History struct {
	Weeks        []Week `json:"weeks"`
	InvalidCache bool   `json:"invalidCache"`
}

func parseHistory(data []byte) (History, bool) {
	var doc struct {
		Weeks []Week `json:"weeks" req:""`
	}
	if len(data) > DocumentLimit || shape(data, &doc) != nil || len(doc.Weeks) > historyWeeksLimit {
		return History{}, false
	}
	dates := map[int64]bool{}
	for _, w := range doc.Weeks {
		for _, stamp := range []int64{w.From, w.Until, w.SeenAt} {
			if stamp < 0 || stamp > TimestampLimit {
				return History{}, false
			}
		}
		if w.Until <= w.From || dates[w.From] || len(w.Tracks) > SeriesLimit {
			return History{}, false
		}
		dates[w.From] = true
		ids := map[string]bool{}
		for _, t := range w.Tracks {
			if !text(t.SeriesID) || !text(t.Name) || !text(t.Track) || !nonblank(t.SeriesID) || !nonblank(t.Name) || ids[t.SeriesID] {
				return History{}, false
			}
			ids[t.SeriesID] = true
		}
	}
	slices.SortStableFunc(doc.Weeks, func(a, b Week) int { return cmp.Compare(a.From, b.From) })
	return History{Weeks: list(doc.Weeks)}, true
}

func (s *store) history() History {
	path := filepath.Join(s.base, "calendar-history.json")
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return History{Weeks: []Week{}}
	}
	if err == nil && info.Mode().IsRegular() {
		if data, err := files.Read(path, DocumentLimit); err == nil {
			if view, ok := parseHistory(data); ok {
				return view
			}
		}
	}
	return History{Weeks: []Week{}, InvalidCache: true}
}
