package launcher

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"vantare/core/internal/ipc/files"
)

// Availability separa encontrada, instalada y lanzable.
type Availability struct{ Found, Installed, Launchable bool }

// Detected es lo descubierto de una app; Executable vacío si no hay ruta.
type Detected struct {
	ID           string
	Executable   string
	Availability Availability
}

// Located es un nombre o ID junto a su carpeta.
type Located struct{ Name, Path string }

// Sources son los hechos locales de los que parte el discovery.
type Sources struct {
	KnownPaths []Located
	Registry   []Located
	SteamRoots []string
	Shortcuts  []string
	Warnings   []string
}

// Discovery es el resultado de un escaneo; no se persiste.
type Discovery struct {
	Apps []Detected
	// OnboardingAccInstalled solo informa al onboarding: ACC no está en el catálogo.
	OnboardingAccInstalled bool
	SteamExecutable        string
	Warnings               []string
}

var scanBudget = 20_000 // variable solo para las pruebas

func expand(template string) (string, bool) {
	rest, ok := strings.CutPrefix(template, "%")
	if !ok {
		return "", false
	}
	name, tail, ok := strings.Cut(rest, "%")
	value, found := os.LookupEnv(name)
	if !ok || !found {
		return "", false
	}
	return filepath.Join(value, strings.TrimLeft(tail, `\`)), true
}

// SystemSources lee rutas conocidas, accesos directos y registro de este equipo.
func SystemSources() Sources {
	var sources Sources
	for _, app := range Catalog {
		for _, template := range app.Paths {
			if path, ok := expand(template); ok {
				sources.KnownPaths = append(sources.KnownPaths, Located{app.ID, path})
			}
		}
	}
	for _, template := range []string{`%PROGRAMFILES(X86)%\Steam`, `%PROGRAMFILES%\Steam`} {
		if path, ok := expand(template); ok {
			sources.SteamRoots = append(sources.SteamRoots, path)
		}
	}
	sources.Shortcuts = systemShortcuts(&sources.Warnings)
	registrySources(&sources)
	return sources
}

// readDir devuelve como mucho limit entradas en el orden del sistema.
func readDir(root string, limit int) ([]fs.DirEntry, error) {
	dir, err := os.Open(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	info, err := dir.Stat()
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s no es una carpeta", root)
	}
	entries, err := dir.ReadDir(limit)
	if len(entries) > 0 || err == nil || errors.Is(err, io.EOF) {
		err = nil
	}
	return entries, err
}

func isLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0
}

func catalogExecutable(name string) bool {
	return slices.ContainsFunc(Catalog, func(app CatalogApp) bool {
		return slices.ContainsFunc(app.Executables, func(e string) bool { return equalASCII(e, name) })
	})
}

// index apunta los ejecutables del catálogo de un árbol, sin seguir uniones ni enlaces.
func index(root string, depth int, result map[string]string, budget *int, warnings *[]string) {
	if *budget == 0 || isLink(root) {
		return
	}
	entries, err := readDir(root, *budget)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		*warnings = append(*warnings, fmt.Sprintf("leer %s: %v", root, err))
		return
	}
	for _, entry := range entries {
		if *budget == 0 {
			return
		}
		*budget--
		kind := entry.Type()
		switch {
		case kind&(os.ModeSymlink|os.ModeIrregular) != 0:
		case entry.IsDir():
			if depth > 0 {
				index(filepath.Join(root, entry.Name()), depth-1, result, budget, warnings)
			}
		case kind.IsRegular():
			name := lowerASCII(entry.Name())
			if _, seen := result[name]; !seen && catalogExecutable(name) {
				result[name] = filepath.Join(root, entry.Name())
			}
		}
	}
}

func truncated(root string) string {
	return fmt.Sprintf("scan truncado a 20000 entradas: %s", root)
}

func find(root string, names []string, warnings *[]string) string {
	if !IsLocalPath(root) {
		if root != "" {
			*warnings = append(*warnings, "se omite ruta no local: "+root)
		}
		return ""
	}
	// El exe directo primero: no agotar el presupuesto en mods antes de verlo.
	for _, name := range names {
		if path := filepath.Join(root, name); IsExecutable(path) {
			return path
		}
	}
	found := map[string]string{}
	budget := scanBudget
	index(root, 3, found, &budget, warnings)
	if budget == 0 {
		*warnings = append(*warnings, truncated(root))
	}
	return first(found, names)
}

func first(found map[string]string, names []string) string {
	for _, name := range names {
		if path, ok := found[lowerASCII(name)]; ok {
			return path
		}
	}
	return ""
}

// vdfValues extrae los valores de una clave VDF, con los escapes de Steam.
func vdfValues(text, key string) []string {
	var tokens []string
	runes := []rune(text)
	for i := 0; i < len(runes); i++ {
		switch {
		case runes[i] == '/' && i+1 < len(runes) && runes[i+1] == '/':
			for i++; i < len(runes) && runes[i] != '\n'; i++ {
			}
		case runes[i] == '"':
			var token strings.Builder
			for i++; i < len(runes); i++ {
				if runes[i] == '"' {
					tokens = append(tokens, token.String())
					break
				}
				if runes[i] == '\\' {
					if i++; i == len(runes) {
						break
					}
				}
				token.WriteRune(runes[i])
			}
		}
	}
	var values []string
	for i := 0; i+1 < len(tokens); i++ {
		if equalASCII(tokens[i], key) {
			values = append(values, tokens[i+1])
		}
	}
	return values
}

func firstValue(text, key string) string {
	if values := vdfValues(text, key); len(values) > 0 {
		return values[0]
	}
	return ""
}

func readVDF(path string, warnings *[]string) (string, bool) {
	if _, err := os.Stat(path); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			*warnings = append(*warnings, fmt.Sprintf("inspeccionar %s: %v", path, err))
		}
		return "", false
	}
	data, err := files.Read(path, 1024*1024)
	if err == nil && !utf8.Valid(data) {
		err = fmt.Errorf("VDF %s: no es UTF-8", path)
	}
	if err != nil {
		*warnings = append(*warnings, err.Error())
		return "", false
	}
	return string(data), true
}

// steamLibraries son las carpetas de Steam y las bibliotecas que declaran.
func steamLibraries(roots []string, warnings *[]string) []string {
	var libraries []string
	for _, root := range roots {
		if IsLocalPath(root) {
			libraries = append(libraries, root)
		}
	}
	for _, root := range slices.Clone(libraries) {
		if text, ok := readVDF(filepath.Join(root, "steamapps", "libraryfolders.vdf"), warnings); ok {
			for _, path := range vdfValues(text, "path") {
				if IsLocalPath(path) {
					libraries = append(libraries, path)
				}
			}
		}
	}
	slices.SortStableFunc(libraries, func(a, b string) int { return strings.Compare(lowerASCII(a), lowerASCII(b)) })
	return slices.CompactFunc(libraries, equalASCII)
}

// Scan descubre las apps sobre las fuentes dadas.
func Scan(apps []App, sources Sources) Discovery {
	result := Discovery{Warnings: sources.Warnings}
	libraries := steamLibraries(sources.SteamRoots, &result.Warnings)
	for _, root := range sources.SteamRoots {
		if steam := filepath.Join(root, "steam.exe"); result.SteamExecutable == "" && IsLocalPath(root) && IsExecutable(steam) {
			result.SteamExecutable = steam
		}
	}
	acc := Detected{ID: "acc"}
	detectSteam(&CatalogApp{ID: "acc", SteamID: 805_550}, libraries, &acc, &result.Warnings)
	result.OnboardingAccInstalled = acc.Availability.Installed
	steamFiles := map[string]string{}
	budget := scanBudget
	for _, library := range libraries {
		common := filepath.Join(library, "steamapps", "common")
		index(common, 4, steamFiles, &budget, &result.Warnings)
		if budget == 0 {
			result.Warnings = append(result.Warnings, truncated(common))
			break
		}
	}
	for _, app := range apps {
		result.Apps = append(result.Apps, detectApp(app, &sources, libraries, steamFiles, &result.Warnings))
	}
	return result
}

// App busca lo descubierto de una app.
func (d *Discovery) App(id string) *Detected {
	for i := range d.Apps {
		if d.Apps[i].ID == id {
			return &d.Apps[i]
		}
	}
	return nil
}

func detectApp(app App, sources *Sources, libraries []string, steamFiles map[string]string, warnings *[]string) Detected {
	detected := Detected{ID: app.ID}
	official := catalogApp(app.ID)
	switch {
	case app.Executable != nil:
		// Una ruta manual desaparecida manda: nunca se sustituye en silencio.
		_, err := os.Stat(*app.Executable)
		detected.Availability.Found = err == nil
		if IsExecutable(*app.Executable) {
			detected.Executable = *app.Executable
		}
	case official != nil:
		for _, entry := range sources.Registry {
			name := lowerASCII(entry.Name)
			if !slices.ContainsFunc(official.Matchers, func(m string) bool { return strings.Contains(name, m) }) {
				continue
			}
			detected.Availability.Found = true
			if path := find(entry.Path, official.Executables, warnings); path != "" {
				detected.Executable = path
				break
			}
		}
		if detected.Executable == "" {
			for _, known := range sources.KnownPaths {
				if known.Name != app.ID {
					continue
				}
				if path := find(known.Path, official.Executables, warnings); path != "" {
					detected.Executable = path
					detected.Availability.Found = true
					break
				}
			}
		}
		detectSteam(official, libraries, &detected, warnings)
		if detected.Executable == "" {
			if detected.Executable = first(steamFiles, official.Executables); detected.Executable != "" {
				detected.Availability.Found = true
			}
		}
		if detected.Executable == "" && official.SteamID == 0 {
			for _, path := range sources.Shortcuts {
				file := filepath.Base(path)
				if slices.ContainsFunc(official.Executables, func(e string) bool { return equalASCII(e, file) }) && IsExecutable(path) {
					detected.Executable = path
					detected.Availability.Found = true
					break
				}
			}
		}
	}
	detected.Availability.Installed = detected.Availability.Installed || detected.Executable != ""
	detected.Availability.Launchable = detected.Executable != ""
	return detected
}

func detectSteam(official *CatalogApp, libraries []string, detected *Detected, warnings *[]string) {
	if official.SteamID == 0 {
		return
	}
	id := strconv.FormatUint(uint64(official.SteamID), 10)
	for _, root := range libraries {
		text, ok := readVDF(filepath.Join(root, "steamapps", "appmanifest_"+id+".acf"), warnings)
		if !ok || firstValue(text, "appid") != id {
			continue
		}
		detected.Availability.Found = true
		flags, err := strconv.ParseUint(firstValue(text, "StateFlags"), 10, 32)
		installed := err == nil && flags&4 != 0
		detected.Availability.Installed = detected.Availability.Installed || installed
		if !installed || detected.Executable != "" || len(official.Executables) == 0 {
			continue
		}
		// installdir es un nombre relativo: no puede salir de la biblioteca.
		if dir := firstValue(text, "installdir"); dir != "" && filepath.IsLocal(dir) && !slices.Contains(strings.FieldsFunc(dir, func(r rune) bool { return r == '/' || r == '\\' }), "..") {
			detected.Executable = find(filepath.Join(root, "steamapps", "common", dir), official.Executables, warnings)
		}
	}
}
