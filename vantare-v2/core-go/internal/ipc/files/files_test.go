package files

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0666); err != nil {
		t.Fatal(err)
	}
}

func wantContent(t *testing.T, path, text string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != text {
		t.Errorf("%s: %q %v, se esperaba %q", filepath.Base(path), got, err, text)
	}
}

func TestFutureVersion(t *testing.T) {
	for _, c := range []struct {
		document    string
		kind        Kind
		unsupported bool
	}{
		{`{}`, Local, false}, {`{"version":1}`, Local, false},
		{`{"version":0}`, Local, true}, {`{"version":2}`, Local, true}, {`{"version":99}`, Local, true},
		{`{"version":"1"}`, InvalidInput, false}, {`{"version":1.0}`, InvalidInput, false}, {`{"version":-1}`, InvalidInput, false},
	} {
		var object map[string]json.RawMessage
		if err := json.Unmarshal([]byte(c.document), &object); err != nil {
			t.Fatal(err)
		}
		err := FutureVersion(object, "version", 1)
		var unsupported UnsupportedError
		if KindOf(err) != c.kind || errors.As(err, &unsupported) != c.unsupported {
			t.Errorf("%s: %v", c.document, err)
		}
	}
}

func TestDiagnosticsAndLimits(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "document.json")
	err := Save(path, []byte("four"), Replace, Options{Limit: 3})
	if KindOf(err) != InvalidInput || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "supera 3 bytes") {
		t.Errorf("escritura grande: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Error("se creó el documento rechazado")
	}
	write(t, path, "four")
	if _, err := Read(path, 3); KindOf(err) != InvalidInput {
		t.Errorf("lectura grande: %v", err)
	}
	environment := filepath.Join(dir, ".env.local")
	if _, err := Read(environment, 3); !errors.Is(err, ErrEnvironmentFile) {
		t.Errorf("lectura de entorno: %v", err)
	}
	if err := Save(environment, []byte("x"), Replace, DefaultOptions()); !errors.Is(err, ErrEnvironmentFile) {
		t.Errorf("escritura de entorno: %v", err)
	}
	write(t, filepath.Join(dir, "file"), "no es una carpeta")
	blocked := filepath.Join(dir, "file", "document.json")
	if err := Save(blocked, []byte("x"), Replace, DefaultOptions()); err == nil || !strings.Contains(err.Error(), blocked) {
		t.Errorf("destino imposible: %v", err)
	}
	err = Save(path, []byte("new"), Observed(nil), DefaultOptions())
	if !KindOf(err).IsConflict() || !strings.Contains(err.Error(), path) {
		t.Errorf("conflicto: %v", err)
	}
	wantContent(t, path, "four")
	if KindOf(ErrBusy).IsConflict() {
		t.Error("ocupado no es un conflicto")
	}
}

func TestFailedReplacementKeepsOriginalAndBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "layout.json")
	options := Options{Limit: MaxDocument, Backup: true}
	if err := Save(path, []byte("old"), Observed(nil), options); err != nil {
		t.Fatal(err)
	}
	injected := errors.New("fallo inyectado")
	err := persist(path, []byte("new"), Observed([]byte("old")), options, func() error { return injected })
	if !errors.Is(err, injected) {
		t.Fatalf("fallo: %v", err)
	}
	wantContent(t, path, "old")
	wantContent(t, path+".bak", "old")
	err = persist(path, []byte("new"), Observed([]byte("old")), options, func() error {
		return os.WriteFile(path, []byte("external"), 0666)
	})
	if !KindOf(err).IsConflict() {
		t.Fatalf("edición externa: %v", err)
	}
	wantContent(t, path, "external")
	if temps, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(temps) != 0 {
		t.Errorf("temporales: %v", temps)
	}
}

func TestOrphansAndLock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "document.json")
	orphan := path + ".123.4.tmp"
	kept := []string{path + ".user.tmp", filepath.Join(dir, "another.json.123.4.tmp")}
	for _, temp := range append(kept, orphan) {
		write(t, temp, "temporary")
	}
	if err := Save(path, []byte("one"), Observed(nil), DefaultOptions()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(orphan); !errors.Is(err, os.ErrNotExist) {
		t.Error("queda el huérfano")
	}
	for _, temp := range kept {
		wantContent(t, temp, "temporary")
	}
	if _, err := os.Stat(path + ".bak"); !errors.Is(err, os.ErrNotExist) {
		t.Error("copia no pedida")
	}
	lock, err := openLock(path, path, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(path, []byte("two"), Observed([]byte("one")), DefaultOptions()); !errors.Is(err, ErrBusy) {
		t.Errorf("con el bloqueo tomado: %v", err)
	}
	wantContent(t, path, "one")
	// Replace espera al otro escritor en lugar de rendirse.
	done := make(chan error)
	go func() { done <- Save(path, []byte("three"), Replace, DefaultOptions()) }()
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	wantContent(t, path, "three")
}

// Dos escritores que leen y guardan a la vez no se pisan: cada incremento o se
// guarda o se rechaza, y un lector abierto no impide reemplazar.
func TestTwoWritersNeverLoseAnUpdate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "counter")
	write(t, path, "0")
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for done := 0; done < 10; {
				data, err := Read(path, 100)
				if err != nil {
					continue // el reemplazo en curso puede negar la apertura
				}
				n, err := strconv.Atoi(string(data))
				if err != nil {
					t.Errorf("lectura a medias: %q", data)
					return
				}
				switch err := Save(path, []byte(strconv.Itoa(n+1)), Observed(data), DefaultOptions()); {
				case err == nil:
					done++
				case KindOf(err) != Conflict && KindOf(err) != Busy:
					t.Errorf("guardado: %v", err)
					return
				}
			}
		})
	}
	wg.Wait()
	wantContent(t, path, "40")
}

func TestOpenReaderDoesNotBlockReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status.json")
	write(t, path, "old")
	reader, err := open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if err := Save(path, []byte("new"), Replace, DefaultOptions()); err != nil {
		t.Fatalf("con un lector abierto: %v", err)
	}
	wantContent(t, path, "new")
}

// Un antivirus o una copia abren el documento sin compartir el borrado: guardar
// espera a que lo suelten, y si no lo sueltan falla sin tocarlo.
func TestABriefHolderDoesNotLoseTheSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "document.json")
	write(t, path, "old")
	holder, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan error, 1)
	time.AfterFunc(30*time.Millisecond, func() { released <- holder.Close() })
	if err := Save(path, []byte("new"), Observed([]byte("old")), DefaultOptions()); err != nil {
		t.Fatalf("ocupado un momento: %v", err)
	}
	wantContent(t, path, "new")
	if err := <-released; err != nil {
		t.Fatal(err)
	}
}

func broken([]byte) ([]byte, error) { return nil, NewFailure(InvalidInput, "invalid fixture") }
func none() []byte                  { return nil }

func TestQuarantine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	options := DefaultOptions()
	const damaged = "{ damaged \xff"
	write(t, path, damaged)
	write(t, path+".invalid", "older corruption")
	for range 2 {
		opened := OpenOrQuarantine(path, options, broken, none)
		if opened.Value != nil || !strings.Contains(opened.Warning, ".1.invalid") || string(opened.Observed) != damaged {
			t.Fatalf("apertura: %+v", opened)
		}
		wantContent(t, path, damaged)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 4 { // original, bloqueo y dos copias
		t.Errorf("entradas: %v", entries)
	}
	wantContent(t, path+".invalid", "older corruption")
	wantContent(t, path+".1.invalid", damaged)
	opened := OpenOrQuarantine(path, options, broken, none)
	write(t, path, "external")
	if err := Save(path, []byte("new"), Observed(opened.Observed), options); KindOf(err) != Conflict {
		t.Errorf("tras editar fuera: %v", err)
	}
	wantContent(t, path, "external")
}

func TestProtectedDocumentsAreNeverOverwritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	options := Options{Limit: 4}
	write(t, path, "v99")
	future := func([]byte) ([]byte, error) { return nil, UnsupportedError{"future version"} }
	protected := func(opened Doc[[]byte]) {
		t.Helper()
		if opened.Warning == "" || opened.Observed != nil {
			t.Fatalf("apertura: %+v", opened)
		}
		if err := Save(path, []byte("new"), Observed(opened.Observed), options); err == nil {
			t.Fatal("se sobrescribió")
		}
		if _, err := os.Stat(path + ".invalid"); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("se archivó")
		}
	}
	protected(OpenOrQuarantine(path, options, future, none))
	// Sin bloqueo no se puede archivar: el original queda protegido.
	lock, err := openLock(path, path, true)
	if err != nil {
		t.Fatal(err)
	}
	opened := OpenOrQuarantine(path, options, broken, none)
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	protected(opened)
	// Ni uno demasiado grande para leerlo.
	write(t, path, "12345")
	protected(OpenOrQuarantine(path, options, broken, none))
	wantContent(t, path, "12345")
}
