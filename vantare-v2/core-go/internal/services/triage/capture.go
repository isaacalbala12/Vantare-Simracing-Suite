package triage

// Solo campos de hardware admitidos y nombres de proceso conocidos; nunca rutas
// ni identificadores.

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"
	"unicode/utf8"

	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/services"
)

// Copia de native/services/src/triage/capture.ps1 (una prueba vigila que no se separen).
//
//go:embed capture.ps1
var script []byte

const outputLimit = 8192

type observed struct {
	System      any     `json:"system"`
	Game        string  `json:"game"`
	GameVersion *string `json:"game_version"`
}

// bounded guarda hasta outputLimit+1 y sigue drenando para que el hijo no se bloquee.
type bounded struct{ bytes.Buffer }

func (b *bounded) Write(p []byte) (int, error) {
	if room := outputLimit + 1 - b.Len(); room > 0 {
		b.Buffer.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func run(cmd func(context.Context) *exec.Cmd, input []byte, timeout time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := cmd(ctx)
	var out bounded
	// -Command - termina un bloque multilínea con una línea vacía, no con EOF.
	c.Stdin = io.MultiReader(bytes.NewReader(input), bytes.NewReader([]byte("\n")))
	c.Stdout, c.WaitDelay = &out, time.Second
	if err := c.Start(); err != nil {
		return nil, services.ErrUnsupported
	}
	if c.Wait() != nil {
		return nil, services.ErrOffline
	}
	if out.Len() > outputLimit {
		return nil, services.ErrTooLarge
	}
	return out.Bytes(), nil
}

func capture(system bool) (observed, error) {
	data, err := run(func(ctx context.Context) *exec.Cmd {
		c := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "-")
		flag := "0"
		if system {
			flag = "1"
		}
		c.Env = append(os.Environ(), "VANTARE_TRIAGE_SYSTEM="+flag)
		c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x0800_0000} // CREATE_NO_WINDOW
		return c
	}, script, 8*time.Second)
	if err != nil {
		return observed{}, err
	}
	var result observed
	if strict.Unmarshal(data, &result) != nil {
		return observed{}, services.ErrProtocol
	}
	// Como serde, un entero sigue siendo entero: en float64 no se distinguiría y
	// la lista blanca lo descartaría.
	var exact struct {
		System any `json:"system"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if decoder.Decode(&exact) != nil {
		return observed{}, services.ErrProtocol
	}
	result.System = exact.System
	return result, result.valid()
}

func (o observed) valid() error {
	system, err := jsonx.Marshal(o.System)
	if o.Game != "lmu" && o.Game != "acc" && o.Game != "none" || err != nil || len(system) > 4096 ||
		o.GameVersion != nil && utf8.RuneCountInString(*o.GameVersion) > 120 {
		return services.ErrProtocol
	}
	return nil
}
