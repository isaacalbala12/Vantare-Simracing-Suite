package main

import (
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/lmu"
)

// El coche simulado se va dañando durante la carrera y el núcleo lo ve: golpes,
// alerón, rueda y nombre del coche; en boxes se repara.
func TestDanosSimulados(t *testing.T) {
	p, err := plantilla47()
	if err != nil {
		t.Fatal(err)
	}
	r := nuevaCarrera(p, 7, 10)
	r.soloED = true
	yo := &r.coches[r.jugador]
	ver := func(segundos float64) domain.Damage {
		for r.reloj < segundos {
			yo.combustible = yo.capacidad // que no pare
			r.avanzar()
		}
		for r.pasos%pasosPorScoring != 0 {
			r.avanzar()
		}
		c := core.New(1)
		defer c.Close()
		if err := c.Step(lmu.NewReplay("1.4.2.0", []lmu.ReplayEvent{{Kind: lmu.ReplayEventShm, At: time.Second, Frame: r.imagen}}), time.Second); err != nil {
			t.Fatal(err)
		}
		var foto domain.Photo
		c.Latest(&foto)
		return foto.State.Player.Damage
	}
	inicio := r.reloj
	if d := ver(inicio + 1); d.Body.Value != 1 || d.VehicleFile.Value == "" {
		t.Fatalf("al empezar: %+v", d)
	}
	antes := string(r.garaje) + string(r.estimacion)
	d := ver(inicio + 9*golpeCada + 1)
	if d.Body.Value >= 1 || !d.PartDetached.Value || !d.WheelsDetached.Value[0] || d.Zones.Value == ([8]uint8{}) {
		t.Fatalf("golpeado: %+v", d)
	}
	if string(r.garaje)+string(r.estimacion) == antes || yo.reparacion() <= 0 {
		t.Fatalf("garaje %s %s", r.garaje, r.estimacion)
	}
	yo.estado, yo.quieto = parado, 5
	r.golpear()
	if yo.reparacion() != 0 {
		t.Errorf("en boxes no se repara: %v", yo.reparacion())
	}
}
