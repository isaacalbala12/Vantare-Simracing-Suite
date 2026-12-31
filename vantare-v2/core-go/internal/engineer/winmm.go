package engineer

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	winmm     = windows.NewLazySystemDLL("winmm.dll")
	playSound = winmm.NewProc("PlaySoundW")
)

const (
	sndAsync     = 0x0001
	sndNodefault = 0x0002
	sndMemory    = 0x0004
)

// sounding es el WAV que WinMM está leyendo de memoria: vive aquí hasta que
// suene otro, también después de pararlo. Solo desde el hilo de la radio.
var sounding []byte

// playMemory toca un WAV en memoria; nil para lo que suene. Las pruebas lo
// sustituyen: no abren el dispositivo.
var playMemory = func(wav []byte) bool {
	var data unsafe.Pointer
	var flags uintptr
	if wav != nil {
		data, flags = unsafe.Pointer(&wav[0]), sndMemory|sndAsync|sndNodefault
	}
	ok, _, _ := playSound.Call(uintptr(data), 0, flags)
	return ok != 0
}

// playClip inicia un WAV ya validado, al volumen pedido y sin tocar el de
// Windows; devuelve cómo pararlo.
func playClip(wav []byte, volume uint8) (func() error, error) {
	attenuate(wav, volume)
	if !playMemory(wav) {
		return nil, errors.New("WinMM no pudo iniciar el clip")
	}
	sounding = wav // el anterior ya está parado por este
	return func() error {
		if !playMemory(nil) {
			return errors.New("WinMM no pudo detener el clip")
		}
		return nil
	}, nil
}
