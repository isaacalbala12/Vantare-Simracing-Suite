package rights

// Revisión 3 de #3049: prueba que HOY FALLA.

import (
	"testing"
	"time"
)

// Estrategia descarta el borrador si cambia la generación de cuenta; por tanto
// relanzar el núcleo con la misma cuenta guardada no debería cambiarla.
func TestRevision3TheSameAccountSurvivesACoreRestart(t *testing.T) {
	fixture, initial, keys := loadFixture(t)
	root := t.TempDir()
	issued, _ := date(initial.Claims.IssuedAt)
	o := openFixtureOwner(t, root, keys, initial.Claims.DeviceFingerprint, issued)
	if err := o.Install(string(fixture.Initial), issued, 0); err != nil {
		t.Fatal(err)
	}
	before, known := o.AccountGeneration()
	_ = o.Close()
	o = openFixtureOwner(t, root, keys, initial.Claims.DeviceFingerprint, issued.Add(time.Minute))
	after, again := o.AccountGeneration()
	if !known || !again {
		t.Fatal("sin cuenta", known, again)
	}
	if string(before) != string(after) {
		t.Error("la misma cuenta parece otra tras relanzar el núcleo")
	}
}
