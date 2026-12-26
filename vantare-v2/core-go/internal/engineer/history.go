package engineer

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/guard"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/launcher"
)

// El historial es un .jsonl por sesión del simulador: una cabecera y una línea
// por suceso. Lo escribe el Ingeniero; se lee aunque él no esté. No lleva
// nombres de pilotos ni datos de la cuenta, y no sale del PC.
const (
	historySessions = 40
	historyBytes    = 512 * 1024
	historyQueue    = 64
	historyCut      = `{"kind":"cut"}` + "\n"
)

// historyName es la única forma de nombre que se lee o se borra: época del
// núcleo (milisegundos al arrancar) y sesión, que juntas dan la antigüedad.
var historyName = regexp.MustCompile(`^(\d{1,20})-(\d{1,20})\.jsonl$`)

type sessionKey struct {
	epoch   uint64
	session domain.SessionID
}

func (k sessionKey) file() string { return fmt.Sprintf("%d-%d.jsonl", k.epoch, k.session) }

// HistoryLine es cualquier línea del archivo; Kind dice cuál.
type HistoryLine struct {
	Kind string `json:"kind"` // session, alert, audio, restart, lost
	// session
	Track string `json:"track,omitempty"`
	Type  string `json:"type,omitempty"` // practice, qualifying, race, other
	// session y restart: hora del PC
	AtMs uint64 `json:"at_ms,omitempty"`
	// alert y restart: reloj de sesión
	ClockS *float64 `json:"clock_s,omitempty"`
	// alert: vueltas ya completadas
	Laps   *uint32          `json:"laps,omitempty"`
	Intent string           `json:"intent,omitempty"`
	Locale string           `json:"locale,omitempty"`
	Text   string           `json:"text,omitempty"`
	Audio  ipc.AudioOutcome `json:"audio,omitempty"` // alert y audio
	// alert y audio: el final del sonido es el del último aviso con ese id
	ID uint64 `json:"id,omitempty"`
	// alert: la tecla lo tenía callado (sin ella, `disabled` es volumen 0)
	Muted bool `json:"muted,omitempty"`
	// lost: líneas que no cupieron en la cola de escritura
	Count uint64 `json:"count,omitempty"`
}

// moment es lo que la última foto dice de la sesión, copiado.
type moment struct {
	key   sessionKey
	track string
	kind  string
	clock *float64
	laps  *uint32
}

func momentOf(snapshot *domain.Snapshot) moment {
	s := &snapshot.State.Session
	m := moment{key: sessionKey{snapshot.Epoch, s.ID}}
	if track, ok := reliable(s.TrackName); ok {
		m.track = track[:min(len(track), 128)]
	}
	if kind, ok := reliable(s.Kind); ok {
		m.kind = "other"
		switch kind.Tag {
		case domain.SessionKindPractice:
			m.kind = "practice"
		case domain.SessionKindQualifying:
			m.kind = "qualifying"
		case domain.SessionKindRace:
			m.kind = "race"
		}
	}
	if clock, ok := reliable(s.ElapsedS); ok && finite(clock) {
		m.clock = &clock
	}
	if car := snapshot.State.PlayerCar(); car != nil {
		if laps, ok := reliable(car.Laps); ok {
			m.laps = &laps
		}
	}
	return m
}

type historyEntry struct {
	key    sessionKey
	header HistoryLine // para crear el archivo; sin Kind, no lo crea
	line   HistoryLine // sin Kind: solo se ha visto la sesión
}

// historyLog escribe en su goroutine: un disco lento o parado no retiene ni la
// radio ni la vuelta que la mueve. Un solo productor.
type historyLog struct {
	dir     string
	entries chan historyEntry
	done    chan struct{}
	lost    atomic.Uint64
	// solo de la goroutine
	touched map[sessionKey]bool
	failure string
}

func startHistory(dir string) *historyLog {
	h := &historyLog{dir: dir, entries: make(chan historyEntry, historyQueue), done: make(chan struct{}),
		touched: map[sessionKey]bool{}}
	guard.Go("historial del Ingeniero", func() {
		for entry := range h.entries {
			h.report(h.write(entry))
		}
		close(h.done)
	})
	return h
}

func (h *historyLog) put(entry historyEntry) {
	select {
	case h.entries <- entry:
	default:
		h.lost.Add(1)
	}
}

// close espera con tope a que salga lo pendiente.
func (h *historyLog) close() {
	close(h.entries)
	select {
	case <-h.done:
	case <-time.After(launcher.WriterClose):
		fmt.Fprintln(os.Stderr, "historial Engineer: sin escribir al cerrar")
	}
}

func (h *historyLog) report(err error) {
	message := ""
	if err != nil {
		message = err.Error()
	}
	if message != h.failure && message != "" {
		fmt.Fprintf(os.Stderr, "historial Engineer: %s\n", message)
	}
	h.failure = message
}

func (h *historyLog) write(e historyEntry) error {
	path := filepath.Join(h.dir, e.key.file())
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if e.line.Kind != "alert" { // el archivo nace con el primer aviso
			return nil
		}
		info = nil
	case err != nil:
		return err
	case !files.Ordinary(path, info):
		return fmt.Errorf("%s no es un archivo", e.key.file())
	}
	var lines []HistoryLine
	// Una sesión que ya estaba escrita y que este proceso no había visto.
	if info != nil && !h.touched[e.key] {
		lines = append(lines, HistoryLine{Kind: "restart", AtMs: nowMs(), ClockS: e.header.ClockS})
	}
	h.touched[e.key] = true
	if info == nil {
		if err := h.folder(); err != nil {
			return err
		}
		header := e.header
		header.Kind, header.ClockS = "session", nil
		lines = append(lines, header)
	}
	if lost := h.lost.Swap(0); lost > 0 {
		lines = append(lines, HistoryLine{Kind: "lost", Count: lost})
	}
	if e.line.Kind != "" {
		lines = append(lines, e.line)
	}
	if len(lines) == 0 {
		return nil
	}
	err = appendHistory(path, lines)
	if info == nil {
		err = errors.Join(err, h.prune(e.key.file()))
	}
	return err
}

// folder crea la carpeta; no escribe a través de un enlace o una unión.
func (h *historyLog) folder() error {
	if err := os.MkdirAll(h.dir, 0o700); err != nil {
		return err
	}
	return realFolder(h.dir)
}

func realFolder(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("la carpeta del historial no es una carpeta")
	}
	return nil
}

// appendHistory añade líneas enteras hasta el tope; lleno, marca «cut» una vez.
func appendHistory(path string, lines []HistoryLine) (err error) {
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	size, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	tail := make([]byte, min(size, int64(len(historyCut))))
	if _, err := file.ReadAt(tail, size-int64(len(tail))); err != nil {
		return err
	}
	if string(tail) == historyCut {
		return nil
	}
	var out bytes.Buffer
	// Un cierre a media línea no se come la siguiente.
	if size > 0 && tail[len(tail)-1] != '\n' {
		out.WriteByte('\n')
	}
	for _, line := range lines {
		data, err := json.Marshal(line)
		if err != nil {
			return err
		}
		if size+int64(out.Len()+len(data)+1) > historyBytes-int64(len(historyCut)) {
			out.WriteString(historyCut)
			break
		}
		out.Write(data)
		out.WriteByte('\n')
	}
	_, err = file.Write(out.Bytes())
	return err
}

// HistoryFiles son los archivos del Ingeniero en dir, del más antiguo al más
// nuevo. Lo que no lleve su nombre, o sea carpeta o enlace, no cuenta.
func HistoryFiles(dir string) ([]string, error) {
	if err := realFolder(dir); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	type found struct {
		name           string
		epoch, session uint64
	}
	var all []found
	for _, entry := range entries {
		parts := historyName.FindStringSubmatch(entry.Name())
		if parts == nil {
			continue
		}
		epoch, err1 := strconv.ParseUint(parts[1], 10, 64)
		session, err2 := strconv.ParseUint(parts[2], 10, 64)
		info, err3 := entry.Info()
		if err1 != nil || err2 != nil || err3 != nil || !files.Ordinary(filepath.Join(dir, entry.Name()), info) {
			continue
		}
		all = append(all, found{entry.Name(), epoch, session})
	}
	slices.SortFunc(all, func(a, b found) int {
		return cmp.Or(cmp.Compare(a.epoch, b.epoch), cmp.Compare(a.session, b.session), cmp.Compare(a.name, b.name))
	})
	names := make([]string, len(all))
	for i, f := range all {
		names[i] = f.name
	}
	return names, nil
}

// prune deja las sesiones más nuevas; keep, la recién creada, no se borra.
func (h *historyLog) prune(keep string) error {
	names, err := HistoryFiles(h.dir)
	if err != nil {
		return err
	}
	excess := len(names) - historySessions
	var failures []error
	for _, name := range names {
		if excess <= 0 {
			break
		}
		if name != keep {
			failures = append(failures, os.Remove(filepath.Join(h.dir, name)))
			excess--
		}
	}
	return errors.Join(failures...)
}

// HistorySession es un archivo leído.
type HistorySession struct {
	Header HistoryLine
	Lines  []HistoryLine // avisos, finales, reinicios y pérdidas, en orden
	Broken int           // líneas ilegibles, saltadas
	Cut    bool          // llegó al tope
}

// ReadHistory lee una sesión. Sin cabecera válida no hay sesión que listar.
func ReadHistory(path string) (HistorySession, error) {
	var s HistorySession
	info, err := os.Lstat(path)
	if err != nil {
		return s, err
	}
	if !files.Ordinary(path, info) {
		return s, errors.New("historial: no es un archivo")
	}
	file, err := files.OpenShared(path)
	if err != nil {
		return s, err
	}
	defer file.Close()
	// Una línea mayor que el tope corta la lectura y cuenta como ilegible.
	scanner := bufio.NewScanner(io.LimitReader(file, historyBytes))
	scanner.Buffer(make([]byte, 4096), historyBytes+1)
	first := true
	for scanner.Scan() {
		var line HistoryLine
		err := json.Unmarshal(scanner.Bytes(), &line)
		if first {
			if err != nil || line.Kind != "session" {
				return s, errors.New("historial sin cabecera")
			}
			s.Header, first = line, false
			continue
		}
		switch {
		case err != nil:
			s.Broken++
		case line.Kind == "cut":
			s.Cut = true
		case line.Kind == "alert" || line.Kind == "audio" || line.Kind == "restart" || line.Kind == "lost":
			s.Lines = append(s.Lines, line)
		default:
			s.Broken++
		}
	}
	if first {
		return s, errors.New("historial sin cabecera")
	}
	return s, scanner.Err()
}
