package engineer

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// repoVoice es la voz que se empaqueta: la carpeta es la única lista.
const repoVoice = "../../../native/resources/voz"

// Un aviso o una variante nuevos sin su clip, una clave mal escrita o la voz sin
// su licencia rompen aquí. Regrabar es cambiar el .flac.
func TestShippedVoiceCoversTheCatalogue(t *testing.T) {
	packed := t.TempDir()
	check(t, PackVoice(repoVoice, packed))
	for i := range intents {
		intent := Intent(i)
		if intent.Key() == "" {
			continue
		}
		for variant := uint8(1); variant <= intent.Takes(); variant++ {
			name, _ := clipName(LocaleEs, intent, variant)
			data, length, err := resolveClip(packed, LocaleEs, intent, variant)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			measured, err := clipLength(packed, LocaleEs, intent, variant)
			check(t, err)
			if channels, rate := binary.LittleEndian.Uint16(data[22:]), binary.LittleEndian.Uint32(data[24:]); channels != 1 || rate != 24000 || measured != length {
				t.Errorf("%s: %d canales a %d Hz; duración %v (cabecera %v)", name, channels, rate, length, measured)
			}
		}
	}
	notice, err := os.ReadFile(filepath.Join(repoVoice, "NOTICE.txt"))
	check(t, err)
	for _, text := range []string{"Built with Fish Audio", "Fish Audio Drama 3"} {
		if !strings.Contains(string(notice), text) {
			t.Errorf("falta en NOTICE.txt: %s", text)
		}
	}
	// Los audios son salida del modelo, no «Fish Audio Materials».
	if strings.Contains(string(notice), "Fish Audio Materials are licensed") {
		t.Error("NOTICE.txt afirma que los audios son material licenciado")
	}
}

// writeVoice deja una voz completa de clips con size bytes (32000 por segundo).
func writeVoice(t *testing.T, root string, size int) {
	t.Helper()
	check(t, os.MkdirAll(filepath.Join(root, "es"), 0o700))
	for _, intent := range Intents {
		for variant := uint8(1); variant <= Variants; variant++ {
			name, _ := clipName(LocaleEs, intent, variant)
			check(t, os.WriteFile(filepath.Join(root, legacyClipName(name)), wavBytes(size), 0o600))
		}
	}
}

func installedAt(t *testing.T, root string) {
	t.Helper()
	previous := installedVoiceRoot
	installedVoiceRoot = func() string { return root }
	t.Cleanup(func() { installedVoiceRoot = previous })
}

func TestInstalledVoiceWhenTheUserHasNoneOrABrokenOne(t *testing.T) {
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
	user, installed := DefaultCacheRoot(), t.TempDir()
	writeVoice(t, installed, 32000) // un segundo
	installedAt(t, installed)

	voice, err := newVoice(user)
	check(t, err)
	packs := NewPacks(user)
	// radio y Hub: la misma carpeta, y la duración del clip que de verdad suena.
	sounds := func(when, root string, seconds float64) {
		t.Helper()
		voice.scanAt = time.Time{}
		packs.Scan()
		got, err := voice.clip(LocaleEs, Blue, 1)
		check(t, err)
		want := time.Duration((seconds + radioOpen + radioClose) * float64(time.Second))
		if voice.dir(LocaleEs) != root || packs.Root(LocaleEs) != root || !packs.Complete["es"] || got != want {
			t.Fatalf("%s: radio %q, Hub %q, completa %v, dura %v", when, voice.dir(LocaleEs), packs.Root(LocaleEs), packs.Complete["es"], got)
		}
	}

	sounds("recién instalado", installed, 1)
	if _, err := os.Stat(user); err == nil {
		t.Fatal("la voz instalada no se copia a los datos del usuario")
	}
	writeVoice(t, user, 64000)
	sounds("voz propia completa", user, 2)
	missing := filepath.Join(user, "es", "flags.blue-4.wav")
	check(t, os.Remove(missing))
	sounds("voz propia incompleta", installed, 1)
	check(t, os.WriteFile(missing, []byte("roto"), 0o600))
	sounds("voz propia rota", installed, 1)
	check(t, os.RemoveAll(user))
	check(t, os.WriteFile(user, []byte("x"), 0o600))
	sounds("la carpeta del usuario es un archivo", installed, 1)
	if _, err := newVoice(user); err != nil {
		t.Fatal("la radio arranca con la voz instalada:", err)
	}
}

func TestAskedClipFolderIsNotReplaced(t *testing.T) {
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
	installed := t.TempDir()
	writeVoice(t, installed, 320)
	installedAt(t, installed)
	asked := t.TempDir()
	packs := NewPacks(asked)
	packs.Scan()
	if packs.Complete["es"] || packs.Root(LocaleEs) != asked {
		t.Fatal(packs.Complete, packs.Root(LocaleEs))
	}
}

func TestShippedFLACInventory(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(repoVoice, "es", "*.flac"))
	check(t, err)
	if len(files) != 462 {
		t.Fatalf("clips FLAC: %d, esperados 462", len(files))
	}
}
