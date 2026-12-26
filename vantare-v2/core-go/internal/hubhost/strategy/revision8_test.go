package strategy

// Revisión 8 de #3049: prueba que HOY FALLA. El plazo de 10 s (aside.go) da por
// fallido un guardado que sigue en marcha y acaba escribiendo.

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
)

// La estrategia vive en una carpeta de red. «Guardar» tarda más del plazo: la
// persona lee que no se ha podido, pero el archivo sí se escribe. Al repetir, el
// Hub toma su propio guardado por un cambio ajeno y ya no guarda en ese archivo:
// queda descartar o guardar con otro nombre.
func TestRevision8ALateSaveIsNotSomeoneElsesChange(t *testing.T) {
	r, away := newRoot(t), newRoot(t)
	away.write("equipo.json", document(t, "2.1.0", "event-2"))
	b, slow, free := slowHub(t, r, away)
	b.must("strategy.open", nil)
	must[view](t)(chooseFile(b.m.state, modeOpen, away.file("equipo.json")))
	fields := eventFields()
	fields.Name, fields.FuelCapacityLiters = "Carrera del domingo", "82"
	mine := b.must("strategy.create", &createParams{Revision: b.must("strategy.view", nil).Revision, Fields: fields})

	b.m.state.files = slow
	if _, err := b.send("strategy.save", &revisionParams{Revision: mine.Revision}); !errors.Is(err, module.ErrLater) {
		t.Fatal(err)
	}
	if got := b.answered(); !errors.Is(got.err, errFileUnavailable) {
		t.Fatal(got)
	}
	free()
	for deadline := time.Now().Add(10 * time.Second); ; {
		// Mientras el guardado escribe, Windows puede negar la lectura: se vuelve a mirar.
		saved, err := os.ReadFile(away.file("equipo.json"))
		if err == nil && strings.Contains(string(saved), "Carrera del domingo") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("el guardado tardío no llega al disco: el caso no se da: ", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)

	b.m.deadline, b.m.grace = 30*time.Second, 30*time.Second
	again := b.must("strategy.view", nil)
	if _, err := b.send("strategy.save", &revisionParams{Revision: again.Revision}); err != nil {
		t.Errorf("repetir «Guardar» sobre lo que escribió el propio Hub: %v", err)
	}
}
