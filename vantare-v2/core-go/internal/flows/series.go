// Muestreo de la vuelta del jugador y entrega volátil a un único dueño: cola
// acotada, sin E/S ni espera al receptor.

package flows

import (
	"errors"
	"math"
	"slices"
	"sync/atomic"

	"vantare/core/internal/domain"
)

const (
	MaxQueuedChunks = 256
	// maxLapSamples es la ventana tras la que se sella el chunk en curso y la
	// comprobación de monotonía vuelve a empezar; no limita el feed.
	maxLapSamples = 18_000
)

// ChunkQueue es el extremo del receptor. Close lo marca desconectado.
type ChunkQueue struct {
	C      chan *SeriesChunk
	closed atomic.Bool
}

func (q *ChunkQueue) Close() { q.closed.Store(true) }

// PublicationStatus cuenta los intentos de entrega.
type PublicationStatus struct {
	Attempted    uint64
	Delivered    uint64
	Dropped      uint64
	Disconnected bool
	Exhausted    bool
}

// Series muestrea solo con suscriptor y guarda como mucho un chunk sin enviar.
// El valor cero sirve. No es seguro entre goroutines.
type Series struct {
	queue  *ChunkQueue
	losses *SeriesLosses
	status PublicationStatus

	// La vuelta en curso; block.Samples son las muestras aún sin publicar.
	block      LapBlock
	active     bool
	windowBase uint64 // offset de la primera muestra de la ventana
	window     int    // muestras en la ventana
	last       LapSample
	lastGap    bool
	lostBefore uint64
	clock      lapClock
	// Distancia o tiempo ya se reiniciaron pero el contador aún no avanzó.
	waitingForLap bool
	// Pruebas: detiene una vez a la adquisición entre enviar y anotar.
	afterSend func()
}

// Subscribe activa el muestreo desde la próxima foto. Un solo receptor.
func (s *Series) Subscribe(capacity int) (*ChunkQueue, error) {
	if capacity < 1 || capacity > MaxQueuedChunks {
		return nil, errors.New("cola fuera de límites")
	}
	if s.queue != nil {
		return nil, errors.New("configurar series antes de adquirir, con un único receptor")
	}
	s.queue = &ChunkQueue{C: make(chan *SeriesChunk, capacity)}
	s.losses = &SeriesLosses{}
	return s.queue, nil
}

// Losses es el registro de motivos de la suscripción, para su escritor.
func (s *Series) Losses() *SeriesLosses {
	if s.losses == nil {
		return &SeriesLosses{}
	}
	return s.losses
}

// Status devuelve false sin suscripción.
func (s *Series) Status() (PublicationStatus, bool) { return s.status, s.queue != nil }

// Flush publica la porción parcial o un hueco nuevo. Vacío no duplica entregas.
func (s *Series) Flush() {
	if s.queue != nil && s.active {
		s.publish()
	}
}

// Observe muestrea una foto publicada. Camino de cada foto: solo reserva al
// publicar un chunk.
func (s *Series) Observe(snapshot *domain.Snapshot) {
	if s.queue == nil {
		return
	}
	player, car := snapshot.State.Player, snapshot.State.PlayerCar()
	if player == nil || car == nil {
		s.markGap()
		return
	}
	if s.active && (s.block.Epoch != snapshot.Epoch || s.block.Session != snapshot.State.Session.ID || s.block.Car != car.ID) {
		// Se conserva el índice del feed; la vuelta anterior queda incompleta.
		s.markGap()
		s.Flush()
		s.active, s.waitingForLap = false, false
		s.clock = lapClock{}
	}
	if car.Laps.Level != domain.QualityReliable {
		s.markGap()
		return
	}
	lap := car.Laps.Value
	if s.active && s.block.Lap != lap {
		closed := s.block.Lap != math.MaxUint32 && s.block.Lap+1 == lap
		if closed {
			s.block.SealedAt = snapshot.Sequence
		}
		s.block.Gap = s.block.Gap || !closed
		s.publish()
		s.clock.crossed = closed
		// Un salto o retroceso descarta la vuelta abierta, no inventa cierres.
		s.active, s.waitingForLap = false, false
	}
	if !s.active {
		s.block = LapBlock{
			Epoch: snapshot.Epoch, Session: snapshot.State.Session.ID, Car: car.ID, Lap: lap,
			Samples: s.block.Samples[:0],
		}
		s.active, s.windowBase, s.window, s.lastGap = true, 0, 0, false
		s.clock.started = false
	}
	distance, elapsed := car.LapDistanceM, car.LapElapsedS
	clock := snapshot.State.Session.ElapsedS
	timed := clock.Level == domain.QualityReliable
	if distance.Level != domain.QualityReliable || (!timed && elapsed.Level != domain.QualityReliable) {
		s.block.Gap = true
		return
	}
	// El cronómetro del simulador manda; sin él, se mide con el reloj.
	if timed && elapsed.Level != domain.QualityReliable {
		elapsed = s.clock.elapsed(clock.Value, distance.Value, &snapshot.State)
	}
	if s.window > 0 {
		if v, ok := s.last.ElapsedS.Current(); ok && elapsed.Value < v {
			s.block.Gap = true
			s.waitingForLap = true
		}
		if v, ok := s.last.DistanceM.Current(); ok && distance.Value < v {
			// Maniobra con reloj creciente: omitir hasta recuperar el progreso.
			s.block.Gap = true
			return
		}
	}
	if s.waitingForLap {
		return
	}
	if s.window == maxLapSamples {
		s.publish()
		s.windowBase += maxLapSamples
		s.window = 0
	}
	if timed {
		s.clock.previous, s.clock.distance, s.clock.seen = clock.Value, distance.Value, true
	}
	telemetry := &player.Telemetry
	s.last = LapSample{
		Sequence: snapshot.Sequence, DistanceM: distance, ElapsedS: elapsed,
		SpeedMps: telemetry.SpeedMps, Throttle: telemetry.Throttle, Brake: telemetry.Brake,
	}
	s.block.Samples = append(s.block.Samples, s.last)
	s.window++
	if len(s.block.Samples) >= MaxChunkSamples {
		s.publish()
	}
}

// lapClock mide el tiempo dentro de la vuelta con el reloj de la sesión cuando
// el simulador no da el inicio de la vuelta.
type lapClock struct {
	start     float64 // reloj de la sesión al pasar por meta
	started   bool
	estimated bool // nadie vio el paso: se cuenta desde la primera muestra
	crossed   bool // la vuelta anterior se cerró: hay paso por meta
	previous  float64
	distance  float64
	seen      bool // previous y distance son de una muestra aceptada
}

// elapsed fija el inicio con la primera muestra de la vuelta. Si hubo paso por
// meta, lo interpola entre la muestra anterior y esta según la distancia.
func (c *lapClock) elapsed(clock, distance float64, state *domain.State) domain.Quality[float64] {
	if !c.started {
		speed := 0.0
		if v := state.Player.Telemetry.SpeedMps; v.Level == domain.QualityReliable {
			speed = v.Value
		}
		into := max(distance, 0)
		since := clock - c.previous
		c.started, c.estimated = true, false
		switch {
		case c.crossed && c.seen && since >= 0 && since <= 1:
			length := state.Session.TrackLengthM
			if missing := length.Value - c.distance; length.Level == domain.QualityReliable && missing >= 0 && missing+into > 0 {
				c.start = clock - since*into/(missing+into)
			} else if speed > 0 {
				c.start = clock - min(into/speed, since)
			} else {
				c.start = clock
			}
		case into == 0:
			c.start = clock
		case into <= speed/2: // acaba de cruzar: menos de medio segundo
			c.start = clock - into/speed
		default:
			c.estimated = true
			c.start = clock
		}
		c.crossed = false
	}
	if c.estimated {
		return domain.Estimated(max(clock-c.start, 0))
	}
	return domain.Reliable(max(clock-c.start, 0))
}

func (s *Series) markGap() {
	if s.active {
		s.block.Gap = true
	}
}

// publish entrega las muestras pendientes y las olvida, se entreguen o no.
func (s *Series) publish() {
	pending := s.block.Samples
	if len(pending) == 0 && s.block.SealedAt == 0 && s.block.Gap == s.lastGap {
		return
	}
	s.block.Samples = pending[:0]
	if s.status.Attempted == math.MaxUint64 {
		s.status.Exhausted = true
		return
	}
	s.status.Attempted++
	index := s.status.Attempted
	offset := s.windowBase + uint64(s.window-len(pending))
	s.lastGap = s.block.Gap
	if s.status.Disconnected {
		s.status.Dropped++
		s.lostBefore++
		s.losses.dropped(index, s.losses.seen(), true)
		return
	}
	chunk := &SeriesChunk{Index: index, LostBefore: s.lostBefore, Offset: offset, Block: s.block}
	chunk.Block.Samples = slices.Clone(pending)
	// Antes de enviar (#2958): leído después, el pump ya podría haber cambiado.
	seen := s.losses.seen()
	sent, disconnected := false, s.queue.closed.Load()
	if !disconnected {
		select {
		case s.queue.C <- chunk:
			sent = true
		default:
		}
	}
	if s.afterSend != nil {
		s.afterSend()
		s.afterSend = nil
	}
	if sent {
		s.status.Delivered++
		s.lostBefore = 0
		return
	}
	s.status.Disconnected = disconnected
	s.status.Dropped++
	s.lostBefore++
	s.losses.dropped(index, seen, disconnected)
}
