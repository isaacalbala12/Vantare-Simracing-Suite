package engineer

import (
	"testing"
	"time"
)

// BenchmarkCycle es una vuelta del consumidor sin avisos nuevos.
func BenchmarkCycle(b *testing.B) {
	r, err := NewRadio(0, "")
	if err != nil {
		b.Fatal(err)
	}
	l := NewLocal(b.TempDir()+"/engineer.json", DefaultSettings(), b.TempDir())
	l.save = func([]byte) error { return nil }
	b.Run("sondear", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := l.Poll(r, nil); err != nil {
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
			l.scan()
		}
	})
}
