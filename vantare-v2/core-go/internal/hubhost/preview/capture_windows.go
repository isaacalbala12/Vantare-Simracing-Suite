package preview

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/process"
	"vantare/core/internal/hubhost/studio"
)

const (
	stderrLimit = 64 * 1024
	// El motor tarda décimas; pasado esto se le da por colgado y queda sitio
	// para la reserva.
	motorTimeout = 5 * time.Second
)

// Los programas que atienden la orden de captura, junto al anfitrión.
const (
	Motor = "vantare-motor-overlays.exe" // el motor propio, por software
	Rune  = "vantare-overlays-rune.exe"  // de reserva
)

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
	job     Job
	reserve *module.Error // por qué no la ha hecho el motor; nil si la hace él
}

// Process es el Capturer real: un proceso en un Job que muere con nosotros. La
// foto la hace el motor; lo que él no pueda, Rune.
type Process struct {
	Root        string // carpeta privada del anfitrión (hub/preview)
	Motor, Rune string // rutas absolutas de los programas
	// Protect restringe la carpeta al usuario (storage::private_acl).
	Protect func(dir string) error
	extra   []string // variables de más, solo en las pruebas
	// skip: tipos que el motor ha dicho que no tiene o con los que se ha colgado,
	// hasta que se reinicie el Hub. No hay ninguna lista que mantener.
	skip    map[studio.WidgetKind]*module.Error
	cleaned bool
	active  *running
}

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
	fail := p.skip[job.Kind]
	if fail == nil {
		if fail = p.launch(p.Motor, job, now, nil); fail == nil {
			return nil
		} else if fail.Kind != "previewFailed" {
			return fail
		}
		log.Printf("host-preview: %s: %s no arranca; se prueba con Rune", job.Kind, Motor)
	}
	if fail = p.launch(p.Rune, job, now, fail); fail != nil {
		return fail
	}
	return nil
}

// launch arranca program en una carpeta recién hecha: nunca ve los restos de
// otra foto.
func (p *Process) launch(program string, job Job, now time.Time, reserve *module.Error) *module.Error {
	if info, err := os.Stat(program); err != nil || !info.Mode().IsRegular() {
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
	r := &running{dir: filepath.Join(p.Root, hex.EncodeToString(id[:])), started: now, job: job, reserve: reserve}
	if os.Mkdir(r.dir, 0o700) != nil {
		return module.ErrIO
	}
	p.active = r
	if err := p.spawn(program, r, job); err != nil {
		p.Cancel()
		return err
	}
	return nil
}

func (p *Process) spawn(program string, r *running, job Job) *module.Error {
	if os.WriteFile(filepath.Join(r.dir, "settings.json"), job.Settings, 0o600) != nil ||
		(job.Snapshot != nil && os.WriteFile(filepath.Join(r.dir, "snapshot.json"), job.Snapshot, 0o600) != nil) {
		return module.ErrIO
	}
	var err error
	if r.stderr, err = os.Create(filepath.Join(r.dir, "stderr")); err != nil {
		return module.ErrIO
	}
	if r.child, err = process.Spawn(program, Arguments(r.dir, job), append(environment(r.dir), p.extra...), r.stderr); err != nil {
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
	limit := TimeoutMs * time.Millisecond
	if r.reserve == nil {
		limit = motorTimeout
	}
	info, err := os.Stat(filepath.Join(r.dir, "stderr"))
	switch {
	case err != nil || info.Size() > stderrLimit:
		fail = failed(CaptureFailed)
	case now.Sub(r.started) >= limit:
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
	if r.reserve == nil && fail != nil && p.fallback(r.job, fail, now) {
		return Image{}, false, nil
	}
	if fail != nil && fail.Data == (reason{Unsupported}) {
		fail = failed(Unavailable) // el renderer no conoce la otra
	}
	return img, true, fail
}

// fallback pide a Rune la foto que el motor no ha podido hacer. Sin datos no lo
// intenta: a Rune le pasaría lo mismo.
func (p *Process) fallback(job Job, fail *module.Error, now time.Time) bool {
	why := fail.Data.(reason).Reason
	if why == NoDemo {
		return false
	}
	if why == Unsupported || why == Timeout {
		if p.skip == nil {
			p.skip = map[studio.WidgetKind]*module.Error{}
		}
		p.skip[job.Kind] = fail
	}
	log.Printf("host-preview: %s: el motor no ha hecho la foto (%s); se prueba con Rune", job.Kind, why)
	return p.launch(p.Rune, job, now, fail) == nil
}
