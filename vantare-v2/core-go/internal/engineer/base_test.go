package engineer

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/flows"
	"vantare/core/internal/ipc"
)

// takes anota las variantes que se piden sonar; gone no tienen clip.
type takes struct {
	fakeVoice
	variants []uint8
	intents  []Intent
	gone     map[uint8]bool
}

func (v *takes) clip(l Locale, i Intent, variant uint8) (time.Duration, error) {
	if v.gone[variant] {
		return 0, clipError{"NotFound", "ausente"}
	}
	return 2 * time.Second, nil
}

func (v *takes) play(l Locale, i Intent, variant, volume, noise uint8, now time.Duration) (bool, error) {
	if v.gone[variant] {
		return false, clipError{"NotFound", "ausente"}
	}
	v.variants, v.intents = append(v.variants, variant), append(v.intents, i)
	return v.fakeVoice.play(l, i, variant, volume, noise, now)
}

func voiced(t *testing.T, locale Locale) (*Radio, *takes) {
	t.Helper()
	r := radio(t, locale, "fixture")
	voice := &takes{gone: map[uint8]bool{}}
	r.voice = voice
	r.Seed(1)
	return r, voice
}

// flag enseña y retira la azul: cada vez es un aviso nuevo.
func flag(t *testing.T, r *Radio, s *domain.Snapshot, at *time.Duration, out *bytes.Buffer) []map[string]any {
	t.Helper()
	var all []map[string]any
	for _, flags := range [][]domain.Flag{{blue(session)}, {}} {
		s.Sequence++
		*at += 5 * time.Second // lo que suena acaba: ya no se corta al retirarla
		s.State.Flags = domain.Reliable(flags)
		ingest(t, r, s, Applied{}, *at, out)
		all = append(all, spoken(lines(t, out))...)
	}
	return all
}

func TestVariantsAreExhaustedBeforeRepeating(t *testing.T) {
	draw := func(seed uint64) (all []uint8) {
		d := newDecks(seed)
		for range 500 {
			v, ok := d.peek(Blue, 0)
			if again, _ := d.peek(Blue, 0); !ok || again != v {
				t.Fatal("mirar no gasta", v, again)
			}
			d.spend(Blue, v)
			all = append(all, v)
		}
		return
	}
	got := draw(7)
	for i := 0; i < len(got); i += Variants {
		batch := slices.Clone(got[i : i+Variants])
		slices.Sort(batch)
		if !slices.Equal(batch, []uint8{1, 2, 3, 4, 5}) {
			t.Fatal("tanda", i, got[i:i+Variants])
		}
		if i > 0 && got[i] == got[i-1] {
			t.Fatal("la última abre la siguiente", i)
		}
	}
	if !slices.Equal(got, draw(7)) || slices.Equal(got, draw(8)) {
		t.Fatal("la semilla manda")
	}
	// Cinco grabaciones con texto; si hay más de uno, no suena dos veces seguidas.
	for _, intent := range Intents {
		seen := map[string]bool{}
		for _, text := range intents[intent].es {
			seen[text] = true
		}
		if seen[""] {
			t.Error(intent.Key(), "variante sin texto")
		}
		d, last := newDecks(7), ""
		for range 200 {
			v, _ := d.peek(intent, 0)
			d.spend(intent, v)
			text := intent.variantText(LocaleEs, v)
			if len(seen) > 1 && text == last {
				t.Fatal(intent.Key(), "repite", text)
			}
			last = text
		}
	}
}

func TestTheTextIsTheVariantThatSounds(t *testing.T) {
	r, voice := voiced(t, LocaleEs)
	s, at, out := photo(), time.Duration(0), &bytes.Buffer{}
	for i := range 10 {
		said := flag(t, r, s, &at, out)
		if len(said) != 1 || len(voice.variants) != i+1 || said[0]["text"] != intents[Blue].es[voice.variants[i]-1] ||
			r.LastMessage().Text != said[0]["text"] {
			t.Fatal(i, said, voice.variants)
		}
	}
	first := slices.Clone(voice.variants[:Variants])
	slices.Sort(first)
	if !slices.Equal(first, []uint8{1, 2, 3, 4, 5}) {
		t.Fatal(voice.variants)
	}
}

func TestAMissingClipLeavesTheDeck(t *testing.T) {
	r, voice := voiced(t, LocaleEs)
	voice.gone[3] = true
	s, at, out := photo(), time.Duration(0), &bytes.Buffer{}
	for range 12 {
		if said := flag(t, r, s, &at, out); len(said) != 1 || said[0]["voice"] != "started" {
			t.Fatal(said)
		}
	}
	if len(voice.variants) != 12 || slices.Contains(voice.variants, 3) {
		t.Fatal(voice.variants)
	}
	for v := range uint8(Variants) {
		voice.gone[v+1] = true
	}
	said := flag(t, r, s, &at, out)
	if len(said) != 1 || said[0]["voice"] != "missing" || !slices.Contains(intents[Blue].es[:], said[0]["text"].(string)) {
		t.Fatal("sin clips, escrito", said)
	}
}

// El que ya tenía variante elegida y se retira antes de sonar no la gasta.
func TestOnlyWhatSoundsSpendsAVariant(t *testing.T) {
	r, voice := voiced(t, LocaleEs)
	l := learned(t, r, 400)
	want := newDecks(1)
	first, _ := want.peek(FuelOne, 0)
	if said := l.lowFuel(); len(said) != 0 { // espera recta, ya con su variante
		t.Fatal(said)
	}
	l.s.State.Player.Fuel.LevelL = domain.Reliable(20.0) // repostado: se retira
	l.still()
	l.s.State.Player.Fuel.LevelL = domain.Reliable(1.0)
	if said := l.to(700); !one(said, "fuel.low_1l") || !slices.Equal(voice.variants, []uint8{first}) {
		t.Fatal(said, voice.variants, first)
	}
}

func TestOtherLanguagesAreTextWithoutVoice(t *testing.T) {
	r, voice := voiced(t, LocaleEn)
	s, at, out := photo(), time.Duration(0), &bytes.Buffer{}
	said := flag(t, r, s, &at, out)
	if len(said) != 1 || said[0]["text"] != "Blue flag" || said[0]["voice"] != "unavailable" || len(voice.variants) != 0 || r.VoiceError() != "" {
		t.Fatal(said, r.VoiceError())
	}
}

func TestClipFolderIsNotKokoro(t *testing.T) {
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", "raiz")
	if got := DefaultCacheRoot(); got != filepath.Join("raiz", "Vantare", "Ingeniero", "voz") {
		t.Fatal(got)
	}
	root := t.TempDir()
	check(t, os.Mkdir(filepath.Join(root, "es"), 0o700))
	for _, intent := range Intents {
		for variant := uint8(1); variant <= Variants; variant++ {
			name, _ := clipName(LocaleEs, intent, variant)
			check(t, os.WriteFile(filepath.Join(root, legacyClipName(name)), wavBytes(320), 0o600))
		}
	}
	packs := NewPacks(root)
	packs.Scan()
	if !packs.Complete["es"] || packs.Complete["en"] {
		t.Fatal(packs.Complete)
	}
	check(t, os.Remove(filepath.Join(root, "es", "flags.blue-4.wav")))
	packs.Scan()
	if packs.Complete["es"] {
		t.Fatal("falta una variante")
	}
}

func TestLapsIsGoneButStillRead(t *testing.T) {
	old := `{"version":2,"enabled":true,"locale":"es","families":{"fuel":true,"flags":true,"pitstops":true,"laps":true},` +
		`"spotter":true,"strategy":true,"volume":0,"mute_key":"","restart":0}`
	var settings ipc.EngineerSettings2
	check(t, json.Unmarshal([]byte(old), &settings))
	check(t, settings.Validate())
	if !settings.Families.Laps || settings.Chatter != "" {
		t.Fatal(settings)
	}
	data, err := json.Marshal(settings)
	check(t, err)
	if bytes.Contains(data, []byte("chatter")) {
		t.Fatal("un archivo sin nivel queda como estaba", string(data))
	}
	r := radio(t, LocaleEs, "")
	_, err = r.Configure(settings)
	check(t, err)
	s := photo()
	s.State.Cars[0].Laps = domain.Reliable(uint32(1))
	var out bytes.Buffer
	ingest(t, r, s, Applied{Fact: &flows.Fact{Cursor: flows.Cursor{Epoch: 1, Index: 1}, Sequence: s.Sequence,
		Kind: flows.FactKind{Tag: flows.FactLapCompleted, Car: 7, Completed: 1}}}, 0, &out)
	if said := spoken(lines(t, &out)); len(said) != 0 {
		t.Fatal(said)
	}
	for _, intent := range Intents {
		if intent.Key() == "laps.completed" {
			t.Fatal("sigue en el catálogo")
		}
	}
	for chatter, valid := range map[string]bool{"low": true, "normal": true, "high": true, "todo": false} {
		settings.Chatter = chatter
		if (settings.Validate() == nil) != valid {
			t.Error(chatter)
		}
	}
}

// El circuito de prueba mide 1000 m y se frena entre 500 y 600, y entre 20 y 60.
const trackM = 1000.0

type lapping struct {
	t     *testing.T
	r     *Radio
	s     *domain.Snapshot
	at    time.Duration
	d     float64
	out   bytes.Buffer
	zones [][2]float64
	// pedal es cuánto de cada zona se va con el freno; el resto, sin gas.
	pedal float64
}

func newLapping(t *testing.T, r *Radio) *lapping {
	s := photo()
	s.State.Session.TrackLengthM = domain.Reliable(trackM)
	s.State.Player.Telemetry.SpeedMps = domain.Reliable(40.0)
	return &lapping{t: t, r: r, s: s, d: 900, pedal: 1, zones: [][2]float64{{20, 60}, {500, 600}}}
}

// to lleva el coche hasta d de 20 en 20 m, pasando por meta si hace falta.
func (l *lapping) to(d float64) []map[string]any {
	l.t.Helper()
	var said []map[string]any
	for l.d != d {
		step := d - l.d
		if step < 0 {
			step += trackM
		}
		l.d += min(step, 20)
		if l.d >= trackM {
			l.d -= trackM
		}
		said = append(said, l.still()...)
	}
	return said
}

// still publica una foto donde está el coche.
func (l *lapping) still() []map[string]any {
	l.t.Helper()
	brake, throttle := 0.0, 1.0
	for _, z := range l.zones {
		if l.d >= z[0] && l.d < z[1] {
			brake, throttle = 0.8, 0
			if l.d >= z[0]+l.pedal*(z[1]-z[0]) {
				brake, throttle = 0, 0.5
			}
		}
	}
	l.s.Sequence++
	l.at += 100 * ms
	l.s.State.Cars[0].LapDistanceM = domain.Reliable(l.d)
	l.s.State.Player.Telemetry.Brake = domain.Reliable(brake)
	l.s.State.Player.Telemetry.Throttle = domain.Reliable(throttle)
	ingest(l.t, l.r, l.s, Applied{}, l.at, &l.out)
	return spoken(lines(l.t, &l.out))
}

// learned da una vuelta entera y deja el coche en d.
func learned(t *testing.T, r *Radio, d float64) *lapping {
	t.Helper()
	l := newLapping(t, r)
	l.to(0)
	l.to(980)
	l.to(d)
	return l
}

func (l *lapping) lowFuel() []map[string]any {
	l.s.State.Player.Fuel.LevelL = domain.Reliable(1.0)
	return l.still()
}

func one(said []map[string]any, intent string) bool {
	return len(said) == 1 && said[0]["intent"] == intent
}

func TestASentenceOnlyStartsIfItFitsBeforeBraking(t *testing.T) {
	r, _ := voiced(t, LocaleEs)
	l := learned(t, r, 400) // 100 m para frenar: 2 s a 40 m/s no caben
	if said := l.lowFuel(); len(said) != 0 {
		t.Fatal("antes de la frenada", said)
	}
	if said := l.to(600); len(said) != 0 {
		t.Fatal("frenando", said)
	}
	if said := l.to(660); !one(said, "fuel.low_1l") {
		t.Fatal("en recta", said)
	}
}

func TestBrakingZonesWrapAtTheLine(t *testing.T) {
	r, _ := voiced(t, LocaleEs)
	l := learned(t, r, 940) // la frenada de 20 m está a 80 m, al otro lado de meta
	if said := l.lowFuel(); len(said) != 0 {
		t.Fatal("la siguiente frenada está pasada la meta", said)
	}
	if said := l.to(120); !one(said, "fuel.low_1l") || l.d != 120 {
		t.Fatal(said)
	}
}

func TestSafetyNeverWaitsForTheStraight(t *testing.T) {
	r, voice := voiced(t, LocaleEs)
	l := learned(t, r, 520)
	l.s.State.Flags = domain.Reliable([]domain.Flag{yellow(session)})
	if said := l.still(); !one(said, "flags.yellow") || len(voice.variants) != 1 {
		t.Fatal(said)
	}
}

// Sin hueco, a los 7 s sale en curva, pero nunca con el freno pisado.
func TestAfterTheWaitItSpeaksInTheCornerButNeverBraking(t *testing.T) {
	for _, pit := range []bool{false, true} {
		r, voice := voiced(t, LocaleEs)
		l := newLapping(t, r)
		l.pedal = 0.5 // frena de 500 a 550 y sigue en curva hasta 600
		l.to(0)
		l.to(980)
		l.to(520)
		intent := "fuel.low_1l"
		if pit {
			intent = "pitstops.exit"
			event := flows.PitEvent{Cursor: flows.Cursor{Epoch: 1, Index: 1}, Sequence: l.s.Sequence, Car: 7}
			ingest(t, r, l.s, Applied{Event: &event}, l.at+ms, &l.out)
			lines(t, &l.out)
		} else if said := l.lowFuel(); len(said) != 0 {
			t.Fatal(said)
		}
		asked := l.at
		// En la curva sin freno aún no cabe; al cumplirse el plazo va frenando.
		l.to(560)
		for l.at < asked+straightWait-2*time.Second {
			if said := l.still(); len(said) != 0 {
				t.Fatal("antes del plazo", said)
			}
		}
		l.pedal = 1
		for l.at < asked+straightWait+2*time.Second {
			if said := l.still(); len(said) != 0 {
				t.Fatal("frenando", said)
			}
		}
		l.pedal = 0.5
		if said := l.still(); !one(said, intent) || len(voice.variants) != 1 {
			t.Fatal(intent, "al soltar el freno", said)
		}
	}
}

func TestNeverStartsBrakingEvenWithoutAMapOrVoice(t *testing.T) {
	r := radio(t, LocaleEs, "")
	l := newLapping(t, r)
	l.d = 520
	if said := l.lowFuel(); len(said) != 0 {
		t.Fatal(said)
	}
	if said := l.to(620); !one(said, "fuel.low_1l") {
		t.Fatal(said)
	}
}

// short solo deja corta una variante.
type short struct {
	*takes
	which uint8
}

func (v short) clip(_ Locale, _ Intent, variant uint8) (time.Duration, error) {
	if variant == v.which {
		return time.Second, nil
	}
	return 4 * time.Second, nil
}

func TestAShorterVariantThatFitsBeatsWaiting(t *testing.T) {
	r, voice := voiced(t, LocaleEs)
	l := learned(t, r, 400) // 100 m: a 40 m/s solo cabe la de 1 s
	deck := newDecks(1)
	first, _ := deck.peek(FuelOne, 0)
	other := first%Variants + 1
	r.voice = short{voice, other}
	if said := l.lowFuel(); !one(said, "fuel.low_1l") || !slices.Equal(voice.variants, []uint8{other}) {
		t.Fatal(said, voice.variants, other)
	}
	// Las demás siguen en la tanda: ninguna se repite antes que las otras.
	got := []uint8{other}
	for range Variants - 1 {
		v, _ := r.decks.peek(FuelOne, 0)
		r.decks.spend(FuelOne, v)
		got = append(got, v)
	}
	slices.Sort(got)
	if !slices.Equal(got, []uint8{1, 2, 3, 4, 5}) {
		t.Fatal(got)
	}
}

// Sin mapa, sin longitud o con la vuelta anulada, habla normal.
func TestWithoutAMapItSpeaksAtOnce(t *testing.T) {
	for name, change := range map[string]func(*lapping){
		"sin vuelta entera": func(*lapping) {},
		"sin longitud":      func(l *lapping) { l.s.State.Session.TrackLengthM = domain.Quality[float64]{} },
		"vuelta anulada":    func(l *lapping) { l.s.State.Player.LapInvalid = domain.Reliable(true) },
	} {
		r, _ := voiced(t, LocaleEs)
		l := newLapping(t, r)
		change(l)
		if name != "sin vuelta entera" {
			l.to(0)
			l.to(980)
		}
		l.to(400)
		if said := l.lowFuel(); !one(said, "fuel.low_1l") {
			t.Error(name, said)
		}
	}
}

func TestAWaitingMessageReservesNothing(t *testing.T) {
	cost := func(waiting bool) float64 {
		r, _ := voiced(t, LocaleEs)
		l := learned(t, r, 520)
		if waiting {
			l.lowFuel()
		}
		applied := &Applied{}
		return testing.AllocsPerRun(100, func() {
			l.s.Sequence++
			check(t, r.Ingest(l.s, applied, l.at, &l.out))
			if l.out.Len() != 0 {
				t.Fatal(l.out.String())
			}
		})
	}
	if idle, held := cost(false), cost(true); held > idle {
		t.Fatal(idle, held)
	}
}

// race pone al jugador tercero, en mitad de carrera, con uno delante y otro
// detrás a esos segundos.
func race(s *domain.Snapshot, ahead, behind float64) {
	s.State.Session.Kind = domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace})
	gap := func(v float64) domain.Quality[domain.Gap] { return domain.Reliable(domain.GapTime(v)) }
	me := &s.State.Cars[0]
	me.Laps, me.Position, me.GapAhead = domain.Reliable(uint32(5)), domain.Reliable(uint32(3)), gap(ahead)
	s.State.Cars = append(s.State.Cars[:1],
		domain.Car{ID: 8, Position: domain.Reliable(uint32(2)), InPits: domain.Reliable(false)},
		domain.Car{ID: 9, Position: domain.Reliable(uint32(4)), GapAhead: gap(behind), InPits: domain.Reliable(false)})
}

func TestMomentFloor(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*domain.Snapshot)
		want   uint8
	}{
		"libre":            {func(s *domain.Snapshot) {}, classCompany},
		"delante a 0,8":    {func(s *domain.Snapshot) { race(s, 0.8, 9) }, classImportant},
		"detrás a 0,8":     {func(s *domain.Snapshot) { race(s, 9, 0.8) }, classImportant},
		"a 1,5":            {func(s *domain.Snapshot) { race(s, 9, 1.5) }, classMedium},
		"líder, sin nadie": {func(s *domain.Snapshot) { race(s, 0, 9); s.State.Cars[0].Position = domain.Reliable(uint32(1)) }, classCompany},
		"en vueltas":       {func(s *domain.Snapshot) { s.State.Cars[0].GapAhead = domain.Reliable(domain.GapLaps(1)) }, classCompany},
		"primera vuelta":   {func(s *domain.Snapshot) { s.State.Cars[0].Laps = domain.Reliable(uint32(0)) }, classMedium},
		"dos vueltas":      {func(s *domain.Snapshot) { s.State.Session.LapsRemaining = domain.Reliable(uint32(2)) }, classMedium},
		"dos minutos":      {func(s *domain.Snapshot) { s.State.Session.RemainingS = domain.Reliable(119.0) }, classMedium},
		"práctica": {func(s *domain.Snapshot) {
			race(s, 0.5, 0.5)
			s.State.Session.Kind = domain.Reliable(domain.SessionKind{Tag: domain.SessionKindPractice})
		}, classCompany},
	} {
		s := photo()
		race(s, 9, 9)
		c.change(s)
		if got, _ := momentFloor(s, false, false); got != c.want {
			t.Error(name, got)
		}
	}
	s := photo()
	s.State.Session.Kind = domain.Reliable(domain.SessionKind{Tag: domain.SessionKindQualifying})
	floor := func(flying bool) uint8 { got, _ := momentFloor(s, flying, false); return got }
	if floor(false) != classCompany || floor(true) != classMedium {
		t.Error("vuelta lanzada")
	}
	s.State.Player.LapInvalid = domain.Reliable(true)
	if floor(true) != classCompany {
		t.Error("lanzada anulada")
	}
}

// Qué deja pasar cada nivel y cada momento, de los doce avisos.
func TestLevelsAndFightsFilterWhenSpeaking(t *testing.T) {
	everything := []Intent{PitEntry, PitExit, FuelOne, FuelTwo, FuelHalf, Yellow, Blue, CarLeft, CarRight, ThreeWide, EngageLimiter, DisengageLimiter}
	noCompany := everything[2:]
	important := slices.DeleteFunc(slices.Clone(noCompany), func(i Intent) bool { return i == FuelHalf })
	for name, c := range map[string]struct {
		chatter string
		ahead   float64
		want    []Intent
	}{
		"Normal": {"", 9, everything}, "Mucho": {"high", 9, everything}, "Poco": {"low", 9, important},
		"a 1,5 s": {"", 1.5, noCompany}, "a 0,8 s": {"", 0.8, important},
	} {
		r := radio(t, LocaleEs, "")
		configure(t, r, func(s *ipc.EngineerSettings2) { s.Chatter = c.chatter })
		s := photo()
		race(s, c.ahead, 9)
		var out bytes.Buffer
		ingest(t, r, s, Applied{}, 0, &out)
		var got []Intent
		for _, intent := range Intents {
			if r.allows(&Message{Intent: intent, ExpiresAt: time.Hour}, 0) {
				got = append(got, intent)
			}
		}
		if !slices.Equal(got, c.want) {
			t.Error(name, got)
		}
	}
}

// Lo encolado con pista libre no suena en plena pelea; al abrirse el hueco se
// dice si sigue siendo verdad, y solo entonces cuenta como dicho.
func TestAFightHoldsWhatIsNotImportant(t *testing.T) {
	r, voice := voiced(t, LocaleEs)
	s, out := photo(), &bytes.Buffer{}
	race(s, 0.7, 9)
	s.State.Player.Fuel = domain.Fuel{LevelL: domain.Reliable(20.0), CapacityL: domain.Reliable(40.0)}
	for i := range 3 {
		// La primera foto, por encima de la mitad: el aviso es el cruce.
		s.State.Player.Fuel.LevelL = domain.Reliable(20.0)
		if i == 0 {
			s.State.Player.Fuel.LevelL = domain.Reliable(21.0)
		}
		s.Sequence++
		ingest(t, r, s, Applied{}, time.Duration(i)*ms, out)
	}
	if len(voice.intents) != 0 || r.families.fuel != IntentNone || r.Status(0, nil).Delivery.Pending != 1 {
		t.Fatal(voice.intents, r.Status(0, nil).Delivery)
	}
	race(s, 3, 9)
	s.Sequence++
	ingest(t, r, s, Applied{}, 3*ms, out)
	if !slices.Equal(voice.intents, []Intent{FuelHalf}) {
		t.Fatal(voice.intents)
	}
}

// El Ingeniero lee la tubería de eventos, que lleva todas las señales: pedales y
// distancia llegan sin que ningún widget las pida.
func TestEventFramesCarryTheDrivingSignals(t *testing.T) {
	s := photo()
	s.State.Session.TrackLengthM = domain.Reliable(trackM)
	s.State.Cars[0].LapDistanceM = domain.Reliable(123.0)
	s.State.Player.Telemetry.Brake = domain.Reliable(0.5)
	s.State.Player.Telemetry.Throttle = domain.Reliable(0.25)
	s.State.Player.LapInvalid = domain.Reliable(true)
	var buffer bytes.Buffer
	check(t, flows.WriteFrame(&buffer, &flows.Frame{Snapshot: s, Tail: flows.Cursor{Epoch: 1}}))
	got, err := flows.ReadFrame(&buffer)
	check(t, err)
	state := got.Snapshot.State
	if state.Session.TrackLengthM.Value != trackM || state.Cars[0].LapDistanceM.Value != 123 ||
		state.Player.Telemetry.Brake.Value != 0.5 || state.Player.Telemetry.Throttle.Value != 0.25 || !state.Player.LapInvalid.Value {
		t.Fatal(state.Cars[0], state.Player)
	}
}
