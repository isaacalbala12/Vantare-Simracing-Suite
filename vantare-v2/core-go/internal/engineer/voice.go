package engineer

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxClipBytes = 4 * 1024 * 1024
	maxClip      = 8 * time.Second
)

// clipError lleva el nombre de io::ErrorKind que se publica en `voice_error`.
type clipError struct{ kind, message string }

func (e clipError) Error() string { return e.message }

func errorKind(err error) string {
	var clip clipError
	switch {
	case errors.As(err, &clip):
		return clip.kind
	case errors.Is(err, fs.ErrNotExist):
		return "NotFound"
	case errors.Is(err, fs.ErrPermission):
		return "PermissionDenied"
	}
	return "Other"
}

var errBadWav = clipError{"InvalidData", "clip requiere WAV PCM16 canónico, 16–48 kHz, mono/estéreo, máximo 8 s"}

// DefaultCacheRoot es la caché Kokoro del producto; "" si no hay dónde.
func DefaultCacheRoot() string {
	root, ok := os.LookupEnv("VANTARE_NATIVE_DATA_ROOT")
	if !ok {
		root = os.Getenv("APPDATA")
	}
	if root == "" {
		return ""
	}
	return filepath.Join(root, "Vantare", "Ingeniero", "tts-cache", "kokoro")
}

// cacheKey es SHA-256(locale NUL voz NUL texto): la clave de la caché existente.
func cacheKey(locale, voice, text string) string {
	sum := sha256.Sum256([]byte(locale + "\x00" + voice + "\x00" + text))
	return hex.EncodeToString(sum[:])
}

// clipNames son los candidatos en orden, relativos a la caché.
func clipNames(locale Locale, intent Intent) [3]string {
	key := cacheKey(locale.Code(), locale.Voice(), intent.Text(locale))
	return [3]string{key + ".wav", key + ".mp3", filepath.Join(locale.Code(), intent.Key()+".wav")}
}

// resolveClip no admite clips que salgan de la carpeta ni medios irregulares. Si
// un candidato existe pero está mal, no se prueba otro.
// De un WAV devuelve además sus bytes, ya validados: son los que suenan.
func resolveClip(root string, locale Locale, intent Intent, mp3 func(string) (time.Duration, error)) (string, []byte, time.Duration, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return "", nil, 0, err
	}
	defer dir.Close()
	for _, name := range clipNames(locale, intent) {
		info, err := dir.Stat(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			if strings.Contains(err.Error(), "escapes") {
				err = clipError{"InvalidInput", "clip fuera de carpeta o irregular"}
			}
			return "", nil, 0, err
		}
		if !info.Mode().IsRegular() {
			return "", nil, 0, clipError{"InvalidInput", "clip fuera de carpeta o irregular"}
		}
		if info.Size() == 0 || info.Size() > maxClipBytes {
			return "", nil, 0, clipError{"InvalidData", "clip vacío o mayor que 4 MiB"}
		}
		path, err := filepath.Abs(filepath.Join(root, name))
		if err != nil {
			return "", nil, 0, err
		}
		if strings.HasSuffix(name, ".mp3") {
			duration, err := mp3(path)
			return path, nil, duration, err
		}
		file, err := dir.Open(name)
		if err != nil {
			return "", nil, 0, err
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, maxClipBytes+1))
		if err != nil {
			return "", nil, 0, err
		}
		if len(data) > maxClipBytes {
			return "", nil, 0, errBadWav
		}
		duration, err := pcmDuration(data)
		return path, data, duration, err
	}
	return "", nil, 0, clipError{"NotFound", "clip Kokoro ausente"}
}

// pcmDuration exige RIFF/WAVE PCM de 16 bits con cabecera canónica de 44 bytes.
func pcmDuration(b []byte) (time.Duration, error) {
	if len(b) < 44 || string(b[:4]) != "RIFF" || string(b[8:16]) != "WAVEfmt " || string(b[36:40]) != "data" {
		return 0, errBadWav
	}
	u16, u32 := binary.LittleEndian.Uint16, binary.LittleEndian.Uint32
	// El volumen multiplica muestras de 16 bits: otra anchura se dice tal cual.
	if bits := u16(b[34:]); bits != 16 {
		return 0, clipError{"InvalidData", fmt.Sprintf("clip de %d bits: solo se admite PCM de 16", bits)}
	}
	channels, rate, size := u16(b[22:]), u32(b[24:]), u32(b[40:])
	block := uint32(channels) * 2
	if u32(b[16:]) != 16 || u16(b[20:]) != 1 || channels < 1 || channels > 2 || rate < 16000 || rate > 48000 ||
		uint32(u16(b[32:])) != block || u32(b[28:]) != rate*block || size == 0 ||
		size%block != 0 || uint64(size)+44 != uint64(len(b)) || uint64(u32(b[4:]))+8 != uint64(len(b)) {
		return 0, errBadWav
	}
	duration := time.Duration(float64(size) / float64(rate*block) * float64(time.Second))
	if duration > maxClip {
		return 0, errBadWav
	}
	return duration, nil
}

// attenuate baja en el sitio las muestras de un WAV ya validado; volume es de 0
// a 100, así que no puede desbordar.
func attenuate(wav []byte, volume uint8) {
	if volume >= 100 {
		return
	}
	for i := 44; i+1 < len(wav); i += 2 {
		sample := int32(int16(binary.LittleEndian.Uint16(wav[i:])))
		binary.LittleEndian.PutUint16(wav[i:], uint16(int16(sample*int32(volume)/100)))
	}
}

// speaker es la voz que usa la radio.
type speaker interface {
	// play devuelve false si no hay carpeta: la voz está desactivada. noise es
	// el ruido de radio que se le pone, de 0 a 100.
	play(_ Locale, _ Intent, volume, noise uint8, now time.Duration) (bool, error)
	stop() error
	// tick devuelve true al terminar el clip en curso.
	tick(time.Duration) (bool, error)
}

// cachedVoice reproduce clips ya generados con WinMM. MCI ata cada medio a su
// hilo: quien la use debe fijar la goroutine con runtime.LockOSThread.
type cachedVoice struct {
	root    string
	playing bool
	until   time.Duration
	stopper func() error
}

func newVoice(root string) (*cachedVoice, error) {
	if info, err := os.Stat(root); root != "" && err == nil && !info.IsDir() {
		return nil, errors.New("clips necesita carpeta local")
	}
	return &cachedVoice{root: root}, nil
}

// play true significa que WinMM aceptó el inicio, no que se haya oído.
func (v *cachedVoice) play(locale Locale, intent Intent, volume, noise uint8, now time.Duration) (bool, error) {
	if v.root == "" {
		return false, nil
	}
	calledAt := time.Now()
	path, wav, duration, err := resolveClip(v.root, locale, intent, mp3Duration)
	if err != nil {
		return false, err
	}
	if wav != nil { // un MP3 suena como está
		wav, duration = radioWav(wav, noise)
	}
	if err := v.stop(); err != nil {
		return false, err
	}
	if v.stopper, err = playClip(path, wav, volume); err != nil {
		return false, err
	}
	// Abrir el medio no recorta el clip recién iniciado; el TTL sigue mandando.
	v.playing, v.until = true, min(now+time.Since(calledAt)+duration, now+intent.TTL())
	return true, nil
}

func (v *cachedVoice) stop() error {
	if !v.playing {
		return nil
	}
	if err := v.stopper(); err != nil {
		return err
	}
	v.playing, v.stopper = false, nil
	return nil
}

func (v *cachedVoice) tick(now time.Duration) (bool, error) {
	if !v.playing || now < v.until {
		return false, nil
	}
	return true, v.stop()
}
