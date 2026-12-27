package main

import (
	"bytes"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/lmu"
)

// verCarreraSi entrega solo las fotos que llegan; retocar las ve todas.
func verCarreraSi(t *testing.T, r *carrera, segundos int, llega func(float64) bool, retocar func(float64, []byte), ver func(float64, *domain.State)) {
	t.Helper()
	c := core.New(1)
	defer c.Close()
	var foto domain.Photo
	ids := map[string]domain.CarID{}
	r.soloED = true
	for paso := range segundos * 60 {
		r.avanzar()
		if r.pasos%pasosPorScoring != 0 {
			continue
		}
		imagen := bytes.Clone(r.imagen)
		at := time.Duration(paso) * time.Second / 60
		retocar(at.Seconds(), imagen)
		if !llega(at.Seconds()) {
			continue
		}
		o, ok, err := lmu.NewReplay("1.4.2.0", []lmu.ReplayEvent{{Kind: lmu.ReplayEventShm, At: at, Frame: imagen}}).Poll(at)
		if !ok || err != nil {
			t.Fatal(ok, err)
		}
		var player domain.CarID
		for i := range o.State.Cars {
			car := &o.State.Cars[i]
			id, visto := ids[car.Driver.Name]
			if !visto {
				id = domain.CarID(len(ids) + 1)
				ids[car.Driver.Name] = id
			}
			if o.State.Player.Car == car.ID {
				player = id
			}
			car.ID = id
		}
		o.State.Player.Car = player
		if err := c.Observe(&o); err != nil {
			t.Fatal(err)
		}
		c.Latest(&foto)
		ver(at.Seconds(), &foto.State)
	}
}
