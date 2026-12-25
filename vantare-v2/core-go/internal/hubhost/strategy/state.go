package strategy

import (
	"bytes"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/services"

	"vantare/core/internal/hubhost/module"
	core "vantare/core/internal/strategy"
)

const (
	primaryName  = "strategy-v2.json"
	idLimit      = 256
	textLimit    = 512
	eventLimit   = 32
	variantLimit = 16
	legacyLimit  = 64 << 20 // el del repositorio antiguo
)

var saveOptions = module.SaveOptions{Limit: core.MaxBytes}

// state es el documento de la sesión y su borrador.
type state struct {
	files module.Files
	root  string
	// path es donde vive el documento: el primario hasta que se abre o se guarda
	// en otro.
	path       string
	ticket     *ticket
	generation *string
	person     string
	opened     bool
	doc        *core.Document
	// hasInputs y accepted se calculan una vez por documento, en setDoc.
	hasInputs []bool
	accepted  inspection
	observed  []byte // bytes leídos o escritos por última vez; nil: no hay archivo
	status    docState
	revision  string
	calc      calculation
	draft     draftTrack
	sent      *unseen // compartido con las copias
}

func newState(files module.Files, root string) *state {
	s := &state{files: files, root: root, status: stateEmpty, revision: hash(nil), sent: &unseen{}}
	s.path = s.primary()
	s.calc.view.State = planUncalculated
	return s
}

func (s *state) primary() string { return filepath.Join(s.root, primaryName) }

// observe sigue la cuenta y el acceso; dice si se puede servir. Perder el acceso
// o no saber quién es solo suspende: solo otra persona descarta el borrador y el
// cálculo. La generación cambia en cada arranque del núcleo; person, no.
func (s *state) observe(generation *string, person string, allowed bool) bool {
	if !allowed || generation == nil && s.generation != nil {
		s.ticket = nil
		return false
	}
	if !sameText(s.generation, generation) {
		if person == "" || person != s.person {
			s.retire()
		}
		s.ticket = nil
		s.generation = nil
		if generation != nil {
			copied := *generation
			s.generation = &copied
		}
	}
	s.dropForeignReserve(person)
	s.person = person
	return true
}

func sameText(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// retire suelta el borrador y cancela el cálculo.
func (s *state) retire() {
	s.calc.invalidate(false)
	s.ticket = nil
	s.path = s.primary()
	s.setDoc(nil)
	s.observed = nil
	s.opened = false
	s.status = stateEmpty
	s.revision = hash(nil)
	// Soltar no es descartar: el borrador aparte se queda.
	s.draft = draftTrack{writer: s.draft.writer}
}

func (s *state) open() (view, error) {
	path := s.path
	if err := s.requireClean(); err != nil {
		return view{}, err
	}
	if s.restore() {
		return s.view(), nil
	}
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) && sameFile(path, s.primary()) {
		current := newState(s.files, s.root)
		if err := current.importLegacy(); err != nil {
			return view{}, err
		}
		s.replaceDocument(current)
	} else {
		s.calc.invalidate(false)
		s.opened = true
		if err := s.readCurrent(); err != nil {
			return view{}, err
		}
	}
	return s.view(), nil
}

// importLegacy crea el primario con el último borrador del repositorio antiguo,
// que solo se lee. Uno dañado o fuera de límites no deja Estrategia sin abrir: se aparta una copia;
// uno que no se puede leer ahora sí falla, para volver a intentarlo.
func (s *state) importLegacy() error {
	data, err := core.ImportLastDraft(s.root)
	var unreadable *fs.PathError
	switch {
	case errors.As(err, &unreadable):
		return errImportFailed
	case err != nil:
		s.setAside(err)
		return nil
	case data == nil:
		return nil
	}
	doc, err := core.ParseDocument(data)
	if err != nil {
		s.setAside(err)
		return nil
	}
	if err := validateProjection(&doc, errInvalidText); err != nil {
		s.setAside(err)
		return nil
	}
	switch err := s.files.Save(s.primary(), data, nil, saveOptions); {
	case err == nil:
		s.revision = hash(data)
		s.setDoc(&doc)
		s.observed = data
		s.status = stateImportedLegacy
		return nil
	case errors.Is(err, module.ErrFileConflict):
		return s.readCurrent()
	default:
		return writeError(err)
	}
}

// setAside copia el repositorio antiguo que no sirve, con su motivo, y deja
// Estrategia vacía y avisando. El original no se toca. Sin copia no hay aviso,
// porque el aviso dice que la hay.
func (s *state) setAside(cause error) {
	log.Printf("vantare: repositorio antiguo de estrategia apartado: %v", cause)
	data, err := s.files.ReadOptional(filepath.Join(s.root, "strategy-repository.json"), legacyLimit)
	if err != nil || data == nil {
		return
	}
	archive, kept := s.keepCopy(data, legacyLimit)
	if !kept {
		return
	}
	reason := archive + ".motivo.txt"
	if err := s.files.Save(reason, []byte(cause.Error()+"\n"), nil, saveOptions); err != nil &&
		!errors.Is(err, module.ErrFileConflict) {
		log.Printf("vantare: no se pudo anotar el motivo: %v", err)
	}
	s.status = stateRecovered
}

func (s *state) readCurrent() error {
	if !sameFile(s.path, s.primary()) {
		return s.readCustom()
	}
	revision := hash(nil)
	var doc *core.Document
	var rejected error
	unsupported := false
	observed, warning := s.files.Open(s.path, core.MaxBytes, func(data []byte) error {
		revision = hash(data)
		parsed, err := parsePrimary(data)
		if err != nil {
			unsupported = errors.Is(err, module.ErrFileUnsupported)
			return err
		}
		if err := validateProjection(&parsed, module.ErrProtected); err != nil {
			rejected, unsupported = err, true
			return module.ErrFileUnsupported
		}
		doc = &parsed
		return nil
	})
	// Un original que no es nuestro nunca queda observado: así no se sobrescribe.
	if unsupported {
		observed = nil
	}
	s.revision = revision
	switch {
	case doc != nil:
		s.status = documentState(doc)
	case unsupported:
		s.status = stateProtected
	case warning != "" && observed != nil:
		s.status = stateRecovered
	case warning != "":
		s.status = stateProtected
	default:
		s.status = stateEmpty
	}
	s.setDoc(doc)
	s.observed = observed
	return rejected
}

func (s *state) viewOpened() (view, error) {
	if err := s.requireOpen(); err != nil {
		return view{}, err
	}
	return s.view(), nil
}

func (s *state) view() view {
	var root any
	if s.doc != nil {
		root = s.doc.Value()
	}
	events := list[eventSummary]{}
	for i, event := range arr(get(root, "events")) {
		hasInputs, mark := false, markNone
		if i < len(s.hasInputs) {
			hasInputs = s.hasInputs[i]
		}
		if i < len(s.accepted.marks) {
			mark = s.accepted.marks[i]
		}
		if summary, ok := projectEvent(event, hasInputs, mark); ok {
			events = append(events, summary)
		}
	}
	var activeEvent, activeStrategy *string
	if id, ok := get(root, "activeEventId").(string); ok {
		if i := slices.IndexFunc(events, func(e eventSummary) bool { return e.ID == id }); i >= 0 {
			activeEvent = &id
			source := find(arr(get(root, "events")), id)
			if variantID, ok := get(source, "activeStrategyId").(string); ok &&
				slices.ContainsFunc(events[i].Strategies, func(v variant) bool { return v.ID == variantID }) {
				activeStrategy = &variantID
			}
		}
	}
	var file *fileName
	if s.opened {
		file = fileOf(s.path)
	}
	return view{
		Revision: s.revision, State: s.status, Events: events,
		ActiveEventID: activeEvent, ActiveStrategyID: activeStrategy,
		Dirty: s.dirty(), Plan: s.planView(), Comparison: s.calc.comparison, File: file,
		Form: s.form(activeEvent, activeStrategy),
	}
}

// planView es el plan del cálculo (la propuesta) con el aceptado al lado, nunca
// mezclados.
func (s *state) planView() planView {
	plan := s.calc.view
	if active := s.accepted.active; s.doc != nil && active != nil {
		var proposal *calculationView
		if plan.State == planCalculated || plan.State == planPartial || plan.State == planEdited {
			proposal = plan.Result
		}
		accepted := active.view(isSaved(s.doc, s.observed, active), proposal)
		plan.Accepted = &accepted
	}
	return plan
}

// form son las entradas de la variante activa, del documento o su borrador.
func (s *state) form(eventID, strategyID *string) *ComputeForm {
	if s.doc == nil || eventID == nil || strategyID == nil {
		return nil
	}
	event, variant, err := indices(s.doc, *eventID, *strategyID)
	if err != nil {
		return nil
	}
	manual := core.ReadManualEvent(s.doc, event, variant)
	return readForm(&manual)
}

func (s *state) selectStrategy(eventID, strategyID, revision string) (view, error) {
	if err := s.requireClean(); err != nil {
		return view{}, err
	}
	if err := s.requireEdit(revision); err != nil {
		return view{}, err
	}
	if s.doc == nil {
		return view{}, module.ErrRejected
	}
	event, variant, err := indices(s.doc, eventID, strategyID)
	if err != nil {
		return view{}, err
	}
	next := *s.doc
	if core.SelectEvent(&next, event, variant) != nil {
		return view{}, module.ErrRejected
	}
	if err := s.write(&next); err != nil {
		if errors.Is(err, module.ErrFileConflict) {
			s.calc.invalidate(false)
			if err := s.readCurrent(); err != nil {
				return view{}, err
			}
			return view{}, s.conflict()
		}
		return view{}, writeError(err)
	}
	if !bytes.Equal(s.doc.Bytes(), next.Bytes()) {
		s.calc.invalidate(false)
	}
	s.observed = next.Bytes()
	s.apply(&next)
	return s.view(), nil
}

// create añade un evento con su primera variante y piloto al borrador.
//
// Las comprobaciones van en este orden: sin guardar, protegido, sin abrir,
// revisión, `inputs` junto al ritmo o consumo sueltos, textos, entradas y, al
// final, el límite de eventos.
func (s *state) create(p *createParams, now time.Time) (view, error) {
	if err := s.requireClean(); err != nil {
		return view{}, err
	}
	if err := s.requireEdit(p.Revision); err != nil {
		return view{}, err
	}
	var manual core.ManualEvent
	var err error
	if p.Inputs != nil {
		if p.BasePaceSeconds != nil || p.FuelPerLapLiters != nil {
			return view{}, module.ErrRejected
		}
		if manual, err = manualWith(&p.Fields, p.Inputs, writableText); err != nil {
			return view{}, err
		}
	} else {
		if manual, err = manualFields(&p.Fields, writableText); err != nil {
			return view{}, err
		}
		pace, consumption := orEmpty(p.BasePaceSeconds), orEmpty(p.FuelPerLapLiters)
		if !writableText(pace) || !writableText(consumption) {
			return view{}, errInvalidText
		}
		manual.BasePaceSeconds, manual.FuelPerLapLiters = pace, consumption
	}
	var next core.Document
	if s.doc != nil {
		next = *s.doc
	} else if next, err = core.EmptyDocument(rfc3339(now)); err != nil {
		return view{}, module.ErrIO
	}
	event, err := manual.Append(&next)
	if err != nil {
		return view{}, module.ErrRejected
	}
	if p.Inputs != nil {
		// create no nombra el campo: no hay plan seleccionado donde ponerlo.
		if confirmInputs(&manual, &next, event, 0) != nil {
			return view{}, module.ErrRejected
		}
	}
	return s.setDraft(&next)
}

// confirm confirma los campos de una variante y, con `inputs`, sus 15 entradas,
// sin calcular.
func (s *state) confirm(p *confirmParams) (view, error) {
	if err := s.requireEdit(p.Revision); err != nil {
		return view{}, err
	}
	if s.doc == nil {
		return view{}, module.ErrRejected
	}
	event, variant, err := indices(s.doc, p.EventID, p.StrategyID)
	if err != nil {
		return view{}, err
	}
	if s.dirty() && !s.isActive(p.EventID, event, p.StrategyID) {
		return view{}, errDirty
	}
	next := *s.doc
	if p.Inputs != nil {
		manual, err := manualWith(&p.Fields, p.Inputs, writableText)
		if err != nil {
			return view{}, err
		}
		if err := confirmInputs(&manual, &next, event, variant); err != nil {
			return view{}, err
		}
	} else {
		manual, err := manualFields(&p.Fields, writableText)
		if err != nil {
			return view{}, err
		}
		if manual.Confirm(&next, event, variant) != nil {
			return view{}, errInvalidInput(invalidField(&manual, false))
		}
	}
	return s.setDraft(&next)
}

func (s *state) isActive(eventID string, event int, strategyID string) bool {
	root := s.doc.Value()
	return get(root, "activeEventId") == any(eventID) &&
		get(item(get(root, "events"), event), "activeStrategyId") == any(strategyID)
}

func (s *state) save(revision string) (view, error) {
	if err := s.requireEdit(revision); err != nil {
		return view{}, err
	}
	if s.dirty() {
		if err := s.write(s.doc); err != nil {
			if errors.Is(err, module.ErrFileConflict) {
				current := s.fresh()
				if err := current.readCurrent(); err != nil {
					return view{}, err
				}
				return view{}, current.conflict()
			}
			return view{}, writeError(err)
		}
		s.observed = s.doc.Bytes()
	}
	return s.view(), nil
}

func (s *state) discard(revision string) (view, error) {
	if err := s.requireRevision(revision); err != nil {
		return view{}, err
	}
	current := s.fresh()
	if err := current.readCurrent(); err != nil {
		return view{}, err
	}
	s.replaceDocument(current)
	return s.view(), nil
}

// replaceDocument adopta otro documento conservando la sesión.
func (s *state) replaceDocument(current *state) {
	s.calc.invalidate(false)
	current.calc, current.ticket, current.draft = s.calc, s.ticket, s.draft
	current.opened = true
	current.generation, current.person, current.sent = s.generation, s.person, s.sent
	*s = *current
}

func (s *state) dirty() bool {
	return s.doc != nil && (s.observed == nil || !bytes.Equal(s.observed, s.doc.Bytes()))
}

func (s *state) requireOpen() error {
	if !s.opened {
		return module.ErrDenied
	}
	return nil
}

func (s *state) requireClean() error {
	if s.dirty() {
		return errDirty
	}
	return nil
}

func (s *state) requireRevision(revision string) error {
	if err := s.requireOpen(); err != nil {
		return err
	}
	if !strict.LowerHex(revision, 64) {
		return module.ErrRejected
	}
	if revision != s.revision {
		return s.conflict()
	}
	return nil
}

func (s *state) requireEdit(revision string) error {
	if s.opened && s.status == stateProtected {
		return module.ErrProtected
	}
	return s.requireRevision(revision)
}

func (s *state) conflict() error {
	return &module.Error{Kind: "strategyConflict", Data: conflictData{s.view()}}
}

func (s *state) write(doc *core.Document) error {
	err := s.saveFile(s.path, doc.Bytes(), s.observed)
	if errors.Is(err, module.ErrFileConflict) {
		if own := s.ownWrite(s.path); own != nil {
			err = s.saveFile(s.path, doc.Bytes(), own)
		}
	}
	return err
}

func (s *state) setDraft(doc *core.Document) (view, error) {
	if err := validateProjection(doc, errInvalidText); err != nil {
		return view{}, err
	}
	if s.doc == nil || !bytes.Equal(s.doc.Bytes(), doc.Bytes()) {
		s.calc.invalidate(true)
	}
	s.apply(doc)
	return s.view(), nil
}

func (s *state) apply(doc *core.Document) {
	s.revision = hash(doc.Bytes())
	s.status = documentState(doc)
	s.setDoc(doc)
}

// setDoc es el único sitio donde cambia el documento: lo derivado lo sigue.
func (s *state) setDoc(doc *core.Document) {
	s.hasInputs, s.accepted, s.doc = nil, inspection{}, doc
	if doc == nil {
		return
	}
	for _, event := range arr(get(doc.Value(), "events")) {
		s.hasInputs = append(s.hasInputs, slices.ContainsFunc(arr(get(event, "strategies")), func(v any) bool {
			return validInputs(get(v, "overrides", "nativeScalarInput"))
		}))
	}
	s.accepted = inspect(doc)
}

// confirmInputs confirma campos y entradas con las comprobaciones del cálculo,
// sin calcular.
func confirmInputs(manual *core.ManualEvent, next *core.Document, event, variant int) error {
	input, err := manual.Prepare(next, event, variant)
	if err == nil {
		_, err = core.PrepareManual(input)
	}
	if err != nil {
		return errInvalidInput(invalidField(manual, true))
	}
	return nil
}

func activeIndices(doc *core.Document) (int, int, bool) {
	root := doc.Value()
	events := arr(get(root, "events"))
	active, ok := get(root, "activeEventId").(string)
	event := slices.IndexFunc(events, func(e any) bool { return ok && get(e, "id") == any(active) })
	if event < 0 {
		return 0, 0, false
	}
	strategy, ok := get(events[event], "activeStrategyId").(string)
	variant := slices.IndexFunc(arr(get(events[event], "strategies")), func(v any) bool {
		return ok && get(v, "id") == any(strategy)
	})
	return event, variant, variant >= 0
}

func indices(doc *core.Document, eventID, strategyID string) (int, int, error) {
	if !validID(eventID) || !validID(strategyID) {
		return 0, 0, module.ErrRejected
	}
	events := arr(get(doc.Value(), "events"))
	event := slices.IndexFunc(events, func(e any) bool { return get(e, "id") == any(eventID) })
	if event < 0 {
		return 0, 0, module.ErrRejected
	}
	variant := slices.IndexFunc(arr(get(events[event], "strategies")), func(v any) bool {
		return get(v, "id") == any(strategyID)
	})
	if variant < 0 {
		return 0, 0, module.ErrRejected
	}
	return event, variant, nil
}

func writeError(err error) error {
	if errors.Is(err, module.ErrFileBusy) {
		return module.ErrBusy
	}
	return module.ErrIO
}

func hash(data []byte) string { return services.ContentHash(data) }

// rfc3339 escribe como chrono::DateTime::to_rfc3339: 0, 3, 6 o 9 decimales.
func rfc3339(t time.Time) string {
	t = t.UTC()
	layout := "2006-01-02T15:04:05.000000000+00:00"
	switch ns := t.Nanosecond(); {
	case ns == 0:
		layout = "2006-01-02T15:04:05+00:00"
	case ns%1e6 == 0:
		layout = "2006-01-02T15:04:05.000+00:00"
	case ns%1e3 == 0:
		layout = "2006-01-02T15:04:05.000000+00:00"
	}
	return t.Format(layout)
}

// parsePrimary separa lo dañado (ErrFileInvalid, se guarda copia) de una versión
// que no es nuestra (ErrFileUnsupported, no se toca).
func parsePrimary(data []byte) (core.Document, error) {
	value, err := core.ParseValue(data)
	if err != nil {
		return core.Document{}, module.ErrFileInvalid
	}
	for _, check := range []struct {
		key       string
		supported []string
	}{
		{"contractVersion", []string{"strategy.v2"}},
		{"schemaVersion", []string{core.SchemaVersionV2, core.SchemaVersionV2Rules, core.SchemaVersionV2Plan}},
	} {
		if version, ok := get(value, check.key).(string); ok && !slices.Contains(check.supported, version) {
			return core.Document{}, module.ErrFileUnsupported
		}
	}
	doc, err := core.ParseDocument(data)
	if err != nil {
		return core.Document{}, module.ErrFileInvalid
	}
	return doc, nil
}

func validateProjection(doc *core.Document, collection error) error {
	events := arr(get(doc.Value(), "events"))
	if len(events) > eventLimit || slices.ContainsFunc(events, func(e any) bool {
		return len(arr(get(e, "strategies"))) > variantLimit
	}) {
		return collection
	}
	for _, event := range events {
		variants := arr(get(event, "strategies"))
		id, ok := get(event, "id").(string)
		if !ok || !validID(id) || !projectableText(get(event, "name")) ||
			!projectableText(get(event, "cls")) || !projectableText(get(event, "track")) ||
			slices.ContainsFunc(variants, func(v any) bool {
				id, ok := get(v, "id").(string)
				return !ok || !validID(id) || !projectableText(get(v, "name"))
			}) {
			return errInvalidText
		}
		// Un plan guardado que no vale (o de un esquema anterior) no es nuestro.
		allows := doc.SchemaVersion() == core.SchemaVersionV2Plan
		if slices.ContainsFunc(variants, func(v any) bool { _, err := readPlan(v, allows); return err != nil }) {
			return collection
		}
	}
	return nil
}

// validText es la regla al LEER: un archivo antiguo puede llevar las marcas de
// misleading y debe abrirse como siempre.
func validText(value string) bool {
	return len(value) <= textLimit && strings.IndexFunc(value, unicode.IsControl) < 0
}

// writableText es la regla al ESCRIBIR: además, ninguna marca que haga leer otro
// texto.
func writableText(value string) bool {
	return validText(value) && strings.IndexFunc(value, misleading) < 0
}

// invisible son los controles de formato y bidireccionales.
func invisible(c rune) bool {
	return c == 0x061c || c == 0x200e || c == 0x200f || c >= 0x202a && c <= 0x202e || c >= 0x2066 && c <= 0x2069
}

func misleading(c rune) bool { return invisible(c) || c == 0x2028 || c == 0x2029 }

func projectableText(value any) bool {
	text, ok := get(value, "value").(string)
	return !ok || validText(text)
}

func documentState(doc *core.Document) docState {
	if len(arr(get(doc.Value(), "events"))) == 0 {
		return stateEmpty
	}
	return stateReady
}

func get(v any, path ...string) any {
	for _, key := range path {
		object, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = object[key]
	}
	return v
}

func arr(v any) []any {
	a, _ := v.([]any)
	return a
}

func item(v any, i int) any {
	if a := arr(v); i >= 0 && i < len(a) {
		return a[i]
	}
	return nil
}

func find(values []any, id string) any {
	for _, v := range values {
		if get(v, "id") == any(id) {
			return v
		}
	}
	return nil
}

func orEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func validID(id string) bool {
	return id != "" && len(id) <= idLimit && !strings.ContainsAny(id, `/\:`) &&
		strings.IndexFunc(id, unicode.IsControl) < 0
}

// validInputs: entradas escalares guardadas que el cálculo admite. Las de
// dimensiones extendidas quedan fuera: validarlas cuesta según el archivo.
func validInputs(value any) bool {
	if _, ok := value.(map[string]any); !ok {
		return false
	}
	input, err := core.InputFromValue(value)
	return err == nil && len(input.Extra) == 0 && len(input.EventRules.Extra) == 0 &&
		len(input.EventRules.RequiredWindows) <= 16 && input.Validate() == nil
}

func projectEvent(value any, hasInputs bool, mark string) (eventSummary, bool) {
	text := func(v any) string {
		s, _ := get(v, "value").(string)
		return s
	}
	id, ok := get(value, "id").(string)
	if !ok || !validID(id) {
		return eventSummary{}, false
	}
	strategies := list[variant]{}
	for _, v := range arr(get(value, "strategies")) {
		if id, ok := get(v, "id").(string); ok && validID(id) {
			strategies = append(strategies, variant{id, text(get(v, "name"))})
		}
	}
	return eventSummary{
		ID: id, Name: text(get(value, "name")), Class: text(get(value, "cls")), Track: text(get(value, "track")),
		Drivers: uint32(len(arr(get(value, "drivers")))), Strategies: strategies,
		HasInputs: hasInputs, AcceptedPlan: mark,
	}, true
}
