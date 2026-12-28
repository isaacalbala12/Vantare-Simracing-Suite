// Una grabación por sesión del juego: al salir de ella la toma se cierra en
// segundo plano y la siguiente se abre cuando vuelve a haber datos. Todo lo de
// aquí corre en la goroutine del bucle y ninguna llamada espera a disco.

package runtimeservice

import (
	"log"
	"slices"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/flows"
	"vantare/core/internal/guard"
	"vantare/core/internal/ipc"
)

const (
	// sessionGone es cuánto seguido sin sesión la da por terminada. Entre
	// práctica, clasificación y carrera LMU pasa por el menú de 5 a 10 s, más en
	// un PC lento: eso no parte la grabación.
	sessionGone = 45 * time.Second
	// closeRoom: de los 15 s de un cierre, lo que se reserva para cerrar la toma
	// que aún se está abriendo. Todo lo demás se le espera.
	closeRoom = 3 * time.Second
)

// Sessions es la grabación del producto. Sin relevo (reproducción, sin carpeta)
// es una sola toma, como SeriesRecording.
type Sessions struct {
	current    *SeriesRecording
	directory  string
	helper     func() (string, error)
	owner      statusOwner
	generation uint64
	relay      bool

	// simulator es el juego de lo que lleva la toma en curso.
	simulator string

	disconnected bool
	cars, live   bool // de la última foto
	goneSince    time.Time
	gone         time.Duration
	now          func() time.Time
	// La época de cada toma es la del arranque más lo que lleva en marcha: si
	// Windows atrasa el reloj, ninguna queda antes de que naciera el proceso.
	epoch   uint64
	started time.Time

	opening <-chan openedTake
	closing []closingTake
	// previous es la caída de una toma cerrada con otra ya en marcha.
	previous *previousRecording
}

type closingTake struct {
	database string
	done     <-chan *previousRecording
}

// StartSessions abre la primera toma antes de que arranque el bucle. relay
// false deja una sola toma por arranque.
func StartSessions(directory string, epoch uint64, helper func() (string, error), relay bool) *Sessions {
	s := &Sessions{directory: directory, helper: helper, relay: relay && directory != "", gone: sessionGone, now: time.Now,
		epoch: epoch, started: time.Now()}
	s.current = newTake(directory != "", seriesQueue)
	s.current.epoch = epoch
	if directory != "" {
		s.current.requested = true
		s.generation = 1
		s.current.attach(openTake(s.request()))
	}
	return s
}

func (s *Sessions) request() takeRequest {
	q := takeRequest{directory: s.directory, epoch: s.current.epoch, helper: s.helper,
		queue: s.current.queue, losses: s.current.Series.Losses(), owner: &s.owner, generation: s.generation}
	for _, c := range s.closing {
		if c.database != "" {
			q.keep = append(q.keep, c.database)
		}
	}
	return q
}

// Observe es core.Series: la foto va a la toma en curso. Cada juego tiene la
// suya: al cambiar se releva sin esperar a [sessionGone].
func (s *Sessions) Observe(snapshot *domain.Snapshot) {
	if s.relay && snapshot.State.PlayerCar() != nil {
		simulator := snapshot.Origin.Source.Simulator
		if s.simulator != "" && simulator != s.simulator && s.current.requested {
			s.close()
			s.goneSince = time.Time{}
		}
		s.simulator = simulator
	}
	s.current.Series.Observe(snapshot)
}

// SetDisconnected: el adaptador ha perdido el juego. La foto publicada conserva
// los coches, así que no basta con mirarla.
func (s *Sessions) SetDisconnected(disconnected bool) { s.disconnected = disconnected }

// SetGone cambia la espera de [sessionGone]; solo lo usan las pruebas.
func (s *Sessions) SetGone(after time.Duration) { s.gone = after }

func (s *Sessions) absent() bool { return s.disconnected || !s.cars }

// Check corre con cada foto nueva.
func (s *Sessions) Check(snapshot *domain.Snapshot) {
	state := &snapshot.State
	s.cars = len(state.Cars) > 0 && state.SourceState != domain.SourceStateLost
	s.live = state.SourceState == domain.SourceStateLive && state.PlayerCar() != nil
	s.CheckStorage()
	s.current.Check(snapshot)
}

// CheckStorage corre en cada vuelta del bucle: recoge lo de segundo plano y
// decide el relevo.
func (s *Sessions) CheckStorage() {
	s.collect()
	s.current.CheckStorage()
	if !s.relay {
		return
	}
	take := s.current
	if !s.absent() {
		s.goneSince = time.Time{}
		// Idle: relevada y aún sin archivo.
		if !take.requested && s.live {
			s.open()
		}
		return
	}
	if s.goneSince.IsZero() {
		s.goneSince = s.now()
		return
	}
	// Solo se releva lo que tiene algo guardado, o lo que falló y hay que
	// reintentar en la siguiente.
	if take.requested && !take.opening && (take.stored || take.failed) && s.now().Sub(s.goneSince) >= s.gone {
		s.close()
	}
}

func (s *Sessions) open() {
	take := s.current
	take.requested, take.opening = true, true
	take.epoch = s.epoch + uint64(time.Since(s.started).Milliseconds())
	s.generation++
	request, result := s.request(), make(chan openedTake, 1)
	s.opening = result
	guard.Go("apertura de grabación", func() {
		var opened openedTake
		defer func() { result <- opened }()
		opened = openTake(request)
	})
}

// close pasa la toma en curso a segundo plano, con el mismo cierre que al
// apagar, y deja otra muestreando.
func (s *Sessions) close() {
	old := s.current
	database := ""
	if old.worker != nil {
		database = old.worker.Database()
	}
	// Cola larga: conduciendo, una apertura lenta no deja huecos. Solo ocupa
	// lo que se acumule (unos 2 MiB llena, algo más de dos minutos).
	s.current = newTake(true, flows.MaxQueuedChunks)
	// Un cambio de juego puede llegar con la toma aún abriéndose: el cierre la
	// espera y la siguiente no hereda su apertura.
	var opening <-chan openedTake
	if old.opening {
		opening, s.opening = s.opening, nil
	}
	done := make(chan *previousRecording, 1)
	s.closing = append(s.closing, closingTake{database, done})
	log.Print("grabación: fin de sesión; se cierra y queda lista")
	guard.Go("cierre de grabación", func() {
		var fallen *previousRecording
		defer func() { done <- fallen }()
		if opening != nil {
			old.attach(<-opening)
		}
		old.Finish()
		if st := old.status; st != nil && st.Cause != nil && *st.Cause == writerDown {
			fallen = &previousRecording{StartedAtMs: st.StartedAtMs, Cause: "writerDown"}
		}
	})
}

// collect recoge sin esperar lo que haya terminado.
func (s *Sessions) collect() {
	select {
	case opened := <-s.opening:
		s.opening = nil
		s.current.attach(opened)
	default:
	}
	s.closing = slices.DeleteFunc(s.closing, func(c closingTake) bool {
		select {
		case fallen := <-c.done:
			if fallen != nil {
				s.previous = fallen
			}
			return true
		default:
			return false
		}
	})
	take := s.current
	if s.previous == nil || take.opening {
		return
	}
	// Sin otra toma abierta, el archivo ya lo cuenta.
	if take.status != nil {
		take.status.Previous = s.previous
		if take.pending == nil {
			take.pending = spawnStatus()
		}
		take.pending.replace(*take.status)
	}
	s.previous = nil
}

// RecordingEvent es el aviso de la grabación en curso.
func (s *Sessions) RecordingEvent() *ipc.RecordingEvent { return s.current.RecordingEvent() }

// Finish para todo dentro del plazo de un cierre: la toma en curso y las que
// aún se cierran avanzan a la vez.
func (s *Sessions) Finish() {
	deadline := time.Now().Add(seriesCloseLimits.Cap)
	if s.opening != nil {
		select {
		case opened := <-s.opening:
			s.current.attach(opened)
		case <-time.After(time.Until(deadline) - closeRoom):
			log.Print("grabación: la apertura no termina; el cierre no la espera")
		}
		s.opening = nil
	}
	s.collect()
	take := s.current
	take.finishWith(func(attempted uint64, onConfirmed func(flows.SeriesStorageState)) flows.SeriesClose {
		limits := seriesCloseLimits
		limits.Cap = min(limits.Cap, time.Until(deadline))
		return take.worker.Close(attempted, limits, onConfirmed)
	})
	for _, c := range s.closing {
		select {
		case <-c.done:
		case <-time.After(time.Until(deadline) + 500*time.Millisecond):
			log.Print("grabación: el cierre de la anterior no termina")
		}
	}
	s.closing = nil
}
