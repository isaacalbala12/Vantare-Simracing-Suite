package updates

import "testing"

// Revisión 6 (#3049). Una sesión a prueba que el usuario cierra antes de que
// los overlays lleven 15 s sale con código 0: la raíz la rechaza para siempre
// y vuelve a la versión anterior.
func TestRevision6AVersionClosedByTheUserIsNotRejected(t *testing.T) {
	i := bootable(t, "ok ok resto")
	i.trial(t)
	i.Signal = func(string, string) error { return nil }
	code, err := i.launch()
	if len(i.engine.rejected) != 0 || i.engine.view.Version != nextVersion {
		t.Fatalf("código %d, %v: rechazos %v, versión %s, queda por ejecutar %q", code, err, i.engine.rejected, i.engine.view.Version, i.left(t))
	}
}
