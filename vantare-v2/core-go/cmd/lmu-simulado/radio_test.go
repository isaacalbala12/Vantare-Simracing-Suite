package main

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"path/filepath"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/engineer"
	"vantare/core/internal/flows"
)

func init() { radioGrabacion = "../../../testdata/rust-port/lmu47-high-rate-60s.tar.gz" }

// vozFija: todos los clips duran lo mismo, así las pruebas no necesitan los WAV.
func vozFija(d time.Duration) func(engineer.Intent) time.Duration {
	return func(engineer.Intent) time.Duration { return d }
}

const clipDePrueba = 1760 * time.Millisecond // 1,5 s de voz y la radio

func correrGuion(t *testing.T, g *guion, semilla uint64, dura func(engineer.Intent) time.Duration) *banco {
	t.Helper()
	b, err := radioCorrer(g, semilla, dura)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Cada aviso suena en el instante que dice el guion, con los defectos conocidos
// anotados aparte, ninguno de más y ninguno descartado sin preverlo. Si se
// arregla un defecto, esto falla: hay que quitarlo del guion.
func TestRadioGuiones(t *testing.T) {
	dichos := map[engineer.Intent]bool{}
	for _, g := range radioGuiones() {
		b := correrGuion(t, g, 1, vozFija(clipDePrueba))
		for _, f := range g.comparar(b) {
			if !f.Bien {
				t.Errorf("%s: %s (%s): esperado %d ms, dicho %d ms, margen %d", g.nombre, f.Aviso, f.Que, f.Esperado, f.Dicho, f.Margen)
			}
		}
		if len(b.descartados) != len(g.tirados) {
			t.Errorf("%s: descartados %+v", g.nombre, b.descartados)
		}
		for i, d := range b.descartados[:min(len(b.descartados), len(g.tirados))] {
			quiero := g.tirados[i]
			if at := time.Duration(d.En) * time.Millisecond; d.intent != quiero.aviso || d.Motivo != string(quiero.motivo) ||
				at < seg(quiero.en) || at > seg(quiero.en)+radioMargen {
				t.Errorf("%s: descartado %+v, quería %v en %.3f", g.nombre, d, quiero.aviso.Key(), quiero.en)
			}
		}
		for _, d := range b.dichos {
			dichos[d.intent] = true
			if d.intent == engineer.LapCompleted && d.Acabo-d.Empezo > radioPaso.Milliseconds() {
				t.Errorf("%s: la vuelta completada ya se oye %d ms: quitar el defecto", g.nombre, d.Acabo-d.Empezo)
			}
			for _, h := range g.hueco {
				if at := float64(d.Empezo) / 1000; at >= h.de+0.5 && at < h.a {
					t.Errorf("%s: habla sin datos: %+v", g.nombre, d)
				}
			}
		}
	}
	for _, i := range engineer.Intents {
		if !dichos[i] {
			t.Error("ningún guion provoca", i.Key())
		}
	}
}

func TestRadioMismaSemillaMismoRegistro(t *testing.T) {
	for n := range radioGuiones() {
		var escritos [2][]byte
		for i := range escritos {
			g := radioGuiones()[n]
			var err error
			escritos[i], err = json.Marshal(registro(g, correrGuion(t, g, 7, vozFija(clipDePrueba)), 7, "K"))
			if err != nil {
				t.Fatal(err)
			}
		}
		if !bytes.Equal(escritos[0], escritos[1]) {
			t.Error("el registro cambia entre dos pasadas", n)
		}
	}
}

// Con clips largos, la salida de boxes (10 s de vida) no llega a decirse: antes
// suenan la amarilla y la azul, de 6 s cada una.
func TestRadioCaducaEnCola(t *testing.T) {
	g := &guion{nombre: "cola", dura: 60, piloto: pilotoGuion{salida: 2000, tramos: []tramo{{0, 50}}}}
	e := escenaLMU{amarilla: []intervalo{{40, 55}}, azul: []intervalo{{40, 55}}, enBoxes: []intervalo{{10, 40}},
		limitador: []intervalo{{9, 45}}, gasolina: [][2]float64{{0, 80}, {60, 70}}}
	g.correr = func(b *banco, semilla uint64) error { return correrLMU(g, &e, b, semilla) }
	g.esperado = []esperado{
		{en: 10, aviso: engineer.PitEntry},
		{en: 20, aviso: engineer.LapCompleted, cortado: true},
		{en: 40, aviso: engineer.Yellow},
		{en: 40, aviso: engineer.Blue, tras: []engineer.Intent{engineer.Yellow}},
	}
	b := correrGuion(t, g, 1, vozFija(6*time.Second))
	for _, f := range g.comparar(b) {
		if !f.Bien {
			t.Errorf("%+v", f)
		}
	}
	if len(b.descartados) != 1 {
		t.Fatalf("%+v", b.descartados)
	}
	d := b.descartados[0]
	if d.intent != engineer.PitExit || d.Motivo != string(engineer.TraceExpired) || d.En < 50_000 || d.En > 50_100 {
		t.Fatalf("%+v", d)
	}
}

// Defecto conocido en ACC: los rivales llegan por UDP cada 100 ms y el coche
// propio antes, por memoria compartida. Con un coche 3 m por detrás a 180 km/h,
// el desfase lo saca del solape y el spotter lo anuncia una y otra vez.
func TestRadioDefectoSpotterACCConUDPLento(t *testing.T) {
	anuncios := func(udpCada int) (n int) {
		g := &guion{nombre: "acc-udp", dura: 30, piloto: pilotoGuion{salida: 500, tramos: []tramo{{0, 50}}}}
		e := escenaACC{rivales: []rival{{de: 10, a: 20, lado: 2.5, detras: 3}}, udpCada: udpCada}
		g.correr = func(b *banco, semilla uint64) error { return correrACC(g, &e, b, semilla) }
		for _, d := range correrGuion(t, g, 1, vozFija(clipDePrueba)).dichos {
			if d.intent == engineer.CarLeft {
				n++
			}
		}
		return n
	}
	if seguido, lento := anuncios(1), anuncios(2); seguido != 1 || lento < 3 {
		t.Fatalf("anuncios del mismo coche: %d con UDP al día, %d cada 100 ms (arreglado: quitar esta prueba o darle la vuelta)", seguido, lento)
	}
}

// Defecto conocido: la tubería manda al Ingeniero la última foto junto al hecho
// pendiente (flows acepta hechos de fotos anteriores), pero el Ingeniero exige
// que la secuencia sea la misma. Si el núcleo publica una foto más antes de que
// se entregue, la entrada a boxes se pierde sin decirse.
func TestRadioDefectoHechoConFotoPosterior(t *testing.T) {
	foto := func(seq uint64, boxes bool) *domain.Snapshot {
		s := &domain.Snapshot{Epoch: 1, Sequence: seq}
		s.State.SourceState = domain.SourceStateLive
		s.State.Player = &domain.Player{Car: 7}
		s.State.Cars = []domain.Car{{ID: 7, InPits: domain.Reliable(boxes)}}
		return s
	}
	for _, c := range []struct {
		nombre     string
		entregada  *domain.Snapshot
		dicesBoxes bool
	}{{"la foto del hecho", foto(11, true), true}, {"una posterior", foto(12, true), false}} {
		diario := flows.NewJournal(flows.Cursor{Epoch: 1})
		lector := flows.NewConsumer(flows.Cursor{Epoch: 1})
		control := filepath.Join(t.TempDir(), "cursor")
		consumidor, err := engineer.Resume(control)
		if err != nil {
			t.Fatal(err)
		}
		radio, err := engineer.NewRadio(engineer.LocaleEs, "")
		if err != nil {
			t.Fatal(err)
		}
		ajustes := engineer.DefaultSettings()
		ajustes.Enabled = true
		if _, err := radio.Configure(ajustes); err != nil {
			t.Fatal(err)
		}
		var salida bytes.Buffer
		entregar := func(s *domain.Snapshot, ahora time.Duration) {
			entrega, err := lector.Poll(diario)
			if err != nil {
				t.Fatal(err)
			}
			aplicado, err := consumidor.Apply(&flows.Frame{Snapshot: s, Tail: diario.Tail(), Delivery: entrega}, control)
			if err != nil {
				t.Fatal(err)
			}
			if err := radio.Ingest(s, &aplicado, ahora, io.Writer(&salida)); err != nil {
				t.Fatal(err)
			}
			lector.Ack()
		}
		entregar(foto(10, false), time.Second)
		diario.Observe(foto(10, false), foto(11, true))
		entregar(c.entregada, time.Second+50*time.Millisecond)
		if dice := bytes.Contains(salida.Bytes(), []byte(`"pitstops.entry"`)); dice != c.dicesBoxes {
			t.Errorf("con %s: dice boxes=%v, quería %v", c.nombre, dice, c.dicesBoxes)
		}
	}
}

func TestRadioULawYMezcla(t *testing.T) {
	// G.711: el silencio es 0xff y los extremos, 0x80 y 0x00.
	for muestra, quiero := range map[int16]byte{0: 0xff, math.MaxInt16: 0x80, math.MinInt16: 0x00} {
		if got := uLaw(muestra); got != quiero {
			t.Errorf("uLaw(%d) = %#x", muestra, got)
		}
	}
	largo := make([]int16, radioHz)
	for i := range largo {
		largo[i] = 1000
	}
	pista := mezclar(3, []radioDicho{{intent: engineer.Yellow, Empezo: 1000, Acabo: 1500, Cortado: true}},
		map[engineer.Intent]clip{engineer.Yellow: {muestras: largo}})
	if pista[radioHz-1] != 0 || pista[radioHz] != 1000 || pista[radioHz+radioHz/2-1] >= 1000 || pista[radioHz+radioHz/2] != 0 {
		t.Error("el corte no cae donde debe")
	}
}
