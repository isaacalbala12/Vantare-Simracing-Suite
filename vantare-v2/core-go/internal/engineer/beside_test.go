package engineer

import (
	"bytes"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/flows"
	"vantare/core/internal/ipc"
)

// noStill quita los «sigue ahí», que no dicen nada nuevo.
func noStill(intents []Intent) []Intent {
	return slices.DeleteFunc(slices.Clone(intents), func(i Intent) bool { return i == StillThere })
}

// Un aviso cortado, por tarde que sea, no cuenta como oído: el coche que sigue
// ahí se vuelve a decir.
func TestACutSideCallIsSaidAgain(t *testing.T) {
	for name, cut := range map[string]func(*lane){
		"hueco de eventos": func(k *lane) {
			k.s.Sequence++
			ingest(k.t, k.r, k.s, Applied{Baseline: true}, k.at, &k.out)
			k.at += 50 * ms
		},
		"otra sesión": func(k *lane) { k.s.State.Session.ID++ },
		"foto caducada": func(k *lane) {
			k.s.State.SourceState = domain.SourceStateStale
			k.run(50*ms, true, false)
			k.s.State.SourceState = domain.SourceStateLive
		},
	} {
		k := newLane(t)
		k.run(300*ms, true, false)
		cut(k)
		k.run(20*time.Second, true, false)
		last := k.r.history[len(k.r.history)-1]
		if len(noStill(k.voice.intents)) != 2 || last.Audio != ipc.AudioOutcomeFinished {
			t.Error(name, "cortado y callado", k.voice.intents, last.Audio)
		}
	}
}

// Oído entero y con el coche sin moverse de ahí, no se repite, aunque los datos
// parpadeen.
func TestAHeardCarIsNotRepeatedWhileItStays(t *testing.T) {
	k := newLane(t)
	k.run(2*time.Second, true, false)
	for range 40 {
		k.run(700*ms, true, false)
		k.run(100*ms, false, false)
	}
	if !slices.Equal(noStill(k.voice.intents), []Intent{CarLeft}) {
		t.Error(k.voice.intents)
	}
}

// Tras «uno a cada lado», el piloto tiene que saber que un lado quedó libre.
func TestAfterThreeWideTheRemainingSideIsSaid(t *testing.T) {
	k := newLane(t)
	k.run(4*time.Second, true, false)
	k.run(500*ms, true, true)
	k.run(20*time.Second, true, false)
	if !slices.Equal(noStill(k.voice.intents), []Intent{CarLeft, ThreeWide, CarLeft}) {
		t.Fatal(k.voice.intents, k.starts)
	}
}

// Ni la gasolina ni los boxes se cuelan en el hueco por delante del aviso de lado
// que espera: cortados a los 50 ms gastarían su única repetición.
func TestAGapDoesNotSlipFuelOrPitsAheadOfAWaitingSideCall(t *testing.T) {
	for _, intent := range []Intent{FuelOne, PitExit} {
		k := newLane(t)
		k.run(500*ms, true, false)
		if intent == FuelOne {
			k.s.State.Player.Fuel = domain.Fuel{LevelL: domain.Reliable(1.0)}
		} else {
			k.s.Sequence++
			event := flows.PitEvent{Cursor: flows.Cursor{Epoch: 1, Index: 1}, Sequence: k.s.Sequence, Car: 1}
			ingest(t, k.r, k.s, Applied{Event: &event}, k.at, &k.out)
		}
		k.run(time.Second, true, true)
		k.run(50*ms, true, false)
		k.run(8*time.Second, true, true)
		var heard []ipc.AudioOutcome
		for _, d := range k.r.history {
			if d.Message.Intent == intent.Key() {
				heard = append(heard, d.Audio)
			}
		}
		if !slices.Equal(heard, []ipc.AudioOutcome{ipc.AudioOutcomeFinished}) {
			t.Error(intent.Key(), heard, k.voice.intents)
		}
	}
}

// Un hueco de una foto no cuela la amarilla delante del aviso de lado que espera,
// y si el coche no vuelve la amarilla tampoco se queda esperando.
func TestAGapDoesNotSlipAFlagAheadOfAWaitingSideCall(t *testing.T) {
	for _, back := range []bool{true, false} {
		k := newLane(t)
		k.run(500*ms, true, false)
		k.s.State.Flags = domain.Reliable([]domain.Flag{yellow(session)})
		k.run(time.Second, true, true) // «izquierda» acaba en 1500
		k.run(50*ms, true, false)      // justo entonces falta un coche
		k.run(20*time.Second, true, back)
		// Cuándo empezó la amarilla que se oyó entera.
		i := -1
		for j, d := range k.r.history {
			if d.Message.Intent == Yellow.Key() && d.Audio == ipc.AudioOutcomeFinished {
				i = j
				break
			}
		}
		if i < 0 {
			t.Error(back, "la amarilla no se oye", k.voice.intents)
			continue
		}
		limit := 1550*ms + briefClip + 100*ms // detrás de «uno a cada lado»
		if !back {
			limit = 1550*ms + spotterClear + briefClip + 100*ms
		}
		t.Log("coche vuelve:", back, "amarilla a los", k.starts[i], k.voice.intents)
		if k.starts[i] > limit {
			t.Error(back, "la amarilla espera", k.starts[i], k.voice.intents)
		}
	}
}

// Tráfico al azar con lo que corta avisos en la vida real. Con alguien al lado,
// lo último que el piloto oyó entero no puede llevar más de 4 s siendo falso ni
// incompleto; ningún aviso de lado empieza siendo falso ni repite lo oído. Solo
// cuentan los segundos en marcha, fuera de boxes y por encima de la velocidad
// mínima.
//
// Dos pasadas. Con la voz de hoy, sin las grabaciones nuevas, valen los límites
// de siempre. Con «libre» y «sigue ahí» se exige que ninguno sea falso; la tabla
// de lo que tarda en oírse el lado solo se anota, y es peor: tras «uno a cada
// lado», el «libre» va delante del recordatorio del otro.
func TestWhatWasLastHeardMatchesWhoIsBeside(t *testing.T) {
	for _, full := range []bool{false, true} {
		sidesUnderTraffic(t, full)
	}
}

// noExtra es la voz instalada hoy: no trae ninguno de los avisos de Extra.
type noExtra struct{ sized }

func (v noExtra) clip(l Locale, i Intent, variant uint8) (time.Duration, error) {
	if i > RadioCheck {
		return 0, clipError{"NotFound", "sin grabar"}
	}
	return v.sized.clip(l, i, variant)
}

func sidesUnderTraffic(t *testing.T, full bool) {
	// Dos tráficos: con todo lo que corta a la vez cada par de segundos, y uno
	// tranquilo, con coches que unas veces pasan fugaces y otras se quedan.
	// churn y longest acotan los casos con el estado cambiando más deprisa de lo
	// que se tarda en decirlo: no pueden ser 0 sin cortar lo que suena. Son lo
	// medido con esta semilla; si suben, la radio se ha quedado más atrás.
	for _, c := range []struct {
		clip    time.Duration
		noise   float64
		churn   int
		longest time.Duration
	}{
		{800 * ms, 1, 0, 3400 * ms}, {1500 * ms, 1, 15, 7900 * ms},
		{800 * ms, 0.05, 0, 4450 * ms}, {1500 * ms, 0.05, 3, 7000 * ms},
	} {
		clip, noise := c.clip, c.noise
		r, voice := voiced(t, LocaleEs)
		if r.voice = (sized{voice, clip}); !full {
			r.voice = noExtra{sized{voice, clip}}
		}
		s, out := moving(), &bytes.Buffer{}
		random := rand.New(rand.NewPCG(7, 3049))
		chance := func(percent float64) bool { return random.Float64()*100 < percent*noise }
		dwell := func() int {
			switch {
			case noise == 1:
				return 1 + random.IntN(160)
			case random.IntN(2) == 0:
				return 1 + random.IntN(30)
			}
			return 80 + random.IntN(320)
		}
		var on [2]bool
		var until [2]int
		var free [2]int  // fotos libre
		var knows Intent // lo último que el piloto oyó entero
		var wrong int    // fotos seguidas en que eso no es lo que hay
		var counted bool
		var longest time.Duration
		// Lo mismo, pero solo mientras lo que hay no cambia.
		var held [2]bool // con los huecos de menos de medio segundo tapados
		var still, stuck, changes int
		var fewest = 1 << 30
		var knownSession domain.SessionID
		var slow, lost, silent int
		var flagFrom, flagUntil time.Duration
		var flagWaiting bool
		var told [2]bool // se oyó entero un coche en ese lado
		var clears, stills, falseClears, unheard, falseStills int
		var checked, stale, falseStarts, repeated int
		var yellowWorst time.Duration
		var lastHeard Intent
		var moving bool   // encendido: entra a 10 m/s y sale por debajo de 8
		var photo [2]bool // lo que dice la última foto entregada
		var startedAt time.Duration
		var seenSession domain.SessionID
		var freedAt [2]time.Duration
		seen := map[uint64]bool{}
		intents := map[string]Intent{CarLeft.Key(): CarLeft, CarRight.Key(): CarRight, ThreeWide.Key(): ThreeWide}
		names := func(i Intent) [2]bool {
			return [2]bool{i == CarLeft || i == ThreeWide, i == CarRight || i == ThreeWide}
		}
		for step := range 144000 { // 2 horas
			at := time.Duration(step) * 50 * ms
			for side := range on {
				if step >= until[side] {
					on[side], until[side] = !on[side], step+dwell()
				}
			}
			if slow == 0 && chance(0.7) {
				slow = 2 + random.IntN(60)
			}
			speed := 40.0
			if slow > 0 {
				slow--
				speed = 7.5 + float64(random.IntN(4)) // cruza los dos umbrales
			}
			if lost == 0 && chance(0.7) {
				lost = 1 + random.IntN(15)
			}
			if at >= flagUntil && random.IntN(500) == 0 {
				flagFrom, flagUntil, flagWaiting = at, at+15*time.Second, true
			}
			s.Sequence++
			s.State.SourceState = domain.SourceStateLive
			if chance(0.7) {
				s.State.SourceState, lastHeard = domain.SourceStateStale, IntentNone
			}
			if chance(0.3) {
				s.State.Session.ID++
			}
			var flags []domain.Flag
			if at < flagUntil {
				flags = []domain.Flag{yellow(session)}
			}
			s.State.Flags = domain.Reliable(flags)
			s.State.Player.Telemetry.SpeedMps = domain.Reliable(speed)
			s.State.Cars = s.State.Cars[:1]
			s.State.Cars[0].VelocityMps = domain.Reliable([2]float64{speed, 0})
			for id, y := range []float64{3, -3} {
				x := 0.0
				if !on[id] {
					x = -30 // se ha ido, pero se le sigue viendo: sin eso no hay «libre»
				}
				s.State.Cars = append(s.State.Cars, domain.Car{ID: domain.CarID(id + 2), Pose: domain.Reliable(domain.Pose{XM: x, YM: y}),
					VelocityMps: domain.Reliable([2]float64{speed, 0}), InPits: domain.Reliable(false)})
			}
			before := len(voice.intents)
			delivered := lost == 0
			resetSeen := false
			if delivered {
				applied := Applied{Baseline: chance(0.7)}
				// Un reinicio cuenta cuando la radio lo ve, no cuando pasa.
				if resetSeen = applied.Baseline || s.State.Session.ID != seenSession; resetSeen {
					lastHeard, seenSession = IntentNone, s.State.Session.ID
				}
				ingest(t, r, s, applied, at, out)
			} else {
				lost--
				if silent++; silent >= 10 { // la radio se vacía: empieza de cero
					lastHeard = IntentNone
				}
				check(t, r.Tick(at, out))
			}
			if delivered {
				silent = 0
			}
			out.Reset()
			live := delivered && s.State.SourceState == domain.SourceStateLive
			if delivered && !live || resetSeen || silent >= 10 {
				moving = false
			}
			if live {
				moving = speed >= 10 || moving && speed >= 8
			}
			audible := live && moving
			var truth [2]bool
			for side := range on {
				truth[side] = audible && on[side]
			}
			if delivered {
				photo = truth
			}
			for _, d := range r.history {
				intent, side := intents[d.Message.Intent]
				if seen[d.ID] || d.Audio == ipc.AudioOutcomeStarted {
					continue
				}
				seen[d.ID] = true
				if d.Audio == ipc.AudioOutcomeFinished {
					for _, c := range []Intent{ClearLeft, ClearRight, ClearAll} {
						if c.Key() != d.Message.Intent {
							continue
						}
						for k, named := range sides(c) {
							told[k] = told[k] && !named
						}
						// «Libre por un lado»: lo que queda oído es el otro.
						knows = map[[2]bool]Intent{{true, false}: CarLeft, {false, true}: CarRight, {true, true}: ThreeWide}[told]
					}
				}
				if !side {
					continue
				}
				if d.Audio != ipc.AudioOutcomeFinished {
					lastHeard = IntentNone // cortado: no cuenta como oído
				} else {
					for k, named := range names(intent) {
						told[k] = told[k] || named
					}
					knows = intent
					lastHeard = intent
					for k, named := range names(intent) {
						if named && freedAt[k] > startedAt {
							lastHeard = IntentNone // ya no habla de quien hay
						}
					}
				}
			}
			if len(voice.intents) > before {
				if voice.intents[before].beside() {
					startedAt = at
				}
				switch i := voice.intents[before]; {
				case i == Yellow && flagWaiting:
					yellowWorst, flagWaiting = max(yellowWorst, at-flagFrom), false
				case i.clears():
					clears++
					for k, named := range sides(i) {
						if named && photo[k] {
							falseClears++
						}
						if named && !told[k] {
							unheard++
						}
					}
				case i == StillThere:
					stills++
					if photo == [2]bool{} {
						falseStills++
					}
				case i.beside():
					if names(i) != photo {
						falseStarts++
					}
					if i == lastHeard {
						repeated++
					}
				}
			}
			// Un «libre» que sigue sonando con un coche en el lado que da por libre.
			if delivered && r.activeDelivery != 0 && r.sounding.Intent.clears() {
				for k, named := range sides(r.sounding.Intent) {
					if named && photo[k] {
						falseClears++
					}
				}
			}
			if resetSeen || delivered && !moving || silent >= 10 {
				told = [2]bool{}
			}
			if delivered && s.State.Session.ID != knownSession {
				knows, knownSession = IntentNone, s.State.Session.ID
			}
			for side := range on {
				if truth[side] {
					free[side] = 0
					continue
				}
				if free[side]++; free[side] >= 10 { // medio segundo: quien llegue es otro
					freedAt[side] = at
					if names(lastHeard)[side] {
						lastHeard = IntentNone
					}
					if names(knows)[side] {
						knows = IntentNone
					}
				}
			}
			var now [2]bool
			for side := range now {
				now[side] = audible && (truth[side] || held[side] && free[side] < 10)
			}
			if now != held {
				held, still = now, 0
				changes++
			}
			switch {
			case held == [2]bool{} || names(knows) == held:
				still = 0
			case r.activeDelivery != 0 && r.sounding.Intent.spotter() && names(r.sounding.Intent) == held:
			default:
				if still++; still == 80 {
					stuck++
				}
			}
			if truth == [2]bool{} || names(knows) == truth {
				wrong, counted, changes = 0, false, 0
				continue
			}
			longest = max(longest, time.Duration(wrong+1)*50*ms)
			sounding := r.activeDelivery != 0 && r.sounding.Intent.spotter() && names(r.sounding.Intent) == truth
			if wrong++; wrong == 80 { // 4 s
				checked++
			}
			if wrong >= 80 && !counted && !sounding {
				stale, counted, fewest = stale+1, true, min(fewest, changes)
			}
		}
		t.Logf("ruido %v, clip %v: con el estado quieto, %d veces 4 s sin oírlo; cambiando, %d de %d (mínimo %d cambios); %d falsos, %d repetidos, amarilla máx %v",
			noise, clip, stuck, stale, checked, fewest, falseStarts, repeated, yellowWorst)
		t.Logf("ruido %v, clip %v: %d «libre», %d «sigue ahí»; %d libres falsos, %d sin haber oído el coche, %d «sigue ahí» falsos",
			noise, clip, clears, stills, falseClears, unheard, falseStills)
		if falseClears != 0 || unheard != 0 || falseStills != 0 || full != (clears > 0) || full && stills == 0 {
			t.Error("libre", noise, clip)
		}
		t.Logf("ruido %v, clip %v: lo oído llegó a estar %v sin ser verdad", noise, clip, longest)
		if falseStarts != 0 || repeated != 0 || stuck != 0 || !full && (stale > c.churn || longest > c.longest) {
			t.Error("tráfico", noise, clip)
		}
	}
}

// Un reinicio no convierte un parpadeo en «el lado quedó libre»: lo que se oye
// entero después cuenta, y una foto lenta no lo hace repetir.
func TestABlinkAfterAResetIsNotAFreeSide(t *testing.T) {
	k := newLane(t)
	k.run(3*time.Second, true, true)
	k.s.State.Session.ID++ // reinicia: se vuelve a decir
	k.run(50*ms, true, true)
	k.run(100*ms, true, false) // un parpadeo justo después
	k.run(2*time.Second, true, true)
	k.s.State.Player.Telemetry.SpeedMps = domain.Reliable(7.0)
	k.run(50*ms, true, true)
	k.s.State.Player.Telemetry.SpeedMps = domain.Reliable(40.0)
	k.run(2*time.Second, true, true)
	if !slices.Equal(noStill(k.voice.intents), []Intent{ThreeWide, ThreeWide}) {
		t.Fatal("repite", k.voice.intents, k.starts)
	}
}
