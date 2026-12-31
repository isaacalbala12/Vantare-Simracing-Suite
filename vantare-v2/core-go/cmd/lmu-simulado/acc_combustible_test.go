package main

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/acc"
	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/engineer"
	"vantare/core/internal/livestrategy"
)

// accSalida son los metros del coche al empezar: la vuelta n se cierra en el
// segundo 60n-50.
const accSalida = 2500

type consejoACC struct {
	en float64
	livestrategy.Advice
}

// consejosACC corre una carrera de ACC de diez minutos (11 vueltas de 3 km a
// 60 s) por el lector, el núcleo y el motor de paradas.
func consejosACC(t *testing.T, e escenaACC) []consejoACC {
	t.Helper()
	g := &guion{nombre: "acc-gasolina", dura: 615, piloto: pilotoGuion{salida: accSalida, tramos: []tramo{{0, 50}}}}
	archivo := filepath.Join(t.TempDir(), "acc.tar.gz")
	if err := escribirACC(g, &e, 1).guardar(archivo); err != nil {
		t.Fatal(err)
	}
	fuente, err := acc.OpenReplay(archivo)
	if err != nil {
		t.Fatal(err)
	}
	defer fuente.Close()
	nucleo := core.New(1)
	defer nucleo.Close()
	motor := livestrategy.New(quarterLap)
	var foto domain.Photo
	var consejos []consejoACC
	for k := range int(seg(g.dura) / radioPaso) {
		ahora := time.Duration(k) * radioPaso
		for at, hay := fuente.NextRecordedAt(); hay && at <= radioBase+ahora; at, hay = fuente.NextRecordedAt() {
			if err := nucleo.Step(fuente, radioBase+ahora); err != nil {
				t.Fatal(err)
			}
		}
		nucleo.Latest(&foto)
		consejos = append(consejos, consejoACC{ahora.Seconds(), motor.Update(&foto.Snapshot, radioBase+ahora)})
	}
	return consejos
}

// Con 22 L y 3,1 por vuelta no se llega: el motor lo dice con vueltas de sobra
// y, repostando, deja de decirlo (#3049). La vuelta y la carga aún no salen:
// livestrategy no sabe que en ACC no hay energía virtual.
func TestACCAvisaDeQueNoLlegaATiempo(t *testing.T) {
	e := escenaACC{deposito: 30, carga: 22, gasto: 3.1, carrera: 600}
	antes := consejosACC(t, e)
	i := slices.IndexFunc(antes, func(c consejoACC) bool { return c.Action == livestrategy.Stop })
	// Con 22 L se pueden cerrar 7 vueltas: la primera acaba en el segundo 10.
	if i < 0 || antes[i].en > 10 {
		t.Fatal("ACC no avisa a tiempo de que no llega")
	}

	// Para al cerrar la vuelta 6 y mete 12 L: se llega a la bandera (segundo 610).
	const linea = 310.0
	e.enBoxes, e.repostado = []intervalo{{linea - 5, linea + 5}}, 12
	if e.nivel(linea, accSalida+50*linea, accSalida) <= 0 || e.nivel(610, accSalida+50*610, accSalida) <= 0 {
		t.Fatal("el guion deja al coche tirado")
	}
	for _, c := range consejosACC(t, e) {
		if c.en > linea+70 && c.en < 600 && c.Action == livestrategy.Stop {
			t.Fatalf("segundo %.0f: sigue pidiendo parar tras repostar: %+v", c.en, c.Advice)
		}
	}
}

// Sin capacidad en la página static no hay consejo: no se inventa un depósito.
func TestACCSinDepositoNoAconseja(t *testing.T) {
	for _, c := range consejosACC(t, escenaACC{carga: 22, gasto: 3.1, carrera: 600}) {
		if c.Action != livestrategy.Waiting {
			t.Fatalf("segundo %.0f: %+v", c.en, c.Advice)
		}
	}
}

// Los avisos por litros del Ingeniero salen solos al publicar el depósito.
func TestRadioACCAvisaPorLitros(t *testing.T) {
	g := &guion{nombre: "acc-litros", dura: 130, piloto: pilotoGuion{salida: accSalida, tramos: []tramo{{0, 50}}}}
	e := escenaACC{deposito: 10, carga: 7, gasto: 3.1}
	g.correr = func(b *banco, semilla uint64) error { return correrACC(g, &e, b, semilla) }
	var dichos []engineer.Intent
	for _, d := range correrGuion(t, g, 1, vozFija(clipDePrueba)).dichos {
		if d.intent == engineer.FuelHalf || d.intent == engineer.FuelTwo || d.intent == engineer.FuelOne {
			dichos = append(dichos, d.intent)
		}
	}
	if !slices.Equal(dichos, []engineer.Intent{engineer.FuelHalf, engineer.FuelTwo, engineer.FuelOne}) {
		t.Fatal("avisos de gasolina", dichos)
	}
}
