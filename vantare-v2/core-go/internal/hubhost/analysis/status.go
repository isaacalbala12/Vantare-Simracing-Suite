package analysis

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"vantare/core/internal/jsonx"

	"golang.org/x/sys/windows"

	"vantare/core/internal/hubhost/strict"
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
	MaxRecordings uint64 `json:"maxRecordings" required:"true"`
	MaxBytes      uint64 `json:"maxBytes" required:"true"`
}

// PruneItem es un archivo que la poda tocó.
type PruneItem struct {
	Name         string `json:"name" required:"true"`
	SizeBytes    uint64 `json:"sizeBytes" required:"true"`
	ModifiedAtMs uint64 `json:"modifiedAtMs" required:"true"`
	Reason       string `json:"reason" required:"true"` // count, bytes, orphan
	Result       string `json:"result" required:"true"` // deleted, skippedInUse, error
}

// LastPrune es la última poda.
type LastPrune struct {
	AtMs  uint64      `json:"atMs" required:"true"`
	Items []PruneItem `json:"items" required:"true"`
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
	name, _ := strings.CutSuffix(file, ".duckdb")
	_, pid, _ := strings.Cut(strings.TrimPrefix(name, "series-"), "-")
	id, err := strconv.ParseUint(pid, 10, 32)
	return !ok || err != nil || processOwns(uint32(id), epoch, coreImage)
}

// bornInTime: el núcleo toma la época al arrancar; quien reutiliza su PID nace
// después. El minuto cubre un ajuste del reloj. created es un FILETIME.
func bornInTime(created, epochMs uint64) bool {
	const unixEpochSince1601Ms, margin = 11_644_473_600_000, 60_000
	born := created / 10_000
	return born < unixEpochSince1601Ms || born-unixEpochSince1601Ms <= epochMs+margin
}

func processOwns(pid uint32, epochMs uint64, image string) bool {
	const stillActive = 259
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		// «Parámetro no válido» es que ese PID no existe.
		return err != windows.ERROR_INVALID_PARAMETER
	}
	defer windows.CloseHandle(process)
	var exit uint32
	if windows.GetExitCodeProcess(process, &exit) == nil && exit != stillActive {
		return false
	}
	buffer := make([]uint16, 1024)
	length := uint32(len(buffer))
	if windows.QueryFullProcessImageName(process, 0, &buffer[0], &length) == nil {
		path := windows.UTF16ToString(buffer[:length])
		if !strings.EqualFold(path[strings.LastIndexAny(path, `\/`)+1:], image) {
			return false
		}
	}
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(process, &created, &exited, &kernel, &user) != nil {
		return true
	}
	return bornInTime(uint64(created.HighDateTime)<<32|uint64(created.LowDateTime), epochMs)
}

// coreStatus es recording-status.json tal como lo escribe el núcleo.
type coreStatus struct {
	Schema           string           `json:"schema" required:"true"`
	State            string           `json:"state" required:"true"`
	File             *string          `json:"file" required:"true"`
	Cause            *string          `json:"cause" required:"true"`
	StartedAtMs      uint64           `json:"startedAtMs" required:"true"`
	DurableWatermark *string          `json:"durableWatermark" required:"true"`
	Attempted        *string          `json:"attempted" required:"true"`
	Limits           RecordingLimits  `json:"limits" required:"true"`
	LastPrune        LastPrune        `json:"lastPrune" required:"true"`
	Previous         *json.RawMessage `json:"previous"`
}

var (
	pruneReasons = map[string]string{"cuota de nº": "count", "cuota de bytes": "bytes", "huérfano": "orphan"}
	pruneResults = map[string]string{"borrada": "deleted", "omitida en uso": "skippedInUse", "error": "error"}
)

// canonical: nil o un u64 escrito como lo escribiría Rust.
func canonical(s *string) bool {
	if s == nil {
		return true
	}
	n, err := strconv.ParseUint(*s, 10, 64)
	return err == nil && strconv.FormatUint(n, 10) == *s
}

// projectStatus convierte lo del núcleo en lo que se enseña; cualquier forma
// inesperada descarta el estado entero, salvo en previous.
func projectStatus(data []byte, root string, paths map[string]string, alive func(string) bool) *RecordingStatus {
	var v coreStatus
	if jsonx.Unmarshal(data, &v) != nil || v.Schema != "vantare.recording-status.v1" ||
		v.State != "recording" && v.State != "degraded" && v.State != "stopped" ||
		v.File != nil && !recordingName(*v.File) || !canonical(v.DurableWatermark) || !canonical(v.Attempted) ||
		len(v.LastPrune.Items) > pruneMax {
		return nil
	}
	safe := max(v.StartedAtMs, v.Limits.MaxRecordings, v.Limits.MaxBytes, v.LastPrune.AtMs)
	for i := range v.LastPrune.Items {
		item := &v.LastPrune.Items[i]
		safe = max(safe, item.SizeBytes, item.ModifiedAtMs)
		item.Reason, item.Result = pruneReasons[item.Reason], pruneResults[item.Result]
		if !recordingName(item.Name) || item.Reason == "" || item.Result == "" {
			return nil
		}
	}
	if safe >= 1<<53 {
		return nil
	}
	out := &RecordingStatus{State: v.State, StartedAtMs: v.StartedAtMs, DurableWatermark: v.DurableWatermark,
		Attempted: v.Attempted, Limits: v.Limits, LastPrune: v.LastPrune}
	said := ""
	if v.Cause != nil {
		said = *v.Cause
	}
	// Un corte del núcleo deja su JSON como estaba: si nadie va a escribir, es
	// una parada, sin causa inventada.
	if expectsWriter(v.State, said) && v.File != nil && !alive(*v.File) {
		out.State = "stopped"
	} else if v.Cause != nil {
		cause := causes[said]
		// stopped + invalidDirectory solo lo dice el anfitrión (una carpeta que
		// no es normal); del núcleo es un fallo pasajero.
		if cause == "" || v.State == "stopped" && cause == "invalidDirectory" {
			cause = "unknown"
		}
		out.Cause = &cause
	}
	if v.File != nil {
		for id, path := range paths {
			if path == filepath.Join(root, *v.File) {
				out.RowID = &id
				break
			}
		}
	}
	var previous Previous
	if v.Previous != nil && strict.Unmarshal(*v.Previous, &previous) == nil &&
		previous.Cause == "writerDown" && previous.StartedAtMs < 1<<53 {
		out.Previous = &previous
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
	return projectStatus(statusFile(root, statusLimit), root, paths, alive)
}
