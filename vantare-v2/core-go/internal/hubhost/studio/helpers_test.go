package studio

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"vantare/core/internal/hubhost/filestest"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/services"
)

// disk es el escritor común real (cerrojos, comparación y reemplazo).
type disk struct{}

func (disk) ReadOptional(path string, limit int64) ([]byte, error) {
	return files.ReadOptional(path, uint64(limit))
}

func (disk) Save(path string, data, expected []byte, o module.SaveOptions) error {
	err := files.Save(path, data, files.Observed(expected),
		files.Options{Limit: uint64(o.Limit), Backup: o.Backup, SiblingBase: o.LockBase})
	switch {
	case err == nil:
		return nil
	case files.KindOf(err) == files.Conflict:
		return module.ErrFileConflict
	case files.KindOf(err) == files.Busy:
		return module.ErrFileBusy
	}
	return err
}

func (disk) Open(string, int64, func([]byte) error) ([]byte, string) { return nil, "" }

var (
	pro  = plan(ipc.CatalogAccessPro)
	free = plan(ipc.CatalogAccessFree)
)

func plan(a ipc.CatalogAccess) *ipc.CatalogAccess { return &a }

func oneMonitor() []Monitor { return []Monitor{{0, 0, 1920, 1080, true}} }

func leftMonitor() []Monitor { return []Monitor{{-1920, 0, 1920, 1080, true}} }

func twoMonitors() []Monitor {
	return []Monitor{{0, 0, 1920, 1080, true}, {1920, 0, 2560, 1440, false}}
}

func noMonitors() []Monitor { return nil }

const fixtureBytes = `{"version":1,"instances":[{"id":"widget-1","x":48.5,"y":62.0,"settings":{"kind":"standings","private":{"a":  1.00}},"geometry":{"size":{"width":338.0,"height":304.0},"aspectLocked":true},"future":{"path":"C:/Users/private"}}],"futureRoot":{"x":  2.50}}`

// studioAt edita un archivo nuevo con content; "" no lo crea.
func studioAt(t testing.TB, content string) (*Module, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "layout.json")
	if content != "" {
		write(t, path, []byte(content))
	}
	// Sin fsync; las pruebas de conflicto y cerrojo usan disk.
	m := New(&filestest.Files{}, path)
	m.Monitors = oneMonitor
	return m, path
}

func fixture(t testing.TB) (*Module, string) { return studioAt(t, fixtureBytes) }

func write(t testing.TB, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func contents(t testing.TB, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func unchanged(t testing.TB, path, want string) {
	t.Helper()
	if got := contents(t, path); got != want {
		t.Fatalf("el archivo cambió:\n%s\n%s", want, got)
	}
}

func layout(t testing.TB, path string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(contents(t, path)), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func replace(t testing.TB, path string, document any) string {
	t.Helper()
	data := marshal(t, document)
	write(t, path, []byte(data))
	return data
}

func marshal(t testing.TB, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func tree(t testing.TB, data string) any {
	t.Helper()
	var out any
	if err := json.Unmarshal([]byte(data), &out); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	return out
}

// same compara como JSON un valor de Go con un literal.
func same(t testing.TB, got any, want string, label ...any) {
	t.Helper()
	if a, b := tree(t, marshal(t, got)), tree(t, want); !reflect.DeepEqual(a, b) {
		t.Fatalf("%v\nquiero %s\ntengo  %s", label, want, marshal(t, got))
	}
}

// at sigue una ruta de claves e índices.
func at(v any, path ...any) any {
	for _, step := range path {
		switch key := step.(type) {
		case string:
			m, _ := v.(map[string]any)
			v = m[key]
		case int:
			l, _ := v.([]any)
			v = nil
			if key < len(l) {
				v = l[key]
			}
		}
	}
	return v
}

func object0(t testing.TB, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("no es un objeto: %v", v)
	}
	return m
}

func list(t testing.TB, v any) []any {
	t.Helper()
	l, ok := v.([]any)
	if !ok {
		t.Fatalf("no es una lista: %v", v)
	}
	return l
}

func hash(data string) string { return services.ContentHash([]byte(data)) }

// Las órdenes, escritas como las manda la interfaz.

func visibility(id string, visible bool) Edit {
	return Edit{Op: "visibility", ID: id, Visible: visible}
}
func add(kind WidgetKind) Edit { return Edit{Op: "add", Kind: kind} }
func addAt(kind WidgetKind, x, y float64) Edit {
	return Edit{Op: "add", Kind: kind, At: &Point{Coordinate(x), Coordinate(y)}}
}
func duplicate(id string) Edit { return Edit{Op: "duplicate", ID: id} }
func remove(id string) Edit    { return Edit{Op: "remove", ID: id} }

var (
	undo = Edit{Op: "undo"}
	redo = Edit{Op: "redo"}
)

func decode[T any](t testing.TB, data string) *T {
	t.Helper()
	out := new(T)
	if err := module.Decode([]byte(data), out); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	return out
}

func instance(t testing.TB, id, patch string) Edit {
	t.Helper()
	return Edit{Op: "instance", ID: id, Patch: decode[InstancePatch](t, patch)}
}

func setting(t testing.TB, patch string) Edit {
	t.Helper()
	return instance(t, "widget-1", `{"field":"settings","value":`+patch+`}`)
}

func frequencyEdit(t testing.TB, hz string) Edit {
	t.Helper()
	return instance(t, "widget-1", `{"field":"frequency","value":`+hz+`}`)
}

func geometry(t testing.TB, change string) Edit {
	t.Helper()
	return Edit{Op: "geometry", ID: "widget-1", Change: decode[GeometryChange](t, change)}
}

func canvas(t testing.TB, choice string) Edit {
	t.Helper()
	return Edit{Op: "canvas", Canvas: decode[CanvasChoice](t, choice)}
}

// apply exige que la orden salga bien.
func apply(t testing.TB, m *Module, e Edit, revision string, access *ipc.CatalogAccess) View {
	t.Helper()
	view, _, err := m.Edit(e, revision, access)
	if err != nil {
		t.Fatalf("%s: %v", e.Op, err)
	}
	return view
}

// refused exige el fallo de esa clase.
func refused(t testing.TB, m *Module, e Edit, revision string, access *ipc.CatalogAccess, kind string) {
	t.Helper()
	_, _, err := m.Edit(e, revision, access)
	failed(t, err, kind)
}

func failed(t testing.TB, err error, kind string) {
	t.Helper()
	var failure *module.Error
	if !errors.As(err, &failure) || failure.Kind != kind {
		t.Fatalf("quiero %s, tengo %v", kind, err)
	}
}

// native lee un fichero del árbol de Rust.
func native(t testing.TB, path string) string {
	t.Helper()
	data, err := os.ReadFile("../../../../native/" + path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// generated lee una constante de los tipos que Rust genera para la interfaz.
func generated[T any](t testing.TB, name string) T {
	t.Helper()
	data, err := os.ReadFile("../../../../hub-web/src/contract/generated/studio.ts")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, found := strings.Cut(string(data), "export const "+name+" = ")
	line, _, ended := strings.Cut(rest, " as const;")
	var out T
	if !found || !ended {
		t.Fatal("sin constante " + name)
	}
	if err := json.Unmarshal([]byte(line), &out); err != nil {
		t.Fatal(name, err)
	}
	return out
}
