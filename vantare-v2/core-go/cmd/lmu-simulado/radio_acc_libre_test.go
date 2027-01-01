package main

// «Libre» en ACC, con lo que la red hace de verdad: posiciones de 10 Hz que
// llegan tarde y datagramas que no llegan. Un GT3 mide 4,6 m: a menos de eso
// de centro a centro hay solape.

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"vantare/core/internal/engineer"
)

const solapeM = 4.6

// velocidadesACC son 200, 250 y 280 km/h, y 144 como control.
var velocidadesACC = []float64{40, 200 / 3.6, 250 / 3.6, 280 / 3.6}

func correrLibres(t *testing.T, v, dura float64, e escenaACC) (libres []float64, lados []engineer.Intent) {
	t.Helper()
	g := &guion{nombre: "acc-libre", dura: dura, piloto: pilotoGuion{salida: 100, tramos: []tramo{{0, v}}}}
	e.udpCada = 2
	g.correr = func(b *banco, semilla uint64) error { return correrACC(g, &e, b, semilla) }
	for _, d := range correrGuion(t, g, 1, vozFija(1100*time.Millisecond)).dichos {
		switch d.intent {
		case engineer.ClearLeft, engineer.ClearRight, engineer.ClearAll:
			libres, lados = append(libres, float64(d.Empezo)/1000), append(lados, d.intent)
		}
	}
	return
}

// Un coche que sigue al lado todo el rato mientras deja de llegar su datagrama.
func TestACCSilentRivalIsNeverClear(t *testing.T) {
	for _, v := range velocidadesACC {
		for _, hueco := range []float64{0.3, 0.5, 0.6, 0.8, 1, 2} {
			libres, _ := correrLibres(t, v, 12, escenaACC{
				lugar: func(i int, _ float64) (float64, float64, bool) { return 0, 2.5, i == 1 },
				mudo:  func(i int, at float64) bool { return i == 1 && at >= 6 && at < 6+hueco },
			})
			if len(libres) != 0 {
				t.Errorf("%.0f km/h, %v s sin datagramas: «libre» a los %v", v*3.6, hueco, libres)
			}
		}
	}
}

// Se queda con la zaga todavía a la altura, y los datagramas llegan hasta 49 ms
// tarde.
func TestACCLateRivalStillOverlappingIsNeverClear(t *testing.T) {
	for _, v := range velocidadesACC {
		for _, d := range []float64{2, 3, 4} {
			for _, tarde := range []time.Duration{1, 10, 20, 30, 40, 49} {
				libres, _ := correrLibres(t, v, 14, escenaACC{tarde: tarde * time.Millisecond,
					lugar: func(i int, at float64) (float64, float64, bool) {
						return -max(0, min(d, (at-6)*4)), 2.5, i == 1
					}})
				if len(libres) != 0 {
					t.Errorf("%.0f km/h, a %v m, %d ms tarde: «libre» a los %v", v*3.6, d, tarde, libres)
				}
			}
		}
	}
}

// Dos por la izquierda: uno se queda al lado sin datagramas y el otro se va.
func TestACCOneSilentOneLeavingIsNeverClear(t *testing.T) {
	for _, v := range velocidadesACC {
		for _, hueco := range []float64{0, 1.6, 5} {
			libres, _ := correrLibres(t, v, 14, escenaACC{
				lugar: func(i int, at float64) (float64, float64, bool) {
					x := []float64{0, -2, 3}[min(i, 2)]
					if i == 2 && at > 7.5 {
						x = min(40, 3+6*(at-7.5))
					}
					return x, 2.5, i == 1 || i == 2
				},
				mudo: func(i int, at float64) bool { return i == 1 && at >= 6 && at < 6+hueco },
			})
			if len(libres) != 0 {
				t.Errorf("%.0f km/h, %v s sin el primero: «libre» a los %v", v*3.6, hueco, libres)
			}
		}
	}
}

// Dos coches yendo y viniendo por los dos lados, con retraso y cortes al azar:
// ningún «libre» empieza con solape en el lado que da por libre.
func TestACCNoFalseClearAtSpeed(t *testing.T) {
	const dura, paso = 600.0, 0.05
	for _, v := range velocidadesACC {
		total, falsos := 0, 0
		for semilla := range uint64(4) {
			azar := rand.New(rand.NewPCG(semilla, 3084))
			n := int(dura / paso)
			var x [2][]float64
			var mudo [2][]bool
			for i := range x {
				x[i], mudo[i] = make([]float64, n), make([]bool, n)
				en, vel, hacia, callado := -30.0, 0.0, -30.0, 0
				for k := range n {
					if azar.IntN(60) == 0 {
						if hacia = -9 + 18*azar.Float64(); azar.IntN(3) == 0 {
							hacia = []float64{-30, 30}[azar.IntN(2)]
						}
					}
					quiere := max(-6, min(6, (hacia-en)*1.5))
					vel += max(-0.6, min(0.6, quiere-vel)) // 12 m/s²
					en += vel * paso
					if callado == 0 && azar.IntN(400) == 0 {
						callado = 2 + azar.IntN(40) // de 0,1 a 2 s
					}
					if callado > 0 {
						callado, mudo[i][k] = callado-1, true
					}
					x[i][k] = en
				}
			}
			en := func(at float64) int { return min(n-1, int(math.Round(at/paso))) }
			libres, lados := correrLibres(t, v, dura, escenaACC{tarde: time.Duration(azar.IntN(50)) * time.Millisecond,
				lugar: func(i int, at float64) (float64, float64, bool) {
					if i > 2 {
						return 0, 0, false
					}
					return x[i-1][en(at)], []float64{2.5, -2.5}[i-1], true
				},
				mudo: func(i int, at float64) bool { return i <= 2 && i > 0 && mudo[i-1][en(at)] },
			})
			for j, at := range libres {
				total++
				izquierda, derecha := math.Abs(x[0][en(at)]) < solapeM, math.Abs(x[1][en(at)]) < solapeM
				if lados[j] != engineer.ClearRight && izquierda || lados[j] != engineer.ClearLeft && derecha {
					falsos++
					t.Log(v*3.6, "semilla", semilla, "en", at, lados[j].Key(), x[0][en(at)], x[1][en(at)])
				}
			}
		}
		t.Logf("%.0f km/h: %d «libre», %d falsos", v*3.6, total, falsos)
		if falsos != 0 || total == 0 {
			t.Errorf("%.0f km/h: %d «libre», %d falsos", v*3.6, total, falsos)
		}
	}
}
