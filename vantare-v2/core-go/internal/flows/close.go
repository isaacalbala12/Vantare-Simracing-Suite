// Cierre de una grabación por progreso (#2871). Storage hace el trabajo; aquí
// solo se decide cuánto esperarle. Bajo disco ocupado cada COMMIT tarda, pero
// avanza: no se le mata mientras siga respondiendo.
//
// El arranque de un reemplazo y cada respuesta de storage reinician el margen
// sin progreso. La reapertura y el checkpoint final son pasos sin respuestas
// intermedias que deben caber en Stall. El supervisor da al Core 16 s desde que
// le pide cerrar (#2873), más que el tope de producto. Si matan a storage a
// mitad del checkpoint, DuckDB conserva lo confirmado en el .wal.

package flows

import (
	"fmt"
	"os"
	"time"
)

// CloseLimits: matar a storage solo tras Stall sin progreso, o al llegar a Cap
// desde que se pidió cerrar, aunque siga avanzando.
type CloseLimits struct{ Stall, Cap time.Duration }

// ProductCloseLimits: 10 s sin avanzar o 15 s en total.
var ProductCloseLimits = CloseLimits{Stall: 10 * time.Second, Cap: 15 * time.Second}

// FixedCloseLimits es el mismo margen para todo el cierre, avance o no.
func FixedCloseLimits(timeout time.Duration) CloseLimits {
	return CloseLimits{Stall: timeout, Cap: timeout}
}

// CloseKind dice cómo terminó el cierre.
type CloseKind uint8

const (
	// finished confirmado y storage salió bien.
	CloseClean CloseKind = iota
	// finished confirmado, pero storage no salió a tiempo o salió con error al
	// cerrar la base. Los datos están completos.
	CloseConfirmedUnclosed
	// Sin finished: queda lo confirmado bloque a bloque hasta el watermark.
	CloseUnconfirmed
)

// Closed es el final de un cierre. Err envuelve os.ErrDeadlineExceeded si se
// agotó un límite.
type Closed struct {
	Kind  CloseKind
	State SeriesStorageState
	Err   error
}

type closeProbe interface {
	// progress: arranques de reemplazo y respuestas recibidas; solo crece.
	progress() uint64
	// confirmation espera como mucho wait el resultado de finish.
	confirmation(wait time.Duration) (SeriesStorageState, error, bool)
	// exit espera como mucho wait la salida del proceso.
	exit(wait time.Duration) (error, bool)
}

// Cada espera es corta: el plazo se vuelve a mirar al menos así de a menudo.
const closePoll = 5 * time.Millisecond

type deadline struct {
	limits        CloseLimits
	started, last time.Time
	seen          uint64
}

func newDeadline(limits CloseLimits, now time.Time, progress uint64) deadline {
	return deadline{limits: limits, started: now, last: now, seen: progress}
}

// check devuelve error cuando hay que dejar de esperar. El tope gana al progreso.
func (d *deadline) check(now time.Time, progress uint64) error {
	if progress != d.seen {
		d.seen, d.last = progress, now
	}
	if now.Sub(d.started) >= d.limits.Cap {
		return fmt.Errorf("cierre de storage: tope absoluto agotado: %w", os.ErrDeadlineExceeded)
	}
	if now.Sub(d.last) >= d.limits.Stall {
		return fmt.Errorf("cierre de storage: sin progreso: %w", os.ErrDeadlineExceeded)
	}
	return nil
}

// runClose espera la confirmación y después la salida con un único plazo por
// progreso. onConfirmed corre en cuanto finished está en disco, antes de esperar
// el cierre de la base: así el estado se publica aunque luego maten al Core.
func runClose(probe closeProbe, now func() time.Time, limit deadline, onConfirmed func(SeriesStorageState)) Closed {
	var state SeriesStorageState
	for {
		var err error
		var done bool
		if expired := limit.check(now(), probe.progress()); expired != nil {
			// Al vencer se mira una vez más sin esperar: un finished que ya
			// llegó cuenta.
			if state, err, done = probe.confirmation(0); !done {
				return Closed{Kind: CloseUnconfirmed, Err: expired}
			}
		} else {
			state, err, done = probe.confirmation(closePoll)
		}
		if done {
			if err != nil {
				return Closed{Kind: CloseUnconfirmed, Err: err}
			}
			break
		}
	}
	onConfirmed(state)
	for {
		var err error
		var done bool
		expired := limit.check(now(), probe.progress())
		if expired != nil {
			if err, done = probe.exit(0); !done {
				err, done = expired, true
			}
		} else {
			err, done = probe.exit(closePoll)
		}
		if done {
			if err != nil {
				return Closed{Kind: CloseConfirmedUnclosed, State: state, Err: err}
			}
			return Closed{Kind: CloseClean, State: state}
		}
	}
}
