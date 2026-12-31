package main

// Banderas y coches averiados, a 50 m/s en la pista de 3 km: el jugador cruza
// meta por primera vez en el segundo 58 y luego cada 60.

import "vantare/core/internal/engineer"

type amarillaEn struct {
	de, a  float64
	sector int // desde 0
}

// averia es un coche, cada una el suyo, en la pista desde «de»: en metros del jugador, a v m/s.
type averia struct{ de, a, en, v float64 }

var (
	// Del siguiente sector; de uno ya pasado; una de dos segundos; y del propio.
	banderasAmarillas = []amarillaEn{{62, 70, 1}, {100, 108, 1}, {122, 124, 0}, {300, 306, 0}}
	banderasAzul      = []intervalo{{130, 215}}
	banderasNegra     = []intervalo{{220, 230}}
	banderasRoja      = []intervalo{{240, 250}}
	// Parado 800 m por delante; después, otro a 15 m/s.
	banderasAverias = []averia{{262, 340, 14000, 0}, {345, 372, 18150, 15}}
)

func banderasEsperado() []esperado {
	return []esperado{
		{en: 65, aviso: engineer.YellowSector2, que: "amarilla en el sector siguiente, a los 3 s"},
		{en: 72.95, aviso: engineer.Green, que: "se acaba la amarilla"},
		{en: 130, aviso: engineer.Blue, que: "bandera azul"},
		{en: 150, aviso: engineer.BlueRepeat, que: "la azul sigue"},
		{en: 170, aviso: engineer.BlueRepeat, que: "la azul sigue"},
		{en: 190, aviso: engineer.BlueRepeat, que: "tercera y última"},
		{en: 220, aviso: engineer.Black, que: "bandera negra"},
		{en: 240, aviso: engineer.Red, que: "bandera roja"},
		// A 400 m yendo a 50: ocho segundos. En la vuelta siguiente sigue ahí y
		// no se repite.
		{en: 270, aviso: engineer.StoppedCar, que: "coche parado delante"},
		{en: 303, aviso: engineer.YellowSector1, que: "amarilla en tu sector"},
		{en: 308.95, aviso: engineer.Green, que: "se acaba la amarilla"},
		// Se le gana a 35 m/s: a 280 m.
		{en: 359.9, aviso: engineer.SlowCar, que: "coche lento delante"},
	}
}

func guionBanderasLMU() *guion {
	g := &guion{nombre: "banderas-lmu", titulo: "Banderas en Le Mans Ultimate", dura: 380,
		piloto: pilotoGuion{salida: 100, tramos: []tramo{{0, 50}}}, esperado: banderasEsperado()}
	e := escenaLMU{amarillas: banderasAmarillas, azul: banderasAzul, negra: banderasNegra, roja: banderasRoja,
		averias: banderasAverias, gasolina: [][2]float64{{0, 90}, {380, 80}}}
	g.correr = func(b *banco, semilla uint64) error { return correrLMU(g, &e, b, semilla) }
	return g
}

func guionBanderasACC() *guion {
	g := &guion{nombre: "banderas-acc", titulo: "Banderas en Assetto Corsa Competizione", dura: 380,
		piloto: pilotoGuion{salida: 100, tramos: []tramo{{0, 50}}}, esperado: banderasEsperado()}
	// ACC no da la velocidad de los rivales: se deduce, con algo de retraso.
	for i := range g.esperado {
		if a := g.esperado[i].aviso; a == engineer.StoppedCar || a == engineer.SlowCar {
			g.esperado[i].margen = 150e6
		}
	}
	e := escenaACC{amarillas: banderasAmarillas, azul: banderasAzul, negra: banderasNegra, roja: banderasRoja,
		averias: banderasAverias}
	g.correr = func(b *banco, semilla uint64) error { return correrACC(g, &e, b, semilla) }
	return g
}
