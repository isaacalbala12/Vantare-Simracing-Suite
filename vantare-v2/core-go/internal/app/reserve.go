package app

import (
	"context"
	"errors"
	"io/fs"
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
	if errors.Is(err, fs.ErrNotExist) {
		info, err = nil, nil
	}
	if err != nil {
		r.retry(err)
		return
	}
	if r.tried && (info == nil) == (r.seen == nil) && (info == nil || info.ModTime().Equal(r.seen.ModTime()) && info.Size() == r.seen.Size()) {
		return
	}
	var plans []planreserve.Plan
	if info != nil {
		data, err := files.Read(r.path, planreserve.Limit)
		if err != nil && files.KindOf(err) != files.InvalidInput {
			r.retry(err)
			return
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

// retry deja lo último leído mientras el archivo no se deje mirar.
func (r *planReserves) retry(err error) {
	if !r.stuck {
		log.Printf("vantare: reserva del plan sin leer, se reintenta: %v", err)
	}
	r.stuck = true
}

// reserveChoice recuerda para qué se eligió la reserva, para no repetirlo.
type reserveChoice struct {
	plans   *[]planreserve.Plan
	session domain.SessionID
	race    planreserve.Race // vacía mientras no se sepa entera
}

// raceOf es la carrera en curso; vacía si no lo es o falta algún dato.
func raceOf(s *domain.State) (race planreserve.Race) {
	kind, _ := s.Session.Kind.LastKnown()
	track, _ := s.Session.TrackName.LastKnown()
	laps, _ := s.Session.LapsTotal.LastKnown()
	end, _ := s.Session.Timing.ScheduledEndS.LastKnown()
	car := s.PlayerCar()
	if kind.Tag != domain.SessionKindRace || track == "" || car == nil || car.Class == nil || laps == 0 && end <= 0 {
		return race
	}
	return planreserve.Race{Track: track, Class: car.Class.Name, Laps: laps, Minutes: max(end, 0) / 60}
}

// reserve da la reserva para esta carrera; changed, si no es la de la última
// llamada. Sin saber qué carrera es, ninguna.
func (r *planReserves) reserve(s *domain.Snapshot, last *reserveChoice) (config livestrategy.Config, changed bool) {
	choice := reserveChoice{r.plans.Load(), s.State.Session.ID, raceOf(&s.State)}
	unknown := choice.race == planreserve.Race{}
	if unknown && choice.session == last.session && last.race != choice.race || choice == *last {
		return config, false // un hueco en los datos no cambia de carrera
	}
	*last = choice
	if choice.plans == nil || len(*choice.plans) == 0 || unknown {
		return config, true
	}
	race := choice.race
	plan, ok, length := planreserve.Find(*choice.plans, race)
	switch {
	case ok:
		log.Printf("vantare: reserva del plan: %g vueltas de combustible y %g de energía en %q con %q", plan.FuelLaps, plan.EnergyLaps, race.Track, race.Class)
		config.Fuel.Laps, config.Energy.Laps = plan.FuelLaps, plan.EnergyLaps
	case length:
		log.Printf("vantare: sin reserva del plan: el de %q con %q es para otra duración (esta: %d vueltas, %.0f min)", race.Track, race.Class, race.Laps, race.Minutes)
	default:
		log.Printf("vantare: sin reserva del plan: ninguno aceptado para %q con %q", race.Track, race.Class)
	}
	return config, true
}
