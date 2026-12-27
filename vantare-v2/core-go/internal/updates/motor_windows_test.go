package updates

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeMotor es esta misma prueba puesta de vantare-motor.exe, para ver cómo se
// tratan sus fallos.
func fakeMotor(mode string) int {
	switch mode {
	case "fail":
		fmt.Fprint(os.Stderr, "aviso previo\nPaquete rechazado\n")
		return 1
	case "busy":
		fmt.Fprintln(os.Stderr, "ocupado")
		return 2
	case "crash":
		return 7
	case "hang":
		time.Sleep(time.Minute)
	case "flood":
		chunk := []byte(strings.Repeat("x", 4096))
		for range 1024 {
			os.Stdout.Write(chunk)
			os.Stderr.Write(chunk)
		}
		return 0
	case "garbage":
		fmt.Print("{")
		return 0
	case "ok":
		fmt.Printf(`{"root":%q}`, os.Args[3])
		return 0
	}
	return 3
}

func digest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// generationWith publica una generación cuyo manifiesto declara member.
func generationWith(t *testing.T, root, id, member string, content []byte) generationRef {
	t.Helper()
	directory := filepath.Join(root, "generations", id)
	write(t, filepath.Join(directory, filepath.FromSlash(member)), content)
	manifest := []byte(fmt.Sprintf(`{"files":[{"path":%q,"size":%d,"sha256":%q}]}`, member, len(content), digest(content)))
	write(t, filepath.Join(directory, "manifest.json"), manifest)
	return generationRef{Generation: id, ManifestSHA256: digest(manifest)}
}

func stateOf(t *testing.T, root string, active generationRef, previous *generationRef) {
	t.Helper()
	write(t, filepath.Join(root, "state.json"), encode(t, map[string]any{"active": active, "previous": previous}))
}

func TestMotorPrefersTheProvenGenerationAndFallsBack(t *testing.T) {
	root := t.TempDir()
	first, second := strings.Repeat("a", 32), strings.Repeat("b", 32)
	active, previous := generationRef{Generation: first}, generationRef{Generation: second}
	order := func() string {
		refs, err := candidates(root)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, ref := range refs {
			ids = append(ids, ref.Generation[:1])
		}
		return strings.Join(ids, "")
	}
	stateOf(t, root, active, &previous)
	if got := order(); got != "ab" {
		t.Fatal(got)
	}
	// La del lanzador, ya confirmada, según el documento.
	write(t, filepath.Join(root, "install.json"), encode(t, map[string]any{
		"launcher": second, "active": first, "fallback": second,
		"generations": map[string]any{first: map[string]any{}, second: map[string]any{}},
	}))
	if got := order(); got != "ba" {
		t.Fatal(got)
	}
	remove(t, filepath.Join(root, "install.json"))
	write(t, filepath.Join(root, "state.json"), encode(t, map[string]any{"active": active, "previous": 7}))
	if got := order(); got != "a" {
		t.Fatal(got)
	}
}

func TestMotorRunsOnlyTheImageItsManifestDeclares(t *testing.T) {
	root := t.TempDir()
	id := strings.Repeat("a", 32)
	ref := generationWith(t, root, id, motorMember, []byte("motor"))
	path, held, err := checkedMotor(root, ref)
	if err != nil {
		t.Fatal(err)
	}
	// Mientras la orden corre nadie puede cambiarlo.
	if err := os.WriteFile(path, []byte("otro!"), 0o600); err == nil {
		t.Fatal("se pudo sustituir el motor abierto")
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	other := ref
	other.ManifestSHA256 = strings.Repeat("0", 64)
	for name, bad := range map[string]generationRef{
		"manifiesto ajeno": other,
		"referencia":       {Generation: `..\..\x`, ManifestSHA256: ref.ManifestSHA256},
		"sin motor":        generationWith(t, root, strings.Repeat("c", 32), "bin/vantare.exe", []byte("x")),
	} {
		if _, _, err := checkedMotor(root, bad); err == nil {
			t.Error(name)
		}
	}
	write(t, path, []byte("MOTOR"))
	if _, _, err := checkedMotor(root, ref); err == nil || !strings.Contains(err.Error(), "alterado") {
		t.Fatal(err)
	}
	stateOf(t, root, ref, nil)
	if _, err := (Motor{}).OpenRoot(root); !errors.Is(err, ErrNoMotor) {
		t.Fatal(err)
	}
	if _, err := (Motor{}).OpenRoot(t.TempDir()); !errors.Is(err, ErrNoMotor) {
		t.Fatal(err)
	}
}

func TestMotorFailuresAreBoundedAndNamed(t *testing.T) {
	root := t.TempDir()
	image, err := os.ReadFile(sessionImage)
	if err != nil {
		t.Fatal(err)
	}
	stateOf(t, root, generationWith(t, root, strings.Repeat("a", 32), motorMember, image), nil)
	for mode, want := range map[string]string{
		"fail": "Paquete rechazado", "busy": "ocupado", "crash": "código 7",
		"hang": "se ha cortado", "flood": "demasiado grande", "garbage": "ilegible", "ok": "",
	} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("VANTARE_FAKE_MOTOR", mode)
			motor := Motor{}
			if mode == "hang" {
				motor.limit = 300 * time.Millisecond
			}
			start := time.Now()
			opened, err := motor.OpenRoot(root)
			if time.Since(start) > 20*time.Second {
				t.Fatal("colgado")
			}
			if want == "" {
				if err != nil || opened != filepath.Clean(root) {
					t.Fatal(opened, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), want) || errors.Is(err, ErrBusy) != (mode == "busy") {
				t.Fatal(err)
			}
		})
	}
}

// Un motor que no llega a arrancar no ha tocado nada: se usa el de reserva.
func TestMotorThatCannotStartFallsBack(t *testing.T) {
	root := t.TempDir()
	image, err := os.ReadFile(sessionImage)
	if err != nil {
		t.Fatal(err)
	}
	broken := generationWith(t, root, strings.Repeat("a", 32), motorMember, []byte("no es un ejecutable"))
	spare := generationWith(t, root, strings.Repeat("b", 32), motorMember, image)
	stateOf(t, root, broken, &spare)
	t.Setenv("VANTARE_FAKE_MOTOR", "ok")
	if opened, err := (Motor{}).OpenRoot(root); err != nil || opened != filepath.Clean(root) {
		t.Fatal(opened, err)
	}
}

func TestCappedKeepsTheHeadOrTheTail(t *testing.T) {
	long := slices.Concat([]byte("inicio"), []byte(strings.Repeat(".", outputLimit)), []byte("fin"))
	for _, tail := range []bool{false, true} {
		c := &capped{tail: tail}
		if n, err := c.Write(long); n != len(long) || err != nil {
			t.Fatal(n, err)
		}
		want := "inicio"
		if tail {
			want = "fin"
		}
		if len(c.data) != outputLimit || !c.over || !strings.Contains(string(c.data), want) {
			t.Fatal(tail, len(c.data), c.over, strconv.Quote(string(c.data[:10])))
		}
	}
}
