// Package roadmap conserva la última publicación válida del roadmap.
package roadmap

import (
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
)

const (
	// Sin esta cota un published_at kilométrico pasa el análisis de fecha y la
	// respuesta no cabe en el marco del protocolo.
	maxTimestampChars   = 40
	maxDocumentBytes    = 40_000
	maxPublicationBytes = 56 * 1024
)

func digits(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }

func validVersion(value string) bool {
	value = strings.TrimPrefix(value, "v")
	core, suffix, has := strings.Cut(value, "-")
	parts := strings.Split(core, ".")
	return len(parts) == 3 && !slices.ContainsFunc(parts, func(p string) bool { return !digits(p) }) &&
		(!has || suffix != "" && strings.Trim(suffix, "abcdefghijklmnopqrstuvwxyz0123456789.-") == "")
}

func validDueDate(value string) bool {
	_, err := time.Parse("2006-01-02", value)
	return err == nil && len(value) == 10 && !strings.HasPrefix(value, "0000")
}

func size(value any) int {
	data, err := jsonx.Marshal(value)
	if err != nil {
		return 1 << 30
	}
	return len(data)
}

func validate(p *ipc.RoadmapPublication) error {
	_, err := time.Parse(time.RFC3339, p.PublishedAt)
	doc := &p.Document
	if !license.UUID(p.ID) || utf8.RuneCountInString(p.PublishedAt) > maxTimestampChars || err != nil ||
		doc.SchemaVersion != 1 && doc.SchemaVersion != 2 || len(doc.Items) > 40 {
		return services.ErrVersion
	}
	ids := map[string]bool{}
	for _, item := range doc.Items {
		if a := item.Area; a != nil && (strings.TrimSpace(*a) == "" || utf8.RuneCountInString(strings.TrimSpace(*a)) > 60 || strings.ContainsRune(*a, 0)) ||
			doc.SchemaVersion == 2 && item.Area == nil ||
			item.Version != nil && (len(*item.Version) > 60 || !validVersion(*item.Version)) ||
			item.DueDate != nil && !validDueDate(*item.DueDate) {
			return services.ErrProtocol
		}
		if !license.UUID(item.ID) || ids[item.ID] || !slices.Contains([]string{"now", "next", "later", "done"}, item.Section) ||
			strings.TrimSpace(item.Title.Es) == "" {
			return services.ErrProtocol
		}
		ids[item.ID] = true
		for i, text := range []string{item.Title.Es, item.Title.En, item.Title.Pt, item.Title.It,
			item.Body.Es, item.Body.En, item.Body.Pt, item.Body.It} {
			limit := 120
			if i > 3 {
				limit = 600
			}
			if utf8.RuneCountInString(text) > limit || strings.ContainsRune(text, 0) {
				return services.ErrTooLarge
			}
		}
	}
	// La cota del conjunto protege el marco IPC si se añaden campos.
	if size(*doc) > maxDocumentBytes || size(*p) > maxPublicationBytes {
		return services.ErrTooLarge
	}
	return nil
}

type cached struct {
	Version     uint8                  `json:"version"`
	Publication ipc.RoadmapPublication `json:"publication"`
	FetchedAt   uint64                 `json:"fetched_at"`
}

// Roadmap es la publicación en memoria y en disco.
type Roadmap struct{ cached *cached }

// Restore recupera la caché; una inválida se aparta y se arranca sin ella.
func Restore(store services.Store, atMillis uint64) (*Roadmap, error) {
	var c cached
	found, err := services.Recover(store, "roadmap", atMillis, &c, func() bool {
		return c.Version == 1 && validate(&c.Publication) == nil
	})
	if err != nil || !found {
		return &Roadmap{}, err
	}
	return &Roadmap{&c}, nil
}

// Publication es nil sin caché.
func (r *Roadmap) Publication() *ipc.RoadmapPublication {
	if r.cached == nil {
		return nil
	}
	return &r.cached.Publication
}

// FetchedAt es la hora de la última descarga buena.
func (r *Roadmap) FetchedAt() *uint64 {
	if r.cached == nil {
		return nil
	}
	return &r.cached.FetchedAt
}

// Refresh pide la publicación; un fallo conserva la anterior.
func (r *Roadmap) Refresh(h *services.Http, base *url.URL, anon string, now uint64, store services.Store) error {
	if anon == "" {
		return services.ErrUnconfigured
	}
	u, err := services.Join(base, "rest/v1/rpc/visual_roadmap_current_v2")
	if err != nil {
		return err
	}
	// POST de una RPC de solo lectura.
	response, err := h.PostJSON(u, struct{}{}, anon, anon)
	if err != nil {
		return err
	}
	if err := response.Success(); err != nil {
		return err
	}
	var rows []ipc.RoadmapPublication
	if strict.Unmarshal(response.Body, &rows) != nil || len(rows) > 1 {
		return services.ErrProtocol
	}
	if len(rows) == 0 {
		return services.ErrNotFound
	}
	if err := validate(&rows[0]); err != nil {
		return err
	}
	next := &cached{1, rows[0], now}
	if err := store.Save("roadmap", next); err != nil {
		return err
	}
	r.cached = next
	return nil
}
