package updates

import (
	"os"
	"strings"
	"testing"
)

// Revisión 12 (#3049): cada prueba dice lo que debería pasar y falla mientras el
// fallo exista.

// El antivirus se ha llevado el vantare.exe de una versión ya confirmada: doble
// clic, y no aparece nada. El lanzador publicado ofrecía reinstalar.
func TestRevision12AMissingSessionImageIsNeverSilent(t *testing.T) {
	i := bootable(t, "ok")
	if err := os.Remove(i.path("generations", firstGeneration, "bin", "vantare.exe")); err != nil {
		t.Fatal(err)
	}
	told := 0
	i.OfferRepair = func() error { told++; return nil }
	i.NotifyBusy = func() error { told++; return nil }
	code, err := i.launch()
	if code == 0 || told == 0 {
		t.Fatalf("Vantare no abre y no dice nada: código %d, avisos %d, %v", code, told, err)
	}
}

// Falta otro ejecutable (el núcleo, los overlays): la sesión sale con error a los
// pocos segundos, cada vez que se abre.
func TestRevision12AConfirmedVersionThatNeverOpensIsNeverSilent(t *testing.T) {
	i := bootable(t, "die die die die")
	told := 0
	i.OfferRepair = func() error { told++; return nil }
	i.NotifyBusy = func() error { told++; return nil }
	for range 4 {
		if code, err := i.launch(); code == 0 {
			t.Fatal(code, err)
		}
	}
	if told == 0 {
		t.Fatal("cuatro dobles clics sin abrir y sin un solo aviso")
	}
}

// Con dos versiones fallidas, el feed solo recuerda la última: vuelve a ofrecer la
// otra, dice que está lista y el motor la rechaza, en cada sesión.
func TestRevision12TheFeedNeverOffersAnyFailedVersion(t *testing.T) {
	p := newProduct(t, goBuild)
	const other = "0.0.992"
	if other == nextVersion || other == installedVersion {
		t.Fatal("versiones repetidas")
	}
	middle, last := newBuild(t, nextVersion, goBuild, nil), newBuild(t, other, goBuild, nil)
	for _, b := range []build{middle, last} {
		if err := p.update(Motor{}, b); err != nil {
			t.Fatal(err)
		}
		if restored, err := (Motor{}).Rollback(p.root, true); !restored || err != nil {
			t.Fatal(restored, err)
		}
	}
	for session := 1; session <= 2; session++ {
		installer, _ := stagePublished(t, p.root, middle)
		if !p.exists("staging", "pending.json") {
			continue
		}
		raw, err := os.ReadFile(p.path("update-status.json"))
		if err != nil {
			t.Fatal(err)
		}
		ready := strings.Contains(string(raw), `"ready"`)
		code, err := installer.Apply(p.root)
		t.Errorf("sesión %d: ofrece otra vez la %s fallida (lista=%v); al aplicarla: código %d, %v", session, nextVersion, ready, code, err)
		if err := os.Remove(p.path("staging", "pending.json")); err != nil {
			t.Fatal(err)
		}
	}
}
