package engineer

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// repoVoice es la voz que se empaqueta: la carpeta es la única lista.
const (
	repoVoice   = "../../../native/resources/voz"
	voiceNotice = "These Fish Audio Materials are licensed under the Fish Audio Community License, Version 1.0. Copyright © 39 AI, INC. All Rights Reserved."
)

// Un aviso o una variante nuevos sin su clip, o la voz sin su licencia, rompen
// aquí. Regrabar es cambiar el .wav; una clave nueva es dejar sus cinco clips.
func TestShippedVoiceCoversTheCatalogue(t *testing.T) {
	takes := map[string]int{}
	for _, intent := range Intents {
		takes[intent.Key()] = 0
	}
	clip := regexp.MustCompile(`^es/([a-z0-9_.]+)-([1-9])\.wav$`)
	check(t, filepath.WalkDir(repoVoice, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative, _ := filepath.Rel(repoVoice, path)
		name := filepath.ToSlash(relative)
		if name == "NOTICE.txt" {
			return nil
		}
		parts := clip.FindStringSubmatch(name)
		if parts == nil || int(parts[2][0]-'0') > Variants {
			t.Errorf("%s: no es un clip <aviso>-<1..%d>.wav", name, Variants)
			return nil
		}
		takes[parts[1]]++
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if _, err := pcmDuration(data); err != nil {
			t.Errorf("%s: %v", name, err)
			return nil
		}
		if channels, rate := binary.LittleEndian.Uint16(data[22:]), binary.LittleEndian.Uint32(data[24:]); channels != 1 || rate != 24000 {
			t.Errorf("%s: %d canales a %d Hz; se entrega mono a 24000", name, channels, rate)
		}
		return nil
	}))
	for key, count := range takes {
		if count != Variants {
			t.Errorf("%s: %d clips de %d", key, count, Variants)
		}
	}

	notice, err := os.ReadFile(filepath.Join(repoVoice, "NOTICE.txt"))
	check(t, err)
	for _, text := range []string{"Built with Fish Audio", voiceNotice} {
		if !strings.Contains(string(notice), text) {
			t.Errorf("falta en NOTICE.txt: %s", text)
		}
	}
}

// writeVoice deja una voz completa de clips con size bytes (32000 por segundo).
func writeVoice(t *testing.T, root string, size int) {
	t.Helper()
	check(t, os.MkdirAll(filepath.Join(root, "es"), 0o700))
	for _, intent := range Intents {
		for variant := uint8(1); variant <= Variants; variant++ {
			name, _ := clipName(LocaleEs, intent, variant)
			check(t, os.WriteFile(filepath.Join(root, name), wavBytes(size), 0o600))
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
