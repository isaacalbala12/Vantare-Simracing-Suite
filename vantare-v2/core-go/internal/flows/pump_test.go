// El pump real contra un storage en memoria que muere donde diga el guion. Sin
// proceso ni reloj (series_stop_tests y series_loss_pump_tests de Rust).

package flows

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"vantare/core/internal/domain"
)

type fakeStorage struct {
	answers string // una por línea; al agotarse, fin de salida
	diesOn  string // orden al recibir la cual ya no se le puede escribir
}

type fakeInput struct {
	diesOn   string
	dead     bool
	received strings.Builder
}

func (f *fakeInput) Write(b []byte) (int, error) {
	f.dead = f.dead || (f.diesOn != "" && bytes.HasPrefix(b, []byte(`["`+f.diesOn+`"`)))
	if f.dead {
		return 0, errors.New("tubería rota por el storage falso")
	}
	return f.received.Write(b)
}

type fakeOutput struct {
	answers     *strings.Reader
	beforeReady func() error
}

func (f *fakeOutput) Read(b []byte) (int, error) {
	if before := f.beforeReady; before != nil {
		f.beforeReady = nil
		if err := before(); err != nil {
			return 0, err
		}
	}
	return f.answers.Read(b)
}

type fakePipe struct {
	storagePipe
	in  *fakeInput
	out *fakeOutput
}

func newFakePipe(s fakeStorage, progress *atomic.Uint64) *fakePipe {
	p := &fakePipe{in: &fakeInput{diesOn: s.diesOn}, out: &fakeOutput{answers: strings.NewReader(s.answers)}}
	p.storagePipe = storagePipe{input: p.in, output: bufio.NewReader(p.out), progress: progress}
	return p
}

type script struct {
	t               *testing.T
	pipe            *fakePipe
	replacements    []fakeStorage
	beforeReady     func(responses *atomic.Uint64) error
	previous        []string
	confirmed       []uint64
	waits           []time.Duration
	finish          chan uint64
	cancel          chan struct{}
	finishOnReplace bool
	cancelOnWait    bool
	// La cancelación se ve solo bajo el candado del proceso.
	cancelRace, cancelled bool
	idleCrash             bool
	probes, receives      int
	duringWait            func()
	duringReceive         []func()
}

func (s *script) replace(pipe *storagePipe, confirmed uint64) error {
	s.confirmed = append(s.confirmed, confirmed)
	if s.cancelled {
		return ErrInterrupted
	}
	if len(s.replacements) == 0 {
		s.t.Fatal("relanzamiento inesperado")
	}
	next := s.replacements[0]
	s.replacements = s.replacements[1:]
	s.previous = append(s.previous, s.pipe.in.received.String())
	s.pipe = newFakePipe(next, pipe.progress)
	if before := s.beforeReady; before != nil {
		s.beforeReady = nil
		progress := pipe.progress
		s.pipe.out.beforeReady = func() error { return before(progress) }
	}
	*pipe = s.pipe.storagePipe
	if s.finishOnReplace {
		s.finish <- requested
	}
	return nil
}

func (s *script) probe() error {
	s.probes++
	if !s.idleCrash {
		s.t.Fatal("sonda inesperada")
	}
	s.idleCrash = false
	return broken("tubería rota por el storage falso", nil)
}

func (s *script) receive(chunks <-chan *SeriesChunk) (*SeriesChunk, bool) {
	if s.receives++; s.receives >= 16 {
		s.t.Fatal("el pump dejó de avanzar")
	}
	if len(s.duringReceive) > 0 {
		step := s.duringReceive[0]
		s.duringReceive = s.duringReceive[1:]
		step()
	}
	select {
	case chunk, ok := <-chunks:
		return chunk, !ok
	default:
		return nil, false
	}
}

func (s *script) wait(finish <-chan uint64, cancel <-chan struct{}, delay time.Duration) (uint64, waitResult) {
	s.waits = append(s.waits, delay)
	if s.duringWait != nil {
		s.duringWait()
		s.duringWait = nil
	}
	s.cancelled = s.cancelled || s.cancelRace
	if s.cancelOnWait {
		return 0, waitCancelled
	}
	return 0, waitTimeout
}

// requested son los intentos que pide el Core al cerrar.
const requested = 4

const (
	finishedAnswer = "[\"ack\",2]\n[\"finished\",3,true,4]\n"
	readyEmpty     = "[\"ready\",0,false,0]\n"
)

// pendingChunk es el literal de series_stop_tests.
func pendingChunk() *SeriesChunk {
	return testChunk(2, 1)
}

func testChunk(index, sequence uint64) *SeriesChunk {
	return &SeriesChunk{Index: index, LostBefore: index - 1, Block: LapBlock{Epoch: 7, Car: 7, Samples: []LapSample{{
		Sequence: sequence, DistanceM: domain.Reliable(0.0), ElapsedS: domain.Reliable(0.0),
		SpeedMps: domain.Reliable(50.0), Throttle: domain.Reliable(0.75), Brake: domain.Reliable(0.0),
	}}}}
}

// blocks son bloques 1..n consecutivos sin pérdidas.
func blocks(n uint64) (out []*SeriesChunk) {
	for i := uint64(1); i <= n; i++ {
		c := testChunk(i, i)
		c.LostBefore, c.Offset = 0, i-1
		out = append(out, c)
	}
	return out
}

type rig struct {
	*pump
	script    *script
	chunks    chan *SeriesChunk
	events    chan SessionEvent
	delivery  sessionDelivery
	watermark atomic.Uint64
	health    storageHealth
	progress  atomic.Uint64
	stopLog   bytes.Buffer
}

func newRig(t *testing.T, first fakeStorage, chunks ...*SeriesChunk) *rig {
	r := &rig{chunks: make(chan *SeriesChunk, 64), events: make(chan SessionEvent, sessionQueue)}
	for _, c := range chunks {
		r.chunks <- c
	}
	r.script = &script{t: t, finish: make(chan uint64, 1), cancel: make(chan struct{})}
	r.script.pipe = newFakePipe(first, &r.progress)
	at := time.Unix(1000, 0)
	r.pump = &pump{
		chunks: r.chunks, finish: r.script.finish, cancel: r.script.cancel, watermark: &r.watermark,
		sessions: &sessionPump{events: r.events, delivery: &r.delivery}, health: &r.health,
		losses: &SeriesLosses{}, now: func() time.Time { at = at.Add(idleProbe); return at },
	}
	return r
}

func (r *rig) drain() (SeriesStorageState, error) {
	pipe := r.script.pipe.storagePipe
	return r.run(&pipe, r.script, &r.stopLog)
}

// commands son las órdenes que recibió cada proceso.
func (r *rig) commands() []string {
	return append(slices.Clone(r.script.previous), r.script.pipe.in.received.String())
}

func lines(s string) []string {
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

func wantKind(t *testing.T, err error, kind error, context string) {
	t.Helper()
	if !errors.Is(err, kind) {
		t.Fatalf("%s: %v, quería %v", context, err, kind)
	}
}

func closingRig(t *testing.T, s fakeStorage) *rig {
	r := newRig(t, s, pendingChunk())
	r.script.finish <- requested
	return r
}

func TestTheAppendCommandIsByteExact(t *testing.T) {
	r := closingRig(t, fakeStorage{answers: finishedAnswer})
	if _, err := r.drain(); err != nil {
		t.Fatal(err)
	}
	// Bloque literal de las pruebas de Rust.
	chunk := `["vantare.series-chunk.v1",2,1,0,["vantare.player-lap.v1",7,0,7,0,null,false,[[1,[1,0.0],[1,0.0],[1,50.0],[1,0.75],[1,0.0]]]]]`
	want := "[\"append\"," + chunk + "]\n[\"finish\",4]\n[\"stop\"]\n"
	if got := r.commands()[0]; got != want {
		t.Fatalf("%q", got)
	}
}

func TestStopAfterFinished(t *testing.T) {
	for _, c := range []struct {
		name, diesOn string
		logged       bool
	}{{"sano", "", false}, {"se va antes de stop", "stop", true}} {
		r := closingRig(t, fakeStorage{finishedAnswer, c.diesOn})
		state, err := r.drain()
		if err != nil || state != (SeriesStorageState{3, true, 4}) {
			t.Fatal(c.name, state, err)
		}
		if !strings.Contains(r.commands()[0], "[\"finish\",4]\n") || (r.stopLog.Len() > 0) != c.logged {
			t.Fatal(c.name, r.commands(), r.stopLog.String())
		}
		if c.logged && strings.Count(r.stopLog.String(), "\n") != 1 {
			t.Fatal(r.stopLog.String())
		}
	}
}

// Sin finished válido nunca se da por completa.
func TestAnUnusableFinishedIsNeverComplete(t *testing.T) {
	type table struct {
		answers string
		diesOn  []string
		kind    error
	}
	ack := "[\"ack\",2]\n"
	cases := []table{
		{"", []string{"finish", "stop", ""}, ErrBrokenPipe},
		{`["finished",3,true,4]`, []string{"stop"}, ErrInvalidData},
		{"[\"status\",3,true,4]\n", []string{"stop"}, ErrInvalidData},
		{"[\"finished\",3,true]\n", []string{"stop"}, ErrInvalidData},
		{"[\"finished\",\"3\",true,4]\n", []string{"stop"}, ErrInvalidData},
		{"[\"finished\",5,true,4]\n", []string{"stop"}, ErrInvalidData},
		{"basura\n", []string{"stop"}, ErrInvalidData},
		// #2905: detrás del último ACK o para otros intentos.
		{"[\"finished\",1,true,4]\n", []string{"", "stop"}, ErrInvalidData},
		{"[\"finished\",3,true,3]\n", []string{"", "stop"}, ErrInvalidData},
		{"[\"finished\",3,true,5]\n", []string{"", "stop"}, ErrInvalidData},
		{"[\"finished\",3,false,4]\n", []string{"stop"}, ErrBrokenPipe},
	}
	for _, c := range cases {
		for _, diesOn := range c.diesOn {
			r := closingRig(t, fakeStorage{ack + c.answers, diesOn})
			// Sin relevo: el único del cierre también muere sin contestar.
			r.script.replacements = []fakeStorage{{}}
			_, err := r.drain()
			wantKind(t, err, c.kind, c.answers+diesOn)
			if r.stopLog.Len() != 0 || r.watermark.Load() != 2 {
				t.Fatal(c.answers, r.stopLog.String(), r.watermark.Load())
			}
		}
	}
}

func TestAFinishedExactlyAtTheLastAckIsConfirmed(t *testing.T) {
	for _, diesOn := range []string{"", "stop"} {
		r := closingRig(t, fakeStorage{"[\"ack\",2]\n[\"finished\",2,true,4]\n", diesOn})
		if state, err := r.drain(); err != nil || state != (SeriesStorageState{2, true, 4}) {
			t.Fatal(state, err)
		}
	}
}

func TestACommittedAppendWithoutAckIsReplayedOnce(t *testing.T) {
	r := newRig(t, fakeStorage{answers: "[\"ack\",1]\n"}, blocks(2)...)
	r.script.replacements = []fakeStorage{{answers: "[\"ready\",2,false,0]\n[\"ack\",2]\n[\"finished\",2,true,4]\n"}}
	r.script.finishOnReplace = true
	state, err := r.drain()
	if err != nil || !state.Finished {
		t.Fatal(state, err)
	}
	// #3021: con un ACK recibido, el relanzamiento sabe que hay un bloque.
	if !slices.Equal(r.script.confirmed, []uint64{1}) || r.watermark.Load() != 2 {
		t.Fatal(r.script.confirmed)
	}
	first, replay := lines(r.commands()[0]), lines(r.commands()[1])
	if len(replay) != 3 || first[len(first)-1] != replay[0] || !strings.HasPrefix(replay[0], `["append",`) ||
		!strings.HasPrefix(replay[1], `["finish",`) {
		t.Fatal(first, replay)
	}
	if !slices.Equal(r.script.waits, []time.Duration{250 * time.Millisecond}) {
		t.Fatal(r.script.waits)
	}
}

func TestAnAckBehindThePendingChunkDoesNotConfirmIt(t *testing.T) {
	r := closingRig(t, fakeStorage{answers: "[\"ack\",1]\n"})
	_, err := r.drain()
	wantKind(t, err, ErrInvalidData, "ACK por detrás del índice")
	if r.watermark.Load() != 0 || len(r.commands()) != 1 {
		t.Fatal(r.watermark.Load(), r.commands())
	}
}

func TestSessionQueuedDuringOutageWaitsForTheUnconfirmedAppend(t *testing.T) {
	r := newRig(t, fakeStorage{}, blocks(1)...)
	r.script.duringWait = func() { r.events <- openOrder() }
	r.script.finishOnReplace = true
	r.script.replacements = []fakeStorage{{answers: readyEmpty +
		"[\"ack\",1]\n[\"ack-session\",\"open\",1,2]\n[\"finished\",1,true,4]\n"}}
	if state, err := r.drain(); err != nil || !state.Finished {
		t.Fatal(state, err)
	}
	first, resumed := lines(r.commands()[0]), lines(r.commands()[1])
	if len(first) != 1 || len(resumed) != 4 || resumed[0] != first[0] ||
		!strings.HasPrefix(resumed[1], `["session-open",`) {
		t.Fatal(first, resumed)
	}
}

func TestThreeAttemptsAndOnlyAMinuteOfGoodWritesResetsThem(t *testing.T) {
	r := newRig(t, fakeStorage{}, pendingChunk())
	r.script.replacements = []fakeStorage{{}, {}, {}}
	_, err := r.drain()
	wantKind(t, err, ErrBrokenPipe, "agotado")
	delays := []time.Duration{250 * time.Millisecond, 500 * time.Millisecond, time.Second}
	if len(r.commands()) != 4 || !slices.Equal(r.script.confirmed, []uint64{0, 0, 0}) || !slices.Equal(r.script.waits, delays) {
		t.Fatal(r.script.waits, r.script.confirmed)
	}
	start := time.Unix(1000, 0)
	var policy relaunchPolicy
	policy.delay()
	policy.written(start)
	policy.written(start.Add(59 * time.Second))
	if policy.attempts != 1 {
		t.Fatal(policy.attempts)
	}
	policy.written(start.Add(time.Minute))
	if d, _ := policy.delay(); d != delays[0] {
		t.Fatal(d)
	}
}

func TestInvalidReadyIsFinal(t *testing.T) {
	for _, ready := range []string{
		"[\"ready\",1,false,0]\n[\"ack\",3]\n[\"finished\",3,true,4]\n",
		"[\"ready\",2,true,2]\n[\"ack\",3]\n[\"finished\",3,true,4]\n",
	} {
		second := testChunk(3, 2)
		second.Offset, second.LostBefore = 1, 0
		r := newRig(t, fakeStorage{answers: "[\"ack\",2]\n"}, pendingChunk(), second)
		r.script.replacements = []fakeStorage{{answers: ready}}
		r.script.finishOnReplace = true
		_, err := r.drain()
		wantKind(t, err, ErrInvalidData, ready)
		if r.watermark.Load() != 2 || r.commands()[1] != "" {
			t.Fatal(r.commands())
		}
	}
}

func TestCancelInterruptsBackoffAndInvalidDataNeverEntersIt(t *testing.T) {
	r := newRig(t, fakeStorage{}, pendingChunk())
	r.script.cancelOnWait = true
	_, err := r.drain()
	wantKind(t, err, ErrInterrupted, "soltado")
	if len(r.commands()) != 1 || len(r.script.waits) != 1 {
		t.Fatal(r.script.waits)
	}

	r = newRig(t, fakeStorage{answers: "[\"wrong-ack\"]\n"}, pendingChunk())
	_, err = r.drain()
	wantKind(t, err, ErrInvalidData, "ACK")
	if len(r.script.waits) != 0 {
		t.Fatal(r.script.waits)
	}

	r = newRig(t, fakeStorage{}, pendingChunk())
	r.script.cancelRace = true
	_, err = r.drain()
	wantKind(t, err, ErrInterrupted, "carrera")
	if len(r.commands()) != 1 {
		t.Fatal(r.commands())
	}
}

func TestClosingRestartsOnceEvenWhenTheReplacementDies(t *testing.T) {
	r := newRig(t, fakeStorage{answers: "[\"ack\",1]\n"}, blocks(4)...)
	r.script.replacements = []fakeStorage{{answers: "[\"ready\",1,false,0]\n"}}
	r.script.finish <- requested
	_, err := r.drain()
	wantKind(t, err, ErrBrokenPipe, "cierre")
	if r.watermark.Load() != 1 || len(r.commands()) != 2 || len(r.script.waits) != 0 {
		t.Fatal(r.commands(), r.script.waits)
	}
}

// closeDuringReopen: cae con el segundo bloque en vuelo; el reloj avanza desde
// que arranca el relevo hasta que contesta ready.
func closeDuringReopen(t *testing.T, replacedAt, readyAt int) (*rig, SeriesStorageState, error) {
	start := time.Unix(1000, 0)
	limit := newDeadline(ProductCloseLimits, start, 1)
	r := newRig(t, fakeStorage{answers: "[\"ack\",1]\n"}, blocks(4)...)
	r.script.replacements = []fakeStorage{{answers: "[\"ready\",1,false,0]\n[\"ack\",2]\n[\"ack\",3]\n[\"ack\",4]\n[\"finished\",4,true,4]\n"}}
	r.script.beforeReady = func(responses *atomic.Uint64) error {
		if responses.Load() != 1 {
			t.Fatal("un ACK previo", responses.Load())
		}
		for at := replacedAt; at <= readyAt; at++ {
			progress := responses.Load() + r.health.replacementStarts.Load()
			if err := limit.check(start.Add(time.Duration(at)*time.Second), progress); err != nil {
				return err
			}
		}
		return nil
	}
	r.script.finish <- requested
	state, err := r.drain()
	return r, state, err
}

func TestAReplacementIsProgressButCannotExtendTheCap(t *testing.T) {
	// Arranca a los 3 s y contesta a los 11: sin contar el arranque, vencería a los 10.
	if r, state, err := closeDuringReopen(t, 3, 11); err != nil || state != (SeriesStorageState{4, true, 4}) || r.watermark.Load() != 4 {
		t.Fatal(state, err)
	}
	if _, _, err := closeDuringReopen(t, 2, 11); err != nil {
		t.Fatal(err)
	}
	if _, _, err := closeDuringReopen(t, 6, 14); err != nil {
		t.Fatal(err)
	}
	for _, at := range [][2]int{{2, 12}, {6, 15}} {
		r, _, err := closeDuringReopen(t, at[0], at[1])
		if err == nil || r.watermark.Load() != 1 || r.commands()[1] != "" {
			t.Fatal(at, err)
		}
	}
}

func TestAReplacementThatNeverStartsIsNotProgress(t *testing.T) {
	r := newRig(t, fakeStorage{}, pendingChunk())
	r.script.cancelled = true
	r.script.finish <- requested
	_, err := r.drain()
	wantKind(t, err, ErrInterrupted, "nunca arrancó")
	if r.health.replacementStarts.Load() != 0 || len(r.commands()) != 1 {
		t.Fatal(r.commands())
	}
}

func TestIdleChildDeathIsProbedAndRecovered(t *testing.T) {
	r := newRig(t, fakeStorage{})
	r.script.replacements = []fakeStorage{{answers: readyEmpty + "[\"finished\",0,true,4]\n"}}
	r.script.finishOnReplace, r.script.idleCrash = true, true
	if state, err := r.drain(); err != nil || !state.Finished || r.script.probes != 1 || r.commands()[0] != "" {
		t.Fatal(state, err, r.commands())
	}
}

func TestAProducerThatLeavesWithoutFinishIsInterrupted(t *testing.T) {
	r := newRig(t, fakeStorage{answers: "[\"ack\",1]\n"}, blocks(1)...)
	close(r.chunks)
	_, err := r.drain()
	wantKind(t, err, ErrInterrupted, "sin finish")
	if r.watermark.Load() != 1 {
		t.Fatal(r.watermark.Load())
	}
}

func openOrder() SessionEvent {
	return SessionEvent{Tag: SessionOpen, Epoch: 1, Session: 2, Kind: "race", TrackName: "Spa",
		Vehicle: "coche original", ClassName: "GT3", StartedAtMs: 100}
}

func lapOrder1() SessionEvent {
	official := uint32(100_000)
	return SessionEvent{Tag: SessionLap, Epoch: 1, Session: 2, Car: 4, Lap: 1, OfficialMs: &official}
}

func sessionRig(t *testing.T, first, resumed string) *rig {
	r := newRig(t, fakeStorage{answers: first})
	r.script.replacements = []fakeStorage{{answers: resumed}}
	r.events <- openOrder()
	r.events <- lapOrder1()
	r.script.finish <- requested
	if state, err := r.drain(); err != nil || !state.Finished {
		t.Fatal(state, err)
	}
	return r
}

func TestAMissingSessionIsReopenedBeforeRetryingTheLap(t *testing.T) {
	r := sessionRig(t, "[\"ack-session\",\"open\",1,2]\n", readyEmpty+
		"[\"rejected\",\"missing\"]\n[\"ack-session\",\"open\",1,2]\n[\"ack-lap\",1,2,4,1]\n[\"finished\",0,true,4]\n")
	initial, replay := lines(r.commands()[0]), lines(r.commands()[1])
	if replay[0] != initial[1] || replay[1] != initial[0] || replay[2] != initial[1] {
		t.Fatal(initial, replay)
	}
	want := `["session-open",{"className":"GT3","epoch":1,"kind":"race","kindText":"","session":2,"startedAtMs":100,"trackName":"Spa","vehicle":"coche original"}]`
	if initial[0] != want {
		t.Fatal(initial[0])
	}
}

func TestAnOpenWithoutAckIsReplayedOnceAndAConflictIsOnlyAWarning(t *testing.T) {
	ok, conflict := "[\"ack-session\",\"open\",1,2]\n", "[\"rejected\",\"conflict\"]\n"
	lap, end := "[\"ack-lap\",1,2,4,1]\n", "[\"finished\",0,true,4]\n"
	for _, answers := range []string{ok + lap, ok + conflict, conflict + lap} {
		r := sessionRig(t, "", readyEmpty+answers+end)
		commands := r.commands()
		if strings.Count(commands[1], `["session-open",`) != 1 || !strings.Contains(commands[1], `["finish",4]`) ||
			lines(commands[0])[0] != lines(commands[1])[0] {
			t.Fatal(answers, commands)
		}
	}
}

func TestUnsupportedMetaStopsSessionOrders(t *testing.T) {
	r := newRig(t, fakeStorage{answers: "[\"unsupported\",\"meta\"]\n[\"finished\",0,true,4]\n"})
	r.events <- openOrder()
	r.events <- lapOrder1()
	r.script.finish <- requested
	if _, err := r.drain(); err != nil {
		t.Fatal(err)
	}
	if !r.delivery.disabled.Load() || strings.Contains(r.commands()[0], `["lap"`) {
		t.Fatal(r.commands())
	}
}

func TestAnOutageThenAGoodMinute(t *testing.T) {
	r := newRig(t, fakeStorage{}, blocks(3)...)
	close(r.chunks) // sin más bloques el pump sale solo
	r.script.replacements = []fakeStorage{{answers: readyEmpty + "[\"ack\",1]\n[\"ack\",2]\n[\"ack\",3]\n"}}
	at := time.Unix(1000, 0)
	r.now = func() time.Time { at = at.Add(61 * time.Second); return at }
	_, err := r.drain()
	wantKind(t, err, ErrInterrupted, "productor")
	if r.watermark.Load() != 3 || r.health.down.Load() || r.health.relaunches.Load() != 1 ||
		r.policy.attempts != 0 || !r.health.interrupted() {
		t.Fatal(r.watermark.Load(), r.policy.attempts)
	}
}

// producer publica con la suscripción real hacia la cola del pump.
type producer struct {
	*feed
	ticks int
}

func (p *producer) emit(n int) {
	for range n {
		p.ticks++
		p.photo(p.ticks, 0)
		p.series.Flush()
	}
}

func TestAFullQueueKeepsItsLossMarkerThroughARecovery(t *testing.T) {
	p := &producer{feed: newFeed(t, 1, 32)}
	r := newRig(t, fakeStorage{})
	r.chunks = nil
	r.pump.chunks = p.queue.C
	r.script.replacements = []fakeStorage{{answers: readyEmpty}}
	r.script.duringWait = func() { p.emit(33) }
	pipe := r.script.pipe.storagePipe
	if _, err := r.recover(&pipe, r.script, broken("rota", nil)); err != nil {
		t.Fatal(err)
	}
	status, _ := p.series.Status()
	if status.Dropped == 0 || len(p.queue.C) != 32 {
		t.Fatal(status)
	}
	for range 32 {
		p.chunk()
	}
	p.emit(1)
	if got := p.chunk().LostBefore; got != status.Dropped {
		t.Fatal(got, status.Dropped)
	}
}

// orders son las órdenes que cambian la base, con su motivo si lo llevan.
func orders(t *testing.T, commands []string) (out []string) {
	for _, line := range lines(strings.Join(commands, "")) {
		v, ok := parseJSON([]byte(line))
		a, _ := v.([]any)
		if !ok || len(a) == 0 {
			t.Fatal("orden JSON", line)
		}
		name := a[0].(string)
		var index any
		switch name {
		case "append":
			index = a[1].([]any)[1]
		case "finish":
			index = a[1]
		default:
			continue
		}
		order := fmt.Sprint(name, " ", index)
		if len(a) > 2 {
			order += fmt.Sprint(" ", a[2])
		}
		out = append(out, order)
	}
	return out
}

// Pasos antes de que el pump pida el siguiente bloque: emitir n y/o cerrar.
type step struct {
	emit  int
	close bool
}

var (
	idle    = step{}
	closing = step{close: true}
)

func emit(n int) step { return step{emit: n} }

// #2916: adquisición real con una cola de dos bloques y el pump real.
func TestTheLossCauseThatTravelsToStorage(t *testing.T) {
	acks := func(finished string, indexes ...int) (s string) {
		for _, i := range indexes {
			s += fmt.Sprintf("[\"ack\",%d]\n", i)
		}
		return s + finished
	}
	end := func(watermark, attempted int) string {
		return fmt.Sprintf("[\"finished\",%d,true,%d]\n", watermark, attempted)
	}
	ready := func(n int) string { return fmt.Sprintf("[\"ready\",%d,false,0]\n", n) }
	type outage struct {
		during  step
		answers string
	}
	cases := []struct {
		name, first string
		steps       []step
		outage      *outage
		want        string
	}{
		{"sin pérdidas", acks(end(2, 2), 1, 2), []step{idle, emit(2), idle, closing}, nil,
			"append 1,append 2,finish 2"},
		{"carga con storage sano", acks(end(6, 6), 1, 2, 6), []step{idle, emit(5), idle, emit(1), closing}, nil,
			"append 1,append 2,append 6 captureBackpressure,finish 6 captureBackpressure"},
		{"cola perdida justo antes de cerrar", acks(end(2, 5), 1, 2), []step{idle, emit(5), closing}, nil,
			"append 1,append 2,finish 5 captureBackpressure"},
		{"descartes con storage caído", acks("", 1),
			[]step{idle, emit(1), emit(1), idle, idle, idle, emit(1), closing},
			&outage{emit(5), ready(1) + acks(end(8, 8), 2, 3, 4, 8)},
			"append 1,append 2,append 2,append 3,append 4,append 8 writerDown,finish 8 writerDown"},
		{"cola perdida cerrando con storage caído", acks("", 1), []step{idle, emit(1), emit(1)},
			&outage{step{emit: 5, close: true}, ready(1) + acks(end(4, 7), 2, 3, 4)},
			"append 1,append 2,append 2,append 3,append 4,finish 7 writerDown"},
		{"las dos causas son mixed", acks("", 1, 2, 6),
			[]step{idle, emit(5), idle, emit(1), emit(1), idle, idle, idle, emit(1), closing},
			&outage{emit(5), ready(6) + acks(end(13, 13), 7, 8, 9, 13)},
			"append 1,append 2,append 6 captureBackpressure,append 7 captureBackpressure,append 7 captureBackpressure," +
				"append 8 captureBackpressure,append 9 captureBackpressure,append 13 mixed,finish 13 mixed"},
		{"cola llena justo antes de caer es duda", acks("", 1),
			[]step{idle, emit(1), emit(5), idle, idle, emit(1), closing},
			&outage{idle, ready(1) + acks(end(7, 7), 2, 3, 7)},
			"append 1,append 2,append 2,append 3,append 7 unknown,finish 7 unknown"},
		{"antes de ir al día es duda", acks(end(6, 6), 1, 2, 6), []step{emit(5), idle, idle, emit(1), closing}, nil,
			"append 1,append 2,append 6 unknown,finish 6 unknown"},
		{"poniéndose al día tras relanzar es duda", acks("", 1),
			[]step{idle, emit(1), emit(1), emit(3), idle, idle, emit(1), closing},
			&outage{emit(2), ready(1) + acks(end(8, 8), 2, 3, 4, 8)},
			"append 1,append 2,append 2,append 3,append 4,append 8 unknown,finish 8 unknown"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := &producer{feed: newFeed(t, 1, 2)}
			r := newRig(t, fakeStorage{answers: c.first})
			r.pump.chunks, r.pump.losses = p.queue.C, p.series.Losses()
			// Reloj quieto: aquí no hay sondas en reposo.
			r.now = func() time.Time { return time.Time{} }
			act := func(s step) func() {
				return func() {
					p.emit(s.emit)
					if s.close {
						status, _ := p.series.Status()
						r.script.finish <- status.Attempted
					}
				}
			}
			for _, s := range c.steps {
				r.script.duringReceive = append(r.script.duringReceive, act(s))
			}
			if c.outage != nil {
				r.script.replacements = []fakeStorage{{answers: c.outage.answers}}
				r.script.duringWait = act(c.outage.during)
			}
			state, err := r.drain()
			if err != nil || !state.Finished || len(r.script.duringReceive) != 0 {
				t.Fatal(state, err, len(r.script.duringReceive))
			}
			if got := strings.Join(orders(t, r.commands()), ","); got != c.want {
				t.Fatalf("%s\nquería %s", got, c.want)
			}
		})
	}
}
