package livestrategy

// Consumo guardado de otras sesiones con el mismo coche y circuito. Sirve solo
// mientras no hay ninguna vuelta propia medida.

import (
	"math"
	"slices"

	"vantare/core/internal/domain"
)

// Key dice de qué coche y circuito es un consumo. La longitud distingue los
// trazados. Vehicle es el modelo si la fuente lo da; si no, la inscripción.
type Key struct {
	Simulator, Class, Vehicle, Track string
	LengthM                          int
}

// KeyOf es false mientras no se sepan coche y circuito enteros.
func KeyOf(photo *domain.Snapshot) (Key, bool) {
	s := &photo.State
	car := s.PlayerCar()
	vehicle := ""
	if car != nil {
		if vehicle = s.Player.Model; vehicle == "" {
			vehicle = car.Vehicle
		}
	}
	track, _ := s.Session.TrackName.LastKnown()
	length, _ := s.Session.TrackLengthM.LastKnown()
	if car == nil || car.Class == nil || vehicle == "" || track == "" || !finite(length) || length <= 0 {
		return Key{}, false
	}
	return Key{photo.Origin.Source.Simulator, car.Class.Name, vehicle, track, int(math.Round(length/10) * 10)}, true
}

// Lap es lo gastado en una vuelta limpia: litros y fracción de energía virtual;
// 0, sin medir.
type Lap struct {
	Fuel   float64 `json:"fuel"`
	Energy float64 `json:"energy,omitempty"`
}

// Stored es el consumo guardado: el alto, con el que se calcula, y el típico
// (la mediana), que decide si hay motivo para decir algo. 0, no hay.
type Stored struct{ Fuel, Energy, FuelTypical, EnergyTypical float64 }

// High resume las vueltas guardadas, sin las que se apartan mucho de la
// mediana. El alto es el percentil 90, pero nunca la más alta: con pocas
// vueltas una rara mandaría.
func High(laps []Lap) Stored {
	high := func(of func(Lap) float64) (float64, float64) {
		var all []float64
		for _, l := range laps {
			if v := of(l); finite(v) && v > 0 {
				all = append(all, v)
			}
		}
		if len(all) < minSamples {
			return 0, 0
		}
		slices.Sort(all)
		median := all[len(all)/2]
		all = slices.DeleteFunc(all, func(v float64) bool { return v < 0.7*median || v > 1.4*median })
		n := len(all)
		return all[max(0, min(int(math.Ceil(0.9*float64(n))), n-1)-1)], all[n/2]
	}
	var s Stored
	s.Fuel, s.FuelTypical = high(func(l Lap) float64 { return l.Fuel })
	s.Energy, s.EnergyTypical = high(func(l Lap) float64 { return l.Energy })
	return s
}

const (
	// Con menos agua que esto la pista cuenta como seca.
	dryBelow = 0.05
	// Menos que esto no es una vuelta rodando.
	leastLapL = 0.25
)

// damp dice si la pista ya no cuenta como seca.
func damp(w *domain.Weather) bool {
	wetness, _ := w.TrackWetness.Current()
	rain, _ := w.Rain.Current()
	return max(wetness, rain) >= dryBelow
}

// Recorder mide las vueltas limpias y secas de una sesión, de cualquier tipo,
// se pida o no el consejo.
type Recorder struct {
	me           lapTrack
	fuel, energy lapMeter
	laps         uint32
}

// Observe devuelve la vuelta que acaba de cerrarse, si vale.
func (r *Recorder) Observe(photo *domain.Snapshot) (Lap, bool) {
	s := &photo.State
	car := s.PlayerCar()
	now := photo.Origin.ReceivedAt
	if car == nil || s.DrivingSituation.OffTrack() || s.SourceState != domain.SourceStateLive ||
		neutralized(s) || !green(&s.Session) || damp(&s.Session.Weather) {
		r.fuel.interrupt()
		r.energy.interrupt()
		return Lap{}, false
	}
	at, situated := r.me.observe(car, s.Session.TrackLengthM, now)
	pits, ok := car.InPits.Current()
	if !situated || !ok {
		r.fuel.interrupt()
		r.energy.interrupt()
		return Lap{}, false
	}
	f := &s.Player.Fuel
	level, capacity, fuelOK := levels(f.LevelL, f.CapacityL)
	energy, _, energyOK := levels(f.Energy, domain.Reliable(1.0))
	energyOK = energyOK && car.Class != nil && domain.VirtualEnergy(car.Class.Name) == domain.EnergyUsed
	r.fuel.observe(at, level, fuelOK, pits, 0.05)
	r.energy.observe(at, energy, energyOK, pits, 0.005)
	closed := at.laps == r.laps+1
	r.laps = at.laps
	if !closed {
		return Lap{}, false
	}
	used := r.fuel.samples(at.laps-1, at.laps)
	if used.count != 1 || used.sum < leastLapL || used.sum > capacity/2 {
		return Lap{}, false
	}
	lap := Lap{Fuel: used.sum}
	if ve := r.energy.samples(at.laps-1, at.laps); ve.count == 1 && ve.sum <= 0.5 {
		lap.Energy = ve.sum
	}
	return lap, true
}
