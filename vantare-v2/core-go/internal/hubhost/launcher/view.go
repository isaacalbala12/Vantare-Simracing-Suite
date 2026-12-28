// Package launcher es la pantalla del Lanzador: proyecta el documento sin rutas
// ni argumentos, lo edita con comparación de revisión y encola órdenes para el
// residente.
package launcher

import (
	"crypto/rand"
	"encoding/hex"
	"math"
	"time"
	"unicode/utf8"
	"vantare/core/internal/services"

	"vantare/core/internal/hubhost"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/shortcuts"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/jsonx"
	engine "vantare/core/internal/launcher"
)

const (
	idLimit      = 256
	profileLimit = 128
	appLimit     = 256
)

// App es una aplicación del catálogo.
type App struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Available bool   `json:"available"`
}

// Options son los ajustes rápidos de un perfil.
type Options struct {
	AlreadyRunning engine.Running `json:"alreadyRunning"`
	FirstStepDelay uint32         `json:"firstStepDelay"`
	Retries        uint8          `json:"retries"`
	Failure        engine.Failure `json:"failure"`
	Startup        bool           `json:"startup"`
	CloseOnExit    bool           `json:"closeOnExit"`
}

// Profile es un perfil visible.
type Profile struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Favorite    bool     `json:"favorite"`
	Imported    bool     `json:"imported"`
	Apps        []string `json:"apps"`
	// Delays son los segundos de espera antes de cada programa, en su orden.
	Delays     []uint32 `json:"delays"`
	Launchable bool     `json:"launchable"`
	Options    Options  `json:"options"`
}

// View es LauncherView.
type View struct {
	Exists     bool      `json:"exists"`
	Protected  bool      `json:"protected"`
	Revision   string    `json:"revision"`
	Resident   bool      `json:"resident"`
	Running    bool      `json:"running"`
	Scanning   bool      `json:"scanning"`
	LmuTrigger *string   `json:"lmuTrigger"`
	Profiles   []Profile `json:"profiles"`
	Apps       []App     `json:"apps"`
}

type accepted struct {
	Accepted bool `json:"accepted"`
}

// Revision es la huella del documento tal como está en disco.
func Revision(data []byte) string { return services.ContentHash(data) }

func emptyView() View {
	return View{Revision: Revision(nil), Profiles: []Profile{}, Apps: []App{}}
}

// errConflict marca una revisión obsoleta; quien responde le pone la vista.
var errConflict = &module.Error{Kind: "launcherConflict"}

// Conflict es el fallo launcherConflict con la vista actual.
func Conflict(current View) *module.Error {
	return &module.Error{Kind: "launcherConflict", Data: struct {
		Current View `json:"current"`
	}{current}}
}

// Open lee y valida el documento; data nil si no existe. Nunca repara.
func Open(path string) ([]byte, engine.Document, error) {
	if !localOrRelative(path) {
		return nil, engine.Document{}, module.ErrDenied
	}
	data, err := files.ReadOptional(path, files.MaxDocument)
	if err != nil {
		return nil, engine.Document{}, module.ErrIO
	}
	if data == nil {
		return nil, engine.Document{}, nil
	}
	document, err := engine.DocumentFromBytes(data)
	if err != nil {
		return nil, engine.Document{}, module.ErrProtected
	}
	return data, document, nil
}

// Read es la vista sin discovery: la que acompaña a un conflicto.
func Read(path string, now time.Time) View {
	data, document, err := Open(path)
	switch {
	case err != nil:
		view := emptyView()
		view.Exists, view.Protected = true, true
		return view
	case data == nil:
		return emptyView()
	}
	return project(data, &document, &engine.Discovery{}, shortcuts.ReadStatus(path, now), false)
}

// descriptionShown es lo que queda de cada descripción cuando el documento ya no
// cabe entero en un mensaje; el editor la sigue leyendo completa.
const descriptionShown = 256

func viewTooLarge(view View) bool {
	data, err := jsonx.Marshal(view)
	return err != nil || len(data) > hubhost.Limit-viewOverhead
}

// weigh es cota superior de lo que ocupará la vista de document, esté como esté
// el equipo. No cambia al marcar favoritos ni al tocar ajustes rápidos.
func weigh(document *engine.Document) int {
	view := full(nil, document, &engine.Discovery{}, nil, false)
	const longest = "xxxxxxxxxxxxxxxx"
	for i := range view.Profiles {
		view.Profiles[i].Favorite, view.Profiles[i].Imported = false, false
		view.Profiles[i].Options = Options{AlreadyRunning: longest, FirstStepDelay: math.MaxUint32, Retries: retriesMax, Failure: longest}
		// La primera espera sigue a ese ajuste: se pesa también en su peor caso.
		if len(view.Profiles[i].Delays) > 0 {
			view.Profiles[i].Delays[0] = math.MaxUint32
		}
	}
	data, err := jsonx.Marshal(view)
	if err != nil {
		return math.MaxInt
	}
	return len(data)
}

// project es la vista que cabe en un mensaje. Si las descripciones que se
// dejaron guardar suman demasiado, se enseñan recortadas; una que el editor no
// admite, o lo que ni así quepa, protege la vista.
func project(data []byte, document *engine.Document, found *engine.Discovery, status *ipc.LauncherStatus, scanning bool) View {
	view := full(data, document, found, status, scanning)
	if !viewTooLarge(view) {
		return view
	}
	for i := range view.Profiles {
		if text := view.Profiles[i].Description; len(text) > descriptionShown && len(text) <= descriptionMax {
			end := descriptionShown
			for !utf8.RuneStart(text[end]) {
				end--
			}
			view.Profiles[i].Description = text[:end] + "…"
		}
	}
	// Antes de quitar perfiles en silencio, se protege la vista entera.
	if viewTooLarge(view) {
		view.Protected, view.Profiles, view.Apps = true, []Profile{}, []App{}
	}
	return view
}

func full(data []byte, document *engine.Document, found *engine.Discovery, status *ipc.LauncherStatus, scanning bool) View {
	running := status != nil && status.Running
	view := View{
		Exists: true, Revision: Revision(data), Resident: status != nil, Running: running, Scanning: scanning,
		LmuTrigger: document.LmuTriggerProfile,
		Profiles:   make([]Profile, 0, len(document.Profiles)), Apps: make([]App, 0, len(document.Apps)),
	}
	for _, app := range document.Apps {
		detected := found.App(app.ID)
		view.Apps = append(view.Apps, App{app.ID, app.Name, detected != nil && detected.Availability.Launchable})
	}
	for i := range document.Profiles {
		p := &document.Profiles[i]
		policy := p.EffectivePolicy()
		apps, delays := make([]string, len(p.Steps)), make([]uint32, len(p.Steps))
		for j, step := range p.Steps {
			apps[j], delays[j] = step.AppID, step.DelaySeconds
		}
		// La primera espera es la del perfil, como al lanzar.
		if len(delays) > 0 {
			delays[0] = policy.FirstStepDelay
		}
		view.Profiles = append(view.Profiles, Profile{
			ID: p.ID, Name: p.Name, Description: p.Description, Favorite: p.Favorite, Imported: p.Imported, Apps: apps, Delays: delays,
			Launchable: !scanning && !running && status != nil && len(p.Steps) > 0 && len(p.MissingSteps(found)) == 0,
			Options: Options{
				AlreadyRunning: policy.AlreadyRunning, FirstStepDelay: policy.FirstStepDelay, Retries: policy.MaxRetries,
				Failure: policy.Failure, Startup: p.LaunchOnWindowsStartup, CloseOnExit: policy.Exit == engine.CloseStarted,
			},
		})
	}
	return view
}

// viewOverhead es el mayor de los sobres que llevan una vista, con el método
// más largo del protocolo y sin la vista ("null").
var viewOverhead = func() int {
	null := module.Value[any]{}
	response, _ := module.Response(math.MaxUint32, "launcher.profile.prepareDuplicate", null)
	failure, _ := module.Failure(math.MaxUint32, &module.Error{Kind: errConflict.Kind, Data: struct {
		Current any `json:"current"`
	}{}})
	event, _ := module.Event("launcher", null)
	return max(len(response), len(failure), len(event)) - len("null")
}()

// fits exige que la respuesta quepa en una trama.
func fits(method string, value any) error {
	message, err := module.Response(math.MaxUint32, method, value)
	if err != nil || len(message) > hubhost.Limit {
		return module.ErrProtected
	}
	return nil
}

// randomID son 64 caracteres hexadecimales del sistema.
func randomID() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", module.ErrIO
	}
	return hex.EncodeToString(b[:]), nil
}

// NewRequestID es el identificador de una orden para el residente.
func NewRequestID() (ipc.RequestID, error) {
	id, err := randomID()
	if err != nil {
		return "", err
	}
	return ipc.RequestID(id[:32]), nil
}

// Enqueue deja una orden en el buzón del residente sin pisar la que espera.
func Enqueue(path string, request ipc.LauncherRequest) error {
	data, err := jsonx.Marshal(request)
	if err != nil {
		return module.ErrIO
	}
	return saveError(files.Save(shortcuts.Sibling(path, "resident-request.json"), data, files.Observed(nil), files.DefaultOptions()), module.ErrBusy)
}

// saveError traduce un fallo de guardado; conflict es lo que vale un choque.
func saveError(err error, conflict *module.Error) error {
	switch {
	case err == nil:
		return nil
	case files.KindOf(err).IsConflict():
		return conflict
	case files.KindOf(err) == files.Busy:
		return module.ErrBusy
	}
	return module.ErrIO
}
