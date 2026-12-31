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

// accSalida son los metros del coche al empezar las pruebas de Ingeniero: la
// vuelta n se cierra en el segundo 60n-50.
const accSalida = 2500

// Las carreras salen casi en la meta: la vuelta n se cierra en el segundo 60n-4,
// y la bandera cae al cerrar la última.
const (
	accParrilla = 200
	accGasto    = 3.1
)

// carreraACC es una carrera de n vueltas saliendo con lo justo para ellas más
// «sobra», que puede ser negativa.
func carreraACC(n int, sobra float64) escenaACC {
	return escenaACC{deposito: 120, carga: accGasto * (float64(n) - 1.0/15 + sobra), gasto: accGasto, carrera: 60*float64(n) - 30}
}

type consejoACC struct {
	en float64
	livestrategy.Advice
}

// consejosACC la corre hasta la bandera por el lector, el núcleo y el motor.
func consejosACC(t *testing.T, e escenaACC, config livestrategy.Config) []consejoACC {
	t.Helper()
	g := &guion{nombre: "acc-gasolina", dura: e.carrera + 26, piloto: pilotoGuion{salida: accParrilla, tramos: []tramo{{0, 50}}}}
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
	motor := livestrategy.New(config)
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

var reservasACC = map[string]livestrategy.Config{"sin reserva": {}, "un cuarto de vuelta": quarterLap}

// Falta una vuelta de gasolina: sale la vuelta de parada y los litros desde el
// principio y, haciendo caso, se llega sin que vuelva a mandar parar (#3049).
func TestACCAconsejaPararATiempo(t *testing.T) {
	for nombre, config := range reservasACC {
		for _, n := range []int{4, 5, 6, 10} {
			e := carreraACC(n, -1)
			consejos := consejosACC(t, e, config)
			i := slices.IndexFunc(consejos, func(c consejoACC) bool { return c.Action == livestrategy.Stop && c.LastStopLap > 0 })
			if i < 0 || consejos[i].en > 10 || consejos[i].Fuel.Add <= 0 {
				t.Fatal(nombre, n, "vueltas: sin parada a tiempo")
			}
			// Entra en la primera vuelta que el consejo da como última.
			var vuelta int
			var carga float64
			for _, c := range consejos {
				v := int(c.LastStopLap)
				if c.Action == livestrategy.Stop && v > 0 && c.en >= 60*float64(v)-10 && c.en < 60*float64(v)-9 {
					vuelta, carga = v, c.Fuel.Add
					break
				}
			}
			linea := 60*float64(vuelta) - 4
			if vuelta == 0 || vuelta >= n || carga <= 0 || e.carga+carga > e.deposito {
				t.Fatal(nombre, n, "vueltas: al entrar en boxes, vuelta", vuelta, "carga", carga)
			}
			e.enBoxes, e.repostado = []intervalo{{linea - 5, linea + 5}}, carga
			meta := 60*float64(n) - 4
			if e.nivel(linea, accParrilla+50*linea, accParrilla) <= 0 || e.nivel(meta, accParrilla+50*meta, accParrilla) <= 0 {
				t.Fatal(nombre, n, "vueltas: tirado con", carga, "L añadidos")
			}
			for _, c := range consejosACC(t, e, config) {
				if c.en > linea+10 && c.Action == livestrategy.Stop {
					t.Fatalf("%s, %d vueltas: segundo %.0f, vuelve a mandar parar: %+v", nombre, n, c.en, c.Advice)
				}
			}
		}
	}
}

// Con una vuelta de más en carreras cortas, y dos en la de diez, no manda parar.
func TestACCNoMandaPararAQuienLlega(t *testing.T) {
	for nombre, config := range reservasACC {
		for n, sobra := range map[int]float64{4: 1, 5: 1, 6: 1, 10: 2} {
			for _, c := range consejosACC(t, carreraACC(n, sobra), config) {
				if c.Action == livestrategy.Stop {
					t.Fatalf("%s, %d vueltas con %v de más: segundo %.0f, %+v", nombre, n, sobra, c.en, c.Advice)
				}
			}
		}
	}
}

// Límite conocido del motor, no de ACC: con solo media vuelta de más y sin
// vueltas medidas, su colchón no cabe y manda parar, como orientativo, hasta que
// mide la primera.
func TestACCConMediaVueltaDeMasSoloDudaAlPrincipio(t *testing.T) {
	for _, n := range []int{4, 5, 6} {
		for _, c := range consejosACC(t, carreraACC(n, 0.5), livestrategy.Config{}) {
			if c.Action == livestrategy.Stop && (c.en >= 120 || c.Confidence != livestrategy.Indicative) {
				t.Fatalf("%d vueltas: segundo %.0f, %+v", n, c.en, c.Advice)
			}
		}
	}
}

// Sin capacidad en la página static no hay consejo: no se inventa un depósito.
func TestACCSinDepositoNoAconseja(t *testing.T) {
	for _, c := range consejosACC(t, escenaACC{carga: 22, gasto: accGasto, carrera: 570}, livestrategy.Config{}) {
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
