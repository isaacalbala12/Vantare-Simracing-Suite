package engineer

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	winmm         = windows.NewLazySystemDLL("winmm.dll")
	playSound     = winmm.NewProc("PlaySoundW")
	mciSendString = winmm.NewProc("mciSendStringW")
	mciAliases    uint64 // solo desde el hilo de la radio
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

// playClip inicia un WAV (sus bytes) o un MP3 (su ruta), ya validados, al
// volumen pedido y sin tocar el de Windows; devuelve cómo pararlo.
func playClip(path string, wav []byte, volume uint8) (func() error, error) {
	if strings.HasSuffix(path, ".mp3") {
		alias, err := mciOpen(path)
		if err != nil {
			return nil, err
		}
		start := func() error {
			if volume < 100 { // MCI va de 0 a 1000; sin poder bajarlo, no suena
				if _, err := mci(fmt.Sprintf("setaudio %s volume to %d", alias, int(volume)*10)); err != nil {
					return err
				}
			}
			_, err := mci("play " + alias + " from 0")
			return err
		}
		if err := start(); err != nil {
			_, closeErr := mci("close " + alias)
			return nil, errors.Join(err, closeErr)
		}
		return func() error {
			_, stopped := mci("stop " + alias)
			_, closed := mci("close " + alias)
			return errors.Join(stopped, closed)
		}, nil
	}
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

var mci = func(command string) (string, error) {
	text, err := windows.UTF16PtrFromString(command)
	if err != nil {
		return "", err
	}
	var output [128]uint16
	if code, _, _ := mciSendString.Call(uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(&output[0])), uintptr(len(output)), 0); code != 0 {
		return "", fmt.Errorf("MCI error %d", uint32(code))
	}
	return windows.UTF16ToString(output[:]), nil
}

func mciOpen(path string) (string, error) {
	if strings.ContainsRune(path, '"') {
		return "", clipError{"InvalidInput", "ruta de clip inválida"}
	}
	mciAliases++
	alias := "vantare_voice_" + strconv.FormatUint(mciAliases, 10)
	if _, err := mci(`open "` + path + `" type mpegvideo alias ` + alias); err != nil {
		return "", err
	}
	if _, err := mci("set " + alias + " time format milliseconds"); err != nil {
		_, closeErr := mci("close " + alias)
		return "", errors.Join(err, closeErr)
	}
	return alias, nil
}

// mp3Duration mide sin reproducir.
func mp3Duration(path string) (time.Duration, error) {
	alias, err := mciOpen(path)
	if err != nil {
		return 0, err
	}
	length, err := mci("status " + alias + " length")
	_, closeErr := mci("close " + alias)
	if err := errors.Join(err, closeErr); err != nil {
		return 0, err
	}
	millis, err := strconv.ParseUint(strings.TrimSpace(length), 10, 64)
	if err != nil || millis == 0 || millis > uint64(maxClip.Milliseconds()) {
		return 0, clipError{"InvalidData", "MP3 requiere duración entre 1 ms y 8 s"}
	}
	return time.Duration(millis) * time.Millisecond, nil
}
