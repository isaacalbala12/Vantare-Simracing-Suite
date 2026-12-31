package engineer

import (
	"fmt"
	"io"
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
	trace           func(Trace) // solo para carreras simuladas; nil = nadie mira
	sounding        Message     // el que suena, mientras activeDelivery != 0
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
	return &Radio{settings: settings, clipsConfigured: clips != "", voice: voice, locale: locale,
		connection: ipc.EngineerConnectionWaiting, spotter: ipc.SpotterWaitingSource, instanceMs: nowMs()}, nil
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
	r.queue.clear()
	r.families.reset()
	r.presentation = nil
	r.connection, r.telemetryPlayer = ipc.EngineerConnectionDisconnected, false
	r.spotter = ipc.SpotterDisabled
	if r.spotterOn() {
		r.spotter = ipc.SpotterWaitingSource
	}
	return r.cancelAudio(TraceReset)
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
	if r.activeDelivery != 0 {
		r.traceActive(TraceCut, why)
	}
	r.finishAudio(ipc.AudioOutcomeCancelled)
	return nil
}

func (r *Radio) record(m *Message, audio ipc.AudioOutcome) {
	message := ipc.EngineerMessage{Epoch: m.subject.epoch, Sequence: m.Sequence, Intent: m.Intent.Key(),
		Locale: m.Locale.Code(), Text: m.Intent.Text(m.Locale)}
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

// enabled dice si el piloto quiere ese aviso. «Estrategia» se guarda, pero aún
// no tiene ninguna frase que filtrar.
func (r *Radio) enabled(intent Intent) bool {
	switch intent {
	case CarLeft, CarRight, ThreeWide:
		return r.settings.Spotter
	case FuelOne, FuelTwo, FuelHalf:
		return r.settings.Families.Fuel
	case Yellow, Blue:
		return r.settings.Families.Flags
	case PitEntry, PitExit, EngageLimiter, DisengageLimiter:
		return r.settings.Families.Pitstops
	case LapCompleted:
		return r.settings.Families.Laps
	}
	return true
}

// Ingest evalúa una foto aceptada. Reentregar la misma no la rejuvenece.
func (r *Radio) Ingest(snapshot *domain.Snapshot, applied *Applied, now time.Duration, output io.Writer) error {
	revision := [2]uint64{snapshot.Epoch, snapshot.Sequence}
	if r.revision == nil || *r.revision != revision {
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
	messages, reset := r.families.evaluate(snapshot, applied, r.locale, now)
	if reset {
		r.queue.clear()
	}
	if reset || r.presentation != nil && !r.presentation.isCurrent(snapshot) {
		why := TraceOutdated
		if reset {
			why = TraceReset
		}
		if err := r.cancelAudio(why); err != nil {
			return err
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
		r.spotter = spotterAvailability(snapshot)
	}
	for _, message := range messages {
		if !r.settings.Enabled || !r.enabled(message.Intent) {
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
			if err := r.Clear(); err != nil {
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
		if preempted {
			if err := r.cancelAudio(TracePreempted); err != nil {
				return err
			}
		}
		line := message.json()
		r.voiceError = ""
		played := false
		var playErr error
		switch {
		case r.settings.Volume == 0 || r.muted:
		case !r.clipsConfigured:
			playErr = clipError{"NotFound", "sin carpeta de clips; indicar --clips"}
		default:
			played, playErr = r.voice.play(message.Locale, message.Intent, r.settings.Volume, r.settings.RadioNoise, now)
		}
		audio := ipc.AudioOutcomeDisabled
		switch {
		case playErr != nil:
			r.voiceError = fmt.Sprintf("voz %s: %v", message.Intent.Key(), playErr)
			audio = ipc.AudioOutcomeFailed
			if errorKind(playErr) == "NotFound" {
				audio = ipc.AudioOutcomeMissing
			}
			line["voice_error"] = errorKind(playErr)
		case played:
			audio = ipc.AudioOutcomeStarted
		}
		line["voice"] = audio
		data, err := jsonx.Marshal(line)
		if err != nil {
			return err
		}
		if _, err := output.Write(append(data, '\n')); err != nil {
			return err
		}
		r.families.started(&message) // Confirmación visual, no acústica.
		r.record(&message, audio)
		r.presentation = &message
		r.traceMessage(TraceStarted, message, "")
		if audio == ipc.AudioOutcomeStarted {
			r.sounding = message
			r.activeDelivery, r.activeKey = r.deliveryID, sessionKey{message.subject.epoch, message.subject.session}
			return nil
		}
		r.queue.finish()
	}
}
