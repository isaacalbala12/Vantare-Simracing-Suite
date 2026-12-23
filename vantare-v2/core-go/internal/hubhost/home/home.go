// Package home: proyección de solo lectura de Inicio. Lanzar sigue siendo cosa
// del contrato del lanzador.
package home

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"vantare/core/internal/hubhost/shortcuts"

	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/launcher"
	"vantare/core/internal/services"
)

const (
	watchEvery    = 500 * time.Millisecond
	photoFresh    = 2 * time.Second
	ProgressLimit = 120
	DateLimit     = 64
	profileLimit  = 128
)

type Profile struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Steps          int     `json:"steps"`
	Favorite       bool    `json:"favorite"`
	LastLaunchedAt *string `json:"lastLaunchedAt"`
}

// Progress es idle o running (con texto).
type Progress struct {
	Kind string  `json:"kind"`
	Text *string `json:"text,omitempty"`
}

// Sim es lo que se sabe del simulador.
type Sim struct {
	Connected bool    `json:"connected"`
	Track     *string `json:"track"`
}

type View struct {
	Sim       Sim        `json:"sim"`
	Profiles  []Profile  `json:"profiles"`
	Favorite  *string    `json:"favorite"`
	Revision  string     `json:"revision"`
	Protected bool       `json:"protected"`
	Launch    Progress   `json:"launch"`
	Layout    LayoutView `json:"layout"`
	Version   string     `json:"version"`
}

func clip(s string, limit int) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if !unicode.IsControl(r) {
			if n == limit {
				break
			}
			b.WriteRune(r)
			n++
		}
	}
	return b.String()
}

// Favorite es el perfil favorito: el primero por nombre.
func Favorite(d *launcher.Document) *string {
	var best *launcher.Profile
	for i := range d.Profiles {
		if p := &d.Profiles[i]; p.Favorite && (best == nil || p.Name < best.Name) {
			best = p
		}
	}
	if best == nil {
		return nil
	}
	return &best.ID
}

func profiles(path string, v *View) {
	v.Profiles, v.Revision = []Profile{}, services.ContentHash(nil)
	if filepath.IsAbs(path) && !launcher.IsLocalPath(path) {
		v.Protected = true
		return
	}
	data, err := files.ReadOptional(path, files.MaxDocument)
	if err != nil {
		v.Protected = true
		return
	}
	if data == nil {
		return
	}
	v.Revision = services.ContentHash(data)
	d, err := launcher.DocumentFromBytes(data)
	if err != nil || len(d.Profiles) > profileLimit {
		v.Protected = true
		return
	}
	v.Favorite = Favorite(&d)
	for _, p := range d.Profiles {
		s := Profile{ID: p.ID, Name: p.Name, Steps: len(p.Steps), Favorite: p.Favorite}
		if p.LastLaunchedAt != nil {
			at := clip(*p.LastLaunchedAt, DateLimit)
			s.LastLaunchedAt = &at
		}
		v.Profiles = append(v.Profiles, s)
	}
}

// progress lee el estado del residente; con más de 3 s no cuenta.
func progress(settings string, now time.Time) (Progress, string) {
	status := shortcuts.ReadStatus(settings, now)
	if status == nil || !status.Running {
		return Progress{Kind: "idle"}, ""
	}
	text := clip(status.Progress, ProgressLimit)
	return Progress{"running", &text}, text
}

type mark struct {
	at   time.Time
	size int64
}

func signature(path string) (m mark) {
	if info, err := os.Stat(path); err == nil {
		m = mark{info.ModTime(), info.Size()}
	}
	return m
}

// Reader compone la vista y avisa de sus cambios.
type Reader struct {
	Launcher, Layout string
	Version          string
	// Document lee el diseño con las reglas de ajustes (settings::layout):
	// sus campos, si existe, o un error si está protegido.
	Document func(path string) (fields map[string]json.RawMessage, exists bool, err error)

	lastCheck time.Time
	signature [3]mark
	sim       Sim
	launch    string
	sent      bool
}

// View es el estado actual.
func (r *Reader) View(sim Sim) View {
	v := View{Sim: sim, Version: r.Version, Layout: r.layout()}
	profiles(r.Launcher, &v)
	v.Launch, _ = progress(r.Launcher, time.Now())
	return v
}

func same(a, b Sim) bool {
	return a.Connected == b.Connected && (a.Track == nil) == (b.Track == nil) && (a.Track == nil || *a.Track == *b.Track)
}

// Changed devuelve la vista si algo ha cambiado, mirando como mucho cada 500 ms.
func (r *Reader) Changed(subscribed bool, now time.Time, sim Sim) *View {
	if !subscribed {
		r.lastCheck, r.sent = time.Time{}, false
		return nil
	}
	if !r.lastCheck.IsZero() && now.Sub(r.lastCheck) < watchEvery {
		return nil
	}
	r.lastCheck = now
	observed := [3]mark{signature(r.Launcher), signature(r.Layout), signature(ipc.LauncherStatusPath(r.Launcher))}
	_, launch := progress(r.Launcher, now)
	if r.sent && r.signature == observed && same(r.sim, sim) && r.launch == launch {
		return nil
	}
	r.sent, r.signature, r.sim, r.launch = true, observed, sim, launch
	v := r.View(sim)
	return &v
}
