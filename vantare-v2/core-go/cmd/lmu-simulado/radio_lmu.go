package main

import (
	"encoding/json"
	"time"

	"vantare/core/internal/engineer"
	"vantare/core/internal/lmu"
)

const radioPlantilla = "testdata/rust-port/lmu47-high-rate-60s.tar.gz"

// radioGrabacion es el corpus del que sale la imagen de LMU_Data.
var radioGrabacion = radioPlantilla

type rival struct {
	de, a float64
	lado  float64 // m a la izquierda
	// detras son los metros a los que se queda por detrás; solo en ACC.
	detras float64
}

// escenaLMU es lo que se ve en la pista en cada segundo.
type escenaLMU struct {
	amarilla, azul, sector []intervalo
	enBoxes, parado        []intervalo
	limitador              []intervalo
	rivales                []rival
	gasolina               [][2]float64 // segundo y litros, lineal entre puntos
}

func litros(puntos [][2]float64, t float64) float64 {
	for i := 1; i < len(puntos); i++ {
		a, b := puntos[i-1], puntos[i]
		if t < b[0] {
			return a[1] + (b[1]-a[1])*(t-a[0])/(b[0]-a[0])
		}
	}
	return puntos[len(puntos)-1][1]
}

func guionLMU() *guion {
	g := &guion{nombre: "lmu", titulo: "Le Mans Ultimate", dura: 420,
		piloto: pilotoGuion{salida: 2500, tramos: []tramo{{0, 50}, {241, 16}, {250, 0}, {262, 16}, {287, 50}}},
		hueco:  []intervalo{{340, 350}},
	}
	e := escenaLMU{
		rivales: []rival{{de: 20, a: 24, lado: 2.5}, {de: 30, a: 34, lado: -2.5}, {de: 40, a: 46, lado: 2.5},
			{de: 42, a: 46, lado: -2.5}, {de: 95.5, a: 98, lado: 2.5}, {de: 100, a: 104, lado: 2.5}, {de: 100.5, a: 104, lado: -2.5}},
		amarilla:  []intervalo{{50, 56}, {80, 86}, {95, 98}, {129.5, 134}, {339.5, 355}},
		azul:      []intervalo{{60, 66}, {80, 86}},
		sector:    []intervalo{{170, 176}},
		enBoxes:   []intervalo{{240, 284}},
		parado:    []intervalo{{250, 262}},
		limitador: []intervalo{{244, 287}},
		gasolina:  [][2]float64{{0, 47}, {140, 46}, {160, 44}, {200, 2.5}, {210, 1.5}, {230, 0.5}, {252, 0.5}, {260, 90}, {420, 80}},
	}
	p := &g.piloto
	vuelta := func(n int, que string) esperado {
		return esperado{en: p.llega(float64(n) * radioVueltaM), aviso: engineer.LapCompleted, cortado: true, que: que, defecto: vueltaCortada}
	}
	g.esperado = []esperado{
		vuelta(1, "cruza meta"),
		{en: 20, aviso: engineer.CarLeft, que: "coche a la izquierda"},
		{en: 30, aviso: engineer.CarRight, que: "coche a la derecha"},
		{en: 40, aviso: engineer.CarLeft, que: "coche a la izquierda"},
		{en: 42, aviso: engineer.ThreeWide, que: "llega otro por la derecha"},
		{en: 50, aviso: engineer.Yellow, que: "amarilla general"},
		{en: 60, aviso: engineer.Blue, que: "bandera azul"},
		vuelta(2, "cruza meta"),
		{en: 80, aviso: engineer.Yellow, que: "amarilla y azul a la vez"},
		{en: 80, aviso: engineer.Blue, tras: []engineer.Intent{engineer.Yellow}, que: "la azul espera a la amarilla"},
		{en: 95, aviso: engineer.Yellow, cortado: true, que: "amarilla que el spotter va a pisar", motivo: engineer.TracePreempted},
		{en: 95.5, aviso: engineer.CarLeft, que: "coche al lado mientras suena la amarilla"},
		{en: 100, aviso: engineer.CarLeft, cortado: true, que: "coche a la izquierda"},
		{en: 100.5, aviso: engineer.ThreeWide, que: "otro aviso urgente encima del urgente"},
		{en: 129.5, aviso: engineer.Yellow, que: "amarilla justo antes de meta"},
		{en: 150, aviso: engineer.FuelHalf, que: "baja a 45 de 90 litros"},
		vuelta(4, "cruza meta"),
		{en: 205, aviso: engineer.FuelTwo, que: "baja a 2 litros"},
		{en: 220, aviso: engineer.FuelOne, que: "baja a 1 litro"},
		{en: 240, aviso: engineer.EngageLimiter, que: "entra en boxes sin limitador"},
		{en: 240, aviso: engineer.PitEntry, tras: []engineer.Intent{engineer.EngageLimiter}, que: "entra en boxes"},
		{en: 252.05, aviso: engineer.FuelTwo, cortado: true, que: "repostando pasa de 1 litro",
			defecto: "dice que quedan dos litros mientras el depósito se está llenando"},
		{en: 252.15, aviso: engineer.FuelHalf, que: "repostando pasa de 2 litros",
			defecto: "dice que queda medio depósito mientras el depósito se está llenando"},
		vuelta(5, "cruza meta dentro del carril de boxes"),
		{en: 284, aviso: engineer.DisengageLimiter, que: "sale de boxes con el limitador puesto"},
		{en: 284, aviso: engineer.PitExit, tras: []engineer.Intent{engineer.DisengageLimiter}, que: "sale de boxes"},
		{en: 339.5, aviso: engineer.Yellow, cortado: true, que: "amarilla cortada por la pérdida de datos", motivo: engineer.TraceReset},
		{en: 350, aviso: engineer.Yellow, que: "vuelven los datos y la amarilla sigue"},
		vuelta(7, "cruza meta"),
	}
	g.tirado(p.llega(3*radioVueltaM), engineer.LapCompleted, engineer.TraceOutdated)
	g.falta = []silencio{{170, engineer.Yellow, "amarilla de sector: LMU la da por sector y el Ingeniero solo mira las de sesión o de coche"}}
	g.correr = func(b *banco, semilla uint64) error { return correrLMU(g, &e, b, semilla) }
	return g
}

func correrLMU(g *guion, e *escenaLMU, b *banco, semilla uint64) error {
	base, err := cargarPlantilla(radioGrabacion)
	if err != nil {
		return err
	}
	if err := base.cambiarCircuito("Vantare Simulado", radioVueltaM, ""); err != nil {
		return err
	}
	r := nuevaCarrera(base, semilla, 10)
	inicio := r.reloj
	yo := &r.coches[r.jugador]
	// Por el centro: los rivales del guion se ponen a 2,5 m a cada lado.
	yo.capacidad, yo.desvio = 90, 0.001
	var otros []*coche
	for i := range r.coches {
		c := &r.coches[i]
		if i != r.jugador {
			c.estado, c.azul = enPista, false
			otros = append(otros, c)
		}
	}
	pasos := int(seg(g.dura) / radioPaso)
	var eventos []lmu.ReplayEvent
	for k := range pasos {
		at := radioBase + time.Duration(k)*radioPaso
		if dentro((time.Duration(k) * radioPaso).Seconds(), g.hueco) {
			continue
		}
		// La imagen es siempre el mismo búfer: se reescribe antes de cada lectura.
		// Cada respuesta REST vuelve a leerlo, así que sale una foto por paso,
		// al ritmo al que la tubería real manda frames al Ingeniero.
		eventos = append(eventos, lmu.ReplayEvent{Kind: lmu.ReplayEventRest, At: at, StandingsStarted: at, SessionStarted: at})
		if len(eventos) == 1 {
			eventos = append(eventos, lmu.ReplayEvent{Kind: lmu.ReplayEventShm, At: at, Frame: r.imagen})
		}
	}
	fuente := lmu.NewReplay("1.4.2.0", eventos)
	siguiente := 0
	for k := range pasos {
		b.ahora = time.Duration(k) * radioPaso
		t := b.ahora.Seconds()
		if !dentro(t, g.hueco) {
			s, v := g.piloto.estado(t)
			r.reloj = inicio + t
			yo.s, yo.v, yo.combustible = s, v, litros(e.gasolina, t)
			yo.estado, yo.azul = enPista, dentro(t, e.azul)
			switch {
			case dentro(t, e.parado):
				yo.estado = parado
			case dentro(t, e.enBoxes):
				yo.estado = entrando
			}
			// El resto rueda lejos; los del guion se ponen en paralelo.
			for i, c := range otros {
				c.s, c.v, c.desvio = s+600+40*float64(i), 50, 0
			}
			for i, o := range e.rivales {
				if t >= o.de && t < o.a {
					c := otros[i]
					c.s, c.v, c.desvio = s, v, o.lado
				}
			}
			r.amarilla = -1
			if dentro(t, e.sector) {
				r.amarilla = r.sector(s - radioVueltaM*float64(int(s/radioVueltaM)))
			}
			r.escribir(true)
			fila := r.imagen[telemetriaBase+r.jugador*telemetriaPaso:]
			fila[604] = 0
			if dentro(t, e.limitador) {
				fila[604] = 1
			}
			sectores, general := []string{"GREEN", "GREEN", "GREEN"}, 0
			if r.amarilla >= 0 {
				sectores[r.amarilla] = "YELLOW"
			}
			if dentro(t, e.amarilla) {
				general = 2
			}
			sesion, err := json.Marshal(map[string]any{"session": "RACE1", "trackName": r.p.pista.nombre, "sectorFlag": sectores,
				"yellowFlagState": general, "currentEventTime": r.reloj, "numberOfVehicles": len(r.coches), "inRealtime": true})
			if err != nil {
				return err
			}
			eventos[siguiente].Standings, eventos[siguiente].Session = r.parrilla, sesion
			lecturas := 1
			if siguiente == 0 {
				lecturas = 2 // la primera respuesta llega antes que la imagen
			}
			siguiente += lecturas
			for range lecturas {
				if err := b.leer(fuente); err != nil {
					return err
				}
			}
		}
		if err := b.latir(); err != nil {
			return err
		}
	}
	return nil
}
