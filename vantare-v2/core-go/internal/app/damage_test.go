package app

import (
	"context"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
)

type demandedMask struct{ signal ipc.Signal }

func (d *demandedMask) Revision() uint64 { return uint64(d.signal) }
func (d *demandedMask) Mask() uint64 {
	var demand ipc.Demand
	demand.Request(d.signal, 500)
	return demand.Mask()
}

type damageAdapter struct{ wanted []bool }

func (*damageAdapter) Poll(time.Duration) (domain.Observation, bool, error) {
	return domain.Observation{}, false, domain.ErrDisconnected
}
func (*damageAdapter) FreshnessDetail(*domain.Snapshot) string { return "" }
func (*damageAdapter) NextPoll() (time.Duration, bool)         { return 0, false }
func (a *damageAdapter) WantDamage(want bool)                  { a.wanted = append(a.wanted, want) }

// El adaptador solo oye que se quieren daños cuando algún suscriptor los pide.
func TestTheAdapterHearsWhetherDamageIsWanted(t *testing.T) {
	c := core.New(1)
	defer c.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	demand, adapter := &demandedMask{ipc.Pedals}, &damageAdapter{}
	cycles := 0
	err := Drive(ctx, c, adapter, 1, demand, func(error) {}, func(*core.Core, bool) error {
		switch cycles++; cycles {
		case 2:
			demand.signal = ipc.Damage
		case 4:
			demand.signal = ipc.Delta
		case 6:
			cancel()
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(adapter.wanted) != 3 || adapter.wanted[0] || !adapter.wanted[1] || adapter.wanted[2] {
		t.Fatalf("avisos: %v", adapter.wanted)
	}
}
