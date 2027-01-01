package main

// Dos guiones con el motor de estrategia real (internal/livestrategy) conectado
// al núcleo como en internal/app/strategy.go:
//   - parada: carrera LMU de 21 vueltas en Imola (LMP2, sin energía virtual)
//     con depósito para unas 13, consumo guardado de otro día (un 2 % distinto)
//     y consumo variable con semilla fija, entrada aprendida de dos rivales, un
//     salto deliberado de la primera orden y parada en la vuelta siguiente.
//   - practica: tanda de práctica en Imola con un Hypercar y energía virtual
//     que baja hasta 1 vuelta restante, acabando con una parada en boxes.

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"path/filepath"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/engineer"
	"vantare/core/internal/livestrategy"
	"vantare/core/internal/lmu"
)

const (
	paradaVueltas  = 21
	paradaCap      = 90.0
	paradaGasto    = 6.9 // L por vuelta: unas 13,0 vueltas brutas (~12 seguras)
	paradaEntrada  = carreraLargo - entradaBoxes
	practicaCap    = 90.0
	practicaGastoL = 4.0   // L por vuelta: el combustible sobra
	practicaGastoE = 0.088 // fracción VE por vuelta: ~11,4 vueltas por carga
	// estrategiaCada replica adviceEvery de internal/app/strategy.go.
	estrategiaCada = 200 * time.Millisecond
)

// consumoGuardadoParada simula 10 vueltas limpias de otro día con una media un
// 2 % inferior a la de esta carrera, resumidas con livestrategy.High igual que
// internal/app/consumption.go.
func consumoGuardadoParada() livestrategy.Stored {
	azar := rand.New(rand.NewPCG(9001, 3049))
	laps := make([]livestrategy.Lap, 10)
	for i := range laps {
		laps[i] = livestrategy.Lap{Fuel: paradaGasto * 0.98 * (1 + (azar.Float64()*2-1)*0.02)}
	}
	return livestrategy.High(laps)
}

// estrategiaGuion es core.Derivation con livestrategy y RaceLaps, igual que el
// producto (internal/app/strategy.go), pero sin reserva del plan ni disco.
type estrategiaGuion struct {
	motor  *livestrategy.Engine
	laps   livestrategy.RaceLaps
	ultima domain.Quality[domain.Strategy]
	en     time.Duration
	sesion domain.SessionID
	coche  domain.CarID
}

func nuevaEstrategiaGuion() *estrategiaGuion {
	return &estrategiaGuion{motor: livestrategy.New(livestrategy.Config{})}
}

func (e *estrategiaGuion) Derive(s *domain.Snapshot) {
	porReloj := e.laps.Update(s)
	queda := &s.State.Session.LapsRemaining
	if queda.Level == domain.QualityUnavailable || porReloj.Level != domain.QualityUnavailable && porReloj.Value < queda.Value {
		*queda = porReloj
	}
	player := s.State.Player
	if player == nil {
		e.ultima = domain.Quality[domain.Strategy]{}
		return
	}
	if s.State.Session.ID != e.sesion || player.Car != e.coche {
		e.sesion, e.coche = s.State.Session.ID, player.Car
		e.ultima = domain.Quality[domain.Strategy]{}
	}
	ahora := s.Origin.ReceivedAt
	if e.ultima.Level == domain.QualityUnavailable || ahora < e.en || ahora-e.en >= estrategiaCada {
		e.en = ahora
		advice := e.motor.Update(s, ahora)
		e.ultima = domain.Estimated(advice.Published())
	}
	player.Strategy = e.ultima
}

// cronometroJugador mantiene inicioVuelta y los parciales del jugador al ritmo
// real de Imola, para que LapElapsedS y LastSectorsS sean fiables.
type cronometroJugador struct {
	vuelta int
	sector int
	inicio float64
	s1     float64
	s12    float64
}

func (c *cronometroJugador) iniciar(reloj float64, vuelta int) {
	c.vuelta, c.sector, c.inicio = vuelta, 0, reloj
}

func (c *cronometroJugador) actualizar(yo *coche, r *carrera, reloj, largo float64) {
	en := math.Mod(yo.s, largo)
	vuelta := int(yo.s/largo) + 1
	sec := r.sector(en)
	if vuelta > c.vuelta {
		if c.s1 > 0 && c.s12 > c.s1 {
			yo.ultS1, yo.ultS12, yo.ultima = c.s1, c.s12, reloj-c.inicio
			if yo.mejor == 0 || yo.ultima < yo.mejor {
				yo.mejor = yo.ultima
			}
		}
		c.vuelta, c.sector, c.inicio, c.s1, c.s12 = vuelta, 0, reloj, 0, 0
	} else if sec != c.sector {
		if c.sector == 0 && sec == 1 {
			c.s1 = reloj - c.inicio
		} else if c.sector == 1 && sec == 2 {
			c.s12 = reloj - c.inicio
		}
		c.sector = sec
	}
	yo.inicioVuelta, yo.s1, yo.s12 = c.inicio, c.s1, c.s12
}

// rivalAprendizaje simula un rival rodando por pista y entrando en boxes en
// paradaEntrada con desplazamiento lateral suave para no dar un salto en pose.
type rivalAprendizaje struct {
	c        *coche
	s        float64
	enBoxes  bool
	enBoxesT float64
	fin      bool
	inicio   float64
}

func (ra *rivalAprendizaje) paso(t, dt, largo float64) {
	if ra.fin || t < ra.inicio {
		return
	}
	const vel = 52.0
	if !ra.enBoxes {
		ra.s += vel * dt
		if math.Mod(ra.s, largo) >= paradaEntrada {
			ra.enBoxes, ra.enBoxesT = true, 0
		}
		ra.c.s, ra.c.v, ra.c.estado, ra.c.desvio = ra.s, vel, enPista, 0.001
		return
	}
	ra.enBoxesT += dt
	ra.s += limiteBoxes * dt
	ra.c.desvio = min(14, 0.001+ra.enBoxesT*7)
	ra.c.s, ra.c.v, ra.c.estado = ra.s, limiteBoxes, entrando
	if ra.s >= largo+salidaBoxes {
		ra.fin, ra.c.estado = true, enPista
	}
}

type filaParrillaGuion struct {
	CarNumber     string  `json:"carNumber"`
	Flag          string  `json:"flag"`
	LapsCompleted int     `json:"lapsCompleted"`
	Pitstops      int     `json:"pitstops"`
	Player        bool    `json:"player"`
	Position      int     `json:"position"`
	SlotID        int32   `json:"slotID"`
	VeFraction    float64 `json:"veFraction"`
	VehicleName   string  `json:"vehicleName"`
}

func parrillaGuion(r *carrera, energiaJugador float64, tieneEnergia bool) ([]byte, error) {
	filas := make([]filaParrillaGuion, len(r.coches))
	for i := range r.coches {
		c := &r.coches[i]
		bandera := "GREEN"
		if c.azul {
			bandera = "BLUE"
		}
		if c.negra {
			bandera = "BLACK"
		}
		ve := c.combustible / c.capacidad
		if tieneEnergia && i == r.jugador {
			ve = max(0, min(1, energiaJugador))
		}
		filas[i] = filaParrillaGuion{
			CarNumber: c.numero, Flag: bandera,
			LapsCompleted: int(c.s / r.p.pista.largo),
			Pitstops:      c.paradas, Player: i == r.jugador,
			Position: c.posicion, SlotID: c.ranura,
			VeFraction: ve, VehicleName: c.vehiculo,
		}
	}
	return json.Marshal(filas)
}

// pasoImola es lo que decide cada guion en cada paso de radioPaso.
type pasoImola struct {
	tope         float64
	yoEstado     int
	limitador    bool
	combustible  float64
	energia      float64
	tieneEnergia bool
	sectores     []string
	terminar     bool
}

// correrImola ejecuta el bucle común (eventos LMU, trazado real, cronómetro,
// foto REST+SHM, lectura y latido) para los guiones con estrategia en Imola.
func correrImola(
	g *guion, b *banco, semilla uint64,
	numero int32, sesionNombre string, vueltas int, clase string, capacidad, topeSegs float64,
	decidir func(t, dt float64, estado pedales, b *banco, r *carrera, yo *coche, otros []*coche) pasoImola,
	consumir func(ds float64, vuelta int, yoEstado int),
) error {
	base, err := cargarPlantilla(radioGrabacion)
	if err != nil {
		return err
	}
	if err := base.cambiarCircuito("Vantare Simulado", carreraLargo, filepath.Join(radioPistas, carreraPista+".bin")); err != nil {
		return err
	}
	perf, err := perfilDe(carreraPista)
	if err != nil {
		return err
	}
	r := nuevaCarrera(base, semilla, numero)
	r.vueltas, r.fase = vueltas, 5
	yo := &r.coches[r.jugador]
	yo.clase, yo.capacidad, yo.desvio = clase, capacidad, 0.001
	var otros []*coche
	for i := range r.coches {
		c := &r.coches[i]
		c.clase = clase
		if i != r.jugador {
			c.estado, c.azul = enPista, false
			otros = append(otros, c)
		}
	}

	inicio, largo, dt := r.reloj, carreraLargo, radioPaso.Seconds()
	maxPasos := int(topeSegs/dt) + 2
	eventos := make([]lmu.ReplayEvent, maxPasos+1)
	for i := range maxPasos {
		at := radioBase + time.Duration(i)*radioPaso
		ev := lmu.ReplayEvent{Kind: lmu.ReplayEventRest, At: at, StandingsStarted: at, SessionStarted: at}
		if i == 0 {
			eventos[0] = ev
			eventos[1] = lmu.ReplayEvent{Kind: lmu.ReplayEventShm, At: at, Frame: r.imagen}
		} else {
			eventos[i+1] = ev
		}
	}
	fuente := lmu.NewReplay("1.4.2.0", eventos)
	siguiente := 0

	estado := pedales{s: g.piloto.salida}
	var crono cronometroJugador
	crono.iniciar(inicio, 1)
	g.piloto.traza = g.piloto.traza[:0]
	var k int
	for t := 0.0; t < topeSegs; t, k = float64(k+1)*dt, k+1 {
		b.ahora = time.Duration(k) * radioPaso
		d := decidir(t, dt, estado, b, r, yo, otros)
		prevS := estado.s
		estado = perf.paso(estado, dt, d.tope)
		g.piloto.traza = append(g.piloto.traza, estado)
		if d.terminar {
			g.dura = t + dt
			return nil
		}
		vuelta := int(estado.s/largo) + 1
		if ds := estado.s - prevS; ds > 0 {
			consumir(ds, vuelta, d.yoEstado)
		}
		r.reloj = inicio + t
		yo.s, yo.v, yo.combustible = estado.s, estado.v, d.combustible
		yo.estado, yo.azul = d.yoEstado, false
		crono.actualizar(yo, r, r.reloj, largo)
		if d.sectores == nil {
			d.sectores = []string{"GREEN", "GREEN", "GREEN"}
		}
		r.amarilla = -1
		r.escribir(true)
		fila := r.imagen[telemetriaBase+r.jugador*telemetriaPaso:]
		escribirF64(fila, 420, estado.gas)
		escribirF64(fila, 428, estado.freno)
		fila[604] = 0
		if d.limitador {
			fila[604] = 1
		}
		sesion, err := json.Marshal(map[string]any{
			"session": sesionNombre, "trackName": r.p.pista.nombre, "sectorFlag": d.sectores,
			"yellowFlagState": 0, "currentEventTime": r.reloj, "numberOfVehicles": len(r.coches), "inRealtime": true,
		})
		if err != nil {
			return err
		}
		parrilla, err := parrillaGuion(r, d.energia, d.tieneEnergia)
		if err != nil {
			return err
		}
		lecturas := 1
		if siguiente == 0 {
			lecturas = 2
			eventos[0].Standings, eventos[0].Session = parrilla, sesion
			eventos[1].Frame = r.imagen
		} else {
			eventos[siguiente].Standings, eventos[siguiente].Session = parrilla, sesion
		}
		siguiente += lecturas
		for range lecturas {
			if err := b.leer(fuente); err != nil {
				return err
			}
		}
		if err := b.latir(); err != nil {
			return err
		}
	}
	g.dura = float64(k) * dt
	return nil
}

func guionParada() *guion {
	g := &guion{
		nombre:     "parada",
		titulo:     "Carrera con parada (Imola)",
		principal:  true,
		estrategia: true,
		guardado:   true,
		pista:      carreraPista,
		piloto:     pilotoGuion{salida: 5, vuelta: carreraLargo},
	}
	g.correr = func(b *banco, semilla uint64) error { return correrParada(g, b, semilla) }
	return g
}

func correrParada(g *guion, b *banco, semilla uint64) error {
	azar := rand.New(rand.NewPCG(semilla, 2027))
	factor := make([]float64, paradaVueltas+4)
	for i := range factor {
		factor[i] = 1 + (azar.Float64()*2-1)*0.025
	}
	// Rivales, amarillas y pelea colocados para convivir con ventana, aviso a 5
	// y órdenes de parada (incluido un rival cerca de box box y amarilla en la
	// vuelta de la primera orden).
	rivalesLado := []rival{{de: 45, a: 49, lado: 2.5}, {de: 360, a: 364, lado: -2.5}, {de: 1022, a: 1026, lado: 2.5}, {de: 1320, a: 1324, lado: -2.5}}
	amarillas := []amarillaEn{{de: 310, a: 320, sector: 1}, {de: 968, a: 978, sector: 0}}
	peleas := []intervalo{{510, 580}}

	var aprender []*rivalAprendizaje
	combustible, paradoDesde := paradaCap, -1.0
	parando, repostado, limitador, saltoHecho := false, false, false, false
	ordenVuelta, entrarEnVuelta, dichosVistos := 0, 0, 0

	// LMP2: sin energía virtual, la estrategia mide solo gasolina (evita que
	// VeFraction copie el depósito y alterne la razón combustible/energía).
	return correrImola(g, b, semilla, 10, "RACE1", paradaVueltas, "LMP2", paradaCap, 2600.0,
		func(t, dt float64, estado pedales, b *banco, r *carrera, yo *coche, otros []*coche) pasoImola {
			if aprender == nil {
				aprender = []*rivalAprendizaje{{c: otros[0], s: 1800, inicio: 0}, {c: otros[1], s: 1400, inicio: 15}}
			}
			for ; dichosVistos < len(b.dichos); dichosVistos++ {
				if d := b.dichos[dichosVistos]; (d.intent == engineer.BoxThisLap || d.intent == engineer.BoxBox) && ordenVuelta == 0 {
					ordenVuelta = d.Vuelta
				}
			}
			vuelta := int(estado.s/carreraLargo) + 1
			en := math.Mod(estado.s, carreraLargo)
			if !repostado && !parando && ordenVuelta > 0 && !saltoHecho && vuelta == ordenVuelta && en > paradaEntrada+5 {
				saltoHecho, entrarEnVuelta = true, ordenVuelta+1
			}
			if !repostado && !parando && entrarEnVuelta > 0 && vuelta == entrarEnVuelta && en >= paradaEntrada {
				parando, limitador = true, true
			}
			tope, yoEstado := puntaMps, enPista
			if parando {
				yoEstado = entrando
				switch {
				case paradoDesde < 0:
					tope = limiteBoxes
					if vuelta == entrarEnVuelta+1 && en >= puesto && en < salidaBoxes {
						paradoDesde, tope, yoEstado, limitador = t, 0, parado, false
					}
				case t-paradoDesde < 10.0:
					tope, yoEstado, combustible = 0, parado, paradaCap
				default:
					tope, limitador, yoEstado = limiteBoxes, true, entrando
					if en >= salidaBoxes && en < carreraLargo/2 {
						parando, repostado, limitador, yoEstado, tope = false, true, false, enPista, puntaMps
						yo.paradas++
					}
				}
			}
			if estado.s >= float64(paradaVueltas)*carreraLargo {
				yo.meta, r.fase = true, 8
			}
			for i, c := range otros {
				c.s, c.v, c.desvio, c.estado = estado.s+900+45*float64(i), 50, 0, enPista
			}
			for _, ra := range aprender {
				ra.paso(t, dt, carreraLargo)
			}
			for i, o := range rivalesLado {
				if t >= o.de && t < o.a {
					otros[2+i].s, otros[2+i].v, otros[2+i].desvio, otros[2+i].estado = estado.s, estado.v, o.lado, enPista
				}
			}
			lider := 0.0
			for p, i := range r.orden {
				c := &r.coches[i]
				c.delante, c.vueltasDelante, c.vueltasDetras = 0, 0, 0
				if p > 0 {
					c.delante = 10
					if i == r.jugador && dentro(t, peleas) {
						c.delante = 0.6
					}
				}
				lider += c.delante
				c.detras = lider
			}
			sectores := []string{"GREEN", "GREEN", "GREEN"}
			for _, a := range amarillas {
				if t >= a.de && t < a.a {
					sectores[a.sector] = "YELLOW"
				}
			}
			return pasoImola{
				tope: tope, yoEstado: yoEstado, limitador: limitador, combustible: combustible,
				sectores: sectores, terminar: estado.s >= float64(paradaVueltas)*carreraLargo && en > 250,
			}
		},
		func(ds float64, vuelta, yoEstado int) {
			if yoEstado == enPista {
				combustible = max(0, combustible-ds*(paradaGasto*factor[min(vuelta-1, len(factor)-1)])/carreraLargo)
			}
		},
	)
}

func guionPractica() *guion {
	g := &guion{
		nombre:     "practica",
		titulo:     "Práctica Hypercar con energía virtual (Imola)",
		principal:  true,
		estrategia: true,
		pista:      carreraPista,
		piloto:     pilotoGuion{salida: 5, vuelta: carreraLargo},
	}
	g.correr = func(b *banco, semilla uint64) error { return correrPractica(g, b, semilla) }
	return g
}

func correrPractica(g *guion, b *banco, semilla uint64) error {
	azar := rand.New(rand.NewPCG(semilla, 3050))
	factor := make([]float64, 20)
	for i := range factor {
		factor[i] = 1 + (azar.Float64()*2-1)*0.02
	}
	combustible, energia, paradoDesde := practicaCap, 1.0, -1.0
	parando, enPuesto, limitador, salido := false, false, false, false
	vueltaEntrada := 0

	return correrImola(g, b, semilla, 1, "PRACTICE1", 0, "Hyper", practicaCap, 1600.0,
		func(t, _ float64, estado pedales, _ *banco, _ *carrera, yo *coche, otros []*coche) pasoImola {
			vuelta := int(estado.s/carreraLargo) + 1
			en := math.Mod(estado.s, carreraLargo)
			if !parando && !salido && energia <= practicaGastoE*1.4 && en >= paradaEntrada && en < paradaEntrada+80 {
				parando, limitador, vueltaEntrada = true, true, vuelta
			}
			tope, yoEstado := puntaMps, enPista
			if parando {
				yoEstado, tope = entrando, limiteBoxes
				switch {
				case !enPuesto && vuelta == vueltaEntrada+1 && en >= puesto && en < salidaBoxes:
					enPuesto, paradoDesde, tope, yoEstado, limitador = true, t, 0, parado, false
				case enPuesto && t-paradoDesde < 2.0:
					tope, yoEstado, limitador = 0, parado, false
				case enPuesto:
					limitador = true
					if en >= salidaBoxes && en < carreraLargo/2 {
						parando, salido, limitador, yoEstado, tope = false, true, false, enPista, puntaMps
						yo.paradas++
					}
				}
			}
			for i, c := range otros {
				c.s, c.v, c.desvio, c.estado = estado.s+1000+50*float64(i), 50, 0, enPista
			}
			return pasoImola{
				tope: tope, yoEstado: yoEstado, limitador: limitador,
				combustible: combustible, energia: energia, tieneEnergia: true,
				terminar: salido && en >= salidaBoxes+600,
			}
		},
		func(ds float64, vuelta, yoEstado int) {
			if yoEstado == enPista {
				f := factor[min(vuelta-1, len(factor)-1)]
				combustible = max(0, combustible-ds*(practicaGastoL*f)/carreraLargo)
				energia = max(0, energia-ds*(practicaGastoE*f)/carreraLargo)
			}
		},
	)
}
