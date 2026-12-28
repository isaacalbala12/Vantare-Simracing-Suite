// Package auto lee el juego que esté abierto.
//
// La regla: manda el juego que está dando datos de conducción (el jugador fuera
// de boxes o en movimiento), y solo se cambia cuando lleva quietAfter sin darlos
// y el otro, abierto, sí los da, o cuando el que manda se cierra.
//
// «Abierto» es que existe su proceso: la memoria compartida puede seguir viva
// con el juego cerrado.
package auto

import (
	"errors"
	"io"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/guard"
)

// Game es cada juego que se sabe leer.
type Game int

const (
	LMU Game = iota
	ACC
)

// Source es el adaptador de un juego.
type Source interface {
	domain.Adapter
	io.Closer
}

const (
	lookEvery  = time.Second
	quietAfter = 2 * time.Second
	// answerIn: cuánto se tarda en volver a por una mirada que aún no ha acabado.
	answerIn = 20 * time.Millisecond
)

type slot struct {
	Source
	game Game
}

// Auto es un domain.Adapter que delega en el del juego abierto. Cada vez que se
// activa un juego se crea su adaptador de cero: nada del anterior sobrevive.
type Auto struct {
	open func(Game) Source
	// running dice qué procesos hay; false = todavía mirando.
	running func() ([2]bool, bool)

	// active es el que manda; other solo existe con los dos juegos abiertos y el
	// que manda callado.
	active, other *slot

	nextLook time.Duration
	drivenAt time.Duration
	driven   bool
	quiet    bool

	// base separa los números de sesión de un juego de los del anterior. Con el
	// primero es 0 y las fotos salen tal cual.
	base, highest domain.SessionID
	published     bool

	damage, closed bool
}

var _ domain.Adapter = (*Auto)(nil)

// New mira los procesos con scan, fuera del bucle: la lista tarda milisegundos y
// no debe retrasar la lectura del juego.
func New(open func(Game) Source, scan func() (lmu, acc bool, err error)) *Auto {
	return newAuto(open, background(scan))
}

func newAuto(open func(Game) Source, running func() ([2]bool, bool)) *Auto {
	return &Auto{open: open, running: running, quiet: true}
}

func background(scan func() (bool, bool, error)) func() ([2]bool, bool) {
	type answer struct {
		open [2]bool
		err  error
	}
	var pending chan answer
	return func() ([2]bool, bool) {
		if pending == nil {
			result := make(chan answer, 1)
			pending = result
			guard.Go("mirada de juegos abiertos", func() {
				got := answer{err: errors.New("la mirada no terminó")}
				defer func() { result <- got }()
				got.open[LMU], got.open[ACC], got.err = scan()
			})
			return [2]bool{}, false
		}
		select {
		case got := <-pending:
			pending = nil
			// Si no se pudo mirar, no se decide nada: se repite.
			return got.open, got.err == nil
		default:
			return [2]bool{}, false
		}
	}
}

// Poll implementa domain.Adapter.
func (a *Auto) Poll(now time.Duration) (domain.Observation, bool, error) {
	if a.closed {
		return domain.Observation{}, false, domain.ErrDisconnected
	}
	observation, ok, err := a.poll(now)
	if ok && driving(&observation.State) {
		a.drivenAt, a.driven = now, true
		a.drop(&a.other)
	}
	a.quiet = a.active == nil || !a.driven || now-a.drivenAt >= quietAfter
	if a.quiet && now >= a.nextLook {
		open, ready := a.running()
		if !ready {
			a.nextLook = now + answerIn
		} else {
			a.nextLook = now + lookEvery
			if a.decide(open) {
				observation, ok, err = a.poll(now)
			}
		}
	}
	if a.other != nil {
		if candidate, fresh, _ := a.other.Poll(now); fresh && driving(&candidate.State) {
			a.drop(&a.active)
			a.activate(a.other)
			a.other = nil
			a.drivenAt, a.driven, a.quiet = now, true, false
			observation, ok, err = candidate, true, nil
		}
	}
	if ok {
		observation.State.Session.ID += a.base
		a.highest, a.published = max(a.highest, observation.State.Session.ID), true
	}
	return observation, ok, err
}

func (a *Auto) poll(now time.Duration) (domain.Observation, bool, error) {
	if a.active == nil {
		return domain.Observation{}, false, domain.ErrDisconnected
	}
	return a.active.Poll(now)
}

// decide aplica lo que se ha visto abierto; true si ha cambiado el que manda.
func (a *Auto) decide(open [2]bool) bool {
	if a.active != nil && !open[a.active.game] {
		a.drop(&a.other)
		a.drop(&a.active)
		a.driven = false
		for _, game := range [...]Game{LMU, ACC} {
			if open[game] {
				a.activate(a.create(game))
				break
			}
		}
		return true
	}
	if a.active == nil {
		// Con los dos abiertos empieza LMU; el otro entra en la siguiente mirada.
		for _, game := range [...]Game{LMU, ACC} {
			if open[game] {
				a.activate(a.create(game))
				return true
			}
		}
		return false
	}
	switch rival := 1 - a.active.game; {
	case !open[rival]:
		a.drop(&a.other)
	case a.other == nil:
		a.other = a.create(rival)
	}
	return false
}

func (a *Auto) create(game Game) *slot {
	s := &slot{a.open(game), game}
	a.wantDamage(s)
	return s
}

func (a *Auto) activate(s *slot) {
	a.active = s
	if a.published {
		a.base = a.highest + 1
	}
}

func (a *Auto) drop(s **slot) {
	if *s != nil {
		_ = (*s).Close()
		*s = nil
	}
}

// driving es el mismo criterio de «en pista» que usa el núcleo.
func driving(state *domain.State) bool {
	if state.SourceState != domain.SourceStateLive || state.Player == nil || state.DrivingSituation.OffTrack() {
		return false
	}
	speed := state.Player.Telemetry.SpeedMps
	car := state.PlayerCar()
	return speed.Level == domain.QualityReliable && speed.Value > 0.5 ||
		car != nil && car.InPits == domain.Reliable(false)
}

// FreshnessDetail implementa domain.Adapter.
func (a *Auto) FreshnessDetail(s *domain.Snapshot) string {
	if a.active == nil {
		return ""
	}
	return a.active.FreshnessDetail(s)
}

// NextPoll implementa domain.Adapter. Con un juego dando datos manda su ritmo.
func (a *Auto) NextPoll() (time.Duration, bool) {
	if a.closed {
		return 0, false
	}
	next := a.nextLook
	if a.active != nil {
		at, ok := a.active.NextPoll()
		if !ok || !a.quiet {
			return at, ok
		}
		next = min(next, at)
	}
	if a.other != nil {
		if at, ok := a.other.NextPoll(); ok {
			next = min(next, at)
		}
	}
	return next, true
}

// WantDamage pasa la demanda de daños al adaptador que la entiende.
func (a *Auto) WantDamage(want bool) {
	a.damage = want
	for _, s := range [...]*slot{a.active, a.other} {
		if s != nil {
			a.wantDamage(s)
		}
	}
}

func (a *Auto) wantDamage(s *slot) {
	if d, ok := s.Source.(interface{ WantDamage(bool) }); ok {
		d.WantDamage(a.damage)
	}
}

// Close implementa io.Closer.
func (a *Auto) Close() error {
	a.closed = true
	a.drop(&a.other)
	a.drop(&a.active)
	return nil
}
