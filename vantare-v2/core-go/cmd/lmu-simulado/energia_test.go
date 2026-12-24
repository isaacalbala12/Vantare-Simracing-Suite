package main

import (
	"bytes"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/lmu"
)

// La misma foto de LMU, con veFraction en la REST, para tres clases: el
// adaptador pasa la energía a las dos que la usan.
func TestEnergiaPorClase(t *testing.T) {
	p, err := plantilla47()
	if err != nil {
		t.Fatal(err)
	}
	for _, class := range []string{"Hyper", "GT3", "LMP2"} {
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
		if _, ok := got.Current(); ok != (class != "LMP2") {
			t.Errorf("%s: energía %+v", class, got)
		}
	}
}
