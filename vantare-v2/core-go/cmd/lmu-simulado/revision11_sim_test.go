package main

// Revisión 11: simulador propio para medir contra la verdad. A diferencia de la
// carrera de carrera.go tiene parrilla, formación, fases reales, circuitos de 3
// a 14 km, de 1 a 100 coches, gasto irregular y boxes a cualquier lado de meta;
// y pasa por un solo traductor de LMU, que es quien numera los coches.
//
// s son metros desde la salida: 0 es la línea de meta del semáforo.

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"sort"
)

const (
	r11Paso    = 0.05
	r11Scoring = 4 // pasos por foto de la clasificación: 5 Hz
)

const (
	r11Pista = iota
	r11Calle
	r11Quieto
)

type r11Coche struct {
	id            int
	nombre, clase string
	ritmo         float64
	box           float64 // su puesto, respecto al primero
	s, v          float64
	parrilla      float64 // s de su puesto en la parrilla final
	estado        int
	puestoS       float64 // s del puesto y de la salida de la calle
	salidaS       float64
	quieto        float64
	quiereBoxes   bool
	sancion       int // 0 parada normal, 1 paso por boxes, 2 parar y seguir
	desdeBoxes    bool
	litros, cap   float64
	porVuelta     float64
	factor        float64 // gasto de esta vuelta
	humor         float64
	carga         float64
	cruce, ultima float64 // instante del último paso por meta y vuelta cerrada
	hayCruce      bool
	trompo        float64 // segundos que quedan parado en pista
	trompoMeta    bool
	posicion      int
	// Defectos.
	contador, tardaUltima float64
	sinVelocidad          bool
	ausente, reaparece    float64 // [desde, hasta) sin fila
	garaje                float64 // instante en que se va al garaje; 0 nunca
	garajeDura            float64
	// Verdad.
	ts, ss             []float64 // muestras a 5 Hz
	tramos             []int     // índices donde empieza cada tramo creciente
	foto, fotoV        float64   // s y v en la última foto de clasificación
	enBoxes            bool
	tocadoBoxes        float64 // última vez en boxes
	enGaraje           float64 // última vez que volvió al garaje sin rodar: su historia se corta
	contadorMinimo     float64 // LMU no descuenta una vuelta ya contada
	cruceEnCorte       bool    // su último paso por meta cayó entre dos fotos separadas
	tocadoVuelta       float64 // última vez que volvió de garaje, ausencia o trompo
	salioBoxes         float64 // fin de la última visita con parada
	vueltaSalio        int
	visitaConParada    bool
	vueltaSucia        bool // boxes, coche de seguridad o repostaje en esta vuelta
	litrosAlCruzar     float64
	verdes             []float64
	repostado, pasadas int
}

type r11 struct {
	semilla uint64
	azar    *rand.Rand
	largo   float64
	v0      float64
	coches  []r11Coche
	orden   []int
	t       float64
	pasos   int
	fase    byte
	desde   float64 // instante en que empezó la fase
	verde   float64 // instante del verde, 0 si no ha llegado
	hueco   float64 // m entre coches en la formación
	salida  int     // 0 lanzada, 1 parada, 2 formación y parada
	jugador int
	entrada float64 // m antes de meta
	puesto  float64 // relativo a la meta (negativo = antes)
	fin     float64
	verdeS  float64
	sc      [][2]float64
	// Defectos globales.
	nativo       int // diferencias de LMU: 0 no da, 1 buenas, 2 a cero en la primera vuelta
	conInicio    bool
	posTarde     bool
	rapidas      bool // fotos a 20 Hz con la clasificación a 5
	abre, dura   float64
	cortes       [][2]float64
	fueraDeRango bool
	posAnterior  []int
	tabla        []float64
	b            []byte
	presentes    []int
}

func (r *r11) entre(a, b float64) float64 { return a + (b-a)*r.azar.Float64() }
func (r *r11) si(p float64) bool          { return r.azar.Float64() < p }

type r11Ajustes struct {
	limpio bool // sin defectos de LMU ni cortes
	tocar  func(*r11)
}

func r11Nueva(semilla uint64, a r11Ajustes) *r11 {
	r := &r11{semilla: semilla, azar: rand.New(rand.NewPCG(semilla, 11)), fase: 1, b: make([]byte, tamano)}
	r.largo = r.entre(3000, 14000)
	r.v0 = r.entre(45, 62)
	n := []int{1 + r.azar.IntN(10), 10 + r.azar.IntN(35), 40 + r.azar.IntN(61)}[r.azar.IntN(3)]
	r.salida = r.azar.IntN(3)
	r.entrada = r.entre(420, 450)
	if r.si(0.5) {
		r.puesto, r.fin = r.entre(20, 100), r.entre(250, 400)
	} else {
		r.puesto, r.fin = -r.entre(330, 340), -r.entre(150, 170)
	}
	r.verdeS = r.entre(-250, 30)
	r.hueco = 12
	r.jugador = r.azar.IntN(n)
	r.nativo = r.azar.IntN(3)
	r.conInicio = r.si(0.25)
	r.posTarde = r.si(0.5)
	r.rapidas = r.si(0.25)
	r.fueraDeRango = r.si(0.5)
	clases := 1 + r.azar.IntN(3)
	contador := r.si(0.7)
	for i := range n {
		k := i * clases / n // la parrilla sale por clases
		c := r11Coche{id: i, nombre: fmt.Sprintf("Piloto %03d", i), clase: []string{"Hyper", "LMP2", "GT3"}[k],
			ritmo: []float64{1, 0.9, 0.75}[k] * r.entre(0.985, 1.015), factor: 1, humor: 1, tocadoBoxes: -1e9, tocadoVuelta: -1e9, enGaraje: -1e9}
		c.parrilla, c.box = -20-8*float64(i), 5*float64(i%30)
		if i%2 == 1 {
			c.box = 5 * float64((i*7)%30)
		}
		c.s = c.parrilla
		if r.salida != 1 {
			c.s -= r.largo
		}
		c.cap = r.entre(60, 120)
		c.porVuelta = c.cap / r.entre(7, 14)
		c.litros = c.porVuelta * r.entre(3, 7)
		c.factor = r.entre(0.95, 1.05)
		if contador {
			c.contador = r.entre(-1.5, 1.5)
		}
		c.tardaUltima = r.entre(0, 1)
		c.sinVelocidad = r.si(0.08)
		r.coches = append(r.coches, c)
		r.orden = append(r.orden, i)
	}
	if n > 3 {
		for range r.azar.IntN(4) {
			c := &r.coches[n-1-r.azar.IntN(3)]
			c.desdeBoxes, c.estado, c.enBoxes, c.visitaConParada = true, r11Quieto, true, true
			c.s, c.puestoS, c.salidaS = r.puesto+c.box, r.puesto+c.box, r.fin
			c.quieto = 1e9
		}
	}
	vuelta := r.largo / r.v0
	// Vantare se abre en la parrilla, en formación, junto al verde, en la primera
	// vuelta o más tarde. Con lo que dura la formación: vuelta a 30 m/s.
	formacion := 15.0
	if r.salida != 1 {
		formacion += r.largo / 30
	}
	r.abre = []float64{0, r.entre(0, formacion), formacion + r.entre(-5, 10), formacion + r.entre(0, vuelta), formacion + r.entre(1, 6)*vuelta}[r.azar.IntN(5)]
	r.dura = min(12*vuelta+formacion, 35*60)
	acaba := r.abre + r.dura
	for range r.azar.IntN(3) {
		at := r.entre(formacion+vuelta, acaba)
		r.sc = append(r.sc, [2]float64{at, at + r.entre(90, 240)})
	}
	for at := r.abre + r.entre(10, 200); at < acaba; at += r.entre(20, 300) {
		r.cortes = append(r.cortes, [2]float64{at, at + r.entre(0.3, 10)})
	}
	for range 1 + n/8 {
		c := &r.coches[r.azar.IntN(n)]
		at := r.entre(r.abre, acaba)
		switch r.azar.IntN(3) {
		case 0:
			c.garaje, c.garajeDura = at, r.entre(5, 120)
		case 1:
			if c.id != r.jugador {
				c.ausente, c.reaparece = at, at+r.entre(1, 60)
			}
		case 2:
			c.trompoMeta, c.trompo = r.si(0.5), -at // se activa a partir de at
		}
	}
	if r.si(0.4) {
		r.coches[r.jugador].sancion = 1 + r.azar.IntN(2)
	}
	if a.limpio {
		r.cortes, r.posTarde, r.fueraDeRango = nil, false, false
		for i := range r.coches {
			r.coches[i].contador, r.coches[i].sinVelocidad, r.coches[i].ausente, r.coches[i].reaparece = 0, false, 0, 0
		}
	}
	if a.tocar != nil {
		a.tocar(r)
	}
	r.guardar()
	return r
}

func (r *r11) String() string {
	return fmt.Sprintf("semilla %d (%.0f m, %d coches, salida %d, abre %.0f s, verde %.0f s, nativo %d, inicio %v, puesto %+.0f)",
		r.semilla, r.largo, len(r.coches), r.salida, r.abre, r.verde, r.nativo, r.conInicio, r.puesto)
}

func (r *r11) enSC() bool {
	for _, x := range r.sc {
		if r.t >= x[0] && r.t < x[1] {
			return true
		}
	}
	return false
}

func (r *r11) ref(s float64) float64 {
	a := 2 * math.Pi * s / r.largo
	return r.v0 * (1 + 0.32*math.Sin(3*a+1) + 0.13*math.Sin(7*a))
}

func (r *r11) paso() {
	r.t += r11Paso
	r.pasos++
	quien := &r.coches[0]
	cambia := func(f byte) { r.fase, r.desde = f, r.t }
	switch {
	case r.fase == 1 && r.t > 5:
		cambia(2)
	case r.fase == 2 && r.t > 10:
		if r.salida == 1 {
			cambia(4)
		} else {
			cambia(3)
		}
	case r.fase == 3 && quien.s > -600:
		cambia(4)
	case r.fase == 4:
		lista := r.salida == 0 && quien.s > r.verdeS || r.salida == 1 && r.t > r.desde+5
		if r.salida == 2 {
			lista = r.t > r.desde+60
			if quien.v < 0.01 && quien.s > quien.parrilla-1 {
				lista = r.coches[len(r.coches)-1].v < 0.01 || lista
			}
		}
		if lista {
			cambia(5)
			r.verde = r.t
		}
	case r.fase >= 5:
		if sc := r.enSC(); sc && r.fase == 5 {
			cambia(6)
		} else if !sc && r.fase == 6 {
			cambia(5)
		}
	}
	for i := range r.coches {
		r.mover(i)
	}
	if r.pasos%r11Scoring == 0 {
		r.guardar()
	}
}

func (r *r11) mover(i int) {
	c := &r.coches[i]
	largo := r.largo
	en := c.s - math.Floor(c.s/largo)*largo
	if c.garaje > 0 && r.t >= c.garaje && r.fase >= 5 && c.estado == r11Pista && c.s > largo {
		c.garaje = 0
		base := math.Floor(c.s/largo) * largo
		c.puestoS, c.salidaS = base+r.puesto+c.box, base+r.fin
		if r.puesto < 0 {
			c.puestoS, c.salidaS = c.puestoS+largo, c.salidaS+largo
		}
		c.s, c.v, c.estado, c.quieto, c.enBoxes = c.puestoS, 0, r11Quieto, c.garajeDura, true
		c.visitaConParada, c.carga = true, 0
		c.tocadoVuelta, c.enGaraje, c.vueltaSucia = r.t+c.garajeDura, r.t, true
	}
	if c.trompo < 0 && r.t > -c.trompo && r.fase >= 5 && c.estado == r11Pista && (!c.trompoMeta || min(en, largo-en) < 25) {
		c.trompo, c.v = r.entre(4, 45), 0
	}
	if c.trompo > 0 {
		c.trompo = max(0, c.trompo-r11Paso)
		c.tocadoVuelta, c.v = r.t, 0
		return
	}
	objetivo := 0.0
	switch {
	case c.estado == r11Quieto:
		c.quieto -= r11Paso
		if c.desdeBoxes && r.verde > 0 && r.t > r.verde+20 && c.quieto > 1e6 {
			c.quieto, c.desdeBoxes = 0, false
			c.litros = max(c.litros, 3*c.porVuelta)
		}
		if c.carga > 0 {
			m := min(c.carga, 2.5*r11Paso)
			c.litros, c.carga = min(c.cap, c.litros+m), c.carga-m
		}
		if c.quieto > 0 {
			c.tocadoBoxes = r.t
			return
		}
		c.estado = r11Calle
		c.puestoS = math.Inf(1)
		objetivo = 17
	case c.estado == r11Calle:
		objetivo = 17
		if c.s >= c.puestoS && c.sancion != 1 {
			c.estado, c.v, c.visitaConParada = r11Quieto, 0, true
			if c.sancion == 2 {
				c.quieto = 10
			} else {
				c.carga = min(r.entre(2, 60), c.cap-c.litros)
				if c.litros+c.carga < 3*c.porVuelta {
					c.carga = min(c.cap-c.litros, 4*c.porVuelta)
				}
				c.quieto = c.carga/2.5 + r.entre(1, 8)
				c.repostado++
			}
			return
		}
		if c.s >= c.salidaS {
			c.estado, c.enBoxes = r11Pista, false
			if c.visitaConParada {
				c.salioBoxes, c.vueltaSalio = r.t, max(0, int(math.Floor(c.s/largo)))
			} else {
				c.pasadas++
			}
			c.visitaConParada, c.sancion = false, 0
		}
	case r.fase < 3:
	case r.fase < 5:
		meta := 1e9
		if r.salida == 2 {
			meta = c.parrilla
		} else if r.salida == 1 {
			return
		}
		objetivo = 30
		if i > 0 {
			objetivo = min(45, max(0, 30+1.5*(r.coches[i-1].s-c.s-r.hueco)))
			if r.coches[i-1].desdeBoxes {
				objetivo = 30
			}
		}
		objetivo = min(objetivo, max(0, meta-c.s)*0.5)
		if meta-c.s < 0.2 {
			c.v, objetivo = 0, 0
		}
	default:
		objetivo = r.ref(c.s) * c.ritmo * c.humor
		if r.fase == 6 {
			objetivo = min(objetivo*0.55, 28)
			c.vueltaSucia = true
		}
		if c.litros < 1.5*c.porVuelta || c.sancion > 0 && c.s > 2.5*largo {
			c.quiereBoxes = true
		}
		if c.quiereBoxes && en > largo-r.entrada && en < largo-r.entrada+50 && c.s > 0 {
			c.quiereBoxes, c.estado, c.enBoxes = false, r11Calle, true
			meta := (math.Floor(c.s/largo) + 1) * largo
			c.puestoS, c.salidaS = meta+r.puesto+c.box, meta+r.fin
			if c.litros < 1.5*c.porVuelta {
				c.sancion = 0
			}
		}
	}
	if c.enBoxes {
		c.tocadoBoxes, c.vueltaSucia = r.t, true
	}
	c.v += max(-30*r11Paso, min(12*r11Paso, objetivo-c.v))
	antes := c.s
	c.s += c.v * r11Paso
	gasto := c.porVuelta / largo * c.factor * (1 + 0.3*math.Sin(6*math.Pi*en/largo+1))
	if r.fase == 6 || r.fase < 5 {
		gasto *= 0.35
	}
	if c.enBoxes {
		gasto *= 0.5
	}
	c.litros = max(0, c.litros-gasto*c.v*r11Paso)
	if math.Floor(c.s/largo) > math.Floor(antes/largo) && c.s > antes {
		cruce := r.t - (c.s-math.Floor(c.s/largo)*largo)/c.v
		if c.hayCruce && c.s > largo { // la formación no es una vuelta
			c.ultima = cruce - c.cruce
			if r.si(0.1) {
				c.ultima = -1 // vuelta anulada
			}
		}
		if !c.vueltaSucia && c.s > largo*1.5 {
			c.verdes = append(c.verdes, c.litrosAlCruzar-c.litros)
		}
		c.cruce, c.hayCruce, c.vueltaSucia, c.litrosAlCruzar = cruce, true, c.enBoxes || r.fase == 6, c.litros
		c.factor, c.humor = r.entre(0.95, 1.05), r.entre(0.985, 1.015)
	}
}

// guardar toma la foto de la verdad y ordena la carrera.
func (r *r11) guardar() {
	for i := range r.coches {
		c := &r.coches[i]
		if n := len(c.ss); n == 0 || c.s < c.ss[n-1] || c.s > c.ss[n-1]+60 {
			c.tramos = append(c.tramos, n)
		}
		c.ts, c.ss = append(c.ts, r.t), append(c.ss, c.s)
		c.foto, c.fotoV = c.s, c.v
	}
	r.presentes = r.presentes[:0]
	for i := range r.coches {
		c := &r.coches[i]
		if c.ausente > 0 && r.t >= c.ausente && r.t < c.reaparece {
			c.tocadoVuelta = r.t
			continue
		}
		r.presentes = append(r.presentes, i)
	}
	clave := func(i int) float64 {
		if r.coches[i].desdeBoxes {
			return -1e8 - float64(i)
		}
		return r.coches[i].s
	}
	r.orden = append(r.orden[:0], r.presentes...)
	slices.SortStableFunc(r.orden, func(a, b int) int { return compara(clave(b), clave(a)) })
	for p, i := range r.orden {
		r.coches[i].posicion = p + 1
	}
}

// pasoPor dice cuándo pasó el coche por s por última vez.
func (c *r11Coche) pasoPor(s float64) (float64, bool) {
	fin := len(c.ss)
	for k := len(c.tramos) - 1; k >= 0; k-- {
		a := c.tramos[k]
		if s >= c.ss[a] && s <= c.ss[fin-1] {
			j := a + sort.Search(fin-a, func(j int) bool { return c.ss[a+j] > s })
			if j == fin {
				return c.ts[fin-1], true
			}
			if j == a {
				return c.ts[a], true
			}
			return c.ts[j-1] + (c.ts[j]-c.ts[j-1])*(s-c.ss[j-1])/(c.ss[j]-c.ss[j-1]), true
		}
		fin = a
		if fin == 0 {
			break
		}
	}
	return 0, false
}

func (r *r11) vueltasDe(c *r11Coche) int { return int(math.Floor(c.foto / r.largo)) }

// escribir pone la foto en la imagen de LMU con sus defectos.
func (r *r11) escribir(clasificacion bool) {
	b := r.b
	if clasificacion {
		clear(b[cabecera : scoringBase+104*scoringStride])
		texto(b[1632:1696], "Circuito")
		escribirI32(b, 1696, 10)
		escribirF64(b, 1700, r.t)
		escribirF64(b, 1708, 1e6)
		escribirI32(b, 1716, math.MaxInt32)
		escribirF64(b, 1720, r.largo)
		escribirI32(b, 1736, int32(len(r.presentes)))
		b[1740] = r.fase
		tarde := make(map[int]int, len(r.presentes))
		if r.posTarde && len(r.posAnterior) == len(r.orden) {
			for p, i := range r.posAnterior {
				tarde[i] = p + 1
			}
		}
		if len(tarde) == len(r.presentes) {
			for _, i := range r.presentes {
				if tarde[i] == 0 { // cambió quién está: se usa el orden de ahora
					clear(tarde)
					break
				}
			}
		} else {
			clear(tarde)
		}
		orden := r.orden
		if len(tarde) > 0 {
			orden = r.posAnterior
		}
		for k, i := range r.presentes {
			r.fila(b[scoringBase+k*scoringStride:][:scoringStride], i, tarde[i], orden)
		}
		r.posAnterior = append(r.posAnterior[:0], r.orden...)
	}
	for k, i := range r.presentes {
		c := &r.coches[i]
		f := b[telemetriaBase+k*telemetriaPaso:][:telemetriaPaso]
		escribirI32(f, 0, int32(i))
		escribirF64(f, 12, r.t)
		if i == r.jugador {
			escribirF64(f, 200, -c.v)
			orientacion(f, 232, 0)
			escribirF64(f, 524, c.litros)
			escribirF64(f, 608, c.cap)
		}
	}
}

func (r *r11) fila(f []byte, i, tarde int, orden []int) {
	c, largo := &r.coches[i], r.largo
	posicion := c.posicion
	if tarde > 0 {
		posicion = tarde
	}
	vueltas := math.Floor(c.s / largo)
	en := c.s - vueltas*largo
	contador := max(0, vueltas)
	switch d := c.contador; {
	case c.s >= 0 && d > 0 && c.hayCruce && r.t-c.cruce < d:
		contador--
	case c.s > 0 && d < 0 && c.v > 1 && (largo-en)/c.v < -d:
		contador++
	}
	contador = max(contador, c.contadorMinimo)
	if r.fueraDeRango {
		if en < 60 && r.azar.IntN(10) == 0 {
			en += largo
		} else if en > largo-60 && r.azar.IntN(10) == 0 {
			en -= largo
		}
		if math.Abs(en) > 1.01*largo || en < -0.01*largo {
			en -= math.Copysign(largo, en)
		}
	}
	real := c.s - vueltas*largo
	escribirI32(f, 0, int32(i))
	texto(f[4:36], c.nombre)
	texto(f[36:100], "Coche")
	escribirI16(f, 100, int16(max(0, contador)))
	escribirF64(f, 104, en)
	ultima := c.ultima
	if r.t-c.cruce < c.tardaUltima {
		ultima = -1
	}
	escribirF64(f, 168, ultima)
	if i == r.jugador {
		f[196] = 1
	}
	if c.enBoxes {
		f[198] = 1
	}
	f[199] = byte(posicion)
	texto(f[200:232], c.clase)
	if r.nativo > 0 && posicion > 1 && !(r.nativo == 2 && c.s < largo) {
		for _, x := range [...]struct{ con, seg, vta int }{{orden[0], 244, 252}, {orden[posicion-2], 232, 240}} {
			o := &r.coches[x.con]
			n := max(0, math.Floor((o.s-c.s)/largo))
			at, ok := o.pasoPor(c.s + n*largo)
			if ok && o.s > c.s {
				escribirF64(f, x.seg, r.t-at)
			}
			escribirI32(f, x.vta, int32(n))
		}
	}
	if r.conInicio && c.hayCruce {
		escribirF64(f, 256, c.cruce)
	}
	escribirF64(f, 304, -c.v)
	orientacion(f, 336, 0)
	if c.sinVelocidad {
		escribirF64(f, 304, math.NaN())
	}
	f[457] = 0
	if c.enBoxes {
		f[457] = 2
		if c.estado == r11Quieto {
			f[457] = 3
		}
	}
	escribirF64(f, 464, r.tiempoEn(real)/c.ritmo)
	escribirF64(f, 472, r.tiempoEn(largo)/c.ritmo)
}

// tiempoEn es el tiempo de referencia hasta en metros de la vuelta.
func (r *r11) tiempoEn(en float64) float64 {
	t := r11Tabla(r)
	x := en / r.largo * float64(len(t)-1)
	k := min(int(x), len(t)-2)
	return t[k] + (t[k+1]-t[k])*(x-float64(k))
}

func r11Tabla(r *r11) []float64 {
	if r.tabla == nil {
		r.tabla = make([]float64, 1001)
		for k := 1; k <= 1000; k++ {
			r.tabla[k] = r.tabla[k-1] + r.largo/1000/r.ref((float64(k)-0.5)*r.largo/1000)
		}
	}
	return r.tabla
}
