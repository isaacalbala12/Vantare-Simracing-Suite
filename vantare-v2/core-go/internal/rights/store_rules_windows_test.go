package rights

import (
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"vantare/core/internal/ipc"
)

// breakStore hace que ninguna marca pueda sustituir a authority.dpapi.
func breakStore(t *testing.T, root string) func() {
	t.Helper()
	path := document(root, "authority")
	must(t, os.Rename(path, path+".aparte"))
	must(t, os.Mkdir(path, 0o700))
	return func() {
		must(t, os.Remove(path))
		must(t, os.Rename(path+".aparte", path))
	}
}

// Quien ya estaba en pista no pierde el acceso; el fin de lo pagado se cumple y
// al salir de pista, con el margen gastado, se deniega.
func TestAFailingStoreKeepsTheTrackSessionUpToThePaidEnd(t *testing.T) {
	const paid = 10_000
	credential, keys := ownerKeys(t, paid, 90)
	root := t.TempDir()
	o := open(t, root, keys, wall(100))
	defer o.Close()
	must(t, o.Install(credential, wall(100), 0))
	race := photo(true)
	advance(t, o, race, 101, 1)
	repair := breakStore(t, root)
	defer repair()
	for _, at := range []int64{102, 1000, paid - 1, paid + 3599} {
		if p := advance(t, o, race, at, at-100); !p.Engineer {
			t.Fatalf("%d: cortado en pista: %+v", at, p)
		}
	}
	if advance(t, o, race, paid+3600, paid+3500).Engineer {
		t.Fatal("el almacén roto alarga lo pagado")
	}
}

// El abuso: bloquear el archivo y atrasar el reloj no da más que la sesión en
// curso. Al salir se deniega y no se vuelve a empezar sin poder escribir.
func TestBlockingTheStoreOnPurposeGainsOnlyTheCurrentSession(t *testing.T) {
	credential, keys := ownerKeys(t, 1_000_000, 90)
	root := t.TempDir()
	o := open(t, root, keys, wall(100))
	must(t, o.Install(credential, wall(100), 0))
	race, garage := photo(true), photo(false)
	advance(t, o, race, 101, 1)
	repair := breakStore(t, root)
	see(t, o, race, "", 50, 50, 2)
	if !see(t, o, race, "", 50, 50, 5000).Engineer {
		t.Fatal("cortado en la sesión en curso")
	}
	p, err := o.AdvanceObservedSession(garage, "", wall(50), wall(50), ticks(5001))
	if err == nil || p.State.PermitsAccess() || o.Policy().State.PermitsAccess() {
		t.Fatal("fuera de pista, con el margen gastado, se deniega")
	}
	if _, err := o.AdvanceObservedSession(race, "", wall(50), wall(50), ticks(5002)); err == nil {
		t.Fatal("otra sesión empezó sin poder escribir")
	}
	must(t, o.Close())
	if _, err := OpenOwner(root, keys, Devices{device}, 17, wall(101)); err == nil {
		t.Fatal("se abrió sin poder leer la autoridad")
	}
	repair()
}

// Fuera de pista: cinco minutos desde el primer fallo, y vuelve al repararse.
func TestAFailingStoreOutsideTheTrackHasFiveMinutes(t *testing.T) {
	credential, keys := ownerKeys(t, 1_000_000, 90)
	root := t.TempDir()
	o := open(t, root, keys, wall(100))
	defer o.Close()
	must(t, o.Install(credential, wall(100), 0))
	permits(t, o, 101, 1)
	repair := breakStore(t, root)
	margin := int64(storeMargin / time.Second)
	for _, after := range []int64{0, 60, margin} {
		if !permits(t, o, 102+after, 2+after) {
			t.Fatal("cortado dentro del margen", after)
		}
	}
	if _, err := o.AdvanceObservedSession(photo(false), "", wall(103+margin), wall(103+margin), ticks(3+margin)); err == nil ||
		o.Policy().State.PermitsAccess() && o.Policy().State.Kind != ipc.AccessStateUnavailable {
		t.Fatal("sigue pasado el margen", err)
	}
	repair()
	if !permits(t, o, 104+margin, 4+margin) {
		t.Fatal("no vuelve al repararse")
	}
}

// Un fallo pasajero al entrar en pista deniega esa publicación, no la carrera.
func TestATransientDenialIsEvaluatedAgain(t *testing.T) {
	credential, keys := ownerKeys(t, 1_000_000, 90)
	o := open(t, t.TempDir(), keys, wall(100))
	defer o.Close()
	must(t, o.Install(credential, wall(100), 0))
	advance(t, o, photo(false), 101, 10)
	race := photo(true)
	if _, err := o.AdvanceObservedSession(race, "", wall(102), wall(102), ticks(-1)); err == nil || o.Policy().State.PermitsAccess() {
		t.Fatal("el reloj monótono no retrocede", err)
	}
	if !advance(t, o, race, 103, 11).Engineer {
		t.Fatal("la denegación quedó fija")
	}
}

// No poder escribir al abrir impide empezar, y se levanta solo.
func TestAStoreUnwritableAtOpenHealsByItself(t *testing.T) {
	credential, keys := ownerKeys(t, 1_000_000, 90)
	root := t.TempDir()
	o := open(t, root, keys, wall(100))
	must(t, o.Install(credential, wall(100), 0))
	must(t, o.Close())
	release := hold(t, document(root, "authority"), windows.FILE_SHARE_READ)
	o = open(t, root, keys, wall(101))
	defer o.Close()
	if p, _ := o.AdvanceObservedSession(photo(true), "", wall(102), wall(102), ticks(1)); p.State.PermitsAccess() || o.Policy().State.PermitsAccess() {
		t.Fatal("empezó sin poder escribir")
	}
	release()
	if !advance(t, o, photo(true), 103, 2).Engineer {
		t.Fatal("sigue denegado con el disco sano")
	}
}
