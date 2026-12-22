package launcher

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"vantare/core/internal/hubhost/module"
	engine "vantare/core/internal/launcher"
)

const (
	pickLifetime = 600 * time.Second
	pickPathMax  = 32768
)

// PickedApp es el ejecutable elegido: el Hub solo conoce nombre y vale.
type PickedApp struct {
	Token    string `json:"token"`
	Name     string `json:"name"`
	FileName string `json:"fileName"`
}

// AppDraft es la edición de una app; la ruta solo entra por el selector.
type AppDraft struct {
	UseDiscovery bool    `json:"useDiscovery"`
	ID           *string `json:"id"`
	Name         string  `json:"name"`
	Favorite     bool    `json:"favorite"`
}

type appEditor struct {
	Revision           string   `json:"revision"`
	Draft              AppDraft `json:"draft"`
	HasExecutable      bool     `json:"hasExecutable"`
	HasCustomArguments bool     `json:"hasCustomArguments"`
	CustomProfiles     uint64   `json:"customProfiles"`
}

type catalogApp struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Category  string `json:"category"`
	Steam     bool   `json:"steam"`
	Favorite  bool   `json:"favorite"`
	Removable bool   `json:"removable"`
	Found     bool   `json:"found"`
	Installed bool   `json:"installed"`
}

type catalogView struct {
	Revision string       `json:"revision"`
	Scanning bool         `json:"scanning"`
	LastScan *ScanSummary `json:"lastScan"`
	Apps     []catalogApp `json:"apps"`
}

type pick struct {
	token, path string
	expires     time.Time
	target      *string
}

type dialog struct {
	request uint32
	target  *string
	expires time.Time
}

// picker admite una sola elección del proceso principal por cada petición suya.
type picker struct {
	pending *pick
	dialog  *dialog
}

func localOrRelative(path string) bool { return !filepath.IsAbs(path) || engine.IsLocalPath(path) }

// unambiguous rechaza flujos alternativos y nombres que Windows recorta.
func unambiguous(path string) bool {
	path = strings.TrimPrefix(path, `\\?\`)
	if len(path) > 1 && path[1] == ':' {
		path = path[2:]
	}
	if strings.Contains(path, ":") {
		return false
	}
	return !slices.ContainsFunc(strings.FieldsFunc(path, func(r rune) bool { return r == '\\' || r == '/' }),
		func(part string) bool { return strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") })
}

func isExe(path string) bool {
	name := filepath.Base(path)
	return len(name) > 4 && strings.EqualFold(name[len(name)-4:], ".exe")
}

// finalPath resuelve enlaces, uniones y nombres cortos.
func finalPath(path string) (string, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	handle, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(handle)
	buffer := make([]uint16, pickPathMax)
	n, err := windows.GetFinalPathNameByHandle(handle, &buffer[0], uint32(len(buffer)), 0)
	if err != nil {
		return "", err
	}
	if int(n) > len(buffer) {
		return "", windows.ERROR_FILENAME_EXCED_RANGE
	}
	return windows.UTF16ToString(buffer[:n]), nil
}

func canonicalExecutable(path string) (string, error) {
	if !unambiguous(path) || !engine.IsLocalPath(path) || !isExe(path) {
		return "", module.ErrDenied
	}
	canonical, err := finalPath(path)
	if err != nil {
		return "", module.ErrDenied
	}
	canonical = strings.TrimPrefix(canonical, `\\?\`)
	if info, err := os.Stat(canonical); err != nil || !info.Mode().IsRegular() ||
		!unambiguous(canonical) || !engine.IsLocalPath(canonical) || !isExe(canonical) {
		return "", module.ErrDenied
	}
	return canonical, nil
}

func (p *picker) request(id uint32, target *string, now time.Time) error {
	if p.dialog != nil && now.Before(p.dialog.expires) {
		return module.ErrBusy
	}
	p.dialog = &dialog{id, target, now.Add(pickLifetime)}
	return nil
}

func (p *picker) complete(id uint32, path *string, now time.Time) (*PickedApp, error) {
	d := p.dialog
	if d == nil || d.request != id {
		return nil, module.ErrDenied
	}
	p.dialog = nil
	if !now.Before(d.expires) {
		return nil, module.ErrDenied
	}
	return p.selected(path, d.target, now)
}

func (p *picker) selected(path, target *string, now time.Time) (*PickedApp, error) {
	if path == nil {
		return nil, nil
	}
	if len(*path) > pickPathMax || strings.ContainsRune(*path, 0) {
		return nil, module.ErrDenied
	}
	canonical, err := canonicalExecutable(*path)
	if err != nil {
		return nil, err
	}
	file := filepath.Base(*path)
	name := file[:len(file)-4]
	if len(name) > nameMax {
		return nil, module.ErrDenied
	}
	token, err := randomID()
	if err != nil {
		return nil, err
	}
	p.pending = &pick{token, canonical, now.Add(pickLifetime), target}
	return &PickedApp{token, name, file}, nil
}

// path es la elección vigente, comprobada otra vez en disco.
func (p *picker) path(token string, target *string, now time.Time) (string, error) {
	c := p.pending
	if c == nil || c.token != token || !now.Before(c.expires) || !sameID(c.target, target) {
		return "", module.ErrDenied
	}
	if canonical, err := canonicalExecutable(c.path); err != nil || canonical != c.path {
		return "", module.ErrDenied
	}
	return c.path, nil
}

func officialApp(id string) *engine.CatalogApp {
	for i := range engine.Catalog {
		if engine.Catalog[i].ID == id {
			return &engine.Catalog[i]
		}
	}
	return nil
}

func findApp(document *engine.Document, id string) *engine.App {
	for i := range document.Apps {
		if document.Apps[i].ID == id {
			return &document.Apps[i]
		}
	}
	return nil
}

func (p *picker) save(path string, draft *AppDraft, token *string, revision string, now time.Time) error {
	if strings.TrimSpace(draft.Name) == "" || len(draft.Name) > nameMax || strings.ContainsRune(draft.Name, 0) {
		return module.ErrDenied
	}
	if draft.UseDiscovery && (token != nil || draft.ID == nil || officialApp(*draft.ID) == nil) {
		return module.ErrDenied
	}
	var selected string
	if token != nil {
		var err error
		if selected, err = p.path(*token, draft.ID, now); err != nil {
			return err
		}
	}
	err := edit(path, revision, func(document *engine.Document) error {
		var id string
		if draft.ID != nil {
			id = *draft.ID
		} else {
			if len(document.Apps) >= appLimit || selected == "" {
				return module.ErrDenied
			}
			var err error
			if id, err = document.AddApp(draft.Name, selected); err != nil {
				return module.ErrDenied
			}
		}
		app := findApp(document, id)
		if app == nil {
			return module.ErrDenied
		}
		// Cambiar de programa invalida los argumentos pensados para el otro.
		reset := selected != "" || draft.UseDiscovery && app.Executable != nil
		app.Name, app.Favorite = draft.Name, draft.Favorite
		if reset {
			app.Args, app.Executable = nil, nil
			if selected != "" {
				app.Executable = &selected
			}
			for i := range document.Profiles {
				for j := range document.Profiles[i].Steps {
					if step := &document.Profiles[i].Steps[j]; step.AppID == id {
						step.ArgsOverride = nil
					}
				}
			}
		}
		return nil
	})
	if err == nil && token != nil {
		p.pending = nil
	}
	return err
}

func getApp(path string, id *string) (appEditor, error) {
	data, document, err := Open(path)
	if err != nil {
		return appEditor{}, err
	}
	if data == nil {
		return appEditor{}, module.ErrProtected
	}
	value := appEditor{Revision: Revision(data)}
	if id != nil {
		app := findApp(&document, *id)
		if app == nil {
			return appEditor{}, module.ErrDenied
		}
		appID := app.ID
		value.Draft = AppDraft{ID: &appID, Name: app.Name, Favorite: app.Favorite}
		value.HasExecutable = app.Executable != nil
		for _, profile := range document.Profiles {
			if slices.ContainsFunc(profile.Steps, func(s engine.Step) bool { return s.AppID == *id && s.ArgsOverride != nil }) {
				value.CustomProfiles++
			}
		}
		value.HasCustomArguments = len(app.Args) > 0 || value.CustomProfiles > 0
	}
	if err := fits("launcher.app.get", valueOf[appEditor]{value}); err != nil {
		return appEditor{}, err
	}
	return value, nil
}

func catalog(path string, found *engine.Discovery) (catalogView, error) {
	data, document, err := Open(path)
	if err != nil {
		return catalogView{}, err
	}
	if data == nil {
		return catalogView{}, module.ErrProtected
	}
	view := catalogView{Revision: Revision(data), Scanning: found == nil, Apps: []catalogApp{}}
	for _, app := range document.Apps {
		item := catalogApp{ID: app.ID, Name: app.Name, Category: "Manual", Favorite: app.Favorite, Removable: true}
		if official := officialApp(app.ID); official != nil {
			item.Category, item.Steam, item.Removable = official.Category, official.SteamID != 0, false
		}
		if found != nil {
			if detected := found.App(app.ID); detected != nil {
				item.Found, item.Installed = detected.Availability.Found, detected.Availability.Installed
			}
		}
		view.Apps = append(view.Apps, item)
	}
	return view, nil
}

func favoriteApp(path, id string, value bool, revision string) error {
	return edit(path, revision, func(document *engine.Document) error {
		app := findApp(document, id)
		if app == nil {
			return module.ErrDenied
		}
		app.Favorite = value
		return nil
	})
}

func removeApp(path, id, revision string) error {
	return edit(path, revision, func(document *engine.Document) error {
		if err := document.RemoveApp(id); err != nil {
			return module.ErrDenied
		}
		return nil
	})
}
