package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"vantare/core/internal/jsonx"
)

// InstallEngine is the boundary to the Rust installer. It keeps installation
// validation, package inventory, rollback and Windows registration together.
type InstallEngine interface {
	OpenRoot(root string) (string, error)
	Active(root string) (Installed, error)
	RecoverLauncher(root string, active Installed) error
	DiscardStaleBootMarker(root string) (bool, error)
	Confirm(root string) error
	Rollback(root string, rejectVersion bool) (restored bool, err error)
	SyncRegistration(root string) error
	AdoptRecordings(root, generation string) error
	LogOnce(root, note string)
	Expand(archive, sha256, destination, channel string) (Installed, []uint64, error)
	RemoveOwnedTree(root, path string) error
	Update(root, archive string, offer Offer) error
}

type Installed struct {
	Generation, Data, Version, Channel string
	Engine                             uint32
}

type Installer struct {
	Engine InstallEngine
	Feed   Feed
}

func (i Installer) Wire(app *Wiring) {
	app.InstalledMode = func(args []string) (int, error) { return i.execute(*app, args) }
	app.Apply = i.apply
	app.StartFeed = i.startFeed
	app.AdoptRecordings = i.adopt
	app.RecordNote = i.Engine.LogOnce
}

func parseInstalled(args []string) (root string, background bool, err error) {
	if len(args) < 3 {
		return "", false, errors.New("Se requiere modo, -Root y ruta absoluta")
	}
	if args[1] != "-Root" || !filepath.IsAbs(args[2]) || len(args) > 4 || len(args) == 4 && args[3] != "--background" {
		return "", false, errors.New("Argumentos de instalación inválidos")
	}
	return args[2], len(args) == 4, nil
}

func (i Installer) active(root string) (Installed, string, error) {
	view, err := i.Engine.Active(root)
	if err != nil {
		return Installed{}, "", err
	}
	if view.Generation == "" {
		return Installed{}, "", errors.New("Falta instalación activa")
	}
	if view.Version == "" {
		return Installed{}, "", errors.New("Falta manifiesto activo")
	}
	if view.Engine != 2 {
		return Installed{}, "", errors.New("Motor anterior: ejecuta Reparar con el Setup nuevo")
	}
	if filepath.Base(view.Generation) != view.Generation || view.Generation == ".." || view.Generation == "." || strings.Contains(view.Generation, ":") {
		return Installed{}, "", errors.New("Generación inválida")
	}
	return view, filepath.Join(root, "generations", view.Generation), nil
}

func (i Installer) execute(app Wiring, args []string) (int, error) {
	root, background, err := parseInstalled(args)
	if err != nil {
		return 1, err
	}
	if args[0] == "--root" {
		return i.boot(root, "native-"+app.Channel, background)
	}
	active, generation, err := i.active(root)
	if err != nil {
		return 1, err
	}
	exe, err := os.Executable()
	if err != nil {
		return 1, err
	}
	image := filepath.Join(generation, "bin", "vantare.exe")
	actual, err := os.Stat(exe)
	if err != nil {
		return 1, err
	}
	expected, err := os.Stat(image)
	if err != nil {
		return 1, err
	}
	if !os.SameFile(actual, expected) {
		return 1, errors.New("La sesión no es la generación activa")
	}
	if os.Getenv("VANTARE_NATIVE_DATA_ROOT") != active.Data {
		return 1, errors.New("Raíz de datos de sesión incompatible")
	}
	args = []string{"--instancia", "native-" + app.Channel, "--launcher-file", filepath.Join(active.Data, "Vantare", "native", "launcher.json"), "--", "--live", "--", "--start-hidden"}
	config, err := Parse(args, filepath.Dir(image))
	if err != nil {
		return 1, err
	}
	config.Installation = root
	return app.Run(config)
}

func (i Installer) boot(requested, instance string, background bool) (int, error) {
	root, err := i.Engine.OpenRoot(requested)
	if err != nil {
		return 1, err
	}
	guard, err := exclusiveFile(filepath.Join(root, ".bootstrap.lock"))
	if err != nil {
		_ = Signal("launcher-open-hub", instance)
		return 0, nil
	}
	defer guard.Close()
	for range 3 {
		pending := filepath.Join(root, "staging", "pending.json")
		exists, err := pathExists(pending)
		if err != nil {
			return 1, err
		}
		if exists {
			if _, err := i.apply(root); err != nil {
				logf("actualización pendiente: %v", err)
				_, _ = removeOptional(pending)
			}
		}
		discarded, err := i.Engine.DiscardStaleBootMarker(root)
		if err != nil {
			return 1, err
		}
		if discarded {
			logf("se retiró un arranque pendiente de una generación ya revertida")
		}
		view, generation, err := i.active(root)
		if err == nil {
			err = i.Engine.RecoverLauncher(root, view)
		}
		if err != nil {
			_ = offerRepair()
			return 1, err
		}
		if err := cleanupLaunchers(root); err != nil {
			return 1, err
		}
		if _, err := removeOptional(filepath.Join(root, "hub-ready")); err != nil {
			return 1, err
		}
		token, err := randomID()
		if err != nil {
			return 1, err
		}
		pendingBoot, err := pathExists(filepath.Join(root, "boot-pending.json"))
		if err != nil {
			return 1, err
		}
		args := []string{"--session", "-Root", root}
		if background {
			args = append(args, "--background")
		}
		cmd := exec.Command(filepath.Join(generation, "bin", "vantare.exe"), args...)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		cmd.Env = append(os.Environ(),
			"VANTARE_BETA_ROOT="+root, "VANTARE_BOOT_TOKEN="+token,
			"VANTARE_NATIVE_DATA_ROOT="+filepath.Join(generation, "data"),
			"VANTARE_APPEARANCE_FILE="+filepath.Join(generation, "data", "hub", "appearance.json"))
		if background {
			cmd.Env = append(cmd.Env, "VANTARE_BACKGROUND_STARTUP=1")
		} else {
			cmd.Env = append(cmd.Env, "VANTARE_INTERACTIVE_STARTUP=1")
		}
		if err := cmd.Start(); err != nil {
			if !pendingBoot {
				return 1, err
			}
			logf("sesión nueva: %v", err)
			if err := i.recover(root, true); err != nil {
				return 1, err
			}
			continue
		}
		if pendingBoot {
			opened, err := ready(root, cmd.Process, token, time.Minute)
			if err != nil {
				logf("confirmar ventana: %v", err)
			}
			confirmErr := error(nil)
			if opened {
				confirmErr = i.Engine.Confirm(root)
				if confirmErr != nil {
					logf("confirmar generación: %v", confirmErr)
				}
			}
			if !opened || confirmErr != nil {
				handle, err := processHandle(cmd.Process)
				if err != nil {
					cmd.Process.Kill()
					cmd.Wait()
					return 1, err
				}
				dead, err := signaled(handle)
				if err != nil {
					cmd.Process.Kill()
					cmd.Wait()
					return 1, err
				}
				_ = Signal("launcher-stop", instance)
				if status, err := windows.WaitForSingleObject(handle, 15000); err != nil || status != windows.WAIT_OBJECT_0 {
					_ = cmd.Process.Kill()
				}
				_ = cmd.Wait()
				if err := i.recover(root, !opened && dead); err != nil {
					return 1, err
				}
				continue
			}
		}
		i.registration(root)
		err = cmd.Wait()
		if err == nil {
			return 0, nil
		}
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return 1, err
		}
		if exit.ExitCode() != 10 {
			return 1, nil
		}
	}
	return 1, errors.New("Demasiados reinicios consecutivos; ejecuta Reparar")
}

func pathExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

func ready(root string, child *os.Process, token string, limit time.Duration) (bool, error) {
	handle, err := processHandle(child)
	if err != nil {
		return false, err
	}
	deadline := time.Now().Add(limit)
	for {
		dead, err := signaled(handle)
		if dead || err != nil {
			return false, err
		}
		raw, err := readLimited(filepath.Join(root, "hub-ready"), 32)
		if err == nil && string(raw) == token {
			return true, nil
		}
		if !time.Now().Before(deadline) {
			return false, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func cleanupLaunchers(root string) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		old, oldPrefix := strings.CutPrefix(name, "Vantare-")
		old, oldSuffix := strings.CutSuffix(old, ".old")
		temporary, tmpPrefix := strings.CutPrefix(name, "launcher-")
		temporary, tmpSuffix := strings.CutSuffix(temporary, ".tmp")
		if name == "Vantare.exe.old" || oldPrefix && oldSuffix && lowerHex(strings.ToLower(old), 32) || tmpPrefix && tmpSuffix && lowerHex(strings.ToLower(temporary), 32) {
			_, _ = removeOptional(filepath.Join(root, name))
		}
	}
	return nil
}

func (i Installer) recover(root string, reject bool) error {
	restored, err := i.Engine.Rollback(root, reject)
	if err != nil {
		_ = offerRepair()
		return err
	}
	if !restored {
		_ = offerRepair()
		return errors.New("Falló el arranque; ejecuta Reparar")
	}
	i.registration(root)
	return nil
}

func (i Installer) registration(root string) {
	status := filepath.Join(root, "registration-status.json")
	if err := i.Engine.SyncRegistration(root); err != nil {
		logf("registro: %v", err)
		if err := publishJSON(status, map[string]any{"schema": 1, "state": "warning", "message": err.Error()}); err != nil {
			logf("no se pudo registrar el aviso de Windows")
		}
	} else {
		_, _ = removeOptional(status)
	}
}

func publishJSON(path string, value any) error {
	path, err := checkedPath(path)
	if err != nil {
		return err
	}
	raw, err := jsonx.Marshal(value)
	if err != nil {
		return err
	}
	return replaceFile(path, raw)
}

func (i Installer) apply(root string) (int, error) {
	pending, err := checkedPath(filepath.Join(root, "staging", "pending.json"))
	if err != nil {
		return 1, err
	}
	raw, err := readLimited(pending, manifestLimit)
	if err != nil {
		return 1, err
	}
	offer, err := i.Feed.Verify(raw)
	if err != nil {
		return 1, err
	}
	view, _, err := i.active(root)
	if err != nil {
		return 1, err
	}
	booting, err := pathExists(filepath.Join(root, "boot-pending.json"))
	if err != nil {
		return 1, err
	}
	current, err := ParseVersion(view.Version)
	if err != nil {
		return 1, err
	}
	proposed, err := ParseVersion(offer.Version)
	if err != nil {
		return 1, err
	}
	if booting || compareVersions(proposed, current) <= 0 {
		_, err := removeOptional(pending)
		return 0, err
	}
	archive := filepath.Join(root, "staging", offer.SHA256+".zip")
	if err := offer.VerifyArchiveLength(archive); err != nil {
		return 1, err
	}
	digest, err := fileDigest(archive)
	if err != nil {
		return 1, err
	}
	if digest != offer.SHA256 {
		return 1, errors.New("SHA del paquete incorrecto")
	}
	if err := i.Engine.Update(root, archive, offer); err != nil {
		return 1, err
	}
	_, err = removeOptional(pending)
	return 10, err
}

func compareVersions(a, b Version) int {
	for n := range a {
		if a[n] != b[n] {
			return int(a[n]) - int(b[n])
		}
	}
	return 0
}

type operationBusy struct{ error }

func (i Installer) stage(ctx context.Context, root string) error {
	view, _, err := i.active(root)
	if err != nil {
		return err
	}
	if view.Channel != "beta" {
		return errors.New("Feed requiere canal beta")
	}
	staging, err := checkedPath(filepath.Join(root, "staging"))
	if err != nil {
		return err
	}
	pending := filepath.Join(staging, "pending.json")
	for _, path := range []string{pending, filepath.Join(root, "boot-pending.json")} {
		exists, err := pathExists(path)
		if err != nil || exists {
			return err
		}
	}
	status, err := checkedPath(filepath.Join(root, "update-status.json"))
	if err != nil {
		return err
	}
	var old struct {
		Rejected *string `json:"rejectedVersion"`
	}
	if raw, err := readLimited(status, manifestLimit); err == nil {
		if err := json.Unmarshal(raw, &old); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	rejected := ""
	if old.Rejected != nil {
		rejected = *old.Rejected
	}
	found, err := i.Feed.Check(ctx, view.Version, staging, rejected)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return nil
	}
	lock, err := exclusiveFile(filepath.Join(root, ".operation.lock"))
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return operationBusy{err}
	}
	if err != nil {
		return err
	}
	defer lock.Close()
	fresh, err := i.Engine.Active(root)
	if err != nil {
		return err
	}
	if fresh.Generation != view.Generation {
		return errors.New("La generación cambió durante la consulta")
	}
	if found == nil {
		if old.Rejected == nil {
			return publishJSON(status, map[string]any{"schema": 1, "state": "current", "message": "Estás al día", "version": view.Version})
		}
		return nil
	}
	id, err := randomID()
	if err != nil {
		return err
	}
	check := filepath.Join(staging, "check-"+id)
	archive := filepath.Join(staging, found.Offer.SHA256+".zip")
	valid, files, err := i.Engine.Expand(archive, found.Offer.SHA256, check, "beta")
	if err == nil {
		err = found.Offer.VerifyExpanded(check, files)
	}
	_ = i.Engine.RemoveOwnedTree(root, check)
	if err != nil {
		return err
	}
	if valid.Version != found.Offer.Version || valid.Engine != 2 {
		return errors.New("Paquete del feed incompatible")
	}
	if err := replaceFile(pending, found.Signed); err != nil {
		return err
	}
	return publishJSON(status, map[string]any{
		"schema": 1, "state": "ready", "message": "Actualización lista; se aplicará al reiniciar",
		"version": found.Offer.Version, "notes": found.Offer.Notes, "rejectedVersion": old.Rejected,
	})
}

type feedWorker struct {
	cancel context.CancelFunc
	done   <-chan struct{}
}

func (f feedWorker) RequestShutdown() { f.cancel() }
func (f feedWorker) ForceOnExit()     { f.cancel() }
func (f feedWorker) PollShutdown() (bool, error) {
	select {
	case <-f.done:
		return true, nil
	default:
		return false, nil
	}
}

func (i Installer) startFeed(root string) (Worker, error) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		followFeed(ctx, func() error { return i.stage(ctx, root) })
	}()
	return feedWorker{cancel, done}, nil
}

func followFeed(ctx context.Context, check func() error) {
	retries := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute}
	for ctx.Err() == nil {
		pause := 6 * time.Hour
		err := check()
		if err != nil {
			logf("feed beta: %v", err)
		}
		var busy operationBusy
		if len(retries) > 0 && errors.As(err, &busy) {
			pause, retries = retries[0], retries[1:]
		} else {
			retries = nil
		}
		timer := time.NewTimer(pause)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (i Installer) adopt(root string) {
	data := os.Getenv("VANTARE_NATIVE_DATA_ROOT")
	if data == "" {
		return
	}
	own := filepath.Join(data, "hub", "recordings")
	dir, err := os.Open(own)
	if os.IsNotExist(err) {
		return
	}
	if err == nil {
		empty := true
		for {
			names, err := dir.Readdirnames(16)
			for _, name := range names {
				if name != "recording-status.json" {
					empty = false
				}
			}
			if err != nil && !errors.Is(err, io.EOF) {
				empty = false
			}
			if !empty || err != nil {
				break
			}
		}
		dir.Close()
		if empty {
			return
		}
	}
	for attempts := 0; attempts <= 40; attempts++ {
		active, _, err := i.active(root)
		if err == nil {
			err = i.Engine.AdoptRecordings(root, active.Generation)
		}
		if err == nil {
			return
		}
		if attempts < 40 && errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		note := fmt.Sprintf("Grabaciones: no se han traído al arrancar; se reintenta en el próximo arranque. Motivo: %v", err)
		i.Engine.LogOnce(root, note)
		logf("%s", note)
		return
	}
}
