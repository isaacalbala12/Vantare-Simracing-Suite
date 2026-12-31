package main

// La carrera que se escucha: siete minutos en Imola, de la salida al final.

import (
	"math"

	"vantare/core/internal/engineer"
)

const (
	carreraPista = "autodromo-enzo-e-dino-ferrari"
	carreraLargo = 4900.7
	carreraDura  = 430.0
)

func guionCarrera() *guion {
	g := &guion{nombre: "carrera", titulo: "Carrera en Imola", principal: true, pista: carreraPista, dura: carreraDura}
	e := escenaLMU{
		rivales: []rival{
			// El pelotón de la salida.
			{de: 6, a: 9, lado: -2.5}, {de: 11, a: 14, lado: 2.5}, {de: 15, a: 19, lado: 2.5}, {de: 16, a: 19, lado: -2.5},
			{de: 48, a: 51, lado: 2.5}, {de: 112, a: 115, lado: -2.5}, {de: 139, a: 143, lado: 2.5},
			{de: 236, a: 239, lado: -2.5}, {de: 400, a: 403, lado: 2.5}, {de: 421, a: 424, lado: -2.5},
		},
		amarilla: []intervalo{{27, 34}, {228, 235}, {408, 415}},
		azul:     []intervalo{{196, 202}, {312, 318}, {392, 398}},
		pelea:    []intervalo{{100, 172}},
		// Entra justo antes de meta y sale en el primer sector, como en Imola.
		enBoxes:   []intervalo{{346, 382}},
		parado:    []intervalo{{354, 364}},
		limitador: []intervalo{{348, 385}},
		// Depósito corto: medio en plena pelea, dos litros, uno y a repostar.
		gasolina: [][2]float64{{0, 52}, {128, 45.05}, {129, 44.9}, {282, 2.6}, {296, 2.01}, {297, 1.9}, {326, 1.05}, {327, 0.9},
			{354, 0.6}, {364, 60}, {carreraDura, 52}},
	}
	g.piloto = pilotoGuion{salida: 5, vuelta: carreraLargo}
	g.correr = func(b *banco, semilla uint64) error {
		if err := pilotar(&g.piloto, carreraPista, &e, carreraDura); err != nil {
			return err
		}
		return correrLMU(g, &e, b, semilla)
	}
	return g
}

// pilotar saca la traza del piloto: sale parado, rueda el trazado y en boxes va
// al limitador y se detiene.
func pilotar(p *pilotoGuion, pista string, e *escenaLMU, dura float64) error {
	perfil, err := perfilDe(pista)
	if err != nil {
		return err
	}
	dt := radioPaso.Seconds()
	p.traza = p.traza[:0]
	estado := pedales{s: p.salida}
	for k := range int(math.Round(dura / dt)) {
		t, tope := float64(k)*dt, puntaMps
		switch {
		case dentro(t, e.parado):
			tope = 0
		case dentro(t, e.enBoxes):
			tope = limiteBoxes
		}
		estado = perfil.paso(estado, dt, tope)
		p.traza = append(p.traza, estado)
	}
	return nil
}

// noUrgente es lo que puede esperar un hueco.
func noUrgente(i engineer.Intent) bool {
	switch i {
	case engineer.FuelHalf, engineer.FuelTwo, engineer.FuelOne, engineer.PitEntry, engineer.PitExit:
		return true
	}
	return false
}
