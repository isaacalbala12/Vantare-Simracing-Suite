package strategy

// «Abrir otro archivo…» y «Guardar como…». La ruta nace en el proceso principal
// y solo viaja de él al anfitrión.

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc/files"
	engine "vantare/core/internal/launcher"
	core "vantare/core/internal/strategy"
)

const (
	pickLifetime = 120 * time.Second
	pathLimit    = 32768
	nameLimit    = 256
	// internalID separa las peticiones del proceso principal; el id máximo es el
	// del tráfico propio del anfitrión.
	internalID = 0x8000_0000
)

func internal(id uint32) bool { return id >= internalID && id < 0xffff_ffff }

// ticket: uno cada vez, de un solo uso y atado a la revisión pedida. Con export
// es el de «Guardar como hoja de cálculo…».
type ticket struct {
	id       uint32
	mode     fileMode
	export   *exportTarget
	accepted *string // cuándo se aceptó el plan que se pidió exportar
	revision string
	expires  time.Time
}

// validName es la misma regla que `fileName` del contrato web.
func validName(name string) bool {
	return name != "" && len(name) <= nameLimit && name != "." && name != ".." && !strings.ContainsAny(name, `/\:`) &&
		strings.IndexFunc(name, func(c rune) bool { return unicode.IsControl(c) || invisible(c) }) < 0
}

// fileOf es el nombre que puede viajar al Hub, o nil.
func fileOf(path string) *fileName {
	if name := filepath.Base(path); validName(name) {
		return &fileName{name}
	}
	return nil
}

// deviceName: Windows convierte estos nombres en dispositivos, con o sin
// extensión.
func deviceName(name string) bool {
	upper := strings.Map(func(c rune) rune {
		if c >= 'a' && c <= 'z' {
			return c - 'a' + 'A'
		}
		return c
	}, name)
	stem, _, _ := strings.Cut(upper, ".")
	stem = strings.TrimRightFunc(stem, unicode.IsSpace)
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	number, ok := strings.CutPrefix(stem, "COM")
	if !ok {
		number, ok = strings.CutPrefix(stem, "LPT")
	}
	if !ok || len([]rune(number)) != 1 {
		return false
	}
	// Windows 11 reserva también los superíndices.
	return strings.ContainsAny(number, "123456789¹²³")
}

// checkedPath es la ruta que el proceso principal pudo elegir, igual para abrir
// que para guardar: simple, en un disco local, con un nombre que puede viajar y
// que no sea un dispositivo, un archivo de entorno ni una copia en cuarentena.
func checkedPath(path string) (string, error) {
	if len(path) > pathLimit || strings.ContainsRune(path, 0) || len(path) < 3 ||
		!isLetter(path[0]) || path[1] != ':' || path[2] != '\\' && path[2] != '/' ||
		strings.Contains(path[2:], ":") || fileOf(path) == nil {
		return "", errFileUnavailable
	}
	for _, part := range strings.FieldsFunc(path[2:], func(c rune) bool { return c == '\\' || c == '/' }) {
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || deviceName(part) ||
			strings.HasPrefix(strings.ToLower(part), ".env") {
			return "", errFileUnavailable
		}
	}
	if strings.HasSuffix(strings.ToLower(filepath.Base(path)), ".invalid") {
		return "", errFileUnavailable
	}
	return path, nil
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// canonical resuelve enlaces, uniones, unidades `subst` y nombres cortos.
func canonical(path string) (string, error) {
	if len(path) >= 248 && len(path) > 2 && path[1] == ':' {
		path = `\\?\` + filepath.Clean(path)
	}
	real, err := engine.Canonicalize(path)
	if err == nil && len(real) >= pathLimit {
		err = errors.New("strategy: ruta demasiado larga")
	}
	return real, err
}

// inFolder resuelve un archivo que aún no existe por su carpeta.
func inFolder(path string) (string, error) {
	folder, err := canonical(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	return filepath.Join(folder, filepath.Base(path)), nil
}

func comparable(path string) string {
	path = strings.TrimPrefix(path, `\\?\`)
	return strings.ToLower(strings.TrimRight(strings.ReplaceAll(path, "/", `\`), `\`))
}

// sameFile compara por identidad, aunque el archivo aún no exista.
func sameFile(a, b string) bool {
	normalized := func(path string) string {
		if real, err := canonical(path); err == nil {
			return real
		}
		if real, err := inFolder(path); err == nil {
			return real
		}
		return path
	}
	return a == b || comparable(normalized(a)) == comparable(normalized(b))
}

// direct: el archivo está donde el usuario lo eligió, sin enlaces ni atajos.
func direct(path string) bool {
	real, err := canonical(path)
	if err != nil {
		if real, err = inFolder(path); err != nil {
			return false
		}
	}
	return comparable(real) == comparable(filepath.Clean(path))
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// chosen es una lectura acotada de un archivo elegido.
type chosen struct {
	data []byte // nil: no existe
	err  error  // errFileTooLarge o errFileUnavailable
}

func (s *state) readRegular(path string) chosen {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return chosen{}
	case err != nil || !files.Ordinary(path, info) || !direct(path):
		return chosen{err: errFileUnavailable}
	case info.Size() > core.MaxBytes:
		return chosen{err: errFileTooLarge}
	}
	data, err := s.files.ReadOptional(path, core.MaxBytes)
	switch {
	case errors.Is(err, module.ErrFileInvalid):
		return chosen{err: errFileTooLarge}
	case errors.Is(err, fs.ErrNotExist):
		return chosen{}
	case err != nil:
		return chosen{err: errFileUnavailable}
	}
	return chosen{data: data}
}

// fresh es un documento sin leer sobre el mismo archivo.
func (s *state) fresh() *state {
	current := newState(s.files, s.root)
	current.path, current.opened, current.sent = s.path, true, s.sent
	return current
}

func (s *state) requireFree() error {
	switch {
	case s.calc.running():
		return module.ErrBusy
	case s.dirty():
		return errDirty
	case s.calc.editPending():
		return errEditPending
	}
	return nil
}

// pickFile apunta el diálogo que el proceso principal va a abrir.
func (s *state) pickFile(id uint32, mode fileMode, revision string, now time.Time) (view, error) {
	if !internal(id) {
		return view{}, module.ErrDenied
	}
	if mode == modeOpen {
		if err := s.requireRevision(revision); err != nil {
			return view{}, err
		}
		if err := s.requireFree(); err != nil {
			return view{}, err
		}
	} else {
		if err := s.requireEdit(revision); err != nil {
			return view{}, err
		}
		if s.doc == nil {
			return view{}, module.ErrRejected
		}
	}
	if s.ticket != nil && now.Before(s.ticket.expires) {
		return view{}, module.ErrBusy
	}
	s.ticket = &ticket{id: id, mode: mode, revision: revision, expires: now.Add(pickLifetime)}
	return s.view(), nil
}

// pickedFile atiende, una sola vez, la respuesta al ticket de esa petición.
func (s *state) pickedFile(selection *pickedFile, now time.Time) (view, error) {
	held := s.ticket
	if !internal(selection.ID) || held == nil || held.id != selection.ID || held.export != nil {
		return view{}, module.ErrDenied
	}
	s.ticket = nil
	if !now.Before(held.expires) {
		return view{}, errPickExpired
	}
	if selection.Path == nil {
		return s.view(), nil
	}
	if err := s.requireOpen(); err != nil {
		return view{}, err
	}
	if held.revision != s.revision {
		return view{}, s.conflict()
	}
	path, err := checkedPath(*selection.Path)
	if err != nil {
		return view{}, err
	}
	if held.mode == modeOpen {
		if err := s.requireFree(); err != nil {
			return view{}, err
		}
		return s.openFile(path)
	}
	if err := s.requireEdit(held.revision); err != nil {
		return view{}, err
	}
	return s.saveAs(path)
}

func (s *state) openFile(path string) (view, error) {
	read := s.readRegular(path)
	if read.err != nil {
		return view{}, read.err
	}
	if read.data == nil {
		return view{}, errFileUnavailable
	}
	current := s.fresh()
	current.path = path
	// Un archivo dañado o futuro es un estado del documento nuevo; una colección
	// fuera de límites falla como con el primario.
	if err := current.applyRead(read); err != nil {
		return view{}, err
	}
	s.replaceDocument(current)
	return s.view(), nil
}

// readCustom lee el documento cuando no es el primario.
func (s *state) readCustom() error { return s.applyRead(s.readRegular(s.path)) }

// applyRead fija el estado de un documento que no es el primario. La copia de uno
// dañado va a la carpeta de datos: junto al archivo del usuario no se escribe.
func (s *state) applyRead(read chosen) error {
	var (
		doc      *core.Document
		observed []byte
		rejected error
		status   = stateProtected
		revision = hash(nil)
	)
	switch {
	case read.err != nil:
	case read.data == nil:
		status = stateEmpty
	default:
		revision = hash(read.data)
		parsed, err := parsePrimary(read.data)
		switch {
		case err == nil:
			if rejected = validateProjection(&parsed, module.ErrProtected); rejected == nil {
				doc, observed, status = &parsed, read.data, documentState(&parsed)
			}
		case errors.Is(err, module.ErrFileInvalid):
			if _, kept := s.keepCopy(read.data, core.MaxBytes); kept {
				observed, status = read.data, stateRecovered
			}
		}
	}
	s.revision, s.status = revision, status
	s.setDoc(doc)
	s.observed = observed
	return rejected
}

// keepCopy guarda en la carpeta de datos una copia de algo que no sirve.
func (s *state) keepCopy(data []byte, limit int64) (string, bool) {
	archive := filepath.Join(s.root, "strategy-invalid-"+hash(data)[:16]+".json.invalid")
	existing, err := s.files.ReadOptional(archive, limit)
	switch {
	case err != nil:
		return archive, false
	case existing != nil:
		return archive, bytes.Equal(existing, data)
	}
	return archive, s.files.Save(archive, data, nil, module.SaveOptions{Limit: limit}) == nil
}

// saveFile es el único guardado del documento. El escritor deja `<destino>.lock`;
// en una carpeta del usuario solo se quita si lo creó esta escritura.
func (s *state) saveFile(path string, data, expected []byte) error {
	if sameFile(path, s.primary()) {
		return s.files.Save(path, data, expected, saveOptions)
	}
	// Se apunta antes: puede tardar más del plazo y acabar escribiendo.
	s.sent.add(path, data)
	lock := path + ".lock"
	_, statErr := os.Stat(lock)
	err := s.files.Save(path, data, expected, saveOptions)
	if errors.Is(statErr, fs.ErrNotExist) {
		// Si no se puede quitar, queda un cerrojo vacío: no cambia el resultado.
		_ = os.Remove(lock)
	}
	return err
}

func (s *state) saveAs(path string) (view, error) {
	if sameFile(path, s.path) {
		// Un «Guardar» de verdad: también un documento limpio se compara con lo
		// observado, para que un cambio ajeno sea conflicto y no un éxito callado.
		if !s.dirty() {
			data, err := s.files.ReadOptional(s.path, core.MaxBytes)
			if err != nil {
				data = nil
			}
			if data != nil && s.sent.has(s.path, data) {
				s.observed = data
			}
			if (data == nil) != (s.observed == nil) || !bytes.Equal(data, s.observed) {
				current := s.fresh()
				if err := current.readCurrent(); err != nil {
					return view{}, err
				}
				return view{}, current.conflict()
			}
		}
		return s.save(s.revision)
	}
	// Nunca se pisa un destino no observado, ni el primario desde otro documento.
	if sameFile(path, s.primary()) {
		return view{}, errTargetExists
	}
	if !direct(path) || !isDir(filepath.Dir(path)) {
		return view{}, errFileUnavailable
	}
	if s.doc == nil {
		return view{}, module.ErrRejected
	}
	data := s.doc.Bytes()
	err := s.saveFile(path, data, nil)
	if errors.Is(err, module.ErrFileConflict) {
		// El destino puede ser de un «Guardar como…» nuestro que llegó tarde.
		if own := s.ownWrite(path); own != nil {
			err = s.saveFile(path, data, own)
		}
	}
	switch {
	case err == nil:
	case errors.Is(err, module.ErrFileConflict):
		return view{}, errTargetExists
	case errors.Is(err, module.ErrFileBusy):
		return view{}, module.ErrBusy
	case errors.Is(err, module.ErrFileInvalid):
		return view{}, errFileTooLarge
	default:
		return view{}, errFileUnavailable
	}
	s.observed, s.path = data, path
	return s.view(), nil
}
