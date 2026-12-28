package acc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"
)

func toUTF16(text string, bom bool) []byte {
	if bom {
		text = "\ufeff" + text
	}
	var out []byte
	for _, unit := range utf16.Encode([]rune(text)) {
		out = binary.LittleEndian.AppendUint16(out, unit)
	}
	return out
}

// config en una carpeta temporal; nil: ACC abierto alguna vez pero sin archivo.
func setupFile(t *testing.T, content []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "broadcasting.json")
	if content != nil {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func contents(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return b
}

// other hace de contraseña puesta por otro programa.
const other = "ajena"

func foreign(port int) string {
	return fmt.Sprintf(`{"updListenerPort":%d,%q:%q}`, port, passwordKey, other)
}

const off = "{\n    \"updListenerPort\": 0,\n    \"connectionPassword\": \"\",\n    \"commandPassword\": \"\",\n    \"otro\": {\"ñ\": [1, 2]}\n}"

func TestEnableKeepsEncodingAndUnknownFieldsAndDisableRestoresTheOriginal(t *testing.T) {
	for name, original := range map[string][]byte{
		"utf16 con BOM":       toUTF16(off, true),
		"utf16 sin BOM":       toUTF16(off, false),
		"utf8":                []byte(off),
		"utf8 con BOM":        []byte("\ufeff" + off),
		"sin nuestros campos": toUTF16("{\r\n  \"otro\": 1\r\n}", true),
		"objeto vacío":        []byte("{}"),
		"archivo vacío":       {},
	} {
		path := setupFile(t, original)
		if got := Inspect(path); got != (Setup{State: SetupOff, Port: true, Password: true}) {
			t.Fatal(name, got)
		}
		if err := Enable(path); err != nil {
			t.Fatal(name, err)
		}
		written := contents(t, path)
		config, err := parseConfig(written)
		if err != nil || config.port != 9000 || len(config.password) != 16 {
			t.Fatal(name, err, config.port, len(config.password))
		}
		if len(original) > 2 {
			isWide := bytes.HasPrefix(written, []byte{0xff, 0xfe}) || written[1] == 0
			wasWide := bytes.HasPrefix(original, []byte{0xff, 0xfe}) || original[1] == 0
			if isWide != wasWide || bytes.HasPrefix(written, original[:2]) != true {
				t.Fatal(name, "cambió la codificación")
			}
		}
		if name == "utf8" {
			// Solo cambian nuestros dos valores.
			want := bytes.Replace([]byte(off), []byte(`: 0,`), []byte(`: 9000,`), 1)
			want = bytes.Replace(want, []byte(`connectionPassword": ""`), []byte(`connectionPassword": "`+config.password+`"`), 1)
			if !bytes.Equal(written, want) {
				t.Fatalf("%q", written)
			}
		}
		if got := Inspect(path); got.State != SetupByVantare {
			t.Fatal(name, got)
		}
		if !bytes.Equal(contents(t, path+copySuffix), original) {
			t.Fatal(name, "sin copia del original")
		}
		if err := Disable(path); err != nil {
			t.Fatal(name, err)
		}
		if !bytes.Equal(contents(t, path), original) || contents(t, path+recordSuffix) != nil {
			t.Fatalf("%s: no vuelve el original: %q", name, contents(t, path))
		}
	}
}

func TestAMissingFileIsCreatedAndRemovedAgain(t *testing.T) {
	path := setupFile(t, nil)
	if err := Enable(path); err != nil {
		t.Fatal(err)
	}
	if config, err := parseConfig(contents(t, path)); err != nil || config.port != 9000 || config.password == "" {
		t.Fatal(err)
	}
	if err := Disable(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("sigue ahí", err)
	}
}

func TestWhatAnotherProgramSetIsKept(t *testing.T) {
	// Ya activado: no se escribe nada.
	ready := toUTF16(foreign(9123), true)
	path := setupFile(t, ready)
	if got := Inspect(path); got.State != SetupAlready {
		t.Fatal(got)
	}
	if err := Enable(path); err != nil {
		t.Fatal(err)
	}
	if err := Disable(path); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(contents(t, path), ready) || contents(t, path+copySuffix) != nil || contents(t, path+recordSuffix) != nil {
		t.Fatal("tocó un archivo ya activado")
	}
	// Solo falta uno: el otro se respeta.
	for _, c := range []struct{ in, port, password string }{
		{`{"updListenerPort":9123,"connectionPassword":""}`, "9123", ""},
		{foreign(0), "9000", other},
	} {
		path = setupFile(t, []byte(c.in))
		if err := Enable(path); err != nil {
			t.Fatal(err)
		}
		d, err := parseDocument(contents(t, path))
		password, _ := d.password()
		if err != nil || string(d.raw("updListenerPort")) != c.port || password == "" || c.password != "" && password != c.password {
			t.Fatalf("%s", contents(t, path))
		}
	}
}

func TestDisableAfterForeignChangesOnlyRemovesOurFields(t *testing.T) {
	path := setupFile(t, []byte(`{"otro":1}`))
	if err := Enable(path); err != nil {
		t.Fatal(err)
	}
	changed := bytes.Replace(contents(t, path), []byte(`"otro":1`), []byte(`"otro":2,"nuevo":true`), 1)
	if err := os.WriteFile(path, changed, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Disable(path); err != nil {
		t.Fatal(err)
	}
	if got := string(contents(t, path)); got != `{"otro":2,"nuevo":true}` {
		t.Fatal(got)
	}
	// Otro programa cambió la contraseña: esa se queda; el puerto nuestro, fuera.
	path = setupFile(t, []byte(off))
	if err := Enable(path); err != nil {
		t.Fatal(err)
	}
	d, _ := parseDocument(contents(t, path))
	if err := d.set(passwordKey, []byte(`"de otro"`)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, d.encode(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Disable(path); err != nil {
		t.Fatal(err)
	}
	want := bytes.Replace([]byte(off), []byte(`connectionPassword": ""`), []byte(`connectionPassword": "de otro"`), 1)
	if got := contents(t, path); !bytes.Equal(got, want) {
		t.Fatalf("%s", got)
	}
}

func TestAPreviousCopyIsNeverOverwritten(t *testing.T) {
	path := setupFile(t, []byte(off))
	if err := os.WriteFile(path+copySuffix, []byte("copia vieja"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Enable(path); err != nil {
		t.Fatal(err)
	}
	if string(contents(t, path+copySuffix)) != "copia vieja" || string(contents(t, path+copySuffix+"-2")) != off {
		t.Fatal("pisó la copia anterior")
	}
	if err := os.Remove(path + copySuffix + "-2"); err != nil {
		t.Fatal(err)
	}
	enabled := contents(t, path)
	var blocked BlockedError
	if err := Disable(path); !errors.As(err, &blocked) || string(blocked) != BlockedNoCopy {
		t.Fatal(err)
	}
	if !bytes.Equal(contents(t, path), enabled) {
		t.Fatal("tocó el archivo sin copia")
	}
}

func TestWhatCannotBeUnderstoodIsLeftAlone(t *testing.T) {
	readOnly := setupFile(t, []byte(off))
	if err := os.Chmod(readOnly, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(readOnly, 0o600) })
	folder := setupFile(t, nil)
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct{ path, why string }{
		"roto":              {setupFile(t, []byte(`{"updListenerPort":`)), BlockedUnreadable},
		"basura detrás":     {setupFile(t, []byte(`{"updListenerPort":0} x`)), BlockedUnreadable},
		"lista":             {setupFile(t, []byte(`[1]`)), BlockedUnreadable},
		"puerto de texto":   {setupFile(t, []byte(`{"updListenerPort":"9000"}`)), BlockedUnreadable},
		"contraseña número": {setupFile(t, []byte(`{"connectionPassword":1}`)), BlockedUnreadable},
		"campo repetido":    {setupFile(t, []byte(`{"updListenerPort":0,"updListenerPort":9}`)), BlockedUnreadable},
		"utf16 truncado":    {setupFile(t, toUTF16(off, true)[:11]), BlockedUnreadable},
		"sólo lectura":      {readOnly, BlockedReadOnly},
		"enorme":            {setupFile(t, bytes.Repeat([]byte(" "), maxConfigBytes+1)), BlockedTooLarge},
		"carpeta":           {folder, BlockedLink},
		"sin carpeta":       {filepath.Join(t.TempDir(), "Config", "broadcasting.json"), BlockedNoFolder},
	}
	target := setupFile(t, []byte(off))
	link := setupFile(t, nil)
	if err := os.Symlink(target, link); err != nil {
		t.Log("sin permiso para crear enlaces:", err)
	} else {
		cases["enlace"] = struct{ path, why string }{link, BlockedLink}
	}
	for name, c := range cases {
		before, _ := os.ReadFile(c.path)
		if got := Inspect(c.path); got != (Setup{State: SetupBlocked, Blocked: c.why}) {
			t.Error(name, got)
		}
		var blocked BlockedError
		if err := Enable(c.path); !errors.As(err, &blocked) || string(blocked) != c.why {
			t.Error(name, err)
		}
		after, _ := os.ReadFile(c.path)
		if !bytes.Equal(before, after) || contents(t, c.path+copySuffix) != nil || contents(t, c.path+recordSuffix) != nil {
			t.Error(name, "se tocó algo")
		}
	}
}

func TestACutWriteLeavesTheOriginal(t *testing.T) {
	// El juego u otro programa sujeta el archivo sin dejar sustituirlo.
	path := setupFile(t, []byte(off))
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	err = Enable(path)
	held.Close()
	if err == nil {
		t.Fatal("escribió un archivo sujeto")
	}
	if string(contents(t, path)) != off || contents(t, path+recordSuffix) != nil {
		t.Fatal("quedó a medias")
	}
	if left, _ := filepath.Glob(path + "*.tmp"); len(left) != 0 {
		t.Fatal(left)
	}
	// Se corta a mitad: el temporal queda y el original no cambia.
	save := writeSetup
	t.Cleanup(func() { writeSetup = save })
	writeSetup = func(path string, data, _ []byte) error {
		if err := os.WriteFile(path+".1.1.tmp", data[:len(data)/2], 0o600); err != nil {
			t.Fatal(err)
		}
		return errors.New("corte")
	}
	if err := Enable(path); err == nil {
		t.Fatal("sin error")
	}
	if string(contents(t, path)) != off || Inspect(path).State != SetupOff || contents(t, path+recordSuffix) != nil {
		t.Fatal("quedó a medias")
	}
	writeSetup = save
	if err := Enable(path); err != nil || Inspect(path).State != SetupByVantare {
		t.Fatal(err)
	}
}
