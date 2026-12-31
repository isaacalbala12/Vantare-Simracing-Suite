package engineer

import (
	"bytes"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
)

// Un aviso cortado, por tarde que sea, no cuenta como oído: el coche que sigue
// ahí se vuelve a decir.
func TestACutSideCallIsSaidAgain(t *testing.T) {
	for name, cut := range map[string]func(*lane){
		"una foto despacio": func(k *lane) {
			k.s.State.Player.Telemetry.SpeedMps = domain.Reliable(9.0)
			k.run(50*ms, true, false)
			k.s.State.Player.Telemetry.SpeedMps = domain.Reliable(40.0)
		},
		"hueco de eventos": func(k *lane) {
			k.s.Sequence++
			ingest(k.t, k.r, k.s, Applied{Baseline: true}, k.at, &k.out)
			k.at += 50 * ms
		},
		"otra sesión":        func(k *lane) { k.s.State.Session.ID++ },
		"una foto sin coche": func(k *lane) { k.run(600*ms, false, false) },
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
		if len(k.voice.intents) != 2 || last.Audio != ipc.AudioOutcomeFinished {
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
	if !slices.Equal(k.voice.intents, []Intent{CarLeft}) {
		t.Error(k.voice.intents)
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

// Tráfico al azar con lo que corta avisos en la vida real. Ningún coche que lleve
// 4 s al lado sigue sin anunciarse; ninguno empieza siendo falso ni repite lo
// oído entero. Solo cuentan los 4 s en marcha, fuera de boxes y por encima de la
// velocidad mínima.
func TestNoCarStaysBesideUnannounced(t *testing.T) {
	for _, clip := range []time.Duration{800 * ms, 1500 * ms} {
		r, voice := voiced(t, LocaleEs)
		r.voice = sized{voice, clip}
		s, out := moving(), &bytes.Buffer{}
		random := rand.New(rand.NewPCG(7, 3049))
		chance := func(percent float64) bool { return random.Float64()*100 < percent }
		var on [2]bool
		var until [2]int
		var free, beside [2]int // fotos libre y al lado
		var announced, counted [2]bool
		var slow, lost, silent int
		var flagFrom, flagUntil time.Duration
		var flagWaiting bool
		var cars, unannounced, falseStarts, repeated int
		var yellowWorst time.Duration
		var lastHeard Intent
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
					on[side], until[side] = !on[side], step+1+random.IntN(160)
				}
			}
			if slow == 0 && chance(0.7) {
				slow = 2 + random.IntN(60)
			}
			speed := 40.0
			if slow > 0 {
				slow--
				speed = 9.5 + float64(random.IntN(2))
			}
			if lost == 0 && chance(0.7) {
				lost = 1 + random.IntN(15)
			}
			if at >= flagUntil && chance(0.2) {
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
				if on[id] {
					s.State.Cars = append(s.State.Cars, domain.Car{ID: domain.CarID(id + 2), Pose: domain.Reliable(domain.Pose{YM: y}),
						VelocityMps: domain.Reliable([2]float64{speed, 0}), InPits: domain.Reliable(false)})
				}
			}
			before := len(voice.intents)
			delivered := lost == 0
			if delivered {
				applied := Applied{Baseline: chance(0.7)}
				// Un reinicio cuenta cuando la radio lo ve, no cuando pasa.
				if applied.Baseline || s.State.Session.ID != seenSession {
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
			audible := delivered && speed >= 10 && s.State.SourceState == domain.SourceStateLive
			var truth [2]bool
			for side := range on {
				truth[side] = audible && on[side]
			}
			if delivered {
				photo = truth
			}
			for _, d := range r.history {
				intent, side := intents[d.Message.Intent]
				if !side || seen[d.ID] || d.Audio == ipc.AudioOutcomeStarted {
					continue
				}
				seen[d.ID] = true
				if d.Audio != ipc.AudioOutcomeFinished {
					lastHeard = IntentNone // cortado: no cuenta como oído
				} else {
					lastHeard = intent
					for k, named := range names(intent) {
						if named && freedAt[k] > startedAt {
							lastHeard = IntentNone // ya no habla de quien hay
						}
					}
					for k, named := range names(intent) {
						announced[k] = announced[k] || named
					}
				}
			}
			if len(voice.intents) > before {
				if voice.intents[before].spotter() {
					startedAt = at
				}
				switch i := voice.intents[before]; {
				case i == Yellow && flagWaiting:
					yellowWorst, flagWaiting = max(yellowWorst, at-flagFrom), false
				case i.spotter():
					if names(i) != photo {
						falseStarts++
					}
					if i == lastHeard {
						repeated++
					}
				}
			}
			sounding := [2]bool{}
			if r.activeDelivery != 0 && r.sounding.Intent.spotter() {
				sounding = names(r.sounding.Intent)
			}
			for side := range on {
				if !truth[side] {
					free[side]++
					if !audible {
						beside[side] = 0
					}
					if free[side] >= 10 { // medio segundo: quien llegue es otro
						freedAt[side] = at
						beside[side], announced[side], counted[side] = 0, false, false
						if names(lastHeard)[side] {
							lastHeard = IntentNone
						}
					}
					continue
				}
				free[side] = 0
				if beside[side]++; beside[side] == 80 { // 4 s
					cars++
					if !announced[side] && !sounding[side] && !counted[side] {
						unannounced, counted[side] = unannounced+1, true
					}
				}
			}
		}
		t.Logf("clip %v: %d coches de 4 s, %d sin anunciar, %d falsos, %d repetidos, amarilla máx %v",
			clip, cars, unannounced, falseStarts, repeated, yellowWorst)
		if cars < 100 || unannounced != 0 || falseStarts != 0 || repeated != 0 {
			t.Error("tráfico", clip)
		}
	}
}
