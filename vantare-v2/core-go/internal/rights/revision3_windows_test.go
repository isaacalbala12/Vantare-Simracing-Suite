package rights

// Revisión 3 de #3049: prueba que HOY FALLA.

import (
	"strings"
	"testing"
	"time"
)

// Estrategia descarta el borrador si cambia la persona: relanzar el núcleo con
// la misma cuenta guardada no la cambia. La generación sí cambia, a propósito:
// lo pedido antes del reinicio no vale después.
func TestRevision3TheSameAccountSurvivesACoreRestart(t *testing.T) {
	fixture, initial, keys := loadFixture(t)
	root := t.TempDir()
	issued, _ := date(initial.Claims.IssuedAt)
	o := openFixtureOwner(t, root, keys, initial.Claims.DeviceFingerprint, issued)
	if err := o.Install(string(fixture.Initial), issued, 0); err != nil {
		t.Fatal(err)
	}
	generation, _ := o.AccountGeneration()
	before := o.AccountPerson()
	_ = o.Close()
	o = openFixtureOwner(t, root, keys, initial.Claims.DeviceFingerprint, issued.Add(time.Minute))
	next, known := o.AccountGeneration()
	after := o.AccountPerson()
	if !known || before == "" {
		t.Fatal("sin cuenta", known, before)
	}
	if before != after {
		t.Error("la misma cuenta parece otra tras relanzar el núcleo")
	}
	if next == generation {
		t.Error("la generación anterior sigue valiendo tras el reinicio")
	}
	if strings.Contains(after, initial.Claims.Subject) {
		t.Error("la huella lleva el identificador de la cuenta")
	}
	if err := o.Invalidate(issued.Add(2*time.Minute), 0); err != nil || o.AccountPerson() != "" {
		t.Error("sin cuenta queda huella", err)
	}
}
