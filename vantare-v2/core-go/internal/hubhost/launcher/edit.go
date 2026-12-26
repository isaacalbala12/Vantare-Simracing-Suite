package launcher

import (
	"bytes"
	"encoding/json"
	"slices"
	"time"

	"vantare/core/internal/hubhost"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/shortcuts"
	"vantare/core/internal/jsonx"
	engine "vantare/core/internal/launcher"
)

const copySuffix = " (copia)"

var firstStepDelays = []uint32{0, 5, 10, 20, 30, 60}

// sortImported ordena las claves de lo archivado de Wails antes de reescribirlo.
func sortImported(document *engine.Document) error {
	if document.WailsImport == nil {
		return nil
	}
	for key, raw := range document.WailsImport.Launcher {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		var value any
		if err := decoder.Decode(&value); err != nil {
			return module.ErrProtected
		}
		sorted, err := jsonx.Marshal(value)
		if err != nil {
			return module.ErrProtected
		}
		document.WailsImport.Launcher[key] = sorted
	}
	return nil
}

// store prepara la escritura sobre los bytes ya observados.
func store(path string, data []byte) (*engine.Store, error) {
	s, err := engine.StoreFromObserved(path, data)
	if err != nil {
		return nil, module.ErrProtected
	}
	return s, nil
}

// before es weigh del documento antes de tocarlo: los cambios pueden compartir
// memoria con el de s.
func replace(s *engine.Store, document engine.Document, before int, conflict *module.Error) error {
	if err := sortImported(&document); err != nil {
		return err
	}
	// No se guarda lo que luego no se podría enseñar entero. Lo que ya se pasó
	// puede editarse mientras no crezca.
	if size := weigh(&document); size > hubhost.Limit-viewOverhead && size > before {
		return module.ErrProtected
	}
	return saveError(s.Replace(document), conflict)
}

// edit aplica change al documento en la revisión revision.
func edit(path, revision string, change func(*engine.Document) error) error {
	data, _, err := Open(path)
	switch {
	case err != nil:
		return err
	case data == nil:
		return module.ErrProtected
	case Revision(data) != revision:
		return errConflict
	}
	s, err := store(path, data)
	if err != nil {
		return err
	}
	before := weigh(&s.Document)
	document := s.Document
	if err := change(&document); err != nil {
		return err
	}
	return replace(s, document, before, errConflict)
}

func validID(id string) bool {
	return id != "" && len(id) <= idLimit && !bytes.ContainsRune([]byte(id), 0)
}

func findProfile(document *engine.Document, id string) (engine.Profile, error) {
	if validID(id) {
		for _, p := range document.Profiles {
			if p.ID == id {
				return p, nil
			}
		}
	}
	return engine.Profile{}, module.ErrDenied
}

func saveProfile(document *engine.Document, profile engine.Profile) error {
	if err := document.SaveProfile(profile); err != nil {
		return module.ErrDenied
	}
	return nil
}

// action es una edición de perfil: no se admite con una cadena en marcha.
func action(path, revision string, now time.Time, change func(*engine.Document) error) error {
	if status := shortcuts.ReadStatus(path, now); status != nil && status.Running {
		return module.ErrBusy
	}
	return edit(path, revision, change)
}

func duplicate(document *engine.Document, id string) error {
	source, err := findProfile(document, id)
	if err != nil {
		return err
	}
	if len(document.Profiles) >= profileLimit || len(source.Name)+len(copySuffix) > nameMax {
		return module.ErrDenied
	}
	random, err := randomID()
	if err != nil {
		return err
	}
	return saveProfile(document, source.Duplicate("profile-"+random))
}

// Option es un ajuste rápido: {"option":…,"value":…}.
type Option struct {
	Option string          `json:"option"`
	Value  json.RawMessage `json:"value"`
}

// UnmarshalJSON exige una opción conocida con un valor de su tipo.
func (o *Option) UnmarshalJSON(data []byte) error {
	type plain Option
	var value plain
	if err := module.Decode(data, &value); err != nil {
		return err
	}
	*o = Option(value)
	_, err := o.change()
	return err
}

func optionValue[T any](raw json.RawMessage, apply func(T)) (func(*engine.Profile, *engine.Policy) error, error) {
	var value T
	if err := module.Decode(raw, &value); err != nil {
		return nil, err
	}
	return func(*engine.Profile, *engine.Policy) error { apply(value); return nil }, nil
}

// change traduce la opción a una modificación del perfil y su política.
func (o Option) change() (func(*engine.Profile, *engine.Policy) error, error) {
	var profile *engine.Profile
	var policy *engine.Policy
	var apply func(*engine.Profile, *engine.Policy) error
	var err error
	switch o.Option {
	case "alreadyRunning":
		apply, err = optionValue(o.Value, func(v engine.Running) { policy.AlreadyRunning = v })
	case "firstStepDelay":
		var value uint32
		err = module.Decode(o.Value, &value)
		apply = func(_ *engine.Profile, p *engine.Policy) error {
			if value != p.FirstStepDelay && !slices.Contains(firstStepDelays, value) {
				return module.ErrDenied
			}
			p.FirstStepDelay = value
			return nil
		}
	case "retries":
		var value uint8
		err = module.Decode(o.Value, &value)
		apply = func(_ *engine.Profile, p *engine.Policy) error {
			if value > retriesMax {
				return module.ErrDenied
			}
			p.MaxRetries = value
			return nil
		}
	case "failure":
		apply, err = optionValue(o.Value, func(v engine.Failure) { policy.Failure = v })
	case "startup":
		apply, err = optionValue(o.Value, func(v bool) { profile.LaunchOnWindowsStartup = v })
	case "closeOnExit":
		apply, err = optionValue(o.Value, func(v bool) {
			policy.Exit = engine.CloseLeave
			if v {
				policy.Exit = engine.CloseStarted
			}
		})
	default:
		err = module.ErrRejected
	}
	if err != nil {
		return nil, err
	}
	return func(p *engine.Profile, q *engine.Policy) error {
		profile, policy = p, q
		return apply(p, q)
	}, nil
}

func setOption(document *engine.Document, id string, option Option) error {
	saved, err := findProfile(document, id)
	if err != nil {
		return err
	}
	change, err := option.change()
	if err != nil {
		return module.ErrDenied
	}
	policy := saved.EffectivePolicy()
	if err := change(&saved, &policy); err != nil {
		return err
	}
	saved.SetPolicy(policy)
	return saveProfile(document, saved)
}
