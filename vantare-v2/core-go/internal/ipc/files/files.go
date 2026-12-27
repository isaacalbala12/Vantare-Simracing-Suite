// Package files persists local documents with bounded reads and atomic replacement.
package files

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const MaxDocument = 5 << 20

type Kind uint8

const (
	Local Kind = iota
	Conflict
	Busy
	InvalidInput
)

func (k Kind) IsConflict() bool { return k == Conflict }

type Failure struct {
	kind    Kind
	message string
}

func NewFailure(k Kind, message string) Failure { return Failure{k, message} }
func (e Failure) Kind() Kind                    { return e.kind }
func (e Failure) Error() string                 { return e.message }

var (
	ErrBusy            = NewFailure(Busy, "ya hay un guardado en curso")
	ErrEnvironmentFile = errors.New("no se admiten archivos de entorno")
)

type UnsupportedError struct{ Message string }

func (e UnsupportedError) Error() string { return e.Message }
func KindOf(err error) Kind {
	var classified interface{ Kind() Kind }
	if errors.As(err, &classified) {
		return classified.Kind()
	}
	return Local
}
func FutureVersion(object map[string]json.RawMessage, field string, current uint64) error {
	raw, ok := object[field]
	if !ok {
		return nil
	}
	version, err := strconv.ParseUint(string(raw), 10, 64)
	if err != nil {
		return NewFailure(InvalidInput, fmt.Sprintf("%s debe ser una versión entera", field))
	}
	if version != current {
		return UnsupportedError{fmt.Sprintf("%s %d no compatible (actual %d); original protegido", field, version, current)}
	}
	return nil
}

type Mode struct {
	compare  bool
	expected []byte
}

var Replace Mode

func Observed(expected []byte) Mode { return Mode{true, expected} }

type Options struct {
	Limit       uint64
	Backup      bool
	SiblingBase string
}

func DefaultOptions() Options { return Options{Limit: MaxDocument} }
func (opt Options) base(path string) string {
	if opt.SiblingBase != "" {
		return opt.SiblingBase
	}
	return path
}
func checkPath(path string) error {
	for _, part := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' }) {
		if strings.HasPrefix(strings.ToLower(part), ".env") {
			return ErrEnvironmentFile
		}
	}
	return nil
}
func Read(path string, limit uint64) ([]byte, error) {
	if err := checkPath(path); err != nil {
		return nil, err
	}
	f, err := open(path)
	if err != nil {
		return nil, fmt.Errorf("leer %s: %w", path, err)
	}
	defer f.Close()
	readLimit := min(limit, uint64(math.MaxInt64-1)) + 1
	data, err := io.ReadAll(io.LimitReader(f, int64(readLimit)))
	if err != nil {
		return nil, fmt.Errorf("leer %s: %w", path, err)
	}
	if uint64(len(data)) > limit {
		return nil, NewFailure(InvalidInput, fmt.Sprintf("leer %s: supera %d bytes", path, limit))
	}
	return data, nil
}
func ReadOptional(path string, limit uint64) ([]byte, error) {
	data, err := Read(path, limit)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return data, err
}
func compare(path string, mode Mode, limit uint64) error {
	if !mode.compare {
		return nil
	}
	data, err := ReadOptional(path, limit)
	if err != nil {
		return err
	}
	if (data == nil) != (mode.expected == nil) || !bytes.Equal(data, mode.expected) {
		return NewFailure(Conflict, fmt.Sprintf("conflicto en %s: el documento cambió; cargar antes de guardar", path))
	}
	return nil
}
func Save(path string, data []byte, mode Mode, opt Options) error {
	return persist(path, data, mode, opt, nil)
}

var next atomic.Uint64

func persist(path string, data []byte, mode Mode, opt Options, beforeRename func() error) error {
	if err := checkPath(path); err != nil {
		return err
	}
	if uint64(len(data)) > opt.Limit {
		return NewFailure(InvalidInput, fmt.Sprintf("guardar %s: supera %d bytes", path, opt.Limit))
	}
	if err := os.MkdirAll(filepath.Dir(path), 0777); err != nil {
		return fmt.Errorf("crear carpeta para %s: %w", path, err)
	}
	base := opt.base(path)
	lock, err := openLock(path, base, mode.compare)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = compare(path, mode, opt.Limit); err != nil {
		return err
	}
	cleanOrphans(base)
	var tmp string
	for {
		tmp = fmt.Sprintf("%s.%d.%d.tmp", base, os.Getpid(), next.Add(1)-1)
		err = writeExclusive(tmp, data)
		if !errors.Is(err, os.ErrExist) {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("escribir temporal para %s: %w", path, err)
	}
	defer os.Remove(tmp)
	if opt.Backup {
		if err = backup(path, base+".bak"); err != nil {
			return fmt.Errorf("copiar respaldo de %s: %w", path, err)
		}
	}
	if beforeRename != nil {
		if err = beforeRename(); err != nil {
			return fmt.Errorf("preparar reemplazo de %s: %w", path, err)
		}
	}
	// Un antivirus o una copia pueden tener el documento abierto un momento: se
	// repite con espera corta (unos 130 ms en total), comparando cada vez.
	for wait := time.Millisecond; ; wait *= 2 {
		if err = compare(path, mode, opt.Limit); err != nil {
			return err
		}
		if err = replaceFile(tmp, path); err == nil {
			return nil
		}
		if !held(err) || wait > 64*time.Millisecond {
			return fmt.Errorf("reemplazar %s: %w", path, err)
		}
		time.Sleep(wait)
	}
}
func cleanOrphans(base string) {
	dir := filepath.Dir(base)
	f, err := os.Open(dir)
	if err != nil {
		log.Printf("limpiar temporales de %s: %v", base, err)
		return
	}
	defer f.Close()
	prefix := filepath.Base(base) + "."
	for {
		entries, err := f.ReadDir(64)
		for _, e := range entries {
			name := e.Name()
			if !e.Type().IsRegular() || !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".tmp") {
				continue
			}
			seq := strings.TrimSuffix(strings.TrimPrefix(name, prefix), ".tmp")
			pid, sequence, ok := strings.Cut(seq, ".")
			if !ok {
				continue
			}
			if _, err := strconv.ParseUint(pid, 10, 32); err != nil {
				continue
			}
			if _, err := strconv.ParseUint(sequence, 10, 64); err != nil {
				continue
			}
			path := filepath.Join(dir, name)
			if err := os.Remove(path); err != nil {
				log.Printf("limpiar temporal %s: %v", path, err)
			}
		}
		if err != nil {
			if err != io.EOF {
				log.Printf("limpiar temporales de %s: %v", base, err)
			}
			return
		}
	}
}
func writeExclusive(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0666)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	if writeErr == nil {
		writeErr = f.Sync()
	}
	if err = errors.Join(writeErr, f.Close()); err != nil {
		_ = os.Remove(path)
	}
	return err
}
func backup(path, bak string) error {
	input, err := open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer input.Close()
	target, err := os.OpenFile(bak, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0666)
	if err != nil {
		return err
	}
	_, err = io.Copy(target, input)
	return errors.Join(err, target.Close())
}

type Doc[T any] struct {
	Value    T
	Observed []byte
	Warning  string
}

func OpenOrQuarantine[T any](path string, opt Options, parse func([]byte) (T, error), defaults func() T) Doc[T] {
	data, err := ReadOptional(path, opt.Limit)
	if err != nil {
		return Doc[T]{Value: defaults(), Warning: err.Error()}
	}
	if data == nil {
		return Doc[T]{Value: defaults()}
	}
	value, err := parse(data)
	if err == nil {
		return Doc[T]{Value: value, Observed: data}
	}
	var unsupported UnsupportedError
	var ioErr *os.PathError
	if errors.As(err, &unsupported) || errors.As(err, &ioErr) || errors.Is(err, errors.ErrUnsupported) {
		return Doc[T]{Value: defaults(), Warning: fmt.Sprintf("%s: %v", path, err)}
	}
	archive, archiveErr := quarantine(path, data, opt)
	if archiveErr != nil {
		return Doc[T]{Value: defaults(), Warning: fmt.Sprintf("%s: %v; no se pudo conservar copia: %v. El original queda protegido.", path, err, archiveErr)}
	}
	return Doc[T]{Value: defaults(), Observed: data, Warning: fmt.Sprintf("%s: %v. Copia conservada en %s", path, err, archive)}
}

func quarantine(path string, data []byte, opt Options) (string, error) {
	lock, err := openLock(path, opt.base(path), true)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	if err = compare(path, Observed(data), opt.Limit); err != nil {
		return "", err
	}
	for n := uint64(0); ; n++ {
		archive := path + ".invalid"
		if n != 0 {
			archive = fmt.Sprintf("%s.%d.invalid", path, n)
		}
		err = writeExclusive(archive, data)
		if err == nil {
			return archive, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("crear copia del documento dañado en %s: %w", archive, err)
		}
		if stat, err := os.Lstat(archive); err == nil && stat.Mode().IsRegular() {
			if copy, err := Read(archive, opt.Limit); err == nil && bytes.Equal(data, copy) {
				return archive, nil
			}
		}
	}
}
