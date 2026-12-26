// Package diagnostics es el diagnóstico anónimo: los productores escriben en
// local con consentimiento y solo el emisor de services usa la red.
package diagnostics

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"

	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/ipc"
	shared "vantare/core/internal/ipc/files"
	"vantare/core/internal/services"
)

const (
	fileLimit  = 24 * 1024
	queueLimit = 32
	// PrivacyFile es el nombre del documento de consentimiento.
	PrivacyFile = "privacy.json"
)

// Privacy son dos decisiones independientes y su registro explícito.
type Privacy struct {
	// Generation invalida eventos autorizados antes de retirar un permiso.
	Generation uint64 `json:"generation" strict:"default"`
	Crashes    bool   `json:"crashes"`
	Usage      bool   `json:"usage"`
	// Solo una decisión explícita habilita cada uno.
	CrashesDecided bool `json:"crashes_decided" strict:"default"`
	UsageDecided   bool `json:"usage_decided" strict:"default"`
}

// Load lee la decisión; los archivos antiguos no conceden consentimiento.
func Load(root string) (Privacy, error) {
	var p Privacy
	data, err := readBounded(filepath.Join(root, PrivacyFile), 1024)
	if errors.Is(err, services.ErrNotFound) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if strict.Unmarshal(data, &p) != nil {
		return Privacy{}, services.ErrProtocol
	}
	p.Crashes = p.Crashes && p.CrashesDecided
	p.Usage = p.Usage && p.UsageDecided
	return p, nil
}

// Save cambia el consentimiento bajo el cerrojo entre procesos. persist guarda
// el documento con su control de conflictos; ErrBusy permite reintentar.
func Save(root string, next Privacy, persist func(Privacy) error) (Privacy, error) {
	unlock, err := consentLock(root)
	if err != nil {
		return next, err
	}
	defer unlock()
	previous, err := Load(root)
	if err != nil {
		return next, err
	}
	next.Generation = previous.Generation
	if previous.Usage && !next.Usage || previous.Crashes && !next.Crashes {
		if next.Generation >= math.MaxUint64-1 {
			return next, errors.New("generación de consentimiento agotada")
		}
		next.Generation++
	}
	// No reactivar slots recogidos sin permiso.
	if err := persist(next); err != nil {
		return next, err
	}
	if err := previous.discardLocked(root); err != nil {
		return next, err
	}
	return next, next.discardLocked(root)
}

// DiscardDisabled borra solo los slots de diagnóstico sin permiso.
func (p Privacy) DiscardDisabled(root string) error {
	if p.Crashes && p.CrashesDecided && p.Usage && p.UsageDecided {
		return nil
	}
	unlock, err := consentLock(root)
	if err != nil {
		return err
	}
	defer unlock()
	current, err := Load(root)
	if err != nil {
		return err
	}
	return current.discardLocked(root)
}

func remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return services.ErrStorage
	}
	return nil
}

func slot(root, folder string, n int) string {
	return filepath.Join(root, folder, fmt.Sprintf("%02d.json", n))
}

func (p Privacy) discardLocked(root string) error {
	crashes, usage := p.Crashes && p.CrashesDecided, p.Usage && p.UsageDecided
	if !usage {
		for _, name := range []string{"anonymous-id", "usage-opt-in-v1", "installation-observed-v1",
			"account-observed-v1", "commercial-license-observed-v1"} {
			if err := remove(filepath.Join(root, name)); err != nil {
				return err
			}
		}
	}
	for folder, allowed := range map[string]bool{"crashes": crashes, "usage": usage} {
		if allowed {
			continue
		}
		for n := range queueLimit {
			if err := remove(slot(root, folder, n)); err != nil {
				return err
			}
		}
	}
	return nil
}

// fileLock toma el mismo cerrojo del SO que Rust, sin esperar.
func fileLock(root, name string) (func(), error) {
	if os.MkdirAll(root, 0o700) != nil {
		return nil, services.ErrStorage
	}
	file, err := os.OpenFile(filepath.Join(root, name), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, services.ErrStorage
	}
	const flags = windows.LOCKFILE_EXCLUSIVE_LOCK | windows.LOCKFILE_FAIL_IMMEDIATELY
	if windows.LockFileEx(windows.Handle(file.Fd()), flags, 0, math.MaxUint32, math.MaxUint32, new(windows.Overlapped)) != nil {
		file.Close()
		return nil, services.ErrBusy
	}
	return func() { file.Close() }, nil
}

func consentLock(root string) (func(), error) { return fileLock(root, "consent.lock") }

// DataRoot es la raíz de layout.json; no depende de UI, identidad ni licencia.
func DataRoot() (string, error) {
	root, err := ipc.RootFromEnv()
	if err != nil {
		return "", services.ErrStorage
	}
	return root.Native(), nil
}

func readBounded(path string, limit int64) ([]byte, error) {
	file, err := shared.OpenShared(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, services.ErrNotFound
	}
	if err != nil {
		return nil, services.ErrStorage
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, services.ErrStorage
	}
	if int64(len(data)) > limit {
		return nil, services.ErrTooLarge
	}
	return data, nil
}

func uuid4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", services.ErrStorage
	}
	b[6], b[8] = b[6]&15|64, b[8]&63|128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}

func validUUID4(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i, c := range []byte(id) {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else if strings.IndexByte("0123456789abcdef", c) < 0 {
			return false
		}
	}
	return id[14] == '4' && strings.IndexByte("89ab", id[19]) >= 0
}

// AnonymousID es un UUID v4 estable por carpeta, publicado de forma atómica
// entre procesos. Testing usa otra carpeta.
func AnonymousID(root string) (string, error) {
	if os.MkdirAll(root, 0o700) != nil {
		return "", services.ErrStorage
	}
	path := filepath.Join(root, "anonymous-id")
	if _, err := os.Stat(path); err != nil {
		id, err := uuid4()
		if err != nil {
			return "", err
		}
		temporary := filepath.Join(root, "anonymous-id-"+id+".tmp")
		if err := writeNew(temporary, []byte(id)); err != nil {
			return "", err
		}
		err = os.Link(temporary, path)
		if os.Remove(temporary) != nil {
			fmt.Fprintln(os.Stderr, "diagnóstico: limpieza de anonymous-id temporal pendiente")
		}
		if err != nil && !errors.Is(err, fs.ErrExist) {
			return "", services.ErrStorage
		}
	}
	data, err := readBounded(path, 36)
	if err != nil {
		return "", err
	}
	if !validUUID4(string(data)) {
		return "", services.ErrProtocol
	}
	return string(data), nil
}

// ConsentedUsageID no crea identificador sin consentimiento de uso vigente.
func ConsentedUsageID(root string) (*string, error) {
	unlock, err := consentLock(root)
	if err != nil {
		return nil, err
	}
	defer unlock()
	p, err := Load(root)
	if err != nil || !p.Usage {
		return nil, err
	}
	id, err := AnonymousID(root)
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// writeNew crea el archivo y lo deja en disco.
func writeNew(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return services.ErrStorage
	}
	_, err = file.Write(data)
	if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
		return services.ErrStorage
	}
	return nil
}
