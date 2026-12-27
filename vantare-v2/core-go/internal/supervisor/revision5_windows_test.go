package supervisor

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Revisión 5 (#3049): las que fallan demuestran el fallo. No se ha arreglado nada.

// La versión nueva se confirma al minuto, pero overlays y Hub siguen siendo
// imprescindibles toda la sesión: horas después, su caída cierra la grabación.
func TestRevision5OverlaysStopBeingEssentialOnceConfirmed(t *testing.T) {
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
	t.Setenv("VANTARE_BOOT_TOKEN", bootToken)
	root := t.TempDir()
	marker := filepath.Join(root, "boot-pending.json")
	if err := os.WriteFile(marker, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	config := setupConfig(t, "--instancia", "rev5")
	config.Installation = root
	services, _, _, err := (Wiring{}).setup(config)
	if err != nil {
		t.Fatal(err)
	}
	policies := make([]Policy, len(services))
	for i, s := range services {
		policies[i] = s.Policy
	}
	s := NewSession(policies, 3*time.Second, epoch)
	for _, a := range pulse(s, epoch, false, false) {
		start(s, a.index, epoch)
	}
	if err := os.Remove(marker); err != nil { // Installer.Confirm
		t.Fatal(err)
	}
	from := epoch.Add(3 * time.Hour)
	exit(s, 1, false, from)
	for now := from; now.Sub(from) < time.Minute; now = now.Add(50 * time.Millisecond) {
		for _, a := range pulse(s, now, false, false) {
			if a.kind == spawn {
				start(s, a.index, now)
				exit(s, a.index, false, now)
			}
		}
		if s.stopping {
			t.Fatalf("3 h después de confirmar, %s que cae cierra Vantare y la grabación a los %v",
				services[s.reasonIndex].Name, now.Sub(from))
		}
	}
}

// spawns cuenta los arranques en un rato de un proceso que siempre muere igual.
func spawns(policy Policy, held bool, ran, during time.Duration) (count int, stopped time.Duration) {
	s := NewSession([]Policy{CorePolicy(5), policy}, 3*time.Second, epoch)
	var died time.Time
	for now := epoch; now.Sub(epoch) < during; now = now.Add(50 * time.Millisecond) {
		if !died.IsZero() && !now.Before(died) {
			died = time.Time{}
			s.step(event{kind: exited, index: 1, held: held}, now)
		}
		for _, a := range pulse(s, now, false, false) {
			if a.kind != spawn {
				continue
			}
			start(s, a.index, now)
			if a.index == 1 {
				count++
				died = now.Add(ran)
			}
		}
		if s.stopping {
			return count, now.Sub(epoch)
		}
	}
	return count, 0
}

// Unos overlays que mueren siempre con «acceso denegado» deben acabar en la
// espera de 30 s, como los que mueren con otro código.
func TestRevision5AlwaysDeniedOverlaysBackOff(t *testing.T) {
	plain, _ := spawns(ConsumerPolicy(5), false, 200*time.Millisecond, time.Hour)
	denied, _ := spawns(ConsumerPolicy(5), true, 200*time.Millisecond, time.Hour)
	t.Logf("arranques en una hora: %d con código 1, %d con acceso denegado", plain, denied)
	if denied > 2*plain+60 {
		t.Errorf("relanzamiento cada ~%.1f s sin fin", 3600/float64(denied))
	}
}

// El instalador espera un minuto a la versión sin confirmar y solo rechaza la
// que sale sola antes; si no, la quita sin rechazarla.
func TestRevision5ADeniedHubIsRejectedWithinTheInstallersMinute(t *testing.T) {
	_, plain := spawns(Essential(HubPolicy(5)), false, 200*time.Millisecond, 5*time.Minute)
	_, denied := spawns(Essential(HubPolicy(5)), true, 200*time.Millisecond, 5*time.Minute)
	t.Logf("la sesión se cierra a los %v con código 1 y a los %v con acceso denegado", plain, denied)
	if denied == 0 || denied > time.Minute {
		t.Error("el instalador llega antes y no rechaza la versión")
	}
}

// Los overlays colgados al cerrar no pueden costar el «reiniciar para
// actualizar»: Run solo lo atiende con código 0.
func TestRevision5HungOverlaysDoNotLoseTheRestart(t *testing.T) {
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(stop)
	status := filepath.Join(t.TempDir(), "status")
	time.AfterFunc(1500*time.Millisecond, func() { _ = windows.SetEvent(stop) })
	code, err := supervise([]Service{
		{Name: "núcleo", Program: self("eof", "0"), Policy: CorePolicy(5)},
		{Name: "overlays", Program: self("child", status, "overlays", "--hang"), Policy: ConsumerPolicy(5)},
	}, nil, stop, 0, 0, time.Second, nil, nil)
	if code != 0 || err != nil {
		t.Fatalf("código %d, %v: la actualización pedida no se aplica al cerrar", code, err)
	}
}
