package supervisor

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const Usage = "uso: vantare [--core-bin R] [--overlays-bin R] [--overlays-engine gpui|rune] [--relative actual|nuevo] [--motor ninguno|todos|WIDGET,...] [--plazo MS] [--reinicios N] [--instancia S] [--launcher-file R] [--launch PERFIL] [--engineer CURSOR] [--engineer-bin R] [-- ARGS-DEL-NÚCLEO [-- ARGS-DE-OVERLAYS [-- ARGS-DE-ENGINEER]]]\n     vantare --parar [--instancia S]"

type Program struct {
	Path string
	Args []string
}

type Config struct {
	Core, Overlays                               Program
	Engineer                                     *Program
	Grace                                        time.Duration
	Restarts                                     uint32
	Instance, LauncherFile, Launch, Installation string
	// Relative: "nuevo" añade su proceso; "actual" o vacío, lo de siempre.
	Relative string
	// Motor: los widgets que pinta vantare-motor-overlays, "todos" o una lista;
	// "ninguno", solo los overlays de antes. Parse pone "todos" si nadie elige.
	Motor                                string
	HasLauncherFile, HasLaunch, StopOnly bool
}

func Parse(args []string, binDir string) (Config, error) {
	engine, hasEngine := os.LookupEnv("VANTARE_OVERLAYS_ENGINE")
	config, err := parse(args, binDir, engine, hasEngine)
	if value, ok := os.LookupEnv("VANTARE_RELATIVE_ENGINE"); ok && err == nil && config.Relative == "" {
		if err := validateRelative(value); err != nil {
			return Config{}, fmt.Errorf("VANTARE_RELATIVE_ENGINE: %w", err)
		}
		config.Relative = value
	}
	if value, ok := os.LookupEnv("VANTARE_MOTOR_WIDGETS"); ok && err == nil && config.Motor == "" {
		if err := validateMotor(value); err != nil {
			return Config{}, fmt.Errorf("VANTARE_MOTOR_WIDGETS: %w", err)
		}
		config.Motor = value
	}
	// De fábrica pinta el motor y los overlays de antes quedan de reserva. Solo
	// ellos saben cederle los widgets: con otros se pintaría todo dos veces.
	if err == nil && config.Motor == "" && config.Relative != "nuevo" && filepath.Base(config.Overlays.Path) == "vantare-overlays.exe" {
		config.Motor = "todos"
	}
	return config, err
}

func parse(args []string, binDir, engineEnv string, hasEngineEnv bool) (Config, error) {
	config := Config{Core: Program{Path: filepath.Join(binDir, "vantare-core.exe")}, Grace: 3 * time.Second, Restarts: 5}
	engineerBin := filepath.Join(binDir, "vantare-engineer.exe")
	var overlaysBin, engine string
	var explicitOverlays bool
	var engineerArgs []string
	for len(args) > 0 {
		flag := args[0]
		args = args[1:]
		switch {
		case flag == "--parar":
			config.StopOnly = true
			continue
		case strings.HasPrefix(flag, "--launch="):
			config.Launch, config.HasLaunch = flag[9:], true
			continue
		case flag == "--":
			var found bool
			config.Core.Args, args, found = splitArgs(args)
			if found {
				config.Overlays.Args, engineerArgs, _ = splitArgs(args)
			}
			args = nil
			continue
		}
		switch flag {
		case "--core-bin", "--overlays-bin", "--overlays-engine", "--relative", "--motor", "--engineer-bin", "--engineer", "--plazo", "--reinicios", "--instancia", "--launcher-file", "--launch":
		default:
			return Config{}, fmt.Errorf("argumento desconocido: %s", flag)
		}
		if len(args) == 0 {
			return Config{}, fmt.Errorf("%s pide un valor", flag)
		}
		v := args[0]
		args = args[1:]
		switch flag {
		case "--core-bin":
			config.Core.Path = v
		case "--overlays-bin":
			overlaysBin, explicitOverlays = v, true
		case "--overlays-engine":
			if err := validateEngine(v); err != nil {
				return Config{}, fmt.Errorf("%s: %w", flag, err)
			}
			engine = v
		case "--relative":
			if err := validateRelative(v); err != nil {
				return Config{}, fmt.Errorf("%s: %w", flag, err)
			}
			config.Relative = v
		case "--motor":
			if err := validateMotor(v); err != nil {
				return Config{}, fmt.Errorf("%s: %w", flag, err)
			}
			config.Motor = v
		case "--engineer-bin":
			engineerBin = v
		case "--engineer":
			config.Engineer = &Program{Args: []string{"--pipe", "--cursor", v}}
		case "--plazo":
			ms, err := strconv.ParseUint(strings.TrimPrefix(v, "+"), 10, 64)
			if err != nil {
				return Config{}, errors.New("--plazo: milisegundos")
			}
			config.Grace = time.Duration(min(ms, uint64(math.MaxInt64/int64(time.Millisecond)))) * time.Millisecond
		case "--reinicios":
			n, err := strconv.ParseUint(strings.TrimPrefix(v, "+"), 10, 32)
			if err != nil {
				return Config{}, errors.New("--reinicios: un entero")
			}
			config.Restarts = uint32(n)
		case "--instancia":
			config.Instance = v
		case "--launcher-file":
			config.LauncherFile, config.HasLauncherFile = v, true
		case "--launch":
			config.Launch, config.HasLaunch = v, true
		}
	}
	if explicitOverlays {
		config.Overlays.Path = overlaysBin
	} else {
		if engine == "" && hasEngineEnv {
			if err := validateEngine(engineEnv); err != nil {
				return Config{}, fmt.Errorf("VANTARE_OVERLAYS_ENGINE: %w", err)
			}
			engine = engineEnv
		}
		config.Overlays.Path = filepath.Join(binDir, "vantare-overlays.exe")
		if engine == "rune" {
			config.Overlays.Path = filepath.Join(binDir, "vantare-overlays-rune.exe")
			if !config.StopOnly {
				info, err := os.Stat(config.Overlays.Path)
				if err != nil || !info.Mode().IsRegular() {
					return Config{}, fmt.Errorf("Falta el ejecutable de overlays Rune: %s", config.Overlays.Path)
				}
			}
		}
	}
	var pipes int
	for _, arg := range config.Core.Args {
		if arg == "--pipe" {
			pipes++
		}
	}
	if pipes > 1 {
		return Config{}, errors.New("--pipe del núcleo no se puede repetir")
	}
	if engineer := config.Engineer; engineer != nil {
		engineer.Path = engineerBin
		if photo, ok := argValue(config.Core.Args, "--pipe"); ok {
			engineer.Args = append(engineer.Args, "--pipe-name", photo)
		}
		config.Core.Args = append(config.Core.Args, "--engineer-image", engineer.Path)
		engineer.Args = append(engineer.Args, "--core-image", config.Core.Path)
		engineer.Args = append(engineer.Args, engineerArgs...)
	} else if len(engineerArgs) > 0 {
		return Config{}, errors.New("argumentos Engineer requieren --engineer R")
	}
	if config.HasLaunch {
		if !validProfile(config.Launch) {
			return Config{}, errors.New("--launch: ID de perfil inválido")
		}
		if config.StopOnly {
			return Config{}, errors.New("--launch no se combina con --parar")
		}
		if len(config.Core.Args) == 0 {
			config.Core.Args = []string{"--live"}
		}
	}
	return config, nil
}

func splitArgs(args []string) ([]string, []string, bool) {
	if i := slices.Index(args, "--"); i >= 0 {
		return slices.Clone(args[:i]), args[i+1:], true
	}
	return slices.Clone(args), nil, false
}

func argValue(args []string, name string) (string, bool) {
	if i := slices.Index(args, name); i >= 0 && i+1 < len(args) {
		return args[i+1], true
	}
	return "", false
}

func validateEngine(engine string) error {
	if engine != "gpui" && engine != "rune" {
		return fmt.Errorf("valor inválido %q; se espera gpui|rune", engine)
	}
	return nil
}

func validateRelative(value string) error {
	if value != "actual" && value != "nuevo" {
		return fmt.Errorf("valor inválido %q; se espera actual|nuevo", value)
	}
	return nil
}

// validateMotor solo mira la forma: qué widgets sabe pintar lo dice el motor, y
// si no conoce uno se para él, no Vantare.
func validateMotor(value string) error {
	seen := map[string]bool{}
	for _, name := range strings.Split(value, ",") {
		word := name != "" && strings.Trim(name, "abcdefghijklmnopqrstuvwxyz-") == ""
		if !word || seen[name] || strings.Contains(value, ",") && (name == "todos" || name == "ninguno") {
			return fmt.Errorf("valor inválido %q; se espera ninguno, todos o widgets separados por comas", value)
		}
		seen[name] = true
	}
	return nil
}

func validProfile(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for _, c := range []byte(id) {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
