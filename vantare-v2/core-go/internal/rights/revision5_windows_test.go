package rights

import (
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"vantare/core/internal/ipc"
)

// Revisión 5 (#3049): cada prueba describe lo que se exige; la que falla
// demuestra el fallo. No se ha arreglado nada.

const month = 30 * day

// «Cerrar sesión» pulsado mientras el almacén aún no se ha podido abrir: la
// orden se rechaza y el acceso aparece solo en cuanto se abre.
func TestRevision5ARevocationBeforeTheStoreOpensIsNotForgotten(t *testing.T) {
	now := time.Now().Unix()
	root := t.TempDir()
	credential, keys := ownerKeys(t, now+month, now-day)
	o := open(t, root, keys, wall(now))
	must(t, o.Install(credential, wall(now), 0))
	must(t, o.Close())
	release := hold(t, document(root, "authority"), 0)
	h := startHost(t, photoName(t), Options{Root: root, Keys: keys, Devices: Devices{Legacy: device}, Epoch: 1, Nonce: "n"}, anyPeer)
	answer := ask(t, h, ipc.ControlCommandInvalidate, "")
	if answer.Error != nil {
		t.Logf("respuesta a la revocación: %s", *answer.Error)
	}
	release()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if p := h.state2(); p.Engineer {
			t.Fatalf("acceso %s después de revocar", p.State.Kind)
		}
	}
}

// La revocación que el disco no dejó escribir se ve en el momento, pero nadie la
// vuelve a escribir: con el disco ya sano, reiniciar devuelve el acceso.
func TestRevision5ARevocationSurvivesARestartOnceTheDiskHeals(t *testing.T) {
	credential, keys := ownerKeys(t, 1_000_000, 90)
	root := t.TempDir()
	o := open(t, root, keys, wall(100))
	must(t, o.Install(credential, wall(100), 0))
	advance(t, o, photo(false), 101, 1)
	repair := breakStore(t, root)
	if o.Invalidate(wall(102), ticks(2)) == nil {
		t.Fatal("el disco no fallaba")
	}
	if o.Policy().State.PermitsAccess() {
		t.Fatal("ni siquiera en el momento")
	}
	repair()
	for at := int64(103); at < 700; at += 60 { // diez minutos con el disco sano
		_, _ = o.AdvanceObservedSession(photo(false), "", wall(at), wall(at), ticks(at-100))
	}
	must(t, o.Close())
	o = open(t, root, keys, wall(701))
	if advance(t, o, photo(false), 702, 1).Engineer {
		t.Fatal("el acceso revocado vuelve al reiniciar")
	}
}

// Una instalación parada en el disco retiene el turno de las órdenes: la
// revocación no se ve hasta que el disco vuelve.
func TestRevision5ARevocationDoesNotWaitForAnInstallStuckOnDisk(t *testing.T) {
	h, renewed, release := stalledHost(t)
	installed := make(chan ipc.ControlResponse, 1)
	revoked := make(chan ipc.ControlResponse, 1)
	go func() { installed <- ask(t, h, ipc.ControlCommandInstall, renewed) }()
	waiting(t, h.owner.disk)
	go func() { revoked <- ask(t, h, ipc.ControlCommandInvalidate, "") }()
	time.Sleep(3 * time.Second)
	kind := h.state2().State.Kind
	release()
	<-installed
	<-revoked
	if kind != ipc.AccessStateRevoked {
		t.Fatalf("3 s después de revocar sigue %s", kind)
	}
}

// El reloj de Windows salta 60 días un instante en carrera y vuelve; la persona
// tiene 30 días pagados y no hay internet.
func TestRevision5AForwardClockGlitchDoesNotEndAPaidRace(t *testing.T) {
	const start = int64(1_800_000_000)
	credential, keys := ownerKeys(t, start+month, start-day)
	root := t.TempDir()
	o := open(t, root, keys, wall(start))
	must(t, o.Install(credential, wall(start), 0))
	race := photo(true)
	if !advance(t, o, race, start+10, 10).Engineer {
		t.Fatal("sin acceso de partida")
	}
	see(t, o, race, "", start+10, start+2*month, 11)
	if p := see(t, o, race, "", start+10, start+12, 12); !p.Engineer {
		t.Errorf("con el reloj ya bien, en carrera: %s", p.State.Kind)
	}
	if p := see(t, o, race, "", start+10, start+7200, 7200); !p.Engineer {
		t.Errorf("dos horas después: %s", p.State.Kind)
	}
	must(t, o.Close())
	o = open(t, root, keys, wall(start+7300))
	if p := advance(t, o, photo(false), start+7300, 1); !p.State.PermitsAccess() {
		t.Errorf("tras reiniciar: %s", p.State.Kind)
	}
}

// Mismo salto, pero con internet y cambio de cuenta: cerrar sesión fija la
// frontera en la hora mala y ninguna credencial nueva entra hasta esa fecha.
func TestRevision5ChangingAccountAfterAClockGlitchIsPossible(t *testing.T) {
	const start = int64(1_800_000_000)
	s := newSigner(t, "test")
	issue := func(at int64) string { return s.credential(t, at, ownerGrant(start+month)) }
	o := open(t, t.TempDir(), s.public, wall(start))
	must(t, o.InstallOnline(issue(start), wall(start), 0))
	advance(t, o, photo(false), start+10, 10)
	advance(t, o, photo(false), start+2*day, 11) // un instante dos días adelantado
	advance(t, o, photo(false), start+12, 12)
	must(t, o.Invalidate(wall(start+20), ticks(20)))
	for _, later := range []int64{30, 3600, day} {
		if err := o.InstallOnline(issue(start+later), wall(start+later), ticks(later)); err != nil {
			t.Errorf("%d s después, entrar con internet y reloj bueno: %v (%s)", later, err, o.Policy().State.Kind)
		}
	}
}

// Límite conocido (cerrarlo pide otro formato en disco): dejar escribir una
// marca, bloquear el archivo, jugar, matar el núcleo, atrasar el reloj y repetir
// gana por ciclo exactamente la sesión jugada, y la marca guardada no retrocede.
func TestRevision5BlockingAndSettingBackGainsOnlyTheSessionPerCycle(t *testing.T) {
	const start, paidFor = int64(1_800_000_000), int64(10 * 3600)
	credential, keys := ownerKeys(t, start+paidFor, start-day)
	root := t.TempDir()
	o := open(t, root, keys, wall(start))
	must(t, o.Install(credential, wall(start), 0))
	played := int64(0)
	for cycle := range int64(20) {
		at := start + 2*cycle
		advance(t, o, photo(true), at, 0)
		repair := breakStore(t, root)
		if advance(t, o, photo(true), at+8*3600, 8*3600).Engineer {
			played += 8 * 3600
		}
		repair()
		// El núcleo muere sin escribir nada más.
		o.authority = nil
		must(t, o.Close())
		o = open(t, root, keys, wall(at+2))
		if seen := stored(t, o.store, "authority")["clock"].(map[string]any)["last_seen"]; seen != rfc(at+2) {
			t.Fatalf("ciclo %d: la marca es %v, se esperaba %v", cycle, seen, rfc(at+2))
		}
	}
	if played != 20*8*3600 {
		t.Fatalf("cambió lo que se gana por ciclo: %d h en 20 ciclos", played/3600)
	}
}

// Límite conocido: lo mismo se gana copiando la carpeta y restaurándola, sin
// bloquear nada.
func TestRevision5RestoringACopyGainsOneSessionPerCycle(t *testing.T) {
	const start, paidFor = int64(1_800_000_000), int64(10 * 3600)
	credential, keys := ownerKeys(t, start+paidFor, start-day)
	root := t.TempDir()
	o := open(t, root, keys, wall(start))
	must(t, o.Install(credential, wall(start), 0))
	must(t, o.Close())
	copied := contents(t, document(root, "authority"))
	played := int64(0)
	for range 20 {
		must(t, os.WriteFile(document(root, "authority"), copied, 0o600))
		o = open(t, root, keys, wall(start+1))
		advance(t, o, photo(true), start+1, 1)
		if advance(t, o, photo(true), start+8*3600, 8*3600).Engineer {
			played += 8 * 3600
		}
		must(t, o.Close())
	}
	if played != 20*8*3600 {
		t.Fatalf("cambió lo que se gana por ciclo: %d h en 20 ciclos", played/3600)
	}
}

// Límite conocido: un núcleo relanzado en carrera con la autoridad ocupada no
// concede hasta poder leerla (sin leerla no sabe qué derechos hay, y fiarse de
// quien lo lanza lo haría autoridad). Vuelve solo en cuanto se libera.
func TestRevision5ACoreRestartInRaceWithTheFileBusyWaitsForIt(t *testing.T) {
	now := time.Now().Unix()
	root := t.TempDir()
	credential, keys := ownerKeys(t, now+month, now-day)
	o := open(t, root, keys, wall(now))
	must(t, o.Install(credential, wall(now), 0))
	advance(t, o, photo(true), now, 1)
	must(t, o.Close())
	release := hold(t, document(root, "authority"), windows.FILE_SHARE_READ)
	h := startHost(t, photoName(t), Options{Root: root, Keys: keys, Devices: Devices{Legacy: device}, Epoch: 1}, anyPeer)
	h.Publish(photo(true))
	time.Sleep(time.Second)
	if p := h.state2(); p.State.PermitsAccess() {
		t.Fatalf("concede sin haber podido leer la autoridad: %s", p.State.Kind)
	}
	release()
	for end := time.Now().Add(5 * time.Second); !h.state2().Engineer; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("libre hace 5 s y sigue %s", h.state2().State.Kind)
		}
	}
}

// En carrera, Windows corrige dos minutos hacia atrás y la renovación urgente
// llega con el mismo fin pagado: la hora de gracia de la carrera se conserva,
// como cuando el reloj no se movió.
func TestRevision5RenewingInRaceKeepsTheGraceHour(t *testing.T) {
	const start, end = int64(1_800_000_000), int64(1_800_000_000) + 3600
	for name, step := range map[string]int64{"reloj quieto": 0, "corregido -2 min": -120} {
		t.Run(name, func(t *testing.T) {
			s := newSigner(t, "test")
			issue := func(at int64) string { return s.credential(t, at, ownerGrant(end)) }
			o := open(t, t.TempDir(), s.public, wall(start))
			must(t, o.Install(issue(start-day), wall(start), 0))
			race := photo(true)
			see(t, o, race, "", start+10, start+10, 10)
			see(t, o, race, "", start+10, start+1000+step, 1000)
			must(t, o.InstallOnline(issue(start+1010+step), wall(start+1010+step), ticks(1010)))
			see(t, o, race, "", start+10, start+1020+step, 1020)
			if !see(t, o, race, "", start+10, end+600+step, 3600+600).Engineer {
				t.Error("cortado en carrera a los 10 min de caducar, con una hora de gracia")
			}
		})
	}
}
