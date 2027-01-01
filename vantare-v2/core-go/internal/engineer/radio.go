package engineer

import (
	"fmt"
	"math"
	"slices"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
)

// MaxPending es la capacidad de la cola de avisos.
const MaxPending = 8

type Locale int

const (
	LocaleEs Locale = iota
	LocaleEn
	LocaleIt
	LocalePtBr
)

var localeCodes = [...]string{"es", "en", "it", "pt-BR"}

// Voces por defecto del producto; nunca se prueba otra ante una ausencia.
var localeVoices = [...]string{"ef_dora", "af_bella", "if_sara", "pf_dora"}

func (l Locale) Code() string  { return localeCodes[l] }
func (l Locale) Voice() string { return localeVoices[l] }

func ParseLocale(code string) (Locale, bool) {
	i := slices.Index(localeCodes[:], code)
	return Locale(max(i, 0)), i >= 0
}

type Intent int

const (
	IntentNone Intent = iota
	PitEntry
	PitExit
	FuelOne
	FuelTwo
	FuelHalf
	Yellow
	Blue
	CarLeft
	CarRight
	ThreeWide
	EngageLimiter
	DisengageLimiter
	// RadioCheck es la prueba de voz que pide el Hub: no es un aviso de carrera.
	RadioCheck
	// Desde aquí, los de Extra: aún sin grabar.
	StillThere
	ClearLeft
	ClearRight
	ClearAll
	YellowSector1
	YellowSector2
	YellowSector3
	Green
	BlueRepeat
	Red
	Black
	SlowCar
	StoppedCar
	BoxNowOrNext
	BoxNextLap
	BoxThisLap
	BoxBox
	NoStopNeeded
	PitInFive
	PitInThree
	WindowOpens
	WindowLast      = WindowOpens + windowClipCount
	PitExitNoRefuel = WindowLast + windowClipCount
	FuelLaps5       = PitExitNoRefuel + 1
	FuelLaps3       = FuelLaps5 + 1
	FuelLaps2       = FuelLaps3 + 1
	FuelLaps1       = FuelLaps2 + 1
	EnergyLaps5     = FuelLaps1 + 1
	EnergyLaps3     = EnergyLaps5 + 1
	EnergyLaps2     = EnergyLaps3 + 1
	EnergyLaps1     = EnergyLaps2 + 1
	EnergyHalf      = EnergyLaps1 + 1
)

const (
	MissedEntry           = EnergyHalf + 1
	MissedEntryOneMoreLap = MissedEntry + 1
	MissedEntryNotEnough  = MissedEntryOneMoreLap + 1
)

type subject struct {
	epoch   uint64
	session domain.SessionID
	car     domain.CarID
}

// Message es un aviso; los tiempos son relativos al arranque del consumidor.
type Message struct {
	Intent    Intent
	Locale    Locale
	Sequence  uint64
	subject   subject
	CreatedAt time.Duration
	ExpiresAt time.Duration

	// Variant es la que toca, de 1 a Variants; 0, aún sin elegir o sin
	// variantes. Se gasta al sonar o salir escrita, no al elegirla.
	Variant uint8
	chosen  bool
	voiced  bool          // se eligió con la voz puesta, mirando los clips
	length  time.Duration // lo que tarda en decirse
	held    TraceReason   // lo último que lo hizo esperar; solo para mirarlo
	// lengths es lo que tarda cada variante con clip; 0, no está.
	lengths [Variants]time.Duration
	waiting bool // espera hueco desde since
	since   time.Duration
	// deadline es cuándo caducaba antes de empezar a decirse.
	deadline          time.Duration
	stopLap, stopLast uint32       // vuelta en curso y última segura al encolar
	target            domain.CarID // el coche lento o parado del que habla
	// repeated: ya es la segunda vez; no hay tercera. onceClear: espera a que no
	// haya nadie al lado, sin caducar mientras siga siendo verdad.
	repeated, onceClear bool
}

// Text es el de la variante elegida.
func (m *Message) Text() string { return m.Intent.variantText(m.Locale, m.Variant) }

func newMessage(intent Intent, locale Locale, snapshot *domain.Snapshot, now time.Duration) (Message, bool) {
	player := snapshot.State.Player
	if player == nil {
		return Message{}, false
	}
	expires := now + intent.TTL()
	if expires < now {
		expires = math.MaxInt64
	}
	return Message{Intent: intent, Locale: locale, Sequence: snapshot.Sequence,
		subject: subject{snapshot.Epoch, snapshot.State.Session.ID, player.Car}, CreatedAt: now, ExpiresAt: expires}, true
}

func (m *Message) json() map[string]any {
	return map[string]any{
		"version": "vantare.radio.v1", "id": fmt.Sprintf("%d.%d.%s", m.subject.epoch, m.Sequence, m.Intent.Key()),
		"intent": m.Intent.Key(), "priority": m.Intent.Priority(), "locale": m.Locale.Code(),
		"text": m.Text(), "epoch": m.subject.epoch, "sequence": m.Sequence,
		"session": m.subject.session, "car": m.subject.car,
		"created_at_ms": m.CreatedAt.Milliseconds(), "expires_at_ms": m.ExpiresAt.Milliseconds(),
	}
}

// gate dice si un aviso pendiente puede empezar ahora.
type gate interface {
	allows(*Message, time.Duration) bool
	// current recibe una copia: así preguntar no reserva memoria.
	current(_ Message, _ *domain.Snapshot, sounding bool) bool
}

// Queue es la cola única: coalesce por intención y sujeto, FIFO entre iguales y
// solo un aviso de seguridad interrumpe al que suena.
type Queue struct {
	pending []Message
	active  *Message
	gate    gate                       // nil: todo sale
	drop    func(Message, TraceReason) // solo para carreras simuladas; nil = nadie mira
}

func (q *Queue) dropped(m Message, why TraceReason) {
	if q.drop != nil {
		q.drop(m, why)
	}
}

// discard retira de la cola lo que cumpla gone.
func (q *Queue) discard(why TraceReason, gone func(Message) bool) {
	q.pending = slices.DeleteFunc(q.pending, func(m Message) bool {
		if !gone(m) {
			return false
		}
		q.dropped(m, why)
		return true
	})
}

func (q *Queue) clear() {
	for _, m := range q.pending {
		q.dropped(m, TraceReset)
	}
	q.pending, q.active = q.pending[:0], nil
}
func (q *Queue) finish() { q.active = nil }

func (q *Queue) has(intent Intent, about subject) bool {
	for i := range q.pending {
		if p := &q.pending[i]; p.Intent == intent && p.subject == about {
			return true
		}
	}
	return false
}

func (q *Queue) waitingSide() bool {
	return slices.ContainsFunc(q.pending, func(m Message) bool { return m.Intent.beside() })
}

func (q *Queue) waitingFlag() bool {
	return slices.ContainsFunc(q.pending, func(m Message) bool { return m.Intent.flag() })
}

func (q *Queue) submit(message Message) bool {
	for i := range q.pending {
		if p := &q.pending[i]; p.Intent == message.Intent && p.subject == message.subject {
			if message.Sequence > p.Sequence {
				*p = message
			}
			return true
		}
	}
	if len(q.pending) == MaxPending {
		i := slices.IndexFunc(q.pending, func(p Message) bool { return p.Intent.Priority() < message.Intent.Priority() })
		if i < 0 {
			q.dropped(message, TraceFull)
			return false
		}
		q.dropped(q.pending[i], TraceFull)
		q.pending = slices.Delete(q.pending, i, i+1)
	}
	q.pending = append(q.pending, message)
	return true
}

// next saca el siguiente que pueda empezar; preempted pide parar el audio en
// curso. Lo que espera se queda hasta que pueda, deje de ser verdad o caduque.
func (q *Queue) next(now time.Duration) (message Message, preempted, ok bool) {
	q.discard(TraceExpired, func(m Message) bool { return m.ExpiresAt <= now })
	if q.active != nil && q.active.ExpiresAt <= now {
		q.finish()
	}
	best := -1
	for i := range q.pending {
		if (best < 0 || q.pending[i].Intent.Priority() > q.pending[best].Intent.Priority()) &&
			(q.gate == nil || q.gate.allows(&q.pending[i], now)) {
			best = i
		}
	}
	if best < 0 {
		return Message{}, false, false
	}
	if q.active != nil {
		if !preempts(q.pending[best].Intent, q.active.Intent) {
			return Message{}, false, false
		}
		preempted = true
	}
	message = q.pending[best]
	q.pending = slices.Delete(q.pending, best, best+1)
	active := message
	q.active = &active
	return message, preempted, true
}

// preempts: la seguridad corta lo que no lo es. Entre ellos no se cortan, salvo
// el coche al lado, que corta banderas y limitador.
//
// «Libre» y «sigue ahí» no cortan nada; y cuando son ellos los que suenan, no
// los corta la cola sino current, en cuanto dejan de ser verdad. La verde y el
// «sigue la azul» tampoco corren prisa: no cortan.
func preempts(next, sounding Intent) bool {
	if next.spotter() {
		return next.beside() && !sounding.spotter()
	}
	if sounding.windowAdvice() && next.flag() {
		return true
	}
	if sounding.stopAdvice() {
		return false
	}
	if next.stopAdvice() {
		return next != NoStopNeeded && intents[sounding].class != classSafety
	}
	return next != Green && next != BlueRepeat && intents[next].class == classSafety && intents[sounding].class != classSafety
}

func (q *Queue) stands(m Message, snapshot *domain.Snapshot, sounding bool) bool {
	if q.gate != nil {
		return q.gate.current(m, snapshot, sounding)
	}
	return m.isCurrent(snapshot)
}

// refresh retira lo que perdió la evidencia; true si hay que parar el audio.
func (q *Queue) refresh(snapshot *domain.Snapshot) bool {
	q.discard(TraceOutdated, func(m Message) bool { return !q.stands(m, snapshot, false) })
	stop := q.active != nil && !q.stands(*q.active, snapshot, true)
	if stop {
		q.finish()
	}
	return stop
}

// families recuerda qué condiciones estables ya se presentaron.
type families struct {
	context          subject
	hasContext       bool
	fuel             Intent
	flags            flagWatch
	spotter, limiter Intent
	// El límite de 30 s es de cada aviso de limitador: poner y quitar.
	limiterWarned   [2]bool
	limiterWarnedAt [2]time.Duration
	// fuelNow es el combustible que se puede decir; level y rising, para saber
	// si el depósito se está llenando.
	fuelNow Intent
	level   float64
	rising  bool
	// «Medio depósito» es un cruce, no un nivel: halfSeen, visto por encima de
	// la mitad rodando en pista; halfSaid, ya dicho de este depósito.
	halfSeen, halfSaid bool
	// side es la ocupación que se da por cierta y seenAt cuándo se vio entera.
	side   Intent
	seenAt time.Duration
	// raw es lo que dice la foto, sin aguantar huecos.
	raw Intent
	// moving: el spotter está encendido y aguanta hasta spotterOffMps.
	moving bool
	// Reutilizados en cada foto: un aviso retenido no reserva memoria.
	found []Intent
	out   []Message
	// can dice si un aviso de Extra se puede decir; nil = todos.
	can func(Intent) bool
}

func (f *families) reset() { *f = families{found: f.found, out: f.out, can: f.can} }

func (f *families) started(m *Message) {
	switch m.Intent {
	case FuelOne, FuelTwo, FuelHalf:
		f.fuel = m.Intent
		f.halfSaid = f.halfSaid || m.Intent == FuelHalf
	case EngageLimiter, DisengageLimiter:
		i := m.Intent - EngageLimiter
		f.limiter, f.limiterWarned[i], f.limiterWarnedAt[i] = m.Intent, true, m.CreatedAt
	case Yellow, YellowSector1, YellowSector2, YellowSector3, Green, Blue, BlueRepeat, Red, Black:
		f.flags.started(m)
	case CarLeft, CarRight, ThreeWide:
		f.spotter = m.Intent
	}
}

// evaluate devuelve los avisos nuevos y si hay que retirar lo presentado. La
// lista vale hasta la siguiente llamada.
func (f *families) evaluate(snapshot *domain.Snapshot, applied *Applied, locale Locale, now time.Duration) ([]Message, bool) {
	var context subject
	player := snapshot.State.Player
	live := player != nil && snapshot.State.SourceState == domain.SourceStateLive
	if live {
		context = subject{snapshot.Epoch, snapshot.State.Session.ID, player.Car}
	}
	reset := applied.Baseline || f.hasContext != live || f.context != context
	if reset {
		f.reset()
		f.context, f.hasContext = context, live
	}
	if !live {
		return nil, reset
	}
	found := f.found[:0]
	car := snapshot.State.PlayerCar()
	if event := applied.Event; event != nil && car != nil && event.Cursor.Epoch == snapshot.Epoch &&
		event.Sequence <= snapshot.Sequence && (subject{event.Cursor.Epoch, event.Session, event.Car}) == context &&
		car.InPits == domain.Reliable(event.InPits) {
		if event.InPits {
			found = append(found, PitEntry)
		} else {
			found = append(found, PitExit)
		}
	}
	// Condición actual de seguridad, no una transición; como mucho cada 30 s.
	if limiter := limiterIntent(snapshot); f.limiter != limiter {
		f.limiter = IntentNone
		if i := limiter - EngageLimiter; limiter != IntentNone && (!f.limiterWarned[i] || now-f.limiterWarnedAt[i] >= 30*time.Second) {
			found = append(found, limiter)
		}
	}
	if fuel := f.fuelState(snapshot); f.fuel != fuel {
		f.fuel = IntentNone
		if fuel != IntentNone && !(fuel == FuelHalf && f.halfSaid) {
			found = append(found, fuel)
		}
	}
	found = f.flags.evaluate(snapshot, now, f.can, found)
	if spotter := f.sideState(snapshot, now); f.spotter != spotter {
		f.spotter = IntentNone
		if spotter != IntentNone {
			found = append(found, spotter)
		}
	}
	messages := f.out[:0]
	for _, intent := range found {
		if message, ok := newMessage(intent, locale, snapshot, now); ok {
			messages = append(messages, message)
		}
	}
	f.found, f.out = found, messages
	return messages, reset
}

// Un hueco en los datos no es un coche que se va. ACC manda los rivales por UDP
// y el propio coche antes: con un rival pegado, el desfase lo saca del solape a
// ratos. En la captura simulada el hueco dura 50 ms con UDP cada 100 ms y hasta
// 200 ms con UDP cada 200 ms; medio segundo seguido sin verlo deja margen para
// un datagrama perdido y aún suena a «ya no está».
const spotterClear = 500 * time.Millisecond

// spotterFloor es la velocidad por debajo de la cual el spotter no mira.
func (f *families) spotterFloor() float64 {
	if f.moving {
		return spotterOffMps
	}
	return spotterOnMps
}

// sideState es la ocupación que se da por cierta. Lo nuevo vale al momento; lo
// que desaparece, cuando lleva spotterClear seguido sin verse. Sin datos para
// mirar (boxes, parado, sin señal), nada.
func (f *families) sideState(snapshot *domain.Snapshot, now time.Duration) Intent {
	f.moving = availability(snapshot, f.spotterFloor()) == ipc.SpotterReady
	if !f.moving {
		f.side, f.raw = IntentNone, IntentNone
		return IntentNone
	}
	seen := occupancy(snapshot, f.side, spotterOffMps)
	f.raw = seen
	lost := seen != f.side && (seen == IntentNone || f.side == ThreeWide)
	if !lost {
		f.side, f.seenAt = seen, now
	} else if now-f.seenAt >= spotterClear {
		f.side, f.seenAt = seen, now
	}
	return f.side
}

// fuelState es el combustible que se puede decir: en boxes ninguno, ni mientras
// el depósito sube y hasta que vuelva a bajar. El medio depósito, además, solo
// si se ha visto bajar desde más de la mitad sin pasar por boxes ni perder el
// dato: arrancar, volver de una pausa o salir de boxes ya por debajo no avisa.
// Dos litros y un litro sí: es quedarse sin gasolina de verdad.
func (f *families) fuelState(snapshot *domain.Snapshot) Intent {
	if player := snapshot.State.Player; player != nil {
		if level, ok := reliable(player.Fuel.LevelL); ok && finite(level) {
			// Menos de medio decilitro es ruido: la referencia no se mueve.
			switch {
			case f.level == 0:
				f.level = level
			case level > f.level+0.05:
				f.level, f.rising = level, true
			case level < f.level-0.05:
				f.level, f.rising = level, false
			}
		}
	}
	car := snapshot.State.PlayerCar()
	pits := car != nil && car.InPits == domain.Reliable(true)
	f.seeHalf(snapshot.State.Player, pits)
	f.fuelNow = fuelIntent(snapshot)
	if f.rising || pits || f.fuelNow == FuelHalf && !f.halfSeen {
		f.fuelNow = IntentNone
	}
	return f.fuelNow
}

// halfSlack son los litros por encima de la mitad que distinguen un repostaje
// del vaivén del combustible.
const halfSlack = 0.5

func (f *families) seeHalf(player *domain.Player, pits bool) {
	var level, capacity float64
	ok := false
	if player != nil {
		level, ok = reliable(player.Fuel.LevelL)
		capacity, _ = reliable(player.Fuel.CapacityL)
	}
	if ok && finite(level, capacity) && capacity > 0 && level > capacity/2+halfSlack {
		f.halfSaid = false
	}
	switch {
	case pits || !ok || !finite(level):
		f.halfSeen = false
	case finite(capacity) && capacity > 0 && level > capacity/2:
		f.halfSeen = true
	}
}

func finite(values ...float64) bool {
	for _, v := range values {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

func reliable[T any](q domain.Quality[T]) (T, bool) {
	return q.Value, q.Level == domain.QualityReliable
}

func limiterIntent(snapshot *domain.Snapshot) Intent {
	player, car := snapshot.State.Player, snapshot.State.PlayerCar()
	if player == nil || car == nil {
		return IntentNone
	}
	speed, ok := reliable(player.Telemetry.SpeedMps)
	if !ok || !finite(speed) || speed <= 5 || player.PitStopStopped == domain.Reliable(true) {
		return IntentNone
	}
	switch {
	case car.InPits == domain.Reliable(true) && player.PitLimiterActive == domain.Reliable(false):
		return EngageLimiter
	case car.InPits == domain.Reliable(false) && player.PitLimiterActive == domain.Reliable(true) && car.CurrentSector == domain.Reliable(uint8(0)):
		return DisengageLimiter
	}
	return IntentNone
}

func fuelIntent(snapshot *domain.Snapshot) Intent {
	player := snapshot.State.Player
	if player == nil {
		return IntentNone
	}
	litres, ok := reliable(player.Fuel.LevelL)
	switch {
	case !ok || !finite(litres) || litres <= 0:
		return IntentNone
	case litres <= 1:
		return FuelOne
	case litres <= 2:
		return FuelTwo
	}
	if capacity, ok := reliable(player.Fuel.CapacityL); ok && finite(capacity) && capacity > 0 && litres <= capacity/2 {
		return FuelHalf
	}
	return IntentNone
}

// same dice si la foto es del mismo coche en la misma sesión, en directo.
func (m *Message) same(snapshot *domain.Snapshot) bool {
	player := snapshot.State.Player
	return snapshot.State.SourceState == domain.SourceStateLive && player != nil &&
		m.subject == (subject{snapshot.Epoch, snapshot.State.Session.ID, player.Car})
}

// isCurrent indica que la foto aún sostiene el aviso.
func (m *Message) isCurrent(snapshot *domain.Snapshot) bool {
	if !m.same(snapshot) {
		return false
	}
	switch m.Intent {
	case FuelOne, FuelTwo, FuelHalf:
		return fuelIntent(snapshot) == m.Intent
	case EngageLimiter, DisengageLimiter:
		return limiterIntent(snapshot) == m.Intent
	case Yellow, YellowSector1, YellowSector2, YellowSector3:
		target, ok := yellowTarget(snapshot, nil)
		return ok && target == m.Intent
	case Green:
		target, ok := yellowTarget(snapshot, nil)
		return ok && target == IntentNone && !anyYellow(snapshot) && snapshot.State.Session.GamePhase != domain.PhaseFullCourseYellow &&
			!hasFlag(snapshot, domain.FlagKindRed) && !hasFlag(snapshot, domain.FlagKindCheckered)
	case Blue, BlueRepeat:
		return hasFlag(snapshot, domain.FlagKindBlue)
	case Red:
		return hasFlag(snapshot, domain.FlagKindRed)
	case Black:
		return hasFlag(snapshot, domain.FlagKindBlack)
	case PitEntry, PitExit, PitExitNoRefuel:
		car := snapshot.State.PlayerCar()
		return m.Sequence <= snapshot.Sequence && car != nil && car.InPits == domain.Reliable(m.Intent == PitEntry) &&
			(m.Intent != PitExitNoRefuel || refuelRace(snapshot, car))
	}
	return m.Intent.beside() && evaluateSpotter(snapshot, m.Intent) == m.Intent
}
