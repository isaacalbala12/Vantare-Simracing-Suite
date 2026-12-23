// Package roadmap proyecta, solo para leer, la hoja de ruta publicada que sirve el núcleo.
package roadmap

import (
	"encoding/json"
	"slices"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
)

const (
	RefreshMs        = 300_000
	MaxItems         = 40
	MaxDocumentBytes = 40_000
)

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
func Project(p *ipc.RoadmapPublication, stale bool) (View, bool) {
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
		out.Items = append(out.Items, ViewItem{it.ID, it.Section, it.Title.Es, it.Body.Es, it.Area, it.Version, it.DueDate})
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

type reply struct {
	Value View `json:"value"`
}

// Module atiende roadmap.*.
type Module struct {
	view   View
	budget Budget
}

func (*Module) Methods() []string { return []string{"roadmap.cached", "roadmap.refresh"} }
func (*Module) Topics() []string  { return nil }

func (m *Module) Request(h module.Host, _ uint32, method string, params json.RawMessage) (any, error) {
	if err := module.Decode(params, &struct{}{}, "method"); err != nil {
		return nil, err
	}
	refresh := method == "roadmap.refresh"
	command := ipc.ServicesCommandRoadmapCached
	if refresh {
		if !m.budget.Reserve(h.Now()) {
			return reply{m.view}, nil
		}
		command = ipc.ServicesCommandRoadmapRefresh
	}
	return &module.Remote{
		Command: ipc.ServicesCommand{Command: command},
		Done: func(_ module.Host, value any, err error) (any, error) {
			if err != nil {
				if refresh {
					m.view.Stale = true
				}
				return nil, err
			}
			r, ok := value.(ipc.ServicesReply)
			if !ok || r.Result != ipc.ServicesReplyRoadmap {
				return nil, module.ErrDenied
			}
			view, ok := Project(r.Publication, r.Stale)
			if !ok {
				return nil, module.ErrDenied
			}
			m.view = view
			return reply{view}, nil
		},
	}, nil
}
