// Package planreserve es el archivo con el que el Hub cuenta al núcleo la
// reserva de los planes de carrera aceptados.
package planreserve

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

const (
	// Name es el archivo, en la carpeta de datos del Hub.
	Name    = "strategy-reserve.json"
	version = 1
	// Limit es lo más que se lee de él.
	Limit    = 64 << 10
	maxPlans = 64
	maxLaps  = 1000
)

// Plan es la reserva de un plan aceptado, en vueltas que han de sobrar.
type Plan struct {
	Track      string  `json:"track"`
	Class      string  `json:"class"`
	FuelLaps   float64 `json:"fuelLaps"`
	EnergyLaps float64 `json:"energyLaps"`
	AcceptedAt string  `json:"acceptedAt"`
}

type document struct {
	Version int    `json:"version"`
	Plans   []Plan `json:"plans"`
}

// Marshal escribe los planes por orden de preferencia; nil si no hay ninguno.
func Marshal(plans []Plan) []byte {
	if len(plans) == 0 {
		return nil
	}
	data, err := json.Marshal(document{version, plans[:min(len(plans), maxPlans)]})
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
		for _, laps := range [...]float64{p.FuelLaps, p.EnergyLaps} {
			if math.IsNaN(laps) || laps < 0 || laps > maxLaps {
				return nil, errors.New("tiene una reserva imposible")
			}
		}
	}
	return doc.Plans, nil
}

// Find es el primer plan para el circuito y la clase que dice el juego.
func Find(plans []Plan, track, class string) (Plan, bool) {
	for _, p := range plans {
		if SameTrack(p.Track, track) && SameClass(p.Class, class) {
			return p, true
		}
	}
	return Plan{}, false
}
