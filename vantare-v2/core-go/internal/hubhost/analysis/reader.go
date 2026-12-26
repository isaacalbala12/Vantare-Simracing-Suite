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
	"vantare/core/internal/flows"
	"vantare/core/internal/guard"
	"vantare/core/internal/jsonx"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/ipc/files"
)

const (
	maxRecordings = 256
	// catalogMax son las grabaciones que se listan: las 500 que guarda el
	// núcleo y las que la poda no haya podido borrar.
	catalogMax      = 600
	maxFrame        = 2 * 1024 * 1024
	helperTimeout   = 30 * time.Second
	analysisVersion = "series-summary.v1" // ipc::series::ANALYSIS_VERSION
	maxChunkSamples = 64                  // ipc::series::MAX_CHUNK_SAMPLES
	pageSize        = 256
	pageChunks      = 16
	maxLaps         = 4096
)

// ErrorCode clasifica un fallo de lectura; salvo IO, es la etiqueta que ve la
// interfaz.
type ErrorCode string

// Códigos de [Error].
const (
	Locked       ErrorCode = "analysisLocked"
	Closing      ErrorCode = "analysisClosing"
	Incompatible ErrorCode = "analysisIncompatible"
	Unreadable   ErrorCode = "analysisUnreadable"
	Missing      ErrorCode = "analysisNotFound"
	IO           ErrorCode = "io"
	Cancelled    ErrorCode = "analysisCancelled"
	Deadline     ErrorCode = "analysisTimeout"
	Changed      ErrorCode = "analysisChanged"
	Limit        ErrorCode = "analysisTooLarge"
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

func createdNs(info fs.FileInfo) int64 {
	if data, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
		return data.CreationTime.Nanoseconds()
	}
	return 0
}

// regularDirectory comprueba la raíz de grabaciones y su padre, la carpeta de
// datos: el usuario puede mover su perfil con una unión por encima.
func regularDirectory(root string) error {
	for _, path := range []string{root, filepath.Dir(root)} {
		info, err := os.Lstat(path)
		if err != nil {
			return ioError(err)
		}
		if !info.IsDir() {
			return invalid("Directorio no regular")
		}
	}
	return nil
}

func stampOf(path string) (fileStamp, error) {
	if err := regularDirectory(filepath.Dir(path)); err != nil {
		return fileStamp{}, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fileStamp{}, ioError(err)
	}
	if !files.Ordinary(path, info) {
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
		name := entry.Name()
		if files.Ordinary(filepath.Join(root, name), info) && len(name) > len(".duckdb") && strings.EqualFold(filepath.Ext(name), ".duckdb") {
			paths = append(paths, filepath.Join(root, name))
			if len(paths) > catalogMax {
				return nil, fail(Limit, "Más de 600 grabaciones")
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
	return strict.Enum(c, data, CaptureBackpressure, WriterDown, Mixed, UnknownCause)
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

// frame es una respuesta: los elementos de su lista.
type frame struct {
	fields []json.RawMessage
	err    error
}

// text devuelve la cadena en i, o "".
func text(fields []json.RawMessage, i int) (s string) {
	if i < len(fields) && json.Unmarshal(fields[i], &s) == nil {
		return s
	}
	return ""
}

// scan lee los elementos desde from con su tipo exacto: null y ausente no valen.
func scan(fields []json.RawMessage, from int, dst ...any) bool {
	for i, d := range dst {
		if from+i >= len(fields) || jsonx.Unmarshal(fields[from+i], d) != nil {
			return false
		}
	}
	return true
}

// Reader es un ayudante abierto sobre una grabación. No es concurrente. Cada
// lectura tiene su plazo y, si falla, recoge el proceso.
type Reader struct {
	cmd     *exec.Cmd
	input   io.WriteCloser
	output  chan frame
	cancel  context.Context
	path    string
	stamp   fileStamp
	summary Summary
	closed  bool
	// timed: la grabación lleva nota, sus tiempos son de cronómetro.
	timed bool
}

// Open arranca el ayudante. path debe venir de [Recordings].
func Open(cancel context.Context, exe, path string, deadline time.Time) (*Reader, error) {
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
	r := &Reader{cmd: cmd, input: input, output: make(chan frame, 1), cancel: cancel, path: path, stamp: original}
	_, noInfo := os.Lstat(path + flows.RecordingInfoSuffix)
	r.timed = noInfo == nil
	guard.Go("lector de análisis", func() { pump(output, r.output) })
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

func (r *Reader) receive(deadline time.Time) ([]json.RawMessage, error) {
	if r.cancel.Err() != nil {
		return nil, fail(Cancelled, "Lectura cancelada")
	}
	// Ninguna respuesta puede tardar más que helperTimeout, sea cual sea el plazo.
	timer := time.NewTimer(min(time.Until(deadline), helperTimeout))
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
		if next.err == nil && text(next.fields, 0) == "error" {
			kind := map[string]ErrorCode{"locked": Locked, "incompatible": Incompatible, "missing": Missing}[text(next.fields, 1)]
			if kind == "" {
				kind = Unreadable
			}
			return nil, fail(kind, text(next.fields, 2))
		}
		return next.fields, next.err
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
	if text(fields, 0) != tag {
		err = fail(Incompatible, "Estado incompatible")
	} else if !scan(fields, 1, &watermark, &finished, &attempted) {
		err = invalid("Estado inválido")
	}
	return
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
	if err == nil && (watermark != r.summary.Watermark || finished != r.summary.Finished || attempted != r.summary.Attempted) {
		err = fail(Changed, "Watermark cambiado")
	}
	return err
}

// stable lee entre dos comprobaciones de que nada cambió y cierra si algo falla.
func (r *Reader) stable(deadline time.Time, read func() error) error {
	err := r.unchanged(deadline)
	if err == nil {
		err = read()
	}
	if err == nil {
		err = r.unchanged(deadline)
	}
	if err != nil {
		r.Close()
	}
	return err
}

// Summaries lee las vueltas de la grabación.
func (r *Reader) Summaries(deadline time.Time) (Summary, error) {
	next := r.summary
	err := r.stable(deadline, func() error {
		fields, err := r.request(deadline, "summaries")
		if err != nil {
			return err
		}
		if text(fields, 0) != "summaries" || text(fields, 1) != analysisVersion {
			return fail(Incompatible, "Versión de resúmenes")
		}
		if !scan(fields, 2, &next.Total, &next.Laps) {
			return invalid("Resúmenes inválidos")
		}
		if len(next.Laps) > maxRecordings {
			return fail(Limit, "Más de 256 resúmenes")
		}
		if !scan(fields, 4, &next.Lost) {
			return invalid("Bloques perdidos inválidos")
		}
		// Null, ausente (ayudante anterior) o un texto desconocido: ninguno.
		if !scan(fields, 5, &next.RecordedCause) {
			next.RecordedCause = ""
		}
		return nil
	})
	if err != nil {
		return Summary{}, err
	}
	r.summary = next
	return next, nil
}

// metadata lee ["tag", "versión", total, filas]; ok es false si la base no tiene
// metadatos.
func metadata[T any](fields []json.RawMessage, tag, version string) (total uint64, rows []T, ok bool, err error) {
	if len(fields) == 2 && text(fields, 0) == "unsupported" && text(fields, 1) == "meta" {
		return 0, nil, false, nil
	}
	if len(fields) != 4 || text(fields, 0) != tag || text(fields, 1) != version || !scan(fields, 2, &total) ||
		json.Unmarshal(fields[3], &rows) != nil || rows == nil || len(rows) > pageSize || uint64(len(rows)) > total {
		return 0, nil, false, invalid("Metadatos inválidos")
	}
	return total, rows, true, nil
}

// Sessions son las sesiones de la grabación, la más reciente primero.
func (r *Reader) Sessions(deadline time.Time) (rows []SessionSummary, err error) {
	err = r.stable(deadline, func() error {
		fields, err := r.request(deadline, "session-summaries")
		if err != nil {
			return err
		}
		// El total cuenta filas antiguas que pueden quedar fuera de la ventana.
		if _, rows, _, err = metadata[SessionSummary](fields, "session-summaries", "series-session.v1"); err != nil {
			return err
		}
		for i := 1; i < len(rows); i++ {
			a, b := &rows[i-1], &rows[i]
			if a.Epoch < b.Epoch || a.Epoch == b.Epoch && a.Session <= b.Session {
				return invalid("Orden o identidad de sesiones inválidos")
			}
		}
		return nil
	})
	return rows, err
}

// LapTimes son los tiempos oficiales de una sesión.
func (r *Reader) LapTimes(epoch, session uint64, deadline time.Time) (laps []LapTime, err error) {
	err = r.stable(deadline, func() error {
		var after *[2]uint32
		var expected uint64
		for first := true; ; first = false {
			fields, err := r.request(deadline, "lap-times", epoch, session, after, pageSize)
			if err != nil {
				return err
			}
			total, rows, ok, err := metadata[LapTime](fields, "lap-times", "series-laps.v1")
			switch {
			case err != nil:
				return err
			case !ok && first:
				return nil
			case !ok:
				return invalid("Metadatos desaparecidos entre páginas")
			case total > maxLaps:
				return fail(Limit, "Más de 4096 vueltas por sesión")
			case !first && expected != total:
				return invalid("Total de vueltas cambiado")
			case len(rows) != int(min(total-uint64(len(laps)), pageSize)):
				return invalid("Página de vueltas incompleta")
			}
			expected = total
			for _, row := range rows {
				key := [2]uint32{row.Car, row.Lap}
				if row.Epoch != epoch || row.Session != session || after != nil && slices.Compare(key[:], after[:]) <= 0 {
					return invalid("Identidad u orden de vueltas inválidos")
				}
				after = &key
				laps = append(laps, row)
			}
			if uint64(len(laps)) == total {
				return nil
			}
		}
	})
	return laps, err
}

// samples lee las fotos de una vuelta de esta apertura, página a página; nil
// rompe la continuidad. alive corta entre páginas y deadline acota el total.
func (r *Reader) samples(lap Lap, deadline time.Time, alive func() *module.Error) ([]*Sample, *module.Error) {
	if lap.FirstChunk == 0 {
		return nil, failure(Unreadable)
	}
	var out []*Sample
	after, offset := lap.FirstChunk-1, uint64(0)
	for done := false; !done; {
		if err := alive(); err != nil {
			return nil, err
		}
		limit := time.Now().Add(helperTimeout)
		if deadline.Before(limit) {
			limit = deadline
		}
		err := r.stable(limit, func() (err error) {
			done, err = r.page(&lap, &after, &offset, &out, limit)
			return err
		})
		if err != nil {
			return nil, hostError(err)
		}
		if len(out) > MaxSamples {
			return nil, errTooLarge
		}
	}
	return out, alive()
}

// page añade un bloque de hasta pageChunks a out; done dice que la vuelta acabó.
func (r *Reader) page(lap *Lap, after, offset *uint64, out *[]*Sample, deadline time.Time) (done bool, err error) {
	fields, err := r.request(deadline, "plot-page", *after, pageChunks)
	if err != nil {
		return false, err
	}
	if text(fields, 0) != "plot-page" || text(fields, 1) != "series-plot.v1" {
		return false, fail(Incompatible, "Versión de muestras")
	}
	var chunks []chunk
	if !scan(fields, 2, &chunks) || len(chunks) > pageChunks || len(chunks) == 0 && *after < r.summary.Watermark {
		return false, invalid("Página inválida, truncada o fuera de límites")
	}
	for i := range chunks {
		c := &chunks[i]
		if c.Index <= *after || c.Index > r.summary.Watermark || len(c.Samples) > maxChunkSamples {
			return false, invalid("Orden/límite de chunks")
		}
		if lap.NextChunk != nil && c.Index >= *lap.NextChunk {
			return true, nil
		}
		if c.Epoch != lap.Epoch || c.Session != lap.Session || c.Car != lap.Car || c.Lap != lap.Lap {
			return false, fail(Changed, "Identidad cambiada")
		}
		if c.Gap || c.Index != *after+1 || c.Offset != *offset {
			*out = append(*out, nil)
		}
		if c.Offset > math.MaxUint64-uint64(len(c.Samples)) {
			return false, invalid("Offset inválido")
		}
		*after, *offset = c.Index, c.Offset+uint64(len(c.Samples))
		for j := range c.Samples {
			*out = append(*out, &c.Samples[j])
			if c.Gap {
				*out = append(*out, nil)
			}
		}
	}
	return *after >= r.summary.Watermark, nil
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
