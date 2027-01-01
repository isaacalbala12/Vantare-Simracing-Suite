package main

// Dos guiones con el motor de estrategia real (internal/livestrategy) conectado
// al núcleo como en internal/app/strategy.go:
//   - parada: carrera de 15 vueltas en Imola con depósito para unas 9, consumo
//     variable con semilla fija, entrada a boxes aprendida de dos rivales, un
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
	paradaVueltas  = 16
	paradaCap      = 90.0
	paradaGasto    = 9.0 // L por vuelta: unas 10 vueltas brutas (~9 seguras)
	paradaEntrada  = carreraLargo - entradaBoxes
	practicaCap    = 90.0
	practicaGastoL = 4.0   // L por vuelta: el combustible sobra
	practicaGastoE = 0.088 // fracción VE por vuelta: ~11,4 vueltas por carga
	// estrategiaCada replica adviceEvery de internal/app/strategy.go.
	estrategiaCada = 200 * time.Millisecond
)

// estrategiaGuion es core.Derivation con livestrategy y RaceLaps, igual que el
// producto (internal/app/strategy.go), pero sin reserva del plan ni disco.
type estrategiaGuion struct {
	motor   *livestrategy.Engine
	vueltas livestrategy.RaceLaps
	ultima  domain.Quality[domain.Strategy]
	en      time.Duration
	sesion  domain.SessionID
	coche   domain.CarID
	enCurso domain.SessionID
}

func nuevaEstrategiaGuion() *estrategiaGuion {
	return &estrategiaGuion{motor: livestrategy.New(livestrategy.Config{})}
}

func (e *estrategiaGuion) Derive(s *domain.Snapshot) {
	if id := s.State.Session.ID; id != e.enCurso {
		e.enCurso = id
	}
	porReloj := e.vueltas.Update(s)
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

// filaParrillaGuion replica la fila REST de carrera.go permitiendo energía
// virtual distinta de la fracción de combustible.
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

func prepararCarreraImola(semilla uint64, numero int32, vueltas int) (*carrera, *perfil, []*coche, error) {
	base, err := cargarPlantilla(radioGrabacion)
	if err != nil {
		return nil, nil, nil, err
	}
	trazado := filepath.Join(radioPistas, carreraPista+".bin")
	if err := base.cambiarCircuito("Vantare Simulado", carreraLargo, trazado); err != nil {
		return nil, nil, nil, err
	}
	perf, err := perfilDe(carreraPista)
	if err != nil {
		return nil, nil, nil, err
	}
	r := nuevaCarrera(base, semilla, numero)
	r.vueltas = vueltas
	r.fase = 5 // verde en marcha
	var otros []*coche
	for i := range r.coches {
		c := &r.coches[i]
		if i != r.jugador {
			c.estado, c.azul = enPista, false
			otros = append(otros, c)
		}
		c.clase = r.coches[r.jugador].clase
	}
	return r, perf, otros, nil
}

// rivalAprendizaje simula un rival rodando por pista y entrando en boxes en
// paradaEntrada para que pitEntryWatch aprenda el punto como en el producto.
type rivalAprendizaje struct {
	c        *coche
	s        float64
	enBoxes  bool
	enBoxesT float64
	fin      bool
	inicio   float64 // segundo en que empieza a verse rodar
}

func (ra *rivalAprendizaje) paso(t, dt, largo float64) {
	if ra.fin || t < ra.inicio {
		return
	}
	const vel = 52.0
	if !ra.enBoxes {
		ra.s += vel * dt
		if en := math.Mod(ra.s, largo); en >= paradaEntrada {
			ra.enBoxes = true
			ra.enBoxesT = 0
		}
		ra.c.s, ra.c.v, ra.c.estado, ra.c.desvio = ra.s, vel, enPista, 0.001
		return
	}
	ra.enBoxesT += dt
	ra.s += limiteBoxes * dt
	// Desplazamiento lateral suave al carril de boxes para no dar un salto en pose.
	ra.c.desvio = min(14, 0.001+ra.enBoxesT*7)
	ra.c.s, ra.c.v, ra.c.estado = ra.s, limiteBoxes, entrando
	if ra.s >= largo+salidaBoxes {
		ra.fin = true
		ra.c.estado = enPista
	}
}

func guionParada() *guion {
	g := &guion{
		nombre:     "parada",
		titulo:     "Carrera con parada (Imola)",
		principal:  true,
		estrategia: true,
		pista:      carreraPista,
		piloto:     pilotoGuion{salida: 5, vuelta: carreraLargo},
	}
	g.correr = func(b *banco, semilla uint64) error { return correrParada(g, b, semilla) }
	return g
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

func (c *cronometroJugador) actualizar(yo *coche, r *carrera, reloj float64, largo float64) {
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

func correrParada(g *guion, b *banco, semilla uint64) error {
	r, perf, otros, err := prepararCarreraImola(semilla, 10, paradaVueltas)
	if err != nil {
		return err
	}
	inicio := r.reloj
	yo := &r.coches[r.jugador]
	yo.capacidad, yo.desvio = paradaCap, 0.001
	largo := carreraLargo
	dt := radioPaso.Seconds()

	azar := rand.New(rand.NewPCG(semilla, 2027))
	// Variación por vuelta del ±2,5 % con semilla fija.
	factorVuelta := make([]float64, paradaVueltas+4)
	for i := range factorVuelta {
		factorVuelta[i] = 1 + (azar.Float64()*2-1)*0.025
	}

	// Dos rivales que ruedan más de 2 km antes de entrar a boxes en la vuelta 1
	// y la vuelta 2: así pitEntryWatch aprende paradaEntrada sin meterla a mano.
	aprender := []*rivalAprendizaje{
		{c: otros[0], s: 1800, inicio: 0},
		{c: otros[1], s: 1400, inicio: 15},
	}

	// Convivencia en pista: rival al lado, amarilla por sector y una pelea.
	rivalesLado := []rival{
		{de: 45, a: 49, lado: 2.5},
		{de: 230, a: 234, lado: -2.5},
		{de: 520, a: 524, lado: 2.5},
		{de: 980, a: 984, lado: -2.5},
	}
	amarillas := []amarillaEn{
		{de: 310, a: 320, sector: 1},
		{de: 660, a: 670, sector: 0},
	}
	peleas := []intervalo{{380, 445}}

	// Estado de la carrera del jugador.
	estado := pedales{s: g.piloto.salida}
	var crono cronometroJugador
	crono.iniciar(inicio, 1)
	combustible := paradaCap
	paradoDesde := -1.0
	parando, repostado := false, false
	limitador := false
	saltoHecho := false
	ordenVuelta := 0
	var entrarEnVuelta int // vuelta en curso en la que decide entrar
	dichosVistos := 0

	// Tope amplio de seguridad: 15 vueltas en Imola rondan 1.400-1.600 s.
	const topeSegs = 2200.0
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
	g.piloto.traza = g.piloto.traza[:0]
	var k int
	for {
		t := float64(k) * dt
		if t >= topeSegs {
			break
		}
		b.ahora = time.Duration(k) * radioPaso

		// Escuchar las órdenes nuevas del Ingeniero antes de decidir si entrar.
		for ; dichosVistos < len(b.dichos); dichosVistos++ {
			d := b.dichos[dichosVistos]
			if d.intent == engineer.BoxThisLap || d.intent == engineer.BoxBox {
				if ordenVuelta == 0 {
					ordenVuelta = d.Vuelta
				}
			}
		}

		vueltaActual := int(estado.s/largo) + 1
		en := math.Mod(estado.s, largo)

		// Si ya oyó la orden de esta vuelta: la primera vez se salta la entrada
		// y programa entrar en la vuelta siguiente.
		if !repostado && !parando && ordenVuelta > 0 && !saltoHecho && vueltaActual == ordenVuelta && en > paradaEntrada+5 {
			saltoHecho = true
			entrarEnVuelta = ordenVuelta + 1
		}
		if !repostado && !parando && entrarEnVuelta > 0 && vueltaActual == entrarEnVuelta && en >= paradaEntrada {
			parando = true
			limitador = true
		}

		tope := puntaMps
		yoEstado := enPista
		if parando {
			yoEstado = entrando
			if paradoDesde < 0 {
				tope = limiteBoxes
				// Puesto de boxes tras cruzar meta (80 m).
				if vueltaActual == entrarEnVuelta+1 && en >= puesto && en < salidaBoxes {
					paradoDesde = t
					tope = 0
					yoEstado = parado
					limitador = false
				}
			} else if t-paradoDesde < 10.0 {
				tope = 0
				yoEstado = parado
				// Repostaje lleno durante la parada.
				combustible = paradaCap
				repostado = false // se marca al salir del puesto
			} else {
				tope = limiteBoxes
				limitador = true
				yoEstado = entrando
				if en >= salidaBoxes && en < largo/2 {
					parando = false
					repostado = true
					yo.paradas++
					limitador = false
					yoEstado = enPista
					tope = puntaMps
				}
			}
		}

		prevS := estado.s
		estado = perf.paso(estado, dt, tope)
		g.piloto.traza = append(g.piloto.traza, estado)

		// Consumo por metro según el factor de la vuelta en curso.
		if ds := estado.s - prevS; ds > 0 && yoEstado == enPista {
			f := factorVuelta[min(vueltaActual-1, len(factorVuelta)-1)]
			combustible = max(0, combustible-ds*(paradaGasto*f)/largo)
		}

		// Fin de carrera: completar paradaVueltas y rodar 4 s más.
		if estado.s >= float64(paradaVueltas)*largo && math.Mod(estado.s, largo) > 250 {
			g.dura = t + dt
			break
		}

		r.reloj = inicio + t
		yo.s, yo.v, yo.combustible = estado.s, estado.v, combustible
		yo.estado, yo.azul = yoEstado, false
		crono.actualizar(yo, r, r.reloj, largo)
		if estado.s >= float64(paradaVueltas)*largo {
			yo.meta = true
			r.fase = 8
		}

		// Resto de coches lejos, salvo los de aprendizaje y los de lado.
		for i, c := range otros {
			c.s, c.v, c.desvio, c.estado = estado.s+900+45*float64(i), 50, 0, enPista
		}
		for _, ra := range aprender {
			ra.paso(t, dt, largo)
		}
		for i, o := range rivalesLado {
			if t >= o.de && t < o.a {
				c := otros[2+i]
				c.s, c.v, c.desvio, c.estado = estado.s, estado.v, o.lado, enPista
			}
		}

		r.amarilla = -1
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

		r.escribir(true)
		fila := r.imagen[telemetriaBase+r.jugador*telemetriaPaso:]
		escribirF64(fila, 420, estado.gas)
		escribirF64(fila, 428, estado.freno)
		fila[604] = 0
		if limitador {
			fila[604] = 1
		}

		sectores := []string{"GREEN", "GREEN", "GREEN"}
		for _, a := range amarillas {
			if t >= a.de && t < a.a {
				sectores[a.sector] = "YELLOW"
			}
		}
		sesion, err := json.Marshal(map[string]any{
			"session": "RACE1", "trackName": r.p.pista.nombre, "sectorFlag": sectores,
			"yellowFlagState": 0, "currentEventTime": r.reloj, "numberOfVehicles": len(r.coches), "inRealtime": true,
		})
		if err != nil {
			return err
		}
		parrilla, err := parrillaGuion(r, 0, false)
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
		k++
	}
	if g.dura == 0 {
		g.dura = float64(k) * dt
	}
	return nil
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
	r, perf, otros, err := prepararCarreraImola(semilla, 1, 0)
	if err != nil {
		return err
	}
	inicio := r.reloj
	yo := &r.coches[r.jugador]
	yo.capacidad, yo.desvio = practicaCap, 0.001
	largo := carreraLargo
	dt := radioPaso.Seconds()

	azar := rand.New(rand.NewPCG(semilla, 3050))
	factorVuelta := make([]float64, 20)
	for i := range factorVuelta {
		factorVuelta[i] = 1 + (azar.Float64()*2-1)*0.02
	}

	estado := pedales{s: g.piloto.salida}
	var crono cronometroJugador
	crono.iniciar(inicio, 1)
	combustible := practicaCap
	energia := 1.0
	parando, enPuesto := false, false
	limitador := false
	salido := false
	paradoDesde := -1.0
	vueltaEntrada := 0

	// Tanda: rueda hasta que la energía que queda no da para 2 vueltas (baja a
	// 1 vuelta restante), entra en boxes al final de esa vuelta, pasa por boxes
	// sin repostar (más corto) y sale a pista.
	const topeSegs = 1600.0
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
	g.piloto.traza = g.piloto.traza[:0]
	var k int
	for {
		t := float64(k) * dt
		if t >= topeSegs {
			break
		}
		b.ahora = time.Duration(k) * radioPaso

		vueltaActual := int(estado.s/largo) + 1
		en := math.Mod(estado.s, largo)

		// Al bajar por debajo de ~1,35 vueltas de energía, entra en esta vuelta
		// para que se oigan 5, 3, 2 y 1 vuelta y entre en boxes con margen.
		if !parando && !salido && energia <= practicaGastoE*1.4 && en >= paradaEntrada && en < paradaEntrada+80 {
			parando = true
			limitador = true
			vueltaEntrada = vueltaActual
		}

		tope := puntaMps
		yoEstado := enPista
		if parando {
			yoEstado = entrando
			tope = limiteBoxes
			// Pasa por boxes sin repostar: solo se detiene 2 s y sigue.
			if !enPuesto && vueltaActual == vueltaEntrada+1 && en >= puesto && en < salidaBoxes {
				enPuesto = true
				paradoDesde = t
				tope = 0
				yoEstado = parado
				limitador = false
			} else if enPuesto && t-paradoDesde < 2.0 {
				tope = 0
				yoEstado = parado
				limitador = false
			} else if enPuesto {
				limitador = true
				if en >= salidaBoxes && en < largo/2 {
					parando = false
					salido = true
					yo.paradas++
					limitador = false
					yoEstado = enPista
					tope = puntaMps
				}
			}
		}

		prevS := estado.s
		estado = perf.paso(estado, dt, tope)
		g.piloto.traza = append(g.piloto.traza, estado)

		if ds := estado.s - prevS; ds > 0 && yoEstado == enPista {
			f := factorVuelta[min(vueltaActual-1, len(factorVuelta)-1)]
			combustible = max(0, combustible-ds*(practicaGastoL*f)/largo)
			energia = max(0, energia-ds*(practicaGastoE*f)/largo)
		}

		if salido && en >= salidaBoxes+600 {
			g.dura = t + dt
			break
		}

		r.reloj = inicio + t
		yo.s, yo.v, yo.combustible = estado.s, estado.v, combustible
		yo.estado, yo.azul = yoEstado, false
		crono.actualizar(yo, r, r.reloj, largo)
		for i, c := range otros {
			c.s, c.v, c.desvio, c.estado = estado.s+1000+50*float64(i), 50, 0, enPista
		}
		r.amarilla = -1
		r.escribir(true)
		fila := r.imagen[telemetriaBase+r.jugador*telemetriaPaso:]
		escribirF64(fila, 420, estado.gas)
		escribirF64(fila, 428, estado.freno)
		fila[604] = 0
		if limitador {
			fila[604] = 1
		}

		sesion, err := json.Marshal(map[string]any{
			"session": "PRACTICE1", "trackName": r.p.pista.nombre, "sectorFlag": []string{"GREEN", "GREEN", "GREEN"},
			"yellowFlagState": 0, "currentEventTime": r.reloj, "numberOfVehicles": len(r.coches), "inRealtime": true,
		})
		if err != nil {
			return err
		}
		parrilla, err := parrillaGuion(r, energia, true)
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
		k++
	}
	if g.dura == 0 {
		g.dura = float64(k) * dt
	}
	return nil
}
