// Package install es lo que el anfitrión sabe de su instalación: la generación
// desde la que corre, la integridad de la interfaz y la confirmación de arranque.
package install

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

var (
	errDenied  = fs.ErrPermission
	errTimeout = errors.New("hub: the launcher did not confirm this generation")
)

// Canonical resuelve enlaces y mayúsculas como las nombra el disco.
func Canonical(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(absolute)
}

func lowerHex(value string, length int) bool {
	return len(value) == length && strings.Trim(value, "0123456789abcdef") == ""
}

// Generation devuelve <raíz>/generations/<id> si executable es su
// bin/vantare-hub.exe.
func Generation(executable string) (string, bool) {
	executable, err := Canonical(executable)
	if err != nil {
		return "", false
	}
	bin := filepath.Dir(executable)
	generation := filepath.Dir(bin)
	ok := strings.EqualFold(filepath.Base(executable), "vantare-hub.exe") &&
		strings.EqualFold(filepath.Base(bin), "bin") &&
		strings.EqualFold(filepath.Base(filepath.Dir(generation)), "generations") &&
		lowerHex(filepath.Base(generation), 32)
	return generation, ok
}

// Root es la raíz de la instalación de una generación.
func Root(generation string) string { return filepath.Dir(filepath.Dir(generation)) }

func sameDirectory(a, b string) bool {
	x, errX := os.Stat(a)
	y, errY := os.Stat(b)
	return errX == nil && errY == nil && os.SameFile(x, y)
}

// redirection es la orden del lanzador para un anfitrión instalado que alguien
// arrancó fuera de su sesión; nil si la sesión ya nombró sus datos.
func redirection(generation, supplied string, redirected bool, environ []string) (*exec.Cmd, error) {
	expected := filepath.Join(generation, "data")
	if _, err := os.Stat(expected); err != nil {
		return nil, err
	}
	if supplied != "" && sameDirectory(supplied, expected) {
		return nil, nil
	}
	if redirected {
		return nil, errDenied
	}
	root := Root(generation)
	launcher := exec.Command(filepath.Join(root, "Vantare.exe"), "--root", "-Root", root)
	launcher.Dir = root
	dropped := []string{"VANTARE_NATIVE_DATA_ROOT", "VANTARE_BOOT_TOKEN", "VANTARE_BETA_ROOT",
		"VANTARE_APPEARANCE_FILE", "VANTARE_BACKGROUND_STARTUP", "VANTARE_INTERACTIVE_STARTUP", "VANTARE_HUB_REDIRECTED"}
	launcher.Env = slices.DeleteFunc(slices.Clone(environ), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.ContainsFunc(dropped, func(d string) bool { return strings.EqualFold(d, name) })
	})
	launcher.Env = append(launcher.Env, "VANTARE_HUB_REDIRECTED=1")
	return launcher, nil
}

// RedirectIfNeeded arranca el lanzador y devuelve true si este proceso sobra.
func RedirectIfNeeded(executable string) (bool, error) {
	generation, ok := Generation(executable)
	if !ok {
		return false, nil
	}
	launcher, err := redirection(generation, os.Getenv("VANTARE_NATIVE_DATA_ROOT"),
		os.Getenv("VANTARE_HUB_REDIRECTED") == "1", os.Environ())
	if err != nil || launcher == nil {
		return false, err
	}
	if err := launcher.Start(); err != nil {
		return false, err
	}
	return true, launcher.Process.Release()
}

// confirmation: cuánto puede tardar el lanzador en dar por buena una
// generación ya mostrada (#1995).
const confirmation = time.Minute

// Ready confirma este arranque al lanzador.
type Ready struct {
	root, token string
	published   time.Time
}

// NewReady exige el testigo del propio lanzador.
func NewReady(root, token string) (*Ready, error) {
	if !lowerHex(token, 32) {
		return nil, errDenied
	}
	return &Ready{root: root, token: token}, nil
}

// Publish escribe <raíz>/hub-ready una sola vez.
func (r *Ready) Publish() error {
	if !r.published.IsZero() {
		return nil
	}
	temporary := filepath.Join(r.root, "hub-ready-"+r.token+".tmp")
	file, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = file.WriteString(r.token)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err := os.Rename(temporary, filepath.Join(r.root, "hub-ready")); err != nil {
		return err
	}
	r.published = time.Now()
	return nil
}

// Check: hasta que se muestra, decide el lanzador cuánto esperar. Después, una
// generación que sigue pendiente pasado su minuto para el anfitrión.
func (r *Ready) Check(now time.Time) error {
	if r.published.IsZero() || now.Sub(r.published) <= confirmation {
		return nil
	}
	_, err := os.Lstat(filepath.Join(r.root, "boot-pending.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return errTimeout
}
