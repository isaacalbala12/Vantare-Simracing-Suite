package updates

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"

	"vantare/core/internal/guard"
)

// Stage consulta el feed y, si hay una versión nueva válida, la deja lista en
// staging/pending.json. La activa no se toca.
func (i *Installer) Stage(ctx context.Context, root string) error {
	_, err := i.stage(ctx, root, false)
	return err
}

// stage devuelve held cuando hay una versión nueva que espera a que se cierre
// LMU. force la baja aunque esté abierto: lo ha pedido la persona.
func (i *Installer) stage(ctx context.Context, root string, force bool) (held bool, err error) {
	view, _, err := i.active(root)
	if err != nil {
		return false, err
	}
	if view.Channel != "beta" {
		return false, errors.New("Feed requiere canal beta")
	}
	staging, err := CheckedPath(filepath.Join(root, "staging"))
	if err != nil {
		return false, err
	}
	pending := filepath.Join(staging, "pending.json")
	progress := progressFile(filepath.Join(root, "update-progress.json"))
	for _, path := range []string{pending, filepath.Join(root, "boot-pending.json")} {
		if exists, err := pathExists(path); err != nil || exists {
			// Ya hay una preparada: quien haya pedido buscar recibe respuesta.
			if exists {
				progress.write("ready", nil)
			}
			return false, err
		}
	}
	status := filepath.Join(root, "update-status.json")
	rejected, err := rejectedVersion(status)
	if err != nil {
		return false, err
	}
	skip := failedVersions(root)
	if rejected != nil {
		skip = append(skip, *rejected)
	}
	progress.write("searching", nil)
	defer func() {
		if err != nil {
			progress.write("failed", nil)
		}
	}()
	feed := i.Feed
	feed.before = func(offer Offer) bool {
		if !force && i.gameOpen() {
			return false
		}
		progress.write("downloading", &offer)
		return true
	}
	found, err := feed.Check(ctx, view.Version, staging, skip...)
	if err != nil {
		return false, err
	}
	if found != nil && found.Held {
		progress.write("available", &found.Offer)
		return true, nil
	}
	if ctx.Err() != nil {
		return false, nil
	}
	lock, err := ExclusiveFile(filepath.Join(root, ".operation.lock"))
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return false, errors.Join(ErrBusy, err)
	}
	if err != nil {
		return false, err
	}
	defer lock.Close()
	fresh, err := i.Engine.Active(root)
	if err != nil {
		return false, err
	}
	if fresh.Generation != view.Generation {
		return false, errors.New("La generación cambió durante la consulta")
	}
	if found == nil {
		progress.write("current", nil)
		if rejected != nil {
			return false, nil
		}
		return false, publishJSON(status, map[string]any{
			"schema": 1, "state": "current", "message": "Estás al día",
			"version": view.Version, "notes": "", "rejectedVersion": nil,
		})
	}
	if err := i.validatePackage(root, staging, found.Offer); err != nil {
		return false, err
	}
	if err := replaceFile(pending, found.Signed); err != nil {
		return false, err
	}
	if err := publishJSON(status, map[string]any{
		"schema": 1, "state": "ready", "message": "Actualización lista; se aplicará al reiniciar",
		"version": found.Offer.Version, "notes": found.Offer.Notes, "rejectedVersion": rejected,
	}); err != nil {
		return false, err
	}
	progress.write("ready", &found.Offer)
	return false, nil
}

// validatePackage extrae el ZIP a una carpeta desechable y comprueba su
// inventario contra la oferta firmada.
func (i *Installer) validatePackage(root, staging string, offer Offer) error {
	check := filepath.Join(staging, "check-"+randomID())
	manifest, files, err := i.Engine.Expand(root, filepath.Join(staging, offer.SHA256+".zip"), offer.SHA256, check, "beta")
	if err == nil {
		err = offer.verifyExpanded(check, files)
	}
	if removeErr := i.Engine.RemoveOwnedTree(root, check); removeErr != nil {
		logf("limpieza del paquete comprobado: %v", removeErr)
	}
	if err != nil {
		return err
	}
	if manifest.Version != offer.Version || manifest.Engine != 2 {
		return errors.New("Paquete del feed incompatible")
	}
	return nil
}

// failedVersions son las que install.json recuerda que no llegaron a abrir. Sin
// documento no hay más que la de update-status.json.
func failedVersions(root string) (failed []string) {
	var document struct {
		Generations map[string]struct{ Version, Status string }
	}
	raw, err := ReadLimited(filepath.Join(root, "install.json"), documentLimit)
	if err != nil || json.Unmarshal(raw, &document) != nil {
		return nil
	}
	for _, generation := range document.Generations {
		if generation.Status == "failed" {
			failed = append(failed, generation.Version)
		}
	}
	return failed
}

func rejectedVersion(status string) (*string, error) {
	if exists, err := pathExists(status); err != nil || !exists {
		return nil, err
	}
	if _, err := CheckedPath(status); err != nil {
		return nil, err
	}
	raw, err := ReadLimited(status, documentLimit)
	if err != nil {
		return nil, err
	}
	var document any
	if err := json.Unmarshal(bytes.TrimPrefix(raw, []byte("\xEF\xBB\xBF")), &document); err != nil {
		return nil, err
	}
	object, _ := document.(map[string]any)
	if version, ok := object["rejectedVersion"].(string); ok {
		return &version, nil
	}
	return nil, nil
}

// Apply instala la oferta pendiente. Devuelve 10 cuando hay que reiniciar con la
// generación nueva; cualquier rechazo deja la versión que había.
func (i *Installer) Apply(root string) (int, error) {
	pending := filepath.Join(root, "staging", "pending.json")
	// Instalar corta la sesión y compite con el juego: queda para más tarde.
	if i.gameOpen() {
		return 0, nil
	}
	raw, err := ReadLimited(pending, documentLimit)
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
	if booting || !proposed.newer(current) {
		if err := os.Remove(pending); err != nil {
			return 1, err
		}
		return 0, nil
	}
	archive := filepath.Join(root, "staging", offer.SHA256+".zip")
	if err := offer.verifyArchiveLength(archive); err != nil {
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
	if err := os.Remove(pending); err != nil {
		return 1, err
	}
	return 10, nil
}

// FeedWorker es el hilo del feed de una sesión; cumple supervisor.Worker.
type FeedWorker struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func (f *FeedWorker) RequestShutdown() { f.cancel() }
func (f *FeedWorker) ForceOnExit()     { f.cancel() }
func (f *FeedWorker) PollShutdown() (bool, error) {
	select {
	case <-f.done:
		return true, nil
	default:
		return false, nil
	}
}

// StartFeed consulta el feed en segundo plano hasta que se pide el cierre.
func (i *Installer) StartFeed(root string) *FeedWorker {
	ctx, cancel := context.WithCancel(context.Background())
	worker := &FeedWorker{cancel, make(chan struct{})}
	guard.Go("feed de actualizaciones", func() {
		defer close(worker.done)
		request := filepath.Join(root, "update-request.json")
		var force, held bool
		followFeed(ctx, func() (err error) {
			held, err = i.stage(ctx, root, force)
			return err
		}, func(ctx context.Context, pause time.Duration) {
			force = false
			for waited := time.Duration(0); waited < pause && ctx.Err() == nil; waited += requestPeriod {
				sleep(ctx, requestPeriod)
				if action := takeRequest(request); action != "" {
					force = action == "download"
					return
				}
				if held && waited%gamePeriod == 0 && !i.gameOpen() {
					return
				}
			}
		})
	})
	return worker
}

// Cada cuánto se mira si la pantalla ha pedido algo, y si LMU sigue abierto.
const (
	requestPeriod = time.Second
	gamePeriod    = 15 * time.Second
)

// takeRequest consume lo que pide la pantalla: "search", "download" o nada.
func takeRequest(path string) string {
	raw, err := ReadLimited(path, documentLimit)
	if err != nil {
		return ""
	}
	if err := os.Remove(path); err != nil {
		return ""
	}
	var request struct{ Action string }
	if json.Unmarshal(raw, &request) != nil ||
		(request.Action != "search" && request.Action != "download") {
		return ""
	}
	return request.Action
}

// progressFile es lo que la pantalla lee mientras se busca y se baja. No lo lee
// el instalador: si no se puede escribir, la actualización sigue.
type progressFile string

func (p progressFile) write(state string, offer *Offer) {
	document := map[string]any{"schema": 1, "state": state}
	switch state {
	case "searching", "downloading":
		// La última búsqueda es la anterior hasta que esta termine.
		var previous struct{ CheckedAt int64 }
		if raw, err := ReadLimited(string(p), documentLimit); err == nil &&
			json.Unmarshal(raw, &previous) == nil && previous.CheckedAt > 0 {
			document["checkedAt"] = previous.CheckedAt
		}
	default:
		document["checkedAt"] = time.Now().UnixMilli()
	}
	if offer != nil {
		document["version"] = offer.Version
		document["total"] = offer.CompressedBytes
		document["sha256"] = offer.SHA256
	}
	if err := publishJSON(string(p), document); err != nil {
		logf("progreso de la actualización: %v", err)
	}
}

func sleep(ctx context.Context, pause time.Duration) {
	timer := time.NewTimer(pause)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

const feedPeriod = 6 * time.Hour

// followFeed repite check hasta que ctx se cancela. Solo la primera consulta
// reintenta pronto, y solo si el cerrojo está ocupado.
func followFeed(ctx context.Context, check func() error, wait func(context.Context, time.Duration)) {
	retries := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute}
	for ctx.Err() == nil {
		err := check()
		if err != nil {
			logf("feed beta: %v", err)
		}
		pause := feedPeriod
		if len(retries) > 0 && errors.Is(err, ErrBusy) {
			pause, retries = retries[0], retries[1:]
		} else {
			retries = nil
		}
		wait(ctx, pause)
	}
}
