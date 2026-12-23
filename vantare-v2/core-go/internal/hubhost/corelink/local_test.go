package corelink

import (
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
)

// Lo local y lo del servicio comparten cola: nunca hay dos efectos a la vez, y
// cerrar sesión descarta lo local que esperaba.
func TestLocalEffectsNeverRaceTheAccount(t *testing.T) {
	q := newQueue(t)
	local := Local(func(Ask) (any, error) { return nil, nil })
	q.add(1, logout, fromUser)
	q.start(1)
	q.submit(2, local, fromUser, q.now)
	q.start(0)
	q.finish(1)
	q.fails(2, module.ErrDenied)

	q.submit(3, local, fromUser, q.now)
	q.start(3)
	q.add(4, logout, fromUser)
	q.submit(5, local, fromBackground, q.now)
	q.start(0)
	if !q.finish(3) {
		t.Fatal("finish")
	}
	q.start(4)
	q.finish(4)
	q.fails(5, module.ErrDenied)
}

type rights struct{ policy ipc.Policy }

func (r rights) Policy() ipc.Policy                        { return r.policy }
func (rights) AccountObservation() *ipc.AccountObservation { return nil }
func (rights) Close() error                                { return nil }

// El filtro que aplicaba vantare.exe a las órdenes que no son de acceso.
func TestTheGateKeepsLocalEffectsOutOfARaceAndWithoutRights(t *testing.T) {
	now, err := ipc.WallMS()
	if err != nil {
		t.Fatal(err)
	}
	policy := func(kind string, live bool, at uint64) ipc.Policy {
		return ipc.Policy{Version: ipc.ControlVersion, Epoch: 1, Revision: 1, CheckedAtMs: at, State: ipc.AccessState{Kind: kind}, Live: live}
	}
	for name, c := range map[string]struct {
		policy ipc.Policy
		runs   bool
	}{
		"en el menú":          {policy(ipc.AccessStateActive, false, now), true},
		"en carrera":          {policy(ipc.AccessStateActive, true, now), false},
		"en carrera sin pago": {policy(ipc.AccessStateExpired, true, now), true},
		"política vieja":      {policy(ipc.AccessStateActive, false, now-60_000), false},
		"sin política":        {ipc.Policy{}, false},
	} {
		l := &Link{rights: rights{c.policy}, requests: make(chan request, 1), replies: make(chan response, 4)}
		l.serviceOK.Store(true)
		if err := l.Request(1, Local(func(Ask) (any, error) { return "hecho", nil }), time.Now()); err != nil {
			t.Fatal(name, err)
		}
		if sent := len(l.requests) == 1; sent != c.runs {
			t.Fatal(name, sent)
		}
		if !c.runs {
			// Rechazado: el módulo recibe un valor que no es el suyo.
			if id, value, err, ok := l.Reply(time.Now()); !ok || id != 1 || value != nil || err != nil {
				t.Fatal(name, id, value, err, ok)
			}
		}
	}
}
