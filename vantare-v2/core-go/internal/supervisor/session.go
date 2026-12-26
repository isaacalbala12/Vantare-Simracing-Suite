package supervisor

import (
	"math"
	"slices"
	"time"
)

const ProducerClose = 16 * time.Second
const PreviousWait = 2*time.Second + ProducerClose

// Un ejecutable que otro retiene (antivirus, copia) no gasta reinicios: se
// reintenta cada heldRetry hasta heldWait, y solo después cuenta como un fallo.
const (
	heldWait  = 2 * time.Minute
	heldRetry = 2 * time.Second
	// Para lo que puede hacer rechazar una versión a prueba: con sus reintentos
	// detrás, la sesión se cierra dentro del minuto que espera el instalador.
	essentialHeldWait = 30 * time.Second
)

type Restart uint8

const (
	Always Restart = iota
	WhilePermitted
	Never
)

type Policy struct {
	Restart                 Restart
	StopOnSuccess, Producer bool
	// Optional: nada de lo que le pase para la sesión ni cambia su resultado.
	// Persistent: tampoco la para, y además nunca se deja de intentar.
	Optional, Persistent bool
	// SessionBudget: los reinicios son para toda la sesión, sin ponerse a cero.
	SessionBudget bool
	// TrialRoot: instalación cuya versión, mientras esté sin confirmar, hace
	// este proceso imprescindible (Essential).
	TrialRoot   string
	CloseOrder  uint8
	Budget      uint32
	CloseWindow time.Duration
}

// Qué procesos son imprescindibles. Uno secundario que falla no se lleva por
// delante la grabación ni los overlays.
//
//	proceso     | al agotar sus reinicios              | si sale solo con código 0
//	------------+--------------------------------------+--------------------------
//	núcleo      | se cierra todo, código 1             | se cierra todo
//	overlays    | se sigue, espera creciente hasta 30 s| se cierra todo (bandeja)
//	Hub         | parado; reabrir Vantare lo reintenta | se cierra todo (ventana)
//	Engineer    | parado hasta volver a abrir Vantare  | parado
//	Relative    | parado hasta volver a abrir Vantare  | parado
//	Motor       | parado hasta volver a abrir Vantare  | parado
//	OBS         | parado hasta apagarlo y encenderlo   | parado
//	diagnóstico | nunca se reinicia                    | parado
//
// Al cerrar, solo matar al núcleo o a un worker cambia el código de salida.
//
// Mientras la versión recién instalada siga sin confirmar, overlays y Hub son
// imprescindibles: el instalador solo la rechaza si la sesión se cierra.
//
// Un núcleo colgado sin morir NO se detecta: aquí solo cuentan las salidas de
// los procesos. El latido que ya existe en la tubería de fotos no sirve, porque
// lo manda quien publica aunque el bucle de adquisición esté parado; y el
// silencio total no distingue un cuelgue de un PC suspendido o un depurador.
// Propuesta: que el latido lleve una cuenta de vueltas del bucle de adquisición
// y relevar al núcleo solo si siguen llegando latidos (está vivo y planificado)
// con la cuenta quieta 60 s. Pide cambiar el protocolo en ipc y el núcleo.
const persistentDelay = 30 * time.Second

func CorePolicy(budget uint32) Policy {
	return Policy{StopOnSuccess: true, Producer: true, CloseOrder: 1, Budget: budget, CloseWindow: ProducerClose}
}

// ConsumerPolicy: los overlays.
func ConsumerPolicy(budget uint32) Policy {
	return Policy{Persistent: true, StopOnSuccess: true, CloseOrder: 1, Budget: budget}
}
func HubPolicy(budget uint32) Policy {
	return Policy{Optional: true, StopOnSuccess: true, CloseOrder: 1, Budget: budget}
}

// PermittedPolicy: el Engineer, que además solo corre con derecho.
func PermittedPolicy(budget uint32) Policy {
	return Policy{Optional: true, Restart: WhilePermitted, Budget: budget}
}

// ObserverPolicy: el envío de diagnóstico. Cortarlo a medias al cerrar no es un
// fallo: si contara, se perdería el «reiniciar para actualizar».
func ObserverPolicy() Policy { return Policy{Optional: true, Restart: Never, CloseOrder: 2} }

// OptionalPolicy: el presupuesto es para toda la sesión, sin ponerse a cero.
func OptionalPolicy(budget uint32) Policy {
	return Policy{Optional: true, SessionBudget: true, CloseOrder: 1, Budget: budget}
}

// Essential es p sin ninguna indulgencia: agotar sus reinicios cierra la sesión.
func Essential(p Policy) Policy {
	p.Optional, p.Persistent = false, false
	return p
}

type Reason uint8

const (
	Stopped Reason = iota
	Finished
	Exhausted
	Failed
)

type childState uint8

const (
	waiting childState = iota
	spawning
	alive
	closing
	killing
	reaped
)

type child struct {
	policy   Policy
	state    childState
	at       time.Time
	attempts uint32
	revoked  bool
	// unwanted: su ajuste está apagado; no corre, y al volver empieza de cero.
	unwanted bool
	// Primer aviso de ejecutable retenido; cero tras una ejecución estable.
	heldSince time.Time
}

func (c child) enabled(permitted bool) bool {
	return !c.unwanted && (c.policy.Restart != WhilePermitted || permitted)
}

type eventKind uint8

const (
	tick eventKind = iota
	started
	spawnFailed
	exited
	detached
	openHub
	killed
	stop
)

type event struct {
	kind                            eventKind
	index                           int
	success, permitted, workersDone bool
	// held: no arrancó, o murió al arrancar, por un archivo retenido.
	held   bool
	reason Reason
}

type actionKind uint8

const (
	spawn actionKind = iota
	closeChild
	kill
	backoff
	stopWorkers
	forceWorkers
	giveUp
	hold
)

type action struct {
	kind  actionKind
	index int
	delay time.Duration
}

type Session struct {
	children                                                  []child
	order                                                     []int
	grace                                                     time.Duration
	deadline, coreAt                                          time.Time
	permitted, workersDone, workersForced, stopping, finished bool
	reason                                                    Reason
	reasonIndex                                               int
}

func NewSession(policies []Policy, grace time.Duration, now time.Time) *Session {
	s := &Session{grace: grace, children: make([]child, len(policies)), order: make([]int, len(policies))}
	for i, p := range policies {
		s.children[i] = child{policy: p, at: now}
		s.order[i] = i
	}
	slices.SortStableFunc(s.order, func(a, b int) int { return int(policies[a].CloseOrder) - int(policies[b].CloseOrder) })
	return s
}

// want enciende o apaga un proceso según su ajuste; surte efecto en el
// siguiente paso.
func (s *Session) want(i int, wanted bool) { s.children[i].unwanted = !wanted }

func (s *Session) step(e event, now time.Time) (actions []action) {
	switch e.kind {
	case tick:
		s.permitted, s.workersDone = e.permitted, e.workersDone
	case stop:
		actions = s.stop(e.reason, e.index, now, actions)
	default:
		c := &s.children[e.index]
		switch e.kind {
		case started:
			c.state, c.at = alive, now
		case spawnFailed:
			actions = s.failed(e.index, 0, e.held, now, actions)
		case detached:
			if !s.stopping {
				c.state = reaped
			}
		case openHub:
			if !s.stopping && c.state == reaped {
				c.reset(now)
			}
		case exited:
			previous := c.state
			if previous != alive && previous != closing && previous != killing {
				return nil
			}
			c.state = reaped
			if !s.stopping {
				switch {
				case c.revoked && (previous == closing || previous == killing):
					c.reset(now)
				case e.success && c.policy.StopOnSuccess:
					actions = s.stop(Finished, e.index, now, actions)
				case !e.success:
					var ran time.Duration
					if previous == alive {
						ran = now.Sub(c.at)
					}
					actions = s.failed(e.index, ran, e.held, now, actions)
				}
			}
		case killed:
			if c.state != killing {
				return nil
			}
			c.state = reaped
			if c.revoked && !s.stopping {
				if e.success {
					c.reset(now)
				} else {
					c.state, c.at = closing, now.Add(s.grace)
				}
			}
		}
	}
	return s.advance(now, actions)
}

func (c *child) reset(now time.Time) { c.state, c.at, c.attempts, c.revoked = waiting, now, 0, false }

func (s *Session) failed(i int, ran time.Duration, held bool, now time.Time, actions []action) []action {
	c := &s.children[i]
	c.state = reaped
	if c.policy.Restart == Never {
		return actions
	}
	policy := c.policy
	if policy.TrialRoot != "" && unconfirmed(policy.TrialRoot) {
		policy = Essential(policy)
	}
	if ran >= 30*time.Second {
		c.heldSince = time.Time{}
		if !policy.SessionBudget {
			c.attempts = 0
		}
	} else if held {
		wait := heldWait
		if !policy.Producer && !policy.Optional && !policy.Persistent {
			wait = essentialHeldWait
		}
		if c.heldSince.IsZero() {
			c.heldSince = now
		}
		if now.Sub(c.heldSince) < wait {
			c.state, c.at = waiting, now.Add(heldRetry)
			return append(actions, action{hold, i, heldRetry})
		}
	}
	if c.attempts < math.MaxUint32 {
		c.attempts++
	}
	delay := 250 * time.Millisecond << min(c.attempts-1, 5)
	if c.attempts > policy.Budget {
		switch {
		case policy.Optional:
			return append(actions, action{kind: giveUp, index: i})
		case !policy.Persistent:
			return s.stop(Exhausted, i, now, actions)
		}
		delay = min(250*time.Millisecond<<min(c.attempts-1, 7), persistentDelay)
	}
	c.state, c.at = waiting, now.Add(delay)
	return append(actions, action{backoff, i, delay})
}

func (s *Session) stop(reason Reason, index int, now time.Time, actions []action) []action {
	if s.stopping {
		return actions
	}
	s.stopping, s.reason, s.reasonIndex = true, reason, index
	s.deadline = now.Add(s.grace)
	s.coreAt = s.deadline.Add(-min(time.Second, s.grace/2))
	actions = append(actions, action{kind: stopWorkers})
	for _, i := range s.order {
		c := &s.children[i]
		switch c.state {
		case waiting, spawning:
			c.state = reaped
		case alive:
			if !c.policy.Producer {
				c.state, c.at, c.revoked = closing, s.deadline, false
				actions = append(actions, action{kind: closeChild, index: i})
			}
		case closing:
			c.at, c.revoked = s.deadline, false
		}
	}
	return actions
}

func (s *Session) advance(now time.Time, actions []action) []action {
	if s.stopping {
		consumersDone, allDone := s.workersDone, true
		for _, c := range s.children {
			consumersDone = consumersDone && (c.policy.Producer || c.state == reaped)
			allDone = allDone && c.state == reaped
		}
		for i := range s.children {
			c := &s.children[i]
			if c.policy.Producer && c.state == alive && (consumersDone || !now.Before(s.coreAt)) {
				c.state, c.at, c.revoked = closing, s.deadline, false
				if c.policy.CloseWindow != 0 {
					c.at = now.Add(c.policy.CloseWindow)
				}
				actions = append(actions, action{kind: closeChild, index: i})
			}
		}
		if !now.Before(s.deadline) && !s.workersDone && !s.workersForced {
			s.workersForced = true
			actions = append(actions, action{kind: forceWorkers})
		}
		s.finished = allDone && (s.workersDone || s.workersForced)
	} else {
		for i := range s.children {
			c := &s.children[i]
			// Apagado tras agotar sus reinicios: encenderlo lo reintenta.
			if c.unwanted && c.state == reaped {
				c.reset(now)
			}
			enabled := c.enabled(s.permitted)
			switch {
			case c.state == waiting && enabled && !now.Before(c.at):
				c.state = spawning
				actions = append(actions, action{kind: spawn, index: i})
			case c.state == alive && !enabled:
				c.state, c.at, c.revoked = closing, now.Add(s.grace), true
				actions = append(actions, action{kind: closeChild, index: i})
			}
		}
	}
	for i := range s.children {
		c := &s.children[i]
		if c.state == closing && !now.Before(c.at) {
			c.state = killing
			actions = append(actions, action{kind: kill, index: i})
		}
	}
	return actions
}

func (s *Session) waitFor(now time.Time) time.Duration {
	next := now.Add(250 * time.Millisecond)
	consider := func(at time.Time) {
		if at.Before(next) {
			next = at
		}
	}
	if s.stopping {
		next = now.Add(25 * time.Millisecond)
		if !s.workersDone && !s.workersForced {
			consider(s.deadline)
		}
	}
	for _, c := range s.children {
		switch {
		case c.state == alive && c.policy.Producer && s.stopping:
			consider(s.coreAt)
		case c.state == closing || c.state == waiting && !s.stopping && c.enabled(s.permitted):
			consider(c.at)
		}
	}
	return max(0, next.Sub(now))
}
