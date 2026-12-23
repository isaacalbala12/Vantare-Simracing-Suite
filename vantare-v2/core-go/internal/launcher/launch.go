package launcher

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// Variable solo para las pruebas bajo un Job que prohíbe salirse.
var createFlags uint32 = windows.CREATE_NO_WINDOW | windows.CREATE_BREAKAWAY_FROM_JOB

// command arranca exactamente el archivo que nombra executable, fuera del Job
// para que sobreviva al Hub o al supervisor. Con os.StartProcess, que no prueba
// extensiones como os/exec.
func command(executable string, args []string) (*os.Process, error) {
	if !IsExecutable(executable) {
		return nil, fmt.Errorf("ejecutable ausente: %s", executable)
	}
	process, err := start(executable, args)
	if err != nil {
		return nil, fmt.Errorf("arrancar %s: %w", executable, err)
	}
	return process, nil
}

func start(executable string, args []string) (*os.Process, error) {
	// La ruta canónica ya no lleva los puntos y espacios que Windows ignora.
	canonical, err := Canonicalize(executable)
	if err != nil {
		return nil, err
	}
	program, err := userPath(canonical)
	if err != nil {
		return nil, err
	}
	attr := &syscall.SysProcAttr{CreationFlags: createFlags}
	argv := append([]string{program}, args...)
	switch name := lowerASCII(program); {
	case strings.HasSuffix(name, ".bat"), strings.HasSuffix(name, ".cmd"):
		// Windows los daría a cmd.exe sin escapar nada.
		if attr.CmdLine, err = batchCommandLine(program, args); err != nil {
			return nil, err
		}
		system, err := windows.GetSystemDirectory()
		if err != nil {
			return nil, err
		}
		program = filepath.Join(system, "cmd.exe")
	case strings.HasSuffix(name, "."), strings.HasSuffix(name, " "):
		return nil, errors.New("nombre de archivo no admitido")
	}
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	defer null.Close()
	return os.StartProcess(program, argv,
		&os.ProcAttr{Dir: filepath.Dir(executable), Files: []*os.File{null, null, null}, Sys: attr})
}

// userPath quita `\\?\` solo si la ruta corta sigue nombrando el mismo archivo.
func userPath(canonical string) (string, error) {
	short, ok := strings.CutPrefix(canonical, `\\?\`)
	if !ok || len(short) < 3 || short[1] != ':' || len(utf16.Encode([]rune(canonical))) >= windows.MAX_PATH {
		return canonical, nil
	}
	full, err := windows.FullPath(short)
	if err != nil || full != short {
		return canonical, err
	}
	return short, nil
}

// batchCommandLine es make_bat_command_line de la biblioteca estándar de Rust:
// todo signo de cmd.exe queda entre comillas y `%` no expande variables.
func batchCommandLine(script string, args []string) (string, error) {
	if strings.Contains(script, `"`) || strings.HasSuffix(script, `\`) {
		return "", errors.New("nombre de script no admitido")
	}
	var line strings.Builder
	line.WriteString(`cmd.exe /e:ON /v:OFF /d /c ""` + script + `"`)
	for _, arg := range args {
		if strings.ContainsAny(arg, "\r\n\x00") {
			return "", errors.New("argumentos no admitidos para un script")
		}
		quote := arg == "" || strings.HasSuffix(arg, `\`) || strings.ContainsFunc(arg, needsQuotes)
		line.WriteByte(' ')
		if quote {
			line.WriteByte('"')
		}
		backslashes := 0
		for _, c := range arg {
			switch c {
			case '\\':
				backslashes++
			case '"':
				line.WriteString(strings.Repeat(`\`, backslashes) + `"`)
				backslashes = 0
			case '%':
				line.WriteString("%%cd:~,")
				backslashes = 0
			default:
				backslashes = 0
			}
			line.WriteRune(c)
		}
		if quote {
			line.WriteString(strings.Repeat(`\`, backslashes) + `"`)
		}
	}
	line.WriteByte('"')
	return line.String(), nil
}

func needsQuotes(c rune) bool {
	if c >= unicode.MaxASCII+1 {
		return unicode.IsControl(c)
	}
	return !(unicode.IsLetter(c) || unicode.IsDigit(c) || strings.ContainsRune(`#$*+-./:?@\_`, c))
}
