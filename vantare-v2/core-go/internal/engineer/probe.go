package engineer

import "time"

// Lo que necesita una carrera simulada para oír y apuntar la radio entera sin
// juego ni altavoces. El producto no lo usa y no cambia qué se dice ni cuándo.

// TraceKind es lo que le pasa a un aviso.
type TraceKind uint8

const (
	TraceStarted TraceKind = iota + 1 // se dice
	TraceEnded                        // terminó su audio
	TraceCut                          // su audio se paró antes de tiempo
	TraceDropped                      // salió de la cola sin decirse
)

// TraceReason es por qué se cortó o se descartó.
type TraceReason string

const (
	TraceExpired   TraceReason = "caducó en cola"
	TraceOutdated  TraceReason = "dejó de ser cierto"
	TraceFull      TraceReason = "cola llena"
	TracePreempted TraceReason = "lo pisa un aviso urgente"
	TraceReset     TraceReason = "se perdió la señal o cambió la sesión"
	TraceMuted     TraceReason = "silenciado"
	// Por qué esperó, o se calló, algo que no corre prisa.
	TraceLevel    TraceReason = "nivel de charla"
	TraceFight    TraceReason = "pelea"
	TraceMoment   TraceReason = "momento delicado"
	TraceStraight TraceReason = "esperando la recta"
)

// Trace es un paso de un aviso. Created identifica al aviso junto con Intent y
// Sequence, y está en el reloj de la radio.
type Trace struct {
	Kind     TraceKind
	Intent   Intent
	Sequence uint64
	Created  time.Duration
	Reason   TraceReason
	Variant  uint8       // 0 si no tiene variantes
	Text     string      // el de esa variante
	Held     TraceReason // lo último que lo hizo esperar; vacío, nada
}

// Player sustituye a la voz de WinMM.
type Player interface {
	// Clip es lo que tarda esa variante; clipError NotFound si no la tiene.
	Clip(locale Locale, intent Intent, variant uint8) (time.Duration, error)
	Play(locale Locale, intent Intent, variant, volume, noise uint8, now time.Duration) (bool, error)
	Stop() error
	Tick(now time.Duration) (bool, error)
}

type external struct{ to Player }

func (e external) clip(locale Locale, intent Intent, variant uint8) (time.Duration, error) {
	return e.to.Clip(locale, intent, variant)
}
func (e external) play(locale Locale, intent Intent, variant, volume, noise uint8, now time.Duration) (bool, error) {
	return e.to.Play(locale, intent, variant, volume, noise, now)
}
func (e external) stop() error                          { return e.to.Stop() }
func (e external) tick(now time.Duration) (bool, error) { return e.to.Tick(now) }

// Simulate pone otra voz y avisa de cada paso. Se llama antes de la primera foto
// y deja la radio como si tuviera clips.
func (r *Radio) Simulate(voice Player, trace func(Trace)) {
	r.voice, r.clipsConfigured, r.trace = external{voice}, true, trace
	r.queue.drop = func(m Message, why TraceReason) { r.traceMessage(TraceDropped, m, why) }
}

func (r *Radio) traceMessage(kind TraceKind, m Message, why TraceReason) {
	if r.trace != nil {
		r.trace(Trace{Kind: kind, Intent: m.Intent, Sequence: m.Sequence, Created: m.CreatedAt, Reason: why,
			Variant: m.Variant, Text: m.Text(), Held: m.held})
	}
}

// traceActive habla del que suena.
func (r *Radio) traceActive(kind TraceKind, why TraceReason) {
	r.traceMessage(kind, r.sounding, why)
}

// RadioWAV pone a un clip el mismo efecto de radio que al reproducirlo.
func RadioWAV(wav []byte, noise uint8) ([]byte, time.Duration, error) {
	if _, err := pcmDuration(wav); err != nil {
		return nil, 0, err
	}
	out, duration := radioWav(wav, noise)
	return out, duration, nil
}
