package main

// Los guiones: qué pasa y cuándo, y qué tendría que oírse. Los instantes
// esperados salen de aquí, nunca de lo que haga el Ingeniero.

import (
	"math"
	"time"

	"vantare/core/internal/engineer"
)

const radioVueltaM = 3000.0

func seg(s float64) time.Duration { return time.Duration(math.Round(s * float64(time.Second))) }

type intervalo struct{ de, a float64 } // segundos del guion, [de, a)

func dentro(t float64, lista []intervalo) bool {
	for _, i := range lista {
		if t >= i.de && t < i.a {
			return true
		}
	}
	return false
}

type tramo struct{ de, v float64 } // desde el segundo de, a v m/s

// pilotoGuion es la cinemática del jugador: velocidad constante a trozos.
type pilotoGuion struct {
	salida float64 // m al empezar
	tramos []tramo
	// traza es el piloto sobre un trazado de verdad, a pasos de radioPaso; con
	// ella no cuentan los tramos.
	traza  []pedales
	vuelta float64 // m del circuito; 0 = radioVueltaM
}

func (p *pilotoGuion) largo() float64 {
	if p.vuelta == 0 {
		return radioVueltaM
	}
	return p.vuelta
}

func (p *pilotoGuion) en(t float64) pedales {
	return p.traza[min(len(p.traza)-1, int(math.Round(t/radioPaso.Seconds())))]
}

func (p *pilotoGuion) estado(t float64) (s, v float64) {
	if p.traza != nil {
		e := p.en(t)
		return e.s, e.v
	}
	s = p.salida
	for i, tr := range p.tramos {
		if t < tr.de {
			break
		}
		fin := t
		if i+1 < len(p.tramos) {
			fin = min(t, p.tramos[i+1].de)
		}
		s, v = s+(fin-tr.de)*tr.v, tr.v
	}
	return
}

// llega es el segundo en que el jugador alcanza la distancia s.
func (p *pilotoGuion) llega(s float64) float64 {
	if p.traza != nil {
		for k, e := range p.traza {
			if e.s >= s {
				return float64(k) * radioPaso.Seconds()
			}
		}
		return math.Inf(1)
	}
	antes := p.salida
	for i, tr := range p.tramos {
		fin := math.Inf(1)
		if i+1 < len(p.tramos) {
			fin = p.tramos[i+1].de
		}
		if tr.v > 0 && antes+(fin-tr.de)*tr.v >= s {
			return tr.de + (s-antes)/tr.v
		}
		antes += (fin - tr.de) * tr.v
	}
	return math.Inf(1)
}

func (p *pilotoGuion) lugar(t time.Duration) (int, float64) {
	s, _ := p.estado(t.Seconds())
	return int(s/p.largo()) + 1, math.Mod(s, p.largo()) / p.largo()
}

// esperado es un aviso que el guion pide.
type esperado struct {
	en      float64           // segundo en que pasa lo que lo provoca
	aviso   engineer.Intent   //
	tras    []engineer.Intent // espera a que acaben estos, que empiezan en «en»
	margen  time.Duration     // además de lo común
	que     string            // qué pasa en la pista
	cortado bool              // debe cortarse
	// recta: no corre prisa, así que puede sonar en cualquier momento de su
	// vida en el que quepa entera antes de frenar.
	recta bool
	// puedeCortarse: el piloto obedece o llega algo urgente mientras suena; si
	// se corta o no depende de lo que dure la grabación.
	puedeCortarse bool
	motivo        engineer.TraceReason
	defecto       string // lo que hace hoy y está mal: defecto conocido
}

// radioMargen: la foto que trae el cambio llega en el primer paso de 50 ms que
// lo alcanza, y una voz que acaba se ve en el paso siguiente.
const radioMargen = 2 * radioPaso

type silencio struct {
	en    float64
	aviso engineer.Intent
	que   string // por qué debería oírse: defecto conocido
}

type guion struct {
	nombre, titulo string
	charla         string // el ajuste; "" es Normal
	pista          string // trazado del Mapa; "" = el de 3 km
	principal      bool   // la que se escucha; las demás son pruebas
	estrategia     bool   // el núcleo corre livestrategy como el producto
	guardado       bool   // arranca con consumo guardado de otro día (solo estrategia)
	dura           float64
	piloto         pilotoGuion
	esperado       []esperado
	falta          []silencio // debería oírse y hoy no se oye
	tirados        []struct {
		en     float64
		aviso  engineer.Intent
		motivo engineer.TraceReason
	}
	hueco  []intervalo // sin datos del simulador
	correr func(*banco, uint64) error
}

func (g *guion) tirado(en float64, aviso engineer.Intent, motivo engineer.TraceReason) {
	g.tirados = append(g.tirados, struct {
		en     float64
		aviso  engineer.Intent
		motivo engineer.TraceReason
	}{en, aviso, motivo})
}

// radioFila es una línea de la comparación entre el guion y lo oído.
type radioFila struct {
	Que      string `json:"que"`
	Aviso    string `json:"aviso"`
	Esperado int64  `json:"esperado_ms"` // -1: no se esperaba
	Dicho    int64  `json:"dicho_ms"`    // -1: no sonó
	Margen   int64  `json:"margen_ms"`
	Bien     bool   `json:"bien"` // coincide con lo anotado, defecto incluido
	Defecto  string `json:"defecto,omitempty"`
}

// comparar empareja cada aviso esperado con uno oído; lo que sobra se apunta.
func (g *guion) comparar(b *banco) []radioFila {
	usado := make([]bool, len(b.dichos))
	filas := []radioFila{}
	// Una carrera sin instantes anotados no se compara: sus pruebas miran el porqué.
	if g.esperado == nil && g.falta == nil {
		return filas
	}
	for _, e := range g.esperado {
		quiero := seg(e.en)
		margen := radioMargen + e.margen
		if e.recta {
			margen += e.aviso.TTL()
		}
		// Los instantes salen del guion; lo que dura cada voz, de lo que sonó. Lo
		// que espera a otro, al final de ese; y lo que no interrumpe, al final de
		// lo que ya sonaba.
		for _, antes := range e.tras {
			for _, d := range b.dichos {
				if at := time.Duration(d.Empezo) * time.Millisecond; d.intent == antes && at >= seg(e.en) {
					quiero = time.Duration(d.Acabo) * time.Millisecond
					break
				}
			}
			margen += radioPaso
		}
		if e.aviso.Priority() < engineer.CarLeft.Priority() {
			for _, d := range b.dichos {
				de, a := time.Duration(d.Empezo)*time.Millisecond, time.Duration(d.Acabo)*time.Millisecond
				if de < quiero && a > quiero {
					quiero, margen = a, margen+radioPaso
				}
			}
		}
		f := radioFila{Que: e.que, Aviso: e.aviso.Key(), Esperado: quiero.Milliseconds(), Dicho: -1, Margen: margen.Milliseconds(), Defecto: e.defecto}
		for i, d := range b.dichos {
			if at := time.Duration(d.Empezo) * time.Millisecond; !usado[i] && d.intent == e.aviso && at >= quiero-time.Millisecond && at <= quiero+margen {
				usado[i], f.Dicho, f.Bien = true, d.Empezo, (e.puedeCortarse || d.Cortado == e.cortado) && (e.motivo == "" || d.Motivo == string(e.motivo))
				break
			}
		}
		filas = append(filas, f)
	}
	for _, s := range g.falta {
		f := radioFila{Que: s.que, Aviso: s.aviso.Key(), Esperado: seg(s.en).Milliseconds(), Dicho: -1, Bien: true, Defecto: "no suena y debería"}
		for i, d := range b.dichos {
			if at := time.Duration(d.Empezo) * time.Millisecond; !usado[i] && d.intent == s.aviso && at >= seg(s.en) && at < seg(s.en+5) {
				usado[i], f.Dicho, f.Bien = true, d.Empezo, false // ya suena: quitar el defecto
			}
		}
		filas = append(filas, f)
	}
	for i, d := range b.dichos {
		if !usado[i] {
			filas = append(filas, radioFila{Que: "de más", Aviso: d.Aviso, Esperado: -1, Dicho: d.Empezo})
		}
	}
	return filas
}

func radioGuiones() []*guion {
	todos := []*guion{guionCarrera(), guionParada(), guionPractica(), guionLMU(), guionACC(), guionBanderasLMU(), guionBanderasACC()}
	for _, charla := range []string{"low", "", "high"} {
		todos = append(todos, guionPelea(charla))
	}
	return todos
}
