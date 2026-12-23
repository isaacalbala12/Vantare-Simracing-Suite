package rights

import (
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/services"
)

// Historias al azar (relojes que saltan, reinicios, disco que falla, entrar y
// salir de pista, caducar, revocar, renovar) con dos invariantes en cada paso:
//
//	a) quien tiene derecho vigente y ya estaba en pista con acceso, no lo pierde;
//	b) nadie tiene acceso más allá de lo pagado más los márgenes escritos.
func TestRandomHistoriesNeverCutAPayerNorGiveAccessAway(t *testing.T) {
	s := newSigner(t, "test")
	for seed := range int64(8) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { history(t, s, rand.New(rand.NewSource(seed))) })
	}
}

func history(t *testing.T, s signer, random *rand.Rand) {
	const start = int64(1_800_000_000)
	root := t.TempDir()
	var (
		now, born = start, start // hora real y arranque del proceso
		drift     int64          // hora de Windows menos hora real
		low, high = start, start // cotas de la hora efectiva: lo acreditado y lo peor
		saved     = start        // lo último acreditado que está en disco
		paid      = start + 20_000
		limit     = paid // lo más que ha firmado el servidor
		revoked   bool
		broken    bool
		failing   int64 // desde cuándo fallan las publicaciones; 0, ninguna
		track     bool
		session   = 1
		admitted  bool
		repair    func()
		o         *Owner
		log       []string
	)
	credential := func(until int64) string { return s.credential(t, now, ownerGrant(until)) }
	open := func() {
		o, _ = OpenOwner(root, s.public, Devices{device}, 1, wall(now+drift))
		born = now
	}
	open()
	must(t, o.Install(credential(paid), wall(now), 0))
	defer func() {
		if o != nil {
			_ = o.Close()
		}
		if broken {
			repair()
		}
	}()
	for step := range 120 {
		elapsed := []int64{1, 2, 30, 200, 400, 1800, 4000}[random.Intn(7)]
		now += elapsed
		if o != nil {
			low, high = max(low+elapsed, now+drift), max(high+elapsed, now+drift)
		}
		event := "pasa el tiempo"
		switch random.Intn(12) {
		case 0:
			jump := []int64{-7200, -600, -301, -100, -5, 5, 100, 600, 5000}[random.Intn(9)]
			drift += jump
			event = fmt.Sprint("salta el reloj ", jump)
		case 1:
			drift, event = 0, "el reloj se sincroniza"
		case 2:
			if o != nil {
				_ = o.Close()
			}
			open()
			low, high = max(saved, now+drift), max(high, now+drift)
			track, admitted, event = false, false, "reinicio"
		case 3:
			if broken {
				repair()
				event = "el disco vuelve"
			} else {
				repair, event = breakStore(t, root), "el disco falla"
			}
			broken = !broken
		case 4:
			track, admitted, event = !track, false, "entra o sale de pista"
		case 5:
			session++
			admitted, event = false, "otra sesión"
		case 6:
			if o != nil {
				until := max(paid, now) + int64(random.Intn(30_000))
				err := o.InstallOnline(credential(until), wall(now+drift), time.Duration(now-born)*time.Second)
				event = fmt.Sprint("renueva hasta +", until-start, ": ", err)
				if err == nil || errors.Is(err, services.ErrStorage) {
					limit = max(limit, until)
					low = min(low, max(now+drift, now))
				}
				if err == nil {
					paid, revoked = until, false
				}
			}
		case 7:
			if o != nil && random.Intn(3) == 0 {
				err := o.Invalidate(wall(now+drift), time.Duration(now-born)*time.Second)
				revoked, admitted = err == nil, false
				event = fmt.Sprint("revoca: ", err)
			}
		}
		if o == nil {
			if !broken {
				open()
				low, high = max(saved, now+drift), max(high, now+drift)
				if o == nil {
					t.Fatal(strings.Join(log, "\n"), "\nno abre con el disco sano")
				}
			} else {
				admitted = false
				continue
			}
		}
		snapshot := photo(track)
		snapshot.State.Session.ID = domain.SessionID(session)
		_, err := o.AdvanceObservedSession(snapshot, "", wall(now+drift), wall(now+drift), time.Duration(now-born)*time.Second)
		p := o.Policy()
		access := err == nil && p.State.PermitsAccess() && p.Engineer
		if !broken {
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
		if admitted && track && high < paid && !access {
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
			fail("b) acceso tras revocar")
		case access && !admitted && failing != 0 && now-failing > int64(storeMargin/time.Second):
			fail("b) empezó sin poder escribir, pasado el margen")
		}
		admitted = track && access
	}
}
