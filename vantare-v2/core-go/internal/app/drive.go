// Package app une el adaptador, el núcleo y los transportes del proceso núcleo
// (vantare-core.rs y runtime/src/service.rs).
package app

import (
	"context"
	"math"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
)

const (
	// idleWait es la espera cuando una vuelta no ha producido nada nuevo.
	idleWait = 2 * time.Millisecond
	// maxWait no aplaza el cierre, la demanda ni la frescura más de un frame.
	maxWait = time.Second / 60
)

// Demand es la demanda de señales de los suscriptores (ipc.DemandSource).
type Demand interface {
	Revision() uint64
	Mask() uint64
}

// Drive hace avanzar c con adapter hasta que ctx se cancele. El reloj del núcleo
// es el tiempo transcurrido por speed. cycle se llama en cada vuelta; fresh dice
// si hay foto nueva: sin juego no la hay y la grabación tiene que seguir
// vigilando a storage (#2916). demand puede ser nil; report recibe cada fallo del
// adaptador cuando cambia de causa.
func Drive(ctx context.Context, c *core.Core, adapter domain.Adapter, speed float64, demand Demand,
	report func(error), cycle func(c *core.Core, fresh bool) error) error {
	start := time.Now()
	sent, lastError := uint64(0), ""
	demandRevision := uint64(math.MaxUint64)
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	var photo domain.Photo
	c.Latest(&photo)
	freshness := freshnessState(&photo.Snapshot)
	transitions := startTransitionLog()
	defer transitions.close()
	for ctx.Err() == nil {
		if demand != nil {
			if revision := demand.Revision(); revision != demandRevision {
				c.SetDemandMask(demand.Mask())
				if a, ok := adapter.(interface{ WantDamage(bool) }); ok {
					a.WantDamage(ipc.DemandFromMask(demand.Mask()).Contains(ipc.Damage))
				}
				demandRevision = revision
			}
		}
		// Un fallo del adaptador no para el núcleo.
		if err := c.Step(adapter, scale(time.Since(start), speed)); err == nil {
			lastError = ""
		} else if message := err.Error(); message != lastError {
			lastError = message
			report(err)
		}
		c.Latest(&photo)
		snapshot := &photo.Snapshot
		if current := freshnessState(snapshot); current != freshness {
			transitions.record("core", freshness, snapshot, c.FreshnessReason(), adapter.FreshnessDetail(snapshot))
			freshness = current
		}
		fresh := snapshot.Sequence > sent
		if fresh {
			sent = snapshot.Sequence
		}
		if err := cycle(c, fresh); err != nil {
			return err
		}
		next, hasNext := adapter.NextPoll()
		if hasNext {
			if deadline, ok := c.FreshnessDeadline(); ok {
				next = min(next, deadline)
			}
		}
		if wait := pollWait(next, hasNext, time.Since(start), speed, !fresh); wait > 0 {
			timer.Reset(wait)
			select {
			case <-ctx.Done():
			case <-timer.C:
			}
		}
	}
	return nil
}

func scale(d time.Duration, speed float64) time.Duration {
	return time.Duration(float64(d) * speed)
}

func pollWait(next time.Duration, hasNext bool, elapsed time.Duration, speed float64, idle bool) time.Duration {
	if !hasNext {
		if idle {
			return idleWait
		}
		return 0
	}
	left := max(next-scale(elapsed, speed), 0)
	return min(time.Duration(float64(left)/speed), maxWait)
}
