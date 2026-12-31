package main

var nivelDeCharla = map[string]string{"low": "poco", "": "normal", "high": "mucho"}

// guionPelea es la carrera que se oye tres veces, una con cada nivel de charla:
// una vuelta para aprender las frenadas, seis azules, una pelea de 70 s a menos
// de un segundo, avisos que caen en frenada y una parada.
func guionPelea(charla string) *guion {
	g := &guion{nombre: "pelea-" + nivelDeCharla[charla], titulo: "Pelea y rectas", charla: charla, dura: 400,
		piloto: pilotoGuion{salida: 2500, tramos: []tramo{{0, 50}, {331, 16}, {340, 0}, {352, 16}, {372, 50}}},
	}
	e := escenaLMU{
		azul:      []intervalo{{40, 44}, {90, 94}, {150, 154}, {230, 234}, {260, 264}, {290, 294}},
		amarilla:  []intervalo{{120, 126}},
		rivales:   []rival{{de: 135, a: 139, lado: 2.5}},
		pelea:     []intervalo{{100, 170}},
		enBoxes:   []intervalo{{330, 368}},
		parado:    []intervalo{{340, 352}},
		limitador: []intervalo{{332, 371}},
		// Medio depósito en plena pelea; dos litros y uno al empezar una frenada.
		gasolina: [][2]float64{{0, 46}, {110, 45.01}, {110.5, 44.9}, {190, 3}, {200.9, 2.01}, {201, 1.9}, {270.9, 1.05}, {271, 0.9},
			{340, 0.6}, {352, 80}, {400, 78}},
	}
	g.correr = func(b *banco, semilla uint64) error { return correrLMU(g, &e, b, semilla) }
	return g
}
