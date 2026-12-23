package strategy

// El borrador sin guardar se conserva aparte, en la carpeta de datos del Hub y
// uno por persona, para que no se pierda al salir a pista, cerrar, caerse el Hub
// o apagarse el equipo. Nunca toca el documento de la persona. Un fallo aquí se
// anota en el registro y no estorba: es una red, no el guardado.

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"vantare/core/internal/guard"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc/files"
	core "vantare/core/internal/strategy"
)

const (
	draftPrefix  = "strategy-draft-"
	draftVersion = 1
	draftPeople  = 8
	draftLimit   = core.MaxBytes + 64<<10
	// draftDelay es lo que se espera tras un cambio para juntar los siguientes.
	// No se alarga con ellos: acota lo que puede perderse.
	draftDelay = 200 * time.Millisecond
)

// draftHeader es la primera línea del archivo; detrás van los bytes del documento.
type draftHeader struct {
	Version int    `json:"version"`
	Person  string `json:"person"`
	// Path es el archivo del que salió; vacío, el primario.
	Path string `json:"path"`
	// Observed es la huella de lo que había en él; vacía, no existía.
	Observed string `json:"observed"`
	Sha256   string `json:"sha256"`
}

// draftOp es lo que queda por escribir de una persona; nil borra.
type draftOp struct {
	path          string
	observed, doc []byte // no se modifican: se comparten con la sesión
}

// drafts escribe los borradores en una goroutine propia, de uno en uno.
type drafts struct {
	root string
	// disk lo tiene quien escribe o lee; mu solo protege lo que viene detrás.
	disk, mu         sync.Mutex
	pending          map[string]*draftOp
	wake, stop, done chan struct{}
	closed           bool
}

func (w *drafts) path(person string) string {
	return filepath.Join(w.root, draftPrefix+hash([]byte(person))[:32]+".json")
}

// put deja op como lo último de person; no espera al disco.
func (w *drafts) put(person string, op *draftOp) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	if w.wake == nil {
		w.pending = map[string]*draftOp{}
		w.wake, w.stop, w.done = make(chan struct{}, 1), make(chan struct{}), make(chan struct{})
		guard.Go("borrador de estrategia", w.run)
	}
	w.pending[person] = op
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *drafts) run() {
	defer close(w.done)
	for {
		select {
		case <-w.wake:
		case <-w.stop:
			w.flush()
			return
		}
		select {
		case <-time.After(draftDelay):
		case <-w.stop:
		}
		w.flush()
	}
}

// close escribe lo pendiente y acaba la goroutine.
func (w *drafts) close() {
	w.mu.Lock()
	started := w.wake != nil && !w.closed
	w.closed = true
	w.mu.Unlock()
	if started {
		close(w.stop)
		<-w.done
	}
}

func (w *drafts) flush() {
	w.disk.Lock()
	defer w.disk.Unlock()
	w.mu.Lock()
	batch := w.pending
	w.pending = map[string]*draftOp{}
	w.mu.Unlock()
	for person, op := range batch {
		if err := w.write(person, op); err != nil {
			log.Printf("vantare: no se pudo conservar el borrador de estrategia: %v", err)
		}
	}
}

func (w *drafts) write(person string, op *draftOp) error {
	path := w.path(person)
	if op == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		_ = os.Remove(path + ".lock")
		return nil
	}
	header, err := json.Marshal(draftHeader{draftVersion, person, op.path, fingerprint(op.observed), hash(op.doc)})
	if err != nil {
		return err
	}
	data := append(append(header, '\n'), op.doc...)
	if err := files.Save(path, data, files.Replace, files.Options{Limit: draftLimit}); err != nil {
		return err
	}
	return w.evict(path)
}

// evict deja los borradores de las últimas draftPeople personas.
func (w *drafts) evict(newest string) error {
	entries, err := os.ReadDir(w.root)
	if err != nil {
		return err
	}
	type old struct {
		path string
		at   time.Time
	}
	var others []old
	for _, entry := range entries {
		name := entry.Name()
		path := filepath.Join(w.root, name)
		if !strings.HasPrefix(name, draftPrefix) || !strings.HasSuffix(name, ".json") || path == newest {
			continue
		}
		if info, err := entry.Info(); err == nil {
			others = append(others, old{path, info.ModTime()})
		}
	}
	slices.SortFunc(others, func(a, b old) int { return cmp.Or(b.at.Compare(a.at), cmp.Compare(a.path, b.path)) })
	for i := draftPeople - 1; i < len(others); i++ {
		if err := os.Remove(others[i].path); err != nil {
			return err
		}
		_ = os.Remove(others[i].path + ".lock")
	}
	return nil
}

// keptDraft es un borrador leído y comprobado.
type keptDraft struct {
	path, observed string
	doc            core.Document
}

// load da el borrador de person, contando lo que aún no se ha escrito. El que no
// sirve se aparta.
func (w *drafts) load(person string) *keptDraft {
	w.disk.Lock()
	defer w.disk.Unlock()
	w.mu.Lock()
	op, queued := w.pending[person]
	w.mu.Unlock()
	if queued {
		if op == nil {
			return nil
		}
		doc, err := core.ParseDocument(op.doc)
		if err != nil {
			return nil
		}
		return &keptDraft{op.path, fingerprint(op.observed), doc}
	}
	path := w.path(person)
	data, err := files.ReadOptional(path, draftLimit)
	if err == nil && data == nil {
		return nil
	}
	var kept *keptDraft
	if err == nil {
		kept, err = parseDraft(data, person)
	}
	if err != nil {
		setDraftAside(path, err)
		return nil
	}
	return kept
}

func parseDraft(data []byte, person string) (*keptDraft, error) {
	line, body, found := bytes.Cut(data, []byte("\n"))
	var header draftHeader
	if !found {
		return nil, errors.New("sin cabecera")
	}
	if err := json.Unmarshal(line, &header); err != nil {
		return nil, fmt.Errorf("cabecera: %w", err)
	}
	switch {
	case header.Version != draftVersion:
		return nil, errors.New("versión de borrador " + strconv.Itoa(header.Version))
	case header.Person != person:
		return nil, errors.New("es de otra persona")
	case header.Sha256 != hash(body):
		return nil, errors.New("contenido incompleto o cambiado")
	}
	doc, err := parsePrimary(body)
	if err == nil {
		err = validateProjection(&doc, module.ErrProtected)
	}
	if err != nil {
		return nil, err
	}
	return &keptDraft{header.Path, header.Observed, doc}, nil
}

// setDraftAside conserva con su motivo un borrador que no sirve.
func setDraftAside(path string, cause error) {
	log.Printf("vantare: borrador de estrategia apartado: %v", cause)
	aside := path + "." + strconv.FormatInt(time.Now().UnixNano(), 10) + ".invalid"
	if err := os.Rename(path, aside); err != nil {
		log.Printf("vantare: no se pudo apartar el borrador: %v", err)
		return
	}
	if err := os.WriteFile(aside+".motivo.txt", []byte(cause.Error()+"\n"), 0o600); err != nil {
		log.Printf("vantare: no se pudo anotar el motivo: %v", err)
	}
}

func fingerprint(data []byte) string {
	if data == nil {
		return ""
	}
	return hash(data)
}

// draftKey identifica lo ya encolado sin recorrer el documento: sus bytes no se
// modifican, así que basta saber cuáles son.
type draftKey struct {
	person, path  string
	doc, observed *byte
}

type draftTrack struct {
	writer *drafts
	// kept: hay un borrador de esta persona que sigue a este estado.
	kept bool
	last draftKey
}

// keep encola lo que haya que conservar o borrar. Se llama tras cada operación y
// no toca el disco.
func (s *state) keep() {
	t := &s.draft
	if t.writer == nil || s.person == "" || !s.opened {
		return
	}
	key := draftKey{person: s.person, path: s.path, observed: unsafe.SliceData(s.observed)}
	if s.doc != nil {
		key.doc = unsafe.SliceData(s.doc.Bytes())
	}
	if key == t.last {
		return
	}
	t.last = key
	switch {
	case s.dirty():
		path := s.path
		if sameFile(path, s.primary()) {
			path = ""
		}
		t.writer.put(s.person, &draftOp{path, s.observed, s.doc.Bytes()})
		t.kept = true
	case t.kept:
		// Guardado o descartado.
		t.writer.put(s.person, nil)
		t.kept = false
	}
}

// changedElsewhere es lo «observado» cuando el archivo ya no es el que había: no
// coincide con ningún documento, así que guardar da el conflicto de siempre.
var changedElsewhere = []byte("\x00")

// restore recupera el borrador de esta persona, sin guardar.
func (s *state) restore() bool {
	if s.draft.writer == nil || s.person == "" {
		return false
	}
	kept := s.draft.writer.load(s.person)
	if kept == nil {
		return false
	}
	current := s.fresh()
	if kept.path != "" {
		current.path = kept.path
	}
	var data []byte
	var err error
	if sameFile(current.path, s.primary()) {
		data, err = s.files.ReadOptional(current.path, core.MaxBytes)
	} else {
		read := s.readRegular(current.path)
		data, err = read.data, read.err
	}
	current.observed = data
	if err != nil || fingerprint(data) != kept.observed {
		current.observed = changedElsewhere
	}
	current.apply(&kept.doc)
	s.replaceDocument(current)
	s.draft.kept, s.draft.last = true, draftKey{}
	return true
}
