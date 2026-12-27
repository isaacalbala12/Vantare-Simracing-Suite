// Package photos dice al proceso principal del Hub dónde está instalado Le Mans
// Ultimate, para que las fotos salgan de sus capturas. No es una petición: la
// pantalla no puede pedirlo ni recibe la respuesta.
package photos

import (
	"encoding/json"
	"path/filepath"

	"vantare/core/internal/guard"
	"vantare/core/internal/hubhost/launcher"
	"vantare/core/internal/hubhost/module"
	engine "vantare/core/internal/launcher"
)

const kind = "photosFolderRequest"

// Folder es la respuesta: la carpeta de instalación, o null si no aparece.
type Folder struct {
	Path *string `json:"path"`
}

// Module atiende photosFolderRequest.
type Module struct {
	// Find busca la instalación; corre en su propia goroutine.
	find func() string
	busy bool
}

// New usa la ruta de LMU del documento del Lanzador (la puesta a mano manda).
func New(document string) *Module {
	return &Module{find: func() string { return installDir(document, engine.SystemSources) }}
}

func installDir(document string, sources func() engine.Sources) string {
	lmu := engine.App{ID: "lmu"}
	if _, saved, err := launcher.Open(document); err == nil {
		for _, app := range saved.Apps {
			if app.ID == lmu.ID {
				lmu = app
			}
		}
	}
	found := engine.Scan([]engine.App{lmu}, sources())
	if app := found.App(lmu.ID); app != nil && app.Executable != "" {
		return filepath.Dir(app.Executable)
	}
	return ""
}

func (*Module) Methods() []string { return nil }
func (*Module) Topics() []string  { return nil }
func (*Module) Kinds() []string   { return []string{kind} }
func (*Module) Request(module.Host, uint32, string, json.RawMessage) (any, error) {
	return nil, module.ErrRejected
}

// Message lanza la búsqueda; la respuesta sale cuando termina. Mientras hay una
// en curso, otra petición no hace nada: valdrá la misma respuesta.
func (m *Module) Message(h module.Host, _ string, message json.RawMessage) error {
	if err := module.Decode(message, &struct{}{}, "kind"); err != nil {
		return err
	}
	if m.busy {
		return nil
	}
	m.busy = true
	guard.Go("carpeta de LMU para las fotos", func() {
		var found string
		// Con pánico también se contesta: sin carpeta.
		defer func() {
			h.Post(func(h module.Host) error {
				m.busy = false
				var path *string
				if found != "" {
					path = &found
				}
				return h.Send("photosFolder", Folder{path})
			})
		}()
		found = m.find()
	})
	return nil
}
