package engineer

import (
	"bytes"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
	"vantare/core/internal/launcher"
)

func TestMuteKeyFormat(t *testing.T) {
	for raw, want := range map[string]launcher.Hotkey{
		"F1": {VirtualKey: 0x70}, "f11": {VirtualKey: 0x7a}, "f13": {VirtualKey: 0x7c}, " f24 ": {VirtualKey: 0x87},
		"ctrl+shift+m": {Modifiers: 6, VirtualKey: 'M'}, "alt+5": {Modifiers: 1, VirtualKey: '5'}, "f": {},
	} {
		key, err := ParseMuteKey(raw)
		if raw == "f" { // la letra F sola no vale
			if err == nil {
				t.Error(raw, key)
			}
			continue
		}
		if err != nil || key == nil || *key != want {
			t.Error(raw, key, err)
		}
	}
	for _, raw := range []string{"f0", "f12", "f25", "f01", "f+1", "m", "5", "ctrl+f1", "ctrl+c", "win+l", "shift", "ctrl+esc"} {
		if key, err := ParseMuteKey(raw); err == nil {
			t.Error("aceptada", raw, key)
		}
	}
	if key, err := ParseMuteKey("  "); key != nil || err != nil {
		t.Fatal("sin tecla", key, err)
	}
}

// fakeKeyboard anota lo que se pide a Windows; no registra ni simula nada.
type fakeKeyboard struct {
	calls   []string
	presses int
	busy    bool
}

func (k *fakeKeyboard) register(h launcher.Hotkey) error {
	k.calls = append(k.calls, "register "+string(rune(h.VirtualKey)))
	if k.busy {
		return windows.ERROR_HOTKEY_ALREADY_REGISTERED
	}
	return nil
}

func (k *fakeKeyboard) release() { k.calls = append(k.calls, "release") }

func (k *fakeKeyboard) pressed() bool {
	if k.presses == 0 {
		return false
	}
	k.presses--
	return true
}

func TestMuteKeySilencesUntilTheNextSession(t *testing.T) {
	r := radio(t, LocaleEs, "fixture")
	voice := &countedVoice{}
	r.voice = voice
	local := NewLocal(filepath.Join(t.TempDir(), "engineer.json"), DefaultSettings(), "")
	keys := &fakeKeyboard{}
	local.mute.keys = keys
	settings := func(key string) {
		configure(t, r, func(c *ipc.EngineerSettings2) { c.Volume, c.MuteKey = 100, key })
		r.connection = ipc.EngineerConnectionLive // la foto siguiente, con el juego en marcha
	}
	press := func(granted bool) ipc.EngineerMute {
		t.Helper()
		keys.presses = 1
		check(t, local.Keyboard(r, granted, time.Now()))
		keys.presses = 0
		return local.status.Mute
	}
	settings("alt+a")
	var out bytes.Buffer
	s := fuelSession(1, 1)
	ingest(t, r, s, Applied{}, 0, &out)
	if len(voice.played) != 1 || !r.Status(0, nil).Delivery.Speaking {
		t.Fatal("no suena", voice.played)
	}
	if got := press(true); got != (ipc.EngineerMute{Muted: true, Key: "alt+a", State: ipc.MuteKeyRegistered}) {
		t.Fatal(got)
	}
	st := r.Status(0, nil).Delivery
	if st.Speaking || st.History[0].Audio != ipc.AudioOutcomeCancelled || voice.until != 0 {
		t.Fatal("no cortó lo que sonaba", st)
	}
	// Callado, el aviso sale escrito y la prueba dice por qué no suena.
	out.Reset()
	s.Sequence++
	s.State.Flags = domain.Reliable([]domain.Flag{yellow(session)})
	ingest(t, r, s, Applied{}, ms, &out)
	said := spoken(lines(t, &out))
	if len(said) != 1 || said[0]["voice"] != "disabled" || len(voice.played) != 1 || r.Preview("flags.blue", ms) != ipc.PreviewMuted {
		t.Fatal(said, voice.played)
	}
	// Otra foto de la misma sesión y guardar otros ajustes no le devuelven la voz.
	configure(t, r, func(c *ipc.EngineerSettings2) { c.Volume, c.MuteKey = 50, "alt+a" })
	s.Sequence++
	ingest(t, r, s, Applied{}, 2*ms, &out)
	if !r.muted {
		t.Fatal("se descalló solo")
	}
	s = fuelSession(1, 2)
	s.Sequence = 40
	ingest(t, r, s, Applied{}, 3*ms, &out)
	if r.muted {
		t.Fatal("una sesión nueva empieza hablando")
	}
	// Cambiar de tecla suelta la anterior; quitarla devuelve la voz.
	press(true)
	settings("alt+b")
	if got := press(true); got.Muted || got.Key != "alt+b" { // segunda pulsación: vuelve a hablar
		t.Fatal(got)
	}
	press(true)
	settings("")
	check(t, local.Keyboard(r, true, time.Now()))
	if got := local.status.Mute; got != (ipc.EngineerMute{State: ipc.MuteKeyNone}) {
		t.Fatal(got)
	}
	want := []string{"register A", "release", "register B", "release"}
	if !slices.Equal(keys.calls, want) {
		t.Fatal(keys.calls)
	}

	// Usada por otro, mal escrita o sin concesión: no se registra y se dice.
	keys.calls, keys.busy = nil, true
	settings("alt+a")
	if got := press(true); got.State != ipc.MuteKeyInUse || got.Muted {
		t.Fatal(got)
	}
	settings("f12")
	if got := press(true); got.State != ipc.MuteKeyInvalid {
		t.Fatal(got)
	}
	keys.busy = false
	settings("alt+a")
	if got := press(false); got.State != ipc.MuteKeyNone || got.Muted {
		t.Fatal(got)
	}
	press(true)
	local.ReleaseKey()
	if !slices.Equal(keys.calls, []string{"register A", "register A", "release"}) {
		t.Fatal(keys.calls)
	}
}

// Contra Windows de verdad, sin pulsar nada: la tecla queda cogida hasta que se
// suelta.
func TestMuteKeyRegistrationIsReal(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	other := func() error {
		result := make(chan error)
		go func() {
			runtime.LockOSThread() // otro hilo; muere con la goroutine
			key, _ := ParseMuteKey("ctrl+shift+alt+9")
			err := winKeyboard{}.register(*key)
			if err == nil {
				winKeyboard{}.release()
			}
			result <- err
		}()
		return <-result
	}
	if err := other(); err != nil {
		t.Skip("la combinación de prueba está ocupada en este equipo:", err)
	}
	var mute muteKey
	mute.apply("ctrl+shift+alt+9", time.Now())
	defer mute.release()
	if mute.state != ipc.MuteKeyRegistered || mute.board().pressed() {
		t.Fatal(mute.state)
	}
	var second muteKey
	if second.apply("ctrl+shift+alt+9", time.Now()); second.state != ipc.MuteKeyInUse {
		t.Fatal(second.state)
	}
	mute.apply("", time.Now())
	if err := other(); err != nil {
		t.Fatal("no se soltó", err)
	}
}
