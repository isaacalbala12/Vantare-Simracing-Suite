package main

// Un piloto creíble sobre un trazado de verdad: frena antes de la curva y
// acelera al salir. No sale de datos de pista: se ajusta a tiempos de vuelta.

import (
	"errors"
	"math"
	"path/filepath"
	"strings"
)

// Disposición de un prototipo: agarre en curva, frenada, punta y aceleración.
const (
	agarreMps2  = 16.0
	frenadaMps2 = 22.0
	// levantarMps2 es lo que se pierde sin tocar el freno (aire y motor).
	levantarMps2 = 6.0
	puntaMps     = 86.0
	traccionMax  = 11.0
	potencia     = 400.0 // W por kg
	arrastre     = 0.0006
)

func aceleracion(v float64) float64 {
	return max(0, min(traccionMax, potencia/max(v, 1))-arrastre*v*v)
}

type perfil struct {
	nombre     string
	largo      float64
	limite     []float64 // m/s que permite la curvatura, por cajón
	v          []float64 // m/s del piloto, por cajón
	vueltaSegs float64
}

// pistasDelMapa son los trazados de LMU que trae el Mapa, con la longitud que
// declara el juego (native/compositor/src/widgets/track_map/pistas.rs).
var pistasDelMapa = []struct {
	fichero, nombre string
	largo           float64
}{
	{"algarve-international-circuit", "Portimão", 4635.3},
	{"autodromo-enzo-e-dino-ferrari", "Imola", 4900.7},
	{"autodromo-jose-carlos-pace", "Interlagos", 4273.2},
	{"autodromo-nazionale-monza", "Monza", 5780.6},
	{"monza-curva-grande-circuit", "Monza Curva Grande", 5745.1},
	{"bahrain-international-circuit", "Bahrain", 5386.8},
	{"bahrain-outer-circuit", "Bahrain Outer", 3511.1},
	{"circuit-de-barcelona", "Barcelona", 4655.1},
	{"circuit-de-spa-francorchamps", "Spa", 6981.6},
	{"circuit-de-la-sarthe", "Le Mans", 13624.0},
	{"circuit-de-la-sarthe-mulsanne", "Le Mans Mulsanne", 13560.9},
	{"circuit-of-the-americas", "COTA", 5497.4},
	{"cota-national-circuit", "COTA National", 3707.0},
	{"daytona-international-speedway-road-course", "Daytona", 5733.8},
	{"fuji-speedway", "Fuji", 4535.8},
	{"fuji-speedway-classic", "Fuji Classic", 4502.0},
	{"lusail-short-circuit", "Lusail Short", 3676.3},
	{"paul-ricard-1a-v2", "Paul Ricard", 5758.3},
	{"sebring-international-raceway", "Sebring", 5820.3},
	{"silverstone-international-circuit", "Silverstone Int.", 2962.1},
	{"weathertech-raceway-laguna-seca", "Laguna Seca", 3590.4},
}

// radioPistas es la carpeta de trazados, desde vantare-v2.
var radioPistas = "native/compositor/src/widgets/track_map/pistas"

func perfilDe(fichero string) (*perfil, error) {
	for _, p := range pistasDelMapa {
		if strings.EqualFold(p.fichero, fichero) {
			c, err := deFichero(p.nombre, p.largo, filepath.Join(radioPistas, p.fichero+".bin"))
			if err != nil {
				return nil, err
			}
			return perfilar(c), nil
		}
	}
	return nil, errors.New("trazado desconocido: " + fichero)
}

// perfilar calcula la velocidad de un piloto sobre la línea de recorrer, sin su
// vuelta forzada a 225 s.
func perfilar(c circuito) *perfil {
	n := len(c.x)
	p := &perfil{nombre: c.nombre, largo: c.largo, limite: make([]float64, n), v: make([]float64, n)}
	paso := c.largo / float64(n)
	// El trazado viene en cuartos de metro: la curvatura cajón a cajón tiembla y
	// haría frenar en plena recta. Se promedia en 90 m.
	curvatura := make([]float64, n)
	for i := range n {
		a, b := mod(i-3, n), mod(i+3, n)
		giro := math.Remainder(math.Atan2(c.z[b]-c.z[i], c.x[b]-c.x[i])-math.Atan2(c.z[i]-c.z[a], c.x[i]-c.x[a]), 2*math.Pi)
		curvatura[i] = math.Abs(giro) / (3 * paso)
	}
	for i := range n {
		k := 0.0
		for j := -4; j <= 4; j++ {
			k += curvatura[mod(i+j, n)] / 9
		}
		p.limite[i] = min(puntaMps, max(20, math.Sqrt(agarreMps2/max(k, 1e-9))))
	}
	copy(p.v, p.limite)
	for i := 2*n - 1; i >= 0; i-- { // hacia atrás: frenar a tiempo
		c, sig := i%n, p.v[(i+1)%n]
		p.v[c] = min(p.v[c], math.Sqrt(sig*sig+2*frenadaMps2*paso))
	}
	for i := 1; i < 2*n; i++ { // hacia delante: no se sale disparado
		c, antes := i%n, p.v[(i-1)%n]
		p.v[c] = min(p.v[c], math.Sqrt(antes*antes+2*aceleracion(antes)*paso))
	}
	for _, v := range p.v {
		p.vueltaSegs += paso / v
	}
	return p
}

func (p *perfil) cajon(s float64) int {
	return mod(int(s/p.largo*float64(len(p.v))), len(p.v))
}

type pedales struct{ s, v, gas, freno float64 }

// paso lleva al piloto dt segundos; tope limita la velocidad (carril de boxes).
func (p *perfil) paso(e pedales, dt, tope float64) pedales {
	i := p.cajon(e.s + max(e.v, 10)*dt)
	quiere := min(p.v[i], tope)
	v := max(e.v-frenadaMps2*1.2*dt, min(quiere, e.v+aceleracion(e.v)*dt))
	n := pedales{s: e.s + v*dt, v: v}
	switch {
	case v == 0:
		n.freno = 1
	case v < e.v-levantarMps2*dt:
		n.freno = min(1, (e.v-v)/dt/frenadaMps2)
	case v < e.v: // levantar: ni gas ni freno
	case v >= p.limite[i]*0.97 || tope < puntaMps: // apoyado en la curva
		n.gas = 0.6
	default:
		n.gas = 1
	}
	return n
}
