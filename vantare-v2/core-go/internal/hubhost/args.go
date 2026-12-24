package hubhost

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
)

// Args son los argumentos del anfitrión.
type Args struct {
	Controlled bool
	Pipe       string
	Env        module.Env // Recordings vacía si la sesión no la nombra
}

var errArgs = errors.New("hub: invalid arguments")

// ErrRecordings: la carpeta de grabaciones no es la de esta instalación.
var ErrRecordings = errors.New("hub: recordings folder is not the one of the installation")

// ParseArgs lee los argumentos. installation es la raíz desde la que corre el
// anfitrión, vacía fuera de una instalación.
func ParseArgs(args []string, pipe, installation string) (Args, error) {
	root, err := ipc.RootFromEnv()
	if err != nil {
		return Args{}, err
	}
	out := Args{Pipe: pipe, Env: module.Env{DataDir: root.Hub(), Layout: root.Layout(), Launcher: root.Launcher(), Engineer: root.Engineer()}}
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		flag := args[i]
		if seen[flag] {
			return Args{}, errArgs
		}
		seen[flag] = true
		if flag == "--control-stdin" {
			out.Controlled = true
			continue
		}
		if i++; i == len(args) {
			return Args{}, errArgs
		}
		switch value := args[i]; {
		case flag == "--pipe" && strings.TrimSpace(value) != "":
			out.Pipe = value
		case flag == "--data-dir":
			out.Env.DataDir = value
		case flag == "--layout":
			out.Env.Layout = value
		case flag == "--launcher-file":
			out.Env.Launcher = value
		case flag == "--engineer-settings":
			out.Env.Engineer = value
		case flag == "--recordings-dir":
			if !singleFolder(value, installation) {
				return Args{}, ErrRecordings
			}
			out.Env.Recordings = value
		default:
			return Args{}, errArgs
		}
	}
	for _, path := range []string{out.Env.DataDir, out.Env.Layout, out.Env.Launcher, out.Env.Engineer} {
		if !filepath.IsAbs(path) {
			return Args{}, errArgs
		}
	}
	if out.Env.Recordings == "" {
		out.Env.Recordings = filepath.Join(out.Env.DataDir, "recordings")
	}
	return out, nil
}

// singleFolder (ADR 0111 §3): exactamente <raíz>\recordings de esta
// instalación, en disco local y sin "..". Lo que la carpeta sea (no existe, un
// enlace, un archivo) no impide arrancar: Análisis dirá por qué no hay nada.
func singleFolder(value, installation string) bool {
	volume := filepath.VolumeName(value)
	if installation == "" || len(volume) != 2 || volume[1] != ':' || !strings.HasPrefix(value[2:], `\`) && !strings.HasPrefix(value[2:], "/") {
		return false
	}
	for _, part := range strings.FieldsFunc(value[3:], func(r rune) bool { return r == '\\' || r == '/' }) {
		if part == "." || part == ".." {
			return false
		}
	}
	trimmed := strings.TrimRight(value, `\/`)
	if !strings.EqualFold(filepath.Base(trimmed), "recordings") {
		return false
	}
	// La carpeta madre es la raíz misma, y sin enlaces por el camino.
	parent := trimmed[:len(trimmed)-len("recordings")-1]
	if parent == volume {
		parent += `\`
	}
	for at := filepath.Clean(parent); ; at = filepath.Dir(at) {
		info, err := os.Lstat(at)
		// Una unión o un enlace no es carpeta para Lstat; la nube sí.
		if err != nil || !info.IsDir() {
			return false
		}
		if filepath.Dir(at) == at {
			break
		}
	}
	a, errA := os.Stat(installation)
	b, errB := os.Stat(parent)
	return errA == nil && errB == nil && os.SameFile(a, b)
}
