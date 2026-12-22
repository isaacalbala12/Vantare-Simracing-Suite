package supervisor

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"vantare/core/internal/jsonx"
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
	SaveRequest           func(path string, data []byte) error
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
		return w.Apply(config.Installation)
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
		request := map[string]any{"launch-v1": map[string]string{"profile": config.Launch}}
		raw, err := jsonx.Marshal(request)
		if err != nil {
			return 1, err
		}
		path = documentPath(path, "resident-request.json")
		if w.SaveRequest != nil {
			err = w.SaveRequest(path, raw)
		} else {
			err = saveNewRequest(path, raw)
		}
		if err != nil {
			return 1, err
		}
	}
	logf("ya hay una instancia en marcha")
	return 0, nil
}

func saveNewRequest(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".resident-request-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(data)
	if err := errors.Join(writeErr, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	from, err := windows.UTF16PtrFromString(tmp.Name())
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH)
}

func documentPath(path, extension string) string {
	return strings.TrimSuffix(path, filepath.Ext(path)) + "." + extension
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

func randomID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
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
	nonce, err := randomID()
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
			return
		}
		workers = append(workers, host)
	}
	if config.Engineer != nil && w.EngineerAllowed != nil {
		allowed, err = w.EngineerAllowed(photo, config.Core.Path)
		if err != nil {
			return
		}
	}
	data, dataErr := dataRoot()
	var hubArgs []string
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
	services = []Service{
		{Name: "núcleo", Program: config.Core, Policy: CorePolicy(config.Restarts), Bootstrap: bootstrap},
		{Name: "overlays", Program: config.Overlays, Policy: ConsumerPolicy(config.Restarts)},
	}
	if w.DiagnosticsConfigured != nil && w.DiagnosticsConfigured() {
		services = append(services, Service{Name: "diagnóstico", Program: Program{filepath.Join(filepath.Dir(image), "vantare-services.exe"), []string{"--diagnostics"}}, Policy: ObserverPolicy()})
	}
	if config.Engineer != nil {
		services = append(services, Service{Name: "Engineer", Program: *config.Engineer, Policy: PermittedPolicy(config.Restarts)})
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
		services = append(services, Service{Name: "Hub", Program: Program{filepath.Join(filepath.Dir(config.Core.Path), "vantare-hub.exe"), hubArgs}, Policy: ConsumerPolicy(config.Restarts), BootToken: token})
		if w.StartFeed != nil {
			var feed Worker
			feed, err = w.StartFeed(config.Installation)
			if err != nil {
				return nil, workers, nil, err
			}
			workers = append(workers, feed)
		}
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
	var value map[string]any
	if json.Unmarshal(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}), &value) != nil {
		return true
	}
	general, _ := value["general"].(map[string]any)
	enabled, ok := general["grabacion"].(bool)
	return !ok || enabled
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
