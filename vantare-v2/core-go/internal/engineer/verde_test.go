package engineer

// Tercera revisión de #3084: la verde con una amarilla todavía puesta, las
// amarillas con la voz de hoy, los perdidos al cruzar meta y el parado tapado.

import (
	"bytes"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
)

func sectorDe(n uint8) domain.FlagScope {
	return domain.FlagScope{Tag: domain.FlagScopeSector, Sector: n}
}

// banderasDe son las de una foto con esos sectores en amarilla: ACC manda la
// general y solo nombra esos; LMU dice cómo está cada uno, o nada si no lo sabe.
func banderasDe(juego string, amarilla, desconocido [3]bool) []domain.Flag {
	var flags []domain.Flag
	for n := range uint8(3) {
		switch {
		case amarilla[n]:
			flags = append(flags, sector(n))
		case juego == "lmu" && !desconocido[n]:
			flags = append(flags, bandera(domain.FlagKindGreen, sectorDe(n)))
		}
	}
	if juego == "acc" && len(flags) > 0 {
		flags = append(flags, yellow(session))
	}
	if juego == "lmu" {
		flags = append(flags, bandera(domain.FlagKindGreen, carScope(1)))
	}
	return flags
}

// Cinco horas con incidentes sueltos en cada sector, cada 1, 3 y 10 minutos: ni
// una verde con alguna amarilla puesta, ni con un sector que lo estaba y del que
// ya no se sabe.
func TestNoGreenWithAnyYellowOut(t *testing.T) {
	for _, juego := range []string{"acc", "lmu"} {
		for _, cada := range []int{60, 180, 600} {
			r, voice := voiced(t, LocaleEs)
			r.voice = sized{voice, 1100 * ms}
			azar := rand.New(rand.NewPCG(uint64(cada), 5))
			s, out := moving(), &bytes.Buffer{}
			s.Origin.Source.Simulator = juego
			s.State.Player.Car, s.State.Cars[0].ID = 1, 1
			s.State.Cars = s.State.Cars[:1]
			var hasta [3]time.Duration
			var sucio, desconocido [3]bool
			verdes, falsas := 0, 0
			for k := range 20 * 3600 * 5 {
				at := time.Duration(k) * 50 * ms
				var puesta [3]bool
				for i := range hasta {
					if at >= hasta[i] && azar.IntN(cada*20) == 0 {
						hasta[i] = at + time.Duration(8+azar.IntN(33))*time.Second
					}
					puesta[i] = at < hasta[i]
					if juego == "lmu" && azar.IntN(3000) == 0 {
						desconocido[i] = !desconocido[i]
					}
				}
				// Lo que se ve, y lo que se vio amarillo y ahora no se sabe.
				var vistas [3]bool
				for i := range vistas {
					vistas[i] = puesta[i] && !desconocido[i]
					sucio[i] = vistas[i] || sucio[i] && desconocido[i]
				}
				s.State.Cars[0].CurrentSector = domain.Reliable(uint8(int(at/time.Second) / 30 % 3))
				s.State.Flags = domain.Reliable(banderasDe(juego, vistas, desconocido))
				s.Sequence++
				n := len(voice.intents)
				ingest(t, r, s, Applied{}, at, out)
				out.Reset()
				if slices.Contains(voice.intents[n:], Green) {
					verdes++
					if vistas != [3]bool{} || sucio != [3]bool{} {
						falsas++
					}
				}
			}
			t.Logf("%s, un incidente cada %d s por sector: %d verdes, %d falsas", juego, cada, verdes, falsas)
			if falsas != 0 || verdes == 0 {
				t.Error(juego, cada, verdes, falsas)
			}
		}
	}
}

// Con la voz de hoy, la amarilla sale como siempre: al momento en que se pone la
// general, sea del sector que sea.
func TestTodaysVoiceSaysEveryYellowAtOnce(t *testing.T) {
	r, voice := voiced(t, LocaleEs)
	r.voice = noExtra{sized{voice, 1100 * ms}}
	azar := rand.New(rand.NewPCG(4, 4))
	s, out := moving(), &bytes.Buffer{}
	s.Origin.Source.Simulator = "acc"
	s.State.Cars = s.State.Cars[:1]
	total, dichas := 0, 0
	var desde, hasta time.Duration
	sec, puesta := 0, false
	next := 20 * time.Second
	for k := range 20 * 3600 * 6 {
		at := time.Duration(k) * 50 * ms
		if !puesta && at >= next {
			puesta, sec, desde = true, azar.IntN(3), at
			hasta = at + time.Duration(8+azar.IntN(33))*time.Second
			total++
		}
		if puesta && at >= hasta {
			puesta, next = false, at+time.Duration(20+azar.IntN(60))*time.Second
		}
		s.State.Cars[0].CurrentSector = domain.Reliable(uint8(int(at/time.Second) / 30 % 3))
		var flags []domain.Flag
		if puesta {
			flags = []domain.Flag{yellow(session), sector(uint8(sec))}
		}
		s.State.Flags = domain.Reliable(append([]domain.Flag{}, flags...))
		s.Sequence++
		n := len(voice.intents)
		ingest(t, r, s, Applied{}, at, out)
		out.Reset()
		if slices.Contains(voice.intents[n:], Yellow) && at == desde {
			dichas++
		}
	}
	if total != 291 || dichas != total || len(voice.intents) != total {
		t.Error("amarillas", total, "al momento", dichas, "avisos", len(voice.intents))
	}
}

// Los tres sectores en amarilla son una amarilla de toda la pista.
func TestAllThreeSectorsAreOneYellow(t *testing.T) {
	b := newFlagLane(t)
	b.s.Origin.Source.Simulator = "lmu"
	all := []domain.Flag{sector(0), sector(1), sector(2)}
	for n := range uint8(3) {
		b.s.State.Cars[0].CurrentSector = domain.Reliable(n)
		b.run(20*time.Second, all...)
	}
	b.want(Yellow)
	// Con la voz de hoy, como siempre: sin general no se dice.
	b = newFlagLane(t)
	b.r.voice = noExtra{sized{b.voice, time.Second}}
	b.run(20*time.Second, all...)
	b.want()
}

// Cruzar meta deja un instante sin velocidad: el que se perdió de vista al lado
// sigue perdido. Con otra sesión, no.
func TestLostCarsSurviveTheLine(t *testing.T) {
	for _, otra := range []bool{false, true} {
		r, voice := voiced(t, LocaleEs)
		r.voice = sized{voice, 1100 * ms}
		s, out := moving(), &bytes.Buffer{}
		for at := time.Duration(0); at < 12*time.Second; at += 50 * ms {
			s.Sequence++
			s.State.Cars = s.State.Cars[:1]
			s.State.Cars[0].VelocityMps = domain.Reliable([2]float64{40, 0})
			if at == 4*time.Second { // meta
				s.State.Cars[0].VelocityMps = domain.Quality[[2]float64]{}
				if otra {
					s.State.Session.ID++
				}
			}
			car := func(id domain.CarID, x float64, moving bool) {
				c := domain.Car{ID: id, Pose: domain.Reliable(domain.Pose{XM: x, YM: 3}), InPits: domain.Reliable(false),
					VelocityMps: domain.Reliable([2]float64{40, 0})}
				if !moving { // sin datagramas
					c.VelocityMps = domain.Stale([2]float64{40, 0})
					c.Pose.Value.XM = -30
				}
				s.State.Cars = append(s.State.Cars, c)
			}
			car(2, 0, at < 2*time.Second)
			if at > 5*time.Second {
				x := 0.0
				if at > 8*time.Second {
					x = -30
				}
				car(3, x, true)
			}
			ingest(t, r, s, Applied{}, at, out)
		}
		if got := slices.ContainsFunc(voice.intents, Intent.clears); got != otra {
			t.Error("otra sesión", otra, voice.intents)
		}
	}
}

// Uno parado detrás de uno lento se dice aunque no hayan pasado hazardGap.
func TestAStoppedCarBehindASlowOneIsSaid(t *testing.T) {
	for _, hueco := range []float64{200, 400} {
		slow := 2000 - hueco
		got := rodar(t, nil, func(now, mine float64, lap int) []enPista {
			if lap < 1 || mine < 1000 && slow == 2000-hueco {
				return nil
			}
			slow += 20 * 0.05
			return []enPista{{d: slow, v: 20}, {d: 2000 + hueco, v: 0}}
		}, 110*time.Second)
		if !slices.Contains(got, StoppedCar) || !slices.Contains(got, SlowCar) {
			t.Error(hueco, got)
		}
	}
}

// enPista es un rival en la pista redonda de 4 km de rodar.
type enPista struct {
	d, v, across float64
	pits         bool
}

// rodar lleva al jugador a 60 m/s (o a lo que diga mio) y devuelve los avisos de
// coche lento o parado.
func rodar(t *testing.T, mio func(mine float64, lap int) float64, cars func(now, mine float64, lap int) []enPista,
	dura time.Duration, retoque ...func(*domain.Snapshot)) (said []Intent) {
	t.Helper()
	const length = 4000.0
	at := func(d, across float64) domain.Pose {
		a := 2 * math.Pi * d / length
		radius := length/(2*math.Pi) + across
		return domain.Pose{XM: radius * math.Cos(a), YM: radius * math.Sin(a), YawRad: a + math.Pi/2}
	}
	r, voice := voiced(t, LocaleEs)
	r.voice = sized{voice, 1100 * ms}
	s, out := moving(), &bytes.Buffer{}
	s.State.Session.TrackLengthM = domain.Reliable(length)
	d := 0.0
	for now := time.Duration(0); now < dura; now += 50 * ms {
		mine, lap := math.Mod(d, length), int(d/length)
		own := 60.0
		if mio != nil {
			own = mio(mine, lap)
		}
		car := &s.State.Cars[0]
		car.LapDistanceM, car.Laps = domain.Reliable(mine), domain.Reliable(uint32(lap))
		car.Pose, car.VelocityMps = domain.Reliable(at(mine, 0)), domain.Reliable([2]float64{own, 0})
		s.State.Player.Telemetry.SpeedMps = domain.Reliable(own)
		s.State.Cars = s.State.Cars[:1]
		for i, c := range cars(now.Seconds(), mine, lap) {
			s.State.Cars = append(s.State.Cars, domain.Car{ID: domain.CarID(i + 2), InPits: domain.Reliable(c.pits),
				LapDistanceM: domain.Reliable(math.Mod(c.d, length)), Pose: domain.Reliable(at(c.d, c.across)),
				VelocityMps: domain.Reliable([2]float64{c.v, 0})})
		}
		for _, f := range retoque {
			f(s)
		}
		s.Sequence++
		n := len(voice.intents)
		ingest(t, r, s, Applied{}, now, out)
		for _, i := range voice.intents[n:] {
			if i.hazard() {
				said = append(said, i)
			}
		}
		d += own * 0.05
	}
	return said
}
