package engineer

import (
	"bytes"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/flows"
)

// Apagar, parar en boxes y encender: el diario entrega lo atrasado con la foto de
// ahora, y nada de eso se dice.
func TestOldPitStopsAreNotToldOnRestart(t *testing.T) {
	for _, c := range []struct {
		stops  int
		parked bool // encender parado en boxes
	}{{1, false}, {1, true}, {3, false}, {3, true}} {
		path := filepath.Join(t.TempDir(), "cursor.json")
		journal := flows.NewJournal(flows.Cursor{Epoch: 1})
		snapshot := photo()
		first, err := Resume(path)
		check(t, err)
		_, err = first.Apply(frame(t, snapshot, journal, nil), path)
		check(t, err)
		for i := range c.stops { // apagado
			snapshot = observe(journal, snapshot, true)
			if i < c.stops-1 || !c.parked {
				snapshot = observe(journal, snapshot, false)
			}
		}
		worker, err := Resume(path)
		check(t, err)
		r := radio(t, LocaleEs, "")
		consumer := flows.NewConsumer(*worker.Cursor())
		var out bytes.Buffer
		for i := 0; ; i++ {
			f := frame(t, snapshot, journal, consumer)
			applied, err := worker.Apply(f, path)
			check(t, err)
			ingest(t, r, f.Snapshot, applied, time.Duration(i)*ms, &out)
			if f.Delivery.Tag == flows.DeliveryNone {
				break
			}
			consumer.Ack()
		}
		if said := spoken(lines(t, &out)); len(said) != 0 || *worker.Cursor() != journal.Tail() {
			t.Error(c, said)
		}
		// Lo que pasa ya encendido sí.
		snapshot = observe(journal, snapshot, !c.parked)
		f := frame(t, snapshot, journal, consumer)
		applied, err := worker.Apply(f, path)
		check(t, err)
		if applied.Event == nil {
			t.Error(c, "lo nuevo no llega")
		}
	}
}

// Un paso por boxes durante un corte corto de la conexión se dice; uno de hace
// más de 5 s, no. Se mide en tiempo, no en fotos.
func TestAPitFactIsAsOldAsItsTimeNotItsPhotos(t *testing.T) {
	for _, c := range []struct {
		photos int           // entre el hecho y su entrega
		apart  time.Duration // entre una foto y otra
		said   bool
	}{
		{1, 2 * time.Second, true}, // reconexión corta
		{900, 5 * ms, true},        // ACC: 900 fotos son 4,5 s
		{1400, 5 * ms, false},      // y 1400, 7 s
		{100, 100 * ms, false},     // pocas fotos y 10 s
		{1, 30 * time.Second, false},
	} {
		path := filepath.Join(t.TempDir(), "cursor.json")
		journal := flows.NewJournal(flows.Cursor{Epoch: 1})
		snapshot := photo()
		worker, err := Resume(path)
		check(t, err)
		r := radio(t, LocaleEs, "")
		var out bytes.Buffer
		var consumer *flows.Consumer
		at := time.Duration(0)
		deliver := func() {
			f := frame(t, snapshot, journal, consumer)
			applied, err := worker.Apply(f, path)
			check(t, err)
			ingest(t, r, f.Snapshot, applied, at, &out)
		}
		deliver()
		consumer = flows.NewConsumer(*worker.Cursor())
		// El coche entra en boxes y la radio no recibe nada hasta más tarde.
		snapshot = observe(journal, snapshot, true)
		for range c.photos {
			next := *snapshot
			next.Sequence++
			next.Origin.ReceivedAt += c.apart
			snapshot = &next
			at += c.apart
		}
		deliver()
		if got := one(spoken(lines(t, &out)), "pitstops.entry"); got != c.said {
			t.Error(c, got)
		}
	}
}

// Un coche que entra y sale cada segundo no encadena repeticiones.
func TestACarComingAndGoingRepeatsEachMessageOnce(t *testing.T) {
	for _, intent := range []Intent{Yellow, FuelOne} {
		k := newTalk(t)
		if intent == Yellow {
			k.s.State.Flags = domain.Reliable([]domain.Flag{yellow(session)})
		} else {
			k.fuel()
		}
		k.run(500 * ms)
		for range 8 {
			k.car(true)
			k.run(time.Second)
			k.car(false)
			k.run(time.Second)
		}
		k.run(8 * time.Second)
		n := 0
		for _, i := range k.voice.intents {
			if i == intent {
				n++
			}
		}
		if n != 2 {
			t.Error(intent.Key(), "empieza", n, k.voice.intents)
		}
	}
}

// Un coche que se queda al lado más que la vida de la bandera o del limitador no
// los da por dichos.
func TestAFlagThatRanOutBesideACarSoundsWhenClear(t *testing.T) {
	for _, intent := range []Intent{Yellow, DisengageLimiter} {
		k := newTalk(t)
		if intent == Yellow {
			k.s.State.Flags = domain.Reliable([]domain.Flag{yellow(session)})
		} else {
			k.s.State.Cars[0].CurrentSector = domain.Reliable(uint8(0))
			k.s.State.Player.PitLimiterActive = domain.Reliable(true)
		}
		k.run(time.Second)
		k.car(true)
		k.run(20 * time.Second)
		if !slices.Equal(noStill(k.voice.intents), []Intent{intent, CarLeft}) {
			t.Fatal("con el coche al lado", k.voice.intents)
		}
		k.car(false)
		k.run(10 * time.Second)
		if !slices.Equal(slices.DeleteFunc(noStill(k.voice.intents), Intent.clears), []Intent{intent, CarLeft, intent}) {
			t.Fatal("al despejarse", k.voice.intents)
		}
	}
}

// long es una voz de 4 s por aviso, para poder cortar antes o después de la mitad.
type long struct{ *takes }

func (v long) clip(Locale, Intent, uint8) (time.Duration, error) { return 4 * time.Second, nil }
func (v long) play(l Locale, i Intent, variant, volume, noise uint8, now time.Duration) (bool, error) {
	played, err := v.takes.play(l, i, variant, volume, noise, now)
	v.takes.until = now + 4*time.Second
	return played, err
}

// talk es la radio con esa voz y una foto en marcha, sin nadie al lado.
type talk struct {
	t     *testing.T
	r     *Radio
	voice *takes
	s     *domain.Snapshot
	at    time.Duration
	out   bytes.Buffer
}

func newTalk(t *testing.T) *talk {
	r, voice := voiced(t, LocaleEs)
	r.voice = long{voice}
	s := moving()
	s.State.Cars[1].Pose = domain.Reliable(domain.Pose{YM: 100})
	return &talk{t: t, r: r, voice: voice, s: s}
}

func (k *talk) run(d time.Duration) {
	k.t.Helper()
	for end := k.at + d; k.at < end; {
		k.at += 100 * ms
		k.s.Sequence++
		ingest(k.t, k.r, k.s, Applied{}, k.at, &k.out)
	}
}

func (k *talk) fuel() {
	k.s.State.Player.Fuel = domain.Fuel{LevelL: domain.Reliable(1.0)}
}

func (k *talk) car(beside bool) {
	y := 100.0
	if beside {
		y = 3
	}
	k.s.State.Cars[1].Pose = domain.Reliable(domain.Pose{YM: y})
}

func TestSafetyCutsFuelWhichComesBackLater(t *testing.T) {
	k := newTalk(t)
	k.fuel()
	k.run(time.Second)
	k.s.State.Flags = domain.Reliable([]domain.Flag{yellow(session)})
	k.run(100 * ms)
	if !slices.Equal(k.voice.intents, []Intent{FuelOne, Yellow}) {
		t.Fatal("la bandera no espera a la gasolina", k.voice.intents)
	}
	k.run(5 * time.Second)
	if !slices.Equal(k.voice.intents, []Intent{FuelOne, Yellow, FuelOne}) || k.voice.variants[0] != k.voice.variants[2] {
		t.Fatal("la gasolina cortada vuelve", k.voice.intents, k.voice.variants)
	}
}

// El limitador también corta lo que no es seguridad, aquí una salida de boxes.
func TestTheLimiterCutsAPitMessage(t *testing.T) {
	k := newTalk(t)
	k.s.State.Cars[0].CurrentSector = domain.Reliable(uint8(0))
	k.s.Sequence++
	exit := flows.PitEvent{Cursor: flows.Cursor{Epoch: 1, Index: 1}, Sequence: k.s.Sequence, Car: 1}
	ingest(t, k.r, k.s, Applied{Event: &exit}, 0, &k.out)
	k.s.State.Player.PitLimiterActive = domain.Reliable(true)
	k.run(100 * ms)
	k.run(5 * time.Second)
	if !slices.Equal(k.voice.intents, []Intent{PitExit, DisengageLimiter, PitExit}) {
		t.Fatal(k.voice.intents)
	}
}

func TestALimiterCutByACarIsRepeated(t *testing.T) {
	k := newTalk(t)
	k.s.State.Cars[0].CurrentSector = domain.Reliable(uint8(0))
	k.s.State.Player.PitLimiterActive = domain.Reliable(true)
	k.run(time.Second)
	k.car(true)
	k.run(200 * ms)
	k.car(false)
	k.run(6 * time.Second)
	if !slices.Equal(k.voice.intents, []Intent{DisengageLimiter, CarLeft, DisengageLimiter}) {
		t.Fatal(k.voice.intents)
	}
}

func TestAFlagCutBeforeItIsUnderstoodIsRepeated(t *testing.T) {
	for _, c := range []struct {
		after time.Duration
		want  []Intent
	}{
		{time.Second, []Intent{Yellow, CarLeft, Yellow}},
		{2500 * ms, []Intent{Yellow, CarLeft, ClearLeft}}, // más de la mitad de 4 s
	} {
		k := newTalk(t)
		k.s.State.Flags = domain.Reliable([]domain.Flag{yellow(session)})
		k.run(c.after)
		k.car(true)
		k.run(200 * ms)
		k.car(false)
		k.run(6 * time.Second)
		if !slices.Equal(k.voice.intents, c.want) {
			t.Error(c.after, k.voice.intents)
		}
	}
}

func TestFlagAndLimiterDoNotCutEachOther(t *testing.T) {
	k := newTalk(t)
	k.s.State.Flags = domain.Reliable([]domain.Flag{yellow(session)})
	k.run(time.Second)
	k.s.State.Cars[0].InPits = domain.Reliable(true)
	k.s.State.Player.PitLimiterActive = domain.Reliable(false)
	k.run(100 * ms)
	if !slices.Equal(k.voice.intents, []Intent{Yellow}) {
		t.Fatal(k.voice.intents)
	}
}

// broken tiene una variante rota: falla al medirla y al tocarla.
type broken struct {
	*takes
	which uint8
}

func (v broken) clip(l Locale, i Intent, variant uint8) (time.Duration, error) {
	if variant == v.which {
		return 0, errBadWav
	}
	return v.takes.clip(l, i, variant)
}

func (v broken) play(l Locale, i Intent, variant, volume, noise uint8, now time.Duration) (bool, error) {
	if variant == v.which {
		return false, errBadWav
	}
	return v.takes.play(l, i, variant, volume, noise, now)
}

func TestABrokenClipIsSkippedAndReportedOnce(t *testing.T) {
	for _, intent := range []Intent{Blue, FuelOne} {
		r, voice := voiced(t, LocaleEs)
		deck := newDecks(1)
		bad, _ := deck.peek(intent, 0)
		r.voice = broken{voice, bad}
		s, out := photo(), &bytes.Buffer{}
		reported := 0
		for i := range 12 {
			if intent == Blue {
				s.State.Flags = domain.Reliable([]domain.Flag{blue(session)})
			} else {
				s.State.Player.Fuel = domain.Fuel{LevelL: domain.Reliable(1.0)}
			}
			s.Sequence++
			ingest(t, r, s, Applied{}, time.Duration(i)*5*time.Second, out)
			said := spoken(lines(t, out))
			if len(said) != 1 || said[0]["voice"] != "started" || said[0]["text"] != intent.variantText(LocaleEs, voice.variants[len(voice.variants)-1]) {
				t.Fatal(intent.Key(), i, said)
			}
			if r.VoiceError() != "" {
				reported++
			}
			s.State.Flags, s.State.Player.Fuel = domain.Quality[[]domain.Flag]{}, domain.Fuel{LevelL: domain.Reliable(50.0)}
			s.Sequence++
			ingest(t, r, s, Applied{}, time.Duration(i)*5*time.Second+3*time.Second, out)
			check(t, r.Tick(time.Duration(i)*5*time.Second+4*time.Second, out))
			out.Reset()
		}
		if reported != 1 || slices.Contains(voice.variants, bad) {
			t.Error(intent.Key(), reported, voice.variants, bad)
		}
	}
}

// Un freno que descansa pisado no deja la radio muda.
func TestARestingFootDoesNotSilenceTheRadio(t *testing.T) {
	for _, pit := range []bool{false, true} {
		r := radio(t, LocaleEs, "")
		s, out := moving(), &bytes.Buffer{}
		s.State.Cars[1].Pose = domain.Reliable(domain.Pose{YM: 100})
		s.State.Player.Telemetry.Brake = domain.Reliable(0.15)
		intent := "fuel.low_1l"
		if pit {
			intent = "pitstops.exit"
		} else {
			s.State.Player.Fuel = domain.Fuel{LevelL: domain.Reliable(1.0)}
		}
		var said []map[string]any
		at := time.Duration(0)
		for at < 12*time.Second && len(said) == 0 {
			s.Sequence++
			applied := Applied{}
			if pit && at == 0 {
				applied.Event = &flows.PitEvent{Cursor: flows.Cursor{Epoch: 1, Index: 1}, Sequence: s.Sequence, Car: 1}
			}
			ingest(t, r, s, applied, at, out)
			said = spoken(lines(t, out))
			at += 100 * ms
		}
		if !one(said, intent) || at < stuckBrake {
			t.Error(intent, at, said)
		}
	}
}

func TestATimedRaceAtZeroIsStillItsLastLap(t *testing.T) {
	s := photo()
	race(s, 9, 9)
	var clock finalClock
	floor := func(left float64) uint8 {
		s.State.Session.RemainingS = domain.Reliable(left)
		got, _ := momentFloor(s, false, clock.see(s))
		return got
	}
	// Un 0 que nunca bajó es un dato que falta.
	if got := floor(0); got != classCompany {
		t.Error("sin reloj", got)
	}
	if floor(60) != classMedium || floor(0) != classMedium {
		t.Error("última vuelta con el reloj a 0")
	}
	s.State.Session.ID++
	if got := floor(0); got != classCompany {
		t.Error("otra sesión", got)
	}
}

// counting cuenta las lecturas de clips para medirlos.
type counting struct {
	*takes
	read *int
}

func (v counting) clip(l Locale, i Intent, variant uint8) (time.Duration, error) {
	*v.read++
	return v.takes.clip(l, i, variant)
}

func TestSafetyReadsOnlyTheClipThatSounds(t *testing.T) {
	for intent, want := range map[Intent]int{Blue: 1, CarLeft: 0} {
		r, voice := voiced(t, LocaleEs)
		read := 0
		r.voice = counting{voice, &read}
		s := moving()
		if intent == Blue {
			s.State.Cars[1].Pose = domain.Reliable(domain.Pose{YM: 100})
			s.State.Flags = domain.Reliable([]domain.Flag{blue(session)})
		}
		var out bytes.Buffer
		ingest(t, r, s, Applied{}, 0, &out)
		if !slices.Equal(voice.intents, []Intent{intent}) || read != want {
			t.Error(intent.Key(), voice.intents, read)
		}
	}
}

func TestThreeWideWaitsHalfASecondToBecomeOne(t *testing.T) {
	r, voice := voiced(t, LocaleEs)
	s, out := moving(), &bytes.Buffer{}
	third := s.State.Cars[1]
	third.ID, third.Pose = 3, domain.Reliable(domain.Pose{YM: -3})
	s.State.Cars = append(s.State.Cars, third)
	at := time.Duration(0)
	step := func(d time.Duration) {
		s.Sequence++
		at += d
		ingest(t, r, s, Applied{}, at, out)
	}
	step(0)
	s.State.Cars = s.State.Cars[:2] // se va el de la derecha
	step(100 * ms)
	for at < spotterClear-100*ms {
		step(100 * ms)
	}
	if !slices.Equal(voice.intents, []Intent{ThreeWide}) || r.families.side != ThreeWide {
		t.Fatal("antes de 500 ms", voice.intents)
	}
	for at < 4*time.Second {
		step(100 * ms)
	}
	if !slices.Equal(voice.intents, []Intent{ThreeWide, CarLeft}) {
		t.Fatal(voice.intents)
	}
}

// La vida de un aviso cuenta desde que suena: dicho al borde de caducar, se
// sigue viendo lo que dura entera.
func TestAMessageLivesFromWhenItSounds(t *testing.T) {
	r, _ := voiced(t, LocaleEs)
	l := learned(t, r, 520)
	l.lowFuel()
	asked := l.at
	for len(r.history) == 0 && l.at < asked+30*time.Second {
		l.still()
	}
	if r.presentation == nil || r.presentation.ExpiresAt != l.at+FuelOne.TTL() {
		t.Fatal(l.at, r.presentation)
	}
}

// Núcleo reiniciado con grabación: época nueva sin huecos. Un paso por boxes
// anterior a la primera foto que ve la radio no se sabe de cuándo es: se calla.
func TestAPitFactFromBeforeTheFirstPhotoOfAnEpochIsSilent(t *testing.T) {
	r := radio(t, LocaleEs, "")
	s, out := photo(), &bytes.Buffer{}
	ingest(t, r, s, Applied{}, 0, out)
	next := *s
	next.Epoch, next.Sequence = 2, 3000
	next.Origin.ReceivedAt = 50 * time.Second
	next.State.Cars = []domain.Car{{ID: 7, InPits: domain.Reliable(true)}}
	old := flows.PitEvent{Cursor: flows.Cursor{Epoch: 2, Index: 1}, Sequence: 2, Car: 7, InPits: true}
	ingest(t, r, &next, Applied{Event: &old}, time.Second, out)
	if said := spoken(lines(t, out)); len(said) != 0 {
		t.Fatal(said)
	}
}
