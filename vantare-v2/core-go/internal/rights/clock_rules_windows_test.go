package rights

import "testing"

// Al arrancar se tolera hasta clockSkew por detrás de lo guardado usando lo
// guardado; la marca de Windows no baja, así que no se encadenan retrocesos.
func TestStartupClockStepBackIsToleratedOnceAndGainsNothing(t *testing.T) {
	const paid = 10_000
	credential, keys := ownerKeys(t, paid, 90)
	root := t.TempDir()
	o := open(t, root, keys, wall(100))
	must(t, o.Install(credential, wall(100), 0))
	advance(t, o, photo(false), 5000, 4900)
	restart := func(at int64) {
		must(t, o.Close())
		o = open(t, root, keys, wall(at))
	}
	for range 3 {
		restart(4700)
		p := advance(t, o, photo(false), 4700, 0)
		if !p.State.PermitsAccess() || stored(t, o.store, "authority")["clock"].(map[string]any)["last_seen"] != rfc(5000) {
			t.Fatalf("la hora efectiva es la guardada: %+v", p)
		}
	}
	// Desde lo guardado, el tiempo sigue: 5000 + 5000 s monótonos caducan.
	if advance(t, o, photo(false), 4700, 5000).Engineer {
		t.Fatal("el reloj atrasado alarga lo pagado")
	}
	restart(4699)
	if p := advance(t, o, photo(false), 4699, 0); p.State.PermitsAccess() || !p.State.NeedsRecovery() {
		t.Fatalf("un retroceso mayor pide recuperación: %+v", p)
	}
}

// Con el tiempo anclado, atrasar Windows días no quita ni da un segundo.
func TestARunningClockSetBackNeitherCutsNorExtends(t *testing.T) {
	credential, keys := ownerKeys(t, 1_000_000, 999_000)
	o := open(t, t.TempDir(), keys, wall(999_100))
	must(t, o.Install(credential, wall(999_100), 0))
	race := photo(true)
	advance(t, o, race, 999_100, 0)
	for _, tick := range []int64{1, 450, 899} {
		if p := see(t, o, race, "", 100, 100, tick); !p.State.PermitsAccess() || p.State.NeedsRecovery() {
			t.Fatalf("tick %d: %+v", tick, p)
		}
	}
	// Pagado hasta 1 000 000; en pista, una hora más de margen.
	if !see(t, o, race, "", 100, 100, 900+3599).Engineer || see(t, o, race, "", 100, 100, 900+3600).Engineer {
		t.Fatal("el fin no es el pagado")
	}
}
