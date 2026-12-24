package updates

// Pruebas contra el vantare-motor.exe de verdad, compilado como build TEST:
//
//	cargo build -p vantare-installer --no-default-features \
//	  --features write-engine,test-installer --bin vantare-motor
//
// y VANTARE_MOTOR_TEST=<ruta del exe>. Sin él se omiten. La build TEST no toca
// HKCU ni las carpetas de Windows sin un contexto aislado explícito.

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const (
	goBuild   = true
	rustBuild = false
)

func realMotor(t *testing.T) []byte {
	t.Helper()
	path := os.Getenv("VANTARE_MOTOR_TEST")
	if path == "" {
		t.Skip("sin VANTARE_MOTOR_TEST: no se prueba el motor real")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// Las pruebas dicen lo que pasa con una versión a prueba con las órdenes del
// lanzador: confirmar es `opened` y volver atrás, tres `started` sin abrir.
func (m Motor) Confirm(root string) error {
	view, err := m.Active(root)
	if err != nil {
		return err
	}
	return m.Opened(root, view.Generation)
}

// Antes de preguntar al lanzador no había nada que descartar aparte.
func (m Motor) DiscardStaleBootMarker(root string) (bool, error) {
	_, err := m.Boot(root)
	return false, err
}

// Preguntar qué arrancar asienta también el lanzador de la raíz.
func (m Motor) RecoverLauncher(root string) error {
	_, err := m.Boot(root)
	return err
}

// Toda versión fallida queda rechazada: ya no hay reintento sin rechazo.
func (m Motor) Rollback(root string, _ bool) (restored bool, err error) {
	view, err := m.Active(root)
	if err != nil {
		return false, err
	}
	for range 3 {
		if err := m.Started(root, view.Generation); err != nil {
			return false, err
		}
	}
	next, err := m.Boot(root)
	return err == nil && next.Action == "start" && next.Generation != view.Generation, err
}

// applySession es la sesión instalada pidiendo aplicar: esta prueba puesta de
// generations/<id>/bin/vantare.exe.
func applySession(root, archive, sha, version string) int {
	if err := (Motor{}).Update(root, archive, Offer{SHA256: sha, Version: version, Channel: "beta"}); err != nil {
		fmt.Print(err)
		if errors.Is(err, ErrBusy) {
			return 2
		}
		return 1
	}
	return 0
}

type build struct {
	version  string
	manifest []byte
	files    map[string][]byte
}

// newBuild es un paquete beta: el lanzador y, si es de Go, el motor. session es
// el ejecutable que hace de vantare.exe; sin él, un PE inerte del sistema.
func newBuild(t *testing.T, version string, isGo bool, session []byte) build {
	t.Helper()
	if session == nil {
		var err error
		session, err = os.ReadFile(filepath.Join(os.Getenv("WINDIR"), "System32", "cmd.exe"))
		if err != nil {
			t.Fatal(err)
		}
	}
	files := map[string][]byte{"assets/notes.txt": []byte("notas " + version)}
	add := func(path string, raw []byte) {
		files[path] = raw
		files[path+".sha256"] = []byte(digest(raw) + "  " + filepath.Base(path) + "\n")
	}
	add("bin/vantare.exe", slices.Concat(session, []byte("vantare "+version)))
	if isGo {
		add(motorMember, realMotor(t))
	}
	members := []map[string]any{}
	for _, path := range slices.Sorted(maps.Keys(files)) {
		members = append(members, map[string]any{"path": path, "size": len(files[path]), "sha256": digest(files[path])})
	}
	return build{version, encode(t, map[string]any{
		"schema": 1, "product": "vantare-native", "candidate": true, "architecture": "windows-x64",
		"version": version, "channel": "beta", "data_schema": "opaque-v1", "source_sha": strings.Repeat("0", 40),
		"source_dirty": false, "build_profile": "Debug", "engine": 2, "files": members,
	}), files}
}

func (b build) archive(t *testing.T) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	add := func(name string, raw []byte) {
		member, err := writer.Create(name)
		if err == nil {
			_, err = member.Write(raw)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	add("manifest.json", b.manifest)
	for _, path := range slices.Sorted(maps.Keys(b.files)) {
		add(path, b.files[path])
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func (b build) expanded() uint64 {
	total := uint64(len(b.manifest))
	for _, raw := range b.files {
		total += uint64(len(raw))
	}
	return total
}

// product es una instalación de verdad en una carpeta temporal.
type product struct {
	t     *testing.T
	root  string
	first string
	data  map[string][]byte
}

// installBuild deja la raíz como la deja el Setup, sin registro ni accesos.
func installBuild(t *testing.T, root string, b build, extra int) product {
	t.Helper()
	p := product{t: t, root: root, first: firstGeneration, data: map[string][]byte{
		"opaque.bin": opaque, "hub/appearance.json": []byte(`{"theme":"José"}`),
	}}
	if extra > 0 {
		p.data["large.bin"] = bytes.Repeat([]byte("vantare "), extra/8)
	}
	generation := p.path("generations", p.first)
	for path, raw := range b.files {
		write(t, filepath.Join(generation, filepath.FromSlash(path)), raw)
	}
	write(t, filepath.Join(generation, "manifest.json"), b.manifest)
	for path, raw := range p.data {
		write(t, filepath.Join(generation, "data", filepath.FromSlash(path)), raw)
	}
	write(t, p.path("state.json"), encode(t, map[string]any{
		"schema": 1, "product": "vantare-native", "channel": "beta",
		"active":   generationRef{p.first, digest(b.manifest)},
		"previous": nil,
	}))
	write(t, p.path(".vantare-native"), []byte("offline-candidate-v1"))
	write(t, p.path("Vantare.exe"), b.files["bin/vantare.exe"])
	return p
}

func newProduct(t *testing.T, isGo bool) product {
	t.Helper()
	return installBuild(t, filepath.Join(t.TempDir(), "José instalación"), newBuild(t, installedVersion, isGo, nil), 0)
}

func (p product) path(parts ...string) string {
	return filepath.Join(append([]string{p.root}, parts...)...)
}

// download deja el ZIP donde lo deja el feed.
func (p product) download(b build) (string, Offer) {
	p.t.Helper()
	archive := b.archive(p.t)
	offer := hubOffer(b.version, archive)
	offer.ExpandedBytes = b.expanded()
	path := p.path("staging", offer.SHA256+".zip")
	write(p.t, path, archive)
	return path, offer
}

func (p product) update(motor Motor, b build) error {
	p.t.Helper()
	archive, offer := p.download(b)
	return motor.Update(p.root, archive, offer)
}

// active comprueba que la instalación es válida para el motor, que la activa
// tiene la versión esperada y que sus datos están intactos.
func (p product) active(version string) Installed {
	p.t.Helper()
	view, err := (Motor{}).Active(p.root)
	if err != nil {
		p.t.Fatal(err)
	}
	if view.Version != version || view.Channel != "beta" || view.Engine != 2 {
		p.t.Fatalf("activa %+v, se esperaba %s", view, version)
	}
	for path, want := range p.data {
		got, err := os.ReadFile(filepath.Join(view.Data, filepath.FromSlash(path)))
		if err != nil || !bytes.Equal(got, want) {
			p.t.Fatalf("datos %s: %v", path, err)
		}
	}
	return view
}

func (p product) generations() []string {
	p.t.Helper()
	entries, err := os.ReadDir(p.path("generations"))
	if err != nil {
		p.t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func (p product) launcherIs(b build) {
	p.t.Helper()
	got, err := os.ReadFile(p.path("Vantare.exe"))
	if err != nil || !bytes.Equal(got, b.files["bin/vantare.exe"]) {
		p.t.Fatalf("Vantare.exe no es el de %s: %v", b.version, err)
	}
}

func (p product) exists(path ...string) bool {
	p.t.Helper()
	found, err := pathExists(p.path(path...))
	if err != nil {
		p.t.Fatal(err)
	}
	return found
}

func (p product) rejected() string {
	p.t.Helper()
	version, err := rejectedVersion(p.path("update-status.json"))
	if err != nil {
		p.t.Fatal(err)
	}
	if version == nil {
		return ""
	}
	return *version
}

// stagePublished prepara version desde un GitHub de mentira.
func stagePublished(t *testing.T, root string, b build) (*Installer, *server) {
	t.Helper()
	verify, key := authority(t)
	archive := b.archive(t)
	offer := hubOffer(b.version, archive)
	offer.ExpandedBytes = b.expanded()
	s := newServer(t)
	s.publish(t, key, offer, archive, b.version)
	installer := &Installer{
		Engine: Motor{}, Channel: "beta", Feed: s.feed(verify),
		Signal:      func(string, string) error { return nil },
		OfferRepair: func() error { t.Error("se ofreció reparar"); return nil },
	}
	if err := installer.Stage(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	return installer, s
}

func TestEngineStagesAppliesAndConfirms(t *testing.T) {
	p := newProduct(t, goBuild)
	next := newBuild(t, nextVersion, goBuild, nil)
	installer, _ := stagePublished(t, p.root, next)
	if !p.exists("staging", "pending.json") {
		t.Fatal("sin oferta pendiente")
	}
	p.active(installedVersion)
	if code, err := installer.Apply(p.root); code != 10 || err != nil {
		t.Fatal(code, err)
	}
	view := p.active(nextVersion)
	// Hasta confirmar la supervisa el lanzador de la que ya funcionaba.
	p.launcherIs(newBuild(t, installedVersion, goBuild, nil))
	if !p.exists("boot-pending.json") || p.exists("staging", "pending.json") {
		t.Fatal("el arranque no quedó por confirmar")
	}
	if err := (Motor{}).Confirm(p.root); err != nil {
		t.Fatal(err)
	}
	p.launcherIs(next)
	if p.exists("boot-pending.json") || p.rejected() != "" {
		t.Fatal("no quedó confirmada")
	}
	if got := p.generations(); len(got) != 2 || !slices.Contains(got, view.Generation) {
		t.Fatal(got)
	}
}

func TestEngineRollsBackAndNeverOffersTheRejectedAgain(t *testing.T) {
	for _, reject := range []bool{true} {
		p := newProduct(t, goBuild)
		first := newBuild(t, installedVersion, goBuild, nil)
		next := newBuild(t, nextVersion, goBuild, nil)
		if err := p.update(Motor{}, next); err != nil {
			t.Fatal(err)
		}
		restored, err := (Motor{}).Rollback(p.root, reject)
		if !restored || err != nil {
			t.Fatal(restored, err)
		}
		p.active(installedVersion)
		p.launcherIs(first)
		if p.exists("boot-pending.json") || (p.rejected() == nextVersion) != reject {
			t.Fatal(reject, p.rejected())
		}
		stagePublished(t, p.root, next)
		if p.exists("staging", "pending.json") == reject {
			t.Fatal("versión rechazada:", reject)
		}
	}
}

func TestEngineRefusesAnAlteredPackage(t *testing.T) {
	p := newProduct(t, goBuild)
	next := newBuild(t, nextVersion, goBuild, nil)
	archive, offer := p.download(next)

	flipped := next.archive(t)
	flipped[len(flipped)/2] ^= 1
	write(t, archive, flipped)
	if err := (Motor{}).Update(p.root, archive, offer); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatal(err)
	}

	// Un ZIP con la huella correcta pero un archivo distinto del manifiesto.
	tampered := build{next.version, next.manifest, maps.Clone(next.files)}
	tampered.files["assets/notes.txt"] = []byte("NOTAS " + nextVersion)
	if err := p.update(Motor{}, tampered); err == nil || !strings.Contains(err.Error(), "Integridad") {
		t.Fatal(err)
	}

	lower := newBuild(t, "0.0.1", goBuild, nil)
	if err := p.update(Motor{}, lower); err == nil {
		t.Fatal("se instaló una versión menor")
	}
	p.active(installedVersion)
	if got := p.generations(); len(got) != 1 || p.exists("boot-pending.json") {
		t.Fatal(got)
	}
	entries, err := os.ReadDir(p.path("staging"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			t.Fatal("quedó la extracción:", entry.Name())
		}
	}
}

// recover hace lo que hace el lanzador raíz tras un corte y deja la instalación
// en una de sus dos versiones.
func (p product) recover(motor Motor) string {
	p.t.Helper()
	if _, err := motor.DiscardStaleBootMarker(p.root); err != nil {
		p.t.Fatal(err)
	}
	view, err := motor.Active(p.root)
	if err != nil {
		p.t.Fatal(err)
	}
	if err := motor.RecoverLauncher(p.root); err != nil {
		p.t.Fatal(err)
	}
	return view.Version
}

func TestEngineCutAtEachBoundaryOfAnUpdate(t *testing.T) {
	for point, want := range map[string]string{
		"staged": installedVersion, "before-commit": installedVersion, "after-commit": nextVersion,
	} {
		t.Run(point, func(t *testing.T) {
			p := newProduct(t, goBuild)
			next := newBuild(t, nextVersion, goBuild, nil)
			t.Setenv("VANTARE_MOTOR_QA_CUT", point)
			if err := p.update(Motor{}, next); err == nil || !strings.Contains(err.Error(), "código 99") {
				t.Fatal(err)
			}
			t.Setenv("VANTARE_MOTOR_QA_CUT", "")
			if got := p.recover(Motor{}); got != want {
				t.Fatal(got)
			}
			p.active(want)
			if want == installedVersion {
				if err := p.update(Motor{}, next); err != nil {
					t.Fatal(err)
				}
			}
			// Al preguntar qué arrancar vuelve el lanzador de la confirmada.
			p.recover(Motor{})
			p.active(nextVersion)
			p.launcherIs(newBuild(t, installedVersion, goBuild, nil))
			if err := (Motor{}).Confirm(p.root); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestEngineWithAFullDiskKeepsTheInstalledVersion(t *testing.T) {
	for _, point := range []string{"staged", "before-commit", "after-commit"} {
		t.Run(point, func(t *testing.T) {
			p := newProduct(t, goBuild)
			next := newBuild(t, nextVersion, goBuild, nil)
			t.Setenv("VANTARE_MOTOR_QA_FAIL", point)
			if err := p.update(Motor{}, next); err == nil || !strings.Contains(err.Error(), "os error 112") {
				t.Fatal(err)
			}
			t.Setenv("VANTARE_MOTOR_QA_FAIL", "")
			p.active(installedVersion)
			p.launcherIs(newBuild(t, installedVersion, goBuild, nil))
			if got := p.generations(); len(got) != 1 || p.exists("boot-pending.json") {
				t.Fatal(got)
			}
			if err := p.update(Motor{}, next); err != nil {
				t.Fatal(err)
			}
			p.active(nextVersion)
		})
	}
}

// sweep mata el motor a distintas alturas de una orden hasta que llega a
// terminar; verify recibe cada estado cortado y el final.
func sweep(t *testing.T, name string, attempt func(Motor) error, verify func(cut bool)) {
	t.Helper()
	cuts := 0
	for limit := time.Millisecond; limit < time.Minute; limit += max(2*time.Millisecond, limit/5) {
		err := attempt(Motor{limit: limit})
		cut := err != nil && strings.Contains(err.Error(), "se ha cortado")
		if err != nil && !cut {
			t.Fatal(name, limit, err)
		}
		verify(cut)
		if !cut {
			t.Logf("%s: %d cortes antes de terminar en %s", name, cuts, limit)
			if cuts == 0 {
				t.Fatal(name, "no se cortó ninguna vez")
			}
			return
		}
		cuts++
	}
	t.Fatal(name, "no terminó")
}

func TestEngineKilledMidwayThroughEachStep(t *testing.T) {
	realMotor(t)
	next := newBuild(t, nextVersion, goBuild, nil)
	const large = 24 << 20
	fresh := func() product {
		return installBuild(t, filepath.Join(t.TempDir(), "root"), newBuild(t, installedVersion, goBuild, nil), large)
	}

	// Preparar: la extracción a medias se retira y la activa no se toca.
	p := fresh()
	archive, offer := p.download(next)
	check := p.path("staging", "check-"+strings.Repeat("c", 32))
	sweep(t, "preparar", func(m Motor) error {
		_, _, err := m.Expand(p.root, archive, offer.SHA256, check, "beta")
		return err
	}, func(bool) {
		if err := (Motor{}).RemoveOwnedTree(p.root, check); err != nil {
			t.Fatal(err)
		}
		requireAbsent(t, check)
		p.active(installedVersion)
	})

	// Aplicar: tras cada corte queda una de las dos versiones, entera.
	p = fresh()
	applied := false
	sweep(t, "aplicar", func(m Motor) error {
		if applied {
			return nil
		}
		return m.Update(p.root, p.path("staging", offer.SHA256+".zip"), offer)
	}, func(bool) {
		p.download(next)
		switch version := p.recover(Motor{}); version {
		case installedVersion:
			p.active(installedVersion)
		case nextVersion:
			applied = true
			p.active(nextVersion)
		default:
			t.Fatal(version)
		}
	})
	p.launcherIs(newBuild(t, installedVersion, goBuild, nil))

	// Confirmar: o sigue por confirmar o ya está confirmada.
	sweep(t, "confirmar", func(m Motor) error {
		if !p.exists("boot-pending.json") {
			return nil
		}
		return m.Confirm(p.root)
	}, func(bool) { p.active(nextVersion) })
	if p.exists("boot-pending.json") {
		t.Fatal("sin confirmar")
	}

	// Volver atrás, con la secuencia del lanzador entre corte y corte.
	p = fresh()
	if err := p.update(Motor{}, next); err != nil {
		t.Fatal(err)
	}
	sweep(t, "volver atrás", func(m Motor) error {
		if !p.exists("boot-pending.json") {
			return nil
		}
		_, err := m.Rollback(p.root, true)
		return err
	}, func(bool) {
		version := p.recover(Motor{})
		p.active(version)
	})
	p.active(installedVersion)
	p.launcherIs(newBuild(t, installedVersion, goBuild, nil))
	if got := p.rejected(); got != nextVersion {
		t.Fatalf("rechazo = %q, se esperaba %q", got, nextVersion)
	}
}

func TestEngineRecoversRollbackWhenRejectionCannotBePublished(t *testing.T) {
	p := newProduct(t, goBuild)
	next := newBuild(t, nextVersion, goBuild, nil)
	if err := p.update(Motor{}, next); err != nil {
		t.Fatal(err)
	}
	status, err := windows.UTF16PtrFromString(p.path("update-status.json"))
	if err != nil {
		t.Fatal(err)
	}
	// Sin FILE_SHARE_DELETE, el reemplazo atómico del estado falla justo
	// donde podría cortarse el proceso tras restaurar la generación anterior.
	held, err := windows.CreateFile(status, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, rollbackErr := (Motor{}).Rollback(p.root, true)
	if err := windows.CloseHandle(held); err != nil {
		t.Fatal(err)
	}
	if got := p.recover(Motor{}); got != installedVersion {
		t.Fatalf("versión recuperada = %q", got)
	}
	if got := p.rejected(); got != nextVersion {
		t.Fatalf("rechazo = %q, se esperaba %q", got, nextVersion)
	}
	if rollbackErr == nil {
		t.Fatal("el motor ocultó el fallo al publicar el rechazo")
	}
}

// Un archivo de la versión anterior ocupado un instante (un antivirus) no la
// convierte en dañada: se restaura, o queda todo como estaba para reintentarlo.
func TestEngineRollbackSurvivesABusyPreviousFile(t *testing.T) {
	for name, held := range map[string]time.Duration{"un instante": 300 * time.Millisecond, "todo el rato": time.Hour} {
		t.Run(name, func(t *testing.T) {
			p := newProduct(t, goBuild)
			next := newBuild(t, nextVersion, goBuild, nil)
			if err := p.update(Motor{}, next); err != nil {
				t.Fatal(err)
			}
			busy, err := ExclusiveFile(p.path("generations", p.first, "assets", "notes.txt"))
			if err != nil {
				t.Fatal(err)
			}
			release := sync.OnceFunc(func() { _ = busy.Close() })
			defer release()
			if held < time.Minute {
				time.AfterFunc(held, release)
			}
			restored, err := (Motor{}).Rollback(p.root, true)
			if held < time.Minute {
				if !restored || err != nil {
					t.Fatal(restored, err)
				}
			} else {
				if restored || err == nil || !p.exists("boot-pending.json") || p.rejected() != "" {
					t.Fatal("perdió la vuelta atrás:", restored, err, p.rejected())
				}
				release()
				if restored, err := (Motor{}).Rollback(p.root, true); !restored || err != nil {
					t.Fatal(restored, err)
				}
			}
			p.active(installedVersion)
		})
	}
}

func TestEngineTwoAtOnce(t *testing.T) {
	p := newProduct(t, goBuild)
	next := newBuild(t, nextVersion, goBuild, nil)
	archive, offer := p.download(next)
	held, err := ExclusiveFile(p.path(".operation.lock"))
	if err != nil {
		t.Fatal(err)
	}
	motor := Motor{}
	_, discardErr := motor.DiscardStaleBootMarker(p.root)
	for name, err := range map[string]error{
		"update": motor.Update(p.root, archive, offer), "confirm": motor.Confirm(p.root),
		"sync": motor.SyncRegistration(p.root), "autostart": motor.SetAutostart(p.root, true),
		"adopt": motor.AdoptRecordings(p.root, p.first), "boot": discardErr,
	} {
		if !errors.Is(err, ErrBusy) {
			t.Error(name, err)
		}
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- motor.Update(p.root, archive, offer) }()
	}
	first, second := <-results, <-results
	if (first == nil) == (second == nil) {
		t.Fatal(first, second)
	}
	p.active(nextVersion)
	if got := p.generations(); len(got) != 2 {
		t.Fatal(got)
	}
}

// El instalador exige que ningún .exe instalado esté abierto, salvo el propio y
// la sesión que le pide aplicar.
func TestEngineAppliesForTheRunningSessionOnly(t *testing.T) {
	image, err := os.ReadFile(sessionImage)
	if err != nil {
		t.Fatal(err)
	}
	p := installBuild(t, filepath.Join(t.TempDir(), "root"), newBuild(t, installedVersion, goBuild, image), 0)
	next := newBuild(t, nextVersion, goBuild, nil)
	archive, offer := p.download(next)
	session := p.path("generations", p.first, "bin", "vantare.exe")
	run := func(exe string, args ...string) *exec.Cmd {
		cmd := exec.Command(exe, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
		return cmd
	}
	out, err := run(session, "--apply-session", p.root, archive, offer.SHA256, offer.Version).Output()
	if err != nil {
		t.Fatal(string(out), err)
	}
	p.active(nextVersion)

	// Con la anterior aún en marcha, no se aplica.
	if err := (Motor{}).Confirm(p.root); err != nil {
		t.Fatal(err)
	}
	old := run(session, "--stay")
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := old.Process.Kill(); err != nil {
			t.Error(err)
		}
		_ = old.Wait()
	}()
	third := newBuild(t, "0.0.991", goBuild, nil)
	if err := p.update(Motor{}, third); !errors.Is(err, ErrBusy) || !strings.Contains(err.Error(), "Cierra los procesos") {
		t.Fatal(err)
	}
	p.active(nextVersion)
}

// El salto de una instalación Rust (sin motor) a una Go y la vuelta.
func TestEngineFromRustToGoAndBack(t *testing.T) {
	rust := newBuild(t, installedVersion, rustBuild, nil)
	golang := newBuild(t, nextVersion, goBuild, nil)
	later := newBuild(t, "0.0.991", rustBuild, nil)

	// La sesión Rust aplica con el mismo motor dentro de su proceso: aquí, el
	// exe lanzado desde fuera de la instalación.
	oldEngine := func(p product) {
		archive, offer := p.download(golang)
		cmd := exec.Command(os.Getenv("VANTARE_MOTOR_TEST"), "update", "-Root", p.root,
			"-Archive", archive, "-Sha256", offer.SHA256, "-Version", offer.Version, "-Channel", "beta")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(string(out), err)
		}
	}

	t.Run("vuelta atrás del primer salto", func(t *testing.T) {
		p := installBuild(t, filepath.Join(t.TempDir(), "root"), rust, 0)
		if _, err := (Motor{}).Active(p.root); !errors.Is(err, ErrNoMotor) {
			t.Fatal(err)
		}
		oldEngine(p)
		p.launcherIs(rust)
		if restored, err := (Motor{}).Rollback(p.root, true); !restored || err != nil {
			t.Fatal(restored, err)
		}
		// La activa vuelve a ser Rust: el lanzador Go usa el motor de la otra.
		p.active(installedVersion)
		p.launcherIs(rust)
		if err := (Motor{}).RecoverLauncher(p.root); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("confirmar y volver a Rust", func(t *testing.T) {
		p := installBuild(t, filepath.Join(t.TempDir(), "root"), rust, 0)
		oldEngine(p)
		if err := (Motor{}).Confirm(p.root); err != nil {
			t.Fatal(err)
		}
		p.active(nextVersion)
		if err := p.update(Motor{}, later); err != nil {
			t.Fatal(err)
		}
		p.launcherIs(golang)
		p.active(later.version)
		if err := (Motor{}).Confirm(p.root); err != nil {
			t.Fatal(err)
		}
		p.launcherIs(later)
		p.active(later.version)
	})

	t.Run("vuelta atrás a Go", func(t *testing.T) {
		p := installBuild(t, filepath.Join(t.TempDir(), "root"), golang, 0)
		if err := p.update(Motor{}, later); err != nil {
			t.Fatal(err)
		}
		if restored, err := (Motor{}).Rollback(p.root, true); !restored || err != nil {
			t.Fatal(restored, err)
		}
		p.active(nextVersion)
		p.launcherIs(golang)
	})
}

// El lanzador raíz de Go entero: aplica la oferta pendiente, arranca la sesión
// nueva, la confirma y vuelve atrás de la que no abre.
func TestEngineBootsThroughTheRootLauncher(t *testing.T) {
	image, err := os.ReadFile(sessionImage)
	if err != nil {
		t.Fatal(err)
	}
	for script, want := range map[string]string{"open": nextVersion, "die die die ok": installedVersion} {
		t.Run(script, func(t *testing.T) {
			p := installBuild(t, filepath.Join(t.TempDir(), "root"), newBuild(t, installedVersion, goBuild, image), 0)
			write(t, p.path("script"), []byte(script))
			installer, _ := stagePublished(t, p.root, newBuild(t, nextVersion, goBuild, image))
			if code, err := installer.Run([]string{"--root", "-Root", p.root}); code != 0 || err != nil {
				t.Fatal(code, err)
			}
			p.active(want)
			if p.exists("boot-pending.json") {
				t.Fatal("arranque sin cerrar")
			}
			// La build TEST sin contexto aislado no toca Windows y lo avisa.
			status, err := os.ReadFile(p.path("registration-status.json"))
			if err != nil || !strings.Contains(string(status), "aislado") {
				t.Fatal(string(status), err)
			}
		})
	}
}

// Ninguna orden sale de la raíz reconocida ni toca los datos.
func TestEngineRejectsWhatIsNotItsOwn(t *testing.T) {
	p := newProduct(t, goBuild)
	motor := os.Getenv("VANTARE_MOTOR_TEST")
	outside := t.TempDir()
	write(t, filepath.Join(outside, "ajeno.txt"), []byte("ajeno"))
	junction := filepath.Join(t.TempDir(), "enlace")
	makeJunction(t, junction, p.root)
	defer func() {
		if err := os.Remove(junction); err != nil {
			t.Error(err)
		}
	}()
	data := p.path("generations", p.first, "data")
	sha := strings.Repeat("0", 64)
	check := p.path("staging", "check-"+strings.Repeat("c", 32))
	before := snapshot(t, p.root)
	for name, args := range map[string][]string{
		"sin orden":         {},
		"desconocida":       {"uninstall", "-Root", p.root},
		"sin raíz":          {"confirm"},
		"raíz relativa":     {"active", "-Root", "."},
		"raíz sin marcador": {"active", "-Root", outside},
		"raíz por enlace":   {"active", "-Root", junction},
		"raíz de unidad":    {"active", "-Root", `C:\`},
		"raíz de red":       {"active", "-Root", `\\localhost\c$\x`},
		"sobra":             {"confirm", "-Root", p.root, "-Force", "true"},
		"repetido":          {"confirm", "-Root", p.root, "-Root", p.root},
		"falta valor":       {"rollback", "-Root", p.root, "-Reject"},
		"no booleano":       {"rollback", "-Root", p.root, "-Reject", "sí"},
		"generación":        {"adopt-recordings", "-Root", p.root, "-Generation", `..\..\x`},
		"borrar datos":      {"remove-owned-tree", "-Root", p.root, "-Path", data},
		"borrar fuera":      {"remove-owned-tree", "-Root", p.root, "-Path", outside},
		"borrar raíz":       {"remove-owned-tree", "-Root", p.root, "-Path", p.root},
		"borrar subiendo":   {"remove-owned-tree", "-Root", p.root, "-Path", check + `\..\..`},
		"extraer fuera": {"expand", "-Root", p.root, "-Archive", p.path("staging", sha+".zip"), "-Sha256", sha,
			"-Destination", filepath.Join(outside, "check-"+strings.Repeat("c", 32)), "-Channel", "beta"},
		"ZIP de fuera": {"update", "-Root", p.root, "-Archive", filepath.Join(outside, sha+".zip"), "-Sha256", sha,
			"-Version", nextVersion, "-Channel", "beta"},
	} {
		out, err := exec.Command(motor, args...).Output()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 || len(out) != 0 || len(exit.Stderr) == 0 {
			t.Errorf("%s: %q %v", name, out, err)
		}
	}
	if after := snapshot(t, p.root); !maps.Equal(before, after) {
		t.Fatal("cambió la instalación", before, after)
	}
	if got := snapshot(t, outside); len(got) != 1 {
		t.Fatal(got)
	}
	// La nota se anota una vez y sin saltos de línea.
	(Motor{}).LogOnce(p.root, "una\nnota")
	(Motor{}).LogOnce(p.root, "una\nnota")
	log, err := os.ReadFile(p.path("installer-log.txt"))
	if err != nil || strings.Count(string(log), "una nota") != 1 {
		t.Fatal(string(log), err)
	}
}

func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		found[path] = digest(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// damage estropea lo que la vuelta atrás no puede necesitar de la versión nueva.
var damages = map[string]func(t *testing.T, generation string){
	"manifiesto alterado": func(t *testing.T, g string) { write(t, filepath.Join(g, "manifest.json"), []byte("{}")) },
	"manifiesto ausente":  func(t *testing.T, g string) { remove(t, filepath.Join(g, "manifest.json")) },
	"sin datos":           func(t *testing.T, g string) { remove(t, filepath.Join(g, "data")) },
	"motor alterado":      func(t *testing.T, g string) { write(t, filepath.Join(g, "bin", "vantare-motor.exe"), []byte("x")) },
	"sesión alterada":     func(t *testing.T, g string) { write(t, filepath.Join(g, "bin", "vantare.exe"), []byte("x")) },
}

func remove(t *testing.T, path string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
}

// pendingPair deja la versión nueva por confirmar y devuelve las dos carpetas.
func pendingPair(t *testing.T) (p product, previous, pending string) {
	t.Helper()
	p = newProduct(t, goBuild)
	if err := p.update(Motor{}, newBuild(t, nextVersion, goBuild, nil)); err != nil {
		t.Fatal(err)
	}
	view := p.active(nextVersion)
	return p, p.path("generations", p.first), p.path("generations", view.Generation)
}

// untilSettled abre Vantare hasta que la prueba acaba. La sesión de estas
// pruebas (cmd.exe) sale con 0 sin abrir: cada apertura gasta un intento.
func untilSettled(t *testing.T, p product, offered *int) (code int, err error) {
	t.Helper()
	// Tres aperturas gastan los intentos; la cuarta vuelve atrás.
	for range 4 {
		code, err = launcher(offered).Run([]string{"--root", "-Root", p.root})
		if code != 0 || err != nil || !p.exists("boot-pending.json") {
			break
		}
	}
	return code, err
}

// launcher es el lanzador de verdad sobre el motor de verdad.
func launcher(offered *int) *Installer {
	return &Installer{
		Engine: Motor{}, Channel: "beta",
		Signal:      func(string, string) error { return nil },
		OfferRepair: func() error { *offered++; return nil },
	}
}

func TestEngineLauncherRecoversFromADamagedNewVersion(t *testing.T) {
	for name, damage := range damages {
		t.Run(name, func(t *testing.T) {
			p, _, pending := pendingPair(t)
			damage(t, pending)
			offered := 0
			code, err := untilSettled(t, p, &offered)
			if code != 0 || err != nil || offered != 0 {
				t.Fatal(code, err, offered)
			}
			p.active(installedVersion)
			p.launcherIs(newBuild(t, installedVersion, goBuild, nil))
			if p.exists("boot-pending.json") {
				t.Fatal("sigue por confirmar")
			}
			// La siguiente actualización no tropieza con la carpeta dañada.
			third := newBuild(t, "0.0.991", goBuild, nil)
			if err := p.update(Motor{}, third); err != nil {
				t.Fatal(err)
			}
			if err := (Motor{}).Confirm(p.root); err != nil {
				t.Fatal(err)
			}
			p.active("0.0.991")
		})
	}
}

// Con la anterior dañada el motor sale de la nueva y no toca los datos.
func TestEngineUsesTheSoundMotorWhenThePreviousIsDamaged(t *testing.T) {
	for _, name := range []string{"manifiesto alterado", "manifiesto ausente", "motor alterado"} {
		t.Run(name, func(t *testing.T) {
			p, previous, _ := pendingPair(t)
			damages[name](t, previous)
			restored, err := (Motor{}).Rollback(p.root, true)
			if restored || err != nil || p.exists("boot-pending.json") {
				t.Fatal(restored, err)
			}
			// Sin a qué volver no queda activa: los datos, donde estaban, y el
			// Setup como salida.
			if next, err := (Motor{}).Boot(p.root); err != nil || next.Action != "repair" {
				t.Fatal(next, err)
			}
			// Quien abre Vantare recibe el aviso, no un programa que no abre.
			offered := 0
			if code, err := launcher(&offered).Run([]string{"--root", "-Root", p.root}); code != 1 || err == nil || offered != 1 {
				t.Fatal("sin aviso:", code, err, offered)
			}
			for _, generation := range p.generations() {
				if generation != p.first && !p.exists("generations", generation, "data", "opaque.bin") {
					t.Fatal("faltan los datos de la que no arrancó")
				}
			}
		})
	}
}

// Sin ningún motor sano el usuario recibe la oferta de reparar y nada cambia.
func TestEngineWithoutASoundMotorOffersRepair(t *testing.T) {
	p, previous, pending := pendingPair(t)
	damages["motor alterado"](t, previous)
	damages["motor alterado"](t, pending)
	state, err := os.ReadFile(p.path("state.json"))
	if err != nil {
		t.Fatal(err)
	}
	offered := 0
	code, err := launcher(&offered).Run([]string{"--root", "-Root", p.root})
	if code != 1 || !errors.Is(err, ErrNoMotor) || offered != 1 {
		t.Fatal(code, err, offered)
	}
	after, err := os.ReadFile(p.path("state.json"))
	if err != nil || !bytes.Equal(after, state) || !p.exists("boot-pending.json") {
		t.Fatal("cambió la instalación", err)
	}
}

var brokenMarkers = []string{"", "{", `{"schema":2,"trial":true}`}

// Un marcador que no se entiende se aparta con su contenido y el arranque sigue:
// la versión nueva vuelve a estar a prueba y, como no abre, se vuelve atrás.
func TestEngineABrokenMarkerNeverBlocksTheStart(t *testing.T) {
	for _, content := range brokenMarkers {
		for _, damaged := range []bool{false, true} {
			t.Run(fmt.Sprintf("%q dañada=%v", content, damaged), func(t *testing.T) {
				p, _, pending := pendingPair(t)
				if damaged {
					damages["manifiesto alterado"](t, pending)
				}
				write(t, p.path("boot-pending.json"), []byte(content))
				offered := 0
				code, err := untilSettled(t, p, &offered)
				if code != 0 || err != nil || offered != 0 {
					t.Fatal(code, err, offered)
				}
				p.active(installedVersion)
				if p.exists("boot-pending.json") {
					t.Fatal("sigue por confirmar")
				}
				kept, err := os.ReadFile(p.path("boot-pending.invalid.json"))
				if err != nil || string(kept) != content {
					t.Fatal("sin constancia", err, string(kept))
				}
			})
		}
	}
}

// El motor cortado mientras arregla un marcador deja siempre una versión buena.
func TestEngineKilledWhileSettlingAMarker(t *testing.T) {
	realMotor(t)
	// superseded es el marcador de un Setup cortado antes de activar la suya.
	superseded := func(t *testing.T, p product) []byte {
		var previous map[string]any
		raw, err := os.ReadFile(p.path("boot-pending.json"))
		if err == nil {
			err = json.Unmarshal(raw, &previous)
		}
		if err != nil {
			t.Fatal(err)
		}
		return encode(t, map[string]any{
			"schema": 1, "previous": p.first, "version": "0.0.991",
			"stagedGeneration": strings.Repeat("c", 32), "manifestSha256": strings.Repeat("d", 64),
			"superseded": previous,
		})
	}
	for name, marker := range map[string]func(t *testing.T, p product) []byte{
		"ilegible":   func(*testing.T, product) []byte { return []byte("{") },
		"sustituido": superseded,
	} {
		t.Run(name, func(t *testing.T) {
			p, _, _ := pendingPair(t)
			broken := marker(t, p)
			write(t, p.path("boot-pending.json"), broken)
			settled := false
			sweep(t, name, func(m Motor) error {
				if settled {
					return nil
				}
				_, err := m.DiscardStaleBootMarker(p.root)
				return err
			}, func(bool) {
				current, err := os.ReadFile(p.path("boot-pending.json"))
				if err != nil {
					t.Fatal("se perdió la vuelta atrás:", err)
				}
				if got := p.recover(Motor{}); got != nextVersion {
					t.Fatal(got)
				}
				p.active(nextVersion)
				if bytes.Equal(current, broken) {
					// Cortado antes de arreglarlo: se deja otra vez como estaba.
					write(t, p.path("boot-pending.json"), broken)
				} else {
					settled = true
				}
			})
			if restored, err := (Motor{}).Rollback(p.root, true); !restored || err != nil {
				t.Fatal(restored, err)
			}
			p.active(installedVersion)
		})
	}
}

// Anterior Rust (sin motor) y el antivirus retira el de la nueva: no queda
// quien vuelva atrás; se ofrece el Setup, que trae el suyo, y nada cambia.
func TestEngineARustPreviousWithoutTheNewMotorStillHasAWayOut(t *testing.T) {
	p := newProduct(t, rustBuild)
	if err := os.Remove(p.path("generations", p.first, "bin", "vantare-motor.exe")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("la anterior Rust no trae motor:", err)
	}
	next := newBuild(t, nextVersion, goBuild, nil)
	// El actualizador de la versión Rust es otro: aquí basta con su resultado.
	p.pendingOver(next)
	remove(t, p.path("generations", pendingGeneration, "bin", "vantare-motor.exe"))
	before, err := os.ReadFile(p.path("state.json"))
	if err != nil {
		t.Fatal(err)
	}
	offered := 0
	code, err := launcher(&offered).Run([]string{"--root", "-Root", p.root})
	if code != 1 || !errors.Is(err, ErrNoMotor) || offered != 1 {
		t.Fatal(code, err, offered)
	}
	after, err := os.ReadFile(p.path("state.json"))
	if err != nil || !bytes.Equal(after, before) || !p.exists("boot-pending.json") {
		t.Fatal("cambió la instalación", err)
	}
}

var pendingGeneration = strings.Repeat("b", 32)

// pendingOver deja b por confirmar sobre la primera generación.
func (p product) pendingOver(b build) {
	p.t.Helper()
	generation := p.path("generations", pendingGeneration)
	for path, raw := range b.files {
		write(p.t, filepath.Join(generation, filepath.FromSlash(path)), raw)
	}
	write(p.t, filepath.Join(generation, "manifest.json"), b.manifest)
	write(p.t, filepath.Join(generation, "data", "opaque.bin"), opaque)
	old, err := os.ReadFile(p.path("generations", p.first, "manifest.json"))
	if err != nil {
		p.t.Fatal(err)
	}
	write(p.t, p.path("state.json"), encode(p.t, map[string]any{
		"schema": 1, "product": "vantare-native", "channel": "beta",
		"active":   generationRef{pendingGeneration, digest(b.manifest)},
		"previous": generationRef{p.first, digest(old)},
	}))
	write(p.t, p.path("boot-pending.json"), encode(p.t, map[string]any{
		"schema": 1, "previous": p.first, "version": b.version,
		"stagedGeneration": pendingGeneration, "manifestSha256": digest(b.manifest),
	}))
}

// Ocupado llega a Go como tal, venga del motor o de no poder arrancarlo.
func TestEngineBusyIsItsOwnResult(t *testing.T) {
	for name, tc := range map[string]struct {
		file string
		call func(root string) error
	}{
		"activa":             {"state.json", func(r string) error { _, err := Motor{}.Active(r); return err }},
		"confirmar":          {"boot-pending.json", func(r string) error { return Motor{}.Confirm(r) }},
		"descartar marcador": {"boot-pending.json", func(r string) error { _, err := Motor{}.DiscardStaleBootMarker(r); return err }},
		"volver atrás":       {"boot-pending.json", func(r string) error { _, err := Motor{}.Rollback(r, true); return err }},
	} {
		t.Run(name, func(t *testing.T) {
			p, _, _ := pendingPair(t)
			held := holdFile(t, p.path(tc.file))
			err := tc.call(p.root)
			if closeErr := held.Close(); closeErr != nil {
				t.Fatal(closeErr)
			}
			if !busy(err) {
				t.Fatal("no dice que está ocupado:", err)
			}
			p.active(nextVersion)
		})
	}
}

// Quien vuelve a la anterior por elección recibe otra vez la que dejó: entra a
// prueba y, si tampoco abre, se vuelve a la suya y el feed deja de ofrecerla.
func TestTheFeedOffersAgainTheVersionLeftByChoiceUntilItFails(t *testing.T) {
	p := newProduct(t, goBuild)
	next := newBuild(t, nextVersion, goBuild, nil)
	active := func() Installed {
		t.Helper()
		view, err := (Motor{}).Active(p.root)
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	first := active().Generation
	if err := errors.Join(p.update(Motor{}, next), (Motor{}).Confirm(p.root)); err != nil {
		t.Fatal(err)
	}
	if version, date, err := (Motor{}).Previous(p.root, true); version != installedVersion || date == "" || err != nil {
		t.Fatal(version, date, err)
	}
	if got := active(); got.Generation != first {
		t.Fatal("no ha vuelto", got)
	}
	installer, _ := stagePublished(t, p.root, next)
	if !p.exists("staging", "pending.json") {
		t.Fatal("no la ofrece")
	}
	if code, err := installer.Apply(p.root); code != 10 || err != nil {
		t.Fatal(code, err)
	}
	if got := active(); got.Version != nextVersion || !p.exists("boot-pending.json") {
		t.Fatal("no está a prueba", got)
	}
	if restored, err := (Motor{}).Rollback(p.root, true); !restored || err != nil {
		t.Fatal(restored, err)
	}
	if got := active(); got.Generation != first {
		t.Fatal("no ha vuelto a la suya", got)
	}
	stagePublished(t, p.root, next)
	if p.exists("staging", "pending.json") {
		t.Fatal("ofrece la que ya falló")
	}
}
