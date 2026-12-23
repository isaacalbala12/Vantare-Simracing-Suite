package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

const (
	linkLimit      = 128
	outputLimit    = 131_072
	createNoWindow = windows.CREATE_NO_WINDOW
)

// hint filtra por nombre los enlaces que merece la pena resolver.
func hint(name string) bool {
	name = lowerASCII(name)
	return slices.ContainsFunc(Catalog, func(app CatalogApp) bool {
		if app.SteamID != 0 {
			return false
		}
		return slices.ContainsFunc(app.Matchers, func(m string) bool { return strings.Contains(name, m) }) ||
			slices.ContainsFunc(app.Executables, func(exe string) bool {
				stem := lowerASCII(strings.TrimSuffix(exe, filepath.Ext(exe)))
				return stem != "app" && stem != "update" && strings.Contains(name, stem)
			})
	})
}

func gather(root string, depth int, budget *int, links, warnings *[]string) {
	if !IsLocalPath(root) || isLink(root) {
		return
	}
	entries, err := readDir(root, *budget+1)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		*warnings = append(*warnings, fmt.Sprintf("leer accesos directos de %s: %v", root, err))
		return
	}
	// Una entrada de más delata el truncamiento.
	if len(entries) > *budget {
		*warnings = append(*warnings, truncated(root))
		entries = entries[:*budget]
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	for _, entry := range entries {
		if *budget == 0 {
			*warnings = append(*warnings, truncated(root))
			return
		}
		if len(*links) == linkLimit {
			*warnings = append(*warnings, "accesos directos truncados a 128 enlaces: "+root)
			return
		}
		*budget--
		path := filepath.Join(root, entry.Name())
		kind := entry.Type()
		switch {
		case kind&(os.ModeSymlink|os.ModeIrregular) != 0:
		case entry.IsDir():
			if depth > 0 {
				gather(path, depth-1, budget, links, warnings)
			}
		case kind.IsRegular() && equalASCII(filepath.Ext(path), ".lnk") && hint(entry.Name()):
			*links = append(*links, path)
		}
	}
}

func systemShortcuts(warnings *[]string) []string {
	var links []string
	budget := scanBudget
	for _, root := range []struct {
		variable, relative string
		depth              int
	}{
		{"USERPROFILE", "Desktop", 0},
		{"PUBLIC", "Desktop", 0},
		{"APPDATA", "Microsoft/Windows/Start Menu/Programs", 2},
		{"PROGRAMDATA", "Microsoft/Windows/Start Menu/Programs", 2},
	} {
		if value, ok := os.LookupEnv(root.variable); ok {
			gather(filepath.Join(value, root.relative), root.depth, &budget, &links, warnings)
		}
	}
	var targets []string
	for group := range slices.Chunk(links, 16) {
		resolved, err := resolveShortcuts(group)
		if err != nil {
			*warnings = append(*warnings, err.Error())
		}
		targets = append(targets, resolved...)
	}
	return targets
}

// acceptsTarget exige destino de confianza a los enlaces que cualquiera puede plantar.
func acceptsTarget(link, target string, sharedRoots []string) bool {
	real, err := Canonicalize(link)
	if err != nil {
		return false
	}
	shared := slices.ContainsFunc(sharedRoots, func(root string) bool {
		if underASCII(link, root) {
			return true
		}
		realRoot, err := Canonicalize(root)
		return err == nil && underASCII(real, realRoot)
	})
	return !shared || IsTrustedInstallPath(target)
}

// windowsPowerShell es la ruta absoluta: por nombre se ejecutaría uno plantado.
func windowsPowerShell() (string, error) {
	root, ok := os.LookupEnv("SystemRoot")
	if !ok {
		return "", errors.New("SystemRoot ausente")
	}
	return filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe"), nil
}

const shortcutScript = `$ErrorActionPreference='Stop'; $out=@(); $shell=New-Object -ComObject WScript.Shell; try { foreach($path in ($env:VANTARE_SHORTCUT_PATHS | ConvertFrom-Json)) { try { $link=$shell.CreateShortcut($path); $out+= [string]$link.TargetPath; [void][Runtime.InteropServices.Marshal]::FinalReleaseComObject($link) } catch { $out+=''; } } [Console]::OutputEncoding=[Text.UTF8Encoding]::new($false); ConvertTo-Json -InputObject @($out) -Compress } finally { [void][Runtime.InteropServices.Marshal]::FinalReleaseComObject($shell) }`

// resolveShortcuts lee solo TargetPath: nunca ejecuta ni modifica el enlace.
func resolveShortcuts(links []string) ([]string, error) {
	if slices.ContainsFunc(links, func(p string) bool { return !IsLocalPath(p) }) {
		return nil, errors.New("accesos directos requieren disco local")
	}
	data, err := json.Marshal(links)
	if err != nil {
		return nil, fmt.Errorf("rutas de shortcuts: %w", err)
	}
	if len(data) > 16_000 {
		return nil, errors.New("rutas de shortcuts demasiado largas")
	}
	executable, err := windowsPowerShell()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "-NoProfile", "-NonInteractive", "-Command", shortcutScript)
	cmd.Env = append(os.Environ(), "VANTARE_SHORTCUT_PATHS="+string(data))
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	cmd.WaitDelay = time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("lector local de shortcuts: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("lector local de shortcuts: %w", err)
	}
	output, readErr := io.ReadAll(io.LimitReader(stdout, outputLimit+1))
	_, drainErr := io.Copy(io.Discard, stdout)
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, errors.New("lector de shortcuts supero 20 segundos")
	}
	if err := errors.Join(readErr, drainErr); err != nil {
		return nil, fmt.Errorf("leer shortcuts: %w", err)
	}
	if waitErr != nil || len(output) > outputLimit {
		return nil, errors.New("lectura de shortcuts fallida o demasiado grande")
	}
	var targets []string
	if err := json.Unmarshal(output, &targets); err != nil {
		return nil, fmt.Errorf("respuesta de shortcuts: %w", err)
	}
	if len(targets) != len(links) {
		return nil, errors.New("respuesta de shortcuts incompleta")
	}
	var shared []string
	for _, name := range []string{"PUBLIC", "ProgramData"} {
		if value, ok := os.LookupEnv(name); ok {
			shared = append(shared, value)
		}
	}
	var accepted []string
	for i, target := range targets {
		if IsExecutable(target) && acceptsTarget(links[i], target, shared) {
			accepted = append(accepted, target)
		}
	}
	return accepted, nil
}
