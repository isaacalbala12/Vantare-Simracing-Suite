package flows

import (
	"slices"
	"testing"

	"vantare/core/internal/domain"
)

// feed hace de núcleo: numera fotos y las muestrea.
type feed struct {
	t      *testing.T
	series Series
	queue  *ChunkQueue
	snap   domain.Snapshot
}

func newFeed(t *testing.T, epoch uint64, capacity int) *feed {
	t.Helper()
	f := &feed{t: t, snap: domain.Snapshot{Epoch: epoch}}
	if capacity > 0 {
		f.subscribe(capacity)
	}
	return f
}

func (f *feed) subscribe(capacity int) {
	f.t.Helper()
	queue, err := f.series.Subscribe(capacity)
	if err != nil {
		f.t.Fatal(err)
	}
	f.queue = queue
}

func lapState(lap uint32, distance, elapsed float64) domain.State {
	return domain.State{
		SourceState: domain.SourceStateLive,
		Cars: []domain.Car{{ID: 7, Laps: domain.Reliable(lap),
			LapDistanceM: domain.Reliable(distance), LapElapsedS: domain.Reliable(elapsed)}},
		Player: &domain.Player{Car: 7, Telemetry: domain.Telemetry{
			SpeedMps: domain.Reliable(50.0), Throttle: domain.Reliable(0.75), Brake: domain.Reliable(0.25)}},
	}
}

func (f *feed) see(state domain.State) {
	f.snap.Sequence++
	f.snap.State = state
	f.series.Observe(&f.snap)
}

func (f *feed) lap(lap uint32, distance, elapsed float64) { f.see(lapState(lap, distance, elapsed)) }

// photo es la de las pruebas de entrega de Rust.
func (f *feed) photo(index int, lap uint32) {
	f.lap(lap, float64(index%128), float64(index%128)/10)
}

func (f *feed) chunk() *SeriesChunk {
	f.t.Helper()
	select {
	case c := <-f.queue.C:
		return c
	default:
		f.t.Fatal("sin chunk")
		return nil
	}
}

func (f *feed) empty() {
	f.t.Helper()
	if len(f.queue.C) != 0 {
		f.t.Fatal("chunk inesperado")
	}
}

func wire(t *testing.T, c *SeriesChunk) string {
	t.Helper()
	b, err := c.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func sequences(c *SeriesChunk) (out []uint64) {
	for _, s := range c.Block.Samples {
		out = append(out, s.Sequence)
	}
	return out
}

func TestLateSubscriptionStartsCleanAndEmitsV1Bytes(t *testing.T) {
	f := newFeed(t, 7, 0)
	for i := 1; i <= 128; i++ {
		f.lap(0, float64(i), float64(i))
	}
	other := lapState(0, 0, 0)
	other.Session.ID = 8
	f.see(other)
	f.series.Flush()
	if _, subscribed := f.series.Status(); subscribed {
		t.Fatal("sin suscripción")
	}
	if _, err := f.series.Subscribe(0); err == nil {
		t.Fatal("capacidad cero")
	}
	f.subscribe(2)
	f.series.Flush()
	f.empty()
	f.lap(0, 0, 0)
	f.lap(0, 100, 2)
	f.lap(1, 0, 0)
	// Contrato v1 literal de Rust, independiente del codificador.
	want := `["vantare.series-chunk.v1",1,0,0,["vantare.player-lap.v1",7,0,7,0,132,false,[` +
		`[130,[1,0.0],[1,0.0],[1,50.0],[1,0.75],[1,0.25]],` +
		`[131,[1,100.0],[1,2.0],[1,50.0],[1,0.75],[1,0.25]]]]]`
	if got := wire(t, f.chunk()); got != want {
		t.Fatal(got)
	}
	f.series.Flush()
	next := f.chunk()
	if next.Index != 2 || next.Offset != 0 || next.LostBefore != 0 || next.Block.Lap != 1 ||
		next.Block.Gap || !slices.Equal(sequences(next), []uint64{132}) {
		t.Fatalf("%+v", next)
	}
	if s, _ := f.series.Status(); s.Attempted != 2 || s.Delivered != 2 || s.Dropped != 0 {
		t.Fatalf("%+v", s)
	}
}

func TestQualityIsPreservedWithoutFabricatingZeros(t *testing.T) {
	f := newFeed(t, 1, 2)
	state := lapState(0, 0, 0)
	state.Player.Telemetry = domain.Telemetry{Throttle: domain.Estimated(0.5), Brake: domain.Stale(0.25)}
	f.see(state)
	f.series.Flush()
	want := `["vantare.series-chunk.v1",1,0,0,["vantare.player-lap.v1",1,0,7,0,null,false,[[1,[1,0.0],[1,0.0],[0,null],[2,0.5],[3,0.25]]]]]`
	if got := wire(t, f.chunk()); got != want {
		t.Fatal(got)
	}
}

func TestInvalidChunksAreRejected(t *testing.T) {
	ok := func() *SeriesChunk {
		s := LapSample{Sequence: 1, ElapsedS: domain.Reliable(1.0)}
		n := s
		n.Sequence = 2
		return &SeriesChunk{Index: 1, Block: LapBlock{Epoch: 1, Samples: []LapSample{s, n}}}
	}
	wire(t, ok())
	for name, spoil := range map[string]func(*SeriesChunk){
		"índice cero":   func(c *SeriesChunk) { c.Index = 0 },
		"pérdidas":      func(c *SeriesChunk) { c.LostBefore = 1 },
		"época":         func(c *SeriesChunk) { c.Block.Epoch = 0 },
		"sello antiguo": func(c *SeriesChunk) { c.Block.SealedAt = 2 },
		"orden":         func(c *SeriesChunk) { c.Block.Samples[1].Sequence = 1 },
		"retroceso":     func(c *SeriesChunk) { c.Block.Samples[1].ElapsedS = domain.Reliable(0.5) },
		"pedal":         func(c *SeriesChunk) { c.Block.Samples[0].Throttle = domain.Reliable(1.5) },
		"negativo":      func(c *SeriesChunk) { c.Block.Samples[0].SpeedMps = domain.Stale(-1.0) },
		"demasiadas":    func(c *SeriesChunk) { c.Block.Samples = make([]LapSample, 65) },
	} {
		c := ok()
		spoil(c)
		if _, err := c.Bytes(); err == nil {
			t.Error("aceptado", name)
		}
	}
}

func TestMissingProgressMarksAGapWithoutSampling(t *testing.T) {
	f := newFeed(t, 1, 8)
	f.lap(0, 0, 0)
	missing := lapState(0, 100, 2)
	missing.Cars[0].LapDistanceM = domain.Quality[float64]{}
	f.see(missing)
	f.lap(1, 0, 0)
	sealed := f.chunk()
	if !sealed.Block.Gap || sealed.Block.SealedAt != 3 || len(sealed.Block.Samples) != 1 {
		t.Fatalf("%+v", sealed.Block)
	}
}

func TestJumpsAndIdentityChangesNeverInventAClosedLap(t *testing.T) {
	f := newFeed(t, 1, 8)
	f.photo(0, 0)
	other := lapState(0, 1, 0.1)
	other.Session.ID = 8
	f.see(other)
	abandoned := f.chunk()
	if !abandoned.Block.Gap || abandoned.Block.SealedAt != 0 || abandoned.Block.Session != 0 {
		t.Fatalf("%+v", abandoned.Block)
	}
	jump := lapState(4, 2, 0.2)
	jump.Session.ID = 8
	f.see(jump)
	abandoned = f.chunk()
	if !abandoned.Block.Gap || abandoned.Block.SealedAt != 0 || abandoned.Block.Session != 8 {
		t.Fatalf("%+v", abandoned.Block)
	}
	f.series.Flush()
	if c := f.chunk(); c.Index != 3 || c.Offset != 0 || c.Block.Lap != 4 {
		t.Fatalf("%+v", c)
	}
}

func TestSmallDistanceReversalOmitsOnlyTheReversal(t *testing.T) {
	f := newFeed(t, 1, 2)
	for _, p := range [][2]float64{{100, 10}, {99, 11}, {100.5, 13}, {990, 99}} {
		f.lap(5, p[0], p[1])
	}
	f.series.Flush()
	c := f.chunk()
	if !c.Block.Gap || c.Block.Lap != 5 || c.Block.SealedAt != 0 || !slices.Equal(sequences(c), []uint64{1, 3, 4}) {
		t.Fatalf("%+v", c.Block)
	}
	wire(t, c)
}

func TestDelayedLapCounterNeverAssignsNextLapSamples(t *testing.T) {
	f := newFeed(t, 1, 4)
	f.lap(0, 100, 2)
	f.lap(0, 0, 0)
	f.lap(0, 150, 3)
	f.lap(1, 200, 4)
	sealed := f.chunk()
	if !sealed.Block.Gap || !slices.Equal(sequences(sealed), []uint64{1}) {
		t.Fatalf("%+v", sealed.Block)
	}
	f.series.Flush()
	if !slices.Equal(sequences(f.chunk()), []uint64{4}) {
		t.Fatal("la vuelta nueva")
	}
}

func TestATenMinuteLapStreamsEverySample(t *testing.T) {
	f := newFeed(t, 1, 2)
	var count uint64
	var last *SeriesChunk
	drain := func() {
		for len(f.queue.C) > 0 {
			last = f.chunk()
			if last.Offset != count || last.Block.Gap {
				t.Fatalf("offset %d, quería %d", last.Offset, count)
			}
			count += uint64(len(last.Block.Samples))
			wire(t, last)
		}
	}
	for i := range 60_000 {
		f.lap(0, float64(i), float64(i)/100)
		drain()
		// El sello de la ventana de 18000 sale como chunk parcial, igual que Rust.
		if i == maxLapSamples && count != maxLapSamples {
			t.Fatal("ventana sin vaciar", count)
		}
		if cap(f.series.block.Samples) > 2*MaxChunkSamples {
			t.Fatal("memoria sin tope")
		}
	}
	f.lap(1, 0, 0)
	seal := f.chunk()
	if seal.Offset != count || count+uint64(len(seal.Block.Samples)) != 60_000 || seal.Block.SealedAt == 0 || seal.Block.Gap {
		t.Fatalf("%+v tras %d", seal.Block, count)
	}
	if s, _ := f.series.Status(); s.Dropped != 0 {
		t.Fatal("pérdidas")
	}
}

func TestSamplingWithoutPublishingDoesNotAllocate(t *testing.T) {
	f := newFeed(t, 1, 256)
	f.photo(0, 0)
	for i := 1; i < 63; i++ {
		f.photo(i, 0)
	}
	f.series.Flush()
	i := 63
	if n := testing.AllocsPerRun(50, func() {
		f.snap.Sequence++
		f.snap.State.Cars[0].LapDistanceM = domain.Reliable(float64(i))
		f.snap.State.Cars[0].LapElapsedS = domain.Reliable(float64(i))
		i++
		f.series.Observe(&f.snap)
	}); n != 0 {
		t.Fatal(n, "reservas por foto")
	}
}

func TestChunksArriveDuringTheLapAndTheSealKeepsTheCut(t *testing.T) {
	f := newFeed(t, 7, 4)
	for i := range 64 {
		f.photo(i, 0)
	}
	first := f.chunk()
	if first.Index != 1 || first.Offset != 0 || len(first.Block.Samples) != MaxChunkSamples || first.Block.SealedAt != 0 {
		t.Fatalf("%+v", first)
	}
	f.photo(64, 0)
	f.photo(128, 1)
	final := f.chunk()
	if final.Index != 2 || final.Offset != 64 || final.Block.SealedAt != 66 || !slices.Equal(sequences(final), []uint64{65}) {
		t.Fatalf("%+v", final)
	}
	f.series.Flush()
	if next := f.chunk(); next.Index != 3 || next.Offset != 0 || next.Block.Lap != 1 || next.Block.Samples[0].Sequence != 66 {
		t.Fatalf("%+v", next)
	}
	f.series.Flush()
	f.empty()
}

func TestAFullQueueReportsLossesAndAcquisitionContinues(t *testing.T) {
	f := newFeed(t, 1, 1)
	for i := range 128 {
		f.photo(i, 0)
	}
	if s, _ := f.series.Status(); s.Attempted != 2 || s.Delivered != 1 || s.Dropped != 1 {
		t.Fatalf("%+v", s)
	}
	if f.chunk().Index != 1 {
		t.Fatal("el primero")
	}
	f.photo(128, 1)
	seal := f.chunk()
	if seal.Index != 3 || seal.Offset != 128 || seal.LostBefore != 1 || len(seal.Block.Samples) != 0 || seal.Block.SealedAt != 129 {
		t.Fatalf("%+v", seal)
	}
}

func TestDisconnectionIsVisible(t *testing.T) {
	f := newFeed(t, 1, 1)
	f.queue.Close()
	f.photo(0, 0)
	f.series.Flush()
	if s, _ := f.series.Status(); !s.Disconnected || s.Dropped != 1 {
		t.Fatalf("%+v", s)
	}
	f.photo(1, 0)
	f.series.Flush()
	if s, _ := f.series.Status(); s.Dropped != 2 {
		t.Fatalf("%+v", s)
	}
}

func TestConfigurationCannotReplaceTheSingleOwner(t *testing.T) {
	var s Series
	for _, capacity := range []int{0, MaxQueuedChunks + 1} {
		if _, err := s.Subscribe(capacity); err == nil {
			t.Fatal("capacidad", capacity)
		}
	}
	if _, err := s.Subscribe(1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Subscribe(1); err == nil {
		t.Fatal("dos receptores")
	}
}

func TestAnEmptyGapMarkerIsPublishedOnceAndTheSealStillArrives(t *testing.T) {
	f := newFeed(t, 1, 8)
	for i := range 64 {
		f.photo(i, 0)
	}
	f.chunk()
	missing := lapState(0, 0, 0)
	missing.Cars[0].LapDistanceM = domain.Quality[float64]{}
	f.see(missing)
	f.series.Flush()
	if gap := f.chunk(); !gap.Block.Gap || len(gap.Block.Samples) != 0 {
		t.Fatalf("%+v", gap.Block)
	}
	f.series.Flush()
	f.empty()
	f.photo(128, 1)
	if seal := f.chunk(); seal.Block.SealedAt != 66 || len(seal.Block.Samples) != 0 || !seal.Block.Gap {
		t.Fatalf("%+v", seal.Block)
	}
}

func TestTheSubscriptionRecordsEveryDropForItsWriter(t *testing.T) {
	var none Series
	wantCause(t, none.Losses(), ^uint64(0), "")
	f := newFeed(t, 1, 1)
	losses := f.series.Losses()
	losses.caughtUp()
	tick := 0
	emit := func() { tick++; f.photo(tick, 0); f.series.Flush() }
	emit()
	wantCause(t, losses, ^uint64(0), "")
	emit()
	wantCause(t, losses, 3, LossCaptureBackpressure)
	f.queue.Close()
	emit()
	emit()
	wantCause(t, losses, 3, LossCaptureBackpressure)
	wantCause(t, losses, 4, LossMixed)
	if s, _ := f.series.Status(); s.Dropped != 3 || !s.Disconnected {
		t.Fatalf("%+v", s)
	}
}

// droppedWhileParked: con la cola llena, la adquisición envía, se queda parada
// mientras el pump hace pump y solo entonces anota la pérdida (#2958).
func droppedWhileParked(t *testing.T, before, pump func(*SeriesLosses)) LossCause {
	f := newFeed(t, 1, 1)
	losses := f.series.Losses()
	before(losses)
	f.photo(1, 0)
	f.series.Flush()
	f.series.afterSend = func() { pump(losses) }
	f.photo(2, 0)
	f.series.Flush()
	if s, _ := f.series.Status(); f.series.afterSend != nil || s.Dropped != 1 {
		t.Fatal("el envío no pasó por la puerta")
	}
	losses.answered()
	return losses.before(3)
}

func TestALossIsDoubtOnlyWhenTheWriterChangedBeforeItWasNoted(t *testing.T) {
	relaunched := func(l *SeriesLosses) { l.caughtUp(); l.down(); l.resumed() }
	andCaughtUp := func(l *SeriesLosses) { relaunched(l); l.caughtUp() }
	caughtUp := (*SeriesLosses).caughtUp
	for i, c := range []struct {
		before, pump func(*SeriesLosses)
		want         LossCause
	}{
		{relaunched, caughtUp, LossUnknown},
		{caughtUp, (*SeriesLosses).down, LossUnknown},
		{caughtUp, andCaughtUp, LossUnknown},
		{caughtUp, func(l *SeriesLosses) { l.answered(); l.caughtUp() }, LossCaptureBackpressure},
		{andCaughtUp, func(*SeriesLosses) {}, LossCaptureBackpressure},
	} {
		if got := droppedWhileParked(t, c.before, c.pump); got != c.want {
			t.Errorf("caso %d: %q", i, got)
		}
	}
}
