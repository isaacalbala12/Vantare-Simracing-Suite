package engineer

import (
	"fmt"
	"math"
	"slices"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/flows"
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
	LapCompleted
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
)

type intentSpec struct {
	key      string
	priority uint8
	ttl      time.Duration
	text     [4]string // es, en, it, pt-BR
}

var intents = [...]intentSpec{
	PitEntry:         {"pitstops.entry", 0, 10 * time.Second, [4]string{"Entrando en boxes", "Entering the pits", "Ingresso ai box", "Entrando nos boxes"}},
	PitExit:          {"pitstops.exit", 0, 10 * time.Second, [4]string{"Saliendo de boxes", "Leaving the pits", "Uscita dai box", "Saindo dos boxes"}},
	LapCompleted:     {"laps.completed", 0, 10 * time.Second, [4]string{"Vuelta completada", "Lap completed", "Giro completato", "Volta concluída"}},
	FuelOne:          {"fuel.low_1l", 1, 20 * time.Second, [4]string{"Queda un litro", "One litre remaining", "Rimane un litro", "Resta um litro"}},
	FuelTwo:          {"fuel.low_2l", 1, 25 * time.Second, [4]string{"Quedan dos litros", "Two litres remaining", "Rimangono due litri", "Restam dois litros"}},
	FuelHalf:         {"fuel.low_half_tank", 1, 30 * time.Second, [4]string{"Queda medio depósito", "Half a tank remaining", "Rimane metà serbatoio", "Resta meio tanque"}},
	Yellow:           {"flags.yellow", 2, 10 * time.Second, [4]string{"Bandera amarilla", "Yellow flag", "Bandiera gialla", "Bandeira amarela"}},
	Blue:             {"flags.blue", 2, 10 * time.Second, [4]string{"Bandera azul", "Blue flag", "Bandiera blu", "Bandeira azul"}},
	CarLeft:          {"spotter.car_left", 3, 3 * time.Second, [4]string{"Coche a la izquierda", "Car left", "Auto a sinistra", "Carro à esquerda"}},
	CarRight:         {"spotter.car_right", 3, 3 * time.Second, [4]string{"Coche a la derecha", "Car right", "Auto a destra", "Carro à direita"}},
	ThreeWide:        {"spotter.three_wide", 3, 3 * time.Second, [4]string{"Tres coches en paralelo", "Three wide", "Tre auto affiancate", "Três carros lado a lado"}},
	EngageLimiter:    {"pitstops.engage_limiter", 2, 10 * time.Second, [4]string{"Activa el limitador de velocidad", "Engage the pit limiter", "Attiva il limitatore di velocità", "Ative o limitador de velocidade"}},
	DisengageLimiter: {"pitstops.disengage_limiter", 2, 10 * time.Second, [4]string{"Desactiva el limitador de velocidad", "Disengage the pit limiter", "Disattiva il limitatore di velocità", "Desative o limitador de velocidade"}},
}

// Intents es el catálogo completo.
var Intents = []Intent{PitEntry, PitExit, LapCompleted, FuelOne, FuelTwo, FuelHalf, Yellow, Blue, CarLeft, CarRight, ThreeWide, EngageLimiter, DisengageLimiter}

func (i Intent) Key() string          { return intents[i].key }
func (i Intent) Priority() uint8      { return intents[i].priority }
func (i Intent) TTL() time.Duration   { return intents[i].ttl }
func (i Intent) Text(l Locale) string { return intents[i].text[l] }
func (i Intent) spotter() bool        { return i == CarLeft || i == CarRight || i == ThreeWide }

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
}

func newMessage(intent Intent, locale Locale, snapshot *domain.Snapshot, now time.Duration) (Message, bool) {
	player := snapshot.State.Player
	if player == nil {
		return Message{}, false
	}
	expires := now + intent.TTL()
	if expires < now {
		expires = math.MaxInt64
	}
	return Message{intent, locale, snapshot.Sequence, subject{snapshot.Epoch, snapshot.State.Session.ID, player.Car}, now, expires}, true
}

func (m *Message) json() map[string]any {
	return map[string]any{
		"version": "vantare.radio.v1", "id": fmt.Sprintf("%d.%d.%s", m.subject.epoch, m.Sequence, m.Intent.Key()),
		"intent": m.Intent.Key(), "priority": m.Intent.Priority(), "locale": m.Locale.Code(),
		"text": m.Intent.Text(m.Locale), "epoch": m.subject.epoch, "sequence": m.Sequence,
		"session": m.subject.session, "car": m.subject.car,
		"created_at_ms": m.CreatedAt.Milliseconds(), "expires_at_ms": m.ExpiresAt.Milliseconds(),
	}
}

// Queue es la cola única: coalesce por intención y sujeto, FIFO entre iguales y
// solo un aviso de seguridad interrumpe al que suena.
type Queue struct {
	pending []Message
	active  *Message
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

// next saca el siguiente; preempted pide parar el audio en curso.
func (q *Queue) next(now time.Duration) (message Message, preempted, ok bool) {
	q.discard(TraceExpired, func(m Message) bool { return m.ExpiresAt <= now })
	if q.active != nil && q.active.ExpiresAt <= now {
		q.finish()
	}
	best := -1
	for i := range q.pending {
		if best < 0 || q.pending[i].Intent.Priority() > q.pending[best].Intent.Priority() {
			best = i
		}
	}
	if best < 0 {
		return Message{}, false, false
	}
	if q.active != nil {
		if q.pending[best].Intent.Priority() != 3 || q.active.Intent.Priority() == 3 {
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

// refresh retira lo que perdió la evidencia; true si hay que parar el audio.
func (q *Queue) refresh(snapshot *domain.Snapshot) bool {
	q.discard(TraceOutdated, func(m Message) bool { return !m.isCurrent(snapshot) })
	stop := q.active != nil && !q.active.isCurrent(snapshot)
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
	flags            uint8
	spotter, limiter Intent
	limiterWarned    bool
	limiterWarnedAt  time.Duration
}

func (f *families) reset() { *f = families{} }

func (f *families) started(m *Message) {
	switch m.Intent {
	case FuelOne, FuelTwo, FuelHalf:
		f.fuel = m.Intent
	case EngageLimiter, DisengageLimiter:
		f.limiter, f.limiterWarned, f.limiterWarnedAt = m.Intent, true, m.CreatedAt
	case Yellow:
		f.flags |= 1
	case Blue:
		f.flags |= 2
	case CarLeft, CarRight, ThreeWide:
		f.spotter = m.Intent
	}
}

// evaluate devuelve los avisos nuevos y si hay que retirar lo presentado.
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
	var found []Intent
	car := snapshot.State.PlayerCar()
	if fact := applied.Fact; fact != nil && car != nil && fact.Cursor.Epoch == snapshot.Epoch &&
		fact.Sequence == snapshot.Sequence && fact.Session == snapshot.State.Session.ID &&
		fact.Kind.Tag == flows.FactLapCompleted && fact.Kind.Car == player.Car && car.Laps == domain.Reliable(fact.Kind.Completed) {
		found = append(found, LapCompleted)
	}
	if event := applied.Event; event != nil && car != nil && event.Cursor.Epoch == snapshot.Epoch &&
		event.Sequence == snapshot.Sequence && (subject{event.Cursor.Epoch, event.Session, event.Car}) == context &&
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
		if limiter != IntentNone && (!f.limiterWarned || now-f.limiterWarnedAt >= 30*time.Second) {
			found = append(found, limiter)
		}
	}
	if fuel := fuelIntent(snapshot); f.fuel != fuel {
		f.fuel = IntentNone
		if fuel != IntentNone {
			found = append(found, fuel)
		}
	}
	flags := activeFlags(snapshot)
	f.flags &= flags
	if flags&1 != 0 && f.flags&1 == 0 {
		found = append(found, Yellow)
	}
	if flags&2 != 0 && f.flags&2 == 0 {
		found = append(found, Blue)
	}
	if spotter := evaluateSpotter(snapshot, f.spotter); f.spotter != spotter {
		f.spotter = IntentNone
		if spotter != IntentNone {
			found = append(found, spotter)
		}
	}
	var messages []Message
	for _, intent := range found {
		if message, ok := newMessage(intent, locale, snapshot, now); ok {
			messages = append(messages, message)
		}
	}
	return messages, reset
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

func activeFlags(snapshot *domain.Snapshot) uint8 {
	flags, ok := reliable(snapshot.State.Flags)
	if !ok {
		return 0
	}
	var result uint8
	for _, flag := range flags {
		mine := flag.Scope.Tag == domain.FlagScopeSession || flag.Scope.Tag == domain.FlagScopeCar &&
			snapshot.State.Player != nil && flag.Scope.Car == snapshot.State.Player.Car
		if !mine {
			continue
		}
		switch flag.Kind.Tag {
		case domain.FlagKindYellow:
			result |= 1
		case domain.FlagKindBlue:
			result |= 2
		}
	}
	return result
}

// isCurrent indica que la foto aún sostiene el aviso.
func (m *Message) isCurrent(snapshot *domain.Snapshot) bool {
	player := snapshot.State.Player
	if snapshot.State.SourceState != domain.SourceStateLive || player == nil ||
		m.subject != (subject{snapshot.Epoch, snapshot.State.Session.ID, player.Car}) {
		return false
	}
	switch m.Intent {
	case LapCompleted:
		return m.Sequence == snapshot.Sequence
	case FuelOne, FuelTwo, FuelHalf:
		return fuelIntent(snapshot) == m.Intent
	case EngageLimiter, DisengageLimiter:
		return limiterIntent(snapshot) == m.Intent
	case Yellow:
		return activeFlags(snapshot)&1 != 0
	case Blue:
		return activeFlags(snapshot)&2 != 0
	case PitEntry, PitExit:
		car := snapshot.State.PlayerCar()
		return m.Sequence <= snapshot.Sequence && car != nil && car.InPits == domain.Reliable(m.Intent == PitEntry)
	}
	return m.Intent.spotter() && evaluateSpotter(snapshot, m.Intent) == m.Intent
}
