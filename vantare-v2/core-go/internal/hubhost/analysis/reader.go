package analysis

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	maxRecordings   = 256
	maxFrame        = 2 * 1024 * 1024
	helperTimeout   = 30 * time.Second
	analysisVersion = "series-summary.v1" // ipc::series::ANALYSIS_VERSION
	maxChunkSamples = 64                  // ipc::series::MAX_CHUNK_SAMPLES
)

// ErrorCode clasifica un fallo de lectura.
type ErrorCode int

// Códigos de [Error].
const (
	Locked ErrorCode = iota + 1
	Incompatible
	Unreadable
	Missing
	IO
	Cancelled
	Deadline
	Changed
	Limit
)

// Error es un fallo de lectura; Diagnostic no sale hacia la interfaz.
type Error struct {
	Code       ErrorCode
	Diagnostic string
}

func (e *Error) Error() string { return e.Diagnostic }

func fail(code ErrorCode, diagnostic string) error { return &Error{code, diagnostic} }

func invalid(diagnostic string) error { return fail(Unreadable, diagnostic) }

func code(err error) ErrorCode {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return IO
}

func ioError(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return fail(Missing, err.Error())
	}
	return fail(IO, err.Error())
}

type fileStamp struct {
	size              int64
	created, modified int64
}

func reparse(info fs.FileInfo) bool {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && data.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

func createdNs(info fs.FileInfo) int64 {
	if data, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
		return data.CreationTime.Nanoseconds()
	}
	return 0
}

// regularDirectory comprueba la raíz de grabaciones y sus padres solo hasta la
// carpeta de datos: el usuario puede mover su perfil con una unión por encima.
func regularDirectory(root string) error {
	data := filepath.Dir(root)
	for path := root; ; path = filepath.Dir(path) {
		info, err := os.Lstat(path)
		if err != nil {
			return ioError(err)
		}
		if !info.IsDir() || reparse(info) {
			return invalid("Directorio no regular")
		}
		if path == data || filepath.Dir(path) == path {
			return nil
		}
	}
}

func stampOf(path string) (fileStamp, error) {
	if err := regularDirectory(filepath.Dir(path)); err != nil {
		return fileStamp{}, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fileStamp{}, ioError(err)
	}
	if !info.Mode().IsRegular() || reparse(info) {
		return fileStamp{}, invalid("Archivo no regular")
	}
	return fileStamp{info.Size(), createdNs(info), info.ModTime().UnixNano()}, nil
}

// Recordings lista las grabaciones; no crea la raíz ni sigue enlaces.
func Recordings(root string) ([]string, error) {
	if err := regularDirectory(root); err != nil {
		if code(err) == Missing {
			return nil, nil
		}
		return nil, err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, fail(IO, err.Error())
	}
	var paths []string
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			return nil, fail(IO, err.Error())
		}
		if info.Mode().IsRegular() && !reparse(info) && strings.EqualFold(filepath.Ext(entry.Name()), ".duckdb") && len(entry.Name()) > len(".duckdb") {
			paths = append(paths, filepath.Join(root, entry.Name()))
			if len(paths) > maxRecordings {
				return nil, fail(Limit, "Más de 256 grabaciones")
			}
		}
	}
	slices.Sort(paths)
	return paths, nil
}

// LossCause es el motivo anotado de los bloques perdidos.
type LossCause string

// Motivos de pérdida.
const (
	CaptureBackpressure LossCause = "captureBackpressure"
	WriterDown          LossCause = "writerDown"
	Mixed               LossCause = "mixed"
	UnknownCause        LossCause = "unknown"
)

func (c *LossCause) UnmarshalJSON(data []byte) error {
	return enum(data, c, CaptureBackpressure, WriterDown, Mixed, UnknownCause)
}

// Summary está ligado a una apertura: no acepta resúmenes de otro archivo.
type Summary struct {
	Watermark, Attempted, Total uint64
	Finished                    bool
	Laps                        []Lap
	// Lost son los bloques que el núcleo descartó antes de uno guardado.
	Lost uint64
	// RecordedCause es "" si no hay motivo legible.
	RecordedCause LossCause
}

// LostTail es la cola descartada que nunca llegó a la base; solo se sabe con Finished.
func (s *Summary) LostTail() uint64 {
	if !s.Finished || s.Attempted < s.Watermark {
		return 0
	}
	return s.Attempted - s.Watermark
}

// Complete: final confirmado y ningún bloque perdido, ni en medio ni al final.
func (s *Summary) Complete() bool { return s.Finished && s.Lost == 0 && s.LostTail() == 0 }

// LossCause es nil sin pérdidas; nunca se deduce el motivo.
func (s *Summary) LossCause() *LossCause {
	if s.Lost == 0 && s.LostTail() == 0 {
		return nil
	}
	cause := s.RecordedCause
	if cause == "" {
		cause = UnknownCause
	}
	return &cause
}

type frame struct {
	fields []json.RawMessage
	err    error
}

// Reader es un ayudante abierto sobre una grabación. No es concurrente.
type Reader struct {
	cmd     *exec.Cmd
	input   io.WriteCloser
	output  chan frame
	cancel  context.Context
	timeout time.Duration
	opening *byte
	path    string
	stamp   fileStamp
	summary Summary
	closed  bool
}

// Open arranca el ayudante. path debe venir de [Recordings].
func Open(cancel context.Context, exe, path string) (*Reader, error) {
	return openUntil(cancel, exe, path, time.Now().Add(helperTimeout), helperTimeout)
}

func openUntil(cancel context.Context, exe, path string, deadline time.Time, timeout time.Duration) (*Reader, error) {
	if !time.Now().Before(deadline) {
		return nil, fail(Deadline, "Plazo de storage agotado")
	}
	original, err := stampOf(path)
	if err != nil {
		return nil, err
	}
	if cancel.Err() != nil {
		return nil, fail(Cancelled, "Lectura cancelada")
	}
	cmd := exec.Command(exe, path, "--read-only")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x0800_0000} // CREATE_NO_WINDOW
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, fail(IO, err.Error())
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fail(IO, err.Error())
	}
	if err := cmd.Start(); err != nil {
		return nil, fail(IO, err.Error())
	}
	r := &Reader{cmd: cmd, input: input, output: make(chan frame, 1), cancel: cancel,
		timeout: timeout, opening: new(byte), path: path, stamp: original}
	go pump(output, r.output)
	ready, err := r.receive(deadline)
	if err == nil {
		r.summary.Watermark, r.summary.Finished, r.summary.Attempted, err = state(ready, "ready")
	}
	if err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}

// pump nunca se bloquea: una respuesta que nadie pidió corta la lectura.
func pump(output io.Reader, frames chan<- frame) {
	defer close(frames)
	reader := bufio.NewReader(output)
	for {
		next := readResponse(reader)
		select {
		case frames <- next:
		default:
			return
		}
		if next.err != nil {
			return
		}
	}
}

func readResponse(r *bufio.Reader) frame {
	var line []byte
	for {
		part, err := r.ReadSlice('\n')
		line = append(line, part...)
		if len(line) > maxFrame || err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			return frame{err: invalid("Respuesta truncada o fuera de límites")}
		}
		if err == nil {
			break
		}
	}
	var fields []json.RawMessage
	// Un JSON que no es una lista llega vacío: es una respuesta incompatible.
	if err := json.Unmarshal(line, &fields); err != nil && !json.Valid(line) {
		return frame{err: invalid(err.Error())}
	}
	return frame{fields: fields}
}

// field devuelve el elemento i o null.
func field(fields []json.RawMessage, i int) json.RawMessage {
	if i < len(fields) {
		return fields[i]
	}
	return json.RawMessage("null")
}

func text(raw json.RawMessage) (s string) {
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

// value exige el tipo exacto: null no vale.
func value[T any](raw json.RawMessage) (T, bool) {
	var v *T
	if json.Unmarshal(raw, &v) != nil || v == nil {
		var zero T
		return zero, false
	}
	return *v, true
}

func (r *Reader) receive(deadline time.Time) ([]json.RawMessage, error) {
	if r.cancel.Err() != nil {
		return nil, fail(Cancelled, "Lectura cancelada")
	}
	left := time.Until(deadline)
	if left <= 0 {
		return nil, fail(Deadline, "Plazo de storage agotado")
	}
	timer := time.NewTimer(left)
	defer timer.Stop()
	select {
	case <-r.cancel.Done():
		return nil, fail(Cancelled, "Lectura cancelada")
	case <-timer.C:
		return nil, fail(Deadline, "Plazo de storage agotado")
	case next, ok := <-r.output:
		if !ok {
			return nil, invalid("Storage desconectado")
		}
		if next.err != nil {
			return nil, next.err
		}
		if text(field(next.fields, 0)) == "error" {
			kind := Unreadable
			switch text(field(next.fields, 1)) {
			case "locked":
				kind = Locked
			case "incompatible":
				kind = Incompatible
			case "missing":
				kind = Missing
			}
			return nil, fail(kind, text(field(next.fields, 2)))
		}
		return next.fields, nil
	}
}

func (r *Reader) request(deadline time.Time, command ...any) ([]json.RawMessage, error) {
	if r.closed {
		return nil, fail(Cancelled, "Lector cerrado")
	}
	if !time.Now().Before(deadline) {
		return nil, fail(Deadline, "Plazo de storage agotado")
	}
	line, err := json.Marshal(command)
	if err != nil {
		return nil, invalid(err.Error())
	}
	if _, err := r.input.Write(append(line, '\n')); err != nil {
		return nil, fail(IO, err.Error())
	}
	return r.receive(deadline)
}

func state(fields []json.RawMessage, tag string) (watermark uint64, finished bool, attempted uint64, err error) {
	if text(field(fields, 0)) != tag {
		return 0, false, 0, fail(Incompatible, "Estado incompatible")
	}
	watermark, ok1 := value[uint64](field(fields, 1))
	finished, ok2 := value[bool](field(fields, 2))
	attempted, ok3 := value[uint64](field(fields, 3))
	if !ok1 || !ok2 || !ok3 {
		return 0, false, 0, invalid("Estado inválido")
	}
	return watermark, finished, attempted, nil
}

// unchanged comprueba que ni el archivo ni el watermark han cambiado.
func (r *Reader) unchanged(deadline time.Time) error {
	now, err := stampOf(r.path)
	if err != nil {
		return err
	}
	if now != r.stamp {
		return fail(Changed, "Archivo sustituido")
	}
	fields, err := r.request(deadline, "status")
	if err != nil {
		return err
	}
	watermark, finished, attempted, err := state(fields, "status")
	if err != nil {
		return err
	}
	if watermark != r.summary.Watermark || finished != r.summary.Finished || attempted != r.summary.Attempted {
		return fail(Changed, "Watermark cambiado")
	}
	return nil
}

// finish cierra el lector ante cualquier fallo.
func (r *Reader) finish(err error) error {
	if err != nil {
		r.Close()
	}
	return err
}

// Summaries lee las vueltas de la grabación.
func (r *Reader) Summaries() (Summary, error) {
	return r.summariesUntil(time.Now().Add(r.timeout))
}

func (r *Reader) summariesUntil(deadline time.Time) (Summary, error) {
	err := r.readSummaries(deadline)
	if err != nil {
		return Summary{}, r.finish(err)
	}
	return r.summary, nil
}

func (r *Reader) readSummaries(deadline time.Time) error {
	if err := r.unchanged(deadline); err != nil {
		return err
	}
	fields, err := r.request(deadline, "summaries")
	if err != nil {
		return err
	}
	if text(field(fields, 0)) != "summaries" || text(field(fields, 1)) != analysisVersion {
		return fail(Incompatible, "Versión de resúmenes")
	}
	total, ok := value[uint64](field(fields, 2))
	if !ok {
		return invalid("Total inválido")
	}
	var laps []Lap
	if decodeSeriesRows(field(fields, 3), &laps) != nil {
		return invalid("Resúmenes inválidos")
	}
	if len(laps) > maxRecordings {
		return fail(Limit, "Más de 256 resúmenes")
	}
	lost, ok := value[uint64](field(fields, 4))
	if !ok {
		return invalid("Bloques perdidos inválidos")
	}
	// Null, ausente (ayudante anterior) o un texto desconocido: ninguno.
	cause, _ := value[LossCause](field(fields, 5))
	if err := r.unchanged(deadline); err != nil {
		return err
	}
	r.summary.Total, r.summary.Laps, r.summary.Lost, r.summary.RecordedCause = total, laps, lost, cause
	return nil
}

// Cursor lo guarda el anfitrión; nunca se reconstruye desde la interfaz.
type Cursor struct {
	opening *byte
	lap     Lap
	after   uint64
	offset  uint64
	Done    bool
}

// Page son las fotos de unos bloques; nil rompe la continuidad.
type Page struct {
	Chunks  int
	Samples []*Sample
}

func sameLap(a, b *Lap) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func (r *Reader) knows(lap *Lap) bool {
	return slices.ContainsFunc(r.summary.Laps, func(other Lap) bool { return sameLap(&other, lap) })
}

// Cursor empieza a leer una vuelta de esta apertura.
func (r *Reader) Cursor(lap Lap) (*Cursor, error) {
	if lap.FirstChunk == 0 {
		return nil, invalid("Primer chunk inválido: índice cero")
	}
	if !r.knows(&lap) {
		return nil, fail(Changed, "Resumen de otra apertura")
	}
	return &Cursor{opening: r.opening, lap: lap, after: lap.FirstChunk - 1}, nil
}

// Page lee hasta limit bloques.
func (r *Reader) Page(cursor *Cursor, limit int) (Page, error) {
	page, err := r.readPage(cursor, limit, time.Now().Add(r.timeout))
	return page, r.finish(err)
}

func (r *Reader) readPage(cursor *Cursor, limit int, deadline time.Time) (Page, error) {
	var page Page
	if limit < 1 || limit > 16 {
		return page, fail(Limit, "Página: 1..16 chunks")
	}
	if r.opening != cursor.opening || !r.knows(&cursor.lap) {
		return page, fail(Changed, "Identidad cambiada")
	}
	if err := r.unchanged(deadline); err != nil {
		return page, err
	}
	if cursor.Done {
		return page, nil
	}
	fields, err := r.request(deadline, "plot-page", cursor.after, limit)
	if err != nil {
		return page, err
	}
	if text(field(fields, 0)) != "plot-page" || text(field(fields, 1)) != "series-plot.v1" {
		return page, fail(Incompatible, "Versión de muestras")
	}
	var chunks []chunk
	if decodeSeriesRows(field(fields, 2), &chunks) != nil {
		return page, invalid("Página inválida")
	}
	if len(chunks) > limit || len(chunks) == 0 && cursor.after < r.summary.Watermark {
		return page, invalid("Página truncada/fuera de límites")
	}
	for i := range chunks {
		c := &chunks[i]
		if c.Index <= cursor.after || c.Index > r.summary.Watermark || len(c.Samples) > maxChunkSamples {
			return page, invalid("Orden/límite de chunks")
		}
		if cursor.lap.NextChunk != nil && c.Index >= *cursor.lap.NextChunk {
			cursor.Done = true
			break
		}
		if c.Epoch != cursor.lap.Epoch || c.Session != cursor.lap.Session || c.Car != cursor.lap.Car || c.Lap != cursor.lap.Lap {
			return page, fail(Changed, "Identidad cambiada")
		}
		if c.Gap || c.Index != cursor.after+1 || c.Offset != cursor.offset {
			page.Samples = append(page.Samples, nil)
		}
		cursor.after = c.Index
		if c.Offset > math.MaxUint64-uint64(len(c.Samples)) {
			return page, invalid("Offset inválido")
		}
		cursor.offset = c.Offset + uint64(len(c.Samples))
		page.Chunks++
		for j := range c.Samples {
			page.Samples = append(page.Samples, &c.Samples[j])
			if c.Gap {
				page.Samples = append(page.Samples, nil)
			}
		}
	}
	cursor.Done = cursor.Done || cursor.after >= r.summary.Watermark
	return page, r.unchanged(deadline)
}

// Close mata y recoge el proceso.
func (r *Reader) Close() {
	if r.closed {
		return
	}
	r.closed = true
	_ = r.cmd.Process.Kill()
	_ = r.cmd.Wait()
	for range r.output { // pump termina con la salida cerrada
	}
}
