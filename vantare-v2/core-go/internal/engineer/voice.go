package engineer

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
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

func (e clipError) Is(err error) bool { return e.kind == "NotFound" && err == fs.ErrNotExist }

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

var (
	errBadWav    = clipError{"InvalidData", "clip requiere WAV PCM16 canónico, 16–48 kHz, mono/estéreo, máximo 8 s"}
	errIrregular = clipError{"InvalidInput", "clip fuera de carpeta o irregular"}
	errClipSize  = clipError{"InvalidData", "clip vacío o mayor que 4 MiB"}
)

// DefaultCacheRoot es la carpeta de la voz del usuario; "" si no hay dónde.
// Cuando falta o está incompleta suena la instalada (Packs).
func DefaultCacheRoot() string {
	root, ok := os.LookupEnv("VANTARE_NATIVE_DATA_ROOT")
	if !ok {
		root = os.Getenv("APPDATA")
	}
	if root == "" {
		return ""
	}
	return filepath.Join(root, "Vantare", "Ingeniero", "voz")
}

// installedVoiceRoot es la voz que instala el paquete, junto al ejecutable: la
// radio y el anfitrión del Hub viven en la misma carpeta bin.
var installedVoiceRoot = func() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(exe), "voz")
}

// clipName es el clip de una variante, relativo a la carpeta: es/<aviso>-<n>.flac.
// Solo el español tiene voz grabada.
func clipName(locale Locale, intent Intent, variant uint8) (string, bool) {
	if locale != LocaleEs || variant < 1 || variant > intent.Takes() {
		return "", false
	}
	return filepath.Join(locale.Code(), intent.Key()+"-"+strconv.Itoa(int(variant))+".flac"), true
}

func legacyClipName(name string) string {
	return strings.TrimSuffix(name, ".flac") + ".wav"
}

// resolveClip devuelve los bytes de un clip ya validados: son los que suenan.
func resolveClip(root string, locale Locale, intent Intent, variant uint8) ([]byte, time.Duration, error) {
	name, ok := clipName(locale, intent, variant)
	if !ok {
		return nil, 0, clipError{"NotFound", "sin voz para ese aviso"}
	}
	clip, err := openClip(root, locale, name)
	if err != nil {
		return nil, 0, err
	}
	defer clip.close()
	data, err := io.ReadAll(io.LimitReader(clip, maxClipBytes+1))
	if err != nil {
		return nil, 0, err
	}
	if len(data) > maxClipBytes {
		return nil, 0, errBadWav
	}
	if clip.crc != nil && crc32.ChecksumIEEE(data) != *clip.crc {
		return nil, 0, errPack
	}
	if clip.flac {
		return flacToWAV(data)
	}
	duration, err := pcmDuration(data)
	return data, duration, err
}

// clipLength valida y mide un clip leyendo solo su cabecera: la radio no carga
// el sonido hasta que va a sonar.
func clipLength(root string, locale Locale, intent Intent, variant uint8) (time.Duration, error) {
	name, ok := clipName(locale, intent, variant)
	if !ok {
		return 0, clipError{"NotFound", "sin voz para ese aviso"}
	}
	clip, err := openClip(root, locale, name)
	if err != nil {
		return 0, err
	}
	return measure(clip)
}

// measure lee la cabecera de un clip abierto y lo cierra. Un archivo corto es un
// clip inválido; un fallo de lectura se devuelve tal cual.
func measure(clip voiceClip) (time.Duration, error) {
	defer clip.close()
	if clip.flac {
		var header [flacHeader]byte
		if _, err := io.ReadFull(clip, header[:]); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return 0, errBadFLAC
			}
			return 0, err
		}
		info, err := readFLACInfo(header[:])
		if err != nil {
			return 0, err
		}
		return info.duration(), nil
	}
	header := make([]byte, wavHeader)
	switch _, err := io.ReadFull(clip, header); {
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return 0, errBadWav
	case err != nil:
		return 0, err
	}
	return wavDuration(header, clip.size)
}

const wavHeader = 44

// pcmDuration exige RIFF/WAVE PCM de 16 bits con cabecera canónica de 44 bytes.
func pcmDuration(b []byte) (time.Duration, error) {
	if len(b) < wavHeader {
		return 0, errBadWav
	}
	return wavDuration(b[:wavHeader], int64(len(b)))
}

// wavDuration es pcmDuration con la cabecera y el tamaño total por separado.
func wavDuration(b []byte, total int64) (time.Duration, error) {
	if string(b[:4]) != "RIFF" || string(b[8:16]) != "WAVEfmt " || string(b[36:40]) != "data" {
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
		size%block != 0 || uint64(size)+wavHeader != uint64(total) || uint64(u32(b[4:]))+8 != uint64(total) {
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
	// clip dice cuánto tarda en decirse esa variante, con su radio.
	clip(_ Locale, _ Intent, variant uint8) (time.Duration, error)
	// play devuelve false si no hay carpeta: la voz está desactivada. effect es
	// el efecto de radio (tono y ruido) que se le pone, de 0 a 100.
	play(_ Locale, _ Intent, variant, volume, effect uint8, now time.Duration) (bool, error)
	stop() error
	// tick devuelve true al terminar el clip en curso.
	tick(time.Duration) (bool, error)
}

// cachedVoice reproduce clips ya grabados con WinMM: quien la use debe fijar la
// goroutine con runtime.LockOSThread.
type cachedVoice struct {
	root    string // carpeta pedida; "" desactiva la voz
	packs   Packs
	scanAt  time.Time
	playing bool
	until   time.Duration
	stopper func() error
}

func newVoice(root string) (*cachedVoice, error) {
	packs := NewPacks(root)
	if info, err := os.Stat(root); root != "" && err == nil && !info.IsDir() && !isDir(packs.installed) {
		return nil, errors.New("clips necesita carpeta local")
	}
	return &cachedVoice{root: root, packs: packs}, nil
}

// dir es la carpeta de la que suena un idioma; mira cambios una vez por segundo.
func (v *cachedVoice) dir(locale Locale) string {
	if v.packs.installed == "" {
		return v.root
	}
	if time.Since(v.scanAt) >= time.Second {
		v.packs.Scan()
		v.scanAt = time.Now()
	}
	return v.packs.Root(locale)
}

func (v *cachedVoice) clip(locale Locale, intent Intent, variant uint8) (time.Duration, error) {
	duration, err := clipLength(v.dir(locale), locale, intent, variant)
	if err != nil {
		return 0, err
	}
	return duration + time.Duration((radioOpen+radioClose)*float64(time.Second)), nil
}

// play true significa que WinMM aceptó el inicio, no que se haya oído.
func (v *cachedVoice) play(locale Locale, intent Intent, variant, volume, effect uint8, now time.Duration) (bool, error) {
	if v.root == "" {
		return false, nil
	}
	calledAt := time.Now()
	wav, _, err := resolveClip(v.dir(locale), locale, intent, variant)
	if err != nil {
		return false, err
	}
	wav, duration := radioWav(wav, effect)
	if err := v.stop(); err != nil {
		return false, err
	}
	if v.stopper, err = playClip(wav, volume); err != nil {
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
