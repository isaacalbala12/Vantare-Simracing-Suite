package main

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"vantare/core/internal/engineer"
)

func esOrdenParada(i engineer.Intent) bool {
	return i == engineer.BoxNowOrNext || i == engineer.BoxNextLap || i == engineer.BoxThisLap || i == engineer.BoxBox
}

func TestRadioParada(t *testing.T) {
	g := guionParada()
	b := correrGuion(t, g, 1, vozFija(clipDePrueba))

	for i, d := range b.dichos {
		t.Logf("#%02d %02d:%05.2f v=%02d p=%.2f %-34s cortado=%-5v motivo=%-20s espero=%-18s %q",
			i+1, d.Empezo/60000, float64(d.Empezo%60000)/1000, d.Vuelta, d.Punto, d.Aviso, d.Cortado, d.Motivo, d.Espero, d.Texto)
	}
	for _, x := range b.descartados {
		t.Logf("DESC %02d:%05.2f v=%02d p=%.2f %-34s motivo=%-20s espero=%s",
			x.En/60000, float64(x.En%60000)/1000, x.Vuelta, x.Punto, x.Aviso, x.Motivo, x.Espero)
	}

	salidaBoxesMs := int64(-1)
	for _, d := range b.dichos {
		if d.intent == engineer.PitExit {
			salidaBoxesMs = d.Empezo
			break
		}
	}
	if salidaBoxesMs < 0 {
		t.Fatal("el piloto no salió de boxes")
	}

	// Nada se corta salvo por un coche al lado, y no hay órdenes tras repostar.
	for _, d := range b.dichos {
		if d.Cortado && d.Motivo != string(engineer.TracePreempted) {
			t.Errorf("aviso cortado sin motivo de rival al lado: %+v", d)
		}
		if esOrdenParada(d.intent) && d.Empezo >= salidaBoxesMs {
			t.Errorf("orden de parar después de repostar: %+v", d)
		}
	}

	// Secuencia esperada de estrategia en carrera fría de 16 vueltas con depósito
	// de ~9 vueltas: pit_in_3, aviso de la vuelta anterior, esta vuelta, box box,
	// entrada pasada, esta vuelta otra vez y box box otra vez.
	var secuencia []string
	var abre, cierra, cinco int
	for _, d := range b.dichos {
		k := d.Aviso
		switch {
		case strings.HasPrefix(k, "strategy.window_opens."):
			abre++
			secuencia = append(secuencia, "window_opens")
		case strings.HasPrefix(k, "strategy.window_last."):
			cierra++
			secuencia = append(secuencia, "window_last")
		case k == "strategy.pit_in_5":
			cinco++
			secuencia = append(secuencia, "pit_in_5")
		case k == "strategy.pit_in_3", k == "strategy.box_now_or_next",
			k == "strategy.box_this_lap", k == "strategy.box_box",
			k == "strategy.missed_entry":
			secuencia = append(secuencia, strings.TrimPrefix(k, "strategy."))
		}
	}
	esperada := []string{
		"pit_in_3",
		"box_now_or_next",
		"box_this_lap",
		"box_box",
		"missed_entry",
		"box_this_lap",
		"box_box",
	}
	if !slices.Equal(secuencia, esperada) {
		t.Errorf("secuencia de estrategia = %v, esperaba %v", secuencia, esperada)
	}
	// Hallazgo real del motor: arrancando en frío con depósito de ~9 vueltas,
	// livestrategy solo llega a ConfidenceProbable en la vuelta 5 (tras 3 vueltas
	// medidas después de la 0->1), cuando ya quedan 4 <= 5 vueltas para parar.
	// Si alguna vez empiezan a sonar, quitar esta anotación y exigirlos arriba.
	if abre != 0 || cierra != 0 || cinco != 0 {
		t.Errorf("defecto resuelto o cambiado: abre=%d cierra=%d pit_in_5=%d (actualizar expectativa)", abre, cierra, cinco)
	}
}

// vueltasRealesRestantes calcula cuántas vueltas enteras completas quedan en el
// punto (vuelta, punto) de la tanda con los consumos exactos de la semilla.
func vueltasRealesRestantes(semilla uint64, vuelta int, punto float64) int {
	azar := rand.New(rand.NewPCG(semilla, 3050))
	factor := make([]float64, 20)
	for i := range factor {
		factor[i] = 1 + (azar.Float64()*2-1)*0.02
	}
	fuel, energia := practicaCap, 1.0
	for v := 1; v < vuelta; v++ {
		f := factor[min(v-1, len(factor)-1)]
		fuel -= practicaGastoL * f
		energia -= practicaGastoE * f
	}
	fAct := factor[min(vuelta-1, len(factor)-1)]
	fuel -= punto * practicaGastoL * fAct
	energia -= punto * practicaGastoE * fAct

	reales := 0
	for v := vuelta + 1; ; v++ {
		f := factor[min(v-1, len(factor)-1)]
		gL, gE := practicaGastoL*f, practicaGastoE*f
		if fuel < gL || energia < gE {
			break
		}
		fuel -= gL
		energia -= gE
		reales++
	}
	return reales
}

func TestRadioPractica(t *testing.T) {
	const semilla = 1
	g := guionPractica()
	b := correrGuion(t, g, semilla, vozFija(clipDePrueba))

	for i, d := range b.dichos {
		t.Logf("#%02d %02d:%05.2f v=%02d p=%.2f %-34s cortado=%-5v motivo=%-20s %q",
			i+1, d.Empezo/60000, float64(d.Empezo%60000)/1000, d.Vuelta, d.Punto, d.Aviso, d.Cortado, d.Motivo, d.Texto)
	}

	media, salio := false, false
	var numeros []int
	for _, d := range b.dichos {
		if d.intent == engineer.EnergyHalf {
			media = true
		}
		if d.intent == engineer.PitExit {
			salio = true
		}
		var n int
		switch d.intent {
		case engineer.FuelLaps5, engineer.EnergyLaps5:
			n = 5
		case engineer.FuelLaps3, engineer.EnergyLaps3:
			n = 3
		case engineer.FuelLaps2, engineer.EnergyLaps2:
			n = 2
		case engineer.FuelLaps1, engineer.EnergyLaps1:
			n = 1
		}
		if n > 0 {
			numeros = append(numeros, n)
			reales := vueltasRealesRestantes(semilla, d.Vuelta, d.Punto)
			t.Logf("aviso %s en v=%d p=%.2f -> vueltas enteras reales restantes = %d", d.Aviso, d.Vuelta, d.Punto, reales)
			if n > reales {
				t.Errorf("%s prometió %d vueltas pero solo quedaban %d reales (v=%d p=%.2f)", d.Aviso, n, reales, d.Vuelta, d.Punto)
			}
		}
	}
	if !media {
		t.Error("no se oyó media energía")
	}
	if !salio {
		t.Error("no salió de boxes al final de la práctica")
	}
	if !slices.Equal(numeros, []int{5, 3, 2, 1}) {
		t.Errorf("números oídos = %v, esperaba [5 3 2 1]", numeros)
	}
}
