package rights

import (
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
)

// Si al renovar no se puede escribir, sigue lo que había, y el reinicio no
// aparta la credencial anterior por «más antigua» que una que no llegó a disco.
func TestADiskFailureDuringARenewalKeepsThePreviousGrant(t *testing.T) {
	now := int64(1_800_000_000)
	s := newSigner(t, "test")
	root := t.TempDir()
	o := open(t, root, s.public, wall(now))
	must(t, o.Install(s.credential(t, now-10, ownerGrant(now+600)), wall(now), 0))
	if !permits(t, o, now+1, 1) {
		t.Fatal("sin concesión de partida")
	}
	free := hold(t, document(root, "binding"), windows.FILE_SHARE_READ)
	err := o.Install(s.credential(t, now-5, ownerGrant(now+900)), wall(now+2), ticks(2))
	free()
	rejected(t, err, services.ErrStorage)
	_, account := o.AccountGeneration()
	if o.Policy().State.Kind != ipc.AccessStateActive || !account || !permits(t, o, now+3, 3) {
		t.Fatal(o.Policy().State, account)
	}
	must(t, o.Close())
	o = open(t, root, s.public, wall(now+4))
	defer o.Close()
	if p := advance(t, o, photo(false), now+4, 0); !p.Engineer || !is(p.SignedUntilMs, now+600) {
		t.Fatalf("la credencial guardada se perdió: %+v", p)
	}
}

// Cerrar sesión dos veces no rebaja la marca: la credencial revocada sigue
// revocada aunque el segundo cierre llegue con un reloj anterior.
func TestASecondLogoutNeverLowersTheTombstone(t *testing.T) {
	early, late := at(t, "2026-09-30T10:00:00Z"), at(t, "2026-09-30T12:00:00Z")
	a := &Authority{}
	// Un tick imposible impide observar la hora: la marca es la del cierre.
	a.Invalidate(late, -time.Second)
	a.Invalidate(early, 0)
	if mark := a.clock.InvalidatedAfter; mark == nil || mark.Before(late) {
		t.Fatal(mark)
	}
}
