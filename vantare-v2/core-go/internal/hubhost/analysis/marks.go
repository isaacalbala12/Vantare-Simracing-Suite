package analysis

// Las marcas de Inicio: tu mejor vuelta y la última vez en cada circuito.
// Abrir una grabación cuesta un ayudante, así que cada una se lee una sola vez,
// en segundo plano, y lo leído se guarda en un archivo pequeño del Hub.

import (
	"cmp"
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

	"vantare/core/internal/guard"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/planreserve"
)

const (
	marksTopic = "homeMarks"
	marksFile  = "analysis-marks.json"
	// Caben las 600 grabaciones del catálogo y otras tantas ya borradas.
	marksEntries = 1200
	marksLimit   = 1 << 20
	// marksSent acota el mensaje: circuitos por clases da muchas menos.
	marksSent = 256
)

// Mark es lo que se sabe de un circuito y una clase.
type Mark struct {
	Track string `json:"track"`
	Class string `json:"class"`
	// BestMs es nil si no hay ninguna vuelta válida del juego.
	BestMs   *uint32 `json:"bestMs" strict:"required"`
	LastAtMs uint64  `json:"lastAtMs"`
}

// MarksView es el evento homeMarks.
type MarksView struct {
	Marks []Mark `json:"marks"`
}

// entry es una grabación ya leída.
type entry struct {
	Size       int64 `json:"size"`
	ModifiedNs int64 `json:"modifiedNs"`
	// Owner es la cuenta con la que se leyó: otra no ve estas marcas.
	Owner      string `json:"owner"`
	Unreadable bool   `json:"unreadable,omitempty"`
	Marks      []Mark `json:"marks,omitempty"`
}

type marksDocument struct {
	Version    int              `json:"version"`
	Recordings map[string]entry `json:"recordings"`
}

type marksRead struct {
	name  string
	entry entry
	err   error
}

// Marks atiende el tema homeMarks.
type Marks struct {
	analysis *Module
	path     string
	// Pausa más larga entre grabaciones, cada cuánto se mira la carpeta y cuándo
	// se reintenta una que falló sin culpa suya (bloqueada, ayudante caído).
	pause, rescan, retry time.Duration

	entries map[string]entry // nil hasta cargar el archivo
	queue   []string
	skip    map[string]time.Time
	nextGo  time.Time
	nextSee time.Time

	started time.Time
	stop    context.CancelFunc
	read    chan marksRead // no nil mientras hay una lectura en marcha

	// Lo último mandado, y con qué: sin cambios no se vuelve a montar la lista.
	sent    []byte
	changed bool
	owner   string
}

// NewMarks usa las grabaciones, el ayudante y los derechos de Análisis.
func NewMarks(analysis *Module, dataDir string) *Marks {
	return &Marks{analysis: analysis, path: filepath.Join(dataDir, marksFile),
		pause: 2 * time.Second, rescan: 10 * time.Second, retry: 5 * time.Minute, skip: map[string]time.Time{}}
}

func (*Marks) Methods() []string { return nil }
func (*Marks) Topics() []string  { return []string{marksTopic} }

func (*Marks) Request(module.Host, uint32, string, json.RawMessage) (any, error) {
	return nil, module.ErrRejected
}

func (m *Marks) Subscribe(h module.Host, _ string) error {
	m.sent = nil
	return m.publish(h, true)
}

// Close corta la lectura en curso y espera poco a que recoja el ayudante.
func (m *Marks) Close() error {
	if m.read != nil {
		m.stop()
		select {
		case <-m.read:
		case <-time.After(250 * time.Millisecond):
		}
		m.read = nil
	}
	return nil
}

// Tick pone al día el resumen: de una en una, fuera de pista y nunca a la vez
// que Análisis lee.
func (m *Marks) Tick(h module.Host) error {
	owner := h.Status().Owner()
	ok := allowed(h) && owner != ""
	idle := ok && !h.Status().Live && !h.Closing() && m.analysis.pending == nil
	now := h.Now()
	if m.read != nil {
		if !idle {
			m.stop()
		}
		select {
		case out := <-m.read:
			m.read = nil
			m.nextGo = now.Add(rest(now.Sub(m.started), m.pause))
			m.store(out, now)
		default:
		}
	}
	if idle && m.read == nil && !now.Before(m.nextGo) {
		if len(m.queue) == 0 && !now.Before(m.nextSee) {
			m.nextSee = now.Add(m.rescan)
			m.scan(now)
		}
		m.started = now
		m.next(owner)
	}
	return m.publish(h, false)
}

// rest es la pausa tras una lectura: cuatro veces lo que tardó, para no pasar de
// una quinta parte del tiempo leyendo, y como mucho limit.
func rest(took, limit time.Duration) time.Duration {
	return min(4*took, limit)
}

func (m *Marks) load() {
	if m.entries != nil {
		return
	}
	m.entries, m.changed = map[string]entry{}, true
	data, err := files.ReadOptional(m.path, marksLimit)
	var document marksDocument
	// Dañado, enorme o de otra versión: se rehace sin decir nada.
	if err == nil && json.Unmarshal(data, &document) == nil && document.Version == 1 && document.Recordings != nil {
		m.entries = document.Recordings
	}
}

// save guarda lo que acaba de cambiar.
func (m *Marks) save() {
	m.changed = true
	data, err := json.Marshal(marksDocument{1, m.entries})
	if err == nil {
		err = files.Save(m.path, data, files.Replace, files.Options{Limit: marksLimit})
	}
	if err != nil {
		log.Printf("host-marks: %v", err)
	}
}

// scan apunta lo nuevo o cambiado y olvida lo borrado que ya no era una marca.
func (m *Marks) scan(now time.Time) {
	m.load()
	paths, err := Recordings(m.analysis.root)
	if err != nil {
		return
	}
	writing := m.analysis.recordingFile()
	onDisk := map[string]bool{}
	for _, path := range paths {
		name := filepath.Base(path)
		onDisk[name] = true
		if name == writing || now.Before(m.skip[name]) {
			continue
		}
		info, err := os.Lstat(path)
		if err != nil {
			continue
		}
		if old, known := m.entries[name]; !known || old.Size != info.Size() || old.ModifiedNs != info.ModTime().UnixNano() {
			m.queue = append(m.queue, name)
		}
	}
	if m.prune(onDisk) {
		m.save()
	}
}

// prune conserva de lo borrado solo lo que sigue siendo tu mejor vuelta o tu
// última vez, y nunca pasa del tope.
func (m *Marks) prune(onDisk map[string]bool) bool {
	type key struct{ owner, track, class string }
	// La grabación que se lleva cada marca: a igualdad, una que sigue en disco.
	best, last := map[key]string{}, map[key]string{}
	bestMs, lastMs := map[key]uint32{}, map[key]uint64{}
	names := make([]string, 0, len(m.entries))
	for name := range m.entries {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int {
		if onDisk[a] != onDisk[b] {
			if onDisk[a] {
				return -1
			}
			return 1
		}
		return cmp.Compare(a, b)
	})
	for _, name := range names {
		e := m.entries[name]
		for _, mark := range e.Marks {
			k := key{e.Owner, mark.Track, mark.Class}
			if mark.BestMs != nil && (best[k] == "" || *mark.BestMs < bestMs[k]) {
				best[k], bestMs[k] = name, *mark.BestMs
			}
			k.class = "" // la última vez es del circuito, sea cual sea la clase
			if last[k] == "" || mark.LastAtMs > lastMs[k] {
				last[k], lastMs[k] = name, mark.LastAtMs
			}
		}
	}
	keep := map[string]bool{}
	for _, winners := range []map[key]string{best, last} {
		for _, name := range winners {
			keep[name] = true
		}
	}
	changed := false
	var gone []string
	for _, name := range names {
		switch {
		case onDisk[name]:
		case !keep[name]:
			delete(m.entries, name)
			changed = true
		default:
			gone = append(gone, name)
		}
	}
	// Por encima del tope caen las borradas más antiguas.
	if extra := len(m.entries) - marksEntries; extra > 0 {
		newest := func(name string) (at uint64) {
			for _, mark := range m.entries[name].Marks {
				at = max(at, mark.LastAtMs)
			}
			return at
		}
		slices.SortFunc(gone, func(a, b string) int { return cmp.Compare(newest(a), newest(b)) })
		for _, name := range gone[:min(extra, len(gone))] {
			delete(m.entries, name)
			changed = true
		}
	}
	return changed
}

func (m *Marks) helperPath() string {
	if m.analysis.helper != "" {
		return m.analysis.helper
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	helper := filepath.Join(filepath.Dir(exe), storageHelper)
	if info, err := os.Stat(helper); err != nil || info.IsDir() {
		return ""
	}
	return helper
}

// next lanza la lectura de la siguiente grabación pendiente.
func (m *Marks) next(owner string) {
	if len(m.queue) == 0 {
		return
	}
	helper := m.helperPath()
	name := m.queue[0]
	m.queue = m.queue[1:]
	// La que entretanto ha empezado a escribirse no se toca.
	if helper == "" || name == m.analysis.recordingFile() {
		return
	}
	path := filepath.Join(m.analysis.root, name)
	stamp, err := stampOf(path)
	if err != nil {
		return
	}
	next := entry{Size: stamp.size, ModifiedNs: stamp.modified, Owner: owner}
	if old, known := m.entries[name]; known {
		next.Owner = old.Owner
	}
	cancel, stop := context.WithCancel(context.Background())
	out := make(chan marksRead, 1)
	m.stop, m.read = stop, out
	guard.Go("marcas de inicio", func() {
		defer stop()
		result := marksRead{name: name, entry: next, err: fail(IO, "lectura interrumpida")}
		defer func() { out <- result }()
		result.entry.Marks, result.err = readMarks(cancel, helper, path)
	})
}

// readMarks saca de las sesiones guardadas la mejor vuelta que dio el juego,
// que es la que Análisis enseña como oficial. Las aproximadas no cuentan.
func readMarks(cancel context.Context, helper, path string) ([]Mark, error) {
	deadline := time.Now().Add(jobTimeout)
	reader, err := Open(cancel, helper, path, deadline)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	sessions, err := reader.Sessions(deadline)
	if err != nil {
		return nil, err
	}
	var marks []Mark
	for _, s := range sessions {
		best := s.BestLapMs
		if best != nil && *best == 0 {
			best = nil
		}
		driven := best != nil || s.LapsCompleted != nil && *s.LapsCompleted > 0
		if s.TrackName == "" || !driven {
			continue
		}
		marks = merge(marks, Mark{string(s.TrackName), planreserve.ClassLabel(string(s.ClassName)), best, s.StartedAtMs})
	}
	return marks, nil
}

// merge junta una marca con la de su circuito y clase.
func merge(marks []Mark, mark Mark) []Mark {
	at := slices.IndexFunc(marks, func(m Mark) bool { return m.Track == mark.Track && m.Class == mark.Class })
	if at < 0 {
		return append(marks, mark)
	}
	if mark.BestMs != nil && (marks[at].BestMs == nil || *mark.BestMs < *marks[at].BestMs) {
		marks[at].BestMs = mark.BestMs
	}
	marks[at].LastAtMs = max(marks[at].LastAtMs, mark.LastAtMs)
	return marks
}

func (m *Marks) store(out marksRead, now time.Time) {
	if out.err != nil {
		switch code(out.err) {
		// La culpa es del archivo: se apunta y no se reintenta hasta que cambie.
		case Unreadable, Incompatible, Limit:
			out.entry.Unreadable, out.entry.Marks = true, nil
		case Cancelled:
			// Cortada por la pista o por Análisis: se repite en cuanto se pueda.
			m.queue = append([]string{out.name}, m.queue...)
			return
		// El núcleo publica la grabación antes de acabar de cerrar la base.
		case Locked:
			m.skip[out.name] = now.Add(m.rescan)
			return
		default:
			m.skip[out.name] = now.Add(m.retry)
			return
		}
		log.Printf("host-marks: %s: %v", out.name, out.err)
	}
	m.entries[out.name] = out.entry
	m.save()
}

func (m *Marks) view(owner string) MarksView {
	m.load()
	marks := []Mark{}
	for _, e := range m.entries {
		if e.Owner == owner {
			for _, mark := range e.Marks {
				marks = merge(marks, mark)
			}
		}
	}
	// Las más recientes primero; el resto de claves solo para un orden estable.
	slices.SortFunc(marks, func(a, b Mark) int {
		return cmp.Or(cmp.Compare(b.LastAtMs, a.LastAtMs), cmp.Compare(a.Track, b.Track), cmp.Compare(a.Class, b.Class))
	})
	return MarksView{marks[:min(len(marks), marksSent)]}
}

// publish manda las marcas de la cuenta actual si han cambiado.
func (m *Marks) publish(h module.Host, always bool) error {
	if !always && !h.Subscribed(marksTopic) {
		return nil
	}
	owner := ""
	if allowed(h) {
		owner = h.Status().Owner()
	}
	if !always && !m.changed && owner == m.owner {
		return nil
	}
	view := MarksView{[]Mark{}}
	if owner != "" {
		view = m.view(owner)
	}
	m.changed, m.owner = false, owner
	data, err := json.Marshal(view)
	if err != nil {
		return err
	}
	if !always && string(data) == string(m.sent) {
		return nil
	}
	m.sent = data
	return h.Emit(marksTopic, module.ValueOf(view))
}
