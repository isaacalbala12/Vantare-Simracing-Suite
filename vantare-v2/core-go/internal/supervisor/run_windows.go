package supervisor

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"golang.org/x/sys/windows"

	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/jsonx"
	shared "vantare/core/internal/services"
	"vantare/core/internal/updates"
)

type HostOptions struct {
	Photo, Binary, Hub, Core, RightsPipe, Nonce string
}

type Wiring struct {
	Version, Channel      string
	StartHost             func(HostOptions) (Worker, error)
	StartResident         func(path string, profile *string, startup bool, pipe, image string) (Worker, error)
	EngineerAllowed       func(photo, image string) (func() bool, error)
	InstalledMode         func(args []string) (int, error)
	StartFeed             func(root string) (Worker, error)
	Apply                 func(root string) (int, error)
	AdoptRecordings       func(root string)
	RecordNote            func(root, note string)
	DiagnosticsConfigured func() bool
	AppStarted            func(version, channel string)
}

func (w Wiring) Execute(args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "--version":
			fmt.Printf("Vantare Native %s (%s)\n", w.Version, w.Channel)
			return 0
		case "--root", "--session":
			if w.InstalledMode == nil {
				logf("motor de instalación no disponible")
				return 1
			}
			defer updates.FlushLog() // también lo que diga result
			return result(w.InstalledMode(args))
		case "--open-hub":
			if len(args) == 1 {
				return result(0, Signal("launcher-open-hub", "native-"+w.Channel))
			}
		}
	}
	exe, err := os.Executable()
	bin := ""
	if err == nil {
		bin = filepath.Dir(exe)
	}
	conf, err := Parse(args, bin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vantare: %v\n%s\n", err, Usage)
		return 2
	}
	if conf.StopOnly {
		return result(0, Signal("launcher-stop", conf.Instance))
	}
	return result(w.Run(conf))
}

func result(code int, err error) int {
	if err != nil {
		logf("%v", err)
		return 1
	}
	return code
}

func (w Wiring) Run(config Config) (int, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	name := ObjectName("launcher", config.Instance)
	previous, err := closingSignaled(config.Instance)
	if err != nil {
		return 1, err
	}
	instance, err := acquireInstance(name, 0)
	if err != nil {
		return 1, err
	}
	if instance == 0 {
		var tooSlow bool
		instance, tooSlow, err = awaitPrevious(previous, func(limit time.Duration) (windows.Handle, error) {
			return acquireInstance(name, limit)
		})
		if err != nil {
			return 1, err
		}
		if tooSlow {
			logf("la instancia anterior no terminó de cerrarse a tiempo")
			return 1, previousStillClosing()
		}
	}
	if instance == 0 {
		return w.notifyExisting(config)
	}
	defer windows.CloseHandle(instance)
	defer windows.ReleaseMutex(instance)
	stop, err := createEvent(ObjectName("launcher-stop", config.Instance), true)
	if err != nil {
		return 1, err
	}
	defer windows.CloseHandle(stop)
	detachConsole, err := withConsoleStop(stop)
	if err != nil {
		return 1, err
	}
	defer detachConsole()
	closing, err := createEvent(ObjectName("launcher-closing", config.Instance), true)
	if err != nil {
		return 1, err
	}
	defer windows.CloseHandle(closing)
	var hub windows.Handle
	if config.Installation != "" {
		hub, err = createEvent(ObjectName("launcher-open-hub", config.Instance), false)
		if err != nil {
			return 1, err
		}
		defer windows.CloseHandle(hub)
		lock, err := exclusiveFile(filepath.Join(config.Installation, "beta-session.lock"))
		if err != nil {
			return 1, err
		}
		defer lock.Close()
		// Una petición de reinicio que dejó una sesión anterior (cierre forzado,
		// apagón) no vale para esta.
		if _, err := removeOptional(filepath.Join(config.Installation, "restart-request")); err != nil {
			logf("retirar una petición de reinicio anterior: %v", err)
		}
	}
	if err := adoptSelfInJob(); err != nil {
		return 1, err
	}
	services, workers, allowed, setupErr := w.setup(config)
	code, err := supervise(services, workers, stop, closing, hub, config.Grace, allowed, setupErr)
	if err != nil || code != 0 || config.Installation == "" {
		return code, err
	}
	pending := filepath.Join(config.Installation, "staging", "pending.json")
	if _, err := os.Stat(pending); err == nil {
		if w.Apply == nil {
			return 1, errors.New("motor de actualización no disponible")
		}
		code, err := w.Apply(config.Installation)
		if err != nil {
			// No se ha cambiado nada. Como cuando entra, Vantare vuelve a abrirse:
			// el lanzador lo reintenta una vez y, si no puede, abre la que hay.
			logf("aplicar la actualización: %v", err)
			return 10, nil
		}
		return code, nil
	} else if !os.IsNotExist(err) {
		return 1, err
	}
	restart, err := removeOptional(filepath.Join(config.Installation, "restart-request"))
	if restart {
		return 10, err
	}
	return 0, err
}

func (w Wiring) notifyExisting(config Config) (int, error) {
	if config.Installation != "" {
		_ = Signal("launcher-open-hub", config.Instance)
		return 0, nil
	}
	if config.HasLaunch {
		path, err := launcherPath(config)
		if err != nil {
			return 1, err
		}
		raw, err := jsonx.Marshal(ipc.LauncherRequest{Launch: &ipc.LauncherRequestLaunch{Profile: config.Launch}})
		if err != nil {
			return 1, err
		}
		// Observed(nil): a request already waiting is never overwritten.
		if err := files.Save(ipc.LauncherRequestPath(path), raw, files.Observed(nil), files.DefaultOptions()); err != nil {
			return 1, err
		}
	}
	logf("ya hay una instancia en marcha")
	return 0, nil
}

func launcherPath(config Config) (string, error) {
	path := config.LauncherFile
	if !config.HasLauncherFile {
		data, err := dataRoot()
		if err != nil {
			return "", err
		}
		path = filepath.Join(data, "Vantare", "native", "launcher.json")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if len(filepath.VolumeName(path)) != 2 {
		return "", errors.New("Launcher requiere archivo local")
	}
	return path, nil
}

func dataRoot() (string, error) {
	path := os.Getenv("VANTARE_NATIVE_DATA_ROOT")
	if path == "" {
		path = os.Getenv("LOCALAPPDATA")
	}
	if path == "" {
		return "", errors.New("directorio base de datos no definido")
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("la raíz de datos debe ser absoluta")
	}
	return path, nil
}

func (w Wiring) setup(config Config) (services []Service, workers []Worker, allowed func() bool, err error) {
	photo, found := argValue(config.Core.Args, "--pipe")
	if !found {
		photo, err = defaultPhoto()
		if err != nil {
			return
		}
		if config.Instance != "" {
			photo += "-" + config.Instance
		}
		config.Core.Args = append(config.Core.Args, "--pipe", photo)
	}
	rights := photo + "-rights"
	if config.Instance == "" || config.HasLauncherFile {
		var path string
		path, err = launcherPath(config)
		if err != nil {
			return
		}
		if w.StartResident != nil {
			var profile *string
			if config.HasLaunch {
				profile = &config.Launch
			}
			var resident Worker
			resident, err = w.StartResident(path, profile, config.Instance == "", rights, config.Core.Path)
			if err != nil {
				return
			}
			workers = append(workers, resident)
		}
	}
	if w.AppStarted != nil {
		w.AppStarted(w.Version, w.Channel)
	}
	config.Core.Args = append(config.Core.Args, "--managed-rights")
	if config.Engineer != nil && !slices.Contains(config.Engineer.Args, "--pipe-name") {
		config.Engineer.Args = append(config.Engineer.Args, "--pipe-name", photo)
	}
	if !slices.Contains(config.Overlays.Args, "--fuente") {
		config.Overlays.Args = append(config.Overlays.Args, "--fuente", "pipe:"+photo)
	}
	if !slices.Contains(config.Overlays.Args, "--control-stdin") {
		config.Overlays.Args = append(config.Overlays.Args, "--control-stdin")
	}
	// El núcleo exige los 32 bytes en hexadecimal (random_id de Rust).
	nonce, err := shared.RandomID()
	if err != nil {
		return nil, workers, nil, errors.New("bootstrap no disponible")
	}
	image, err := os.Executable()
	if err != nil {
		return
	}
	if w.StartHost != nil {
		var host Worker
		host, err = w.StartHost(HostOptions{
			Photo: photo, Binary: filepath.Join(filepath.Dir(image), "vantare-services.exe"), Hub: filepath.Join(filepath.Dir(image), "vantare-hub.exe"),
			Core: config.Core.Path, RightsPipe: rights, Nonce: nonce,
		})
		if err != nil {
			logf("servicios no disponibles; se sigue sin ellos: %v", err)
			err = nil
		} else {
			workers = append(workers, host)
		}
	}
	data, dataErr := dataRoot()
	var engineerWanted func() bool // nil fuera del producto instalado: manda --engineer
	if config.Installation != "" && dataErr == nil {
		native := filepath.Join(data, "Vantare", "native")
		settings := filepath.Join(native, "engineer.json")
		engineerWanted = engineerSwitch(ipc.EngineerSettings2Path(settings))
		if config.Engineer == nil {
			config.Engineer = &Program{filepath.Join(filepath.Dir(config.Core.Path), "vantare-engineer.exe"), []string{"--pipe",
				"--cursor", filepath.Join(native, "engineer-cursor.json"), "--settings", settings,
				"--pipe-name", photo, "--core-image", config.Core.Path}}
		}
	}
	if config.Engineer != nil && w.EngineerAllowed != nil {
		allowed, err = w.EngineerAllowed(photo, config.Core.Path)
		if err != nil {
			logf("Engineer no disponible; se sigue sin él: %v", err)
			allowed, err = nil, nil
		}
	}
	motor := config.Motor != "" && config.Motor != "ninguno"
	var hubArgs, hubEnv []string
	if !motor {
		// El Hub lo dice en «Publicar en OBS»: sin motor no hay ventana.
		hubEnv = []string{"VANTARE_SIN_MOTOR=1"}
	}
	if config.Installation != "" && dataErr == nil {
		config.Core.Args, hubArgs = w.installedRecording(config.Installation, data, photo, config.Core.Args)
	} else if dataErr == nil {
		hub := filepath.Join(data, "VantareNative", "hub")
		config.Core.Args = recordingArgs(config.Core.Args, hub, filepath.Join(hub, "recordings"))
	} else if !explicitRecording(config.Core.Args) {
		logf("grabación desactivada: raíz de datos no disponible (%v)", dataErr)
	}
	payload, err := jsonx.Marshal(struct {
		Nonce string `json:"nonce"`
	}{nonce})
	if err != nil {
		return
	}
	bootstrap := binary.LittleEndian.AppendUint32(nil, uint32(len(payload)))
	bootstrap = append(bootstrap, payload...)
	consumer := func(p Policy) Policy {
		p.TrialRoot = config.Installation
		return p
	}
	services = []Service{
		{Name: "núcleo", Program: config.Core, Policy: CorePolicy(config.Restarts), Bootstrap: bootstrap},
		{Name: "overlays", Program: config.Overlays, Policy: consumer(ConsumerPolicy(config.Restarts))},
	}
	if w.DiagnosticsConfigured != nil && w.DiagnosticsConfigured() {
		services = append(services, Service{Name: "diagnóstico", Program: Program{filepath.Join(filepath.Dir(image), "vantare-services.exe"), []string{"--diagnostics"}}, Policy: ObserverPolicy()})
	}
	if config.Engineer != nil {
		services = append(services, Service{Name: "Engineer", Program: *config.Engineer, Policy: PermittedPolicy(min(config.Restarts, engineerRestarts)), Wanted: engineerWanted})
	}
	if config.Installation != "" {
		if hubArgs == nil {
			return nil, workers, nil, errors.New("raíz de datos de la sesión no disponible")
		}
		token, ok := os.LookupEnv("VANTARE_BOOT_TOKEN")
		if !ok {
			return nil, workers, nil, errors.New("Falta token de arranque")
		}
		if !lowerHex(token, 32) {
			return nil, workers, nil, errors.New("Token de arranque inválido")
		}
		services = append(services, Service{Name: "Hub", Program: Program{filepath.Join(filepath.Dir(config.Core.Path), "vantare-hub.exe"), hubArgs}, Policy: consumer(HubPolicy(config.Restarts)), BootToken: token, ReadyRoot: config.Installation, Env: hubEnv})
		if w.StartFeed != nil {
			var feed Worker
			feed, err = w.StartFeed(config.Installation)
			if err != nil {
				return nil, workers, nil, err
			}
			workers = append(workers, feed)
		}
	}
	if motor {
		program := filepath.Join(filepath.Dir(config.Core.Path), "vantare-motor-overlays.exe")
		args := []string{"--fuente", "pipe:" + photo, "--control-stdin", "--nucleo", config.Core.Path, "--producto"}
		obs := append(slices.Clone(args), "--obs")
		if config.Motor != "todos" {
			args = append(args, "--widgets", config.Motor)
		}
		services = append(services, Service{Name: "Motor", Program: Program{program, args}, Policy: OptionalPolicy(2)})
		// La ventana de OBS: el mismo programa, con todos los widgets y aparte,
		// solo mientras su ajuste esté encendido.
		if dataErr == nil {
			hub := filepath.Join(data, "VantareNative", "hub")
			if config.Installation != "" {
				hub = filepath.Join(data, "hub")
			}
			services = append(services, Service{Name: "OBS", Program: Program{program, obs}, Policy: OptionalPolicy(2), Wanted: obsWanted(hub)})
		}
	}
	if motor && config.Relative == "nuevo" {
		// Solo uno puede quitarle widgets a los overlays.
		logf("--relative nuevo no se usa: los widgets los pinta el motor")
	} else if config.Relative == "nuevo" {
		services = append(services, Service{Name: "Relative", Program: Program{filepath.Join(filepath.Dir(config.Core.Path), "vantare-relativo.exe"),
			[]string{"--fuente", "pipe:" + photo, "--control-stdin", "--nucleo", config.Core.Path, "--producto"}}, Policy: OptionalPolicy(2)})
	}
	return
}

func explicitRecording(args []string) bool {
	return slices.Contains(args, "--series-dir") || slices.Contains(args, "--replay")
}
func recordingArgs(args []string, hub, folder string) []string {
	if !explicitRecording(args) && recordingEnabled(hub) {
		return append(args, "--series-dir", folder)
	}
	return args
}
func recordingEnabled(hub string) bool {
	var raw []byte
	var err error
	for attempt := 0; attempt < 4; attempt++ {
		raw, err = readLimited(filepath.Join(hub, "hub-settings.json"), 32*1024)
		if os.IsNotExist(err) {
			return true
		}
		if err == nil {
			break
		}
		if attempt < 3 {
			time.Sleep(20 * time.Millisecond)
		}
	}
	if err != nil {
		return true
	}
	enabled, ok := generalSetting(raw, "grabacion")
	return !ok || enabled
}

// generalSetting lee un interruptor de «general» en los ajustes del Hub.
func generalSetting(raw []byte, key string) (bool, bool) {
	var value map[string]any
	if json.Unmarshal(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}), &value) != nil {
		return false, false
	}
	general, _ := value["general"].(map[string]any)
	enabled, ok := general[key].(bool)
	return enabled, ok
}

// obsWanted sigue «Publicar en OBS» en marcha. Sin el campo, apagado.
func obsWanted(hub string) func() bool {
	return switchIn(filepath.Join(hub, "hub-settings.json"), 32*1024, func(raw []byte, _ bool) bool {
		wanted, _ := generalSetting(raw, "obs")
		return wanted
	})
}

// engineerRestarts: los del Ingeniero antes de dejarlo parado.
const engineerRestarts = 3

// engineerSwitch sigue engineer-2.json. Solo un documento válido lo enciende; uno
// roto deja lo que hubiera. Si sube «restart», dice que no una vez: el proceso se
// para, o deja de estar rendido, y empieza de cero.
func engineerSwitch(path string) func() bool {
	var restart uint64
	again := false
	read := switchIn(path, 64*1024, func(raw []byte, wanted bool) bool {
		var settings ipc.EngineerSettings2
		if json.Unmarshal(raw, &settings) != nil || settings.Validate() != nil {
			return wanted
		}
		again = wanted && settings.Restart != restart
		restart = settings.Restart
		return settings.Enabled
	})
	return func() bool {
		wanted := read() && !again
		again = false
		return wanted
	}
}

// switchIn sigue en marcha un interruptor guardado en path: mira la fecha del
// archivo y solo lo lee, con lo que valía antes, si ha cambiado. Sin él, apagado.
func switchIn(path string, limit int64, value func(raw []byte, before bool) bool) func() bool {
	var changed time.Time
	var size int64
	var wanted bool
	return func() bool {
		info, err := os.Stat(path)
		if err != nil {
			// Un fallo pasajero no apaga lo que está en marcha.
			if os.IsNotExist(err) {
				changed, wanted = time.Time{}, false
			}
			return wanted
		}
		if info.ModTime().Equal(changed) && info.Size() == size {
			return wanted
		}
		raw, err := readLimited(path, limit)
		if err != nil {
			return wanted
		}
		changed, size = info.ModTime(), info.Size()
		wanted = value(raw, wanted)
		return wanted
	}
}

func (w Wiring) installedRecording(root, data, photo string, core []string) ([]string, []string) {
	hub := filepath.Join(data, "hub")
	folder := filepath.Join(root, "recordings")
	host := []string{
		"--control-stdin", "--pipe", photo, "--data-dir", hub,
		"--layout", filepath.Join(data, "Vantare", "native", "layout.json"),
		"--engineer-settings", filepath.Join(data, "Vantare", "native", "engineer.json"),
		"--launcher-file", filepath.Join(data, "Vantare", "native", "launcher.json"),
		"--recordings-dir", folder,
	}
	attrs, err := fileAttributes(folder)
	if err == nil && (attrs&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0) {
		const note = "Grabaciones: desactivadas. «recordings» es un enlace, una unión o un archivo y Vantare no la usa; para volver a grabar, déjala como una carpeta normal."
		if w.RecordNote != nil {
			w.RecordNote(root, note)
		}
		logf("%s", note)
		return core, host
	}
	if w.AdoptRecordings != nil {
		w.AdoptRecordings(root)
	}
	return recordingArgs(core, hub, folder), host
}
