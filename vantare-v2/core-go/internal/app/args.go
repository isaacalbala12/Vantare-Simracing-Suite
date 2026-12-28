package app

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Usage es la ayuda de vantare-core (y del modo de desarrollo de vantare).
const Usage = "uso: vantare-core (--replay <fixture.bin|corpus.tar.gz> [--build <versión de LMU>] " +
	"[--velocidad 1.0] | --live) [--simulator lmu|acc, sin él en vivo se lee el juego abierto] [--pipe <nombre>] [--recording <JSONL>] [--series-dir <DIR>] [--engineer-image <EXE>]"

// Args son los argumentos del núcleo. Replay vacío con Live falso no es válido.
type Args struct {
	Live          bool
	Replay, Build string
	HasBuild      bool
	Speed         float64
	Pipe          string
	Simulator     string // "" solo en vivo: el juego abierto
	Recording     string
	SeriesDir     string
	EngineerImage string
	ManagedRights bool
}

// ParseArgs admite los mismos argumentos que vantare-core en Rust.
func ParseArgs(argv []string) (Args, error) {
	args := Args{Speed: 1}
	var hasReplay, hasSpeed, hasSeries, hasSimulator bool
	for len(argv) > 0 {
		flag := argv[0]
		argv = argv[1:]
		var value string
		switch {
		case flag == "--live":
			args.Live = true
			continue
		case flag == "--managed-rights" && !args.ManagedRights:
			args.ManagedRights = true
			continue
		case flag == "--replay", flag == "--build", flag == "--velocidad", flag == "--pipe",
			flag == "--recording", flag == "--engineer-image", flag == "--simulator",
			flag == "--series-dir" && !hasSeries:
			if len(argv) == 0 {
				return Args{}, fmt.Errorf("%s necesita un valor", flag)
			}
			value, argv = argv[0], argv[1:]
		default:
			return Args{}, fmt.Errorf("argumento desconocido: %s", flag)
		}
		switch flag {
		case "--replay":
			args.Replay, hasReplay = value, true
		case "--build":
			args.Build, args.HasBuild = value, true
		case "--velocidad":
			speed, err := strconv.ParseFloat(value, 64)
			if err != nil || strings.ContainsAny(value, "xX_") || math.IsNaN(speed) || speed <= 0 || speed > 1000 {
				return Args{}, fmt.Errorf("velocidad no válida: %s", value)
			}
			args.Speed, hasSpeed = speed, true
		case "--pipe":
			args.Pipe = value
		case "--series-dir":
			if value == "" || strings.HasPrefix(value, "--") {
				return Args{}, errors.New("--series-dir necesita un directorio")
			}
			args.SeriesDir, hasSeries = value, true
		case "--recording":
			args.Recording = value
		case "--engineer-image":
			args.EngineerImage = value
		case "--simulator":
			args.Simulator, hasSimulator = value, true
		}
	}
	if !hasSimulator && !args.Live {
		args.Simulator = "lmu"
	}
	if (hasSimulator || !args.Live) && args.Simulator != "lmu" && args.Simulator != "acc" {
		return Args{}, errors.New("--simulator debe ser lmu o acc")
	}
	if args.Simulator == "acc" && args.HasBuild {
		return Args{}, errors.New("ACC obtiene la versión de la captura; --build es solo de LMU")
	}
	switch {
	case hasReplay && !args.Live:
	case !hasReplay && args.Live && !args.HasBuild && !hasSpeed:
	case !hasReplay && args.Live:
		return Args{}, errors.New("--build y --velocidad son de --replay")
	default:
		return Args{}, errors.New("indica exactamente uno de --replay o --live")
	}
	return args, nil
}
