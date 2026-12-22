// Package privacy: los dos consentimientos de diagnóstico y el de correo.
package privacy

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/onboarding"
	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
)

const (
	// File es el documento compartido de consentimientos.
	File      = "privacy.json"
	fileLimit = 1024
)

// Choice es privacy.json (services::diagnostics::Privacy).
type Choice struct {
	Generation     uint64 `json:"generation" strict:"default"`
	Crashes        bool   `json:"crashes"`
	Usage          bool   `json:"usage"`
	CrashesDecided bool   `json:"crashes_decided" strict:"default"`
	UsageDecided   bool   `json:"usage_decided" strict:"default"`
}

// Consents es el motor de consentimientos y limpieza de los servicios. El
// cerrojo ocupado es module.ErrFileBusy.
type Consents interface {
	// Root es la carpeta de datos compartida (la de layout.json).
	Root() (string, error)
	// Load: ausente es todo sin decidir; un sí sin decisión explícita no cuenta.
	Load(root string) (Choice, error)
	// DiscardDisabled retira lo encolado sin permiso.
	DiscardDisabled(root string, value Choice) error
	// Save invalida lo autorizado, llama a persist y limpia; devuelve lo guardado.
	Save(root string, next Choice, persist func(Choice) error) (Choice, error)
	// Configured: hay destino para los informes.
	Configured() bool
}

// View es PrivacyView.
type View struct {
	Crashes             bool   `json:"crashes"`
	Usage               bool   `json:"usage"`
	CrashesDecided      bool   `json:"crashesDecided"`
	UsageDecided        bool   `json:"usageDecided"`
	Revision            string `json:"revision"`
	Protected           bool   `json:"protected"`
	CleanupPending      bool   `json:"cleanupPending"`
	CleanupBusy         bool   `json:"cleanupBusy"`
	ReportingConfigured bool   `json:"reportingConfigured"`
}

// State es la privacidad abierta. El primer arranque usa Consent, PrivateActive
// y EnterPrivate.
type State struct {
	files    module.Files
	engine   Consents
	root     string // "" si no se puede usar: protegido
	value    Choice
	observed []byte

	protected, cleanupPending, cleanupBusy, privateSession bool
}

// Open adopta una sola vez el documento antiguo del Hub y lee el compartido.
func Open(files module.Files, engine Consents, dataDir string) *State {
	s := &State{files: files, engine: engine}
	if root, err := engine.Root(); err == nil && adopt(files, dataDir, root) == nil {
		s.root = root
	}
	s.reload()
	return s
}

func adopt(files module.Files, data, shared string) error {
	if filepath.Clean(data) == filepath.Clean(shared) {
		return nil
	}
	exists := func(path string) (bool, error) {
		_, err := os.Stat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return err == nil, err
	}
	marker, destination := filepath.Join(data, "privacy.json.adopted"), filepath.Join(shared, File)
	if done, err := exists(marker); done || err != nil {
		return err
	}
	legacy, err := files.ReadOptional(filepath.Join(data, File), fileLimit)
	if err == nil && legacy == nil {
		return nil
	}
	present, existsErr := exists(destination)
	if existsErr != nil {
		return existsErr
	}
	// Se marca antes de publicar: una revocación nunca resucita un sí antiguo.
	if err := files.Save(marker, []byte("adoption attempted\n"), nil, module.SaveOptions{Limit: fileLimit}); err != nil {
		if done, _ := exists(marker); done {
			return nil
		}
		return err
	}
	var choice Choice
	if present || legacy == nil || module.Decode(legacy, &choice) != nil {
		return nil
	}
	if err := files.Save(destination, legacy, nil, module.SaveOptions{Limit: fileLimit}); err != nil {
		if done, _ := exists(destination); !done {
			return err
		}
	}
	return nil
}

// grants: el documento concede algo, aunque sea sin decisión explícita.
func grants(data []byte) bool {
	var raw Choice
	return data != nil && module.Decode(data, &raw) == nil && (raw.Crashes || raw.Usage)
}

func private(value Choice) Choice {
	value.Crashes, value.Usage = false, false
	return value
}

func (s *State) protect() {
	*s = State{files: s.files, engine: s.engine, root: s.root, protected: true}
}

func (s *State) reload() {
	if s.root == "" {
		s.protect()
		return
	}
	data, err := s.files.ReadOptional(filepath.Join(s.root, File), fileLimit)
	if err != nil {
		s.protect()
		return
	}
	value, err := s.engine.Load(s.root)
	if err != nil {
		s.protect()
		return
	}
	if value.Crashes || value.Usage || grants(data) {
		s.privateSession = false
	}
	s.value = value
	if s.privateSession {
		s.value = private(value)
	}
	s.observed, s.protected = data, false
	cleanup := s.engine.DiscardDisabled(s.root, value)
	s.cleanupBusy, s.cleanupPending = errors.Is(cleanup, module.ErrFileBusy), cleanup != nil
}

// EnterPrivate deja pasar esta sesión sin guardar y sin permisos.
func (s *State) EnterPrivate() error {
	s.reload()
	if s.protected || s.value.Crashes || s.value.Usage || grants(s.observed) {
		return module.ErrDenied
	}
	s.value, s.privateSession = private(s.value), true
	return nil
}

// PrivateActive dice si esta sesión va sin permisos ni guardado.
func (s *State) PrivateActive() bool { return s.privateSession }

// View es la vista actual.
func (s *State) View() View {
	return View{
		Crashes: !s.privateSession && s.value.Crashes, Usage: !s.privateSession && s.value.Usage,
		CrashesDecided: s.privateSession || s.value.CrashesDecided, UsageDecided: s.privateSession || s.value.UsageDecided,
		Revision: fmt.Sprintf("%x", sha256.Sum256(s.observed)), Protected: s.protected,
		CleanupPending: s.cleanupPending, CleanupBusy: s.cleanupBusy, ReportingConfigured: s.engine.Configured(),
	}
}

// Refresh relee del disco.
func (s *State) Refresh() View {
	s.reload()
	return s.View()
}

// Consent implementa onboarding.Privacy.
func (s *State) Consent() onboarding.Consent {
	v := s.View()
	return onboarding.Consent{CrashesDecided: v.CrashesDecided, UsageDecided: v.UsageDecided,
		Protected: v.Protected, CleanupPending: v.CleanupPending, CleanupBusy: v.CleanupBusy}
}

// Current acompaña a privacyConflict y privacyCleanup.
type Current struct {
	Current View `json:"current"`
}

func (s *State) failWith(kind string) *module.Error {
	return &module.Error{Kind: kind, Data: Current{s.View()}}
}

// Patch es {"field":"crashes"|"usage","value":bool}.
type Patch struct {
	Field string `json:"field"`
	Value bool   `json:"value"`
}

// Update guarda una decisión sobre la revisión que vio la interfaz.
func (s *State) Update(patch Patch, revision string) (View, error) {
	if s.protected {
		return View{}, module.ErrProtected
	}
	if revision != s.View().Revision {
		s.reload()
		return View{}, s.failWith("privacyConflict")
	}
	next := s.value
	switch patch.Field {
	case "crashes":
		next.Crashes, next.CrashesDecided = patch.Value, true
	case "usage":
		next.Usage, next.UsageDecided = patch.Value, true
	}
	var saved []byte
	value, err := s.engine.Save(s.root, next, func(value Choice) error {
		data, err := jsonx.Marshal(value)
		if err != nil {
			return err
		}
		if err := s.files.Save(filepath.Join(s.root, File), data, s.observed, module.SaveOptions{Limit: fileLimit}); err != nil {
			return errors.New("privacy write failed")
		}
		saved = data
		return nil
	})
	switch {
	case err == nil:
		s.privateSession, s.value, s.observed = false, value, saved
		s.cleanupPending, s.cleanupBusy = false, false
		return s.View(), nil
	case errors.Is(err, module.ErrFileBusy):
		return View{}, module.ErrBusy
	case saved != nil:
		// La decisión quedó escrita; solo falta la limpieza.
		var stored Choice
		if module.Decode(saved, &stored) != nil {
			return View{}, module.ErrIO
		}
		s.privateSession, s.value, s.observed = false, stored, saved
		s.cleanupPending, s.cleanupBusy = true, false
		return View{}, s.failWith("privacyCleanup")
	}
	before := s.observed
	s.reload()
	switch {
	case s.protected:
		return View{}, module.ErrProtected
	case !slices.Equal(s.observed, before):
		return View{}, s.failWith("privacyConflict")
	}
	return View{}, module.ErrIO
}

// Recorder anota el resultado de cada escritura (onboarding.PrivateExit).
type Recorder interface{ Record(err error) }

// Value envuelve las respuestas.
type Value struct {
	Value any `json:"value"`
}

// UpdateParams son los parámetros de privacy.update.
type UpdateParams struct {
	Patch        Patch  `json:"patch"`
	BaseRevision string `json:"baseRevision"`
}

// MailParams son los parámetros de mail.set.
type MailParams struct {
	Consent bool   `json:"consent"`
	Source  string `json:"source"`
}

// Mail es MailView.
type Mail struct {
	Consent bool `json:"consent"`
}

// Module atiende privacy.* y mail.*.
type Module struct {
	State    *State
	Recorder Recorder // puede ser nil
}

func (Module) Methods() []string {
	return []string{"privacy.policy", "privacy.get", "privacy.update", "mail.get", "mail.set"}
}
func (Module) Topics() []string { return nil }

func (m Module) Request(_ module.Host, _ uint32, method string, params json.RawMessage) (any, error) {
	noted := func(payload any, err error) (any, error) {
		var failure *module.Error
		if errors.As(err, &failure) {
			return nil, failure.In("privacy")
		}
		return payload, err
	}
	switch method {
	case "privacy.update":
		var p UpdateParams
		if err := module.Decode(params, &p, "method"); err != nil {
			return nil, err
		}
		if p.Patch.Field != "crashes" && p.Patch.Field != "usage" {
			return nil, errors.New("hub: invalid privacy patch")
		}
		view, err := m.State.Update(p.Patch, p.BaseRevision)
		if m.Recorder != nil {
			m.Recorder.Record(err)
		}
		return noted(Value{view}, err)
	case "mail.set":
		var p MailParams
		if err := module.Decode(params, &p, "method"); err != nil {
			return nil, err
		}
		if p.Source != string(ipc.MailSourceOnboarding) && p.Source != string(ipc.MailSourceSettings) {
			return nil, errors.New("hub: invalid mail source")
		}
		return mail(ipc.ServicesCommand{Command: ipc.ServicesCommandMailConsentSet, Consent: p.Consent, Source: ipc.MailSource(p.Source)}), nil
	}
	if err := module.Decode(params, &struct{}{}, "method"); err != nil {
		return nil, err
	}
	switch method {
	case "privacy.get":
		return Value{m.State.Refresh()}, nil
	case "mail.get":
		return mail(ipc.ServicesCommand{Command: ipc.ServicesCommandMailConsentGet}), nil
	}
	return noted(nil, module.ErrUnsupported)
}

func mail(command ipc.ServicesCommand) *module.Remote {
	return &module.Remote{Command: command, Done: func(_ module.Host, reply any, err error) (any, error) {
		if err != nil {
			return nil, err
		}
		r, ok := reply.(ipc.ServicesReply)
		if !ok || r.Result != ipc.ServicesReplyMailConsent {
			return nil, module.ErrDenied
		}
		return Value{Mail{r.Consent}}, nil
	}}
}
