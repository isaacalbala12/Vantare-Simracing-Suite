package flows

import "sync"

// LossCause es el motivo que se guarda de las pérdidas de una grabación
// (#2916). Ante la duda, Unknown: nunca se inventa una causa. "" es «no hubo».
type LossCause string

const (
	// La cola se llenó con storage vivo: el escritor no daba abasto.
	LossCaptureBackpressure LossCause = "captureBackpressure"
	// Storage estaba caído o relanzándose.
	LossWriterDown LossCause = "writerDown"
	// Hay pérdidas confirmadas de las dos causas.
	LossMixed LossCause = "mixed"
	// Alguna pérdida no tiene causa confirmada.
	LossUnknown LossCause = "unknown"
)

// LossCauseFromName devuelve "" si el nombre no es de una causa.
func LossCauseFromName(name string) LossCause {
	switch c := LossCause(name); c {
	case LossCaptureBackpressure, LossWriterDown, LossMixed, LossUnknown:
		return c
	}
	return ""
}

// Merge junta dos grupos de pérdidas: una duda lo deja todo en duda y dos
// causas confirmadas distintas son Mixed.
func (c LossCause) Merge(other LossCause) LossCause {
	switch {
	case c == other || other == "":
		return c
	case c == "":
		return other
	case c == LossUnknown || other == LossUnknown:
		return LossUnknown
	}
	return LossMixed
}

// Qué hacía el escritor cuando se descarta un bloque.
type writerState uint8

const (
	// Arrancando o poniéndose al día tras una caída: una cola llena ahora no
	// se puede atribuir a nada.
	writerCatchingUp writerState = iota
	// Vació la cola al menos una vez y no ha caído desde entonces.
	writerWriting
	writerDown
)

// SeriesLosses es el registro compartido entre una suscripción de series y su
// escritor. Los índices solo crecen: basta el primero de cada causa. El valor
// cero sirve; 0 es «ninguno» porque los índices empiezan en 1.
type SeriesLosses struct {
	mu      sync.Mutex
	writer  writerState
	changes uint64

	capture, writerGone, unknown uint64
	lost                         uint64 // bloques descartados
	// Cola llena con storage escribiendo, todavía sin una respuesta posterior
	// que pruebe que seguía vivo (podía estar colgado y a punto de caer).
	unanswered uint64
}

func (l *SeriesLosses) set(writer writerState) {
	if l.writer != writer {
		l.writer = writer
		l.changes++
	}
}

func earliest(first *uint64, index uint64) {
	if *first == 0 || index < *first {
		*first = index
	}
}

// seen se pide antes de enviar: al descartar, el escritor ya puede ser otro (#2958).
func (l *SeriesLosses) seen() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.changes
}

// dropped anota que el productor no pudo entregar index. disconnected: ya no
// hay pump.
func (l *SeriesLosses) dropped(index, seen uint64, disconnected bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lost++
	first := &l.writerGone
	switch {
	case disconnected:
	case l.changes != seen:
		first = &l.unknown
	case l.writer == writerCatchingUp:
		first = &l.unknown
	case l.writer == writerWriting:
		first = &l.unanswered
	}
	earliest(first, index)
}

func (l *SeriesLosses) count() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lost
}

// down: el pump ha visto caer a storage. Lo descartado sin respuesta posterior
// queda en duda.
func (l *SeriesLosses) down() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.set(writerDown)
	if l.unanswered != 0 {
		earliest(&l.unknown, l.unanswered)
		l.unanswered = 0
	}
}

// resumed: storage ha vuelto, con la cola aún por vaciar.
func (l *SeriesLosses) resumed() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.set(writerCatchingUp)
}

// caughtUp: el pump ha encontrado la cola vacía.
func (l *SeriesLosses) caughtUp() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.writer == writerCatchingUp {
		l.set(writerWriting)
	}
}

// answered: storage ha respondido, lo descartado con la cola llena fue carga.
func (l *SeriesLosses) answered() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.unanswered != 0 {
		earliest(&l.capture, l.unanswered)
		l.unanswered = 0
	}
}

// before es el motivo de todo lo descartado antes de limit. Viaja en la orden a
// storage, que solo lo guarda si la confirma: eso ya prueba que seguía vivo
// tras lo que no tenía respuesta, así que aquí cuenta como carga.
func (l *SeriesLosses) before(limit uint64) LossCause {
	l.mu.Lock()
	defer l.mu.Unlock()
	var cause LossCause
	for _, entry := range [...]struct {
		first uint64
		cause LossCause
	}{
		{l.capture, LossCaptureBackpressure},
		{l.unanswered, LossCaptureBackpressure},
		{l.writerGone, LossWriterDown},
		{l.unknown, LossUnknown},
	} {
		if entry.first != 0 && entry.first < limit {
			cause = cause.Merge(entry.cause)
		}
	}
	return cause
}
