package rights

import (
	"crypto/ed25519"
	"testing"
	"time"

	"vantare/core/internal/ipc"
)

// Un pánico en cualquiera de las goroutines del anfitrión no deja viva la
// concesión, no bloquea a quien lee y no impide cerrar.
func TestAPanicNeverLeavesAGrantAlive(t *testing.T) {
	for name, test := range map[string]struct {
		damage  func(*Owner)
		command string // la orden que tropieza; vacía, la goroutine propia
	}{
		"orden":    {func(o *Owner) { o.verifier = &Verifier{map[string]ed25519.PublicKey{"test": {1}}} }, ipc.ControlCommandInstall},
		"reloj":    {func(o *Owner) { o.authority = nil }, ""},
		"escritor": {func(o *Owner) { o.store = nil }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			const nonce = "nonce"
			s := newSigner(t, "test")
			now := WallNow().Unix()
			credential := s.credential(t, now-10, ownerGrant(now+600))
			pipeName := photoName(t)
			host := startHost(t, pipeName, Options{Root: t.TempDir(), Keys: s.public, Devices: Devices{device},
				Epoch: 1, Nonce: nonce}, anyPeer)
			read := request(t, ipc.ControlVersion, 1, "", ipc.ControlCommandRead, "")
			installed := send(t, pipeName, request(t, ipc.ControlVersion, 1, nonce, ipc.ControlCommandInstall, credential))
			if installed.Closed || !installed.Response.Policy.State.PermitsAccess() {
				t.Fatalf("sin concesión de partida: %+v", installed)
			}
			host.stateMu.Lock()
			owner, store := host.owner, host.owner.store
			test.damage(owner)
			host.stateMu.Unlock()
			if test.command != "" {
				send(t, pipeName, request(t, ipc.ControlVersion, 1, nonce, test.command, credential))
			}
			// El reloj publica cada segundo; al momento siguiente ya no concede.
			deadline := time.Now().Add(10 * time.Second)
			for {
				got := send(t, pipeName, read)
				if !got.Closed && !got.Response.Policy.State.PermitsAccess() && !got.Response.Policy.Engineer {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("la concesión sigue viva: %+v", got)
				}
				time.Sleep(50 * time.Millisecond)
			}
			// Y no vuelve a concederse aunque se pida instalar otra vez.
			again := send(t, pipeName, request(t, ipc.ControlVersion, 1, nonce, ipc.ControlCommandInstall, credential))
			if again.Closed || again.Response.Policy.State.PermitsAccess() {
				t.Fatalf("volvió a conceder: %+v", again)
			}
			// Se devuelve el almacén para que Close lo cierre.
			host.stateMu.Lock()
			owner.store = store
			host.stateMu.Unlock()
		})
	}
}
