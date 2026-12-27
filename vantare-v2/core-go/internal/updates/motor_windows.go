package updates

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// ErrNoMotor: ninguna versión instalada tiene un motor que se pueda usar.
var ErrNoMotor = errors.New("No hay un motor de instalación utilizable; ejecuta Reparar")

const motorMember = "bin/vantare-motor.exe"

// Plazos por orden. Cortar el motor es seguro: cada operación es transaccional y
// se reanuda. Los largos cubren la copia y la huella de los datos del usuario.
const (
	shortLimit  = time.Minute
	bootLimit   = 5 * time.Minute
	expandLimit = 10 * time.Minute
	updateLimit = 30 * time.Minute

	outputLimit = 64 * 1024
)

// Motor implementa InstallEngine con el vantare-motor.exe de la generación
// instalada en cada raíz.
type Motor struct {
	// limit sustituye al plazo de cada orden; solo pruebas.
	limit time.Duration
}

// capped guarda como mucho outputLimit bytes, los últimos si es la cola.
type capped struct {
	data []byte
	tail bool
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	c.data = append(c.data, p...)
	if extra := len(c.data) - outputLimit; extra > 0 {
		c.over = true
		if c.tail {
			c.data = c.data[:copy(c.data, c.data[extra:])]
		} else {
			c.data = c.data[:outputLimit]
		}
	}
	return len(p), nil
}

type generationRef struct {
	Generation     string `json:"generation"`
	ManifestSHA256 string `json:"manifest_sha256"`
}

// candidates son las generaciones cuyo motor se puede usar, la preferida
// primero: la del lanzador según install.json, que ya está confirmada, y las de
// state.json. Una versión Rust no trae motor.
func candidates(root string) ([]generationRef, error) {
	var refs []generationRef
	add := func(ref generationRef) {
		if !slices.Contains(refs, ref) {
			refs = append(refs, ref)
		}
	}
	var document struct {
		Launcher, Active, Fallback string
		Generations                map[string]struct {
			ManifestSHA256 string `json:"manifestSha256"`
		}
	}
	// Sin documento, o si no se entiende, quedan las de state.json.
	if raw, err := ReadLimited(filepath.Join(root, "install.json"), documentLimit); err == nil && json.Unmarshal(raw, &document) == nil {
		for _, id := range []string{document.Launcher, document.Active, document.Fallback} {
			if entry, known := document.Generations[id]; known {
				add(generationRef{id, entry.ManifestSHA256})
			}
		}
	}
	// Las demás, al final: tras volver a una versión sin motor, el de la que
	// falló sigue sirviendo.
	others := func() []generationRef {
		for _, id := range slices.Sorted(maps.Keys(document.Generations)) {
			add(generationRef{id, document.Generations[id].ManifestSHA256})
		}
		return refs
	}
	raw, err := ReadLimited(filepath.Join(root, "state.json"), documentLimit)
	if err != nil {
		if others(); len(refs) > 0 {
			return refs, nil
		}
		return nil, err
	}
	var state struct {
		Active   generationRef   `json:"active"`
		Previous json.RawMessage `json:"previous"`
	}
	if err := json.Unmarshal(bytes.TrimPrefix(raw, []byte("\xEF\xBB\xBF")), &state); err != nil {
		return nil, err
	}
	add(state.Active)
	// Una referencia anterior ilegible no impide usar la activa (igual que Rust).
	var previous *generationRef
	if json.Unmarshal(state.Previous, &previous) == nil && previous != nil {
		add(*previous)
	}
	return others(), nil
}

// checkedMotor abre el motor de una generación y comprueba que es el que declara
// el manifiesto que state.json autentica. El archivo queda abierto sin permitir
// escribirlo ni sustituirlo hasta que la orden termina.
func checkedMotor(root string, ref generationRef) (path string, held *os.File, err error) {
	if !LowerHex(ref.Generation, 32) {
		return "", nil, errors.New("Referencia de generación inválida")
	}
	directory, err := CheckedPath(filepath.Join(root, "generations", ref.Generation))
	if err != nil {
		return "", nil, err
	}
	raw, err := ReadLimited(filepath.Join(directory, "manifest.json"), documentLimit)
	if err != nil {
		return "", nil, err
	}
	digest := sha256.Sum256(raw)
	if hex.EncodeToString(digest[:]) != ref.ManifestSHA256 {
		return "", nil, errors.New("El manifiesto no es el de la instalación")
	}
	var manifest struct {
		Files []struct {
			Path   string `json:"path"`
			Size   int64  `json:"size"`
			SHA256 string `json:"sha256"`
		} `json:"files"`
	}
	if err := json.Unmarshal(bytes.TrimPrefix(raw, []byte("\xEF\xBB\xBF")), &manifest); err != nil {
		return "", nil, err
	}
	for _, file := range manifest.Files {
		if file.Path != motorMember {
			continue
		}
		path, err = CheckedPath(filepath.Join(directory, filepath.FromSlash(motorMember)))
		if err != nil {
			return "", nil, err
		}
		held, err = openPinned(path)
		if err != nil {
			return "", nil, err
		}
		hash := sha256.New()
		size, err := io.Copy(hash, held)
		if err != nil || size != file.Size || hex.EncodeToString(hash.Sum(nil)) != file.SHA256 {
			return "", nil, errors.Join(errors.New("El motor de instalación está alterado"), err, held.Close())
		}
		return path, held, nil
	}
	return "", nil, errors.New("Esta versión no trae motor de instalación")
}

// openPinned abre para leer compartiendo solo la lectura.
func openPinned(path string) (*os.File, error) {
	wide, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(wide, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "abrir", Path: path, Err: err}
	}
	return os.NewFile(uintptr(handle), path), nil
}

// call pide una orden al motor de la instalación de root y decodifica su
// respuesta en result.
func (m Motor) call(root string, limit time.Duration, result any, order string, args ...string) error {
	root, err := CheckedPath(root)
	if err != nil {
		return err
	}
	refs, err := candidates(root)
	if err != nil {
		return noMotor(err)
	}
	if m.limit != 0 {
		limit = m.limit
	}
	var failures []error
	for _, ref := range refs {
		path, held, err := checkedMotor(root, ref)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		started, err := runMotor(path, limit, result, append([]string{order, "-Root", root}, args...))
		if closeErr := held.Close(); closeErr != nil {
			logf("cerrar el motor: %v", closeErr)
		}
		if started {
			return err
		}
		// No llegó a arrancar: no ha tocado nada y se prueba el otro.
		failures = append(failures, err)
	}
	return noMotor(errors.Join(failures...))
}

// noMotor distingue el motor que falta o está alterado del que solo está
// ocupado, como mientras un Setup copia.
func noMotor(cause error) error {
	if busy(cause) {
		return fmt.Errorf("%w: %w", ErrBusy, cause)
	}
	return fmt.Errorf("%w: %w", ErrNoMotor, cause)
}

// runMotor ejecuta el motor; started dice si el proceso llegó a arrancar.
func runMotor(path string, limit time.Duration, result any, args []string) (started bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	stdout, stderr := &capped{}, &capped{tail: true}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	// Un nieto con las tuberías heredadas no puede dejar la espera colgada.
	cmd.WaitDelay = 5 * time.Second
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	if err := cmd.Start(); err != nil {
		return false, err
	}
	err = cmd.Wait()
	notes := strings.TrimSpace(strings.ToValidUTF8(string(stderr.data), "?"))
	if err != nil && ctx.Err() != nil {
		return true, fmt.Errorf("El motor no terminó %s en %s y se ha cortado", args[0], limit)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		message := notes[strings.LastIndexByte(notes, '\n')+1:]
		if earlier := strings.TrimSuffix(notes, message); earlier != "" {
			logf("motor: %s", strings.TrimSpace(earlier))
		}
		switch exit.ExitCode() {
		case 1:
			return true, errors.New(message)
		case 2:
			return true, fmt.Errorf("%w: %s", ErrBusy, message)
		}
		return true, fmt.Errorf("El motor salió con código %s en %s: %s", strconv.FormatUint(uint64(uint32(exit.ExitCode())), 10), args[0], message)
	}
	if err != nil {
		return true, err
	}
	if notes != "" {
		logf("motor: %s", notes)
	}
	if stdout.over {
		return true, errors.New("Respuesta del motor demasiado grande")
	}
	if result == nil {
		result = &struct{}{}
	}
	if err := json.Unmarshal(stdout.data, result); err != nil {
		return true, fmt.Errorf("Respuesta del motor ilegible en %s: %w", args[0], err)
	}
	return true, nil
}

func (m Motor) OpenRoot(root string) (string, error) {
	var answer struct{ Root string }
	err := m.call(root, shortLimit, &answer, "open-root")
	return answer.Root, err
}

func (m Motor) Active(root string) (Installed, error) {
	var answer Installed
	err := m.call(root, shortLimit, &answer, "active")
	return answer, err
}

func (m Motor) Boot(root string) (Start, error) {
	var answer Start
	err := m.call(root, bootLimit, &answer, "boot")
	return answer, err
}

func (m Motor) Previous(root string, back bool) (version, date string, err error) {
	var answer struct{ Version, Date string }
	err = m.call(root, bootLimit, &answer, "previous", "-Go", strconv.FormatBool(back))
	return answer.Version, answer.Date, err
}

func (m Motor) Started(root, generation string) error {
	return m.call(root, shortLimit, nil, "started", "-Generation", generation)
}

func (m Motor) Opened(root, generation string) error {
	return m.call(root, bootLimit, nil, "opened", "-Generation", generation)
}

func (m Motor) Closed(root, generation string) error {
	return m.call(root, shortLimit, nil, "closed", "-Generation", generation)
}

func (m Motor) SyncRegistration(root string) error {
	return m.call(root, shortLimit, nil, "sync-registration")
}

// Autostart lee «Arrancar con Windows»; known es falso si la instalación no lo
// tiene guardado.
func (m Motor) Autostart(root string) (enabled, known bool, err error) {
	var answer struct{ Enabled *bool }
	if err := m.call(root, shortLimit, &answer, "autostart"); err != nil || answer.Enabled == nil {
		return false, false, err
	}
	return *answer.Enabled, true, nil
}

// SetAutostart cambia «Arrancar con Windows» y lo proyecta en Windows.
func (m Motor) SetAutostart(root string, enabled bool) error {
	return m.call(root, shortLimit, nil, "set-autostart", "-Enabled", strconv.FormatBool(enabled))
}

func (m Motor) AdoptRecordings(root, generation string) error {
	return m.call(root, bootLimit, nil, "adopt-recordings", "-Generation", generation)
}

func (m Motor) LogOnce(root, note string) {
	if err := m.call(root, shortLimit, nil, "log-once", "-Note", note); err != nil {
		logf("no se pudo anotar en el registro de la instalación: %v", err)
	}
}

func (m Motor) Expand(root, archive, sha256, destination, channel string) (Installed, []uint64, error) {
	var answer struct {
		Version, Channel string
		Engine           uint32
		Files            []uint64
	}
	err := m.call(root, expandLimit, &answer, "expand", "-Archive", archive, "-Sha256", sha256, "-Destination", destination, "-Channel", channel)
	return Installed{Version: answer.Version, Channel: answer.Channel, Engine: answer.Engine}, answer.Files, err
}

func (m Motor) RemoveOwnedTree(root, path string) error {
	return m.call(root, bootLimit, nil, "remove-owned-tree", "-Path", path)
}

func (m Motor) Update(root, archive string, offer Offer) error {
	return m.call(root, updateLimit, nil, "update", "-Archive", archive, "-Sha256", offer.SHA256, "-Version", offer.Version, "-Channel", offer.Channel)
}

var _ InstallEngine = Motor{}
