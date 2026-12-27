package launcher

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/jsonx"
)

func contentHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// reviewContent devuelve la huella de lo que se ejecutará y el texto a revisar:
// cambiar contenido, comandos o discovery invalida la confianza.
func reviewContent(document *Document, profile *Profile, discovery *Discovery) (string, string, error) {
	commands := []any{}
	steps := []any{}
	for i := range profile.Steps {
		step := &profile.Steps[i]
		app := document.app(step.AppID)
		if app == nil {
			return "", "", errors.New("Aplicación no encontrada")
		}
		program, args, steam, err := effectiveCommand(app, step, discovery)
		if err != nil {
			return "", "", err
		}
		steps = append(steps, map[string]any{"app": app.Name, "path": program, "args": args, "steam": steam, "delay": step.DelaySeconds})
		commands = append(commands, []any{discovery.App(app.ID).Executable, program, args})
	}
	// Las estadísticas de uso no cambian lo que el usuario revisó.
	content := *profile
	content.LaunchCount, content.LastLaunchedAt, content.AvgChainDurationMs = 0, nil, 0
	var steam *string
	if discovery.SteamExecutable != "" {
		steam = &discovery.SteamExecutable
	}
	data, err := jsonx.Marshal([]any{content.clone(), commands, steam})
	if err != nil {
		return "", "", fmt.Errorf("Revisar perfil: %w", err)
	}
	policy := profile.EffectivePolicy()
	message, err := jsonx.Marshal(map[string]any{
		"name": profile.Name, "startup": profile.LaunchOnWindowsStartup, "hotkey": profile.Hotkey,
		"firstDelay": policy.FirstStepDelay, "retries": policy.MaxRetries,
		"alreadyRunning": policy.AlreadyRunning, "steps": steps,
	})
	if err != nil {
		return "", "", fmt.Errorf("Revisar perfil: %w", err)
	}
	return contentHash(data), string(message), nil
}

func (r *run) reviewImport(document *Document, profile *Profile, discovery *Discovery) error {
	root, err := ipc.RootFromEnv()
	if err != nil {
		return errors.New("No se pudo guardar la confianza del perfil")
	}
	return r.reviewAt(document, profile, discovery, filepath.Join(root.Native(), "launcher-trust"))
}

func (r *run) reviewAt(document *Document, profile *Profile, discovery *Discovery, root string) error {
	hash, message, err := reviewContent(document, profile, discovery)
	if err != nil {
		return err
	}
	path := filepath.Join(root, contentHash([]byte(profile.ID))+".json")
	saved, err := files.Read(path, 64)
	if errors.Is(err, fs.ErrNotExist) {
		saved = nil
	} else if err != nil {
		return fmt.Errorf("Leer confianza: %w", err)
	}
	if saved != nil && string(saved) == hash {
		return nil
	}
	action, err := r.ask(NoStep, message, false, ipc.LauncherActionTrust, ipc.LauncherActionCancel)
	if err != nil {
		return err
	}
	if action != ipc.LauncherActionTrust || r.cancel.Cancelled() {
		if !r.cancel.Cancelled() {
			r.trustDeclined = true
		}
		return errors.New("Lanzamiento cancelado; no se abrió ninguna aplicación")
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return fmt.Errorf("Guardar confianza: %w", err)
	}
	return files.Save(path, []byte(hash), files.Observed(saved), files.DefaultOptions())
}
