package supervisor

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// El Hub contesta enseguida; la sesión no está abierta hasta que además los
// overlays aguantan.
func TestTheSessionOpensOnlyWithTheHubAnsweringAndSettledOverlays(t *testing.T) {
	root := t.TempDir()
	services := []Service{{Name: "overlays", Policy: ConsumerPolicy(5)}, {Name: "Hub", Policy: HubPolicy(5), BootToken: bootToken, ReadyRoot: root}}
	d := driver{machine: NewSession([]Policy{services[0].Policy, services[1].Policy}, time.Second, epoch), services: services}
	signal := filepath.Join(root, "session-ready")
	published := func(now time.Time) bool {
		d.announceOpened(now)
		raw, err := os.ReadFile(signal)
		return err == nil && string(raw) == bootToken
	}
	pulse(d.machine, epoch, false, false)
	start(d.machine, 0, epoch)
	late := epoch.Add(overlaysSettle)
	if published(late) {
		t.Fatal("abierta sin que el Hub conteste")
	}
	if err := os.WriteFile(filepath.Join(root, "hub-ready"), []byte(bootToken), 0o600); err != nil {
		t.Fatal(err)
	}
	if published(late.Add(-time.Millisecond)) {
		t.Fatal("abierta sin que los overlays aguanten")
	}
	// Una caída reinicia la cuenta.
	exit(d.machine, 0, false, epoch.Add(10*time.Second))
	pulse(d.machine, epoch.Add(11*time.Second), false, false)
	start(d.machine, 0, epoch.Add(11*time.Second))
	if published(late) {
		t.Fatal("abierta con los overlays recién relanzados")
	}
	if !published(epoch.Add(11*time.Second + overlaysSettle)) {
		t.Fatal("no se publicó")
	}
}
