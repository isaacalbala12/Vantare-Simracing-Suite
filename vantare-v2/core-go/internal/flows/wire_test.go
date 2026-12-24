package flows

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"reflect"
	"strings"
	"testing"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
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
		`["vantare.events.ack.v999",[1,0]]`,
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

// Forma literal de journal.rs, event.rs y wire.rs.
func TestJournalFileAndFrameDeliveryBytesAreExact(t *testing.T) {
	path := tempFile(t)
	core := newCore(t, 3, 256, "")
	if err := core.journal.SetRecording(path); err != nil {
		t.Fatal(err)
	}
	core.pits(false)
	core.pits(true)
	lap := pitState(true)
	lap.Flags = domain.Reliable([]domain.Flag{})
	core.observe(lap)
	flag := lap
	flag.Flags = domain.Reliable([]domain.Flag{{Kind: domain.FlagKind{Tag: domain.FlagKindYellow},
		Scope: domain.FlagScope{Tag: domain.FlagScopeCar, Car: 7}}})
	core.observe(flag)
	paused := flag
	paused.SourceState = domain.SourceStatePaused
	core.observe(paused)
	core.persist()
	want := "[2,0,3]\n[1,1,3,2,0,7,false,true]\n[3,2,3,4,0,[1,1,[2,7],true]]\n[3,3,3,5,0,[4,1,4]]\n"
	if got := string(read(t, path)); got != want {
		t.Fatalf("%q", got)
	}
	snapshot := core.last
	snapshot.Origin = domain.DefaultOrigin()
	consumer := NewConsumer(Cursor{Epoch: 3})
	for _, delivery := range []string{
		`[0,[3,1],2,0,7,false,true]`, `[2,[3,2,3,4,0,[1,1,[2,7],true]]]`,
	} {
		frame, err := captureFrame(&snapshot, core.journal, consumer)
		if err != nil {
			t.Fatal(err)
		}
		consumer.Ack()
		var b bytes.Buffer
		if err := WriteFrame(&b, &frame); err != nil {
			t.Fatal(err)
		}
		if tail := `",[3,3],[3,3],[1],` + delivery + `]`; !bytes.HasSuffix(b.Bytes(), []byte(tail)) ||
			!bytes.HasPrefix(b.Bytes()[4:], []byte(`["vantare.events.v1","`)) {
			t.Fatalf("%s", b.Bytes())
		}
	}
}

// La escritura directa da los mismos bytes que serializar el mensaje entero, y
// la lectura directa, el mismo frame que la general.
func TestFramePhotoIsWrittenAndReadDirectly(t *testing.T) {
	frame := raceFrame(t)
	frame.Snapshot.State.Cars[0].Driver.Name = "a\"b\\c\n\t\x01\u2028ñ<&>\x7f日\xff"
	photo, err := ipc.SnapshotToJSON(frame.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	tail := []any{wireCursor(frame.Tail), nil, []any{RecordingDisabled}, nil}
	var general, direct bytes.Buffer
	if err := writeValue(&general, append([]any{frameTag, string(photo)}, tail...)); err != nil {
		t.Fatal(err)
	}
	var buffer frameBuffer
	for range 2 { // la segunda, con los búferes ya usados
		direct.Reset()
		if err := buffer.write(&direct, frame); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(direct.Bytes(), general.Bytes()) {
			t.Fatal("bytes distintos")
		}
	}
	got, err := buffer.read(&direct)
	if err != nil {
		t.Fatal(err)
	}
	// Con un escape que este núcleo no escribe se lee por el camino general.
	odd := bytes.Replace(general.Bytes()[4:], []byte(`\"version`), []byte(`\u0022version`), 1)
	other, err := ReadFrame(bytes.NewReader(framed(string(odd))))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, other) || !reflect.DeepEqual(got.Tail, frame.Tail) {
		t.Fatal("las dos lecturas difieren")
	}
	good := string(general.Bytes()[4:])
	for name, bad := range map[string]string{
		"sin cerrar":       good[:len(good)/2],
		"cola":             good + "1",
		"sin resto":        photoHead + `{}"]`,
		"vacía":            photoHead + `",[1,0],null,[0],null]`,
		"control en foto":  photoHead + "{\n}" + good[len(good)-20:],
		"utf-8 roto":       strings.Replace(good, "Le Mans", "\xff", 1) + "\xff",
		"barra al final":   photoHead + `\`,
		"escape cortado":   strings.Replace(good, `\"version`, `\x`, 1),
		"foto no es texto": `["vantare.events.v1",1,[1,0],null,[0],null]`,
	} {
		if _, err := ReadFrame(bytes.NewReader(framed(bad))); err == nil {
			t.Errorf("%s: aceptado", name)
		}
	}
}
