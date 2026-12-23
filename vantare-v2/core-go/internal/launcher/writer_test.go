package launcher

import (
	"slices"
	"testing"
	"time"
)

func TestWriterNeverBlocksAndKeepsTheLatest(t *testing.T) {
	release, written := make(chan struct{}), make(chan byte, 8)
	w := NewWriter(func(data []byte) { <-release; written <- data[0] })
	start := time.Now()
	for i := range byte(5) {
		w.Put([]byte{i})
	}
	if time.Since(start) > time.Second {
		t.Fatal("publicar esperó al disco")
	}
	close(release)
	if !w.Close(time.Now().Add(10 * time.Second)) {
		t.Fatal("lo último salió a tiempo")
	}
	var got []byte
	for len(written) > 0 {
		got = append(got, <-written)
	}
	// Lo último sale siempre; lo sustituido, nunca después.
	if len(got) == 0 || got[len(got)-1] != 4 || len(got) > 2 || !slices.IsSorted(got) {
		t.Fatal(got)
	}
	hung := NewWriter(func([]byte) { select {} })
	hung.Put(nil)
	start = time.Now()
	if hung.Close(start.Add(time.Second)) {
		t.Fatal("un disco parado se dio por escrito")
	}
	if since := time.Since(start); since < time.Second || since > 3*time.Second {
		t.Fatal("cierre", since)
	}
}
