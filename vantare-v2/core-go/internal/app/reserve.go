package app

import (
	"context"
	"log"
	"os"
	"sync/atomic"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/guard"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/livestrategy"
	"vantare/core/internal/planreserve"
)

// reserveEvery es cada cuánto se mira si el archivo ha cambiado.
const reserveEvery = 5 * time.Second

// planReserves es lo último leído del archivo del Hub; nil hasta la primera vez.
// El disco solo lo toca su goroutine: la foto nunca lo espera.
type planReserves struct {
	plans atomic.Pointer[[]planreserve.Plan]
	path  string
	seen  os.FileInfo
	tried bool // seen vale
	stuck bool // está, pero ahora no se deja leer: se reintenta
}

func watchReserves(ctx context.Context, path string) *planReserves {
	r := &planReserves{path: path}
	guard.Go("reserva del plan", func() {
		ticker := time.NewTicker(reserveEvery)
		defer ticker.Stop()
		for {
			r.refresh()
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})
	return r
}

// refresh lee el archivo si no es el de la última vez.
func (r *planReserves) refresh() {
	info, err := os.Stat(r.path)
	if err != nil {
		info = nil
	}
	if r.tried && (info == nil) == (r.seen == nil) && (info == nil || info.ModTime().Equal(r.seen.ModTime()) && info.Size() == r.seen.Size()) {
		return
	}
	var plans []planreserve.Plan
	if info != nil {
		data, err := files.Read(r.path, planreserve.Limit)
		if err != nil && files.KindOf(err) != files.InvalidInput {
			if !r.stuck {
				log.Printf("vantare: reserva del plan sin leer, se reintenta: %v", err)
			}
			r.stuck = true
			return // mientras, vale lo último leído
		}
		if err == nil {
			plans, err = planreserve.Parse(data)
		}
		if err != nil {
			log.Printf("vantare: sin reserva del plan: %s: %v", planreserve.Name, err)
			plans = nil
		}
	}
	r.seen, r.tried, r.stuck = info, true, false
	r.plans.Store(&plans)
}

// reserveChoice recuerda para qué se eligió la reserva, para no repetirlo.
type reserveChoice struct {
	plans        *[]planreserve.Plan
	session      domain.SessionID
	track, class string
}

// reserve da la reserva para este circuito y esta clase; changed, si no es la de
// la última llamada. Sin saber dónde se corre o con qué, ninguna.
func (r *planReserves) reserve(s *domain.Snapshot, last *reserveChoice) (config livestrategy.Config, changed bool) {
	choice := reserveChoice{plans: r.plans.Load(), session: s.State.Session.ID}
	track, _ := s.State.Session.TrackName.LastKnown()
	if car := s.State.PlayerCar(); track != "" && car != nil && car.Class != nil {
		choice.track, choice.class = track, car.Class.Name
	}
	if choice.class == "" && last.class != "" && choice.session == last.session {
		return config, false // un hueco en los datos no cambia de circuito
	}
	if choice == *last {
		return config, false
	}
	*last = choice
	if choice.plans == nil || len(*choice.plans) == 0 || choice.class == "" {
		return config, true
	}
	plan, ok := planreserve.Find(*choice.plans, choice.track, choice.class)
	if !ok {
		log.Printf("vantare: sin reserva del plan: ninguno aceptado para %q con %q", choice.track, choice.class)
		return config, true
	}
	log.Printf("vantare: reserva del plan: %g vueltas de combustible y %g de energía en %q con %q", plan.FuelLaps, plan.EnergyLaps, choice.track, choice.class)
	config.Fuel.Laps, config.Energy.Laps = plan.FuelLaps, plan.EnergyLaps
	return config, true
}
