// Poda de arranque de las grabaciones: sin SQL, sin seguir enlaces y nunca
// desde adquisición.

package runtimeservice

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"vantare/core/internal/flows"
)

const (
	// Desde que hay una por sesión del juego, 500 (antes 200, una por arranque).
	maxRecordings = 500
	maxBytes      = 5 << 30
	orphanMinAge  = 10 * time.Minute
	maxPruneItems = 50
)

type counts struct {
	Recordings uint64 `json:"recordings"`
	Bytes      uint64 `json:"bytes"`
}

type pruneItem struct {
	Name         string `json:"name"`
	SizeBytes    uint64 `json:"sizeBytes"`
	ModifiedAtMs uint64 `json:"modifiedAtMs"`
	Reason       string `json:"reason"`
	Result       string `json:"result"`
}

type pruneReport struct {
	AtMs       uint64      `json:"atMs"`
	Items      []pruneItem `json:"items"`
	counts     counts
	quotaUnmet bool
}

type candidate struct {
	path, name string
	modified   time.Time
	bytes      uint64
	orphan     bool
	empty      bool // grabación en la que nunca hubo muestras
}

func info(database string) string { return database + flows.RecordingInfoSuffix }

// dropStrayInfo quita las notas viejas cuya base ya no está.
func dropStrayInfo(directory string, now time.Time) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return
	}
	for _, entry := range entries {
		base, ok := strings.CutSuffix(entry.Name(), flows.RecordingInfoSuffix)
		if !ok {
			base, ok = strings.CutSuffix(entry.Name(), flows.RecordingGameSuffix)
			base += ".duckdb"
		}
		if !ok || !isDatabase(base) || !entry.Type().IsRegular() {
			continue
		}
		if _, err := os.Lstat(filepath.Join(directory, base)); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if stat, err := entry.Info(); err == nil && now.Sub(stat.ModTime()) > orphanMinAge {
			if err := os.Remove(filepath.Join(directory, entry.Name())); err != nil {
				log.Printf("poda %s: %v", entry.Name(), err)
			}
		}
	}
}

func millis(t time.Time) uint64 { return uint64(max(t.UnixMilli(), 0)) }

func digits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

func numericPair(s string) bool {
	a, b, ok := strings.Cut(s, "-")
	return ok && digits(a) && digits(b)
}

func isDatabase(name string) bool {
	rest, ok := strings.CutPrefix(name, "series-")
	if !ok {
		return false
	}
	rest, ok = strings.CutSuffix(rest, ".duckdb")
	return ok && numericPair(rest)
}

func isCreating(name string) bool {
	base, suffix, ok := strings.Cut(name, ".creating-")
	return ok && isDatabase(base) && numericPair(suffix)
}

func wal(path string) string { return path + ".wal" }

// plain: visto como él mismo, ni enlace ni unión ni otro punto de reanálisis.
// Desde ADR 0111 T2b el instalador ya no mira dentro de `recordings`: solo esto
// impide que la poda salga de la carpeta.
func plain(info fs.FileInfo) bool {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return info.Mode()&fs.ModeSymlink == 0 && ok && data.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT == 0
}

func isFolder(info fs.FileInfo) bool { return plain(info) && info.IsDir() }

// files rechaza enlaces también dentro de temporales.
func files(path string, out []string) ([]string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	switch {
	case !plain(info):
		return nil, errors.New("enlace omitido")
	case info.IsDir():
		entries, err := os.ReadDir(path)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if out, err = files(filepath.Join(path, entry.Name()), out); err != nil {
				return nil, err
			}
		}
		return out, nil
	case info.Mode().IsRegular():
		return append(out, path), nil
	}
	return nil, errors.New("tipo de fichero no admitido")
}

func size(path string) (total uint64, err error) {
	paths, err := files(path, nil)
	if err != nil {
		return 0, err
	}
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			return 0, err
		}
		total += uint64(info.Size())
	}
	return total, nil
}

func scan(directory string) (found []candidate, total counts, err error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, total, err
	}
	for _, entry := range entries {
		name := entry.Name()
		kind := entry.Type()
		if kind&fs.ModeSymlink != 0 {
			continue
		}
		temporary := isCreating(name)
		db := isDatabase(name) && kind.IsRegular()
		base, hasWal := strings.CutSuffix(name, ".wal")
		isWal := hasWal && isDatabase(base) && kind.IsRegular()
		orphan := temporary
		if isWal && !temporary {
			switch _, err := os.Stat(filepath.Join(directory, base)); {
			case errors.Is(err, fs.ErrNotExist):
				orphan = true
			case err != nil:
				return nil, total, err
			}
		}
		if !temporary && !db && !isWal {
			continue
		}
		path := filepath.Join(directory, name)
		bytes, err := size(path)
		if err != nil {
			log.Printf("contar grabación %s: %v", name, err)
			continue
		}
		total.Bytes += bytes
		if db {
			total.Recordings++
		}
		if !db && !orphan {
			continue
		}
		if db {
			if info, err := os.Lstat(wal(path)); err == nil && info.Mode().IsRegular() {
				bytes += uint64(info.Size())
			}
		}
		stat, err := entry.Info()
		if err != nil {
			return nil, total, err
		}
		found = append(found, candidate{path: path, name: name, modified: stat.ModTime(), bytes: bytes,
			orphan: orphan, empty: db && flows.NeverSampled(path)})
	}
	slices.SortFunc(found, func(a, b candidate) int {
		if c := a.modified.Compare(b.modified); c != 0 {
			return c
		}
		return strings.Compare(a.name, b.name)
	})
	return found, total, nil
}

// exclusive abre sin compartir; con remove, cerrar borra. Abre el propio enlace,
// nunca su destino, aunque lo cambien después de mirarlo.
func exclusive(path string, remove bool) (*os.File, error) {
	const (
		accessDelete      = 0x00010000
		flagDeleteOnClose = 0x04000000
	)
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	flags := uint32(syscall.FILE_FLAG_OPEN_REPARSE_POINT)
	if remove {
		flags |= flagDeleteOnClose
	}
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ|accessDelete, 0, nil, syscall.OPEN_EXISTING, flags, 0)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(handle), path), nil
}

func deleteExclusive(path string) error {
	f, err := exclusive(path, true)
	if err != nil {
		return err
	}
	return f.Close()
}

func emptyDirectories(path string) error {
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			if err := emptyDirectories(filepath.Join(path, entry.Name())); err != nil {
				return err
			}
		}
	}
	return os.Remove(path)
}

func remove(c candidate) error {
	if c.orphan {
		paths, err := files(c.path, nil)
		if err != nil {
			return err
		}
		// Primero se comprueba que todos están libres.
		var guards []*os.File
		for _, path := range paths {
			f, err := exclusive(path, false)
			if err != nil {
				for _, g := range guards {
					g.Close()
				}
				return err
			}
			guards = append(guards, f)
		}
		for _, g := range guards {
			g.Close()
		}
		for _, path := range paths {
			if err := deleteExclusive(path); err != nil {
				return err
			}
		}
		if info, err := os.Stat(c.path); err == nil && info.IsDir() {
			return emptyDirectories(c.path)
		}
		return nil
	}
	guard, hasWal, err := claim(c.path)
	if err != nil {
		return err
	}
	defer guard.Close()
	// Retener la base mientras se elimina el WAL: ningún writer puede abrirla.
	if hasWal {
		if err := deleteExclusive(wal(c.path)); err != nil {
			return err
		}
	}
	if err := guard.Close(); err != nil {
		return err
	}
	// La apertura que comprueba exclusividad es también la que borra.
	if err := deleteExclusive(c.path); err != nil {
		return err
	}
	for _, note := range []string{info(c.path), flows.RecordingGamePath(c.path)} {
		if err := os.Remove(note); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("poda %s: %v", c.name, err)
		}
	}
	return nil
}

// claim retiene en exclusiva la base que se puede borrar entera: libre, con
// permiso, sin solo lectura y con un WAL que sea un archivo normal o ninguno.
func claim(path string) (_ *os.File, hasWal bool, err error) {
	guard, err := exclusive(path, false)
	if err != nil {
		return nil, false, err
	}
	defer func() {
		if err != nil {
			guard.Close()
		}
	}()
	var data syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(guard.Fd()), &data); err != nil {
		return nil, false, err
	}
	if data.FileAttributes&syscall.FILE_ATTRIBUTE_READONLY != 0 {
		return nil, false, errors.New("grabación de solo lectura")
	}
	// Un WAL que no es un archivo normal no se borra ni se sigue.
	switch info, err := os.Lstat(wal(path)); {
	case errors.Is(err, fs.ErrNotExist):
		return guard, false, nil
	case err != nil:
		return nil, false, err
	case !plain(info) || !info.Mode().IsRegular():
		return nil, false, errors.New("el WAL no es un archivo normal")
	}
	f, err := exclusive(wal(path), false)
	if err != nil {
		return nil, false, err
	}
	return guard, true, f.Close()
}

// record anota el intento de borrado; blocked es por qué ni se intenta.
func (r *pruneReport) record(c candidate, reason string, blocked error) {
	result, err := "borrada", blocked
	if err == nil {
		err = remove(c)
	}
	if err != nil {
		log.Printf("poda %s: %v", c.name, err)
		result = "error"
		var errno syscall.Errno
		if errors.As(err, &errno) && (errno == 32 || errno == 33) {
			result = "omitida en uso"
		}
	}
	item := pruneItem{Name: c.name, SizeBytes: c.bytes, ModifiedAtMs: millis(c.modified), Reason: reason, Result: result}
	log.Printf("poda: %s | %d bytes | mtime=%d | %s | %s", item.Name, item.SizeBytes, item.ModifiedAtMs, reason, result)
	if len(r.Items) == maxPruneItems {
		r.Items = r.Items[:copy(r.Items, r.Items[1:])]
	}
	r.Items = append(r.Items, item)
}

// keep son bases que se están cerrando: cuentan, pero no se tocan.
func prune(directory string, now time.Time, maxRecordings, maxBytes uint64, keep ...string) (pruneReport, error) {
	kept := func(c candidate) bool {
		base := strings.TrimSuffix(c.name, ".wal")
		return slices.ContainsFunc(keep, func(path string) bool { return strings.EqualFold(filepath.Base(path), base) })
	}
	found, _, err := scan(directory)
	if err != nil {
		return pruneReport{}, err
	}
	report := pruneReport{AtMs: millis(now), Items: []pruneItem{}}
	for _, c := range found {
		if c.orphan && !kept(c) && now.Sub(c.modified) > orphanMinAge {
			report.record(c, "huérfano", nil)
		}
	}
	// Las que nunca tuvieron muestras no ocupan plaza. La de otro Vantare abierto
	// no se deja retener.
	for _, c := range found {
		if !c.empty || kept(c) {
			continue
		}
		if guard, _, err := claim(c.path); err == nil {
			// Con la base retenida: que nadie haya escrito desde el recuento.
			empty := flows.NeverSampled(c.path)
			guard.Close()
			if empty {
				report.record(c, "huérfano", nil)
			}
		}
	}
	dropStrayInfo(directory, now)
	if found, report.counts, err = scan(directory); err != nil {
		return report, err
	}
	// Lo que quedaría borrando todo lo que se deja: una cuota que ni así se
	// cumple no justifica perder ninguna grabación.
	blocked, left := map[string]error{}, report.counts
	for _, c := range found {
		if c.orphan || kept(c) {
			continue
		}
		guard, _, err := claim(c.path)
		if err != nil {
			blocked[c.name] = err
			continue
		}
		guard.Close()
		left.Recordings--
		left.Bytes -= min(c.bytes, left.Bytes)
	}
	countReachable, bytesReachable := left.Recordings+1 <= maxRecordings, left.Bytes <= maxBytes
	for _, c := range found {
		if c.orphan || kept(c) {
			continue
		}
		overCount := report.counts.Recordings+1 > maxRecordings
		if !overCount && report.counts.Bytes <= maxBytes {
			break
		}
		reason := "cuota de bytes"
		if overCount {
			reason = "cuota de nº"
		}
		// Lo que no se deja borrar se anota; lo demás solo cae si la cuota
		// que incumple se puede cumplir.
		if blocked[c.name] == nil && !(overCount && countReachable) {
			if report.counts.Bytes <= maxBytes || !bytesReachable {
				continue
			}
			reason = "cuota de bytes"
		}
		report.record(c, reason, blocked[c.name])
		if _, report.counts, err = scan(directory); err != nil {
			return report, err
		}
	}
	report.quotaUnmet = report.counts.Recordings+1 > maxRecordings || report.counts.Bytes > maxBytes
	if report.quotaUnmet {
		log.Print("grabación: cuota no alcanzada; se crea igualmente la nueva DB")
	}
	return report, nil
}
