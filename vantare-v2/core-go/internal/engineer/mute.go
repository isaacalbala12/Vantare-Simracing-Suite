package engineer

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"vantare/core/internal/ipc"
	"vantare/core/internal/launcher"
)

// La tecla de callarlo usa RegisterHotKey: no pone ganchos, no simula pulsaciones
// y no toca el juego. Todo va en el hilo de la radio, que debe estar fijado.
const (
	muteHotkeyID = 1
	wmHotkey     = 0x0312
	modNoRepeat  = 0x4000
	pmRemove     = 1
	muteRetry    = 5 * time.Second // la tecla ocupada puede quedar libre
)

var (
	user32           = windows.NewLazySystemDLL("user32.dll")
	registerHotKey   = user32.NewProc("RegisterHotKey")
	unregisterHotKey = user32.NewProc("UnregisterHotKey")
	peekMessage      = user32.NewProc("PeekMessageW")
)

// keyboard es lo que se pide a Windows; las pruebas lo sustituyen.
type keyboard interface {
	register(launcher.Hotkey) error
	release()
	pressed() bool // consume una pulsación pendiente
}

type winKeyboard struct{}

func (winKeyboard) register(k launcher.Hotkey) error {
	ok, _, err := registerHotKey.Call(0, muteHotkeyID, uintptr(k.Modifiers|modNoRepeat), uintptr(k.VirtualKey))
	if ok == 0 {
		return err
	}
	return nil
}

func (winKeyboard) release() {
	if ok, _, err := unregisterHotKey.Call(0, muteHotkeyID); ok == 0 {
		fmt.Fprintf(os.Stderr, "soltar la tecla Engineer: %v\n", err)
	}
}

func (winKeyboard) pressed() bool {
	var message struct {
		window         uintptr
		id             uint32
		wParam, lParam uintptr
		time           uint32
		x, y           int32
		private        uint32
	}
	ok, _, _ := peekMessage.Call(uintptr(unsafe.Pointer(&message)), 0, wmHotkey, wmHotkey, pmRemove)
	return ok != 0
}

// ProbeKey dice si Windows deja registrar la tecla: la registra y la suelta al
// momento. La usa el Hub al elegirla.
func ProbeKey(key launcher.Hotkey) error {
	runtime.LockOSThread() // el registro es del hilo que lo hace
	defer runtime.UnlockOSThread()
	board := winKeyboard{}
	if err := board.register(key); err != nil {
		return err
	}
	board.release()
	return nil
}

// ParseMuteKey admite F1 a F11 y F13 a F24 solas, o modificadores más una letra
// o número (como el Lanzador). Vacío es «sin tecla»: nil sin error. F12 es del
// depurador de Windows.
func ParseMuteKey(raw string) (*launcher.Hotkey, error) {
	key := strings.ToLower(strings.TrimSpace(raw))
	if digits, ok := strings.CutPrefix(key, "f"); ok && digits != "" && !strings.Contains(digits, "+") {
		n, err := strconv.Atoi(digits)
		if err != nil || strconv.Itoa(n) != digits || n < 1 || n > 24 || n == 12 {
			return nil, errors.New("tecla: F1 a F11 o F13 a F24")
		}
		return &launcher.Hotkey{VirtualKey: uint32(0x70 + n - 1)}, nil
	}
	return launcher.ParseHotkey(key)
}

// muteKey recuerda la tecla pedida y si es nuestra.
type muteKey struct {
	keys  keyboard // nil: el teclado de Windows
	raw   string
	held  bool
	state ipc.MuteKeyState
	tried time.Time
}

func (m *muteKey) board() keyboard {
	if m.keys == nil {
		m.keys = winKeyboard{}
	}
	return m.keys
}

// apply suelta la anterior y registra raw; solo actúa cuando cambia o, si estaba
// ocupada, cada muteRetry.
func (m *muteKey) apply(raw string, now time.Time) {
	again := raw == m.raw && m.state != ""
	busy := m.state == ipc.MuteKeyInUse || m.state == ipc.MuteKeyFailed
	if again && (!busy || now.Sub(m.tried) < muteRetry) {
		return
	}
	m.release()
	m.raw, m.state, m.tried = raw, ipc.MuteKeyNone, now
	key, err := ParseMuteKey(raw)
	switch {
	case err != nil:
		m.state = ipc.MuteKeyInvalid
	case key == nil:
	default:
		if err := m.board().register(*key); err != nil {
			if !again {
				fmt.Fprintf(os.Stderr, "tecla Engineer %s: %v\n", raw, err)
			}
			m.state = ipc.MuteKeyFailed
			if errors.Is(err, windows.ERROR_HOTKEY_ALREADY_REGISTERED) {
				m.state = ipc.MuteKeyInUse
			}
			return
		}
		m.held, m.state = true, ipc.MuteKeyRegistered
	}
}

func (m *muteKey) release() {
	if m.held {
		m.board().release()
		m.held = false
	}
}

// Keyboard registra la tecla de los ajustes y atiende sus pulsaciones. Solo se
// coge con el juego en marcha: fuera de pista es de los demás programas.
func (l *Local) Keyboard(radio *Radio, granted bool, now time.Time) error {
	wanted, waiting := radio.settings.MuteKey, false
	switch {
	case !granted || !radio.settings.Enabled:
		wanted = ""
	case radio.connection != ipc.EngineerConnectionLive:
		// Mal escrita se dice ya, sin esperar al juego.
		if key, err := ParseMuteKey(wanted); err == nil && key != nil {
			wanted, waiting = "", true
		}
	}
	l.mute.apply(wanted, now)
	// Sin tecla puesta no habría forma de volver a oírlo.
	if radio.settings.MuteKey == "" {
		radio.muted = false
	}
	for l.mute.held && l.mute.board().pressed() {
		if err := radio.ToggleMute(); err != nil {
			return err
		}
	}
	state := l.mute.state
	if waiting {
		state = ipc.MuteKeyWaiting
	}
	l.status.Mute = ipc.EngineerMute{Muted: radio.muted, Key: radio.settings.MuteKey, State: state}
	return nil
}

// ReleaseKey suelta la tecla al salir, desde el mismo hilo que la registró.
func (l *Local) ReleaseKey() { l.mute.release() }
