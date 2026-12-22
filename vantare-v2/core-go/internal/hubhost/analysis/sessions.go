package analysis

import (
	"context"
	"encoding/json"
	"math"
	"path/filepath"
	"syscall"
	"time"
)

const (
	pageSize = 256
	maxLaps  = 4096
)

// metadataPage lee ["tag", "versión", total, filas]; ok es false si la base no
// tiene metadatos.
func metadataPage[T any](fields []json.RawMessage, tag, version string) (total uint64, rows []T, ok bool, err error) {
	if len(fields) == 2 && text(fields[0]) == "unsupported" && text(fields[1]) == "meta" {
		return 0, nil, false, nil
	}
	if len(fields) != 4 || text(fields[0]) != tag || text(fields[1]) != version {
		return 0, nil, false, invalid("Versión o forma de metadatos inválida")
	}
	total, valid := value[uint64](fields[2])
	if !valid {
		return 0, nil, false, invalid("Total de metadatos inválido")
	}
	rows, valid = value[[]T](fields[3])
	if !valid {
		return 0, nil, false, invalid("Filas de metadatos inválidas")
	}
	if len(rows) > pageSize || uint64(len(rows)) > total {
		return 0, nil, false, invalid("Total o límite de filas inconsistente")
	}
	return total, rows, true, nil
}

// Sessions son las sesiones de la grabación, la más reciente primero.
func (r *Reader) Sessions() ([]SessionSummary, error) {
	return r.sessionsUntil(time.Now().Add(r.timeout))
}

func (r *Reader) sessionsUntil(deadline time.Time) ([]SessionSummary, error) {
	rows, err := r.readSessions(deadline)
	return rows, r.finish(err)
}

func (r *Reader) readSessions(deadline time.Time) ([]SessionSummary, error) {
	if err := r.unchanged(deadline); err != nil {
		return nil, err
	}
	fields, err := r.request(deadline, "session-summaries")
	if err != nil {
		return nil, err
	}
	// El total cuenta filas antiguas que pueden quedar fuera de la ventana.
	_, rows, _, err := metadataPage[SessionSummary](fields, "session-summaries", "series-session.v1")
	if err != nil {
		return nil, err
	}
	for i := 1; i < len(rows); i++ {
		a, b := &rows[i-1], &rows[i]
		if a.Epoch < b.Epoch || a.Epoch == b.Epoch && a.Session <= b.Session {
			return nil, invalid("Orden o identidad de sesiones inválidos")
		}
	}
	return rows, r.unchanged(deadline)
}

// LapTimes son los tiempos oficiales de una sesión.
func (r *Reader) LapTimes(epoch, session uint64) ([]LapTime, error) {
	return r.lapTimesUntil(epoch, session, time.Now().Add(r.timeout))
}

func (r *Reader) lapTimesUntil(epoch, session uint64, deadline time.Time) ([]LapTime, error) {
	rows, err := r.readLapTimes(epoch, session, deadline)
	return rows, r.finish(err)
}

func (r *Reader) readLapTimes(epoch, session uint64, deadline time.Time) ([]LapTime, error) {
	if err := r.unchanged(deadline); err != nil {
		return nil, err
	}
	var laps []LapTime
	var after *[2]uint32
	var expected uint64
	for first := true; ; first = false {
		fields, err := r.request(deadline, "lap-times", epoch, session, after, pageSize)
		if err != nil {
			return nil, err
		}
		total, rows, ok, err := metadataPage[LapTime](fields, "lap-times", "series-laps.v1")
		if err != nil {
			return nil, err
		}
		if !ok {
			if !first {
				return nil, invalid("Metadatos desaparecidos entre páginas")
			}
			break
		}
		if total > maxLaps {
			return nil, fail(Limit, "Más de 4096 vueltas por sesión")
		}
		if !first && expected != total {
			return nil, invalid("Total de vueltas cambiado")
		}
		expected = total
		if uint64(len(laps)) > total || len(rows) != int(min(total-uint64(len(laps)), pageSize)) {
			return nil, invalid("Página de vueltas incompleta")
		}
		for _, row := range rows {
			key := [2]uint32{row.Car, row.Lap}
			if row.Epoch != epoch || row.Session != session ||
				after != nil && (key[0] < after[0] || key[0] == after[0] && key[1] <= after[1]) {
				return nil, invalid("Identidad u orden de vueltas inválidos")
			}
			after = &key
			laps = append(laps, row)
		}
		if uint64(len(laps)) == total {
			break
		}
	}
	return laps, r.unchanged(deadline)
}

// RecordingSessions son las sesiones de una grabación.
type RecordingSessions struct {
	FileName         string
	Size             int64
	Modified         int64 // ns desde 1970; 0 si no se pudo leer
	Sessions         []SessionSummary
	Readable, Locked bool
}

// SessionIndex guarda las grabaciones ya cerradas entre refrescos (Calendario).
type SessionIndex struct {
	directory string
	cache     map[string]RecordingSessions
}

// Refresh recorre el catálogo con un solo plazo de 30 s. No es concurrente.
func (x *SessionIndex) Refresh(cancel context.Context, exe, dir string) ([]RecordingSessions, error) {
	deadline := time.Now().Add(helperTimeout)
	check := func() error {
		if cancel.Err() != nil {
			return fail(Cancelled, "Índice cancelado")
		}
		if !time.Now().Before(deadline) {
			return fail(Deadline, "Plazo del índice agotado")
		}
		return nil
	}
	if err := check(); err != nil {
		return nil, err
	}
	paths, err := Recordings(dir)
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		*x = SessionIndex{}
		return nil, nil
	}
	directory, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, fail(IO, err.Error())
	}
	cache := map[string]RecordingSessions{}
	results := make([]RecordingSessions, 0, len(paths))
	for _, path := range paths {
		if err := check(); err != nil {
			return nil, err
		}
		name := filepath.Base(path)
		original, err := stampOf(path)
		if err != nil {
			if code(err) != IO {
				return nil, err
			}
			if err := regularDirectory(dir); err != nil {
				return nil, err
			}
			results = append(results, RecordingSessions{FileName: name})
			continue
		}
		if cached, ok := x.cache[name]; ok && x.directory == directory && cached.Size == original.size &&
			cached.Modified == original.modified && unlocked(path) {
			results = append(results, cached)
			cache[name] = cached
			continue
		}
		row := RecordingSessions{FileName: name, Size: original.size, Modified: original.modified}
		finished, err := indexOne(cancel, exe, path, original, deadline, &row)
		if err != nil {
			switch code(err) {
			case Cancelled, Deadline:
				return nil, err
			case Locked:
				row.Locked = true
			case IO:
				if err := regularDirectory(dir); err != nil {
					return nil, err
				}
			}
		}
		if finished {
			cache[name] = row
		}
		results = append(results, row)
	}
	if err := check(); err != nil {
		return nil, err
	}
	x.directory, x.cache = directory, cache
	return results, nil
}

func indexOne(cancel context.Context, exe, path string, original fileStamp, deadline time.Time, row *RecordingSessions) (bool, error) {
	reader, err := openUntil(cancel, exe, path, deadline, time.Until(deadline))
	if err != nil {
		return false, err
	}
	defer reader.Close()
	sessions, err := reader.sessionsUntil(deadline)
	if err != nil {
		return false, err
	}
	now, err := stampOf(path)
	if err != nil {
		return false, err
	}
	if now != original {
		return false, fail(Changed, "Grabación cambiada durante el índice")
	}
	row.Sessions, row.Readable = sessions, true
	return reader.summary.Finished, nil
}

// unlocked: negar la escritura detecta también un escritor recién abierto que
// aún no ha tocado el archivo (sus cambios pueden estar en el WAL).
func unlocked(path string) bool {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_DELETE, nil, syscall.OPEN_EXISTING,
		syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(handle)
	var info syscall.ByHandleFileInformation
	if syscall.GetFileInformationByHandle(handle, &info) != nil {
		return false
	}
	return info.FileAttributes&(syscall.FILE_ATTRIBUTE_DIRECTORY|syscall.FILE_ATTRIBUTE_REPARSE_POINT) == 0 &&
		info.FileSizeHigh <= math.MaxInt32
}
