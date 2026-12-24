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
	sndFilename  = 0x00020000
)

// playClip inicia un WAV o MP3 ya validado y devuelve cómo pararlo.
func playClip(path string) (func() error, error) {
	if strings.HasSuffix(path, ".mp3") {
		alias, err := mciOpen(path)
		if err != nil {
			return nil, err
		}
		if _, err := mci("play " + alias + " from 0"); err != nil {
			_, closeErr := mci("close " + alias)
			return nil, errors.Join(err, closeErr)
		}
		return func() error {
			_, stopped := mci("stop " + alias)
			_, closed := mci("close " + alias)
			return errors.Join(stopped, closed)
		}, nil
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	if ok, _, _ := playSound.Call(uintptr(unsafe.Pointer(name)), 0, sndFilename|sndAsync|sndNodefault); ok == 0 {
		return nil, errors.New("WinMM no pudo iniciar el clip")
	}
	return func() error {
		if ok, _, _ := playSound.Call(0, 0, 0); ok == 0 {
			return errors.New("WinMM no pudo detener el clip")
		}
		return nil
	}, nil
}

func mci(command string) (string, error) {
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
