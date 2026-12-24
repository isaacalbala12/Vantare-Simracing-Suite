// Package planreserve es el archivo con el que el Hub cuenta al núcleo la
// reserva de los planes de carrera aceptados.
package planreserve

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
)

const (
	// Name es el archivo, en la carpeta de datos del Hub.
	Name    = "strategy-reserve.json"
	version = 1
	// Limit es lo más que se lee de él.
	Limit    = 64 << 10
	maxPlans = 64
	maxLaps  = 1000
	maxName  = 256
)

// Plan es la reserva de un plan aceptado, en vueltas que han de sobrar.
type Plan struct {
	Track      string  `json:"track"`
	Class      string  `json:"class"`
	FuelLaps   float64 `json:"fuelLaps"`
	EnergyLaps float64 `json:"energyLaps"`
	// Lo que dura la carrera del plan: una reserva de resistencia no vale para
	// un sprint. A cero, no se sabe y no casa.
	RaceLaps    uint32  `json:"raceLaps"`
	RaceMinutes float64 `json:"raceMinutes"`
	AcceptedAt  string  `json:"acceptedAt"`
}

// valid: lo que no se pueda leer después no se escribe.
func (p *Plan) valid() bool {
	for _, laps := range [...]float64{p.FuelLaps, p.EnergyLaps} {
		if !(laps >= 0 && laps <= maxLaps) {
			return false
		}
	}
	return p.RaceMinutes >= 0 && !math.IsInf(p.RaceMinutes, 0) && len(p.Track) <= maxName && len(p.Class) <= maxName
}

type document struct {
	Version int    `json:"version"`
	Owner   string `json:"owner,omitempty"`
	Plans   []Plan `json:"plans"`
}

// Marshal escribe los planes que valen por orden de preferencia; nil si no hay
// ninguno. owner es de quién son si aún no están guardados en el documento.
func Marshal(plans []Plan, owner string) []byte {
	plans = slices.DeleteFunc(slices.Clone(plans), func(p Plan) bool { return !p.valid() })
	if len(plans) == 0 {
		return nil
	}
	data, err := json.Marshal(document{version, owner, plans[:min(len(plans), maxPlans)]})
	if err != nil || len(data) > Limit {
		return nil
	}
	return data
}

// Parse no admite nada a medias: un archivo dudoso es no tener reserva.
func Parse(data []byte) ([]Plan, error) {
	var header struct{ Version int }
	if err := json.Unmarshal(data, &header); err != nil {
		return nil, fmt.Errorf("no se entiende: %w", err)
	}
	if header.Version != version {
		return nil, fmt.Errorf("es de la versión %d y se esperaba la %d", header.Version, version)
	}
	var doc document
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("no se entiende: %w", err)
	}
	if len(doc.Plans) > maxPlans {
		return nil, errors.New("tiene demasiados planes")
	}
	for _, p := range doc.Plans {
		if !p.valid() {
			return nil, errors.New("tiene una reserva imposible")
		}
	}
	return doc.Plans, nil
}

// Foreign dice si el archivo lleva planes sin guardar de otra persona.
func Foreign(data []byte, person string) bool {
	var doc struct{ Owner string }
	return json.Unmarshal(data, &doc) == nil && doc.Owner != "" && doc.Owner != person
}

// Race es la carrera que dice el juego. Laps o Minutes a cero: no tiene ese
// límite.
type Race struct {
	Track, Class string
	Laps         uint32
	Minutes      float64
}

// Find es el primer plan para esta carrera. length dice que solo falla la
// duración.
func Find(plans []Plan, race Race) (plan Plan, ok, length bool) {
	for _, p := range plans {
		if !SameTrack(p.Track, race.Track) || !SameClass(p.Class, race.Class) {
			continue
		}
		if race.Laps > 0 && near(float64(p.RaceLaps), float64(race.Laps), 1) || race.Minutes > 0 && near(p.RaceMinutes, race.Minutes, 2) {
			return p, true, false
		}
		length = true
	}
	return Plan{}, false, length
}

// near admite un 10 % de diferencia, o least si es más.
func near(plan, race, least float64) bool {
	return plan > 0 && math.Abs(plan-race) <= max(plan/10, least)
}
