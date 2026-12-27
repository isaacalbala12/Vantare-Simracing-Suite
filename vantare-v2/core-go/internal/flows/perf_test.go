package flows

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"testing"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
)

// raceFrame es la entrega sin hecho pendiente, lo que se envía veinte veces por
// segundo, con una parrilla de 47 coches.
func raceFrame(tb testing.TB) *Frame {
	tb.Helper()
	file, err := os.Open("../../../native/runtime/tests/golden/lmu47.jsonl.gz")
	if err != nil {
		tb.Fatal(err)
	}
	defer file.Close()
	reader, err := gzip.NewReader(file)
	if err != nil {
		tb.Fatal(err)
	}
	line, err := bufio.NewReaderSize(reader, 1<<20).ReadBytes('\n')
	if err != nil {
		tb.Fatal(err)
	}
	snapshot, err := ipc.SnapshotFromSavedJSON(line)
	if err != nil || len(snapshot.State.Cars) != 47 {
		tb.Fatal(err, len(snapshot.State.Cars))
	}
	return &Frame{Snapshot: &snapshot, Tail: Cursor{Epoch: snapshot.Epoch}, Recording: RecordingStatus{State: RecordingDisabled},
		Delivery: Delivery{Tag: DeliveryNone}}
}

func BenchmarkFrame47(b *testing.B) {
	frame := raceFrame(b)
	var wire bytes.Buffer
	if err := WriteFrame(&wire, frame); err != nil {
		b.Fatal(err)
	}
	b.Run("escribir", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := WriteFrame(io.Discard, frame); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("leer", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := ReadFrame(bytes.NewReader(wire.Bytes())); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("copiar", func(b *testing.B) {
		var photo domain.Photo
		for b.Loop() {
			photo.CopyFrom(frame.Snapshot)
		}
	})
	b.Run("foto-leer", func(b *testing.B) {
		b.ReportAllocs()
		data, _ := ipc.SnapshotToJSON(frame.Snapshot)
		for b.Loop() {
			if _, err := ipc.SnapshotFromJSON(data); err != nil {
				b.Fatal(err)
			}
		}
	})
}
