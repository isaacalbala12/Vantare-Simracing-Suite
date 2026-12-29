package launcher

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const stillActive = 259

// Variable solo para probar el proceso que muere durante la enumeración.
var exitCodeOf = windows.GetExitCodeProcess

// RunningAll devuelve los PID vivos cuya imagen es exactamente ese ejecutable.
// Un proceso inaccesible se omite sin adquirir autoridad sobre él.
func RunningAll(path string) ([]uint32, error) {
	expected, err := Canonicalize(path)
	if err != nil {
		return nil, fmt.Errorf("identidad del ejecutable: %w", err)
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("enumerar procesos: %w", err)
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{}
	entry.Size = uint32(unsafe.Sizeof(entry))
	buffer := make([]uint16, 32768)
	// Solo se canoniza la imagen cuyo nombre puede coincidir.
	name := filepath.Base(expected)
	var pids []uint32
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		process, openErr := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.ProcessID)
		if openErr != nil {
			continue
		}
		length := uint32(len(buffer))
		var code uint32
		if windows.QueryFullProcessImageName(process, 0, &buffer[0], &length) == nil {
			raw := windows.UTF16ToString(buffer[:length])
			// Un nombre corto 8.3 lleva `~`: ahí hay que resolver para comparar.
			if strings.EqualFold(filepath.Base(raw), name) || strings.Contains(filepath.Base(raw), "~") {
				if image, imageErr := Canonicalize(raw); imageErr == nil && equalASCII(image, expected) {
					if exitErr := exitCodeOf(process, &code); exitErr != nil {
						windows.CloseHandle(process)
						return nil, fmt.Errorf("estado del proceso: %w", exitErr)
					}
					if code == stillActive {
						pids = append(pids, entry.ProcessID)
					}
				}
			}
		}
		windows.CloseHandle(process)
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil, fmt.Errorf("enumerar procesos: %w", err)
	}
	slices.Sort(pids)
	return pids, nil
}

// FirstRunning devuelve el primer PID vivo; 0 si no está abierto.
func FirstRunning(path string) (uint32, error) {
	pids, err := RunningAll(path)
	if err != nil || len(pids) == 0 {
		return 0, err
	}
	return pids[0], nil
}

// LMUOpen dice si LMU está abierto. Es lo que dispara «al abrir LMU»; para
// saber si hay un juego abierto, sea cual sea, está GameOpen.
func LMUOpen(document Document) (bool, error) {
	lmu, _, err := RunningGames(document)
	return lmu, err
}

// AnyGameOpen es la única respuesta a «¿hay un juego abierto?» para no
// descargar, instalar ni reiniciar encima de una sesión. Si no se puede mirar,
// dice que no, como hasta ahora.
func AnyGameOpen() bool {
	lmu, acc, err := RunningGames(DefaultDocument())
	return err == nil && (lmu || acc)
}

// RunningGames mira solo los nombres de imagen: un vistazo a la lista de
// procesos, sin abrir ninguno ni buscar la instalación. Con una ruta de LMU
// puesta a mano manda el nombre de ese ejecutable. El de ACC cuenta siempre,
// además del puesto a mano: quien elige el acc.exe de la raíz, que solo lo
// arranca, sigue teniendo el juego abierto, y ahí no se escribe nada suyo.
func RunningGames(document Document) (lmu, acc bool, err error) {
	image := func(id string) string {
		if app := document.app(id); app != nil && app.Executable != nil {
			return filepath.Base(*app.Executable)
		}
		return catalogApp(id).Executables[0]
	}
	lmuImage, accImage, accManual := image("lmu"), catalogApp("acc").Executables[0], image("acc")
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false, false, fmt.Errorf("enumerar procesos: %w", err)
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		running := windows.UTF16ToString(entry.ExeFile[:])
		lmu = lmu || strings.EqualFold(running, lmuImage)
		acc = acc || strings.EqualFold(running, accImage) || strings.EqualFold(running, accManual)
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return false, false, fmt.Errorf("enumerar procesos: %w", err)
	}
	return lmu, acc, nil
}

func openKey(root registry.Key, path string, view uint32) (registry.Key, bool, error) {
	key, err := registry.OpenKey(root, path, registry.READ|view)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("abrir registro Launcher: %w", err)
	}
	return key, true, nil
}

// text lee REG_SZ o REG_EXPAND_SZ expandido; ausente es "".
func text(key registry.Key, name string) (string, error) {
	value, kind, err := key.GetStringValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	if err == nil && kind == registry.EXPAND_SZ {
		value, err = registry.ExpandString(value)
	}
	if err != nil {
		return "", fmt.Errorf("leer valor Launcher: %w", err)
	}
	return value, nil
}

func dword(key registry.Key, name string) (uint64, error) {
	value, kind, err := key.GetIntegerValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		return 0, nil
	}
	if err == nil && kind != registry.DWORD {
		err = registry.ErrUnexpectedType
	}
	if err != nil {
		return 0, fmt.Errorf("leer DWORD Launcher: %w", err)
	}
	return value, nil
}

const uninstallKey = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`

func matchesCatalog(display string) bool {
	display = lowerASCII(display)
	return slices.ContainsFunc(Catalog, func(app CatalogApp) bool {
		return slices.ContainsFunc(app.Matchers, func(m string) bool { return strings.Contains(display, m) })
	})
}

func uninstallEntry(root registry.Key, name string, view uint32, sources *Sources) error {
	key, ok, err := openKey(root, uninstallKey+`\`+name, view)
	if !ok {
		return err
	}
	defer key.Close()
	for _, flag := range []string{"SystemComponent", "NoRemove"} {
		value, err := dword(key, flag)
		if err != nil || value == 1 {
			return err
		}
	}
	parent, err := text(key, "ParentKeyName")
	if err != nil || parent != "" {
		return err
	}
	release, err := text(key, "ReleaseType")
	if err != nil || slices.Contains([]string{"Update", "Hotfix", "SecurityUpdate", "ServicePack"}, release) {
		return err
	}
	display, err := text(key, "DisplayName")
	if err != nil || !matchesCatalog(display) {
		return err
	}
	location, err := text(key, "InstallLocation")
	if err != nil {
		return err
	}
	// Se registra como encontrada aunque no tenga ruta; no se inventa ejecutable.
	if !filepath.IsAbs(location) {
		location = ""
	}
	sources.Registry = append(sources.Registry, Located{display, location})
	return nil
}

func uninstall(root registry.Key, view uint32, sources *Sources) error {
	parent, ok, err := openKey(root, uninstallKey, view)
	if !ok {
		return err
	}
	defer parent.Close()
	const limit = 4096
	names, err := parent.ReadSubKeyNames(limit + 1)
	if len(names) <= limit && err != nil && !errors.Is(err, io.EOF) {
		sources.Warnings = append(sources.Warnings, fmt.Sprintf("enumerar registro: %v", err))
	}
	if len(names) > limit {
		names = names[:limit]
		sources.Warnings = append(sources.Warnings, "registro truncado a 4096 claves por vista")
	}
	for _, name := range names {
		if err := uninstallEntry(root, name, view, sources); err != nil {
			sources.Warnings = append(sources.Warnings, err.Error())
		}
	}
	return nil
}

func registrySources(sources *Sources) {
	for _, hive := range []struct {
		root registry.Key
		view uint32
	}{{registry.LOCAL_MACHINE, registry.WOW64_64KEY}, {registry.LOCAL_MACHINE, registry.WOW64_32KEY}, {registry.CURRENT_USER, 0}} {
		if err := uninstall(hive.root, hive.view, sources); err != nil {
			sources.Warnings = append(sources.Warnings, err.Error())
		}
	}
	steam, ok, err := openKey(registry.CURRENT_USER, `Software\Valve\Steam`, 0)
	if ok {
		defer steam.Close()
		var path string
		if path, err = text(steam, "SteamPath"); err == nil && filepath.IsAbs(path) {
			sources.SteamRoots = slices.Insert(sources.SteamRoots, 0, path)
		}
	}
	if err != nil {
		sources.Warnings = append(sources.Warnings, err.Error())
	}
}

// AccInstalled mira solo los manifiestos de Steam: es barato y sirve para no
// enseñar nada de ACC a quien no lo tiene.
func AccInstalled() bool {
	sources := Sources{}
	for _, template := range []string{`%PROGRAMFILES(X86)%\Steam`, `%PROGRAMFILES%\Steam`} {
		if path, ok := expand(template); ok {
			sources.SteamRoots = append(sources.SteamRoots, path)
		}
	}
	if steam, ok, _ := openKey(registry.CURRENT_USER, `Software\Valve\Steam`, 0); ok {
		defer steam.Close()
		if path, err := text(steam, "SteamPath"); err == nil && filepath.IsAbs(path) {
			sources.SteamRoots = append(sources.SteamRoots, path)
		}
	}
	return Scan(nil, sources).OnboardingAccInstalled
}
