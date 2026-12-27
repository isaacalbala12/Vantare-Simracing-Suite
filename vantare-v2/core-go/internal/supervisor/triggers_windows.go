package supervisor

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"vantare/core/internal/launcher"
)

const (
	runKey      = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValue    = "VantareNative.Launcher"
	wmHotkey    = 0x0312
	modNoRepeat = 0x4000
	pmRemove    = 1
)

var (
	user32           = windows.NewLazySystemDLL("user32.dll")
	registerHotKey   = user32.NewProc("RegisterHotKey")
	unregisterHotKey = user32.NewProc("UnregisterHotKey")
	peekMessage      = user32.NewProc("PeekMessageW")
)

type message struct {
	HWND           uintptr
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	X, Y           int32
	Private        uint32
}

func registerShortcut(id int, shortcut launcher.Hotkey) error {
	// Sin repetición: una tecla mantenida lanza una sola vez.
	return registerKey(id, shortcut.Modifiers|modNoRepeat, shortcut.VirtualKey)
}

var registerKey = func(id int, modifiers, key uint32) error {
	ok, _, err := registerHotKey.Call(0, uintptr(id), uintptr(modifiers), uintptr(key))
	if ok == 0 {
		return err
	}
	return nil
}

func unregisterShortcut(id int) {
	ok, _, err := unregisterHotKey.Call(0, uintptr(id))
	if ok == 0 {
		fmt.Fprintf(os.Stderr, "retirar atajo %d: %v\n", id, err)
	}
}

func pendingShortcuts(visit func(int)) {
	for {
		var msg message
		ok, _, _ := peekMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, wmHotkey, wmHotkey, pmRemove)
		if ok == 0 {
			return
		}
		if visit != nil {
			visit(int(msg.WParam))
		}
	}
}

func startupCommand(image, settings, profile string) (string, error) {
	if strings.ContainsAny(image, "\"\x00") || strings.ContainsAny(settings, "\"\x00") || !validProfile(profile) {
		return "", errors.New("comando de inicio inválido")
	}
	return fmt.Sprintf(`"%s" --launcher-file "%s" --launch %s -- --live`, image, settings, profile), nil
}

func syncStartup(command *string) error {
	var key registry.Key
	var err error
	if command != nil {
		key, _, err = registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	} else {
		key, err = registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	}
	if command == nil && errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if command != nil {
		err = key.SetStringValue(runValue, *command)
	} else {
		err = key.DeleteValue(runValue)
		if errors.Is(err, registry.ErrNotExist) {
			err = nil
		}
	}
	return errors.Join(err, key.Close())
}
