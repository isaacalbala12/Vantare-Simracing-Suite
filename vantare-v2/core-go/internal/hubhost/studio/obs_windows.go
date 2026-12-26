package studio

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var findWindow = windows.NewLazySystemDLL("user32.dll").NewProc("FindWindowW")

// obsWindow busca la ventana por su clase y su título, los de `ventana.rs` del
// motor. Solo consulta: no toca ninguna ventana.
func obsWindow() bool {
	class, err := windows.UTF16PtrFromString("VantareObsChrome")
	if err != nil {
		return false
	}
	title, err := windows.UTF16PtrFromString("Vantare OBS")
	if err != nil {
		return false
	}
	found, _, _ := findWindow.Call(uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)))
	return found != 0
}
