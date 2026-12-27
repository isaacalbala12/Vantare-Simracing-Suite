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
	"maps"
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
	"vantare/core/internal/planreserve"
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
	// Un borrador ocupado (antivirus, copia) se reintenta un rato corto.
	draftRetry    = 100 * time.Millisecond
	draftAttempts = 6
	// Uno que no ha entrado se vuelve a escribir al cabo de draftAgain, y si sigue
	// sin entrar, cada vez más tarde hasta draftAgainMax.
	draftAgain    = time.Second
	draftAgainMax = time.Minute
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

// draftOp es lo que queda por escribir en un archivo de borrador; nil lo borra.
type draftOp struct {
	person, path  string
	observed, doc []byte // no se modifican: se comparten con la sesión
	raw           []byte // si lo hay, se escribe tal cual: no es un borrador
	guest         string // si lo hay, borra el archivo de reserva de otra persona
}

// drafts escribe los borradores en una goroutine propia, de uno en uno.
type drafts struct {
	root string
	// disk lo tiene quien escribe o lee; mu solo protege lo que viene detrás.
	disk, mu         sync.Mutex
	pending          map[string]*draftOp // por archivo
	wake, stop, done chan struct{}
	closed           bool
	// failure es el último fallo anotado, para no repetirlo en cada intento; solo
	// lo toca flush.
	failure string
}

// stem es el principio del nombre de los borradores de person.
func stem(person string) string { return draftPrefix + hash([]byte(person))[:32] }

// path es el borrador de siempre de person.
func (w *drafts) path(person string) string {
	return filepath.Join(w.root, stem(person)+".json")
}

// spare es otro archivo para person, para no escribir sobre uno que no se ha
// podido leer.
func (w *drafts) spare(person string) string {
	return filepath.Join(w.root, stem(person)+"."+strconv.FormatInt(time.Now().UnixNano(), 10)+".json")
}

// put deja op como lo último de file; no espera al disco.
func (w *drafts) put(file string, op *draftOp) {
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
	w.pending[file] = op
	select {
	case w.wake <- struct{}{}:
	default:
	}
}
func (w *drafts) run() {
	defer close(w.done)
	var again <-chan time.Time
	wait := draftAgain
	for {
		select {
		case <-w.wake:
		case <-again:
		case <-w.stop:
			w.flush()
			return
		}
		select {
		case <-time.After(draftDelay):
		case <-w.stop:
		}
		if w.flush() {
			again, wait = nil, draftAgain
		} else {
			again = time.After(wait)
			wait = min(2*wait, draftAgainMax)
		}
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

// flush escribe lo pendiente; false si algo no ha entrado, que sigue pendiente
// salvo que ya haya otra cosa para ese archivo.
func (w *drafts) flush() bool {
	w.disk.Lock()
	defer w.disk.Unlock()
	w.mu.Lock()
	batch := w.pending
	w.pending = map[string]*draftOp{}
	w.mu.Unlock()
	failure := ""
	for file, op := range batch {
		err := w.write(file, op)
		if err == nil {
			continue
		}
		failure = fmt.Sprintf("vantare: no se pudo escribir %s: %v", filepath.Base(file), err)
		if failure != w.failure {
			log.Print(failure)
		}
		w.mu.Lock()
		if _, newer := w.pending[file]; !newer {
			w.pending[file] = op
		}
		w.mu.Unlock()
	}
	w.failure = failure
	return failure == ""
}

func (w *drafts) write(path string, op *draftOp) error {
	if op == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		_ = os.Remove(path + ".lock")
		return nil
	}
	if op.guest != "" {
		data, err := files.ReadOptional(path, planreserve.Limit)
		if err != nil || !planreserve.Foreign(data, op.guest) {
			return err
		}
		return w.write(path, nil)
	}
	if op.raw != nil {
		return files.Save(path, op.raw, files.Replace, files.Options{Limit: draftLimit})
	}
	header, err := json.Marshal(draftHeader{draftVersion, op.person, op.path, fingerprint(op.observed), hash(op.doc)})
	if err != nil {
		return err
	}
	data := append(append(header, '\n'), op.doc...)
	if err := files.Save(path, data, files.Replace, files.Options{Limit: draftLimit}); err != nil {
		return err
	}
	// El borrador ya está: no poder quitar uno viejo no obliga a repetirlo.
	if err := w.evict(path); err != nil {
		log.Printf("vantare: no se pudo quitar un borrador antiguo: %v", err)
	}
	return nil
}

// draftEntry es un archivo de borrador en disco.
type draftEntry struct {
	path string
	at   time.Time
	size int64
}

// list da los borradores cuyo nombre empieza por prefix, del más nuevo al más
// viejo.
func (w *drafts) list(prefix string) ([]draftEntry, error) {
	entries, err := os.ReadDir(w.root)
	if err != nil {
		return nil, err
	}
	var out []draftEntry
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".json") {
			continue
		}
		if info, err := entry.Info(); err == nil {
			out = append(out, draftEntry{filepath.Join(w.root, name), info.ModTime(), info.Size()})
		}
	}
	slices.SortFunc(out, func(a, b draftEntry) int { return cmp.Or(b.at.Compare(a.at), cmp.Compare(a.path, b.path)) })
	return out, nil
}

// evict deja los borradores de las últimas draftPeople personas.
func (w *drafts) evict(newest string) error {
	all, err := w.list(draftPrefix)
	if err != nil {
		return err
	}
	const nameLength = len(draftPrefix) + 32
	person := func(path string) string {
		name := filepath.Base(path)
		return name[:min(len(name), nameLength)]
	}
	kept := map[string]bool{person(newest): true}
	for _, entry := range all {
		who := person(entry.path)
		if kept[who] {
			continue
		}
		if len(kept) < draftPeople {
			kept[who] = true
			continue
		}
		if err := os.Remove(entry.path); err != nil {
			return err
		}
		_ = os.Remove(entry.path + ".lock")
	}
	return nil
}

// keptDraft es un borrador leído y comprobado.
type keptDraft struct {
	file, path, observed string
	doc                  core.Document
}

// errDraftBusy: hay un borrador que ahora no se deja leer. No se toca.
var errDraftBusy = errors.New("strategy: el borrador no se puede leer ahora")

// load da el borrador más reciente de person, contando lo que aún no se ha
// escrito; nil si no tiene. Solo se aparta lo que se ha leído entero y no sirve:
// uno que no se deja leer se reintenta attempts veces y se deja donde está.
func (w *drafts) load(person string, attempts int) (*keptDraft, error) {
	w.disk.Lock()
	defer w.disk.Unlock()
	w.mu.Lock()
	queued := maps.Clone(w.pending)
	w.mu.Unlock()
	mine := filepath.Join(w.root, stem(person))
	for file, op := range queued {
		if op == nil || !strings.HasPrefix(file, mine) {
			continue
		}
		doc, err := core.ParseDocument(op.doc)
		if err != nil {
			return nil, errDraftBusy
		}
		return &keptDraft{file, op.path, fingerprint(op.observed), doc}, nil
	}
	entries, err := w.list(stem(person))
	if err != nil {
		return nil, errDraftBusy
	}
	for _, entry := range entries {
		if _, removing := queued[entry.path]; removing {
			continue
		}
		if entry.size > draftLimit {
			if !setDraftAside(entry.path, errors.New("demasiado grande")) {
				return nil, errDraftBusy
			}
			continue
		}
		data, err := files.ReadOptional(entry.path, draftLimit)
		for try := 1; err != nil && try < attempts; try++ {
			time.Sleep(draftRetry)
			data, err = files.ReadOptional(entry.path, draftLimit)
		}
		switch {
		case err != nil:
			log.Printf("vantare: borrador de estrategia sin leer, se deja: %v", err)
			return nil, errDraftBusy
		case data == nil:
			continue
		}
		kept, err := parseDraft(data, person)
		if err == nil {
			kept.file = entry.path
			return kept, nil
		}
		if !setDraftAside(entry.path, err) {
			return nil, errDraftBusy
		}
	}
	return nil, nil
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
	return &keptDraft{path: header.Path, observed: header.Observed, doc: doc}, nil
}

// setDraftAside conserva con su motivo un borrador que no sirve; false si sigue
// donde estaba.
func setDraftAside(path string, cause error) bool {
	log.Printf("vantare: borrador de estrategia apartado: %v", cause)
	aside := path + "." + strconv.FormatInt(time.Now().UnixNano(), 10) + ".invalid"
	if err := os.Rename(path, aside); err != nil {
		log.Printf("vantare: no se pudo apartar el borrador: %v", err)
		return false
	}
	if err := os.WriteFile(aside+".motivo.txt", []byte(cause.Error()+"\n"), 0o600); err != nil {
		log.Printf("vantare: no se pudo anotar el motivo: %v", err)
	}
	return true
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
	// file es el archivo que sigue a este estado; vacío, el de siempre.
	file string
	// kept: en file hay un borrador que sigue a este estado.
	kept bool
	last draftKey
	// loaded: lo leído para decidir cómo abrir, que restore gasta.
	loaded *draftLoad
	// blocked: hay un borrador sin leer. Con path y revision de lo que se abrió,
	// se recupera en cuanto se deje, si no se ha cambiado nada.
	blocked        bool
	path, revision string
	tried          time.Time
}

type draftLoad struct {
	kept *keptDraft
	err  error
}

// keep encola lo que haya que conservar o borrar. Se llama tras cada operación y
// no toca el disco.
func (s *state) keep() {
	s.blockedDraft()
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
	s.keepReserve()
	if t.file == "" {
		t.file = t.writer.path(s.person)
	}
	switch {
	case s.dirty():
		path := s.path
		if path == s.primary() {
			path = ""
		}
		t.writer.put(t.file, &draftOp{person: s.person, path: path, observed: s.observed, doc: s.doc.Bytes()})
		t.kept = true
	case t.kept:
		// Guardado o descartado.
		t.writer.put(t.file, nil)
		t.kept = false
	}
}

// changedElsewhere es lo «observado» cuando el archivo ya no es el que había: no
// coincide con ningún documento, así que guardar da el conflicto de siempre.
var changedElsewhere = []byte("\x00")

// peekDraft lee el borrador que restore va a usar.
func (s *state) peekDraft() *draftLoad {
	if s.draft.writer == nil || s.person == "" {
		return nil
	}
	kept, err := s.draft.writer.load(s.person, draftAttempts)
	s.draft.loaded = &draftLoad{kept, err}
	return s.draft.loaded
}

// restore recupera el borrador de esta persona, sin guardar. Con uno que no se
// deja leer se abre lo guardado y lo nuevo irá a otro archivo.
func (s *state) restore() bool {
	loaded := s.draft.loaded
	if loaded == nil {
		loaded = s.peekDraft()
	}
	s.draft.loaded = nil
	if loaded == nil {
		return false
	}
	if loaded.err != nil {
		if !s.draft.blocked {
			s.draft.blocked, s.draft.kept, s.draft.last = true, false, draftKey{}
			s.draft.file = s.draft.writer.spare(s.person)
		}
		return false
	}
	if loaded.kept == nil {
		return false
	}
	s.adoptDraft(loaded.kept, true)
	return true
}

// adoptDraft pone kept como borrador abierto. read false: sin mirar su archivo,
// que no contesta.
func (s *state) adoptDraft(kept *keptDraft, read bool) {
	current := s.fresh()
	current.path = s.primary()
	if kept.path != "" {
		current.path = kept.path
	}
	current.observed = changedElsewhere
	if read {
		var data []byte
		var err error
		if current.path == s.primary() {
			data, err = s.files.ReadOptional(current.path, core.MaxBytes)
		} else {
			chosen := s.readRegular(current.path)
			data, err = chosen.data, chosen.err
		}
		// Con el documento ya en el archivo (un guardado que llegó tarde) no
		// queda nada por guardar.
		if err == nil && (fingerprint(data) == kept.observed || bytes.Equal(data, kept.doc.Bytes())) {
			current.observed = data
		}
	}
	current.apply(&kept.doc)
	s.replaceDocument(current)
	s.draft.file, s.draft.kept, s.draft.last, s.draft.blocked = kept.file, true, draftKey{}, false
}

// blockedDraft guarda cómo quedó lo abierto sin el borrador.
func (s *state) blockedDraft() {
	if s.draft.blocked && s.draft.revision == "" && s.opened {
		s.draft.path, s.draft.revision = s.path, s.revision
	}
}

// recoverable mira, como mucho cada segundo, si el borrador ya se deja leer y
// nadie ha cambiado nada: entonces lo da para restaurarlo. Si se ha cambiado,
// se queda donde está y saldrá la próxima vez.
func (s *state) recoverable(now time.Time) *keptDraft {
	t := &s.draft
	s.blockedDraft()
	if !t.blocked || t.revision == "" || now.Sub(t.tried) < time.Second {
		return nil
	}
	t.tried = now
	kept, err := t.writer.load(s.person, 1)
	if err != nil {
		return nil
	}
	t.blocked = false
	if kept == nil || !s.opened || s.dirty() || s.revision != t.revision || s.path != t.path {
		return nil
	}
	return kept
}
