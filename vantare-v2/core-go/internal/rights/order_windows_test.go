package rights

import (
	"testing"
	"time"

	"vantare/core/internal/ipc"
)

// Renovación y revocación se ordenan por hechos: la marca que leyó quien renueva
// antes de pedir la credencial. Con el PC atrasado, la frontera por hora dejaba
// entrar una renovación que estaba en vuelo al cerrar sesión.
func TestARenewalInFlightAtLogoutNeverGetsIn(t *testing.T) {
	now := time.Now().Unix()
	s := newSigner(t, "test")
	issue := func(at int64) string { return s.credential(t, at, ownerGrant(now+30*day)) }
	root := t.TempDir()
	o := open(t, root, s.public, wall(now))
	must(t, o.Install(issue(now-day), wall(now), 0))
	must(t, o.Close())
	h := startHost(t, photoName(t), Options{Root: root, Keys: s.public, Devices: Devices{Legacy: device}, Epoch: 7, Nonce: "n"}, anyPeer)
	renew := func(before ipc.Policy, issued int64) ipc.ControlResponse {
		t.Helper()
		c := &wire{}
		must(t, ipc.ControlWrite(&c.in, ipc.ControlRequest{Version: ipc.ControlVersion, Sequence: 1, Nonce: "n",
			Command: ipc.ControlCommand{Command: ipc.ControlCommandInstallOnline, Credential: issue(issued),
				Epoch: before.Epoch, Since: before.Revision}}))
		if _, err := h.dispatch(c, true); err != nil {
			t.Fatal(err)
		}
		response, err := ipc.ControlRead[ipc.ControlResponse](&c.out)
		must(t, err)
		return response
	}
	before := ask(t, h, ipc.ControlCommandRead, "").Policy
	ask(t, h, ipc.ControlCommandInvalidate, "")
	// Firmada por un servidor cuya hora va por delante de la del PC.
	if r := renew(before, now+60); r.Error == nil || *r.Error != ipc.Unavailable || r.Policy.Engineer {
		t.Fatalf("la renovación en vuelo entra: %+v", r)
	}
	after := ask(t, h, ipc.ControlCommandRead, "").Policy
	if r := renew(ipc.Policy{Epoch: 6, Revision: after.Revision}, now+61); r.Error == nil || r.Policy.Engineer {
		t.Fatalf("una marca de otro núcleo entra: %+v", r)
	}
	// Pedida después: entra aunque la frontera, por hora, vaya por delante.
	if r := renew(after, now-60); r.Error != nil || !r.Policy.Engineer {
		t.Fatalf("la nueva no entra: %+v", r)
	}
}
