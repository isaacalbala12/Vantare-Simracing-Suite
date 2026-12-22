package launcher

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc/files"
	engine "vantare/core/internal/launcher"
)

const (
	nameMax        = 256
	descriptionMax = 8192
	notesMax       = 32768
	hotkeyMax      = 64
	stepsMax       = engine.StepLimit
	retriesMax     = 3
)

// stepKey es una capacidad de lectura opaca: 64 hexadecimales en minúscula.
type stepKey string

func (k *stepKey) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	if len(text) != 64 || strings.Trim(text, "0123456789abcdef") != "" {
		return fmt.Errorf("launcher: invalid step key")
	}
	*k = stepKey(text)
	return nil
}

// closeChoice es engine.Close tal como lo ve el editor ("closeStarted").
type closeChoice string

const closeStartedChoice closeChoice = "closeStarted"

func (c *closeChoice) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	if value := closeChoice(text); value == "ask" || value == "leave" || value == closeStartedChoice {
		*c = value
		return nil
	}
	return fmt.Errorf("launcher: unknown close %q", text)
}

func toChoice(c engine.Close) closeChoice {
	if c == engine.CloseStarted {
		return closeStartedChoice
	}
	return closeChoice(c)
}

func (c closeChoice) engine() engine.Close {
	if c == closeStartedChoice {
		return engine.CloseStarted
	}
	return engine.Close(c)
}

// Step es un paso sin argumentos: solo si los tiene propios.
type Step struct {
	Key                *stepKey `json:"key" strict:"required"`
	AppID              string   `json:"appId"`
	DelaySeconds       uint32   `json:"delaySeconds"`
	HasCustomArguments bool     `json:"hasCustomArguments"`
}

// Policy es la política completa en el editor.
type Policy struct {
	AlreadyRunning engine.Running `json:"alreadyRunning"`
	Failure        engine.Failure `json:"failure"`
	Cancel         closeChoice    `json:"cancel"`
	Exit           closeChoice    `json:"exit"`
	Retry          engine.Retry   `json:"retry"`
	Retries        uint8          `json:"retries"`
	FirstStepDelay uint32         `json:"firstStepDelay"`
}

// Draft es el borrador de un perfil.
type Draft struct {
	ID          *string `json:"id"`
	Name        string  `json:"name"`
	Favorite    bool    `json:"favorite"`
	Description string  `json:"description"`
	Notes       string  `json:"notes"`
	Advanced    bool    `json:"advanced"`
	Hotkey      string  `json:"hotkey"`
	Startup     bool    `json:"startup"`
	Steps       []Step  `json:"steps"`
	Policy      Policy  `json:"policy"`
}

type editorView struct {
	Revision string `json:"revision"`
	Draft    Draft  `json:"draft"`
}

type prepared struct {
	BaseRevision string `json:"baseRevision"`
	Draft        Draft  `json:"draft"`
}

func draftOf(p *engine.Profile) Draft {
	policy := p.EffectivePolicy()
	id := p.ID
	steps := make([]Step, len(p.Steps))
	for i, s := range p.Steps {
		steps[i] = Step{AppID: s.AppID, DelaySeconds: s.DelaySeconds, HasCustomArguments: s.ArgsOverride != nil}
	}
	return Draft{
		ID: &id, Name: p.Name, Favorite: p.Favorite, Description: p.Description, Notes: p.Notes, Advanced: p.Advanced,
		Hotkey: p.Hotkey, Startup: p.LaunchOnWindowsStartup, Steps: steps,
		Policy: Policy{policy.AlreadyRunning, policy.Failure, toChoice(policy.Cancel), toChoice(policy.Exit),
			policy.Retry, policy.MaxRetries, policy.FirstStepDelay},
	}
}

func newDraft() Draft {
	profile := engine.NewProfile("", "Nuevo perfil")
	profile.SetPolicy(engine.DefaultPolicy())
	draft := draftOf(&profile)
	draft.ID = nil
	return draft
}

// stepKeys liga cada paso guardado a la lectura, el perfil y la revisión que lo
// enseñaron: así los argumentos propios sobreviven sin salir del equipo.
type stepKeys struct {
	revision string
	profile  *string
	indices  map[stepKey]int
	prepared *engine.Profile
}

func issue(revision string, draft *Draft) (stepKeys, error) {
	keys := stepKeys{revision: revision, profile: draft.ID, indices: map[stepKey]int{}}
	for i := range draft.Steps {
		random, err := randomID()
		if err != nil {
			return stepKeys{}, err
		}
		key := stepKey(random)
		keys.indices[key], draft.Steps[i].Key = i, &key
	}
	return keys, nil
}

func sameID(a, b *string) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func (k *stepKeys) matches(profile *string, revision string) bool {
	return sameID(k.profile, profile) && k.revision == revision
}

func newProfileID() (string, error) {
	random, err := randomID()
	return "profile-" + random, err
}

// read abre un perfil (id nil: uno nuevo con ID reservado). Cualquier lectura,
// también fallida, retira las capacidades anteriores.
func (k *stepKeys) read(path string, id *string) (editorView, error) {
	*k = stepKeys{}
	data, document, err := Open(path)
	if err != nil {
		return editorView{}, err
	}
	if data == nil {
		return editorView{}, module.ErrProtected
	}
	var draft Draft
	if id == nil {
		fresh, err := newProfileID()
		if err != nil {
			return editorView{}, err
		}
		draft = newDraft()
		draft.ID = &fresh
	} else {
		profile, err := findProfile(&document, *id)
		if err != nil {
			return editorView{}, err
		}
		draft = draftOf(&profile)
	}
	view := editorView{Revision(data), draft}
	next, err := issue(view.Revision, &view.Draft)
	if err != nil {
		return editorView{}, err
	}
	if err := fits("launcher.profile.get", valueOf[editorView]{view}); err != nil {
		return editorView{}, err
	}
	*k = next
	return view, nil
}

// duplicateBytes: la copia preparada va atada al documento observado entero.
func duplicateBytes(path, revision string) ([]byte, error) {
	if !localOrRelative(path) {
		return nil, module.ErrDenied
	}
	data, err := files.ReadOptional(path, files.MaxDocument)
	switch {
	case err != nil:
		return nil, module.ErrIO
	case Revision(data) != revision:
		return nil, module.ErrRejected
	case data == nil:
		return nil, module.ErrProtected
	}
	return data, nil
}

// prepare reserva la copia en memoria; nunca escribe.
func (k *stepKeys) prepare(path, id, revision string) (prepared, error) {
	*k = stepKeys{}
	data, err := duplicateBytes(path, revision)
	if err != nil {
		return prepared{}, err
	}
	document, err := engine.DocumentFromBytes(data)
	if err != nil {
		return prepared{}, module.ErrProtected
	}
	source, err := findProfile(&document, id)
	if err != nil {
		return prepared{}, err
	}
	if len(document.Profiles) >= profileLimit || len(source.Name)+len(copySuffix) > nameMax {
		return prepared{}, module.ErrDenied
	}
	target, err := newProfileID()
	if err != nil {
		return prepared{}, err
	}
	if slices.ContainsFunc(document.Profiles, func(p engine.Profile) bool { return p.ID == target }) {
		return prepared{}, module.ErrRejected
	}
	copied := source.Duplicate(target)
	value := prepared{revision, draftOf(&copied)}
	next, err := issue(revision, &value.Draft)
	if err != nil {
		return prepared{}, err
	}
	if err := checkPrepared(value); err != nil {
		return prepared{}, err
	}
	next.prepared = &copied
	*k = next
	return value, nil
}

func checkPrepared(value prepared) error {
	d := &value.Draft
	if d.ID == nil || *d.ID == "" || len(d.Description) > descriptionMax || len(d.Notes) > notesMax ||
		strings.ContainsRune(d.Description, 0) || strings.ContainsRune(d.Notes, 0) {
		return module.ErrProtected
	}
	seen := map[stepKey]bool{}
	for _, step := range d.Steps {
		if step.Key == nil || seen[*step.Key] {
			return module.ErrProtected
		}
		seen[*step.Key] = true
	}
	return fits("launcher.profile.prepareDuplicate", valueOf[prepared]{value})
}

// preserve recupera los argumentos propios de los pasos que la lectura enseñó.
// El llamante ya comprobó que keys es de este perfil y revisión.
func preserve(profile *engine.Profile, draft *Draft, keys *stepKeys) ([]engine.Step, error) {
	seen := map[stepKey]bool{}
	steps := []engine.Step{}
	for _, step := range draft.Steps {
		out := engine.Step{AppID: step.AppID, DelaySeconds: step.DelaySeconds}
		if key := step.Key; key != nil {
			if seen[*key] || keys == nil || !sameID(keys.profile, draft.ID) {
				return nil, module.ErrDenied
			}
			seen[*key] = true
			index, ok := keys.indices[*key]
			if !ok {
				return nil, module.ErrDenied
			}
			if index < len(profile.Steps) && profile.Steps[index].AppID == step.AppID {
				out.ArgsOverride = profile.Steps[index].ArgsOverride
			}
		}
		steps = append(steps, out)
	}
	return steps, nil
}

func apply(document *engine.Document, draft *Draft, found *engine.Discovery, reserved string, keys *stepKeys) error {
	if len(draft.Name) > nameMax || len(draft.Description) > descriptionMax || len(draft.Notes) > notesMax ||
		len(draft.Hotkey) > hotkeyMax || len(draft.Steps) > stepsMax || draft.Policy.Retries > retriesMax || draft.ID == nil {
		return module.ErrDenied
	}
	id := *draft.ID
	i := slices.IndexFunc(document.Profiles, func(p engine.Profile) bool { return p.ID == id })
	var profile engine.Profile
	switch {
	case i >= 0:
		profile = document.Profiles[i]
	case reserved != id || id == "":
		return module.ErrDenied
	case keys != nil && keys.prepared != nil && keys.prepared.ID == id:
		profile = *keys.prepared
	default:
		profile = engine.NewProfile(id, draft.Name)
	}
	steps, err := preserve(&profile, draft, keys)
	if err != nil {
		return err
	}
	profile.Name, profile.Favorite, profile.Description = draft.Name, draft.Favorite, draft.Description
	profile.Notes, profile.Advanced, profile.Hotkey = draft.Notes, draft.Advanced, draft.Hotkey
	profile.LaunchOnWindowsStartup, profile.Steps = draft.Startup, steps
	p := draft.Policy
	profile.SetPolicy(engine.Policy{AlreadyRunning: p.AlreadyRunning, Failure: p.Failure, Cancel: p.Cancel.engine(),
		Exit: p.Exit.engine(), Retry: p.Retry, MaxRetries: p.Retries, FirstStepDelay: p.FirstStepDelay})
	if err := profile.ValidateEditor(found); err != nil {
		return module.ErrDenied
	}
	return saveProfile(document, profile)
}

// save guarda el borrador sobre la revisión leída. keys nil solo en pruebas.
func save(path string, draft *Draft, revision string, found *engine.Discovery, reserved string, keys *stepKeys) error {
	duplicating := keys != nil && keys.prepared != nil
	var data []byte
	var err error
	if duplicating {
		data, err = duplicateBytes(path, revision)
	} else if data, _, err = Open(path); err == nil && data == nil {
		err = module.ErrProtected
	}
	if err != nil {
		return err
	}
	if Revision(data) != revision {
		return errConflict
	}
	if keys != nil && !keys.matches(draft.ID, revision) {
		return module.ErrDenied
	}
	s, err := store(path, data)
	if err != nil {
		return err
	}
	document := s.Document
	if err := apply(&document, draft, found, reserved, keys); err != nil {
		return err
	}
	conflict := errConflict
	if duplicating {
		conflict = module.ErrRejected
	}
	return replace(s, document, conflict)
}
