package engineer

// Lo que encontró la revisión de #3084: «libre» con alguien al lado o
// llegando, la verde sin serlo, el coche lento repetido y lo silenciado.

import (
	"bytes"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/domain"
)

// vecino es un coche respecto al jugador: metros por delante y a la izquierda,
// y cuánto más deprisa va. sinPose: solo queda su última posición.
type vecino struct {
	id             domain.CarID
	x, y, v        float64
	falta, sinPose bool
}

// carril devuelve lo dicho y el segundo en que empezó cada aviso.
func carril(t *testing.T, clip, dura time.Duration, coches func(at float64) []vecino) ([]Intent, []float64) {
	t.Helper()
	var starts []float64
	r, voice := voiced(t, LocaleEs)
	r.voice = sized{voice, clip}
	s, out := moving(), &bytes.Buffer{}
	for at := time.Duration(0); at < dura; at += 50 * ms {
		s.Sequence++
		s.State.Cars = s.State.Cars[:1]
		for _, c := range coches(at.Seconds()) {
			if c.falta {
				continue
			}
			pose := domain.Reliable(domain.Pose{XM: c.x, YM: c.y})
			if c.sinPose {
				pose = domain.Stale(pose.Value)
			}
			s.State.Cars = append(s.State.Cars, domain.Car{ID: c.id, Pose: pose, InPits: domain.Reliable(false),
				VelocityMps: domain.Reliable([2]float64{40 + c.v, 0})})
		}
		n := len(voice.intents)
		ingest(t, r, s, Applied{}, at, out)
		for _, i := range voice.intents[n:] {
			if i != StillThere {
				starts = append(starts, at.Seconds())
			}
		}
	}
	return noStill(voice.intents), starts
}

func libre(intents []Intent) bool { return slices.ContainsFunc(intents, Intent.clears) }

// Dos por el mismo lado: el que se pierde estando ahí no se olvida porque el
// otro se vaya.
func TestALostCarIsNotForgottenWhenAnotherLeaves(t *testing.T) {
	got, _ := carril(t, 1100*ms, 8*time.Second, func(at float64) []vecino {
		a, b := vecino{id: 2, x: -2, y: 3}, vecino{id: 3, x: 3, y: 3}
		a.falta = at > 3 && at < 6
		if at > 4 {
			b.x = -30
		}
		return []vecino{a, b}
	})
	if libre(got) {
		t.Error(got)
	}
	// Visto otra vez fuera, ya se puede.
	got, _ = carril(t, 1100*ms, 8*time.Second, func(at float64) []vecino {
		a := vecino{id: 2, x: -2, y: 3, falta: at > 3 && at < 4}
		if at > 5 {
			a.x = -30
		}
		return []vecino{a}
	})
	if !slices.Equal(got, []Intent{CarLeft, CarLeft, ClearLeft}) {
		t.Error(got)
	}
}

// Del que se ha perdido la pose, la última sigue ocupando.
func TestTheLastPositionOfALostCarStillOccupies(t *testing.T) {
	got, _ := carril(t, 1100*ms, 8*time.Second, func(at float64) []vecino {
		// Se pierde al lado; el dato viejo no lo saca de ahí.
		return []vecino{{id: 2, x: -2, y: 3, sinPose: at > 3}}
	})
	if libre(got) {
		t.Error(got)
	}
}

// Y de uno del que solo queda la última posición, sin haberlo visto en vivo,
// también: ocupa mientras no se sepa otra cosa.
func TestACarNeverSeenLiveStillOccupies(t *testing.T) {
	got, _ := carril(t, 1100*ms, 8*time.Second, func(at float64) []vecino {
		a := vecino{id: 2, x: -2, y: 3}
		if at > 3 {
			a.x = -30
		}
		return []vecino{a, {id: 3, x: 2, y: 3, sinPose: true, falta: at <= 3}}
	})
	if libre(got) {
		t.Error(got)
	}
}

// Nadie llegando en dos segundos; y de quien viene tan deprisa que no se
// anuncia, antes.
func TestNoClearWithSomeoneArriving(t *testing.T) {
	for name, c := range map[string]struct{ detras, mas float64 }{
		"a 8 m/s, 18 m": {18, 8}, "a 20 m/s, 30 m": {30, 20}, "a 20 m/s, 45 m": {45, 20}, "a 20 m/s, 60 m": {60, 20},
	} {
		got, starts := carril(t, 1100*ms, 8*time.Second, func(at float64) []vecino {
			a, b := vecino{id: 2, x: 0, y: 3}, vecino{id: 3, x: -200, y: 3, v: c.mas}
			if at > 3 {
				a.x, a.v = 8*(at-3), 8
				b.x = -c.detras + c.mas*(at-3)
			}
			return []vecino{a, b}
		})
		// Ningún «libre» antes de que el que llega haya pasado.
		passed := 3 + (c.detras+clearAheadM)/c.mas
		for i, intent := range got {
			if intent.clears() && starts[i] < passed {
				t.Error(name, "«libre» con uno llegando", got, starts)
			}
		}
	}
}

// Coche lento: ni repetido el que ronda el umbral, ni más de uno cada 20 s, ni
// el que sale de boxes.
func TestSlowCarDoesNotNag(t *testing.T) {
	const length, own = 3000.0, 50.0
	at := func(d, across float64) domain.Pose {
		a := 2 * math.Pi * d / length
		radius := length/(2*math.Pi) + across
		return domain.Pose{XM: radius * math.Cos(a), YM: radius * math.Sin(a), YawRad: a + math.Pi/2}
	}
	type rival struct {
		d, v, across float64
		pits         bool
	}
	run := func(dura time.Duration, cars func(at float64) []rival) (said []time.Duration) {
		r, voice := voiced(t, LocaleEs)
		r.voice = sized{voice, 1100 * ms}
		s, out := moving(), &bytes.Buffer{}
		s.State.Session.TrackLengthM = domain.Reliable(length)
		d := 0.0
		for now := time.Duration(0); now < dura; now += 50 * ms {
			d += own * 0.05
			mine := math.Mod(d, length)
			car := &s.State.Cars[0]
			car.LapDistanceM, car.Laps = domain.Reliable(mine), domain.Reliable(uint32(d/length))
			car.Pose, car.VelocityMps = domain.Reliable(at(mine, 0)), domain.Reliable([2]float64{own, 0})
			s.State.Player.Telemetry.SpeedMps = domain.Reliable(own)
			s.State.Cars = s.State.Cars[:1]
			if d >= length {
				for i, c := range cars(now.Seconds()) {
					s.State.Cars = append(s.State.Cars, domain.Car{ID: domain.CarID(i + 2), InPits: domain.Reliable(c.pits),
						LapDistanceM: domain.Reliable(math.Mod(c.d, length)), Pose: domain.Reliable(at(c.d, c.across)),
						VelocityMps: domain.Reliable([2]float64{c.v, 0})})
				}
			}
			s.Sequence++
			n := len(voice.intents)
			ingest(t, r, s, Applied{}, now, out)
			for _, i := range voice.intents[n:] {
				if i.hazard() {
					said = append(said, now)
				}
			}
		}
		return said
	}
	pos := 0.0
	if got := run(10*time.Minute, func(now float64) []rival {
		v := 25 + 1.5*math.Sin(now*2*math.Pi/3)
		pos += v * 0.05
		return []rival{{d: pos, v: v}}
	}); len(got) != 1 {
		t.Error("uno que ronda el 50 %", got)
	}
	parked := func(across float64) []time.Duration {
		return run(3*time.Minute, func(float64) []rival { return []rival{{d: 1500, across: across}} })
	}
	if got := parked(6); len(got) != 1 {
		t.Error("parado a 6 m de la trazada", got)
	}
	if got := parked(12); len(got) != 0 {
		t.Error("parado a 12 m de la trazada", got)
	}
	for share, want := range map[float64]int{0.4: 1, 0.6: 0} {
		pos = 1500
		if got := run(3*time.Minute, func(float64) []rival {
			pos += share * own * 0.05
			return []rival{{d: pos, v: share * own}}
		}); min(len(got), 1) != want {
			t.Error("al", share, got)
		}
	}
	many := run(5*time.Minute, func(float64) []rival {
		var all []rival
		for i := range 20 {
			all = append(all, rival{d: float64(i) * 150})
		}
		return all
	})
	if len(many) < 3 {
		t.Error("veinte parados", many)
	}
	for i := 1; i < len(many); i++ {
		if many[i]-many[i-1] < hazardGap {
			t.Error("dos avisos seguidos", many)
		}
	}
	q, v := 800.0, 16.0
	if got := run(5*time.Minute, func(now float64) []rival {
		if math.Mod(own*now, length) < 450 { // en el carril, 350 m por delante
			q, v = 800, 16
			return []rival{{d: q, v: v, across: 6, pits: true}}
		}
		v = min(own, v+7*0.05)
		q += v * 0.05
		return []rival{{d: q, v: v, across: 6}}
	}); len(got) != 0 {
		t.Error("saliendo de boxes", got)
	}
}

func bandera(kind domain.FlagKindTag, scope domain.FlagScope) domain.Flag {
	return domain.Flag{Kind: domain.FlagKind{Tag: kind}, Scope: scope}
}

// La verde, solo con datos vivos que digan que ya no hay amarilla ni otra
// bandera de más peso.
func TestGreenNeedsLiveDataSayingSo(t *testing.T) {
	sec := func(n uint8) domain.FlagScope { return domain.FlagScope{Tag: domain.FlagScopeSector, Sector: n} }
	lmuGreen := []domain.Flag{bandera(domain.FlagKindGreen, sec(0)), bandera(domain.FlagKindGreen, sec(1)), bandera(domain.FlagKindGreen, sec(2))}
	lmuYellow := []domain.Flag{sector(0), bandera(domain.FlagKindGreen, sec(1)), bandera(domain.FlagKindGreen, sec(2))}
	mine := bandera(domain.FlagKindGreen, carScope(1))
	mineYellow := yellow(carScope(1))
	for name, c := range map[string]struct {
		before, after []domain.Flag
		green         bool
	}{
		"LMU, se quita":        {lmuYellow, append(slices.Clone(lmuGreen), mine), true},
		"LMU, falta la sesión": {lmuYellow, []domain.Flag{mine}, false},
		"ACC, se quita":        {[]domain.Flag{yellow(session), sector(0)}, nil, true},
		"roja de LMU":          {lmuYellow, []domain.Flag{bandera(domain.FlagKindRed, sec(0)), bandera(domain.FlagKindRed, sec(1))}, false},
		"roja de ACC":          {[]domain.Flag{yellow(session)}, []domain.Flag{bandera(domain.FlagKindRed, session)}, false},
		"cuadros":              {[]domain.Flag{yellow(session)}, []domain.Flag{bandera(domain.FlagKindCheckered, session)}, false},
		// Sectores «UNKNOWN»: el traductor no publica ninguno, solo el coche.
		"sin sectores, coche en verde": {[]domain.Flag{mineYellow}, []domain.Flag{mine}, true},
	} {
		b := newFlagLane(t)
		b.s.State.Player.Car, b.s.State.Cars[0].ID = 1, 1
		if strings.Contains(name, "LMU") || strings.Contains(name, "sin sectores") {
			b.s.Origin.Source.Simulator = "lmu"
		}
		b.run(6*time.Second, c.before...)
		b.run(12*time.Second, c.after...)
		if got := slices.Contains(b.voice.intents, Green); got != c.green {
			t.Error(name, b.voice.intents)
		}
	}
	// Sin bandera del coche ni sectores no hay dato: tampoco verde.
	b := newFlagLane(t)
	b.run(6*time.Second, yellow(session))
	b.s.State.Flags = domain.Quality[[]domain.Flag]{}
	for end := b.at + 12*time.Second; b.at < end; b.at += 50 * ms {
		b.s.Sequence++
		ingest(t, b.r, b.s, Applied{}, b.at, &bytes.Buffer{})
	}
	if slices.Contains(b.voice.intents, Green) {
		t.Error("verde sin datos", b.voice.intents)
	}
}

// El sector que sigue al tercero es el primero, y la negra de otro no es tuya.
func TestSectorWrapsAndAnotherCarsBlackIsNotYours(t *testing.T) {
	b := newFlagLane(t)
	b.s.State.Cars[0].CurrentSector = domain.Reliable(uint8(2))
	b.run(6*time.Second, sector(0))
	b.want(YellowSector1)
	b = newFlagLane(t)
	b.run(6*time.Second, bandera(domain.FlagKindBlack, carScope(9)))
	b.want()
}

// El «libre» no se adelanta a una bandera que espera.
func TestAClearDoesNotJumpAheadOfAWaitingFlag(t *testing.T) {
	k := newTalk(t)
	k.s.State.Flags = domain.Reliable([]domain.Flag{yellow(session)})
	k.run(500 * ms)
	k.car(true)
	k.run(5 * time.Second) // el coche al lado, la amarilla esperando
	k.car(false)
	k.run(10 * time.Second)
	got := noStill(k.voice.intents)
	if len(got) < 3 || got[2] != Yellow {
		t.Error(got)
	}
}

// Silenciada, un aviso sin grabar tampoco sale escrito.
func TestMutedDoesNotWriteWhatIsNotRecorded(t *testing.T) {
	r := radio(t, LocaleEs, repoVoice)
	voice := &takes{}
	r.voice = noExtra{sized{voice, time.Second}}
	s := moving()
	s.State.Cars = s.State.Cars[:1]
	s.State.Cars[0].CurrentSector = domain.Reliable(uint8(0))
	b := &banderas{t: t, r: r, voice: voice, s: s}
	b.run(time.Second)
	check(t, r.ToggleMute())
	b.run(5*time.Second, sector(0))
	b.run(6 * time.Second)
	for _, d := range r.history {
		t.Error("sale escrito", d.Message.Intent, d.Audio)
	}
}
