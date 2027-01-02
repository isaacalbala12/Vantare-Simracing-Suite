package engineer

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// BenchmarkCycle es una vuelta del consumidor sin avisos nuevos.
func BenchmarkCycle(b *testing.B) {
	r, err := NewRadio(0, "")
	if err != nil {
		b.Fatal(err)
	}
	clips := b.TempDir()
	for locale := range localeCodes {
		for _, intent := range Intents {
			for variant := uint8(1); variant <= Variants; variant++ {
				name, ok := clipName(Locale(locale), intent, variant)
				if !ok {
					continue
				}
				if err := os.MkdirAll(filepath.Join(clips, filepath.Dir(name)), 0o700); err != nil {
					b.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(clips, legacyClipName(name)), wavBytes(320), 0o600); err != nil {
					b.Fatal(err)
				}
			}
		}
	}
	l := NewLocal(b.TempDir()+"/engineer.json", DefaultSettings(), clips)
	l.save = func([]byte) error { return nil }
	b.Run("sondear", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := l.Poll(r, io.Discard); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("publicar", func(b *testing.B) {
		b.ReportAllocs()
		now := time.Now()
		for b.Loop() {
			l.publishAt(r, true, "", now, 1)
		}
	})
	b.Run("packs", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			l.packs.Scan()
		}
	})
}
