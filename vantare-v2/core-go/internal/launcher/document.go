package launcher

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/jsonx"
)

const (
	documentVersion = 1
	maxDocument     = files.MaxDocument
)

// List se escribe [] aunque sea nil, como un Vec de Rust.
type List[T any] []T

func (l List[T]) MarshalJSON() ([]byte, error) {
	if l == nil {
		return []byte("[]"), nil
	}
	return jsonx.Marshal([]T(l))
}

type App struct {
	ID         string       `json:"id"`
	Name       string       `json:"name"`
	Executable *string      `json:"executable"`
	Args       List[string] `json:"args"`
	Favorite   bool         `json:"favorite"`
}

type Step struct {
	AppID        string        `json:"app_id"`
	DelaySeconds uint32        `json:"delay_seconds"`
	ArgsOverride *List[string] `json:"args_override"`
}

type Profile struct {
	Imported               bool       `json:"imported" strict:"default"`
	ID                     string     `json:"id"`
	Name                   string     `json:"name"`
	Favorite               bool       `json:"favorite"`
	Steps                  List[Step] `json:"steps"`
	FirstStepDelay         uint32     `json:"first_step_delay"`
	ContinueOnError        bool       `json:"continue_on_error"`
	ReuseRunning           bool       `json:"reuse_running"`
	MaxRetries             uint8      `json:"max_retries"`
	Description            string     `json:"description" strict:"default"`
	Notes                  string     `json:"notes" strict:"default"`
	Advanced               bool       `json:"advanced" strict:"default"`
	Hotkey                 string     `json:"hotkey" strict:"default"`
	LaunchOnWindowsStartup bool       `json:"launch_on_windows_startup" strict:"default"`
	LaunchCount            uint64     `json:"launch_count" strict:"default"`
	LastLaunchedAt         *string    `json:"last_launched_at"`
	AvgChainDurationMs     uint64     `json:"avg_chain_duration_ms" strict:"default"`
	Policy                 *Policy    `json:"policy"`
}

// Import son los datos históricos de Wails: se conservan, no se interpretan
// salvo para marcar qué perfiles fueron importados.
type Import struct {
	Source   string                     `json:"source"`
	Launcher map[string]json.RawMessage `json:"launcher"`
}

type Document struct {
	Version           uint32        `json:"version"`
	Apps              List[App]     `json:"apps"`
	Profiles          List[Profile] `json:"profiles"`
	LmuTriggerProfile *string       `json:"lmu_trigger_profile"`
	WailsImport       *Import       `json:"wails_import,omitempty"`
}

func NewProfile(id, name string) Profile {
	return Profile{ID: id, Name: name, ReuseRunning: true}
}

// DefaultDocument es el catálogo sin perfiles.
func DefaultDocument() Document {
	document := Document{Version: documentVersion}
	for _, app := range Catalog {
		document.Apps = append(document.Apps, App{ID: app.ID, Name: app.Name})
	}
	return document
}

// FreshInstall añade las plantillas de la primera apertura.
func FreshInstall() Document {
	document := DefaultDocument()
	for _, template := range []struct {
		id, name string
		apps     []string
	}{
		{"creator", "Creator", []string{"lmu", "obs", "spotify"}},
		{"pro", "Pro", []string{"lmu", "crewchief", "spotify", "motec"}},
	} {
		profile := NewProfile(template.id, template.name)
		policy := DefaultPolicy()
		profile.Policy = &policy
		for i, app := range template.apps {
			delay := uint32(2)
			if i == 0 {
				delay = 0
			}
			profile.Steps = append(profile.Steps, Step{AppID: app, DelaySeconds: delay})
		}
		document.Profiles = append(document.Profiles, profile)
	}
	return document
}

func (a App) clone() App {
	a.Args = slices.Clone(a.Args)
	return a
}

func (p Profile) clone() Profile {
	p.Steps = slices.Clone(p.Steps)
	for i := range p.Steps {
		if args := p.Steps[i].ArgsOverride; args != nil {
			copied := slices.Clone(*args)
			p.Steps[i].ArgsOverride = &copied
		}
	}
	if p.Policy != nil {
		policy := *p.Policy
		p.Policy = &policy
	}
	return p
}

// clone separa listas y punteros mutables; Import es de solo lectura.
func (d Document) clone() Document {
	d.Apps = slices.Clone(d.Apps)
	for i := range d.Apps {
		d.Apps[i] = d.Apps[i].clone()
	}
	d.Profiles = slices.Clone(d.Profiles)
	for i := range d.Profiles {
		d.Profiles[i] = d.Profiles[i].clone()
	}
	return d
}

func (d *Document) app(id string) *App {
	for i := range d.Apps {
		if d.Apps[i].ID == id {
			return &d.Apps[i]
		}
	}
	return nil
}

// Duplicate copia el contenido sin preferencias ni estadísticas.
func (p Profile) Duplicate(id string) Profile {
	copied := p.clone()
	copied.ID, copied.Name = id, p.Name+" (copia)"
	copied.Favorite, copied.Hotkey, copied.LaunchOnWindowsStartup = false, "", false
	copied.LaunchCount, copied.LastLaunchedAt, copied.AvgChainDurationMs = 0, nil, 0
	return copied
}

// MissingSteps son los pasos cuya app no se puede lanzar.
func (p *Profile) MissingSteps(discovered *Discovery) []int {
	var missing []int
	for i, step := range p.Steps {
		if app := discovered.App(step.AppID); app == nil || !app.Availability.Launchable {
			missing = append(missing, i)
		}
	}
	return missing
}

// ValidateEditor son las comprobaciones que el editor muestra al usuario.
func (p *Profile) ValidateEditor(discovered *Discovery) error {
	if !validText(p.Name) {
		return errors.New("Nombre: indica entre 1 y 256 caracteres sin NUL")
	}
	if len(p.Steps) == 0 {
		return errors.New("Pasos: anade al menos una aplicacion")
	}
	missing := p.MissingSteps(discovered)
	apps := map[string]bool{}
	for i, step := range p.Steps {
		if !p.Advanced {
			if apps[step.AppID] {
				return fmt.Errorf("Paso %d: las apps repetidas requieren modo avanzado", i+1)
			}
			apps[step.AppID] = true
		}
		if len(missing) > 0 && missing[0] == i {
			return fmt.Errorf("Paso %d: selecciona una app disponible", i+1)
		}
	}
	if len(p.Description) > 8192 || len(p.Notes) > 32768 || strings.ContainsRune(p.Description, 0) || strings.ContainsRune(p.Notes, 0) {
		return errors.New("Descripcion o notas demasiado largas o con NUL")
	}
	return nil
}

func validText(text string) bool {
	return strings.TrimSpace(text) != "" && len(text) <= 256 && !strings.ContainsRune(text, 0)
}

// ValidateArgs acota los argumentos de una app o de un paso.
func ValidateArgs(args []string) error {
	if len(args) > 128 || slices.ContainsFunc(args, func(a string) bool { return len(a) > 8192 || strings.ContainsRune(a, 0) }) {
		return errors.New("argumentos demasiado largos o con NUL")
	}
	return nil
}

// CountedApps son las que gastan el tope de 256. ACC no: se añade al abrir y un
// documento que ya estaba lleno tiene que seguir abriendo y guardando.
func (d *Document) CountedApps() int {
	if d.app("acc") != nil {
		return len(d.Apps) - 1
	}
	return len(d.Apps)
}

func (d *Document) Validate() error {
	if d.Version != documentVersion || d.CountedApps() > 256 || len(d.Profiles) > 128 {
		return errors.New("versión o tamaño de Launcher no admitidos")
	}
	ids := map[string]bool{}
	for _, app := range d.Apps {
		if !validText(app.ID) || !validText(app.Name) || ids[app.ID] {
			return errors.New("app vacía o duplicada")
		}
		ids[app.ID] = true
		if catalogApp(app.ID) == nil && (!strings.HasPrefix(app.ID, "custom:") || app.Executable == nil) {
			return errors.New("una app manual requiere ID custom y ruta de ejecutable")
		}
		if app.Executable != nil && (!IsLocalPath(*app.Executable) || strings.ContainsRune(*app.Executable, 0)) {
			return errors.New("el ejecutable debe ser una ruta absoluta de disco local sin NUL")
		}
		if err := ValidateArgs(app.Args); err != nil {
			return err
		}
	}
	for _, app := range Catalog {
		if !ids[app.ID] {
			return errors.New("faltan apps oficiales")
		}
	}
	profiles := map[string]bool{}
	for i := range d.Profiles {
		profile := &d.Profiles[i]
		if !validText(profile.ID) || !validText(profile.Name) || profiles[profile.ID] || len(profile.Steps) > StepLimit ||
			profile.MaxRetries > 3 || profile.EffectivePolicy().MaxRetries > 3 {
			return errors.New("perfil inválido: identidad, pasos, delay o reintentos")
		}
		profiles[profile.ID] = true
		for _, step := range profile.Steps {
			if !ids[step.AppID] {
				return errors.New("paso sin app conocida")
			}
			if step.ArgsOverride != nil {
				if err := ValidateArgs(*step.ArgsOverride); err != nil {
					return err
				}
			}
		}
	}
	if d.LmuTriggerProfile != nil && !profiles[*d.LmuTriggerProfile] {
		return errors.New("trigger LMU sin perfil")
	}
	return nil
}

// RemoveProfile borra el perfil y su disparador.
func (d *Document) RemoveProfile(id string) error {
	i := slices.IndexFunc(d.Profiles, func(p Profile) bool { return p.ID == id })
	if i < 0 {
		return errors.New("perfil inexistente")
	}
	d.Profiles = slices.Delete(slices.Clone(d.Profiles), i, i+1)
	if d.LmuTriggerProfile != nil && *d.LmuTriggerProfile == id {
		d.LmuTriggerProfile = nil
	}
	return nil
}

// AddApp registra un ejecutable local y devuelve su ID.
func (d *Document) AddApp(name, executable string) (string, error) {
	if !validText(name) || !IsExecutable(executable) {
		return "", errors.New("indica nombre y ejecutable existente con ruta absoluta")
	}
	if slices.ContainsFunc(d.Apps, func(a App) bool { return a.Executable != nil && *a.Executable == executable }) {
		return "", errors.New("esa ruta ya está en el catálogo")
	}
	for n := 1; n <= 257; n++ {
		id := fmt.Sprintf("custom:%d", n)
		if d.app(id) == nil {
			d.Apps = append(d.Apps, App{ID: id, Name: name, Executable: &executable})
			return id, nil
		}
	}
	return "", errors.New("catálogo lleno")
}

// RemoveApp borra una app manual que ningún paso usa.
func (d *Document) RemoveApp(id string) error {
	used := slices.ContainsFunc(d.Profiles, func(p Profile) bool {
		return slices.ContainsFunc(p.Steps, func(s Step) bool { return s.AppID == id })
	})
	if !strings.HasPrefix(id, "custom:") || used {
		return errors.New("solo se eliminan apps manuales sin pasos que las referencien")
	}
	i := slices.IndexFunc(d.Apps, func(a App) bool { return a.ID == id })
	if i < 0 {
		return errors.New("app inexistente")
	}
	d.Apps = slices.Delete(slices.Clone(d.Apps), i, i+1)
	return nil
}

// DocumentFromBytes lee el documento con las reglas estrictas de serde. Una
// versión posterior se protege; el resto de fallos son documento dañado.
func DocumentFromBytes(data []byte) (Document, error) {
	var probe map[string]json.RawMessage
	if json.Unmarshal(data, &probe) == nil {
		if err := files.FutureVersion(probe, "version", documentVersion); err != nil {
			return Document{}, err
		}
	}
	var document Document
	if err := strict.Unmarshal(data, &document); err != nil {
		return Document{}, fmt.Errorf("Launcher inválido: %w", err)
	}
	// Los documentos de antes de ACC no lo traen.
	if document.app("acc") == nil {
		at := min(1, len(document.Apps))
		document.Apps = slices.Insert(document.Apps, at, App{ID: "acc", Name: catalogApp("acc").Name})
	}
	if err := document.Validate(); err != nil {
		return Document{}, err
	}
	if document.WailsImport != nil {
		document.markImported(document.WailsImport.Launcher["launcherProfiles"])
	}
	return document, nil
}

// stored es lo que se guarda: ACC sin tocar no se escribe, y así quien no lo
// usa puede volver a una versión de Vantare que no lo conoce.
func (d *Document) stored() *Document {
	used := slices.ContainsFunc(d.Profiles, func(p Profile) bool {
		return slices.ContainsFunc(p.Steps, func(s Step) bool { return s.AppID == "acc" })
	})
	app := d.app("acc")
	if used || app == nil || app.Executable != nil || len(app.Args) > 0 || app.Favorite {
		return d
	}
	out := *d
	out.Apps = slices.DeleteFunc(slices.Clone(d.Apps), func(a App) bool { return a.ID == "acc" })
	return &out
}

// markImported marca los perfiles que nombra el histórico, elemento a elemento:
// lo que no es un objeto se salta. Si el histórico no es una lista, ante la duda
// todos quedan importados.
func (d *Document) markImported(history json.RawMessage) {
	var old []json.RawMessage
	doubt := len(history) > 0 && json.Unmarshal(history, &old) != nil
	ids := map[string]bool{}
	for _, element := range old {
		var profile map[string]json.RawMessage
		var id string
		if json.Unmarshal(element, &profile) == nil && json.Unmarshal(profile["id"], &id) == nil {
			ids[id] = true
		}
	}
	for i := range d.Profiles {
		d.Profiles[i].Imported = d.Profiles[i].Imported || doubt || ids[d.Profiles[i].ID]
	}
}

// Bytes es el documento tal como se guarda (to_vec_pretty).
func (d *Document) Bytes() ([]byte, error) {
	compact, err := jsonx.Marshal(d.stored())
	if err != nil {
		return nil, fmt.Errorf("serializar Launcher: %w", err)
	}
	var out bytes.Buffer
	if err := json.Indent(&out, compact, "", "  "); err != nil {
		return nil, fmt.Errorf("serializar Launcher: %w", err)
	}
	return out.Bytes(), nil
}
