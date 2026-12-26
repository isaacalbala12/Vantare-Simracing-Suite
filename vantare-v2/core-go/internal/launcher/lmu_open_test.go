package launcher

import (
	"os"
	"testing"
)

// El «LMU» de la prueba es este mismo binario: no se abre nada.
func TestLMUOpenLooksForTheConfiguredImageName(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path string
		want bool
	}{{self, true}, {`C:\nada\vantare-no-existe.exe`, false}} {
		document := DefaultDocument()
		document.app("lmu").Executable = &c.path
		if open, err := LMUOpen(document); err != nil || open != c.want {
			t.Fatal(c.path, open, err)
		}
	}
}

func BenchmarkLMUOpen(b *testing.B) {
	document := DefaultDocument()
	for b.Loop() {
		if _, err := LMUOpen(document); err != nil {
			b.Fatal(err)
		}
	}
}
