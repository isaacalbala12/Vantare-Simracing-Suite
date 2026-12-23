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
	// maxClockCorrectionS es lo más que el núcleo mueve un inicio ya publicado.
	maxClockCorrectionS = 1.0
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
	// La vuelta anterior se cerró: el cronómetro fechará este paso por meta.
	crossed bool
	// Vuelta de entrada sin cronómetro: se cuenta desde su primera muestra.
	own   bool
	since float64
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
		s.crossed = false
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
		// Sin una sola muestra, la vuelta cerrada tampoco está entera.
		s.block.Gap = s.block.Gap || !closed || s.windowBase+uint64(s.window) == 0
		s.publish()
		s.crossed = closed
		// Un salto o retroceso descarta la vuelta abierta, no inventa cierres.
		s.active, s.waitingForLap = false, false
	}
	if !s.active {
		s.block = LapBlock{
			Epoch: snapshot.Epoch, Session: snapshot.State.Session.ID, Car: car.ID, Lap: lap,
			Samples: s.block.Samples[:0],
		}
		s.active, s.windowBase, s.window, s.lastGap = true, 0, 0, false
		s.own = false
	}
	distance := car.LapDistanceM
	if distance.Level != domain.QualityReliable {
		s.block.Gap = true
		return
	}
	elapsed, ok := s.elapsed(car.LapElapsedS, snapshot.State.Session.ElapsedS)
	if !ok {
		return
	}
	if s.window > 0 {
		if v, ok := s.last.ElapsedS.Current(); ok && elapsed.Value < v {
			// El núcleo cuadra con el tiempo oficial un inicio que fechó él: unas
			// décimas atrás. La vuelta sigue; se omite hasta volver a avanzar.
			if car.LapElapsedS.Level == domain.QualityEstimated && v-elapsed.Value <= maxClockCorrectionS {
				return
			}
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

// elapsed es el tiempo de vuelta de la muestra. Una vuelta usa un solo
// cronómetro. El del coche se publica como fiable, también el que el núcleo
// fecha al ver el paso por meta: Análisis trata lo demás como hueco. Solo la
// vuelta de entrada, sin paso visto, se cuenta aquí y va como estimada.
func (s *Series) elapsed(car, clock domain.Quality[float64]) (domain.Quality[float64], bool) {
	first := s.windowBase+uint64(s.window) == 0
	if !s.own {
		if v, ok := car.Current(); ok {
			return domain.Reliable(v), true
		}
		if first && s.crossed {
			return car, false // el paso por meta aún no está fechado
		}
		if first && clock.Level == domain.QualityReliable {
			s.own, s.since = true, clock.Value
		}
	}
	if !s.own || clock.Level != domain.QualityReliable {
		s.block.Gap = true
		return car, false
	}
	return domain.Estimated(max(clock.Value-s.since, 0)), true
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
