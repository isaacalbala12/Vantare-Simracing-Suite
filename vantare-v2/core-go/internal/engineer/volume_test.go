package engineer

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func samples(wav []byte) (all []int16) {
	for i := 44; i < len(wav); i += 2 {
		all = append(all, int16(binary.LittleEndian.Uint16(wav[i:])))
	}
	return
}

// loud es un clip con las muestras extremas de 16 bits.
func loud() []byte {
	b := wavBytes(10)
	for i, sample := range []int16{32767, -32768, 100, -1, 0} {
		binary.LittleEndian.PutUint16(b[44+2*i:], uint16(sample))
	}
	return b
}

// El volumen baja las muestras sin desbordar, suena desde memoria con un búfer
// que sigue vivo y 100 deja el clip como estaba. No abre ningún dispositivo.
func TestVolumeScalesWhatPlaysFromMemory(t *testing.T) {
	var played [][]byte
	stops := 0
	previous := playMemory
	t.Cleanup(func() { playMemory, sounding = previous, nil })
	playMemory = func(wav []byte) bool {
		if wav == nil {
			stops++
		} else {
			played = append(played, wav)
		}
		return true
	}
	root := t.TempDir()
	name, _ := clipName(LocaleEs, FuelOne, 1)
	check(t, os.Mkdir(filepath.Join(root, "es"), 0o700))
	clip := filepath.Join(root, legacyClipName(name))
	check(t, os.WriteFile(clip, loud(), 0o600))
	voice, err := newVoice(root)
	check(t, err)
	// Lo que suena ya lleva la radio; el volumen se aplica sobre eso.
	heard, _ := radioWav(loud(), 30)
	for _, c := range []struct {
		volume uint8
		want   []int16
	}{
		{100, []int16{32767, -32768, 100, -1, 0}},
		{50, []int16{16383, -16384, 50, 0, 0}},
		{1, []int16{327, -327, 1, 0, 0}},
	} {
		scaled := loud()
		attenuate(scaled, c.volume)
		if !slices.Equal(samples(scaled), c.want) {
			t.Fatal(c.volume, samples(scaled))
		}
		started, err := voice.play(LocaleEs, FuelOne, 1, c.volume, 30, 0)
		check(t, err)
		runtime.GC()
		want := slices.Clone(heard)
		attenuate(want, c.volume)
		if !started || !slices.Equal(samples(sounding), samples(want)) || &sounding[0] != &played[len(played)-1][0] {
			t.Fatal(c.volume, samples(sounding))
		}
	}
	held := &sounding[0]
	check(t, voice.stop())
	if stops != 3 || &sounding[0] != held { // uno por cada relevo y el último
		t.Fatal(stops)
	}
	if data, err := os.ReadFile(clip); err != nil || !slices.Equal(data, loud()) {
		t.Fatal("el clip del disco cambió", err)
	}
	eight := loud()
	eight[34] = 8
	check(t, os.WriteFile(clip, eight, 0o600))
	if started, err := voice.play(LocaleEs, FuelOne, 1, 50, 30, 0); started || err == nil || !strings.Contains(err.Error(), "8 bits") {
		t.Fatal(started, err)
	}
}
