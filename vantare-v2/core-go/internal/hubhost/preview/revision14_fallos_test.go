//go:build r14fallos

package preview

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Si el Hub tarda en mirar (equipo suspendido o muy cargado), una foto que ya
// está hecha se tira y ese widget se queda sin motor hasta reiniciar el Hub.
func TestR14FalloFotoHechaPeroMiradaTarde(t *testing.T) {
	p := programs(t, Motor, Rune)
	p.extra = []string{"PREVIEW_MOTOR=ok", "PREVIEW_CHILD=ok"}
	now := time.Now()
	if err := p.Start(Job{Kind: "delta", Scale: "1", Settings: []byte("{}")}, now); err != nil {
		t.Fatal(err)
	}
	defer p.Cancel()
	for range 500 {
		if _, exited, _ := p.active.child.Exited(0); exited {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(p.active.dir, "image.png")); err != nil {
		t.Fatal("la foto no estaba hecha", err)
	}
	img, done, _ := p.Poll(now.Add(motorTimeout + time.Second))
	if !done || img.Width != 2 || len(p.skip) != 0 {
		t.Fatalf("hecha a tiempo y tirada: acabado %v, motor vetado para %d widgets", done, len(p.skip))
	}
}

// Un resto de otra vez que alguien tiene abierto deja sin ninguna foto.
func TestR14FalloUnRestoAbiertoDejaSinFotos(t *testing.T) {
	p := programs(t, Motor, Rune)
	p.extra = []string{"PREVIEW_MOTOR=ok"}
	old := filepath.Join(p.Root, "viejo")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	held, err := os.Create(filepath.Join(old, "image.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	for i := range 3 {
		if err := p.Start(Job{Kind: "delta", Scale: "1", Settings: []byte("{}")}, time.Now()); err == nil {
			p.Cancel()
			return
		} else if i == 2 {
			t.Fatalf("tres intentos y ninguna foto: %v", err)
		}
	}
}
