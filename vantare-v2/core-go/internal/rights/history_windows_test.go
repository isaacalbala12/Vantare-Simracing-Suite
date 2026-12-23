package rights

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
)

// Historias al azar (relojes que saltan días, reinicios, disco que falla, pista,
// caducidad, revocación, cambio de cuenta, renovación) con estas invariantes:
//
//	a) quien tiene derecho vigente y ya estaba en pista con acceso, no lo pierde,
//	   tampoco al renovar en carrera;
//	b) nadie tiene acceso más allá de lo pagado más los márgenes escritos;
//	c) tras revocar no hay acceso hasta una credencial firmada después;
//	d) con internet, reloj bueno y disco sano, una credencial nueva entra.
func TestRandomHistoriesNeverCutAPayerNorGiveAccessAway(t *testing.T) {
	s := newSigner(t, "test")
	for seed := range int64(12) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { history(t, s, rand.New(rand.NewSource(seed))) })
	}
}

// breakDocuments hace que esos documentos no se puedan leer ni sustituir.
func breakDocuments(t *testing.T, root string, names ...string) func() {
	t.Helper()
	var undo []func()
	for _, name := range names {
		path := document(root, name)
		moved := os.Rename(path, path+".aparte") == nil
		must(t, os.Mkdir(path, 0o700))
		undo = append(undo, func() {
			must(t, os.Remove(path))
			if moved {
				must(t, os.Rename(path+".aparte", path))
			}
		})
	}
	return func() {
		for _, f := range undo {
			f()
		}
	}
}

func history(t *testing.T, s signer, random *rand.Rand) {
	const start = int64(1_800_000_000)
	const other = "550e8400-e29b-41d4-a716-446655440001"
	root := t.TempDir()
	var (
		now, born = start, start // hora real y arranque del proceso
		drift     int64          // hora de Windows menos hora real
		low, high = start, start // cotas de la hora efectiva
		saved     = start        // lo último acreditado que está en disco
		paid      = start + 20_000
		limit     = paid // lo más que ha firmado el servidor
		account   = subject
		revoked   bool
		broken    []string
		failing   int64 // desde cuándo fallan las publicaciones; 0, ninguna
		track     bool
		session   = 1
		admitted  bool
		graceEnd  int64 // fin con gracia de la carrera en curso
		repair    func()
		o         *Owner
		log       []string
	)
	credential := func(until int64) string {
		return s.credential(t, now, ownerGrant(until), func(c *license.ClaimsV1) { c.Subject = account })
	}
	open := func() {
		o, _ = OpenOwner(root, s.public, Devices{device}, 1, wall(now+drift))
		born = now
	}
	tick := func() time.Duration { return time.Duration(now-born) * time.Second }
	leave := func() { admitted, graceEnd = false, 0 }
	open()
	must(t, o.Install(credential(paid), wall(now), 0))
	defer func() {
		if o != nil {
			_ = o.Close()
		}
		if broken != nil {
			repair()
		}
	}()
	// renew es una renovación en línea; devuelve lo que se anota.
	renew := func() string {
		until := max(paid, now) + int64(random.Intn(30_000))
		if random.Intn(2) == 0 {
			until = paid // la suscripción no ha cambiado
		}
		must_ := broken == nil && drift >= -300 && drift <= 300 &&
			(o.boundSubject == "" || o.boundSubject == account)
		err := o.InstallOnline(credential(until), wall(now+drift), tick())
		if err == nil || errors.Is(err, services.ErrStorage) {
			// Firmada después de cualquier revocación, aunque solo llegue a medias.
			limit, revoked = max(limit, until), false
			low, high = now, now // la hora del servidor
		}
		if err == nil {
			paid = until
		} else if must_ {
			t.Fatal(strings.Join(log, "\n"), "\nd) con internet y reloj bueno no entra: ", err)
		}
		return fmt.Sprintf("renueva hasta +%d: %v", until-start, err)
	}
	revoke := func() string {
		err := o.Invalidate(wall(now+drift), tick())
		revoked = true
		leave()
		return fmt.Sprintf("revoca: %v", err)
	}
	for step := range 140 {
		elapsed := []int64{1, 2, 30, 200, 400, 1800, 4000}[random.Intn(7)]
		now += elapsed
		if o != nil {
			low, high = low+elapsed, high+elapsed
		}
		event := "pasa el tiempo"
		switch random.Intn(15) {
		case 0:
			jump := []int64{-60 * day, -7200, -600, -301, -100, -5, 5, 100, 600, 5000, 60 * day}[random.Intn(11)]
			drift += jump
			event = fmt.Sprint("salta el reloj ", jump)
		case 1:
			drift, event = 0, "el reloj se sincroniza"
		case 2:
			if o != nil {
				// Una de cada dos veces el proceso muere sin cierre ordenado.
				died := random.Intn(2) == 0
				// Límite declarado: lo revocado que no se llegó a escribir se
				// pierde si el proceso muere sin poder escribirlo.
				if o.revoking && len(broken) == 2 {
					revoked = false
				}
				if died {
					o.authority = nil // sin última escritura
				}
				_ = o.Close()
			}
			open()
			low, high = max(saved, now+drift), max(high, now+drift+300)
			track, event = false, "reinicio"
			leave()
		case 3:
			if broken != nil {
				repair()
				broken, event = nil, "el disco vuelve"
			} else {
				broken = [][]string{{"authority"}, {"authority", "binding"}}[random.Intn(2)]
				repair, event = breakDocuments(t, root, broken...), fmt.Sprint("el disco falla: ", broken)
			}
		case 4:
			track, event = !track, "entra o sale de pista"
			leave()
		case 5:
			session++
			event = "otra sesión"
			leave()
		case 6, 7:
			if o != nil {
				event = renew()
			}
		case 8:
			if o != nil && random.Intn(2) == 0 {
				event = revoke()
			}
		case 9:
			if o != nil && random.Intn(2) == 0 {
				event = "cambia de cuenta, " + revoke()
				account = map[string]string{subject: other, other: subject}[account]
				now, low, high = now+2, low+2, high+2
				event += ", " + renew()
			}
		case 10:
			if o != nil && broken == nil {
				undo := breakDocuments(t, root, "authority", "binding")
				event = "con todo el disco roto " + revoke()
				undo()
			}
		}
		if o == nil {
			open()
			if o == nil {
				if broken == nil {
					t.Fatal(strings.Join(log, "\n"), "\nno abre con el disco sano")
				}
				leave()
				continue
			}
			low, high = max(saved, now+drift), max(high, now+drift+300)
		}
		snapshot := photo(track)
		snapshot.State.Session.ID = domain.SessionID(session)
		_, err := o.AdvanceObservedSession(snapshot, "", wall(now+drift), wall(now+drift), tick())
		p := o.Policy()
		access := err == nil && p.State.PermitsAccess() && p.Engineer
		if broken == nil {
			failing = 0
			if err == nil && !p.State.NeedsRecovery() {
				saved = low
			}
		} else if failing == 0 {
			failing = now
		}
		log = append(log, fmt.Sprintf("%3d t=+%d reloj%+d pagado=+%d %s → %s acceso=%v %v", step, now-start, drift, paid-start, event, p.State.Kind, access, err))
		fail := func(reason string) {
			t.Helper()
			t.Fatalf("%s\n%s (efectiva entre +%d y +%d)", strings.Join(log[max(0, len(log)-15):], "\n"), reason, low-start, high-start)
		}
		if admitted && track && !revoked && high < max(paid, graceEnd) && !access {
			fail("a) pagaba, estaba en pista y lo ha perdido")
		}
		grace := int64(0)
		if track {
			grace = int64(gameGrace / time.Second)
		}
		switch {
		case access && low >= limit+grace:
			fail("b) acceso más allá de lo pagado")
		case access && revoked:
			fail("c) acceso tras revocar")
		case access && !admitted && failing != 0 && now-failing > int64(storeMargin/time.Second):
			fail("b) empezó sin poder escribir, pasado el margen")
		}
		admitted = track && access
		if admitted && graceEnd == 0 && high < paid {
			graceEnd = paid + int64(gameGrace/time.Second)
		}
		if !track {
			graceEnd = 0
		}
	}
}

// Revocar con el almacén sin abrir o con otra orden atascada en el disco: ni
// entonces, ni al abrir, ni al reiniciar hay acceso hasta una credencial nueva.
func TestRevocationWithTheStoreClosedOrStuckHoldsAcrossRestarts(t *testing.T) {
	for _, kind := range []string{"cerrado", "atascado"} {
		t.Run(kind, func(t *testing.T) {
			now := time.Now().Unix()
			root := t.TempDir()
			s := newSigner(t, "test")
			issue := func(at int64) string { return s.credential(t, at, ownerGrant(now+30*day)) }
			o := open(t, root, s.public, wall(now))
			must(t, o.Install(issue(now-day), wall(now), 0))
			must(t, o.Close())
			release := func() {}
			if kind == "cerrado" {
				release = hold(t, document(root, "authority"), 0)
			}
			options := Options{Root: root, Keys: s.public, Devices: Devices{Legacy: device}, Epoch: 1, Nonce: "n"}
			h := startHost(t, photoName(t), options, anyPeer)
			var installed chan struct{}
			if kind == "atascado" {
				stall := make(chan struct{})
				var once sync.Once
				unstall := func() { once.Do(func() { close(stall) }) }
				release = func() { unstall(); <-installed }
				// Si la prueba falla, el disco se suelta para poder cerrar.
				t.Cleanup(unstall)
				h.owner.disk.do(func() error { <-stall; return nil })
				installed = make(chan struct{})
				go func() {
					defer close(installed)
					ask(t, h, ipc.ControlCommandInstall, issue(now-60))
				}()
				waiting(t, h.owner.disk)
			}
			revoked := make(chan struct{})
			go func() {
				defer close(revoked)
				ask(t, h, ipc.ControlCommandInvalidate, "")
			}()
			denied := func(when string) {
				t.Helper()
				if p := h.state2(); p.Engineer || p.State.Kind != ipc.AccessStateRevoked {
					t.Fatalf("%s: %s", when, p.State.Kind)
				}
			}
			for end := time.Now().Add(2 * time.Second); h.state2().State.Kind != ipc.AccessStateRevoked && time.Now().Before(end); {
				time.Sleep(10 * time.Millisecond)
			}
			denied("al revocar")
			release()
			<-revoked
			for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
				if h.state2().Engineer {
					t.Fatal("el acceso vuelve", h.state2().State)
				}
			}
			must(t, h.Close())
			h = startHost(t, photoName(t), options, anyPeer)
			time.Sleep(1500 * time.Millisecond)
			if p := h.state2(); p.Engineer {
				t.Fatal("el acceso vuelve al reiniciar", p.State)
			}
			time.Sleep(time.Second) // una credencial firmada después de la revocación
			if answer := ask(t, h, ipc.ControlCommandInstallOnline, issue(time.Now().Unix())); !answer.Policy.Engineer {
				t.Fatalf("la nueva no entra: %+v", answer)
			}
		})
	}
}
