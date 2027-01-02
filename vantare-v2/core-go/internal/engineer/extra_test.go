package engineer

// Los avisos de Extra: «libre», «sigue ahí», las banderas y el coche parado.

import (
	"bytes"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
)

// Sin ningún «libre» falso: coches que se acercan, se pegan casi en línea,
// llegan mucho más deprisa, desaparecen o entran en boxes, con el jugador
// frenando, la foto caducando y sesiones nuevas. «Libre» nunca empieza ni sigue
// sonando con un coche a menos de 5 m por delante o por detrás en el lado que
// da por libre, ni por un coche que se ha perdido de vista estando ahí.
func TestNoFalseClearInHostileTraffic(t *testing.T) {
	total := 0
	for seed := range uint64(20) {
		r, voice := voiced(t, LocaleEs)
		r.voice = sized{voice, 1100 * ms}
		s, out := moving(), &bytes.Buffer{}
		random := rand.New(rand.NewPCG(seed, 3049))
		type rival struct {
			x, v, y float64
			gone    int
		}
		var rivals [3]rival
		for i := range rivals {
			rivals[i] = rival{x: -30 + 60*random.Float64(), y: 3}
		}
		// Quién ha estado en cada lado y aún no se ha vuelto a ver fuera.
		var who [2]map[int]bool
		for side := range who {
			who[side] = map[int]bool{}
		}
		slow, clears, wrong := 0, 0, 0
		var logged uint64
		for step := range 36_000 { // media hora
			at := time.Duration(step) * 50 * ms
			s.Sequence++
			s.State.SourceState = domain.SourceStateLive
			reset := random.IntN(3000) == 0
			if random.IntN(1500) == 0 {
				s.State.SourceState, reset = domain.SourceStateStale, true
			}
			if random.IntN(4000) == 0 {
				s.State.Session.ID, reset = s.State.Session.ID+1, true
			}
			if slow == 0 && random.IntN(1200) == 0 {
				slow = 1 + random.IntN(60)
			}
			speed := 40.0
			if slow > 0 {
				slow, speed = slow-1, 5
			}
			s.State.Player.Telemetry.SpeedMps = domain.Reliable(speed)
			s.State.Cars = s.State.Cars[:1]
			s.State.Cars[0].VelocityMps = domain.Reliable([2]float64{speed, 0})
			var here [2][]int
			var occupied [2]bool
			for i := range rivals {
				c := &rivals[i]
				if random.IntN(40) == 0 {
					c.v = float64(random.IntN(9) - 4)
					if random.IntN(20) == 0 {
						c.v *= 8 // mucho más deprisa
					}
				}
				if random.IntN(200) == 0 {
					c.y = []float64{3, -3, 1.5, -1.5, 0.5}[random.IntN(5)]
				}
				c.x += c.v * 0.05
				if math.Abs(c.x) > 30 {
					c.v, c.x = -c.v, max(-30, min(30, c.x))
				}
				if c.gone == 0 && random.IntN(700) == 0 {
					c.gone = 1 + random.IntN(60)
				}
				if c.gone > 0 {
					c.gone--
					continue
				}
				pits := random.IntN(500) == 0
				s.State.Cars = append(s.State.Cars, domain.Car{ID: domain.CarID(i + 2), Pose: domain.Reliable(domain.Pose{XM: c.x, YM: c.y}),
					VelocityMps: domain.Reliable([2]float64{speed + c.v, 0}), InPits: domain.Reliable(pits)})
				in := [2]bool{c.y > 1, c.y < -1}
				if math.Abs(c.y) <= 1 && math.Abs(c.x) < 4.5 {
					in = [2]bool{true, true}
				}
				for side := range in {
					if in[side] && math.Abs(c.x) < 5 {
						occupied[side] = true
					}
					if in[side] && math.Abs(c.x) < clearAheadM {
						here[side] = append(here[side], i)
					}
				}
			}
			var lost [2]bool
			for side := range who {
				if reset || speed < spotterOffMps {
					who[side] = map[int]bool{}
				}
				for i := range who[side] {
					switch {
					case rivals[i].gone > 0:
						lost[side] = true
					case !slices.Contains(here[side], i):
						delete(who[side], i)
					}
				}
				for _, i := range here[side] {
					who[side][i] = true
				}
			}
			before := len(voice.intents)
			ingest(t, r, s, Applied{Baseline: random.IntN(3000) == 0}, at, out)
			out.Reset()
			started := len(voice.intents) > before && voice.intents[len(voice.intents)-1].clears()
			if started {
				clears++
			}
			sounding := r.activeDelivery != 0 && r.sounding.Intent.clears()
			if !started && !sounding {
				continue
			}
			intent := r.sounding.Intent
			if started {
				intent = voice.intents[len(voice.intents)-1]
			}
			for side, claimed := range sides(intent) {
				if (claimed && occupied[side] || started && lost[side]) && r.deliveryID != logged {
					wrong, logged = wrong+1, r.deliveryID
					t.Log("semilla", seed, "en", at, intent.Key(), "lado", side, occupied, lost)
				}
			}
		}
		total += clears
		if wrong != 0 {
			t.Error("semilla", seed, "«libre» falsos:", wrong)
		}
	}
	if total < 1000 {
		t.Error("el tráfico apenas provoca «libre»:", total)
	}
}

// Diez coches que pasan uno detrás de otro por los dos lados: ningún aviso de
// coche al lado se corta una vez entendido, y no hay ráfagas.
func TestAPackOfTenDoesNotChainCuts(t *testing.T) {
	r, voice := voiced(t, LocaleEs)
	r.voice = sized{voice, 1100 * ms}
	s, out := moving(), &bytes.Buffer{}
	var starts []time.Duration
	var began time.Duration
	for at := time.Duration(0); at < 90*time.Second; at += 50 * ms {
		s.Sequence++
		s.State.Cars = s.State.Cars[:1]
		for i := range 10 {
			// Cada uno adelanta 3 m/s más deprisa y sale 2 s después del anterior.
			x := -20 + 3*(at.Seconds()-float64(i)*2)
			y := 3.0
			if i%3 == 0 {
				y = -3
			}
			s.State.Cars = append(s.State.Cars, domain.Car{ID: domain.CarID(i + 2), Pose: domain.Reliable(domain.Pose{XM: max(-20, min(40, x)), YM: y}),
				VelocityMps: domain.Reliable([2]float64{40, 0}), InPits: domain.Reliable(false)})
		}
		before, delivery, was := len(voice.intents), r.activeDelivery, r.sounding
		ingest(t, r, s, Applied{}, at, out)
		if delivery != 0 && was.Intent.beside() && r.history[slices.IndexFunc(r.history, func(d ipc.Delivery) bool { return d.ID == delivery })].Audio ==
			ipc.AudioOutcomeCancelled && at-began >= spotterGrace {
			t.Error("cortado a media frase", at, was.Intent.Key())
		}
		if len(voice.intents) > before {
			began, starts = at, append(starts, at)
			for side, claimed := range sides(voice.intents[before]) {
				if voice.intents[before].clears() && claimed && r.alongside.busy[side] {
					t.Error("«libre» con un coche", at)
				}
			}
		}
	}
	for i := 6; i < len(starts); i++ {
		if starts[i]-starts[i-6] < 5*time.Second {
			t.Error("más de seis avisos en 5 s", starts[i-6], voice.intents)
			break
		}
	}
	if !slices.ContainsFunc(voice.intents, Intent.clears) {
		t.Error("nunca dice «libre»", voice.intents)
	}
}

// banderas es un coche rodando en una pista de 3 km, con las banderas puestas a
// mano.
type banderas struct {
	t     *testing.T
	r     *Radio
	voice *takes
	s     *domain.Snapshot
	at    time.Duration
}

func newFlagLane(t *testing.T) *banderas {
	r, voice := voiced(t, LocaleEs)
	r.voice = brief{voice}
	s := moving()
	s.State.Cars = s.State.Cars[:1]
	s.State.Cars[0].CurrentSector = domain.Reliable(uint8(0))
	// Banderas como las de ACC: solo se nombra el sector en amarilla.
	s.Origin.Source.Simulator = "acc"
	return &banderas{t: t, r: r, voice: voice, s: s}
}

func sector(n uint8) domain.Flag {
	return yellow(domain.FlagScope{Tag: domain.FlagScopeSector, Sector: n})
}

func (b *banderas) run(d time.Duration, flags ...domain.Flag) {
	b.t.Helper()
	b.s.State.Flags = domain.Reliable(append([]domain.Flag{}, flags...))
	out := &bytes.Buffer{}
	for end := b.at + d; b.at < end; b.at += 50 * ms {
		b.s.Sequence++
		ingest(b.t, b.r, b.s, Applied{}, b.at, out)
	}
}

func (b *banderas) want(intents ...Intent) {
	b.t.Helper()
	if !slices.Equal(b.voice.intents, intents) {
		b.t.Error(b.voice.intents, "quería", intents)
	}
}

func TestBlinkingFlagsAreNotRepeated(t *testing.T) {
	// Sector: un parpadeo de menos de medio segundo no reinicia los 3 s, y uno
	// de un segundo tras decirla ni la repite ni da la verde.
	b := newFlagLane(t)
	b.run(2*time.Second, sector(1))
	b.run(200 * ms)
	b.run(1100*ms, sector(1))
	b.want(YellowSector2)
	for range 10 {
		b.run(time.Second)
		b.run(2*time.Second, sector(1))
	}
	b.want(YellowSector2)
	b.run(10 * time.Second)
	b.want(YellowSector2, Green)
	// Menos de 3 s no es nada.
	b = newFlagLane(t)
	for range 10 {
		b.run(2900*ms, sector(0))
		b.run(time.Second)
	}
	b.want()
	// Roja y negra, una vez.
	red := domain.Flag{Kind: domain.FlagKind{Tag: domain.FlagKindRed}, Scope: session}
	black := domain.Flag{Kind: domain.FlagKind{Tag: domain.FlagKindBlack}, Scope: carScope(1)}
	b = newFlagLane(t)
	b.s.State.Player.Car, b.s.State.Cars[0].ID = 1, 1
	for range 5 {
		b.run(2*time.Second, red, black)
		b.run(time.Second)
	}
	b.want(Red, Black)
}

func TestAPassedSectorIsSilentAndNeverBothYellows(t *testing.T) {
	// ACC manda la general junto a la del sector.
	for name, c := range map[string]struct {
		flags []domain.Flag
		phase uint8
		want  []Intent
	}{
		"el propio":     {[]domain.Flag{yellow(session), sector(1)}, 0, []Intent{YellowSector2}},
		"el anterior":   {[]domain.Flag{yellow(session), sector(0)}, 0, nil},
		"toda la pista": {[]domain.Flag{yellow(session), sector(0)}, domain.PhaseFullCourseYellow, []Intent{Yellow}},
		"sin sector":    {[]domain.Flag{yellow(session)}, 0, []Intent{Yellow}},
	} {
		b := newFlagLane(t)
		b.s.State.Cars[0].CurrentSector = domain.Reliable(uint8(1))
		b.s.State.Session.GamePhase = c.phase
		b.run(10*time.Second, c.flags...)
		if !slices.Equal(b.voice.intents, c.want) {
			t.Error(name, b.voice.intents)
		}
	}
	// Se pasa la amarilla y sigue puesta: no se dice que se acabó.
	b := newFlagLane(t)
	b.run(5*time.Second, sector(1))
	b.s.State.Cars[0].CurrentSector = domain.Reliable(uint8(2))
	b.run(10*time.Second, sector(1))
	b.run(10 * time.Second)
	b.want(YellowSector2)
	// Sin sector fiable, la de siempre y al momento.
	b = newFlagLane(t)
	b.s.State.Cars[0].CurrentSector = domain.Stale(uint8(0))
	b.run(100*ms, yellow(session), sector(0))
	b.want(Yellow)
}

// Sin grabaciones, la voz de hoy sigue igual: la de sector cae en la general que
// ya se decía, y lo nuevo ni suena ni sale escrito. En otro idioma, igual.
func TestWithoutRecordingsNothingNewIsSaidOrFails(t *testing.T) {
	for _, locale := range []Locale{LocaleEs, LocaleEn} {
		r := radio(t, locale, repoVoice)
		voice := &takes{}
		if locale == LocaleEs {
			r.voice = noExtra{sized{voice, time.Second}}
		}
		s := moving()
		s.State.Cars = s.State.Cars[:1]
		s.State.Cars[0].CurrentSector = domain.Reliable(uint8(0))
		b := &banderas{t: t, r: r, voice: voice, s: s}
		b.run(5*time.Second, yellow(session), sector(0))
		b.run(10 * time.Second)
		b.run(time.Second, domain.Flag{Kind: domain.FlagKind{Tag: domain.FlagKindRed}, Scope: session})
		if len(r.history) != 1 || r.history[0].Message.Intent != Yellow.Key() || r.history[0].Audio == ipc.AudioOutcomeMissing || r.VoiceError() != "" {
			t.Error(locale.Code(), r.history, r.VoiceError())
		}
	}
}

// Una voz sin los avisos nuevos está completa; con ellos, solo las cinco tomas.
func TestExtraCallsAreOptionalButWhole(t *testing.T) {
	source := voiceSource(t, 320)
	packed(t, source)
	for v := uint8(1); v <= Variants; v++ {
		name, _ := clipName(LocaleEs, ClearLeft, v)
		check(t, os.WriteFile(filepath.Join(source, name), flacBytes(320), 0o600))
		err := PackVoice(source, t.TempDir())
		if (err == nil) != (v == Variants) {
			t.Error(fmt.Sprint(v, " tomas: ", err))
		}
	}
	for _, intent := range Extra {
		if intent.Key() == "" || intent.TTL() == 0 || intent.Text(LocaleEs) == "" || slices.Contains(Intents, intent) {
			t.Error(intent)
		}
	}
}

// Coche parado delante: solo con la pista aprendida, en tu trazado, en carrera
// lanzada y sin neutralización.
func TestStoppedCarAheadOnlyWhenItIsReal(t *testing.T) {
	const length = 1000.0
	// Una pista redonda de 1 km.
	at := func(d, across float64) domain.Pose {
		a := 2 * math.Pi * d / length
		radius := length/(2*math.Pi) + across
		return domain.Pose{XM: radius * math.Cos(a), YM: radius * math.Sin(a), YawRad: a + math.Pi/2}
	}
	run := func(spoil func(s *domain.Snapshot), offset float64) []Intent {
		r, voice := voiced(t, LocaleEs)
		r.voice = brief{voice}
		s := moving()
		s.State.Session.TrackLengthM = domain.Reliable(length)
		out := &bytes.Buffer{}
		for step := range 1600 {
			now := time.Duration(step) * 50 * ms
			d := float64(step) * 50 * 0.05
			mine := math.Mod(d, length)
			car := &s.State.Cars[0]
			car.LapDistanceM, car.Laps = domain.Reliable(mine), domain.Reliable(uint32(d/length))
			car.Pose = domain.Reliable(at(mine, 0))
			car.VelocityMps = domain.Reliable([2]float64{50, 0})
			s.State.Player.Telemetry.SpeedMps = domain.Reliable(50.0)
			s.State.Cars = s.State.Cars[:1]
			s.State.Cars = append(s.State.Cars, domain.Car{ID: 2, InPits: domain.Reliable(false), LapDistanceM: domain.Reliable(700.0),
				Pose: domain.Reliable(at(700, offset)), VelocityMps: domain.Reliable([2]float64{0, 0})})
			// La primera vuelta es para aprender: el parado aún no está.
			if d < length {
				s.State.Cars = s.State.Cars[:1]
			}
			s.Sequence++
			if d >= length && spoil != nil {
				spoil(s)
			}
			ingest(t, r, s, Applied{}, now, out)
		}
		return voice.intents
	}
	if got := run(nil, 0); !slices.Equal(got, []Intent{StoppedCar}) {
		t.Error("parado en la trazada, tres vueltas: una vez", got)
	}
	if got := run(nil, 30); len(got) != 0 {
		t.Error("en la escapatoria", got)
	}
	for name, spoil := range map[string]func(*domain.Snapshot){
		"neutralización": func(s *domain.Snapshot) { s.State.Session.GamePhase = domain.PhaseFullCourseYellow },
		"formación": func(s *domain.Snapshot) {
			s.State.Session.Timing.StartPhase = domain.Reliable(domain.StartPhaseFormation)
		},
		"salida":    func(s *domain.Snapshot) { s.State.Cars[0].Laps = domain.Reliable(uint32(0)) },
		"boxes":     func(s *domain.Snapshot) { s.State.Cars[0].InPits = domain.Reliable(true) },
		"su carril": func(s *domain.Snapshot) { s.State.Cars[len(s.State.Cars)-1].InPits = domain.Reliable(true) },
		"yo frenado": func(s *domain.Snapshot) {
			s.State.Player.Telemetry.SpeedMps = domain.Reliable(25.0)
		},
		"sin velocidad": func(s *domain.Snapshot) {
			s.State.Cars[len(s.State.Cars)-1].VelocityMps = domain.Quality[[2]float64]{}
		},
	} {
		if got := run(spoil, 0); len(got) != 0 {
			t.Error(name, got)
		}
	}
}

// Tras «uno a cada lado» se va uno: se dice el que queda, sin «libre». «Libre
// por la izquierda» es para cuando solo había uno; «libre», para los dos.
func TestClearOnlyWhenNobodyIsLeft(t *testing.T) {
	for name, c := range map[string]struct {
		run  func(k *lane, park func(left, right bool, d time.Duration))
		want []Intent
	}{
		"queda el derecho y luego se va": {func(_ *lane, p func(bool, bool, time.Duration)) {
			p(true, true, 3*time.Second)
			p(false, true, 3*time.Second)
			p(false, false, 3*time.Second)
		}, []Intent{ThreeWide, CarRight, ClearRight}},
		"se van los dos": {func(_ *lane, p func(bool, bool, time.Duration)) {
			p(true, true, 3*time.Second)
			p(false, false, 3*time.Second)
		}, []Intent{ThreeWide, ClearAll}},
		"solo había uno": {func(_ *lane, p func(bool, bool, time.Duration)) {
			p(true, false, 3*time.Second)
			p(false, false, 3*time.Second)
		}, []Intent{CarLeft, ClearLeft}},
		// La amarilla pasa delante y el «libre», ya viejo, se calla.
		"libre viejo": {func(k *lane, p func(bool, bool, time.Duration)) {
			k.r.voice = sized{k.voice, 3 * time.Second}
			p(true, false, 500*ms)
			p(false, false, 10*time.Second)
		}, []Intent{CarLeft}},
	} {
		k := newLane(t)
		// Los que no están al lado se quedan detrás: se les sigue viendo.
		park := func(left, right bool, d time.Duration) {
			for end := k.at + d; k.at < end; k.at += 50 * ms {
				k.s.Sequence++
				k.s.State.Cars = k.s.State.Cars[:1]
				for i, on := range []bool{left, right} {
					x := 0.0
					if !on {
						x = -30
					}
					k.s.State.Cars = append(k.s.State.Cars, domain.Car{ID: domain.CarID(i + 2), InPits: domain.Reliable(false),
						Pose: domain.Reliable(domain.Pose{XM: x, YM: []float64{3, -3}[i]}), VelocityMps: domain.Reliable([2]float64{40, 0})})
				}
				ingest(t, k.r, k.s, Applied{}, k.at, &k.out)
			}
		}
		c.run(k, park)
		if got := noStill(k.voice.intents); !slices.Equal(got, c.want) {
			t.Error(name, got, "quería", c.want)
		}
	}
}
