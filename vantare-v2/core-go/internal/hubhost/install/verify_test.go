package install

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// inventory es una generación de muchos archivos y su manifiesto, en orden.
func inventory(t *testing.T) (*Manifest, string) {
	t.Helper()
	directory, err := Canonical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := &Manifest{}
	for i := range 40 {
		name := fmt.Sprintf("hub-ui/%02d.bin", i)
		content := []byte(name)
		if i == 0 { // lento: los fallos posteriores terminan antes que él
			content = make([]byte, 8<<20)
		}
		write(t, filepath.Join(directory, filepath.FromSlash(name)), content)
		m.Files = append(m.Files, member{name, uint64(len(content)), fmt.Sprintf("%x", sha256.Sum256(content))})
	}
	return m, directory
}

var damages = map[string]struct {
	apply  func(t *testing.T, m *Manifest, directory string, i int)
	reason string
}{
	"falta": {func(t *testing.T, m *Manifest, d string, i int) {
		if err := os.Remove(filepath.Join(d, m.Files[i].Path)); err != nil {
			t.Fatal(err)
		}
	}, ""},
	"cambia": {func(t *testing.T, m *Manifest, d string, i int) {
		content, err := os.ReadFile(filepath.Join(d, m.Files[i].Path))
		if err != nil {
			t.Fatal(err)
		}
		content[0] ^= 1
		write(t, filepath.Join(d, m.Files[i].Path), content)
	}, "integrity"},
	"tamaño": {func(t *testing.T, m *Manifest, d string, i int) { m.Files[i].Size++ }, "integrity"},
	"enlace": {func(t *testing.T, m *Manifest, d string, i int) {
		path := filepath.Join(d, filepath.FromSlash(m.Files[i].Path))
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.FromSlash(path), filepath.FromSlash(t.TempDir())).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}, "link"},
	"sobra": {func(t *testing.T, m *Manifest, d string, i int) {
		write(t, filepath.Join(d, m.Files[i].Path+".extra"), nil)
	}, "undeclared file"},
}

// rejected exige el rechazo propio de ese daño sobre ese archivo.
func rejected(t *testing.T, err error, reason, path string) {
	t.Helper()
	var found *fs.PathError
	if reason == "" {
		if !errors.Is(err, fs.ErrNotExist) || !errors.As(err, &found) || filepath.Base(found.Path) != filepath.Base(path) {
			t.Fatal("falta", path, err)
		}
	} else if !errors.As(err, &found) || found.Path != reason {
		t.Fatal(reason, path, err)
	}
}

func TestEveryRejectionInAnyPosition(t *testing.T) {
	m, directory := inventory(t)
	if err := m.verify(directory); err != nil {
		t.Fatal(err)
	}
	for name, damage := range damages {
		for _, i := range []int{0, 1, 19, 39} {
			t.Run(fmt.Sprint(name, i), func(t *testing.T) {
				m, directory := inventory(t)
				path := m.Files[i].Path
				damage.apply(t, m, directory, i)
				rejected(t, m.verify(directory), damage.reason, path)
			})
		}
	}
}

func TestTwoBadFilesAlwaysGiveTheFirstOnesError(t *testing.T) {
	for _, pair := range [][2]string{{"cambia", "falta"}, {"falta", "cambia"}} {
		for _, at := range [][2]int{{0, 1}, {0, 39}, {18, 19}} {
			m, directory := inventory(t)
			first := m.Files[at[0]].Path
			damages[pair[0]].apply(t, m, directory, at[0])
			damages[pair[1]].apply(t, m, directory, at[1])
			for range 20 {
				rejected(t, m.verify(directory), damages[pair[0]].reason, first)
			}
		}
	}
}

// Un pánico comprobando un archivo es un rechazo: ni tira el Hub ni da la
// generación por buena.
func TestAPanicWhileVerifyingIsARejection(t *testing.T) {
	m, directory := inventory(t)
	verify := verifyMember
	t.Cleanup(func() { verifyMember = verify })
	for _, at := range []int{0, 17, len(m.Files) - 1} {
		verifyMember = func(f member, directory string) error {
			if f.Path == m.Files[at].Path {
				panic("disco")
			}
			return verify(f, directory)
		}
		if err := m.verify(directory); !errors.Is(err, errDenied) {
			t.Fatal(at, err)
		}
	}
}
