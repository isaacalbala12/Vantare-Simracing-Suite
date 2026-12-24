package core

import (
	"errors"
	"reflect"
	"testing"

	"vantare/core/internal/domain"
)

func TestFuelAndDeltaAreBuiltAcrossPhotos(t *testing.T) {
	c := New(1)
	observe(t, c, lapPhoto(0, 0, 100, 50, 0.25))
	observe(t, c, lapPhoto(0, 1, 100, 0, 0))
	observe(t, c, lapPhoto(ms(100), 2, 96, 10, 0.1))
	fuel := c.snapshot().State.Player.Fuel
	eq(t, fuel.PerLapL, est(4.0), "consumo")
	eq(t, fuel.LapsLeft, est(24.0), "vueltas")

	c = New(1)
	observe(t, c, lapPhoto(0, 0, 100, 100, 0.5))
	for _, p := range []struct {
		at                int
		lap               uint32
		distance, elapsed float64
	}{{0, 1, 0, 0}, {100, 1, 100, 0.5}, {200, 2, 0, 0}, {300, 2, 50, 0.15}} {
		observe(t, c, lapPhoto(ms(p.at), p.lap, 100, p.distance, p.elapsed))
	}
	near(t, c.snapshot().State.Player.DeltaBestS, -0.1, "delta")
}

func TestPauseRestoresTheLastLivePhotoButNotAnotherSession(t *testing.T) {
	c := New(1)
	observe(t, c, observation(0, 0, 0.5))
	var live domain.Photo
	live.CopyFrom(c.snapshot())
	c.Tick(ms(500))
	eq(t, c.snapshot().State.SourceState, domain.SourceStateStale, "silencio")
	paused := observation(ms(600), 0, 0.9)
	paused.State.SourceState = domain.SourceStatePaused
	observe(t, c, paused)
	var retained domain.Photo
	retained.CopyFrom(c.snapshot())
	eq(t, retained.State.DrivingSituation, domain.DrivingSituationUnknown, "pausa en confirmación")
	retained.State.SourceState = domain.SourceStateLive
	retained.State.DrivingSituation = live.State.DrivingSituation
	if !reflect.DeepEqual(retained.State, live.State) {
		t.Fatalf("la pausa no conserva la última viva:\n%+v\n%+v", retained.State, live.State)
	}
	paused.Origin.ReceivedAt, paused.State.Session.ID = ms(700), 2
	observe(t, c, paused)
	eq(t, c.snapshot().State.Session.ID, 2, "sesión")
	eq(t, c.snapshot().State.Player.Telemetry.Throttle, rel(0.9), "no hereda")
	c.Tick(ms(1200))
	eq(t, c.snapshot().State.SourceState, domain.SourceStateStale, "silencio en pausa")
}

func TestPauseRetentionScope(t *testing.T) {
	cases := []struct {
		name     string
		change   func(*domain.Observation)
		retained bool
	}{
		{"same", func(*domain.Observation) {}, true},
		{"session", func(o *domain.Observation) { o.State.Session.ID++ }, false},
		{"player", func(o *domain.Observation) { o.State.Player.Car = 1 }, false},
		{"source", func(o *domain.Observation) { o.Origin.Source.Simulator = "other" }, false},
		{"situation", func(o *domain.Observation) { o.State.DrivingSituation = domain.DrivingSituationGarage }, true},
		{"calidad de metadatos", func(o *domain.Observation) {
			o.State.Session.TrackName = domain.Quality[string]{}
			o.State.Session.Kind = old(domain.SessionKind{Tag: domain.SessionKindRace})
		}, true},
	}
	for _, tc := range cases {
		c := New(1)
		observe(t, c, observation(0, 0, 0.5))
		pause := observation(ms(100), 0, 0.9)
		pause.State.SourceState = domain.SourceStatePaused
		tc.change(pause)
		observe(t, c, pause)
		want := 0.9
		if tc.retained {
			want = 0.5
		}
		eq(t, c.snapshot().State.Player.Telemetry.Throttle, rel(want), tc.name)

		// La confirmación de situación usa el mismo ámbito.
		c = New(1)
		garage := observation(0, 0, 0.5)
		garage.State.DrivingSituation = domain.DrivingSituationGarage
		observe(t, c, garage)
		garage.Origin.ReceivedAt, garage.Origin.SourceTime = ms(200), ms(200)
		tc.change(garage)
		observe(t, c, garage)
		garage.Origin.ReceivedAt, garage.Origin.SourceTime = ms(250), ms(250)
		observe(t, c, garage)
		situation := domain.DrivingSituationUnknown
		if tc.retained {
			situation = domain.DrivingSituationGarage
		}
		eq(t, c.snapshot().State.DrivingSituation, situation, tc.name+" situación")
	}
}

func TestFrozenPlayerClockKeepsTheLastValidPlayerUntilPauseSilence(t *testing.T) {
	for _, simulator := range []string{"lmu", "acc", "unknown"} {
		c := New(1)
		live := observation(0, 0, 0.5)
		live.Origin.Source.Simulator = simulator
		observe(t, c, live)
		frozen := observation(ms(100), ms(100), 0.5)
		frozen.Origin.Source.Simulator = simulator
		frozen.State.Capabilities.DriverInputs = domain.CapabilityWithData
		frozen.State.Player.Telemetry.Throttle = old(0.9)
		observe(t, c, frozen)
		eq(t, c.snapshot().State.Player.Telemetry.Throttle, old(0.9), "scoring vivo")
		pause := observation(ms(200), 0, 0.5)
		pause.Origin.Source.Simulator = simulator
		pause.State.SourceState = domain.SourceStatePaused
		observe(t, c, pause)
		eq(t, c.snapshot().State.Player.Telemetry.Throttle, rel(0.5), "jugador retenido")
		c.Tick(ms(449))
		eq(t, c.snapshot().State.DrivingSituation == domain.DrivingSituationPaused, false, "449")
		c.Tick(ms(450))
		eq(t, c.snapshot().State.DrivingSituation, domain.DrivingSituationPaused, "450")
		c.Tick(ms(699))
		eq(t, c.snapshot().State.SourceState, domain.SourceStatePaused, "699")
		c.Tick(ms(700))
		eq(t, c.snapshot().State.SourceState, domain.SourceStateStale, "700")
		eq(t, c.snapshot().State.Player.Telemetry.Throttle, old(0.5), "700")
	}
}

func TestSilenceAndFrozenClockGoStaleAndRecover(t *testing.T) {
	c := New(1)
	_, ok := c.FreshnessDeadline()
	eq(t, ok, false, "sin foto no hay plazo")
	adapter := &script{}
	step := func(at int) {
		t.Helper()
		if err := c.Step(adapter, ms(at)); err != nil {
			t.Fatal(err)
		}
	}
	adapter.push(*observation(0, 0, 0.5))
	step(0)
	eq(t, c.snapshot().Sequence, 1, "primera")
	step(499)
	deadline, _ := c.FreshnessDeadline()
	eq(t, deadline, ms(500), "plazo")
	eq(t, c.snapshot().Sequence, 1, "fresco")
	step(500)
	_, ok = c.FreshnessDeadline()
	eq(t, ok, false, "ya obsoleto")
	step(900)
	stale := c.snapshot()
	eq(t, stale.Sequence, 2, "una sola vez")
	eq(t, stale.State.Cars[0].Position, old(uint32(1)), "obsoleto")
	eq(t, stale.State.Capabilities.Gaps, domain.CapabilityWithData, "capacidad")
	eq(t, c.FreshnessReason(), domain.ReasonSilence.Text(), "motivo")

	adapter.push(*observation(ms(1000), 0, 0.5)) // el reloj de la fuente no avanza
	step(1000)
	eq(t, c.snapshot().Sequence, 3, "congelada")
	eq(t, c.snapshot().State.Cars[0].Position, old(uint32(1)), "congelada")
	adapter.push(*observation(ms(1100), ms(100), 0.5))
	step(1100)
	back := c.snapshot()
	eq(t, [2]uint64{back.Epoch, back.Sequence}, [2]uint64{1, 4}, "vuelve")
	eq(t, back.State.Cars[0].Position, rel(uint32(1)), "vuelve")
}

func TestDisconnectDegradesAtOnceAndRejectionsPublishNothing(t *testing.T) {
	c := New(1)
	adapter := &script{}
	if err := c.Step(adapter, 0); err != nil {
		t.Fatal(err)
	}
	adapter.fail(domain.ErrDisconnected)
	if err := c.Step(adapter, ms(10)); !errors.Is(err, domain.ErrDisconnected) {
		t.Fatal(err)
	}
	eq(t, c.snapshot().Sequence, 0, "sin datos no hay nada que degradar")
	adapter.push(*observation(ms(20), ms(20), 0.5))
	if err := c.Step(adapter, ms(20)); err != nil {
		t.Fatal(err)
	}
	adapter.fail(domain.RejectedError("versión"))
	var rejected domain.RejectedError
	if err := c.Step(adapter, ms(30)); !errors.As(err, &rejected) {
		t.Fatal(err)
	}
	eq(t, c.snapshot().Sequence, 1, "rechazo del adaptador")
	duplicated := observation(ms(40), ms(40), 0.5)
	duplicated.State.Cars = append(duplicated.State.Cars, car(1, 4))
	adapter.push(*duplicated)
	err := c.Step(adapter, ms(40))
	eq(t, err, error(Reject{DuplicateCar: 1}), "rechazo del núcleo")
	eq(t, err.Error(), "coche duplicado: 1", "texto")
	eq(t, c.snapshot().Sequence, 1, "sin cambios")
	adapter.fail(domain.ErrDisconnected)
	if c.Step(adapter, ms(50)) == nil {
		t.Fatal("se esperaba error")
	}
	eq(t, c.snapshot().Sequence, 2, "degrada al instante")
	eq(t, c.snapshot().State.Cars[0].Position, old(uint32(1)), "degrada")
}

// flows registra lo que el núcleo entrega a journal y series.
type flows struct {
	events [][2]uint64
	series []uint64
}

func (f *flows) Observe(previous, next *domain.Snapshot) {
	f.events = append(f.events, [2]uint64{previous.Sequence, next.Sequence})
}

type seriesSink struct{ *flows }

func (s seriesSink) Observe(next *domain.Snapshot) { s.series = append(s.series, next.Sequence) }

func TestDemandAndVisibilityRevisionsFeedNoFlows(t *testing.T) {
	c := New(1)
	f := &flows{}
	c.Events, c.Series = f, seriesSink{f}
	c.SetDemandMask(1)
	if err := c.Step(&script{}, 0); err != nil {
		t.Fatal(err)
	}
	eq(t, c.snapshot().Sequence, 0, "sin adquisición no hay nada que refrescar")
	observe(t, c, lapPhoto(0, 1, 100, 0, 0))
	c.SetDemandMask(^uint64(0))
	if err := c.Step(&script{}, ms(10)); err != nil {
		t.Fatal(err)
	}
	eq(t, c.snapshot().Sequence, 2, "reconexión")
	paused := lapPhoto(ms(100), 1, 100, 0, 0)
	paused.State.SourceState = domain.SourceStatePaused
	observe(t, c, paused)
	deadline, _ := c.FreshnessDeadline()
	eq(t, deadline, ms(350), "plazo de situación")
	c.Tick(ms(350))
	eq(t, c.snapshot().State.DrivingSituation, domain.DrivingSituationPaused, "asentada")
	eq(t, c.snapshot().Origin.ReceivedAt, ms(100), "sin adquisición nueva")
	deadline, _ = c.FreshnessDeadline()
	eq(t, deadline, ms(600), "plazo de silencio")
	if !reflect.DeepEqual(f.events, [][2]uint64{{0, 1}, {2, 3}}) || !reflect.DeepEqual(f.series, []uint64{1}) {
		t.Fatalf("flujos: eventos %v series %v", f.events, f.series)
	}
}

func TestReadersCoalesceAndNeverShareMemory(t *testing.T) {
	c := New(3)
	r := c.Subscribe()
	dead := c.Subscribe()
	dead.Close()
	var photo domain.Photo
	<-r.Wake()
	r.Latest(&photo)
	eq(t, photo.Sequence, 0, "vacía antes de observar")
	eq(t, photo.State.SourceState, domain.SourceStateWaiting, "esperando")
	for i := range 100 {
		observe(t, c, observation(ms(i), ms(i), 0.5))
	}
	<-r.Wake()
	select {
	case <-r.Wake():
		t.Fatal("las publicaciones no se agrupan")
	default:
	}
	r.Latest(&photo)
	eq(t, photo.Sequence, 100, "la última")
	observe(t, c, observation(ms(101), ms(101), 0.9))
	eq(t, photo.State.Player.Telemetry.Throttle, rel(0.5), "la copia no cambia")
	eq(t, len(c.readers), 1, "el lector cerrado se descarta")
	c.Close()
	for range r.Wake() {
	}
}

func TestConcurrentReaderSeesMonotonicSequences(t *testing.T) {
	c := New(1)
	r := c.Subscribe()
	done := make(chan uint64)
	go func() {
		var photo domain.Photo
		seen := uint64(0)
		for range r.Wake() {
			r.Latest(&photo)
			if photo.Sequence < seen || (photo.Sequence > 0 && len(photo.State.Cars) != 3) {
				t.Errorf("foto incoherente %d", photo.Sequence)
			}
			seen = photo.Sequence
		}
		done <- seen
	}()
	o := observation(0, 0, 0.5)
	for i := range 5000 {
		o.Origin.ReceivedAt, o.Origin.SourceTime = ms(i), ms(i)
		observe(t, c, o)
	}
	var last domain.Photo
	r.Latest(&last)
	c.Close()
	<-done
	eq(t, last.Sequence, 5000, "última")
}

// Una copia debe ser igual al original y no compartir nada modificable: cubre
// las listas que se añadan al modelo.
func TestPhotoCopyIsDeep(t *testing.T) {
	var src domain.Snapshot
	fill(reflect.ValueOf(&src).Elem())
	var photo domain.Photo
	for range 2 {
		photo.CopyFrom(&src)
		if !reflect.DeepEqual(photo.Snapshot, src) {
			t.Fatalf("la copia difiere:\n%+v\n%+v", photo.Snapshot, src)
		}
		unshared(t, "snapshot", reflect.ValueOf(src), reflect.ValueOf(photo.Snapshot))
	}
}

func fill(v reflect.Value) {
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Field(i).CanSet() {
				fill(v.Field(i))
			}
		}
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem())
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 2, 2))
		fill(v.Index(0))
		fill(v.Index(1))
	case reflect.Array:
		for i := range v.Len() {
			fill(v.Index(i))
		}
	case reflect.String:
		v.SetString("x")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(1)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(1)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1)
	}
}

func unshared(t *testing.T, path string, a, b reflect.Value) {
	switch a.Kind() {
	case reflect.Struct:
		for i := range a.NumField() {
			unshared(t, path+"."+a.Type().Field(i).Name, a.Field(i), b.Field(i))
		}
	case reflect.Pointer:
		if !a.IsNil() {
			if a.Pointer() == b.Pointer() {
				t.Fatalf("puntero compartido en %s", path)
			}
			unshared(t, path, a.Elem(), b.Elem())
		}
	case reflect.Slice:
		if a.Len() > 0 && a.Pointer() == b.Pointer() {
			t.Fatalf("lista compartida en %s", path)
		}
		for i := range a.Len() {
			unshared(t, path+"[]", a.Index(i), b.Index(i))
		}
	}
}
