package updates

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const (
	installedVersion = "0.0.989"
	nextVersion      = "0.0.990"
)

var (
	firstGeneration = strings.Repeat("a", 32)
	opaque          = []byte("disposable opaque data")
)

// engine reproduce lo que el instalador de Rust garantiza, sin transacciones.
type engine struct {
	view, previous  Installed
	calls           []string
	manifestVersion string
	older           string
	manifestEngine  uint32
	extra           uint64
	errUpdate       error
	errConfirm      error
	errBoot         error
	attempts        int
	errRegistration error
	errAdopt        func() error
	restored        bool
	rejected        []bool
	notes           []string
}

const packageManifest = `{"files":[{"size":5}]}`

func (e *engine) call(name string)                     { e.calls = append(e.calls, name) }
func (e *engine) OpenRoot(root string) (string, error) { return root, nil }
func (e *engine) Active(string) (Installed, error)     { return e.view, nil }

// Boot reproduce la tabla del instalador: a los tres arranques sin abrir, la
// anterior; sin ella, reparar.
func (e *engine) Boot(root string) (Start, error) {
	e.call("boot")
	if e.errBoot != nil {
		return Start{}, e.errBoot
	}
	trial, err := pathExists(filepath.Join(root, "boot-pending.json"))
	if err != nil {
		return Start{}, err
	}
	if trial && e.attempts >= 3 {
		restored, err := e.Rollback(root, true)
		if err != nil {
			return Start{}, err
		}
		if !restored {
			return Start{Action: "repair", Reason: "Falló el arranque; ejecuta Reparar"}, nil
		}
		trial = false
	}
	return Start{Action: "start", Generation: e.view.Generation, Trial: trial}, nil
}
func (e *engine) Previous(_ string, back bool) (string, string, error) {
	if back {
		e.call("back")
	}
	return e.older, "3 de noviembre de 2026", nil
}
func (e *engine) Started(string, string) error { e.attempts++; return nil }
func (e *engine) Closed(string, string) error  { e.call("closed"); e.attempts--; return nil }
func (e *engine) Opened(root, _ string) error  { return e.Confirm(root) }
func (e *engine) Confirm(root string) error {
	e.call("confirm")
	if e.errConfirm != nil {
		return e.errConfirm
	}
	return os.Remove(filepath.Join(root, "boot-pending.json"))
}
func (e *engine) Rollback(root string, reject bool) (bool, error) {
	e.call("rollback")
	e.rejected = append(e.rejected, reject)
	if !e.restored {
		return false, nil
	}
	if reject {
		status := `{"rejectedVersion":"` + e.view.Version + `"}`
		if err := os.WriteFile(filepath.Join(root, "update-status.json"), []byte(status), 0o600); err != nil {
			return false, err
		}
	}
	e.view = e.previous
	return true, os.Remove(filepath.Join(root, "boot-pending.json"))
}
func (e *engine) SyncRegistration(string) error { e.call("register"); return e.errRegistration }
func (e *engine) AdoptRecordings(string, string) error {
	e.call("adopt")
	return e.errAdopt()
}
func (e *engine) LogOnce(_, note string) {
	if !slices.Contains(e.notes, note) {
		e.notes = append(e.notes, note)
	}
}
func (e *engine) Expand(_, _, _, destination, channel string) (Installed, []uint64, error) {
	e.call("expand")
	if err := os.MkdirAll(destination, 0o700); err != nil {
		return Installed{}, nil, err
	}
	err := os.WriteFile(filepath.Join(destination, "manifest.json"), []byte(packageManifest), 0o600)
	return Installed{Version: e.manifestVersion, Channel: channel, Engine: e.manifestEngine}, []uint64{5}, err
}
func (e *engine) RemoveOwnedTree(_, path string) error { return os.RemoveAll(path) }
func (e *engine) Update(root, _ string, offer Offer) error {
	e.call("update")
	if e.errUpdate != nil {
		return e.errUpdate
	}
	e.previous = e.view
	e.view.Generation, e.view.Version = strings.Repeat("b", 32), offer.Version
	return os.WriteFile(filepath.Join(root, "boot-pending.json"), []byte("{}"), 0o600)
}

func write(t *testing.T, path string, raw []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

type installation struct {
	*Installer
	root   string
	engine *engine
}

// install deja en disco una generación 0.0.989 con datos que no se pueden tocar.
func install(t *testing.T) installation {
	t.Helper()
	root := t.TempDir()
	data := filepath.Join(root, "generations", firstGeneration, "data")
	write(t, filepath.Join(data, "opaque.bin"), opaque)
	write(t, filepath.Join(root, ".vantare-native"), []byte("offline-candidate-v1"))
	write(t, filepath.Join(root, "state.json"), []byte("state"))
	e := &engine{
		view:            Installed{Generation: firstGeneration, Data: data, Version: installedVersion, Channel: "beta", Engine: 2},
		manifestVersion: nextVersion, manifestEngine: 2, restored: true,
		errAdopt: func() error { return nil },
	}
	return installation{&Installer{
		Engine: e, Channel: "beta",
		Signal:      func(string, string) error { return nil },
		OfferRepair: func() error { e.call("repair"); return nil },
	}, root, e}
}

func (i installation) path(parts ...string) string {
	return filepath.Join(append([]string{i.root}, parts...)...)
}

func (i installation) preserved(t *testing.T) {
	t.Helper()
	for path, want := range map[string][]byte{
		i.path("state.json"): []byte("state"),
		i.path("generations", firstGeneration, "data", "opaque.bin"): opaque,
	} {
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s: %q %v", path, got, err)
		}
	}
	if i.engine.view.Version != installedVersion || slices.Contains(i.engine.calls, "update") && i.engine.errUpdate == nil {
		t.Fatalf("se cambió la versión: %v", i.engine.calls)
	}
}

func (i installation) status(t *testing.T) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(i.path("update-status.json"))
	if err != nil {
		t.Fatal(err)
	}
	var status map[string]any
	if err := json.Unmarshal(raw, &status); err != nil {
		t.Fatal(err)
	}
	return status
}

// serve publica version con un paquete de prueba y enchufa el feed al instalador.
func (i installation) serve(t *testing.T, delta uint64, version string, releases ...string) *server {
	t.Helper()
	verify, key := authority(t)
	pkg := []byte("package " + version)
	offer := hubOffer(version, pkg)
	offer.ExpandedBytes = uint64(len(packageManifest)) + 5 + delta
	s := newServer(t)
	s.publish(t, key, offer, pkg, releases...)
	i.Feed = s.feed(verify)
	return s
}

func requests(versions ...string) []string {
	paths := []string{listPath}
	for _, version := range versions {
		paths = append(paths, assetPath(version, manifestName))
	}
	if len(versions) > 0 {
		paths = append(paths, assetPath(versions[len(versions)-1], packageName))
	}
	return paths
}

// stage_publishes_only_after_the_extracted_total_matches_the_signed_offer y
// qa_chain_publishes_nothing_when_the_expanded_total_differs
func TestStagePublishesOnlyAVerifiedPackage(t *testing.T) {
	for _, tc := range []struct {
		name     string
		extra    uint64
		packaged string
		engine   uint32
		good     bool
	}{
		{"igual", 0, nextVersion, 2, true},
		{"un byte de más", 1, nextVersion, 2, false},
		{"otra versión dentro", 0, "0.0.991", 2, false},
		{"motor anterior", 0, nextVersion, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := install(t)
			i.engine.manifestVersion, i.engine.manifestEngine = tc.packaged, tc.engine
			i.serve(t, tc.extra, nextVersion, nextVersion)
			err := i.Stage(context.Background(), i.root)
			if (err == nil) != tc.good {
				t.Fatal(err)
			}
			i.preserved(t)
			entries, err := os.ReadDir(i.path("staging"))
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), "check-") {
					t.Fatal("quedó la carpeta de comprobación")
				}
			}
			if !tc.good {
				requireAbsent(t, i.path("staging", "pending.json"))
				requireAbsent(t, i.path("update-status.json"))
				return
			}
			pending, err := os.ReadFile(i.path("staging", "pending.json"))
			if err != nil {
				t.Fatal(err)
			}
			if offer, err := i.Feed.Verify(pending); err != nil || offer.Version != nextVersion {
				t.Fatal(offer, err)
			}
			status := i.status(t)
			if status["state"] != "ready" || status["version"] != nextVersion || status["notes"] == "" || status["rejectedVersion"] != nil {
				t.Fatal(status)
			}
		})
	}
}

// qa_chain_offers_nothing_at_or_below_the_installed_version
func TestNothingNewIsReportedAsCurrent(t *testing.T) {
	i := install(t)
	s := i.serve(t, 0, nextVersion, installedVersion, "0.0.988")
	if err := i.Stage(context.Background(), i.root); err != nil {
		t.Fatal(err)
	}
	if got := s.requests(); !slices.Equal(got, requests()) {
		t.Fatal(got)
	}
	requireAbsent(t, i.path("staging", "pending.json"))
	raw, err := os.ReadFile(i.path("update-status.json"))
	want := "{\n  \"message\": \"Estás al día\",\n  \"notes\": \"\",\n  \"rejectedVersion\": null,\n  \"schema\": 1,\n  \"state\": \"current\",\n  \"version\": \"0.0.989\"\n}"
	if err != nil || string(raw) != want {
		t.Fatalf("%s %v", raw, err)
	}
}

// apply_honours_a_qa_signed_pending_only_in_the_isolated_qa_build (rama de
// distribución) y apply_rejects_legacy_pending_without_mutating_installation_or_data
func TestApplyRejectsUntrustedPending(t *testing.T) {
	offer := hubOffer(nextVersion, []byte("zip"))
	current := hubOffer(installedVersion, []byte("zip"))
	legacy := map[string]any{
		"schema": 1, "product": "vantare-native", "channel": "beta", "version": nextVersion,
		"url": strings.Replace(offer.URL, "hub-beta-v", "native-beta-v", 1), "sha256": offer.SHA256, "notes": "",
	}
	verify, key := authority(t)
	for name, tc := range map[string]struct {
		pending []byte
		verify  func([]byte) ([]byte, error)
	}{
		"clave TEST en distribución": {qaSigned(t, current), NewFeed().verify},
		"antigua":                    {envelope(t, key, encode(t, legacy)), verify},
		"demasiado grande":           {bytes.Repeat([]byte(" "), documentLimit+1), verify},
		"incompleta":                 {envelope(t, key, encode(t, offer))[:40], verify},
	} {
		t.Run(name, func(t *testing.T) {
			i := install(t)
			i.Feed = Feed{verify: tc.verify}
			pending := i.path("staging", "pending.json")
			archive := i.path("staging", offer.SHA256+".zip")
			write(t, pending, tc.pending)
			write(t, archive, []byte("preserve staged archive"))
			if code, err := i.Apply(i.root); err == nil || code != 1 {
				t.Fatal(code, err)
			}
			i.preserved(t)
			for path, want := range map[string][]byte{pending: tc.pending, archive: []byte("preserve staged archive")} {
				if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
					t.Fatalf("%s: %v", path, err)
				}
			}
			requireAbsent(t, i.path("update-status.json"))
		})
	}
}

// staging_989_then_setup_989_is_obsolete_at_next_start y
// qa_chain_a_pending_left_after_apply_never_applies_twice; además, lo alterado o
// incompleto no llega al instalador.
func TestApplyInstallsOnlyANewerIntactPackage(t *testing.T) {
	for _, tc := range []struct {
		name, version, archive string
		booting                bool
		update                 error
		code                   int
		keepPending            bool
	}{
		{name: "más nueva", version: nextVersion, archive: "zip", code: 10},
		{name: "ya instalada", version: installedVersion, archive: "zip"},
		{name: "más antigua", version: "0.0.988", archive: "zip"},
		{name: "arranque sin confirmar", version: "0.0.991", archive: "zip", booting: true},
		{name: "alterada", version: nextVersion, archive: "zop", code: 1, keepPending: true},
		{name: "cortada", version: nextVersion, archive: "zi", code: 1, keepPending: true},
		{name: "más larga", version: nextVersion, archive: "zip!", code: 1, keepPending: true},
		{name: "sin paquete", version: nextVersion, code: 1, keepPending: true},
		{name: "falla el instalador", version: nextVersion, archive: "zip", update: errors.New("corte"), code: 1, keepPending: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := install(t)
			verify, key := authority(t)
			i.Feed, i.engine.errUpdate = Feed{verify: verify}, tc.update
			offer := hubOffer(tc.version, []byte("zip"))
			pending := i.path("staging", "pending.json")
			write(t, pending, envelope(t, key, encode(t, offer)))
			if tc.archive != "" {
				write(t, i.path("staging", offer.SHA256+".zip"), []byte(tc.archive))
			}
			if tc.booting {
				write(t, i.path("boot-pending.json"), []byte("{}"))
			}
			code, err := i.Apply(i.root)
			if code != tc.code || (err != nil) != (tc.code == 1) {
				t.Fatal(code, err)
			}
			if _, err := os.Stat(pending); (err == nil) != tc.keepPending {
				t.Fatal("pending:", err)
			}
			if tc.code != 10 {
				i.preserved(t)
			} else if i.engine.view.Version != nextVersion {
				t.Fatal(i.engine.view)
			}
			if tc.update == nil && tc.code != 10 && slices.Contains(i.engine.calls, "update") {
				t.Fatal("llegó al instalador")
			}
		})
	}
}

// qa_chain_stages_applies_and_confirms_a_signed_update,
// qa_chain_takes_a_to_b_to_c_and_each_starts_from_the_confirmed_data,
// qa_chain_rollback_rejects_the_version_and_never_offers_it_again,
// qa_chain_after_a_rejected_c_offers_only_the_newest_valid_version y
// qa_chain_never_offers_a_rejected_c_again_after_a_setup_repair
func TestChainAcrossVersions(t *testing.T) {
	i := install(t)
	hop := func(version string, announced, asked []string) {
		t.Helper()
		i.engine.manifestVersion = version
		s := i.serve(t, 0, version, announced...)
		if err := i.Stage(context.Background(), i.root); err != nil {
			t.Fatal(err)
		}
		if got := s.requests(); !slices.Equal(got, asked) {
			t.Fatal(got)
		}
		if code, err := i.Apply(i.root); code != 10 || err != nil {
			t.Fatal(code, err)
		}
		requireAbsent(t, i.path("staging", "pending.json"))
		if i.engine.view.Version != version {
			t.Fatal(i.engine.view)
		}
	}
	hop(nextVersion, []string{nextVersion}, requests(nextVersion))
	if err := i.engine.Confirm(i.root); err != nil {
		t.Fatal(err)
	}
	hop("0.0.991", []string{"0.0.991"}, requests("0.0.991"))
	if restored, err := i.engine.Rollback(i.root, true); !restored || err != nil {
		t.Fatal(err)
	}
	// La misma versión rechazada no se vuelve a pedir, y el estado se conserva.
	s := i.serve(t, 0, "0.0.991", "0.0.991")
	if err := i.Stage(context.Background(), i.root); err != nil {
		t.Fatal(err)
	}
	if got := s.requests(); !slices.Equal(got, requests()) {
		t.Fatal(got)
	}
	requireAbsent(t, i.path("staging", "pending.json"))
	if status := i.status(t); status["rejectedVersion"] != "0.0.991" || status["state"] != nil {
		t.Fatal(status)
	}
	// Con una 0.0.993 sin oferta se prueba primero la mayor y después 0.0.992.
	hop("0.0.992", []string{"0.0.991", "0.0.992", "0.0.993"}, requests("0.0.993", "0.0.992"))
	if status := i.status(t); status["rejectedVersion"] != "0.0.991" || status["state"] != "ready" {
		t.Fatal(status)
	}
}

// qa_chain_a_nightly_root_never_asks_the_feed y los rechazos de active()
func TestStageRefusesOtherInstallations(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*Installed)
		want   string
	}{
		"nightly":        {func(v *Installed) { v.Channel = "nightly" }, "canal beta"},
		"sin activa":     {func(v *Installed) { v.Generation = "" }, "Falta instalación activa"},
		"sin manifiesto": {func(v *Installed) { v.Version = "" }, "Falta manifiesto activo"},
		"motor 1":        {func(v *Installed) { v.Engine = 1 }, "Motor anterior"},
		"escapa":         {func(v *Installed) { v.Generation = ".." }, "generación inválida"},
	} {
		i := install(t)
		s := i.serve(t, 0, nextVersion, nextVersion)
		tc.change(&i.engine.view)
		err := i.Stage(context.Background(), i.root)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
		if len(s.requests()) != 0 {
			t.Errorf("%s: preguntó al feed", name)
		}
		requireAbsent(t, i.path("staging", "pending.json"))
	}
}

// qa_chain_a_cancelled_stage_asks_nothing_and_the_next_one_completes
func TestCancelledStageCompletesNextTime(t *testing.T) {
	i := install(t)
	s := i.serve(t, 0, nextVersion, nextVersion)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := i.Stage(cancelled, i.root); err != nil || len(s.requests()) != 0 {
		t.Fatal(err)
	}
	requireAbsent(t, i.path("staging", "pending.json"))
	requireAbsent(t, i.path("update-status.json"))
	if err := i.Stage(context.Background(), i.root); err != nil {
		t.Fatal(err)
	}
	if got := s.requests(); !slices.Equal(got, requests(nextVersion)) {
		t.Fatal(got)
	}
	// Con una oferta lista no se vuelve a preguntar.
	if err := i.Stage(context.Background(), i.root); err != nil || len(s.requests()) != 0 {
		t.Fatal(err)
	}
}

func TestGenerationChangeDuringCheckPublishesNothing(t *testing.T) {
	i := install(t)
	i.serve(t, 0, nextVersion, nextVersion)
	inner := i.Feed.fetch
	i.Feed.fetch = func(ctx context.Context, offer Offer, target string) error {
		i.engine.view.Generation = strings.Repeat("c", 32)
		return inner(ctx, offer, target)
	}
	if err := i.Stage(context.Background(), i.root); err == nil || !strings.Contains(err.Error(), "cambió") {
		t.Fatal(err)
	}
	requireAbsent(t, i.path("staging", "pending.json"))
	requireAbsent(t, i.path("update-status.json"))
}

// the_session_brings_its_recordings_waits_its_turn_and_never_fails
func TestAdoptionWaitsItsTurnAndNeverFails(t *testing.T) {
	i := install(t)
	source := i.path("generations", firstGeneration, "data", "hub", "recordings")
	nothing := func(time.Duration) { t.Fatal("no había que esperar") }
	i.adoptRecordings(i.root, source, nothing) // no existe
	write(t, filepath.Join(source, "recording-status.json"), []byte("{}"))
	i.adoptRecordings(i.root, source, nothing)
	if len(i.engine.calls) != 0 {
		t.Fatal("recorrió la instalación sin nada que traer")
	}
	write(t, filepath.Join(source, "series-1-1.duckdb"), []byte("recording"))
	busy := 3
	i.engine.errAdopt = func() error {
		if busy > 0 {
			busy--
			return ErrBusy
		}
		return nil
	}
	waits := 0
	i.adoptRecordings(i.root, source, func(pause time.Duration) {
		waits++
		if pause != 50*time.Millisecond {
			t.Fatal(pause)
		}
	})
	if waits != 3 || len(i.engine.notes) != 0 {
		t.Fatal(waits, i.engine.notes)
	}
	i.engine.errAdopt = func() error { return ErrBusy }
	waits = 0
	i.adoptRecordings(i.root, source, func(time.Duration) { waits++ })
	if waits != adoptionWaits || len(i.engine.notes) != 1 || !strings.Contains(i.engine.notes[0], "no se han traído") {
		t.Fatal(waits, i.engine.notes)
	}
	i.engine.notes = nil
	i.engine.errAdopt = func() error { return errors.New("rechazo") }
	for range 2 {
		i.adoptRecordings(i.root, source, nothing)
	}
	if len(i.engine.notes) != 1 {
		t.Fatal(i.engine.notes)
	}
}

// waits ejecuta el bucle del feed con un reloj falso hasta la espera número until.
func waits(until int, check func() error, during func(int)) []time.Duration {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var asked []time.Duration
	followFeed(ctx, check, func(_ context.Context, pause time.Duration) {
		asked = append(asked, pause)
		during(len(asked))
		if len(asked) >= until {
			cancel()
		}
	})
	return asked
}

// the_first_feed_check_retries_soon_only_while_the_installation_lock_is_busy
func TestFirstCheckRetriesOnlyWhileBusy(t *testing.T) {
	i := install(t)
	i.serve(t, 0, nextVersion) // sin publicaciones
	check := func() error { return i.Stage(context.Background(), i.root) }
	hold := func() *os.File {
		f, err := ExclusiveFile(i.path(".operation.lock"))
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	const first, second, third, period = 30 * time.Second, time.Minute, 2 * time.Minute, 6 * time.Hour
	held := hold()
	got := waits(4, check, func(count int) {
		switch count {
		case 1:
			requireAbsent(t, i.path("update-status.json"))
		case 2:
			held.Close()
		case 3:
			i.status(t)
			held = hold()
		}
	})
	if !slices.Equal(got, []time.Duration{first, second, period, period}) {
		t.Fatal(got)
	}
	if got := waits(5, check, func(int) {}); !slices.Equal(got, []time.Duration{first, second, third, period, period}) {
		t.Fatal(got)
	}
	held.Close()
	// Un «archivo en uso» ajeno al cerrojo no reintenta.
	foreign := func() error { return windows.ERROR_SHARING_VIOLATION }
	if got := waits(2, foreign, func(int) {}); !slices.Equal(got, []time.Duration{period, period}) {
		t.Fatal(got)
	}
	// Tampoco un cerrojo que falla por otra causa.
	if err := os.Remove(i.path(".operation.lock")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(i.path(".operation.lock"), 0o700); err != nil {
		t.Fatal(err)
	}
	if check() == nil {
		t.Fatal("el cerrojo es una carpeta")
	}
	if got := waits(2, check, func(int) {}); !slices.Equal(got, []time.Duration{period, period}) {
		t.Fatal(got)
	}
}

// El hilo del feed termina al pedir el cierre, también en mitad de su espera.
func TestFeedWorkerCloses(t *testing.T) {
	i := install(t)
	i.serve(t, 0, nextVersion, installedVersion)
	worker := i.StartFeed(i.root)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(i.path("update-status.json")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("el feed no consultó")
		}
	}
	if done, err := worker.PollShutdown(); done || err != nil {
		t.Fatal(done, err)
	}
	worker.RequestShutdown()
	select {
	case <-worker.done:
	case <-time.After(5 * time.Second):
		t.Fatal("el feed no termina")
	}
	if done, err := worker.PollShutdown(); !done || err != nil {
		t.Fatal(done, err)
	}
	worker.ForceOnExit()
}

func TestCheckedPathRejections(t *testing.T) {
	root := t.TempDir()
	for _, bad := range []string{"", " ", `C:\`, `\\servidor\recurso\x`, filepath.Join(root, ".env.local", "x")} {
		if _, err := CheckedPath(bad); err == nil {
			t.Errorf("aceptó %q", bad)
		}
	}
	target := filepath.Join(root, "destino")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	junction := filepath.Join(root, "union")
	makeJunction(t, junction, target)
	if _, err := CheckedPath(filepath.Join(junction, "x")); err == nil {
		t.Error("atravesó una unión")
	}
}
