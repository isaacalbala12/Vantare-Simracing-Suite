package launcher

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
	engine "vantare/core/internal/launcher"
)

// El límite de la vista se comprueba al guardar; un documento que ya lo pasó se
// abre con las descripciones recortadas y se puede reducir.
func TestSavingStopsAtWhatCanBeShown(t *testing.T) {
	path := filepath.Join(t.TempDir(), "launcher.json")
	store, err := engine.LoadProduction(path)
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("\n", descriptionMax)
	add := func(document *engine.Document, n int) {
		profile := engine.NewProfile(fmt.Sprintf("p%d", n), fmt.Sprintf("Perfil %d", n))
		profile.Description = long
		if err := document.SaveProfile(profile); err != nil {
			t.Fatal(n, err)
		}
	}
	rejected := 0
	for n, free := 100, profileLimit-len(store.Document.Profiles); n < 100+free; n++ {
		document := store.Document
		add(&document, n)
		if err := replace(store, document, weigh(&store.Document), errConflict); err != nil {
			if err != module.ErrProtected {
				t.Fatal(n, err)
			}
			rejected = n
			break
		}
	}
	view := Read(path, time.Now())
	if rejected == 0 || view.Protected || view.Profiles[len(view.Profiles)-1].Description != long {
		t.Fatal("no se rechaza al guardar", rejected, view.Protected)
	}
	// Pasado ya por otro camino: se abre, y favoritos o borrados siguen.
	document := store.Document
	for n := range 3 {
		add(&document, rejected+n)
	}
	if err := store.Replace(document); err != nil {
		t.Fatal(err)
	}
	view = Read(path, time.Now())
	last := view.Profiles[len(view.Profiles)-1]
	if view.Protected || last.ID != fmt.Sprintf("p%d", rejected+2) || len(last.Description) > descriptionShown+len("…") {
		t.Fatal(view.Protected, len(last.Description))
	}
	before := weigh(&store.Document)
	document = store.Document
	document.Profiles[len(document.Profiles)-1].Favorite = true
	if err := replace(store, document, before, errConflict); err != nil {
		t.Fatal("marcar favorito", err)
	}
	document = store.Document
	document.Profiles = document.Profiles[:len(document.Profiles)-1]
	if err := replace(store, document, weigh(&store.Document), errConflict); err != nil {
		t.Fatal("borrar", err)
	}
}
