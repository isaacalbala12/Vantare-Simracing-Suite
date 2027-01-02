package engineer

import (
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
)

const (
	// HistoryLimit es cuántas entregas se publican.
	HistoryLimit = 64
	staleAfter   = 500 * time.Millisecond
	// textTime es lo que se le supone a un aviso que sale solo escrito.
	textTime = 2 * time.Second
	// Lo que no corre prisa espera un hueco donde quepa como mucho straightWait,
	// o hasta que le queden lastCall de vida; entonces sale en cuanto no se esté
	// frenando. lastCall es más que la frenada más larga.
	straightWait = 7 * time.Second
	lastCall     = 4 * time.Second
	// stuckBrake es más que cualquier frenada: pasado el plazo de una frase, un
	// freno pisado tanto seguido es un pie que descansa y no la retiene.
	stuckBrake = 5 * time.Second
	// calm es lo que se espera sin nadie al lado para repetir una bandera o el
	// limitador: con un coche que entra y sale, repetir al instante sería cortarla
	// otra vez.
	calm = time.Second
	// spotterGrace: recién empezado no se ha entendido nada (40 ms son canal
	// abierto) y un coche al lado sí se corta por otro. Después se deja acabar.
	spotterGrace = 200 * time.Millisecond
)

// DefaultSettings son los ajustes sin documento: apagado.
func DefaultSettings() ipc.EngineerSettings2 {
	v1 := ipc.DefaultEngineerSettings()
	v1.Voice = true
	return v1.V2()
}

// Radio reúne selección, texto y voz. No es segura entre goroutines y su E/S no
// ocurre en la adquisición.
type Radio struct {
	settings        ipc.EngineerSettings2
	clipsConfigured bool
	voiceError      string
	lastMessage     *ipc.EngineerMessage
	families        families
	queue           Queue
	voice           speaker
	locale          Locale
	revision        *[2]uint64
	latestAt        time.Duration
	sourceStale     bool
	presentation    *Message
	connection      ipc.EngineerConnection
	telemetryPlayer bool
	spotter         ipc.Spotter
	history         []ipc.Delivery
	deliveryID      uint64
	evicted         uint64
	activeDelivery  uint64 // 0: nada suena
	instanceMs      uint64
	log             *historyLog // nil: sin historial en disco
	moment          moment      // de la última foto
	activeKey       sessionKey  // sesión del aviso que suena
	muted           bool        // por la tecla; solo en memoria
	session         sessionKey  // la última vista en marcha
	decks           decks
	straight        straight
	momentFloor     uint8 // lo que pide la pista según la última foto
	clock           finalClock
	fighting        bool // y si es por una pelea
	onBrake         bool // el piloto va frenando ahora
	brakeSince      time.Duration
	soundingAt      time.Duration // cuándo empezó el que suena
	soundingFor     time.Duration // y lo que dura
	// soundingTrue: lo que suena sigue siendo verdad en la última foto.
	soundingTrue bool
	badClips     map[string]bool
	badNews      string        // el clip roto recién visto, para el siguiente aviso
	besideAt     time.Duration // la última vez que hubo alguien al lado
	beside       bool          // y si lo ha habido
	marks        marks
	race         raceWatch
	heard        heard         // lo último oído de los lados
	alongside    alongside     // de qué lados se puede decir «libre»
	stillAt      time.Duration // cuándo toca «sigue ahí»; 0, todavía no
	startSide    Intent        // los lados al empezar el que suena
	stop         stopWatch
	pitEntry     pitEntryWatch
	pitDisk      *pitEntryDisk
	stopSubject  subject
	refuel       pitRefuel
	practice     practiceFuel
	road         road // coches lentos y parados delante
	// voiced recuerda qué avisos de Extra tienen voz: 0 sin mirar, 1 sí, 2 no.
	voiced   [len(intents)]uint8
	trace    func(Trace) // solo para carreras simuladas; nil = nadie mira
	sounding Message     // el que suena, mientras activeDelivery != 0
}

// ToggleMute calla o devuelve la voz. Callar corta lo que suene; los avisos
// siguen saliendo escritos.
func (r *Radio) ToggleMute() error {
	r.muted = !r.muted
	if !r.muted {
		return nil
	}
	if r.activeDelivery != 0 {
		r.queue.finish()
	}
	return r.cancelAudio(TraceMuted)
}

// KeepHistory guarda en dir un archivo por sesión; stop espera, con tope, a que
// salga lo pendiente. Se llama antes de la primera foto.
func (r *Radio) KeepHistory(dir string) (stop func()) {
	log := startHistory(dir)
	r.log = log
	return func() {
		r.log = nil
		log.close()
	}
}

func nowMs() uint64 { return uint64(max(time.Now().UnixMilli(), 0)) }

// NewRadio prepara la radio; clips "" la deja sin voz.
func NewRadio(locale Locale, clips string) (*Radio, error) {
	voice, err := newVoice(clips)
	if err != nil {
		return nil, err
	}
	settings := DefaultSettings()
	settings.Locale = locale.Code()
	if clips == "" {
		settings.Volume = 0
	}
	r := &Radio{settings: settings, clipsConfigured: clips != "", voice: voice, locale: locale,
		connection: ipc.EngineerConnectionWaiting, spotter: ipc.SpotterWaitingSource, instanceMs: nowMs(),
		decks: newDecks(uint64(time.Now().UnixNano()))}
	r.queue.gate, r.families.can = r, r.can
	return r, nil
}

// Seed fija el orden de las variantes: la misma semilla, la misma carrera.
func (r *Radio) Seed(seed uint64) { r.decks = newDecks(seed) }

func (r *Radio) voiceOn() bool { return r.settings.Volume > 0 && !r.muted && r.clipsConfigured }

// can dice si un aviso de Extra se puede decir: solo en español y, con la voz
// puesta, si tiene algún clip. Si no, ni suena ni sale escrito.
func (r *Radio) can(intent Intent) bool {
	if intent <= RadioCheck {
		return true
	}
	if r.locale != LocaleEs {
		return false
	}
	// Solo sin voz pedida sale todo escrito; silenciada, no.
	if r.settings.Volume == 0 || !r.clipsConfigured {
		return !intent.requiresClip()
	}
	if r.voiced[intent] == 0 {
		r.voiced[intent] = 2
		for v := uint8(1); v <= intent.Takes(); v++ {
			if _, err := r.voice.clip(LocaleEs, intent, v); err == nil {
				r.voiced[intent] = 1
				break
			}
		}
	}
	return r.voiced[intent] == 1
}

// prepare elige la variante que toca a un aviso, sin gastarla. De los de
// seguridad no se lee ningún clip: salen al momento y su duración no se mira.
func (r *Radio) prepare(m *Message) {
	voiced := r.voiceOn()
	if m.chosen && m.voiced == voiced {
		return
	}
	m.chosen, m.voiced, m.Variant, m.length, m.lengths = true, voiced, 0, textTime, [Variants]time.Duration{}
	if m.Locale == LocaleEs && intents[m.Intent].class == classSafety {
		m.Variant, _ = r.pick(m.Intent, voiced && m.Intent.stopAdvice())
	} else if m.Locale == LocaleEs {
		var length time.Duration
		if m.Variant, length = r.pick(m.Intent, voiced); length > 0 {
			m.length = length
		}
		// Se miden todas una vez: esperando no se vuelve a tocar el disco.
		for v := uint8(1); voiced && v <= m.Intent.Takes(); v++ {
			if length, err := r.voice.clip(LocaleEs, m.Intent, v); err == nil {
				m.lengths[v-1] = length
			}
		}
	}
}

// pick es la variante que viene en la baraja. Mirando los clips salta las que no
// lo tienen y da lo que tarda; si no queda ninguna, da una para escribirla.
func (r *Radio) pick(intent Intent, clips bool) (uint8, time.Duration) {
	for skip := uint8(0); ; {
		variant, ok := r.decks.peek(intent, skip)
		if !ok {
			variant, _ = r.decks.peek(intent, 0)
			return variant, 0
		}
		if !clips {
			return variant, 0
		}
		length, err := r.voice.clip(LocaleEs, intent, variant)
		if err == nil {
			return variant, length
		}
		r.badClip(intent, variant, err)
		skip |= 1 << variant
	}
}

// badClip apunta una vez un clip que está y no vale. Que falte no se apunta.
func (r *Radio) badClip(intent Intent, variant uint8, err error) {
	name, _ := clipName(LocaleEs, intent, variant)
	if errorKind(err) == "NotFound" || r.badClips[name] {
		return
	}
	if r.badClips == nil {
		r.badClips = map[string]bool{}
	}
	r.badClips[name] = true
	r.badNews = fmt.Sprintf("voz %s: %v", name, err)
	fmt.Fprintln(os.Stderr, "Engineer:", r.badNews)
}

// play toca la variante del aviso; si su clip falta o está roto, prueba otra y
// deja en el aviso la que suena. Un fallo que no es del clip no se reintenta.
func (r *Radio) play(m *Message, now time.Duration) (bool, error) {
	for skip := uint8(0); ; {
		played, err := r.voice.play(m.Locale, m.Intent, m.Variant, r.settings.Volume, r.settings.RadioEffect, now)
		if err == nil || errorKind(err) == "Other" {
			return played, err
		}
		r.badClip(m.Intent, m.Variant, err)
		skip |= 1 << m.Variant
		variant, ok := r.decks.peek(m.Intent, skip)
		if !ok {
			return false, err
		}
		m.Variant = variant
	}
}

// requeue devuelve a la cola, una sola vez, lo que se ha cortado antes de
// entenderse. Gasolina y boxes, con la vida que les quedaba. Banderas y
// limitador no caducan mientras sigan siendo verdad: suenan al despejarse. Un
// coche al lado no se repite: se vuelve a mirar.
func (r *Radio) requeue(now time.Duration) {
	m := r.sounding
	if r.activeDelivery == 0 || m.Intent.spotter() || m.Intent.requiresClip() || m.repeated || !r.soundingTrue || (now-r.soundingAt)*2 >= r.soundingFor {
		return
	}
	m.repeated = true
	switch {
	case intents[m.Intent].class == classSafety:
		m.onceClear, m.ExpiresAt = true, math.MaxInt64
	case m.deadline <= now:
		return
	default:
		m.ExpiresAt = m.deadline
	}
	r.queue.submit(m)
}

// allows se pregunta al ir a hablar, no al encolar: nivel, pelea y recta. La
// seguridad sale siempre.
func (r *Radio) allows(m *Message, now time.Duration) bool {
	class := intents[m.Intent].class
	// Si un aviso de lado está esperando la foto, nada se le cuela (ni seguridad,
	// ni gasolina, ni boxes): lo cortaría a los 50 ms. La espera dura lo que se
	// aguante el hueco, spotterClear, más las fotos que falten: se han medido
	// 715 ms. Luego, o vuelve el coche o ese aviso se cae.
	if !m.Intent.spotter() && r.families.seenAt < r.latestAt && r.queue.waitingSide() {
		return false
	}
	// Con una bandera esperando, ni «libre» ni «sigue ahí».
	if (m.Intent.clears() || m.Intent == StillThere) && r.queue.waitingFlag() {
		return false
	}
	// Un coche que acaba de desaparecer cuenta como presente medio segundo, para
	// no rearmar el aviso; pero empezar a decirlo entonces sería decir algo falso.
	if (m.Intent.beside() || m.Intent == StillThere) && r.families.seenAt < r.latestAt {
		return false
	}
	// «Libre» se vuelve a mirar en la última foto justo antes de sonar.
	if m.Intent.clears() && r.clearDue(r.latestAt) != m.Intent {
		return false
	}
	if m.Intent.stopAdvice() {
		return r.voiceOn() && r.families.side == IntentNone
	}
	if class == classSafety {
		return !m.onceClear || r.families.side == IntentNone && (!r.beside || now-r.besideAt >= calm)
	}
	switch {
	case class < levelFloor(r.settings.Chatter):
		m.held = TraceLevel
		return false
	case class < r.momentFloor:
		m.held = TraceMoment
		if r.fighting {
			m.held = TraceFight
		}
		return false
	}
	if (m.Intent == PitExitNoRefuel || m.Intent.fuelEnergy()) && !r.voiceOn() ||
		m.Intent.windowAdvice() && (!r.voiceOn() || r.families.side != IntentNone || r.queue.waitingFlag()) {
		return false
	}
	// Nunca se empieza frenando, ni escrito ni sin mapa; salvo el pie que
	// descansa en el freno, cuando ya ha pasado su plazo.
	due := m.ExpiresAt-now <= lastCall || m.waiting && now-m.since >= straightWait
	if m.Intent.windowAdvice() {
		// El plazo de un aviso de ventana no autoriza a hablar en curva.
		due = false
		if !r.straight.mapped() || r.straight.speed < walkingMps {
			return r.hold(m, now)
		}
	}
	if r.onBrake && !(due && now-r.brakeSince >= stuckBrake) {
		return r.hold(m, now)
	}
	if !r.straight.mapped() {
		return true
	}
	r.prepare(m)
	switch {
	case due:
		// Mejor en curva que callado; de las que quedan, la más corta.
		r.shortest(m)
		return true
	case r.straight.fits(m.length, now):
		return true
	}
	// Antes que esperar, otra de la tanda que sí quepa.
	left, n := r.decks.left(m.Intent)
	for _, v := range left[:n] {
		if length := m.lengths[v-1]; length > 0 && r.straight.fits(length, now) {
			m.Variant, m.length = v, length
			return true
		}
	}
	return r.hold(m, now)
}

func (r *Radio) hold(m *Message, now time.Duration) bool {
	if !m.waiting {
		m.waiting, m.since = true, now
	}
	m.held = TraceStraight
	return false
}

func (r *Radio) shortest(m *Message) {
	left, n := r.decks.left(m.Intent)
	for _, v := range left[:n] {
		if length := m.lengths[v-1]; length > 0 && length < m.length {
			m.Variant, m.length = v, length
		}
	}
}

// current dice si la foto sigue sosteniendo un aviso. El coche al lado y el
// combustible tienen memoria: mandan ellas, no la foto suelta.
//
// Lo que ya suena se acaba aunque deje de ser verdad: media palabra no informa.
// Solo lo corta un coche al lado, o lo que vacía la radio entera. A «libre» y a
// «sigue ahí» los corta cualquier cambio en los lados: el aviso nuevo no espera.
func (r *Radio) current(m Message, snapshot *domain.Snapshot, sounding bool) bool {
	switch {
	case sounding && m.Intent.clears():
		// Despacio o en boxes ya no se mira: silencio.
		return r.families.moving && !r.taken(m.Intent)
	case sounding && m.Intent == StillThere:
		return r.families.side == r.startSide
	case sounding && m.Intent.windowAdvice():
		return r.stop.window.last != 0
	case sounding:
		return !r.replaced(m)
	case m.Intent.clears():
		return m.same(snapshot) && r.clearDue(r.latestAt) == m.Intent
	case m.Intent == StillThere:
		return m.same(snapshot) && r.families.side != IntentNone && r.heard.still(r.families.side)
	case m.Intent.beside():
		return m.same(snapshot) && r.families.side == m.Intent
	case m.Intent.fuel():
		return m.same(snapshot) && r.families.fuelNow == m.Intent && !r.practice.silenceLitre(m.Intent) && !r.stop.silenceLitre(m.Intent) &&
			!(m.Intent == FuelHalf && r.practice.silenceHalf(snapshot, r.can, r.fuelPracticeOn()))
	}
	return r.holds(m, snapshot)
}

// holds es isCurrent para lo que además depende de lo que la radio recuerda.
func (r *Radio) holds(m Message, snapshot *domain.Snapshot) bool {
	switch {
	case m.Intent.fuelEnergy():
		return m.same(snapshot) && r.practice.holds(m, snapshot)
	case m.Intent == MissedEntryOneMoreLap || m.Intent == MissedEntryNotEnough:
		return m.same(snapshot) && m.stopLap == r.stop.missed.followLap && r.stop.missedFollowup(r.latestAt) == m.Intent
	case m.Intent.stopAdvice():
		return m.same(snapshot) && r.stopDue(m.Intent) && (m.Intent == NoStopNeeded ||
			m.stopLap == r.stop.targetLap(m.Intent) && m.stopLast == r.stop.last)
	case m.Intent.windowAdvice():
		return m.same(snapshot) && r.stop.windowDue(r.latestAt) == m.Intent &&
			m.stopLap == r.stop.lap && m.stopLast == r.stop.window.last
	case m.Intent.hazard():
		return m.same(snapshot) && r.road.still(snapshot, m.target)
	case m.Intent == Yellow || m.Intent == YellowSector1 || m.Intent == YellowSector2 || m.Intent == YellowSector3:
		// Sin voz para la del sector, lo que sostiene la general es otra cosa.
		target, ok := yellowTarget(snapshot, r.can)
		return m.same(snapshot) && ok && target == m.Intent
	}
	return m.isCurrent(snapshot)
}

func (r *Radio) hearing(intent Intent) bool {
	return r.activeDelivery != 0 && r.sounding.Intent == intent
}

// replaced dice si hay ya otro estado de los lados y el aviso que suena acaba de
// empezar: no se le ha entendido nada y sale el nuevo. Después se deja acabar y
// el nuevo va detrás.
func (r *Radio) replaced(m Message) bool {
	return m.Intent.beside() && r.hearing(m.Intent) && r.families.side != IntentNone &&
		r.families.side != m.Intent && r.latestAt-r.soundingAt < spotterGrace
}

// shown dice si el texto de un aviso que ya no suena sigue siendo verdad.
func (r *Radio) shown(m Message, snapshot *domain.Snapshot) bool {
	switch {
	case m.Intent.clears():
		return m.same(snapshot) && !r.taken(m.Intent)
	case m.Intent == StillThere:
		return m.same(snapshot) && r.families.side != IntentNone
	case m.Intent.beside():
		return m.same(snapshot) && r.families.side == m.Intent
	}
	return r.holds(m, snapshot)
}

// heardNow apunta lo que el piloto ya ha oído entero, o leído si no hay voz.
func (r *Radio) heardNow(m *Message, since time.Duration) {
	switch {
	case m.Intent.beside():
		r.heard.say(m.Intent, since)
		r.alongside.told(m.Intent)
	case m.Intent.clears():
		r.alongside.closed(m.Intent)
	case m.Intent.fuelEnergy():
		// Ya marcado en started; evita caer en stop.heard.
	case m.Intent.requiresClip():
		r.stop.heard(m)
		if r.stop.ordered {
			r.queue.discard(TraceOutdated, func(q Message) bool { return r.stop.silenceLitre(q.Intent) })
		}
	default:
		r.families.flags.heard(m.Intent)
	}
}

// taken dice si un «libre» ya es falso: alguien al lado, o cerca en un lado
// que da por libre.
func (r *Radio) taken(clear Intent) bool {
	for side, claimed := range sides(clear) {
		if claimed && r.alongside.busy[side] {
			return true
		}
	}
	return r.families.side != IntentNone
}

// clearDue es el «libre» que toca. Con un coche al otro lado no hay ninguno: se
// dice ese.
func (r *Radio) clearDue(now time.Duration) Intent {
	if r.families.side != IntentNone {
		return IntentNone
	}
	return r.alongside.clear(now)
}

// side son los avisos de los lados que no salen de un cambio: «libre» y «sigue
// ahí».
func (r *Radio) side(snapshot *domain.Snapshot, now time.Duration) (Message, bool) {
	intent := r.clearDue(now)
	if intent == IntentNone {
		if side := r.families.side; side == IntentNone || r.stillAt == 0 || now < r.stillAt || !r.heard.still(side) ||
			r.activeDelivery != 0 && r.sounding.Intent.spotter() {
			return Message{}, false
		}
		intent = StillThere
	}
	if !r.can(intent) {
		return Message{}, false
	}
	return newMessage(intent, r.locale, snapshot, now)
}

// Configure aplica ajustes nuevos retirando antes la cola y la voz anteriores.
func (r *Radio) Configure(settings ipc.EngineerSettings2) (bool, error) {
	if err := settings.Validate(); err != nil {
		return false, err
	}
	if r.settings == settings {
		return false, nil
	}
	if err := r.Clear(); err != nil {
		return false, err
	}
	r.locale, _ = ParseLocale(settings.Locale)
	r.settings, r.connection, r.voiceError = settings, ipc.EngineerConnectionWaiting, ""
	if !r.spotterOn() {
		r.spotter = ipc.SpotterDisabled
	}
	return true, nil
}

// LastMessage es histórico, no una presentación vigente.
func (r *Radio) LastMessage() *ipc.EngineerMessage { return r.lastMessage }

// VoiceError es el último fallo de voz.
func (r *Radio) VoiceError() string { return r.voiceError }

// Clear retira cola, presentación y audio.
func (r *Radio) Clear() error {
	r.stop, r.stopSubject, r.practice = stopWatch{}, subject{}, practiceFuel{}
	return r.clear()
}

func (r *Radio) clear() error {
	r.refuel = pitRefuel{}
	r.queue.clear()
	r.families.reset()
	r.straight.cut()
	r.momentFloor, r.fighting, r.onBrake = classCompany, false, false
	r.forgetSides()
	r.road.forget()
	r.voiced = [len(intents)]uint8{}
	r.presentation = nil
	r.connection, r.telemetryPlayer = ipc.EngineerConnectionDisconnected, false
	r.spotter = ipc.SpotterDisabled
	if r.spotterOn() {
		r.spotter = ipc.SpotterWaitingSource
	}
	return r.cancelAudio(TraceReset)
}

func (r *Radio) forgetSides() {
	r.heard, r.stillAt = heard{}, 0
	r.alongside.forget()
}

func (r *Radio) finishAudio(outcome ipc.AudioOutcome) {
	if i := slices.IndexFunc(r.history, func(d ipc.Delivery) bool { return d.ID == r.activeDelivery }); i >= 0 {
		r.history[i].Audio = outcome
	}
	if r.log != nil && r.activeDelivery != 0 {
		r.log.put(historyEntry{key: r.activeKey, line: HistoryLine{Kind: "audio", ID: r.activeDelivery, Audio: outcome}})
	}
	r.activeDelivery = 0
}

func (r *Radio) cancelAudio(why TraceReason) error {
	if err := r.voice.stop(); err != nil {
		return err
	}
	// Cortado, por tarde que sea, no cuenta como oído ni como dicho: repetir es
	// aceptable, callar un coche no.
	if r.activeDelivery != 0 && r.sounding.Intent.beside() {
		r.heard.forget()
		r.families.spotter = IntentNone
	}
	if r.activeDelivery != 0 {
		r.traceActive(TraceCut, why)
	}
	r.finishAudio(ipc.AudioOutcomeCancelled)
	return nil
}

func (r *Radio) record(m *Message, audio ipc.AudioOutcome) {
	message := ipc.EngineerMessage{Epoch: m.subject.epoch, Sequence: m.Sequence, Intent: m.Intent.Key(),
		Locale: m.Locale.Code(), Text: m.Text()}
	r.lastMessage = &message
	r.deliveryID++
	if len(r.history) == HistoryLimit {
		r.history = slices.Delete(r.history, 0, 1)
		r.evicted++
	}
	r.history = append(r.history, ipc.Delivery{ID: r.deliveryID, Message: message, TextEmitted: true, Audio: audio, SelectedAtMs: nowMs()})
	if r.log == nil {
		return
	}
	key := sessionKey{m.subject.epoch, m.subject.session}
	entry := historyEntry{key: key, header: HistoryLine{AtMs: nowMs()}, line: HistoryLine{Kind: "alert", ID: r.deliveryID,
		Intent: message.Intent, Locale: message.Locale, Text: message.Text, Audio: audio,
		Muted: r.muted && audio == ipc.AudioOutcomeDisabled}}
	if now := r.moment; now.key == key {
		entry.header.Track, entry.header.Type, entry.header.ClockS = now.track, now.kind, now.clock
		entry.line.ClockS, entry.line.Laps = now.clock, now.laps
	}
	r.log.put(entry)
}

// Status es la foto publicable; assets dice qué idiomas tienen el pack completo.
func (r *Radio) Status(heartbeatMs uint64, assets map[string]bool) ipc.EngineerRuntimeStatus {
	voices := make([]ipc.CachedVoice, len(localeCodes))
	for i, code := range localeCodes {
		voices[i] = ipc.CachedVoice{Locale: code, Voice: localeVoices[i], ClipsAvailable: assets[code]}
	}
	var epoch *uint64
	if r.revision != nil {
		value := r.revision[0]
		epoch = &value
	}
	var voiceError *string
	if r.voiceError != "" {
		value := r.voiceError
		voiceError = &value
	}
	return ipc.EngineerRuntimeStatus{
		InstanceMs: r.instanceMs, HeartbeatMs: heartbeatMs, Connection: r.connection, Epoch: epoch,
		TelemetryPlayerAvailable: r.telemetryPlayer, Spotter: r.spotter,
		Voice: ipc.VoiceStatus{Engine: ipc.VoiceEngineCachedClipsWinmm, ClipsConfigured: r.clipsConfigured,
			SelectedVoice: r.locale.Voice(), CachedVoices: voices, Error: voiceError},
		Delivery: ipc.DeliveryStatus{Pending: uint(len(r.queue.pending)), Speaking: r.activeDelivery != 0,
			TextEnabled: r.settings.Enabled, VoiceRequested: r.settings.Volume > 0,
			History: append([]ipc.Delivery{}, r.history...), Evicted: r.evicted},
	}
}

func clearOutput(output io.Writer) error {
	_, err := io.WriteString(output, `{"version":"vantare.radio.status.v1","clear":true}`+"\n")
	return err
}

func (r *Radio) spotterOn() bool { return r.settings.Enabled && r.settings.Spotter }

func (r *Radio) fuelPracticeOn() bool {
	return r.settings.Enabled && r.settings.Families.Fuel && r.voiceOn()
}

// enabled dice si el piloto quiere ese aviso.
func (r *Radio) enabled(intent Intent) bool {
	if intent.fuelEnergy() {
		return r.settings.Families.Fuel
	}
	if intent.requiresClip() {
		return r.settings.Strategy
	}
	switch intent {
	case CarLeft, CarRight, ThreeWide, StillThere, ClearLeft, ClearRight, ClearAll:
		return r.settings.Spotter
	case FuelOne, FuelTwo, FuelHalf:
		return r.settings.Families.Fuel
	case Yellow, Blue, YellowSector1, YellowSector2, YellowSector3, Green, BlueRepeat, Red, Black, SlowCar, StoppedCar:
		return r.settings.Families.Flags
	case PitEntry, PitExit, EngageLimiter, DisengageLimiter:
		return r.settings.Families.Pitstops
	}
	return true
}

// Ingest evalúa una foto aceptada. Reentregar la misma no la rejuvenece.
func (r *Radio) Ingest(snapshot *domain.Snapshot, applied *Applied, now time.Duration, output io.Writer) error {
	revision := [2]uint64{snapshot.Epoch, snapshot.Sequence}
	fresh := r.revision == nil || *r.revision != revision
	if fresh {
		var about subject
		if car := snapshot.State.PlayerCar(); car != nil {
			about = subject{snapshot.Epoch, snapshot.State.Session.ID, car.ID}
		}
		if about != r.stopSubject {
			r.stop, r.stopSubject = stopWatch{}, about
		} else if now-r.latestAt > staleAfter {
			r.stop.interrupt()
			r.practice.interrupt()
			r.refuel = pitRefuel{}
			if about.session == 0 {
				r.stop = stopWatch{}
			}
		}
		r.marks.see(snapshot)
		r.revision, r.latestAt, r.sourceStale = &revision, now, false
		// Una sesión nueva empieza hablando.
		key := sessionKey{snapshot.Epoch, snapshot.State.Session.ID}
		if snapshot.State.SourceState == domain.SourceStateLive && key != r.session {
			r.session, r.muted = key, false
		}
		if r.log != nil && snapshot.State.SourceState == domain.SourceStateLive {
			current := momentOf(snapshot)
			// Ver una sesión ya escrita marca el reinicio sin esperar a un aviso.
			if current.key != r.moment.key {
				r.log.put(historyEntry{key: current.key, header: HistoryLine{ClockS: current.clock}})
			}
			r.moment = current
		}
	}
	if now-r.latestAt >= staleAfter {
		return r.Tick(now, output)
	}
	if fresh {
		if applied.Baseline {
			r.straight.cut()
		}
		track := r.pitEntry.track
		r.updatePitEntry(snapshot, now, applied.Baseline)
		if track != r.pitEntry.track {
			r.stop.passedEntryLap = 0
		}
		r.straight.observe(snapshot, now)
		r.road.observe(snapshot, now)
		r.race.see(snapshot, now)
		if on := braking(snapshot); on != r.onBrake {
			r.onBrake, r.brakeSince = on, now
		}
		r.momentFloor, r.fighting = classCompany, false
		if snapshot.State.SourceState == domain.SourceStateLive && snapshot.State.Player != nil {
			r.momentFloor, r.fighting = momentFloor(snapshot, r.straight.flying, r.clock.see(snapshot))
		}
	}
	// Un paso por boxes viejo no se dice, venga de donde venga.
	if event := applied.Event; event != nil && event.Cursor.Epoch == snapshot.Epoch && !r.marks.recent(event.Sequence, snapshot) {
		late := *applied
		late.Event = nil
		applied = &late
	}
	messages, reset := r.families.evaluate(snapshot, applied, r.locale, now)
	r.heard.see(r.families.raw, now)
	if r.families.side != IntentNone {
		r.besideAt, r.beside = now, true
	}
	if fresh {
		r.alongside.see(snapshot, r.families.moving, now)
	}
	if reset {
		r.stop.interrupt()
		r.practice.interrupt()
		r.refuel = pitRefuel{}
		if r.stopSubject.session == 0 {
			r.stop = stopWatch{}
		}
		r.queue.clear()
		// Solo lo oído: los tiempos de cada lado siguen, o el primer parpadeo
		// contaría como medio segundo libre.
		r.heard.forget()
		r.alongside.forget()
		r.stillAt = 0
	}
	if fresh || reset {
		r.stop.see(snapshot, now)
		r.stop.useEntry(snapshot, r.pitEntry.track.length, r.pitEntry.entry)
		if r.settings.Enabled && r.settings.Strategy && r.voiceOn() {
			r.stop.seeMissedEntry(snapshot, now, r.pitEntry.track.length, r.pitEntry.entry)
		} else {
			r.stop.missed.resetCrossing()
			r.stop.missed.followUntil = 0
		}
		r.practice.see(snapshot, r.can, r.fuelPracticeOn())
		if r.settings.Enabled && r.settings.Strategy && r.voiceOn() {
			r.refuel.see(snapshot)
		} else {
			r.refuel = pitRefuel{}
		}
	}
	// Lo que suena se acaba, pero si ha dejado de ser verdad no vuelve a la cola.
	if r.activeDelivery != 0 && !r.sounding.Intent.spotter() {
		r.soundingTrue = r.current(r.sounding, snapshot, false)
	}
	// El texto del que está sonando se queda con su audio.
	sounding := r.activeDelivery != 0 && r.presentation != nil
	if reset || !sounding && r.presentation != nil && !r.shown(*r.presentation, snapshot) {
		if reset {
			if err := r.cancelAudio(TraceReset); err != nil {
				return err
			}
		}
		r.presentation = nil
		if err := clearOutput(output); err != nil {
			return err
		}
	}
	if r.queue.refresh(snapshot) {
		if err := r.cancelAudio(TraceOutdated); err != nil {
			return err
		}
	}
	switch snapshot.State.SourceState {
	case domain.SourceStateLive, domain.SourceStatePaused:
		r.connection = ipc.EngineerConnectionLive
	case domain.SourceStateStale:
		r.connection = ipc.EngineerConnectionStale
	case domain.SourceStateLost:
		r.connection = ipc.EngineerConnectionDisconnected
	default:
		r.connection = ipc.EngineerConnectionWaiting
	}
	r.telemetryPlayer = snapshot.State.PlayerCar() != nil
	r.spotter = ipc.SpotterDisabled
	if r.spotterOn() {
		r.spotter = availability(snapshot, r.families.spotterFloor())
	}
	if message, ok := r.side(snapshot, now); ok {
		messages = append(messages, message)
	}
	if target, intent := r.road.ahead(snapshot, now); intent != IntentNone && r.can(intent) {
		if message, ok := newMessage(intent, r.locale, snapshot, now); ok {
			message.target = target
			messages = append(messages, message)
		}
	}
	if r.settings.Enabled && r.settings.Strategy && r.voiceOn() {
		if message, ok := r.stopMessage(snapshot, now); ok {
			messages = append(messages, message)
		}
	}
	if r.fuelPracticeOn() {
		messages = append(messages, r.practice.messages(snapshot, now, r.locale, r.can)...)
	}
	for _, message := range messages {
		if r.practice.silenceLitre(message.Intent) || r.stop.silenceLitre(message.Intent) ||
			message.Intent == FuelHalf && r.practice.silenceHalf(snapshot, r.can, r.fuelPracticeOn()) {
			continue
		}
		if message.Intent == PitExit && r.refuel.exit != 0 && applied.Event != nil &&
			applied.Event.Sequence > r.refuel.inside && applied.Event.Sequence <= r.refuel.exit && r.voiceOn() {
			if r.can(PitExitNoRefuel) {
				message.Intent = PitExitNoRefuel
			}
			r.refuel.exit = 0
		}
		// Una condición que sigue esperando conserva su edad: repetirla en cada
		// foto la volvería eterna. Cada paso por boxes sí es uno nuevo.
		if !r.settings.Enabled || !r.enabled(message.Intent) ||
			message.Intent != PitEntry && message.Intent != PitExit && r.queue.has(message.Intent, message.subject) {
			continue
		}
		// Con una bandera esperando, «sigue ahí» se salta el turno.
		if message.Intent == StillThere && r.queue.waitingFlag() {
			r.stillAt = now + stillAgain
			continue
		}
		// Lo que se está diciendo no se encola otra vez: un dato que parpadea a
		// media frase no la repite. Tampoco se da por dicho hasta que acabe: si lo
		// cortan antes, la siguiente foto lo vuelve a encolar.
		if r.hearing(message.Intent) {
			continue
		}
		// Lo de lado oído entero que sigue siendo verdad no se repite.
		if message.Intent.beside() && r.heard.still(message.Intent) {
			r.families.started(&message)
			continue
		}
		if !r.queue.submit(message) {
			if _, err := io.WriteString(output, `{"version":"vantare.radio.status.v1","radio":"saturated"}`+"\n"); err != nil {
				return err
			}
		}
	}
	return r.Tick(now, output)
}

// Tick caduca lo presentado, retira lo congelado y entrega lo pendiente.
func (r *Radio) Tick(now time.Duration, output io.Writer) error {
	if r.revision != nil && now-r.latestAt >= staleAfter {
		// Sin fotos solo puede sonar una prueba de voz: también hay que cerrarla.
		if r.sourceStale {
			if _, err := r.voice.tick(now); err != nil {
				return err
			}
		}
		if !r.sourceStale {
			r.stop.interrupt()
			r.practice.interrupt()
			if r.stopSubject.session == 0 {
				r.stop = stopWatch{}
			}
			if err := r.clear(); err != nil {
				return err
			}
			r.sourceStale, r.connection = true, ipc.EngineerConnectionStale
			return clearOutput(output)
		}
		return nil
	}
	if r.presentation != nil && r.presentation.ExpiresAt <= now {
		r.presentation = nil
		if err := clearOutput(output); err != nil {
			return err
		}
	}
	finished, err := r.voice.tick(now)
	if err != nil {
		return err
	}
	if finished {
		r.traceActive(TraceEnded, "")
		switch {
		case r.activeDelivery == 0:
		case r.sounding.Intent.spotter(), r.sounding.Intent.requiresClip():
			r.heardNow(&r.sounding, r.soundingAt)
		case r.soundingTrue:
			// Oído entero: lo que volvió a ser verdad mientras sonaba ya está dicho.
			r.families.started(&r.sounding)
			r.heardNow(&r.sounding, r.soundingAt)
		}
		r.queueMissedEntryFollowup(now)
		r.finishAudio(ipc.AudioOutcomeFinished)
		r.queue.finish()
	}
	// Sin clips los avisos visuales salen de inmediato, sin esperar un TTL como
	// si sonaran.
	for {
		message, preempted, ok := r.queue.next(now)
		if !ok {
			return nil
		}
		r.prepare(&message)
		// Su vida cuenta desde que se dice, aunque haya esperado.
		if message.deadline == 0 {
			message.deadline = message.ExpiresAt
		}
		switch {
		case message.onceClear:
			message.onceClear, message.ExpiresAt = false, now+message.Intent.TTL()
		case message.ExpiresAt < math.MaxInt64:
			message.ExpiresAt = max(message.ExpiresAt, now+message.Intent.TTL())
		}
		*r.queue.active = message
		if preempted {
			r.requeue(now)
			if err := r.cancelAudio(TracePreempted); err != nil {
				return err
			}
		}
		r.voiceError = ""
		played := false
		var playErr error
		switch {
		case r.settings.Volume == 0 || r.muted:
		case !r.clipsConfigured:
			playErr = clipError{"NotFound", "sin carpeta de clips; indicar --clips"}
		case message.Locale != LocaleEs:
			// Sin voz grabada en ese idioma: texto, y no es un fallo.
		default:
			played, playErr = r.play(&message, now)
			*r.queue.active = message
		}
		if r.badNews != "" {
			r.voiceError, r.badNews = r.badNews, ""
		}
		audio := ipc.AudioOutcomeDisabled
		switch {
		case playErr != nil:
			r.voiceError = fmt.Sprintf("voz %s: %v", message.Intent.Key(), playErr)
			audio = ipc.AudioOutcomeFailed
			if errorKind(playErr) == "NotFound" {
				audio = ipc.AudioOutcomeMissing
			}
		case played:
			audio = ipc.AudioOutcomeStarted
		case r.voiceOn() && message.Locale != LocaleEs:
			audio = ipc.AudioOutcomeUnavailable
		}
		if message.Intent.requiresClip() && !played {
			if playErr != nil {
				switch {
				case message.Intent.fuelEnergy():
					r.practice.markAudioFailed(message.Intent)
				case message.Intent != PitExitNoRefuel:
					r.stop.audioFailed(message.Intent, now)
				}
				fmt.Fprintln(os.Stderr, "Engineer:", r.voiceError)
			}
			r.queue.finish()
			continue
		}
		if played {
			delete(r.stop.audioFailures, message.Intent)
		}
		line := message.json()
		if playErr != nil {
			line["voice_error"] = errorKind(playErr)
		}
		line["voice"] = audio
		data, err := jsonx.Marshal(line)
		if err != nil {
			return err
		}
		if _, err := output.Write(append(data, '\n')); err != nil {
			return err
		}
		if message.Variant != 0 {
			r.decks.spend(message.Intent, message.Variant)
		}
		r.families.started(&message) // Confirmación visual, no acústica.
		if message.Intent == MissedEntry {
			r.stop.missed.followLap = message.stopLap
			r.stop.missed.followUntil = now + 2*MissedEntry.TTL()
		}
		if message.Intent.windowAdvice() {
			r.stop.window.started(message.Intent)
		}
		if message.Intent.fuelEnergy() {
			r.practice.started(&message)
		}
		// Sin voz, salir escrito es todo lo que se va a oír.
		if audio != ipc.AudioOutcomeStarted {
			r.heardNow(&message, now)
		}
		switch {
		case message.Intent == StillThere:
			r.stillAt = now + stillAgain
		case message.Intent.spotter():
			r.stillAt = now + stillFirst
		case message.Intent.hazard():
			r.road.say(message.target, message.Intent, now)
		}
		r.record(&message, audio)
		r.presentation = &message
		r.traceMessage(TraceStarted, message, "")
		if audio == ipc.AudioOutcomeStarted {
			// Lo que empieza a sonar de un lado deja viejo lo que se sabía: hasta
			// que acabe entero no hay nada oído.
			if message.Intent.beside() {
				r.heard.forget()
			}
			r.startSide = r.families.side
			r.sounding, r.soundingAt, r.soundingFor = message, now, message.length
			r.soundingTrue = true
			if intents[message.Intent].class == classSafety && !message.Intent.spotter() {
				// Solo el que suena: para saber si un coche al lado lo pisa antes de entenderse.
				if length, err := r.voice.clip(message.Locale, message.Intent, message.Variant); err == nil {
					r.soundingFor = min(length, message.Intent.TTL())
				}
			}
			r.activeDelivery, r.activeKey = r.deliveryID, sessionKey{message.subject.epoch, message.subject.session}
			return nil
		}
		r.queue.finish()
	}
}
