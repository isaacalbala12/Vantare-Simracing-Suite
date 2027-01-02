package engineer

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type testFLACBits struct {
	data []byte
	pos  uint
}

func (b *testFLACBits) put(value int, width uint) {
	for width > 0 {
		width--
		if b.pos%8 == 0 {
			b.data = append(b.data, 0)
		}
		b.data[len(b.data)-1] |= byte(value>>width&1) << (7 - b.pos%8)
		b.pos++
	}
}

func testFLAC(pcm, subframe []byte) []byte {
	n := len(pcm) / 2
	stream := make([]byte, flacHeader)
	copy(stream, "fLaC\x80\x00\x00\x22")
	binary.BigEndian.PutUint16(stream[8:], uint16(max(16, n)))
	binary.BigEndian.PutUint16(stream[10:], uint16(max(16, n)))
	binary.BigEndian.PutUint64(stream[18:], 16000<<44|15<<36|uint64(n))
	sum := md5.Sum(pcm)
	copy(stream[26:], sum[:])
	frame := []byte{0xff, 0xf8, 0x70, 0x08, 0, byte((n - 1) >> 8), byte(n - 1)}
	frame = append(frame, flacCRC8(frame))
	frame = append(frame, subframe...)
	frame = binary.BigEndian.AppendUint16(frame, flacCRC16(frame))
	return append(stream, frame...)
}

func verbatimFLAC(pcm []byte) []byte {
	sub := []byte{2}
	for i := 0; i < len(pcm); i += 2 {
		sub = append(sub, pcm[i+1], pcm[i])
	}
	return testFLAC(pcm, sub)
}

func flacBytes(size int) []byte { return verbatimFLAC(wavBytes(size)[wavHeader:]) }

func testPCM(samples ...int16) []byte {
	var pcm []byte
	for _, v := range samples {
		pcm = binary.LittleEndian.AppendUint16(pcm, uint16(v))
	}
	return pcm
}

func TestFLACSubframes(t *testing.T) {
	fixed := testFLACBits{}
	fixed.put(0x12, 8) // Orden 1
	fixed.put(6, 16)
	fixed.put(0, 2) // Rice de 4 bits
	fixed.put(0, 4)
	fixed.put(1, 4)
	fixed.put(0b010, 3) // +1
	fixed.put(0b011, 3) // -2
	fixed.put(0b10, 2)  // 0

	lpc := testFLACBits{}
	lpc.put(0x41, 8) // LPC de orden 1, con dos bits desperdiciados
	lpc.put(1, 2)
	lpc.put(-4, 14)
	lpc.put(3, 4) // coeficiente de 4 bits
	lpc.put(1, 5) // desplazamiento
	lpc.put(2, 4)
	lpc.put(1, 2) // Rice de 5 bits
	lpc.put(1, 4) // dos particiones
	lpc.put(2, 5)
	lpc.put(0b110, 3) // +1
	lpc.put(31, 5)    // escape
	lpc.put(3, 5)
	lpc.put(-2, 3)
	lpc.put(3, 3)

	constant := testPCM(-9, -9, -9, -9)
	verbatim := testPCM(-32768, 32767, 0, -1234)
	for _, tc := range []struct {
		name      string
		pcm, data []byte
	}{
		{"constant", constant, testFLAC(constant, []byte{0, 0xff, 0xf7})},
		{"verbatim", verbatim, verbatimFLAC(verbatim)},
		{"fixed", testPCM(6, 7, 5, 5), testFLAC(testPCM(6, 7, 5, 5), fixed.data)},
		{"LPC", testPCM(-16, -12, -20, -8), testFLAC(testPCM(-16, -12, -20, -8), lpc.data)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, duration, err := flacToWAV(tc.data)
			check(t, err)
			measured, err := pcmDuration(got)
			check(t, err)
			if !bytes.Equal(got[wavHeader:], tc.pcm) || duration != measured {
				t.Fatal(got, duration, measured)
			}
		})
	}
}

func TestFLACCorruption(t *testing.T) {
	pcm := testPCM(-9, 2, 0, 3)
	clip := verbatimFLAC(pcm)
	for i := range clip {
		if _, _, err := flacToWAV(clip[:i]); err == nil {
			t.Fatalf("aceptó truncado en %d", i)
		}
		for bit := range 8 {
			bad := bytes.Clone(clip)
			bad[i] ^= 1 << bit
			got, _, err := flacToWAV(bad)
			if err == nil && !bytes.Equal(got[wavHeader:], pcm) {
				t.Fatalf("PCM distinto cambiando byte %d bit %d", i, bit)
			}
			if err == nil && (i >= flacHeader || i >= 26 && i < 42) {
				t.Fatalf("cambio aceptado en trama o MD5: byte %d bit %d", i, bit)
			}
		}
	}
	for name, x := range map[string]uint64{
		"sin longitud":         16000<<44 | 15<<36,
		"longitud enorme":      16000<<44 | 15<<36 | (1<<36 - 1),
		"más de ocho segundos": 16000<<44 | 15<<36 | 128001,
		"estéreo":              16000<<44 | 31<<36 | 4,
		"24 bits":              16000<<44 | 23<<36 | 4,
		"frecuencia baja":      15999<<44 | 15<<36 | 4,
	} {
		t.Run(name, func(t *testing.T) {
			bad := bytes.Clone(clip)
			binary.BigEndian.PutUint64(bad[18:], x)
			if _, err := readFLACInfo(bad); err == nil {
				t.Fatal("STREAMINFO aceptado")
			}
			if got, _, err := flacToWAV(bad); err == nil || got != nil {
				t.Fatal("clip aceptado")
			}
		})
	}
}

func FuzzFLAC(f *testing.F) {
	f.Add(verbatimFLAC(testPCM(-32768, 32767, -1, 0)))
	f.Add([]byte("fLaC"))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		wav, length, err := flacToWAV(data)
		if err != nil {
			return
		}
		if _, err := pcmDuration(wav); err != nil || length <= 0 || length > maxClip {
			t.Fatalf("WAV inválido: %v, %v", err, length)
		}
	})
}

func TestUserWAVTakesPrecedence(t *testing.T) {
	root := t.TempDir()
	path, _ := clipName(LocaleEs, Blue, 1)
	check(t, os.Mkdir(filepath.Join(root, "es"), 0o700))
	check(t, os.WriteFile(filepath.Join(root, path), flacBytes(320), 0o600))
	own := toneWav(16000, 1, 0.1)
	check(t, os.WriteFile(filepath.Join(root, legacyClipName(path)), own, 0o600))
	got, length, err := resolveClip(root, LocaleEs, Blue, 1)
	check(t, err)
	wantLength, err := pcmDuration(own)
	check(t, err)
	if !bytes.Equal(got, own) || length != wantLength {
		t.Fatal("no eligió el WAV")
	}
	got, length, err = RadioClip(root, Blue, 1, 10)
	check(t, err)
	want, wantLength, err := RadioWAV(own, 10)
	check(t, err)
	if !bytes.Equal(got, want) || length != wantLength {
		t.Fatal("el efecto sobre el WAV cambió")
	}
}

func BenchmarkLongestShippedVoicePreparation(b *testing.B) {
	data, err := os.ReadFile(filepath.Join(repoVoice, "es", "strategy.window_last.54-2.flac"))
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		wav, duration, err := flacToWAV(data)
		if err != nil || duration != 3261250*time.Microsecond {
			b.Fatal(duration, err)
		}
		radioWav(wav, 10)
	}
}
