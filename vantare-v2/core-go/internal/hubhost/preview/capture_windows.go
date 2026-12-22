package preview

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/process"
	"vantare/core/internal/hubhost/studio"
)

const stderrLimit = 64 * 1024

// Executable es el programa de overlays que se busca junto al anfitrión.
const Executable = "vantare-overlays-rune.exe"

// Job es lo que hay que pintar.
type Job struct {
	Kind               studio.WidgetKind
	Scale              string
	Settings, Snapshot []byte
}

// Capturer ejecuta una captura cada vez.
type Capturer interface {
	Busy() bool
	Start(job Job, now time.Time) error // err es un *module.Error
	Poll(now time.Time) (Image, bool, *module.Error)
	Cancel()
}

type running struct {
	child   *process.Child
	dir     string
	stderr  *os.File
	started time.Time
}

// Process es el Capturer real: un proceso en un Job que muere con nosotros.
type Process struct {
	Root       string // carpeta privada del anfitrión (hub/preview)
	Executable string // ruta absoluta del programa de overlays
	// Protect restringe la carpeta al usuario (storage::private_acl).
	Protect func(dir string) error
	extra   []string // variables de más, solo en las pruebas
	cleaned bool
	active  *running
}

// Sibling es el programa de overlays junto a host.
func Sibling(host string) string { return filepath.Join(filepath.Dir(host), Executable) }

func (p *Process) Busy() bool { return p.active != nil }

// Arguments son los de la orden de captura.
func Arguments(dir string, job Job) []string {
	args := []string{"--capture-scene", "--widget", string(job.Kind), "--settings", filepath.Join(dir, "settings.json"),
		"--scale", job.Scale, "--output", filepath.Join(dir, "image.png")}
	if job.Snapshot != nil {
		args = append(args, "--snapshot", filepath.Join(dir, "snapshot.json"))
	}
	return args
}

// environment no lleva PATH ni nada de la sesión del Hub.
func environment(dir string) []string {
	env := []string{"TEMP=" + dir, "TMP=" + dir}
	for _, name := range []string{"SystemRoot", "SystemDrive", "WINDIR", "LOCALAPPDATA", "APPDATA", "USERPROFILE", "VANTARE_SIN_GRAFICOS"} {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	return env
}

// sweep vacía la carpeta propia sin atravesar enlaces.
func sweep(root string) error {
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		return module.ErrIO
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, e := range entries {
		path := filepath.Join(root, e.Name())
		if e.IsDir() && e.Type()&(fs.ModeSymlink|fs.ModeIrregular) == 0 {
			if err := sweep(path); err != nil {
				return err
			}
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	return nil
}

func (p *Process) Start(job Job, now time.Time) error {
	if p.Busy() {
		return module.ErrBusy
	}
	if info, err := os.Stat(p.Executable); err != nil || !info.Mode().IsRegular() {
		return failed(Unavailable)
	}
	if !p.cleaned {
		if os.MkdirAll(p.Root, 0o700) != nil || (p.Protect != nil && p.Protect(p.Root) != nil) || sweep(p.Root) != nil {
			return module.ErrIO
		}
		p.cleaned = true
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return module.ErrIO
	}
	r := &running{dir: filepath.Join(p.Root, hex.EncodeToString(id[:])), started: now}
	if os.Mkdir(r.dir, 0o700) != nil {
		return module.ErrIO
	}
	p.active = r
	if err := p.spawn(r, job); err != nil {
		p.Cancel()
		return err
	}
	return nil
}

func (p *Process) spawn(r *running, job Job) error {
	if os.WriteFile(filepath.Join(r.dir, "settings.json"), job.Settings, 0o600) != nil ||
		(job.Snapshot != nil && os.WriteFile(filepath.Join(r.dir, "snapshot.json"), job.Snapshot, 0o600) != nil) {
		return module.ErrIO
	}
	var err error
	if r.stderr, err = os.Create(filepath.Join(r.dir, "stderr")); err != nil {
		return module.ErrIO
	}
	if r.child, err = process.Spawn(p.Executable, Arguments(r.dir, job), append(environment(r.dir), p.extra...), r.stderr); err != nil {
		return failed(Unavailable)
	}
	return nil
}

// Cancel mata, espera y borra los archivos privados.
func (p *Process) Cancel() {
	r := p.active
	if r == nil {
		return
	}
	p.active = nil
	if r.child != nil {
		r.child.Close()
	}
	if r.stderr != nil {
		r.stderr.Close()
	}
	os.RemoveAll(r.dir)
}

func head(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}

// Poll no bloquea; con done el hijo ya está recogido y sus archivos borrados.
func (p *Process) Poll(now time.Time) (img Image, done bool, fail *module.Error) {
	r := p.active
	if r == nil {
		return img, false, nil
	}
	info, err := os.Stat(filepath.Join(r.dir, "stderr"))
	switch {
	case err != nil || info.Size() > stderrLimit:
		fail = failed(CaptureFailed)
	case now.Sub(r.started) >= TimeoutMs*time.Millisecond:
		fail = failed(Timeout)
	default:
		code, exited, err := r.child.Exited(0)
		if err == nil && !exited {
			return img, false, nil
		}
		stderr, errStderr := head(filepath.Join(r.dir, "stderr"), 1024)
		if errStderr != nil || err != nil {
			fail = failed(CaptureFailed)
		} else if fail = exitError(int(code), stderr); fail == nil {
			data, err := head(filepath.Join(r.dir, "image.png"), PNGLimit+1)
			if err != nil {
				fail = failed(CaptureFailed)
			} else {
				img, fail = image(data)
			}
		}
	}
	p.Cancel()
	return img, true, fail
}
