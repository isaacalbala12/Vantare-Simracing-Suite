// Package roadmap proyecta, solo para leer, la hoja de ruta publicada que sirve el núcleo.
package roadmap

import (
	"slices"
	"time"

	"vantare/core/internal/jsonx"
)

const (
	RefreshMs        = 300_000
	MaxItems         = 40
	MaxDocumentBytes = 40_000
)

// Localized, Item, Document y Publication son el documento público que llega de
// los servicios (roadmap_document en Rust).
type Localized struct {
	ES string `json:"es"`
	EN string `json:"en"`
	PT string `json:"pt"`
	IT string `json:"it"`
}

type Item struct {
	ID      string    `json:"id"`
	Section string    `json:"section"`
	Title   Localized `json:"title"`
	Body    Localized `json:"body"`
	Area    *string   `json:"area,omitempty"`
	Version *string   `json:"version,omitempty"`
	DueDate *string   `json:"dueDate,omitempty"`
}

type Document struct {
	SchemaVersion uint32 `json:"schemaVersion"`
	Items         []Item `json:"items"`
}

type Publication struct {
	ID          string   `json:"id"`
	Document    Document `json:"document"`
	PublishedAt string   `json:"published_at"`
}

type ViewItem struct {
	ID      string  `json:"id"`
	Section string  `json:"section"`
	Title   string  `json:"title"`
	Body    string  `json:"body"`
	Area    *string `json:"area"`
	Version *string `json:"version"`
	DueDate *string `json:"dueDate"`
}

type ViewPublication struct {
	ID          string     `json:"id"`
	PublishedAt string     `json:"publishedAt"`
	Items       []ViewItem `json:"items"`
}

type View struct {
	Publication *ViewPublication `json:"publication"`
	Stale       bool             `json:"stale"`
}

// Project valida la publicación; false es un documento que Rust rechaza (denied).
func Project(p *Publication, stale bool) (View, bool) {
	if p == nil {
		return View{Stale: stale}, true
	}
	d := &p.Document
	if (d.SchemaVersion != 1 && d.SchemaVersion != 2) || len(d.Items) > MaxItems {
		return View{}, false
	}
	raw, err := jsonx.Marshal(d)
	if err != nil || len(raw) > MaxDocumentBytes {
		return View{}, false
	}
	out := &ViewPublication{ID: p.ID, PublishedAt: p.PublishedAt, Items: make([]ViewItem, 0, len(d.Items))}
	for _, it := range d.Items {
		if !slices.Contains([]string{"next", "later", "now", "done"}, it.Section) {
			return View{}, false
		}
		out.Items = append(out.Items, ViewItem{it.ID, it.Section, it.Title.ES, it.Body.ES, it.Area, it.Version, it.DueDate})
	}
	return View{out, stale}, true
}

// Budget limita los refrescos; el host es su dueño y el renderer no lo reinicia.
type Budget struct{ last time.Time }

// Reserve gasta un intento si han pasado RefreshMs desde el anterior.
func (b *Budget) Reserve(now time.Time) bool {
	if !b.last.IsZero() && now.Sub(b.last) < RefreshMs*time.Millisecond {
		return false
	}
	b.last = now
	return true
}
