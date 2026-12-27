package launcher

// Revisión 3 de #3049: prueba que HOY FALLA.

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	engine "vantare/core/internal/launcher"
)

// Cada descripción cumple su límite y el guardado se acepta, pero la vista ya no
// cabe en un mensaje y el Lanzador entero queda «protegido» y vacío.
func TestRevision3AcceptedProfilesNeverLockTheLauncher(t *testing.T) {
	path := filepath.Join(t.TempDir(), "launcher.json")
	store, err := engine.LoadProduction(path)
	if err != nil {
		t.Fatal(err)
	}
	for n := len(store.Document.Profiles); n < profileLimit; n++ {
		document := store.Document
		profile := engine.NewProfile(fmt.Sprintf("p%d", n), fmt.Sprintf("Perfil %d", n))
		profile.Description = strings.Repeat("\n", descriptionMax)
		if err := document.SaveProfile(profile); err != nil {
			t.Fatal(n, err)
		}
		if err := store.Replace(document); err != nil {
			t.Fatal(n, err)
		}
		if Read(path, time.Now()).Protected {
			t.Fatalf("con %d perfiles válidos y guardados el Lanzador queda protegido y sin perfiles a la vista", n+1)
		}
	}
}
