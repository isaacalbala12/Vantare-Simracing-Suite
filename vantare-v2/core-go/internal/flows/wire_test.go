package flows

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"reflect"
	"testing"

	"vantare/core/internal/domain"
)

func TestFrameRoundTripEveryDelivery(t *testing.T) {
	core := newCore(t, 1, 256, "")
	consumer := NewConsumer(core.journal.Tail())
	core.pits(false)
	core.pits(true)
	snapshot := core.last
	snapshot.Origin = domain.DefaultOrigin()
	frame, err := captureFrame(&snapshot, core.journal, consumer)
	if err != nil {
		t.Fatal(err)
	}
	fact := FactOf(Fact{Cursor: frame.Tail, Sequence: 2, Kind: FactKind{
		Tag: FactFlagChanged, Flag: FlagSignalYellow, Active: true,
		Scope: domain.FlagScope{Tag: domain.FlagScopeSector, Sector: 2}}})
	for _, delivery := range []Delivery{
		frame.Delivery, eventDelivery(fact), gapDelivery(GapRecordingDisabled, frame.Tail), {},
	} {
		frame.Delivery = delivery
		frame.Recording = RecordingStatus{RecordingDegraded, CauseStorageFull}
		frame.Durable, frame.HasDurable = frame.Tail, true
		var b bytes.Buffer
		if err := WriteFrame(&b, &frame); err != nil {
			t.Fatal(err)
		}
		got, err := ReadFrame(&b)
		if err != nil {
			t.Fatal(err)
		}
		// La foto vuelve por el códec de ipc; aquí se comparan sus claves.
		if got.Snapshot.Epoch != 1 || got.Snapshot.Sequence != 2 {
			t.Fatal(got.Snapshot)
		}
		got.Snapshot = frame.Snapshot
		if !reflect.DeepEqual(got, frame) {
			t.Fatalf("%+v\nquería %+v", got, frame)
		}
	}
}

// message antepone la longitud, como write_value.
func framed(body string) []byte {
	return append(binary.LittleEndian.AppendUint32(nil, uint32(len(body))), body...)
}

func TestHelloAndAckBytesAreExact(t *testing.T) {
	cursor := Cursor{Epoch: 7, Index: 42}
	for _, c := range []struct {
		cursor *Cursor
		want   string
	}{{&cursor, `["vantare.events.hello.v1",[7,42]]`}, {nil, `["vantare.events.hello.v1",null]`}} {
		var b bytes.Buffer
		if err := WriteHello(&b, c.cursor); err != nil || !bytes.Equal(b.Bytes(), framed(c.want)) {
			t.Fatalf("%q %v", b.String(), err)
		}
		if got, err := ReadHello(&b); err != nil || !reflect.DeepEqual(got, c.cursor) {
			t.Fatal(got, err)
		}
	}
	var b bytes.Buffer
	if err := WriteAck(&b, cursor); err != nil || !bytes.Equal(b.Bytes(), framed(`["vantare.events.ack.v1",[7,42]]`)) {
		t.Fatalf("%q %v", b.String(), err)
	}
	if got, err := ReadAck(&b); err != nil || got != cursor {
		t.Fatal(got, err)
	}
}

func TestBoundsPartialFramesVersionsAndInvalidCutsAreRejected(t *testing.T) {
	oversized := binary.LittleEndian.AppendUint32(nil, MaxFrameBytes+1)
	if _, err := ReadFrame(bytes.NewReader(oversized)); !errors.Is(err, ErrInvalidData) {
		t.Fatal("sin leer cuerpo ni reservarlo", err)
	}
	if _, err := ReadFrame(bytes.NewReader([]byte{1, 0})); err == nil || err == io.EOF {
		t.Fatal("cabecera truncada", err)
	}
	if _, err := ReadFrame(bytes.NewReader(nil)); err != io.EOF {
		t.Fatal("fin limpio", err)
	}
	for _, body := range []string{
		`["vantare.events.v999",null]`,
		`["vantare.events.ack.v1",[-1,0]]`,
		`["vantare.events.ack.v1",[1,18446744073709551615]]`,
		`["vantare.events.ack.v1",[1.0,0]]`,
		`["vantare.events.ack.v1",[1]]`,
	} {
		if _, err := ReadAck(bytes.NewReader(framed(body))); err == nil {
			t.Error("aceptado", body)
		}
	}
	snapshot := domain.DefaultSnapshot()
	snapshot.Epoch = 1
	frame := Frame{Snapshot: &snapshot, Tail: Cursor{Epoch: 2}}
	if frame.validate() == nil {
		t.Fatal("época distinta")
	}
	frame.Tail = Cursor{Epoch: 1, Index: math.MaxUint64}
	if frame.validate() == nil {
		t.Fatal("cola agotada")
	}
}
