package rights

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"vantare/core/internal/ipc"
)

// Revisión 2 (#3049): cada prueba describe lo que el usuario espera; las que
// fallan demuestran el fallo. No se ha arreglado nada.

const day = 24 * 60 * 60

// Windows corrige la hora 1 s hacia atrás en plena carrera, sin internet.
func TestRevision2ASmallClockStepBackDoesNotEndAccessInRace(t *testing.T) {
	now := time.Now().Unix()
	credential, keys := ownerKeys(t, now+30*day, now-day)
	o := open(t, t.TempDir(), keys, wall(now))
	defer o.Close()
	must(t, o.Install(credential, wall(now), 0))
	race := photo(true)
	if !advance(t, o, race, now+10, 10).State.PermitsAccess() {
		t.Fatal("sin acceso de partida")
	}
	_, _ = o.AdvanceObservedSession(race, "", wall(now+10), wall(now+9), ticks(11))
	for _, later := range []int64{20, 60, 3600, 3 * 3600} {
		p, _ := o.AdvanceObservedSession(race, "", wall(now+10), wall(now+later), ticks(later))
		t.Logf("%5d s después, con el reloj ya por delante: %s", later, p.State.Kind)
		if !p.State.PermitsAccess() {
			t.Errorf("acceso cortado %d s después, con 30 días pagados", later)
		}
	}
}

// El mismo salto fuera de pista se cura solo: el corte permanente es solo en carrera.
func TestRevision2TheSameStepOutsideTheTrackHeals(t *testing.T) {
	now := time.Now().Unix()
	credential, keys := ownerKeys(t, now+30*day, now-day)
	o := open(t, t.TempDir(), keys, wall(now))
	defer o.Close()
	must(t, o.Install(credential, wall(now), 0))
	advance(t, o, photo(false), now+10, 10)
	_, _ = o.AdvanceObservedSession(photo(false), "", wall(now+9), wall(now+9), ticks(11))
	if !permits(t, o, now+20, 20) {
		t.Fatal("tampoco se cura en el garaje")
	}
}

func raceHost(t *testing.T) (*Host, string) {
	t.Helper()
	now := time.Now().Unix()
	root := t.TempDir()
	credential, keys := ownerKeys(t, now+30*day, now-day)
	o := open(t, root, keys, wall(now))
	must(t, o.Install(credential, wall(now), 0))
	must(t, o.Close())
	h := startHost(t, photoName(t), Options{Root: root, Keys: keys, Devices: Devices{Legacy: device}, Epoch: uint64(time.Now().UnixMilli())}, anyPeer)
	h.Publish(photo(true))
	for end := time.Now().Add(5 * time.Second); !h.state2().State.PermitsAccess() || !h.state2().Live; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("sin acceso de partida", h.state2().State)
		}
	}
	return h, root
}

func (h *Host) state2() ipc.Policy {
	h.stateMu.Lock()
	defer h.stateMu.Unlock()
	return h.policy
}

func lostAccess(h *Host, during time.Duration) (lost time.Duration, kind string) {
	const step = 5 * time.Millisecond
	for end := time.Now().Add(during); time.Now().Before(end); time.Sleep(step) {
		if p := h.state2(); !p.State.PermitsAccess() {
			lost += step
			kind = p.State.Kind
		}
	}
	return lost, kind
}

// Otro programa (antivirus, copia de seguridad) tiene abierto authority.dpapi 4 s
// durante la carrera: en exclusiva, o solo leyendo y compartiéndolo todo.
func TestRevision2AnotherProgramReadingAuthorityDoesNotCutAccessInRace(t *testing.T) {
	for name, share := range map[string]uint32{
		"en exclusiva":           0,
		"leyendo y compartiendo": windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE,
	} {
		t.Run(name, func(t *testing.T) {
			h, root := raceHost(t)
			release := hold(t, document(root, "authority"), share)
			lost, _ := lostAccess(h, 4*time.Second)
			release()
			after, _ := lostAccess(h, 4*time.Second)
			t.Logf("sin acceso ~%v de 4 s abierto y ~%v de 4 s ya cerrado", lost, after)
			if lost+after > 0 {
				t.Error("overlays Pro apagados en carrera por un archivo ocupado")
			}
		})
	}
}

// Con internet se recupera: la renovación en línea quita la denegación.
func TestRevision2OnlineRenewalHealsTheClockStepBack(t *testing.T) {
	now := time.Now().Unix()
	s := newSigner(t, "test")
	issue := func(at int64) string { return s.credential(t, at, ownerGrant(now+30*day)) }
	o := open(t, t.TempDir(), s.public, wall(now))
	defer o.Close()
	must(t, o.Install(issue(now-day), wall(now), 0))
	race := photo(true)
	advance(t, o, race, now+10, 10)
	_, _ = o.AdvanceObservedSession(race, "", wall(now+10), wall(now+9), ticks(11))
	must(t, o.InstallOnline(issue(now+20), wall(now+20), ticks(20)))
	if !advance(t, o, race, now+21, 21).State.PermitsAccess() {
		t.Fatal("ni renovando en línea vuelve")
	}
}

// Disco lleno o carpeta sin permiso: nada se puede crear en el almacén.
func TestRevision2AFullDiskDoesNotCutAccessInRace(t *testing.T) {
	h, root := raceHost(t)
	dir := namespace(root)
	sid, err := windows.GetCurrentProcessToken().GetTokenUser()
	must(t, err)
	set := func(sddl string) {
		sd, err := windows.SecurityDescriptorFromString(sddl)
		must(t, err)
		dacl, _, err := sd.DACL()
		must(t, err)
		must(t, windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil))
	}
	me := sid.User.Sid.String()
	set("D:P(D;;0x2;;;" + me + ")(A;OICI;FA;;;" + me + ")") // no se pueden crear archivos
	defer set("D:P(A;OICI;FA;;;" + me + ")")
	if f, err := os.Create(filepath.Join(dir, "x.tmp")); err == nil {
		f.Close()
		t.Fatal("la carpeta sigue admitiendo archivos")
	}
	lost, kind := lostAccess(h, 5*time.Second)
	t.Logf("sin acceso ~%v de 5 s (%s)", lost, kind)
	if lost > 0 {
		t.Error("overlays Pro apagados en carrera porque no se puede escribir")
	}
}

// El almacén está ocupado un segundo justo al arrancar (o relanzar) el núcleo.
func TestRevision2AStoreBusyForASecondAtStartRecoversByItself(t *testing.T) {
	now := time.Now().Unix()
	root := t.TempDir()
	credential, keys := ownerKeys(t, now+30*day, now-day)
	o := open(t, root, keys, wall(now))
	must(t, o.Install(credential, wall(now), 0))
	must(t, o.Close())
	for _, name := range []string{"owner.lock", "authority.dpapi"} {
		release := hold(t, filepath.Join(namespace(root), name), 0)
		h := startHost(t, photoName(t), Options{Root: root, Keys: keys, Devices: Devices{Legacy: device}, Epoch: 1}, anyPeer)
		h.Publish(photo(true))
		time.Sleep(time.Second)
		release()
		time.Sleep(4 * time.Second)
		if p := h.state2(); !p.State.PermitsAccess() {
			t.Errorf("%s libre hace 4 s y sigue %s (dueño abierto: %v)", name, p.State.Kind, h.owner != nil)
		}
		must(t, h.Close())
	}
}

// Horas de sondeo de derechos: ni handles ni goroutines crecen.
func TestRevision2ThousandsOfReadsLeakNothing(t *testing.T) {
	now := time.Now().Unix()
	root, name := t.TempDir(), photoName(t)
	credential, keys := ownerKeys(t, now+30*day, now-day)
	o := open(t, root, keys, wall(now))
	must(t, o.Install(credential, wall(now), 0))
	must(t, o.Close())
	h := startHost(t, name, Options{Root: root, Keys: keys, Devices: Devices{Legacy: device}, Epoch: 1}, anyPeer)
	image, err := os.Executable()
	must(t, err)
	feed, err := ipc.ConnectFeed(name, image)
	must(t, err)
	must(t, feed.Close())
	count := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessHandleCount")
	measure := func() (uint32, int, uint64) {
		var handles uint32
		count.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&handles)))
		var m runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m)
		return handles, runtime.NumGoroutine(), m.HeapAlloc
	}
	message := request(t, ipc.ControlVersion, 1, "", "Read", "")
	run := func(n int) {
		for range n {
			h.Publish(photo(true))
			send(t, name, message)
		}
	}
	run(200)
	h0, g0, m0 := measure()
	run(3000)
	time.Sleep(200 * time.Millisecond)
	h1, g1, m1 := measure()
	t.Logf("handles %d→%d goroutines %d→%d heap %d→%d", h0, h1, g0, g1, m0, m1)
	if h1 > h0+20 || g1 > g0+5 || m1 > m0+4<<20 {
		t.Error("crece")
	}
}
