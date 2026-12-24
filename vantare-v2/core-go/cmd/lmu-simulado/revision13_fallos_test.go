//go:build r13fallos

package main

// Revisión 13: FALLA a propósito.
//
//	go test -tags r13fallos ./cmd/lmu-simulado -run R13Fallo -v

import (
	"bytes"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/lmu"
)

// La misma foto de LMU, con veFraction en la REST, para un Hyper y un GT3: el
// adaptador solo pasa la energía al primero.
func TestR13FalloEnergiaDelGT3(t *testing.T) {
	p, err := plantilla47()
	if err != nil {
		t.Fatal(err)
	}
	for _, class := range []string{"Hyper", "GT3"} {
		r := nuevaCarrera(p, 7, 10)
		r.coches[r.jugador].clase = class
		for range 200 {
			r.avanzar()
		}
		c := core.New(1)
		at := time.Second
		events := []lmu.ReplayEvent{
			{Kind: lmu.ReplayEventRest, At: at, StandingsStarted: at, SessionStarted: at, Standings: r.parrilla, Session: r.sesionREST},
			{Kind: lmu.ReplayEventShm, At: at, Frame: bytes.Clone(r.imagen)},
		}
		source := lmu.NewReplay("1.4.2.0", events)
		for _, e := range events {
			if err := c.Step(source, e.At); err != nil {
				t.Fatal(err)
			}
		}
		var photo domain.Photo
		c.Latest(&photo)
		c.Close()
		got := photo.State.Player.Fuel.Energy
		t.Logf("%s: energía %+v, estado de la sesión %+v", class, got, photo.State.Session.State)
		if _, ok := got.Current(); !ok {
			t.Errorf("%s: la REST da energía y el núcleo no la pasa", class)
		}
	}
}
