package analysis

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"vantare/core/internal/ipc/files"
)

const (
	pruneMax    = 50
	statusLimit = 64 * 1024
	// coreImage es el ejecutable del núcleo.
	coreImage = "vantare-core.exe"
	// Con esta causa el guardado cayó del todo: el núcleo ya no vuelve a escribir.
	writerDownCause = "writer caído"
)

// Previous es la grabación anterior que paró la caída del guardado.
type Previous struct {
	StartedAtMs uint64 `json:"startedAtMs"`
	Cause       string `json:"cause"`
}

// RecordingLimits son las cuotas de grabación.
type RecordingLimits struct {
	MaxRecordings uint64 `json:"maxRecordings"`
	MaxBytes      uint64 `json:"maxBytes"`
}

// PruneItem es un archivo que la poda tocó.
type PruneItem struct {
	Name         string `json:"name"`
	SizeBytes    uint64 `json:"sizeBytes"`
	ModifiedAtMs uint64 `json:"modifiedAtMs"`
	Reason       string `json:"reason"` // count, bytes, orphan
	Result       string `json:"result"` // deleted, skippedInUse, error
}

// LastPrune es la última poda.
type LastPrune struct {
	AtMs  uint64      `json:"atMs"`
	Items []PruneItem `json:"items"`
}

// RecordingStatus es lo que se enseña del estado de grabación del núcleo.
type RecordingStatus struct {
	State            string          `json:"state"` // recording, degraded, stopped
	Cause            *string         `json:"cause" strict:"required"`
	RowID            *string         `json:"rowId" strict:"required"`
	StartedAtMs      uint64          `json:"startedAtMs"`
	DurableWatermark *string         `json:"durableWatermark" strict:"required"`
	Attempted        *string         `json:"attempted" strict:"required"`
	Limits           RecordingLimits `json:"limits"`
	LastPrune        LastPrune       `json:"lastPrune"`
	Previous         *Previous       `json:"previous,omitempty"`
}

var causes = map[string]string{
	"directorio inválido":                   "invalidDirectory",
	"helper ausente":                        "helperMissing",
	"volumen sin enlaces duros (NTFS/ReFS)": "volumeWithoutHardLinks",
	writerDownCause:                         "writerDown",
	"finish vencido":                        "finishTimeout",
	"cuota no alcanzada":                    "quotaUnmet",
	"poda incompleta":                       "pruneIncomplete",
}

func digits(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }

func pair(s string) bool {
	a, b, ok := strings.Cut(s, "-")
	return ok && digits(a) && digits(b)
}

func databaseName(s string) bool {
	rest, ok1 := strings.CutPrefix(s, "series-")
	rest, ok2 := strings.CutSuffix(rest, ".duckdb")
	return ok1 && ok2 && pair(rest)
}

// recordingName usa la misma gramática que la poda del núcleo.
func recordingName(name string) bool {
	if name == "" || strings.ContainsAny(name, `/\:`) || strings.Contains(name, "..") {
		return false
	}
	base, suffix, creating := strings.Cut(name, ".creating-")
	return databaseName(name) || creating && databaseName(base) && pair(suffix)
}

// recordingEpochMs saca la fecha de series-<época>-<pid>.duckdb (ms, o ns si el
// nombre ya existía). La fecha de creación del archivo se reinicia al copiarlo.
func recordingEpochMs(path string, nowMs uint64) (uint64, bool) {
	const nanosFrom, futureMargin = 100_000_000_000_000, 24 * 60 * 60 * 1000
	rest, ok1 := strings.CutPrefix(filepath.Base(path), "series-")
	rest, ok2 := strings.CutSuffix(rest, ".duckdb")
	epoch, _, ok3 := strings.Cut(rest, "-")
	if !ok1 || !ok2 || !ok3 || !digits(epoch) {
		return 0, false
	}
	ms, err := strconv.ParseUint(epoch, 10, 64)
	if err != nil {
		return 0, false
	}
	if ms >= nanosFrom {
		ms /= 1_000_000
	}
	return ms, ms > 0 && ms <= nowMs+futureMargin
}

func expectsWriter(state, cause string) bool {
	return state == "recording" || state == "degraded" && cause != writerDownCause
}

// coreAlive dice si sigue en marcha el núcleo que nombra la grabación. Cualquier
// duda cuenta como vivo.
func coreAlive(file string) bool {
	epoch, ok := recordingEpochMs(file, uint64(time.Now().UnixMilli()))
	rest, ok1 := strings.CutPrefix(file, "series-")
	rest, ok2 := strings.CutSuffix(rest, ".duckdb")
	_, pid, ok3 := strings.Cut(rest, "-")
	id, err := strconv.ParseUint(pid, 10, 32)
	if !ok || !ok1 || !ok2 || !ok3 || err != nil {
		return true
	}
	return processOwns(uint32(id), epoch, coreImage)
}

// bornInTime: el núcleo toma la época al arrancar; quien reutiliza su PID nace
// después. El minuto cubre un ajuste del reloj. created es un FILETIME.
func bornInTime(created, epochMs uint64) bool {
	const unixEpochSince1601Ms, margin = 11_644_473_600_000, 60_000
	born := created / 10_000
	if born < unixEpochSince1601Ms {
		return true
	}
	return born-unixEpochSince1601Ms <= epochMs+margin
}

var queryImage = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryFullProcessImageNameW")

func processOwns(pid uint32, epochMs uint64, image string) bool {
	const queryLimited, invalidParameter, stillActive = 0x1000, 87, 259
	process, err := syscall.OpenProcess(queryLimited, false, pid)
	if err != nil {
		// «Parámetro no válido» es que ese PID no existe.
		return err != syscall.Errno(invalidParameter)
	}
	defer syscall.CloseHandle(process)
	var exit uint32
	if syscall.GetExitCodeProcess(process, &exit) == nil && exit != stillActive {
		return false
	}
	buffer := make([]uint16, 1024)
	length := uint32(len(buffer))
	named, _, _ := queryImage.Call(uintptr(process), 0, uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&length)))
	if named != 0 {
		path := syscall.UTF16ToString(buffer[:length])
		if !strings.EqualFold(path[strings.LastIndexAny(path, `\/`)+1:], image) {
			return false
		}
	}
	var created, exited, kernel, user syscall.Filetime
	if syscall.GetProcessTimes(process, &created, &exited, &kernel, &user) != nil {
		return true
	}
	return bornInTime(uint64(created.HighDateTime)<<32|uint64(created.LowDateTime), epochMs)
}

// Lectores tolerantes del JSON del núcleo: false rechaza el estado entero.

func safe(v any) (uint64, bool) {
	number, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseUint(string(number), 10, 64)
	return n, err == nil && n < 1<<53
}

// optional exige que la clave esté; null vale.
func optional(m map[string]any, key string) (*string, bool) {
	v, present := m[key]
	if !present {
		return nil, false
	}
	if v == nil {
		return nil, true
	}
	s, ok := v.(string)
	return &s, ok
}

func decimal(m map[string]any, key string) (*string, bool) {
	s, ok := optional(m, key)
	if !ok || s == nil {
		return s, ok
	}
	n, err := strconv.ParseUint(*s, 10, 64)
	return s, err == nil && strconv.FormatUint(n, 10) == *s
}

func previousOf(v any) *Previous {
	m, ok := v.(map[string]any)
	if !ok || len(m) != 2 || m["cause"] != "writerDown" {
		return nil
	}
	started, ok := safe(m["startedAtMs"])
	if !ok {
		return nil
	}
	return &Previous{started, "writerDown"}
}

func object(data []byte) map[string]any {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var v map[string]any
	if d.Decode(&v) != nil {
		return nil
	}
	if _, err := d.Token(); err != io.EOF {
		return nil
	}
	return v
}

func projectStatus(v map[string]any, root string, paths map[string]string, alive func(string) bool) *RecordingStatus {
	if v["schema"] != "vantare.recording-status.v1" {
		return nil
	}
	state, _ := v["state"].(string)
	if state != "recording" && state != "degraded" && state != "stopped" {
		return nil
	}
	file, ok := optional(v, "file")
	if !ok || file != nil && !recordingName(*file) {
		return nil
	}
	reported, ok := optional(v, "cause")
	if !ok {
		return nil
	}
	said := ""
	if reported != nil {
		said = *reported
	}
	// Un corte del núcleo deja su JSON como estaba: si nadie va a escribir, es
	// una parada, sin causa inventada.
	dead := expectsWriter(state, said) && file != nil && !alive(*file)
	out := &RecordingStatus{}
	if dead {
		state = "stopped"
	} else if reported != nil {
		cause := causes[said]
		if cause == "" {
			cause = "unknown"
		}
		// stopped + invalidDirectory solo lo dice el anfitrión (una carpeta que
		// no es normal); del núcleo es un fallo pasajero.
		if state == "stopped" && cause == "invalidDirectory" {
			cause = "unknown"
		}
		out.Cause = &cause
	}
	out.State = state
	if file != nil {
		for id, path := range paths {
			if path == filepath.Join(root, *file) {
				out.RowID = &id
				break
			}
		}
	}
	limits, ok1 := v["limits"].(map[string]any)
	prune, ok2 := v["lastPrune"].(map[string]any)
	if !ok1 || !ok2 {
		return nil
	}
	raw, ok := prune["items"].([]any)
	if !ok || len(raw) > pruneMax {
		return nil
	}
	out.LastPrune.Items = make([]PruneItem, 0, len(raw))
	for _, entry := range raw {
		item, ok := entry.(map[string]any)
		if !ok {
			return nil
		}
		name, ok := item["name"].(string)
		if !ok || !recordingName(name) {
			return nil
		}
		reason := map[any]string{"cuota de nº": "count", "cuota de bytes": "bytes", "huérfano": "orphan"}
		result := map[any]string{"borrada": "deleted", "omitida en uso": "skippedInUse", "error": "error"}
		why, _ := item["reason"].(string)
		what, _ := item["result"].(string)
		size, ok1 := safe(item["sizeBytes"])
		modified, ok2 := safe(item["modifiedAtMs"])
		if reason[why] == "" || result[what] == "" || !ok1 || !ok2 {
			return nil
		}
		out.LastPrune.Items = append(out.LastPrune.Items, PruneItem{name, size, modified, reason[why], result[what]})
	}
	out.Previous = previousOf(v["previous"])
	var ok3, ok4, ok5, ok6, ok7, ok8 bool
	out.StartedAtMs, ok3 = safe(v["startedAtMs"])
	out.DurableWatermark, ok4 = decimal(v, "durableWatermark")
	out.Attempted, ok5 = decimal(v, "attempted")
	out.Limits.MaxRecordings, ok6 = safe(limits["maxRecordings"])
	out.Limits.MaxBytes, ok7 = safe(limits["maxBytes"])
	out.LastPrune.AtMs, ok8 = safe(prune["atMs"])
	if !ok3 || !ok4 || !ok5 || !ok6 || !ok7 || !ok8 {
		return nil
	}
	return out
}

// statusFile lee recording-status.json sin seguir enlaces.
func statusFile(root string, limit int64) []byte {
	path := filepath.Join(root, "recording-status.json")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || reparse(info) || info.Size() > limit {
		return nil
	}
	// El núcleo reemplaza el archivo de forma atómica mientras se lee.
	file, err := files.OpenShared(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil
	}
	return data
}

func readStatus(root string, paths map[string]string, alive func(string) bool) *RecordingStatus {
	if err := regularDirectory(root); err != nil {
		// Un enlace, una unión o un archivo en su lugar: no se lee y se dice.
		if code(err) != Unreadable {
			return nil
		}
		cause := "invalidDirectory"
		return &RecordingStatus{State: "stopped", Cause: &cause, LastPrune: LastPrune{Items: []PruneItem{}}}
	}
	v := object(statusFile(root, statusLimit))
	if v == nil {
		return nil
	}
	return projectStatus(v, root, paths, alive)
}
