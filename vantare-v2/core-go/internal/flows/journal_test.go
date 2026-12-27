package flows

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"vantare/core/internal/domain"
)

func pitState(inPits bool) domain.State {
	return domain.State{
		SourceState: domain.SourceStateLive,
		Cars:        []domain.Car{{ID: 7, InPits: domain.Reliable(inPits)}},
		Player:      &domain.Player{Car: 7},
	}
}

// fakeCore hace de núcleo: numera fotos y las observa en su journal.
type fakeCore struct {
	t       *testing.T
	journal *Journal
	epoch   uint64
	last    domain.Snapshot
}

func newCore(t *testing.T, epoch uint64, retention int, path string) *fakeCore {
	t.Helper()
	j, err := OpenJournal(epoch, retention, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(j.Close)
	return &fakeCore{t: t, journal: j, epoch: epoch}
}

func (c *fakeCore) observe(state domain.State) {
	next := domain.Snapshot{Epoch: c.epoch, Sequence: c.last.Sequence + 1, State: state}
	c.journal.Observe(&c.last, &next)
	c.last = next
}

func (c *fakeCore) pits(inPits bool) { c.observe(pitState(inPits)) }

func (c *fakeCore) persist() {
	c.t.Helper()
	if err := c.journal.Persist(); err != nil {
		c.t.Fatal(err)
	}
}

func poll(t *testing.T, consumer *Consumer, j *Journal) Delivery {
	t.Helper()
	d, err := consumer.Poll(j)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func pit(t *testing.T, consumer *Consumer, j *Journal) PitEvent {
	t.Helper()
	d := poll(t, consumer, j)
	if d.Tag != DeliveryEvent || d.Event.IsFact {
		t.Fatalf("se esperaba un evento de boxes: %+v", d)
	}
	return d.Event.Pit
}

func wantDelivery(t *testing.T, consumer *Consumer, j *Journal, want Delivery) {
	t.Helper()
	if got := poll(t, consumer, j); got != want {
		t.Fatalf("entrega %+v, quería %+v", got, want)
	}
}

func tempFile(t *testing.T) string { return filepath.Join(t.TempDir(), "journal.jsonl") }

func read(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestConsumerRestartRecoversFromAckedCursorAndRedeliversWithoutAck(t *testing.T) {
	core := newCore(t, 11, 256, "")
	consumer := NewConsumer(core.journal.Tail())
	core.pits(false)
	core.pits(true)
	core.pits(false)
	first := pit(t, consumer, core.journal)
	if first.Cursor.Epoch != 11 || first.Sequence != 2 || first.Car != 7 || first.WasInPits || !first.InPits {
		t.Fatalf("%+v", first)
	}
	if pit(t, consumer, core.journal) != first {
		t.Fatal("sin ACK se repite")
	}
	consumer.Ack()
	restarted := NewConsumer(consumer.Cursor())
	second := pit(t, restarted, core.journal)
	if second.Sequence != 3 || second.Cursor.Index != 2 || !second.WasInPits || second.InPits {
		t.Fatalf("%+v", second)
	}
	restarted.Ack()
	wantDelivery(t, restarted, core.journal, Delivery{})
	if pit(t, NewConsumer(Cursor{Epoch: 11}), core.journal) != first {
		t.Fatal("el ACK es por consumidor")
	}
}

func TestVolatileRestartDeclaresGap(t *testing.T) {
	core := newCore(t, 12, 256, "")
	core.pits(false)
	consumer := NewConsumer(Cursor{Epoch: 11})
	wantDelivery(t, consumer, core.journal, gapDelivery(GapCoreRestart, core.journal.Tail()))
	consumer.Ack()
	wantDelivery(t, consumer, core.journal, Delivery{})
	core.pits(true)
	if pit(t, consumer, core.journal).Sequence != 2 {
		t.Fatal("sigue desde la base")
	}
}

func TestExhaustedRetentionDeclaresGapThenResumes(t *testing.T) {
	core := newCore(t, 1, 2, "")
	consumer := NewConsumer(core.journal.Tail())
	for i := 1; i <= 6; i++ {
		core.pits(i%2 == 0)
	}
	wantDelivery(t, consumer, core.journal, gapDelivery(GapRetention, Cursor{Epoch: 1, Index: 5}))
	consumer.Ack()
	wantDelivery(t, consumer, core.journal, Delivery{})
	core.pits(false)
	if pit(t, consumer, core.journal).Sequence != 7 {
		t.Fatal("sigue")
	}
}

func TestReplicatedCutDeclaresEventsMissedByTheOwner(t *testing.T) {
	initial := Cursor{Epoch: 1}
	owner := NewJournal(initial)
	producer := NewJournal(Cursor{Epoch: 1, Index: 2})
	producer.push(PitOf(PitEvent{Sequence: 4, InPits: true}))
	if err := owner.replicate(producer.Tail(), producer.events); err != nil {
		t.Fatal(err)
	}
	consumer := NewConsumer(initial)
	wantDelivery(t, consumer, owner, gapDelivery(GapRetention, producer.Tail()))
	consumer.Ack()
	wantDelivery(t, consumer, owner, Delivery{})
}

func TestRecordingRecoversEveryConfirmedEvent(t *testing.T) {
	path := tempFile(t)
	core := newCore(t, 20, 1, path)
	saved := core.journal.Tail()
	core.pits(false)
	for i := 2; i <= 5; i++ {
		core.pits(i%2 == 0)
		if durable, ok := core.journal.DurableCursor(); ok && durable == core.journal.Tail() {
			t.Fatal("observar no confirma disco")
		}
		core.persist()
		if durable, _ := core.journal.DurableCursor(); durable != core.journal.Tail() {
			t.Fatal("persist confirma")
		}
	}
	prefix := read(t, path)
	core.persist()
	if !bytes.Equal(read(t, path), prefix) {
		t.Fatal("persistir dos veces deduplica")
	}
	core.journal.Close()

	core = newCore(t, 21, 1, path)
	base := core.journal.Tail()
	core.pits(true)
	core.pits(false)
	core.persist()
	if !bytes.HasPrefix(read(t, path), prefix) {
		t.Fatal("append-only")
	}
	consumer := NewConsumer(saved)
	var got [][2]uint64
	next := func() {
		e := pit(t, consumer, core.journal)
		got = append(got, [2]uint64{e.Cursor.Epoch, e.Sequence})
		consumer.Ack()
	}
	for range 4 {
		next()
	}
	wantDelivery(t, consumer, core.journal, gapDelivery(GapCoreRestart, base))
	consumer.Ack()
	next()
	want := [][2]uint64{{20, 2}, {20, 3}, {20, 4}, {20, 5}, {21, 2}}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%v", got)
		}
	}
	wantDelivery(t, consumer, core.journal, Delivery{})
	if pit(t, NewConsumer(base), core.journal).Cursor.Epoch != 21 {
		t.Fatal("consumidor nuevo")
	}
}

func TestRecordingDeclaresTheUncertainRestartBoundary(t *testing.T) {
	path := tempFile(t)
	core := newCore(t, 1, 4, path)
	saved := core.journal.Tail()
	core.pits(false)
	core.pits(true)
	core.persist()
	core.pits(false) // no confirmado: se pierde
	core.journal.Close()
	core = newCore(t, 2, 4, path)
	base := core.journal.Tail()
	core.pits(false)
	core.pits(true)
	core.persist()
	consumer := NewConsumer(saved)
	if pit(t, consumer, core.journal).Cursor.Epoch != 1 {
		t.Fatal("prefijo")
	}
	consumer.Ack()
	wantDelivery(t, consumer, core.journal, gapDelivery(GapCoreRestart, base))
	consumer.Ack()
	if pit(t, consumer, core.journal).Cursor.Epoch != 2 {
		t.Fatal("época nueva")
	}
}

func TestRecordingRecoversNewEpochsAfterAckOfALostEvent(t *testing.T) {
	path := tempFile(t)
	core := newCore(t, 1, 4, path)
	core.pits(false)
	core.pits(true)
	core.persist()
	core.pits(false)
	acked := core.journal.Tail()
	for epoch := uint64(2); epoch <= 3; epoch++ {
		core.journal.Close()
		core = newCore(t, epoch, 4, path)
		core.pits(false)
		core.pits(true)
		core.persist()
	}
	consumer := NewConsumer(acked)
	for _, c := range []Cursor{{Epoch: 2, Index: 1}, {Epoch: 3, Index: 2}} {
		wantDelivery(t, consumer, core.journal, gapDelivery(GapCoreRestart, c))
		consumer.Ack()
		if pit(t, consumer, core.journal).Cursor.Epoch != c.Epoch {
			t.Fatal("época")
		}
		consumer.Ack()
	}
	wantDelivery(t, consumer, core.journal, Delivery{})
}

func TestTornTailPreservesTheDurablePrefix(t *testing.T) {
	path := tempFile(t)
	core := newCore(t, 1, 2, path)
	saved := core.journal.Tail()
	core.pits(false)
	core.pits(true)
	core.persist()
	core.journal.Close()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("[1,2,")
	f.Close()
	prefix := read(t, path)
	core = newCore(t, 2, 2, path)
	if !bytes.Equal(read(t, path), append(prefix, "\tABORTED\n"...)) {
		t.Fatalf("%q", read(t, path))
	}
	if pit(t, NewConsumer(saved), core.journal).Sequence != 2 {
		t.Fatal("prefijo")
	}
	core.journal.Close()
	newCore(t, 3, 2, path)
}

func TestLostUnconfirmedRetentionCannotBeReportedAsDurable(t *testing.T) {
	path := tempFile(t)
	core := newCore(t, 1, 1, path)
	for i := 1; i <= 4; i++ {
		core.pits(i%2 == 0)
	}
	if core.journal.Persist() == nil {
		t.Fatal("historia discontinua aceptada")
	}
	if _, ok := core.journal.DurableCursor(); ok || len(read(t, path)) != 0 {
		t.Fatal("nada durable")
	}
}

func TestOnlyReliableObservationsOfTheSameCarMakeFacts(t *testing.T) {
	core := newCore(t, 1, 256, "")
	consumer := NewConsumer(core.journal.Tail())
	core.pits(false)
	missing := pitState(true)
	missing.Cars[0].InPits = domain.Quality[bool]{}
	core.observe(missing)
	core.pits(true)
	stale := pitState(true)
	stale.SourceState = domain.SourceStateStale
	core.observe(stale)
	core.pits(false)
	estimated := pitState(true)
	estimated.Cars[0].InPits = domain.Estimated(true)
	core.observe(estimated)
	session := pitState(true)
	session.Session.ID = 2
	core.observe(session)
	player := pitState(false)
	player.Session.ID = 2
	player.Cars[0].ID, player.Player.Car = 8, 8
	core.observe(player)
	for _, kind := range []FactKind{
		{Tag: FactSourceChanged, SourceBefore: domain.SourceStateLive, SourceAfter: domain.SourceStateStale},
		{Tag: FactSourceChanged, SourceBefore: domain.SourceStateStale, SourceAfter: domain.SourceStateLive},
		{Tag: FactSessionChanged},
	} {
		d := poll(t, consumer, core.journal)
		if !d.Event.IsFact || d.Event.Fact.Kind != kind {
			t.Fatalf("%+v, quería %+v", d, kind)
		}
		consumer.Ack()
	}
	wantDelivery(t, consumer, core.journal, Delivery{})
}

func TestInvalidConfigurationAndMalformedRecordsFail(t *testing.T) {
	if _, err := OpenJournal(1, 0, ""); err == nil {
		t.Fatal("retención cero")
	}
	path := tempFile(t)
	for _, c := range []struct {
		epoch   uint64
		content string
	}{
		{2, "[99,1,1,2,0,7,false,true]\n"},
		{1, "[1,1,1,2,0,7,false,true]\n"}, // época creciente
		{2, "[1,1,1,2,0,7,false,false]\n"},
		{2, "[1,1.0,1,2,0,7,false,true]\n"},
		{2, "[1,2,1,2,0,7,false,true]\n"},
		{2, string(bytes.Repeat([]byte{'x'}, 300))},
	} {
		os.WriteFile(path, []byte(c.content), 0o600)
		if _, err := OpenJournal(c.epoch, 1, path); err == nil {
			t.Errorf("aceptado %q", c.content)
		}
	}
}

func TestLateRecordingAndOnOffSegments(t *testing.T) {
	path := tempFile(t)
	core := newCore(t, 30, 256, "")
	j := core.journal
	saved := j.Tail()
	for i := 1; i <= 4; i++ {
		core.pits(i%2 == 0)
	}
	if _, err := os.Stat(path); err == nil || j.RecordingStatus() != (RecordingStatus{}) {
		t.Fatal("recording off no crea fichero")
	}
	set := func(p string) {
		if err := j.SetRecording(p); err != nil {
			t.Fatal(err)
		}
	}
	set(path)
	firstBase := j.Tail()
	if _, ok := j.DurableCursor(); ok {
		t.Fatal("base no es evento")
	}
	core.pits(false)
	core.persist()
	first := j.Tail()
	prefix := read(t, path)
	core.pits(true)
	set(path) // activo: idempotente, no salta la cola
	core.persist()
	second := j.Tail()
	set("")
	disabled := read(t, path)
	core.pits(false)
	core.pits(true)
	core.persist()
	if d, _ := j.DurableCursor(); d != second || !bytes.Equal(read(t, path), disabled) {
		t.Fatal("desactivado no escribe")
	}
	alive := NewConsumer(saved)
	for range 7 {
		pit(t, alive, j)
		alive.Ack()
	}
	set(path)
	secondBase := j.Tail()
	core.pits(false)
	core.persist()
	third := j.Tail()
	if !bytes.HasPrefix(read(t, path), prefix) {
		t.Fatal("append-only")
	}
	j.Close()

	core = newCore(t, 31, 1, path)
	consumer := NewConsumer(saved)
	gap := func(at Cursor) {
		wantDelivery(t, consumer, core.journal, gapDelivery(GapRecordingDisabled, at))
		consumer.Ack()
	}
	event := func(at Cursor) {
		if got := pit(t, consumer, core.journal).Cursor; got != at {
			t.Fatalf("%v, quería %v", got, at)
		}
		consumer.Ack()
	}
	gap(firstBase)
	event(first)
	event(second)
	gap(secondBase)
	event(third)
	if d := poll(t, consumer, core.journal); d.Tag != DeliveryGap || d.Reason != GapCoreRestart {
		t.Fatalf("%+v", d)
	}
}

func TestFailedActivationAndLostRetentionAreExplicitDegradation(t *testing.T) {
	path := tempFile(t)
	core := newCore(t, 1, 256, "")
	if core.journal.SetRecording(filepath.Join(path, "no-directory")) == nil {
		t.Fatal("ruta imposible")
	}
	if core.journal.RecordingStatus().State != RecordingDegraded {
		t.Fatal("degradada")
	}
	core.journal.SetRecording("")
	if core.journal.RecordingStatus() != (RecordingStatus{}) {
		t.Fatal("desactivada")
	}
	core = newCore(t, 1, 1, path)
	for i := 1; i <= 5; i++ {
		core.pits(i%2 == 0)
	}
	if core.journal.Persist() == nil || core.journal.RecordingStatus() != (RecordingStatus{RecordingDegraded, CauseInvalidData}) {
		t.Fatalf("%+v", core.journal.RecordingStatus())
	}
	if core.journal.SetRecording(tempFile(t)) == nil {
		t.Fatal("un solo fichero por journal")
	}
	if err := core.journal.SetRecording(path); err != nil {
		t.Fatal(err)
	}
	base := core.journal.Tail()
	core.pits(true)
	core.persist()
	if d, _ := core.journal.DurableCursor(); d == base || core.journal.RecordingStatus().State != RecordingActive {
		t.Fatal("vuelve a grabar")
	}
}

type failingFile struct {
	appendFile
	write, sync error
}

func (f failingFile) Write(b []byte) (int, error) {
	if f.write != nil {
		return 0, f.write
	}
	return f.appendFile.Write(b)
}

func (f failingFile) Sync() error {
	if f.sync != nil {
		return f.sync
	}
	return f.appendFile.Sync()
}

func TestDiskFullDegradesWithoutConfirmingOrStoppingMemory(t *testing.T) {
	full := syscall.Errno(112)
	for _, atSync := range []bool{false, true} {
		core := newCore(t, 1, 2, tempFile(t))
		core.pits(false)
		core.pits(true)
		f := failingFile{appendFile: core.journal.recording.file}
		if atSync {
			f.sync = full
		} else {
			f.write = full
		}
		core.journal.recording.file = f
		if err := core.journal.Persist(); !errors.Is(err, full) {
			t.Fatal(err)
		}
		if core.journal.RecordingStatus() != (RecordingStatus{RecordingDegraded, CauseStorageFull}) {
			t.Fatalf("%+v", core.journal.RecordingStatus())
		}
		if _, ok := core.journal.DurableCursor(); ok || core.journal.Persist() == nil {
			t.Fatal("nada durable y sin reintento incierto")
		}
		consumer := NewConsumer(Cursor{Epoch: 1})
		pit(t, consumer, core.journal)
		core.pits(false)
		consumer.Ack()
		pit(t, consumer, core.journal)
	}
}
