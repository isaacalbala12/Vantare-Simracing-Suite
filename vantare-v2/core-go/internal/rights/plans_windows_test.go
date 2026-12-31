package rights

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"testing"

	"vantare/core/internal/ipc"
	"vantare/core/internal/license"
)

// La tabla de planes de Isaac (26 y 27-dic-2026), con credenciales firmadas:
// planes × módulos × en pruebas o fuera × estado de la cuenta. El interruptor
// «Funciones en pruebas» es del Hub: tests/plans.test.ts.
func TestPlansOpenWhatTheTableSays(t *testing.T) {
	const expiry = start + 10
	type opens struct{ engineer, strategy, analysis, calendar, allWidgets bool }
	var (
		none     = opens{}
		free     = opens{calendar: true}
		pro      = opens{calendar: true, allWidgets: true}
		all      = opens{true, true, true, true, true}
		released = slices.Clone(inTesting)
	)
	t.Cleanup(func() { inTesting = released })
	for _, plan := range []struct {
		name                        string
		caps                        []license.Capability
		testing, released, afterEnd opens
	}{
		{"gratis", nil, free, free, free},
		{"pro", []license.Capability{paid("vantare.plan.pro", expiry)}, pro, all, free},
		{"founders", []license.Capability{perpetual("vantare.plan.founders")}, all, all, all},
		{"tester", []license.Capability{paid("vantare.operational.tester", expiry)}, all, all, free},
		{"nightly", []license.Capability{paid("vantare.operational.nightly_tester", expiry)}, all, all, free},
		// La edición de lanzamiento conserva su recorte: solo Calendario.
		{"launch_v1", []license.Capability{perpetual("vantare.edition.launch_v1")}, free, free, free},
	} {
		for _, out := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/fuera de pruebas %v", plan.name, out), func(t *testing.T) {
				inTesting = released
				current := plan.testing
				if out {
					inTesting, current = nil, plan.released
				}
				check := func(when string, p ipc.Policy, want opens) {
					t.Helper()
					widgets := p.State.PermitsAccess() && p.Catalog.AllowsWidget("radar")
					if got := (opens{p.Engineer, p.Strategy, p.Analysis, p.Calendar, widgets}); got != want {
						t.Errorf("%s: %+v, se esperaba %+v", when, got, want)
					}
				}
				s, root := newSigner(t, "test"), t.TempDir()
				o := open(t, root, s.public, wall(start))
				check("sin verificar", advance(t, o, photo(false), start, 0), none)
				must(t, o.Install(s.credential(t, start-1, plan.caps), wall(start), 0))
				check("al día", advance(t, o, photo(false), start, 0), current)
				check("caducada, sin conexión", advance(t, o, photo(false), expiry, 10), plan.afterEnd)
				check("días sin conexión", advance(t, o, photo(false), start+30*86400, 30*86400), plan.afterEnd)

				// Windows vuelve atrás: nada hasta comprobarlo con el servidor.
				must(t, o.Close())
				o = open(t, root, s.public, wall(start))
				_, _ = o.AdvanceObservedSession(photo(false), "", wall(start), wall(start), 0)
				check("reloj atrasado", o.Policy(), none)

				must(t, o.InstallOnline(s.credential(t, start+1, plan.caps), wall(start+1), ticks(1)))
				check("comprobada otra vez", advance(t, o, photo(false), start+1, 1), current)
				must(t, o.Invalidate(wall(start+2), ticks(2)))
				check("bloqueada", advance(t, o, photo(false), start+2, 2), none)
				must(t, o.Close())
				o = open(t, root, s.public, wall(start+3))
				check("bloqueada, tras reiniciar", advance(t, o, photo(false), start+3, 0), none)
			})
		}
	}
}

// Devolver una compra trae una credencial nueva sin el plan: queda Gratis.
func TestARefundLeavesOnlyWhatIsFree(t *testing.T) {
	for _, bought := range []license.Capability{paid("vantare.plan.pro", start+1000), perpetual("vantare.plan.founders")} {
		s := newSigner(t, "test")
		o := open(t, t.TempDir(), s.public, wall(start))
		must(t, o.Install(s.credential(t, start-1, []license.Capability{bought}), wall(start), 0))
		must(t, o.InstallOnline(s.credential(t, start+1, nil), wall(start+1), ticks(1)))
		p := advance(t, o, photo(false), start+1, 1)
		if p.Catalog != ipc.CatalogAccessFree {
			t.Errorf("%s: %+v", bought.Key, p)
		}
		equalModules(t, p, false, false, false, true)
	}
}

// El Hub pide el interruptor para lo que el núcleo tiene en pruebas, salvo el
// Ingeniero: va solo con su permiso, no con «Análisis y Estrategia» (#3049).
func TestTheHubKnowsTheSameModulesInTesting(t *testing.T) {
	source, err := os.ReadFile("../../../hub-web/src/renderer/app/navigation.ts")
	must(t, err)
	list := regexp.MustCompile(`(?s)const inTesting[^=]*= \[(.*?)\]`).FindSubmatch(source)
	if list == nil {
		t.Fatal("navigation.ts sin inTesting")
	}
	var hub []string
	for _, name := range regexp.MustCompile(`"(\w+)"`).FindAllSubmatch(list[1], -1) {
		hub = append(hub, "vantare.module."+string(name[1]))
	}
	slices.Sort(hub)
	core := slices.DeleteFunc(slices.Sorted(slices.Values(inTesting)), func(key string) bool { return key == moduleEngineer })
	if !slices.Equal(hub, core) {
		t.Fatalf("Hub %v, núcleo %v", hub, core)
	}
}
