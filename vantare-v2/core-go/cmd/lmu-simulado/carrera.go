package main

// La carrera simulada: un circuito sacado de la grabación, 47 coches de tres
// clases y los dos productos que lee Vantare, la imagen de LMU_Data y los dos
// documentos REST. Todo avanza en pasos fijos: la misma semilla repite la carrera.

import (
	"archive/tar"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"path"
	"slices"
	"strings"
)

// Disposición de LMU_Data (internal/lmu/frame.go).
const (
	tamano          = 324820
	cabecera        = 1632
	scoringBase     = 2192
	scoringStride   = 584
	telemetriaBase  = 128468
	telemetriaPaso  = 1888
	paso            = 1.0 / 60
	pasosPorScoring = 12 // LMU refresca la clasificación a 5 Hz
	cajon           = 10.0
	marcaCada       = 100.0
	marcas          = 320 // 32 km de historia por coche: más de dos vueltas
	entradaBoxes    = 450.0
	puesto          = 80.0
	salidaBoxes     = 350.0
	limiteBoxes     = 16.6
)

const (
	enPista = iota
	pideBoxes
	entrando
	parado
	saliendo
)

type circuito struct {
	nombre     string
	largo      float64
	x, z, y, v []float64 // un punto por cajón de 10 m; v es la velocidad de referencia
	t          []float64 // segundos de la vuelta de referencia al llegar a cada cajón
}

type plantilla struct {
	base      []byte // primera imagen de la grabación: cabecera y campos que no se simulan
	numeros   []string
	vehiculos []string
	pista     circuito
}

// cargarPlantilla lee del corpus la primera imagen, los dorsales del primer
// REST y la longitud del circuito. Sus coches están parados en boxes, así que
// no sirve para sacar el trazado: se dibuja uno cerrado de la misma longitud.
func cargarPlantilla(archivo string) (*plantilla, error) {
	f, err := os.Open(archivo)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	p := &plantilla{}
	lector := tar.NewReader(gz)
	for p.base == nil || p.numeros == nil {
		h, err := lector.Next()
		if err != nil {
			return nil, fmt.Errorf("a la grabación le falta la imagen o el REST: %w", err)
		}
		switch nombre := path.Base(h.Name); {
		case nombre == "rest-00000.json":
			var rest struct {
				Standings []struct {
					SlotID      int32
					CarNumber   string
					VehicleName string
				}
			}
			if err := json.NewDecoder(lector).Decode(&rest); err != nil {
				return nil, err
			}
			for _, r := range rest.Standings {
				p.numeros = append(p.numeros, r.CarNumber)
				p.vehiculos = append(p.vehiculos, r.VehicleName)
			}
		case strings.HasPrefix(nombre, "shm-"):
			b, err := io.ReadAll(lector)
			if err != nil {
				return nil, err
			}
			if len(b) < tamano {
				return nil, errors.New("imagen corta en la grabación")
			}
			p.base = b[:tamano]
		}
	}
	if len(p.numeros) != int(leerI32(p.base, 1736)) {
		return nil, errors.New("la grabación no trae parrilla y dorsales coherentes")
	}
	nombre, _, _ := strings.Cut(string(p.base[1632:1696]), "\x00")
	if p.pista, err = trazar(nombre, leerF64(p.base, 1720)); err != nil {
		return nil, err
	}
	return p, nil
}

// cambiarCircuito pone otro nombre, longitud o trazado; lo vacío se queda como está.
func (p *plantilla) cambiarCircuito(nombre string, largo float64, trazado string) (err error) {
	if nombre == "" {
		nombre = p.pista.nombre
	}
	if largo == 0 {
		largo = p.pista.largo
	}
	switch {
	case trazado != "":
		p.pista, err = deFichero(nombre, largo, trazado)
	case nombre != p.pista.nombre || largo != p.pista.largo:
		p.pista, err = trazar(nombre, largo)
	}
	return err
}

// ampliar añade coches a la parrilla de la grabación, con ranuras y dorsales libres.
func (p *plantilla) ampliar(coches int) error {
	n := len(p.numeros)
	if coches < n || coches > 104 {
		return fmt.Errorf("coches: de %d a 104", n)
	}
	libre := int32(0)
	for i := range n {
		libre = max(libre, leerI32(p.base, scoringBase+i*scoringStride)+1)
	}
	for i := n; i < coches; i++ {
		p.numeros = append(p.numeros, fmt.Sprint(200+i))
		p.vehiculos = append(p.vehiculos, p.vehiculos[i%n])
		escribirI32(p.base, scoringBase+i*scoringStride, libre+int32(i-n))
	}
	return nil
}

// trazar dibuja un circuito cerrado de la longitud pedida y le pone la
// velocidad que permite cada curva, con frenadas, para una vuelta de 225 s.
func trazar(nombre string, largo float64) (circuito, error) {
	const finos = 20000
	px, pz := make([]float64, finos+1), make([]float64, finos+1)
	var mide float64
	for i := range px {
		a := 2 * math.Pi * float64(i) / finos
		r := 1 + 0.22*math.Sin(3*a) + 0.09*math.Cos(5*a) + 0.012*math.Sin(17*a)
		px[i], pz[i] = r*math.Cos(a), r*math.Sin(a)
		if i > 0 {
			mide += math.Hypot(px[i]-px[i-1], pz[i]-pz[i-1])
		}
	}
	for i := range px {
		px[i], pz[i] = px[i]*largo/mide, pz[i]*largo/mide
	}
	return recorrer(nombre, largo, px, pz)
}

// deFichero es un circuito de verdad: uno de los .bin del Mapa
// (native/compositor/src/widgets/track_map/pistas), pares i16 en cuartos de metro.
func deFichero(nombre string, largo float64, archivo string) (circuito, error) {
	b, err := os.ReadFile(archivo)
	if err != nil {
		return circuito{}, err
	}
	if len(b) < 12 || len(b)%4 != 0 {
		return circuito{}, errors.New("no es un trazado: " + archivo)
	}
	var px, pz []float64
	for i := 0; i <= len(b); i += 4 { // el último es otra vez el primero
		p := b[i%len(b):]
		px = append(px, float64(int16(binary.LittleEndian.Uint16(p)))/4)
		pz = append(pz, float64(int16(binary.LittleEndian.Uint16(p[2:])))/4)
	}
	return recorrer(nombre, largo, px, pz)
}

// recorrer reparte los cajones por una línea cerrada, sin mover la línea.
func recorrer(nombre string, largo float64, px, pz []float64) (circuito, error) {
	n := int(largo / cajon)
	if n < 100 {
		return circuito{}, errors.New("circuito sin longitud")
	}
	d := make([]float64, len(px))
	for i := 1; i < len(px); i++ {
		d[i] = d[i-1] + math.Hypot(px[i]-px[i-1], pz[i]-pz[i-1])
	}
	p := circuito{nombre: nombre, largo: largo, x: make([]float64, n), y: make([]float64, n), z: make([]float64, n), v: make([]float64, n)}
	escala, k := largo/d[len(d)-1], 0
	for c := range n {
		s := float64(c) * cajon / escala
		for d[k+1] < s {
			k++
		}
		t := (s - d[k]) / (d[k+1] - d[k])
		p.x[c], p.z[c] = px[k]+(px[k+1]-px[k])*t, pz[k]+(pz[k+1]-pz[k])*t
		p.y[c] = 8 * math.Sin(2*math.Pi*float64(c)/float64(n))
	}
	for c := range n {
		a, b, m := mod(c-3, n), mod(c+3, n), c
		giro := math.Remainder(math.Atan2(p.z[b]-p.z[m], p.x[b]-p.x[m])-math.Atan2(p.z[m]-p.z[a], p.x[m]-p.x[a]), 2*math.Pi)
		p.v[c] = min(88, max(22, math.Sqrt(28*3*cajon/max(math.Abs(giro), 1e-9))))
	}
	for i := 2*n - 1; i >= 0; i-- { // frenada de 20 m/s²
		c := i % n
		sig := p.v[(c+1)%n]
		p.v[c] = min(p.v[c], math.Sqrt(sig*sig+2*20*cajon))
	}
	var vuelta float64
	for _, v := range p.v {
		vuelta += cajon / v
	}
	p.t = make([]float64, n+1)
	for c := range p.v {
		p.v[c] *= vuelta / 225
		p.t[c+1] = p.t[c] + cajon/p.v[c]
	}
	return p, nil
}

type coche struct {
	ranura                        int32
	conductor, vehiculo, clase    string
	numero                        string
	ritmo, humor                  float64 // factor de velocidad: fijo y el de la vuelta en curso
	s, v                          float64 // metros recorridos desde la salida y m/s
	combustible, capacidad, gasto float64 // litros; gasto por metro
	estado                        int
	quieto                        float64 // segundos que quedan parado en el puesto
	paradas                       int
	inicioVuelta, s1, s12         float64 // instante de la vuelta en curso y sus parciales acumulados
	ultS1, ultS12, ultima         float64
	mejor, mejorS1, mejorS12      float64
	mejorVueltaS1, mejorVueltaS12 float64
	vueltaLimpia                  bool
	t                             [marcas]float64 // instante en que pasó por cada múltiplo de 100 m
	traza, trazaMejor             []float64       // tiempo dentro de la vuelta cada 100 m
	posicion                      int
	detras, delante               float64 // segundos
	vueltasDetras, vueltasDelante int
	azul                          bool
	negra                         bool // bandera negra; solo la radio simulada
	salida                        int  // posición de salida
	meta                          bool // ya vio la bandera a cuadros
	acabo                         int  // vueltas dadas al verla
	golpes                        [8]byte
	aero                          float64    // fracción perdida, como la da LMU
	suspension                    [4]float64 // ídem, por rueda
	sinAleron, sinRueda           bool
	desvio                        float64 // m a la izquierda; 0, su carril. Lo usa la radio simulada
}

// golpeCada es cada cuánto se lleva un golpe el coche del jugador.
const golpeCada = 40.0

// golpear daña el coche del jugador cada golpeCada segundos, para probar el
// overlay: recorre las zonas, al sexto golpe pierde el alerón y al noveno una
// rueda. En boxes se repara todo.
func (r *carrera) golpear() {
	c := &r.coches[r.jugador]
	if c.estado == parado {
		c.golpes, c.aero, c.suspension, c.sinAleron, c.sinRueda = [8]byte{}, 0, [4]float64{}, false, false
		return
	}
	n := int(r.reloj / golpeCada)
	if n == int((r.reloj-paso)/golpeCada) {
		return
	}
	zona, rueda := (n-1)*3%8, (n-1)%4
	c.golpes[zona] = min(2, c.golpes[zona]+1)
	c.aero = min(1, c.aero+0.07)
	c.suspension[rueda] = min(1, c.suspension[rueda]+0.11)
	c.sinAleron = c.sinAleron || n%6 == 0
	c.sinRueda = c.sinRueda || n%9 == 0
}

// reparacion son los segundos que costaría arreglarlo todo.
func (c *coche) reparacion() float64 {
	s := 60*c.aero + 40*(c.suspension[0]+c.suspension[1]+c.suspension[2]+c.suspension[3])
	for _, golpe := range c.golpes {
		s += 4 * float64(golpe)
	}
	if c.sinAleron {
		s += 30
	}
	if c.sinRueda {
		s += 45
	}
	return math.Round(s*10) / 10
}

type carrera struct {
	p          *plantilla
	azar       *rand.Rand
	coches     []coche
	orden      []int
	numero     int32 // mSession: 1 entrenos, 5 clasificación, 10 carrera
	reloj      float64
	pasos      int
	jugador    int
	amarilla   int     // sector con bandera, -1 ninguna
	hasta      float64 // fin de la amarilla o siguiente sorteo
	imagen     []byte
	parrilla   []byte // documento REST standings
	sesionREST []byte
	garaje     []byte  // daños: DriverHandOffStintEnd
	estimacion []byte  // pitstop-estimate
	verdad     []byte  // quién rodea al jugador en pista, para comprobar lo que pinta un overlay
	soloED     bool    // sin escribir la telemetría de los pasos sin clasificación: nadie los mira
	cambioED   bool    // la clasificación se reescribió en este paso
	final      float64 // instante programado; 0, sin final
	vueltas    int     // de la carrera; 0, por tiempo
	fase       byte    // mGamePhase; 0, sin declarar
}

func nuevaCarrera(p *plantilla, semilla uint64, numero int32) *carrera {
	n := len(p.numeros)
	r := &carrera{p: p, azar: rand.New(rand.NewPCG(semilla, 3049)), numero: numero, reloj: 1800, amarilla: -1, imagen: slices.Clone(p.base)}
	r.hasta = r.reloj + 90
	largo := p.pista.largo
	for i := range n {
		c := coche{ranura: int32(leerI32(p.base, scoringBase+i*scoringStride)), conductor: fmt.Sprintf("Piloto %02d", i+1),
			vehiculo: p.vehiculos[i], numero: p.numeros[i], vueltaLimpia: true}
		switch {
		case i%3 == 0:
			c.clase, c.ritmo, c.capacidad = "Hyper", 1.0, 90
		case i%3 == 1:
			c.clase, c.ritmo, c.capacidad = "LMP2", 0.945, 75
		default:
			c.clase, c.ritmo, c.capacidad = "GT3", 0.865, 120
		}
		c.ritmo *= 1 + (r.azar.Float64()-0.5)*0.022
		c.humor = 1
		c.gasto = c.capacidad / (11 * largo)
		c.combustible = c.capacidad * (0.12 + 0.88*r.azar.Float64())
		// En grupos de cuatro para que haya adelantamientos y doblados desde el principio.
		grupo := float64(i / 4)
		c.s = 8*largo - grupo*largo/float64((n+3)/4) - float64(i%4)*35 - r.azar.Float64()*20
		if c.clase == "GT3" {
			c.s -= largo // ya van una vuelta por detrás
		}
		c.v = r.referencia(c.s) * c.ritmo
		c.traza, c.trazaMejor = make([]float64, int(largo/marcaCada)+1), nil
		ahora := int(c.s / marcaCada)
		for k := ahora; k > ahora-marcas; k-- {
			c.t[mod(k, marcas)] = r.reloj - (c.s-float64(k)*marcaCada)/(largo/225*c.ritmo)
		}
		en := math.Mod(c.s, largo)
		c.inicioVuelta = r.reloj - en/(largo/225*c.ritmo)
		vuelta := 225 / c.ritmo
		c.ultima = vuelta * (1 + r.azar.Float64()*0.012)
		c.ultS1, c.ultS12 = c.ultima*0.31, c.ultima*0.68
		c.mejor = vuelta * 0.996
		c.mejorS1, c.mejorS12 = c.mejor*0.308, c.mejor*0.678
		c.mejorVueltaS1, c.mejorVueltaS12 = c.mejor*0.31, c.mejor*0.68
		if en > largo*0.32 {
			c.s1 = vuelta * 0.31
		}
		if en > largo*0.68 {
			c.s12 = vuelta * 0.68
		}
		r.coches = append(r.coches, c)
		r.orden = append(r.orden, i)
	}
	r.jugador = 21 // un Hyper a mitad de parrilla
	r.clasificar()
	for p, i := range r.orden {
		r.coches[i].salida = p + 1
	}
	r.escribir(true)
	return r
}

// acabaEn programa el final dentro de unos segundos o, en carrera, a tantas
// vueltas; desde entonces la fase se declara.
func (r *carrera) acabaEn(segundos float64, vueltas int) {
	r.vueltas, r.fase = vueltas, 5
	if vueltas == 0 {
		r.final = r.reloj + segundos
	}
	r.escribir(true)
}

// bandera da la bandera a cuadros a quien cruza la meta: en carrera, primero el
// líder y luego los demás; en las otras sesiones, a todos desde el final.
func (r *carrera) bandera(c *coche) {
	agotada := r.final > 0 && r.reloj >= r.final
	if r.numero >= 10 {
		lider := c == &r.coches[r.orden[0]]
		agotada = r.fase == 8 || lider && (agotada || r.vueltas > 0 && int(c.s/r.p.pista.largo) >= r.vueltas)
	}
	if agotada && !c.meta {
		c.meta, c.acabo, r.fase = true, int(c.s/r.p.pista.largo), 8
	}
}

func mod(a, n int) int { return ((a % n) + n) % n }

func (r *carrera) referencia(s float64) float64 {
	v := r.p.pista.v
	return v[mod(int(math.Floor(s/cajon)), len(v))]
}

// tiempoEn es el mTimeIntoLap de LMU: sale de la posición en pista, no del
// cronómetro, y de su diferencia salen los segundos entre dos coches cercanos.
func (r *carrera) tiempoEn(en float64) float64 {
	t := r.p.pista.t
	i := min(int(en/cajon), len(t)-2)
	return t[i] + (t[i+1]-t[i])*min(1, en/cajon-float64(i))
}

func (r *carrera) sector(en float64) int {
	switch {
	case en < r.p.pista.largo*0.32:
		return 0
	case en < r.p.pista.largo*0.68:
		return 1
	}
	return 2
}

// avanzar mueve la carrera un paso de 1/60 s y reescribe la imagen.
func (r *carrera) avanzar() {
	r.reloj += paso
	r.pasos++
	largo := r.p.pista.largo
	if r.numero < 10 && r.final > 0 && r.reloj >= r.final {
		r.fase = 8
	}
	if r.reloj >= r.hasta {
		if r.amarilla >= 0 {
			r.amarilla, r.hasta = -1, r.reloj+100+r.azar.Float64()*150
		} else {
			r.amarilla, r.hasta = r.azar.IntN(3), r.reloj+30+r.azar.Float64()*30
		}
	}
	for i := range r.coches {
		c := &r.coches[i]
		en := math.Mod(c.s, largo)
		objetivo := r.referencia(c.s+40) * c.ritmo * c.humor
		if r.amarilla >= 0 && r.sector(en) == r.amarilla {
			objetivo = min(objetivo, 45)
		}
		switch c.estado {
		case enPista:
			if c.combustible < c.gasto*largo*1.4 {
				c.estado = pideBoxes
			}
		case pideBoxes:
			if en > largo-entradaBoxes {
				c.estado, c.vueltaLimpia = entrando, false
			}
		case entrando:
			objetivo = limiteBoxes
			if en >= puesto && en < salidaBoxes {
				c.estado, c.quieto, c.v = parado, 22+r.azar.Float64()*15, 0
				c.paradas++
			}
		case parado:
			c.quieto -= paso
			c.combustible = min(c.capacidad, c.combustible+c.capacidad/20*paso)
			if c.quieto <= 0 {
				c.estado = saliendo
			}
		case saliendo:
			objetivo = limiteBoxes
			if en > salidaBoxes && en < largo/2 {
				c.estado = enPista
			}
		}
		if c.estado == parado {
			continue
		}
		c.v += max(-35*paso, min(14*paso, objetivo-c.v))
		antes := c.s
		c.s += c.v * paso
		c.combustible = max(0, c.combustible-c.gasto*c.v*paso)
		r.cronometrar(c, antes)
	}
	r.golpear()
	if r.pasos%pasosPorScoring == 0 {
		r.clasificar()
		r.escribir(true)
		return
	}
	r.escribir(false)
}

// cronometrar anota marcas, parciales y vueltas al cruzar cada límite.
func (r *carrera) cronometrar(c *coche, antes float64) {
	largo := r.p.pista.largo
	cruce := func(limite float64) float64 { return r.reloj - (c.s-limite)/c.v }
	base := math.Floor(antes/largo) * largo
	if k := math.Floor(c.s / marcaCada); k > math.Floor(antes/marcaCada) {
		c.t[mod(int(k), marcas)] = cruce(k * marcaCada)
		if en := c.s - math.Floor(c.s/largo)*largo; int(en/marcaCada) < len(c.traza) {
			c.traza[int(en/marcaCada)] = r.reloj - c.inicioVuelta
		}
	}
	for i, limite := range [...]float64{base + largo*0.32, base + largo*0.68, base + largo} {
		if antes >= limite || c.s < limite {
			continue
		}
		t := cruce(limite) - c.inicioVuelta
		switch i {
		case 0:
			c.s1 = t
		case 1:
			c.s12 = t
		case 2:
			c.ultS1, c.ultS12, c.ultima = c.s1, c.s12, t
			if c.vueltaLimpia && c.s1 > 0 && c.s12 > c.s1 {
				if c.mejorS1 == 0 || c.s1 < c.mejorS1 {
					c.mejorS1 = c.s1
				}
				if c.mejorS12 == 0 || c.s12 < c.mejorS12 {
					c.mejorS12 = c.s12
				}
				if c.mejor == 0 || t < c.mejor {
					c.mejor, c.mejorVueltaS1, c.mejorVueltaS12 = t, c.s1, c.s12
					c.trazaMejor = append(c.trazaMejor[:0], c.traza...)
				}
			}
			c.inicioVuelta, c.s1, c.s12, c.vueltaLimpia = cruce(limite), 0, 0, c.estado == enPista
			r.bandera(c)
			c.humor = 1 + (r.azar.Float64()-0.5)*0.016
		}
	}
}

// pasoPor dice cuándo pasó el coche por la distancia s.
func (c *coche) pasoPor(s, reloj float64) float64 {
	k := math.Floor(s / marcaCada)
	if int(math.Floor(c.s/marcaCada))-int(k) >= marcas {
		return c.t[mod(int(math.Floor(c.s/marcaCada))+1, marcas)]
	}
	a := c.t[mod(int(k), marcas)]
	b, fin := reloj, c.s
	if (k+1)*marcaCada <= c.s {
		b, fin = c.t[mod(int(k)+1, marcas)], (k+1)*marcaCada
	}
	if fin <= k*marcaCada {
		return a
	}
	return a + (b-a)*(s-k*marcaCada)/(fin-k*marcaCada)
}

func (r *carrera) clasificar() {
	largo := r.p.pista.largo
	slices.SortStableFunc(r.orden, func(a, b int) int {
		x, y := &r.coches[a], &r.coches[b]
		if r.numero >= 10 {
			return compara(y.s, x.s)
		}
		return compara(sinVuelta(x.mejor), sinVuelta(y.mejor))
	})
	diferencia := func(delante, c *coche) (float64, int) {
		vueltas := max(0, int((delante.s-c.s)/largo))
		return max(0, r.reloj-delante.pasoPor(c.s+float64(vueltas)*largo, r.reloj)), vueltas
	}
	for p, i := range r.orden {
		c := &r.coches[i]
		c.posicion, c.detras, c.delante, c.vueltasDetras, c.vueltasDelante, c.azul = p+1, 0, 0, 0, 0, false
		if p > 0 && r.numero >= 10 {
			c.detras, c.vueltasDetras = diferencia(&r.coches[r.orden[0]], c)
			c.delante, c.vueltasDelante = diferencia(&r.coches[r.orden[p-1]], c)
		}
	}
	// Azul: alguien con una vuelta más viene a menos de 80 m por detrás.
	for i := range r.coches {
		c := &r.coches[i]
		for j := range r.coches {
			o := &r.coches[j]
			hueco := math.Mod(c.s-o.s, largo)
			if hueco < 0 {
				hueco += largo
			}
			c.azul = c.estado == enPista && o.estado == enPista && o.s-c.s > largo/2 && hueco < 80
			if c.azul {
				break
			}
		}
	}
}

func compara(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func sinVuelta(t float64) float64 {
	if t == 0 {
		return math.MaxFloat64
	}
	return t
}

type postura struct{ x, y, z, rumbo float64 }

func (r *carrera) postura(c *coche) postura {
	pista := &r.p.pista
	en := math.Mod(c.s, pista.largo)
	f := en / cajon
	i := mod(int(f), len(pista.x))
	j := mod(i+1, len(pista.x))
	k := f - math.Floor(f)
	// El rumbo mira 30 m por delante y por detrás para no temblar entre cajones.
	a, b := mod(i-3, len(pista.x)), mod(i+3, len(pista.x))
	rumbo := math.Atan2(pista.z[b]-pista.z[a], pista.x[b]-pista.x[a])
	p := postura{pista.x[i] + (pista.x[j]-pista.x[i])*k, pista.y[i] + (pista.y[j]-pista.y[i])*k, pista.z[i] + (pista.z[j]-pista.z[i])*k, rumbo}
	lado := float64(int(c.ranura)%3-1) * 1.6
	if c.estado >= entrando {
		lado = 14
	}
	if c.desvio != 0 {
		lado = c.desvio
	}
	p.x -= math.Sin(rumbo) * lado
	p.z += math.Cos(rumbo) * lado
	return p
}

// orientacion escribe la matriz local->mundo de un coche que avanza hacia -Z local.
func orientacion(b []byte, at int, rumbo float64) {
	s, c := math.Sincos(rumbo)
	for i, v := range [9]float64{-s, 0, -c, 0, 1, 0, c, 0, -s} {
		escribirF64(b, at+i*8, v)
	}
}

func (r *carrera) escribir(clasificacion bool) {
	r.cambioED = clasificacion
	b, largo := r.imagen, r.p.pista.largo
	if clasificacion {
		clear(b[cabecera:scoringBase])
		texto(b[1632:1696], r.p.pista.nombre)
		escribirI32(b, 1696, r.numero)
		escribirF64(b, 1700, r.reloj)
		escribirF64(b, 1708, 1e6) // sin final
		if r.final > 0 {
			escribirF64(b, 1708, r.final)
		}
		escribirI32(b, 1716, math.MaxInt32)
		if r.vueltas > 0 {
			escribirI32(b, 1716, int32(r.vueltas))
		}
		escribirF64(b, 1720, largo)
		escribirI32(b, 1736, int32(len(r.coches)))
		b[1740] = r.fase
		escribirF64(b, 1852, 0)
		escribirF64(b, 1860, 24+2*math.Sin(r.reloj/900))
		escribirF64(b, 1868, 33+4*math.Sin(r.reloj/900))
		escribirF64(b, 1876, 1.8)
		escribirF64(b, 1884, 0)
		escribirF64(b, 1892, 0.9)
		escribirF64(b, 1964, 0)
		clear(b[scoringBase:telemetriaBase])
		for i := range r.coches {
			r.filaScoring(b[scoringBase+i*scoringStride:][:scoringStride], i)
		}
		r.documentos()
	}
	if !clasificacion && r.soloED {
		return
	}
	for i := range r.coches {
		r.filaTelemetria(b[telemetriaBase+i*telemetriaPaso:][:telemetriaPaso], i)
	}
}

func (r *carrera) filaScoring(f []byte, i int) {
	c, largo := &r.coches[i], r.p.pista.largo
	vueltas := math.Floor(c.s / largo)
	en := c.s - vueltas*largo
	p := r.postura(c)
	escribirI32(f, 0, c.ranura)
	texto(f[4:36], c.conductor)
	texto(f[36:100], c.vehiculo)
	escribirI16(f, 100, int16(vueltas))
	f[102] = byte((r.sector(en) + 1) % 3)
	if c.meta {
		f[103] = 1
	}
	texto(f[544:576], fmt.Sprintf("%s_26_SIM%04d.VEH", c.numero, c.ranura))
	escribirF64(f, 104, en)
	escribirF64(f, 128, c.mejorS1)
	escribirF64(f, 136, c.mejorS12)
	escribirF64(f, 144, c.mejor)
	escribirF64(f, 152, c.ultS1)
	escribirF64(f, 160, c.ultS12)
	escribirF64(f, 168, c.ultima)
	escribirF64(f, 176, c.s1)
	escribirF64(f, 184, c.s12)
	escribirI16(f, 192, int16(c.paradas))
	if i == r.jugador {
		f[196] = 1
	}
	if c.estado >= entrando {
		f[198] = 1
	}
	f[199] = byte(c.posicion)
	texto(f[200:232], c.clase)
	escribirF64(f, 232, c.delante)
	escribirI32(f, 240, int32(c.vueltasDelante))
	escribirF64(f, 244, c.detras)
	escribirI32(f, 252, int32(c.vueltasDetras))
	escribirF64(f, 264, p.x)
	escribirF64(f, 272, p.y)
	escribirF64(f, 280, p.z)
	escribirF64(f, 304, -c.v)
	orientacion(f, 336, p.rumbo)
	escribirF64(f, 256, c.inicioVuelta)
	f[457] = byte([...]int{0, 1, 2, 3, 4}[c.estado])
	escribirI32(f, 460, int32(c.salida))
	escribirF64(f, 464, r.tiempoEn(en)/c.ritmo)
	escribirF64(f, 472, 225/c.ritmo)
	f[506] = 1
	if c.vueltaLimpia {
		f[506] = 2
	}
	binary.LittleEndian.PutUint32(f[528:], math.Float32bits(float32(c.mejorVueltaS1)))
	binary.LittleEndian.PutUint32(f[532:], math.Float32bits(float32(c.mejorVueltaS12)))
}

// mandos deduce pedales, marcha y volante de la velocidad y la curvatura.
func (r *carrera) mandos(c *coche) (acelerador, freno, volante float64, marcha int32, rpm float64) {
	dv := r.referencia(c.s+60) - r.referencia(c.s+20)
	switch {
	case c.estado == parado:
		return 0, 1, 0, 0, 1200
	case dv < -0.6:
		freno = min(1, -dv/6)
	default:
		acelerador = min(1, 0.85+dv/10)
		if c.estado >= entrando {
			acelerador = 0.2
		}
	}
	a, b := r.postura(&coche{s: c.s + 30, ranura: 1}), r.postura(&coche{s: c.s, ranura: 1})
	volante = max(-1, min(1, math.Remainder(a.rumbo-b.rumbo, 2*math.Pi)*2))
	marcha = int32(min(7, 1+int(c.v/13)))
	rpm = 4500 + 4000*math.Mod(c.v, 13)/13
	return
}

func (r *carrera) filaTelemetria(f []byte, i int) {
	c, largo := &r.coches[i], r.p.pista.largo
	clear(f)
	p := r.postura(c)
	acelerador, freno, volante, marcha, rpm := r.mandos(c)
	escribirI32(f, 0, c.ranura)
	escribirF64(f, 12, r.reloj)
	escribirF64(f, 160, p.x)
	escribirF64(f, 168, p.y)
	escribirF64(f, 176, p.z)
	escribirF64(f, 200, -c.v)
	orientacion(f, 232, p.rumbo)
	escribirI32(f, 352, marcha)
	escribirF64(f, 356, rpm)
	escribirF64(f, 404, volante)
	escribirF64(f, 420, acelerador)
	escribirF64(f, 428, freno)
	escribirF64(f, 524, c.combustible)
	if c.estado >= entrando && c.estado != parado {
		f[604] = 1
	}
	escribirF64(f, 608, c.capacidad)
	copy(f[544:552], c.golpes[:])
	if c.sinAleron {
		f[542] = 1
	}
	if c.sinRueda {
		f[848+178] = 1 // la delantera izquierda
	}
	texto(f[620:638], "Medium")
	texto(f[638:656], "Medium")
	f[656] = 1
	en := math.Mod(c.s, largo)
	if m := int(en / marcaCada); m > 0 && m < len(c.trazaMejor) {
		escribirF64(f, 696, c.traza[m]-c.trazaMejor[m])
	}
	for rueda := range 4 {
		escribirF64(f, 1000+rueda*260, max(0.4, 1-math.Mod(c.s/(11*largo), 1)*0.22-float64(rueda)*0.01))
	}
}

// menu deja la imagen como el menú principal: sin sesión ni coches.
func (r *carrera) menu() {
	clear(r.imagen[cabecera:])
	r.parrilla, r.sesionREST, r.verdad, r.cambioED = []byte("[]"), []byte("{}"), []byte("menu\n"), true
	r.garaje, r.estimacion = []byte("{}"), []byte("{}")
}

// vecinos lista los coches más próximos al jugador en pista, de delante a detrás.
func (r *carrera) vecinos() []byte {
	largo := r.p.pista.largo
	yo := &r.coches[r.jugador]
	type vecino struct {
		metros float64
		coche  *coche
	}
	var todos []vecino
	for i := range r.coches {
		c := &r.coches[i]
		todos = append(todos, vecino{math.Remainder(c.s-yo.s, largo), c})
	}
	slices.SortFunc(todos, func(a, b vecino) int { return compara(b.metros, a.metros) })
	yoEn := slices.IndexFunc(todos, func(v vecino) bool { return v.coche == yo })
	t := fmt.Appendf(nil, "t=%.1f amarilla=%d\n", r.reloj, r.amarilla)
	for _, v := range todos[max(0, yoEn-6):min(len(todos), yoEn+7)] {
		c := v.coche
		seg := math.Remainder(r.tiempoEn(math.Mod(c.s, largo))-r.tiempoEn(math.Mod(yo.s, largo)), 225) / yo.ritmo
		t = fmt.Appendf(t, "P%-2d #%-4s %-10s %-5s %+7.0f m %+6.1f s  vueltas %+d  boxes=%v azul=%v última %.3f mejor %.3f\n", c.posicion, c.numero, c.conductor, c.clase,
			v.metros, seg, int((c.s-yo.s-v.metros)/largo+math.Copysign(0.5, c.s-yo.s-v.metros)), c.estado >= entrando, c.azul, c.ultima, c.mejor)
	}
	return t
}

func (r *carrera) documentos() {
	r.verdad = r.vecinos()
	type fila struct {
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
	filas := make([]fila, len(r.coches))
	for i := range r.coches {
		c := &r.coches[i]
		bandera := "GREEN"
		if c.azul {
			bandera = "BLUE"
		}
		if c.negra {
			bandera = "BLACK"
		}
		filas[i] = fila{c.numero, bandera, int(c.s / r.p.pista.largo), c.paradas, i == r.jugador, c.posicion, c.ranura, c.combustible / c.capacidad, c.vehiculo}
	}
	sectores := []string{"GREEN", "GREEN", "GREEN"}
	if r.amarilla >= 0 {
		sectores[r.amarilla] = "YELLOW"
	}
	nombre := "PRACTICE1"
	switch {
	case r.numero >= 10:
		nombre = "RACE1"
	case r.numero >= 5:
		nombre = "QUALIFY1"
	}
	r.parrilla = debe(json.Marshal(filas))
	yo := &r.coches[r.jugador]
	r.garaje = debe(json.Marshal(map[string]any{"wearables": map[string]any{
		"body": map[string]float64{"aero": yo.aero}, "suspension": yo.suspension,
	}}))
	r.estimacion = debe(json.Marshal(map[string]float64{"damage": yo.reparacion(), "total": yo.reparacion() + 30}))
	r.sesionREST = debe(json.Marshal(map[string]any{
		"session": nombre, "trackName": r.p.pista.nombre, "sectorFlag": sectores, "yellowFlagState": 0,
		"windSpeed": map[string]float64{"velocity": 2, "x": 1.8, "y": 0, "z": 0.9}, "averagePathWetness": 0,
		"currentEventTime": r.reloj, "numberOfVehicles": len(r.coches), "inRealtime": true,
	}))
}

// debe es para lo que solo puede fallar por un error de programación.
func debe(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}

func texto(destino []byte, s string) {
	clear(destino)
	copy(destino[:len(destino)-1], s)
}

func leerF64(b []byte, at int) float64 {
	return math.Float64frombits(binary.LittleEndian.Uint64(b[at:]))
}
func leerI32(b []byte, at int) int32 { return int32(binary.LittleEndian.Uint32(b[at:])) }
func escribirF64(b []byte, at int, v float64) {
	binary.LittleEndian.PutUint64(b[at:], math.Float64bits(v))
}
func escribirI32(b []byte, at int, v int32) { binary.LittleEndian.PutUint32(b[at:], uint32(v)) }
func escribirI16(b []byte, at int, v int16) { binary.LittleEndian.PutUint16(b[at:], uint16(v)) }
