package main

// La radio del Ingeniero de una carrera con guion, sin juego ni altavoces: las
// fotos salen del traductor y del núcleo reales y pasan por engineer.Engineer y
// engineer.Radio como en vantare-engineer. El tiempo es virtual.

import (
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/engineer"
	"vantare/core/internal/flows"
)

const (
	radioPaso  = 50 * time.Millisecond
	radioRuido = 30
)

// vozSimulada ocupa la radio lo que dura cada clip, con el tope de su TTL, como
// hace cachedVoice con WinMM.
type vozSimulada struct {
	dura  func(engineer.Intent) time.Duration
	suena bool
	hasta time.Duration
}

func (v *vozSimulada) Play(_ engineer.Locale, i engineer.Intent, _, _ uint8, ahora time.Duration) (bool, error) {
	v.suena, v.hasta = true, ahora+min(v.dura(i), i.TTL())
	return true, nil
}

func (v *vozSimulada) Stop() error { v.suena = false; return nil }

func (v *vozSimulada) Tick(ahora time.Duration) (bool, error) {
	if !v.suena || ahora < v.hasta {
		return false, nil
	}
	v.suena = false
	return true, nil
}

// radioDicho es un aviso que sonó. Los tiempos son ms desde el inicio del guion.
type radioDicho struct {
	Aviso     string  `json:"aviso"`
	Texto     string  `json:"texto"`
	Prioridad uint8   `json:"prioridad"`
	Clip      string  `json:"clip"`
	Vuelta    int     `json:"vuelta"`
	Punto     float64 `json:"punto"` // fracción de la vuelta al empezar
	Pedido    int64   `json:"pedido_ms"`
	Empezo    int64   `json:"empezo_ms"`
	Acabo     int64   `json:"acabo_ms"`
	Cortado   bool    `json:"cortado"`
	Motivo    string  `json:"motivo,omitempty"`
	intent    engineer.Intent
}

// radioTirado es un aviso que salió de la cola sin decirse.
type radioTirado struct {
	Aviso  string  `json:"aviso"`
	Texto  string  `json:"texto"`
	Vuelta int     `json:"vuelta"`
	Punto  float64 `json:"punto"`
	Pedido int64   `json:"pedido_ms"`
	En     int64   `json:"descartado_ms"`
	Motivo string  `json:"motivo"`
	intent engineer.Intent
}

type banco struct {
	nucleo      *core.Core
	diario      *flows.Journal
	lector      *flows.Consumer
	consumidor  *engineer.Engineer
	radio       *engineer.Radio
	control     string
	foto        domain.Photo
	revision    [2]uint64
	ultimaFoto  time.Duration
	sinFuente   bool
	ahora       time.Duration // tiempo del guion
	posicion    func(time.Duration) (vuelta int, punto float64)
	dura        func(engineer.Intent) time.Duration
	dichos      []radioDicho
	descartados []radioTirado
	fallo       error
}

// radioBase separa el guion del cero: un instante 0 confunde a las caducidades.
const radioBase = time.Second

func nuevoBanco(dir string, dura func(engineer.Intent) time.Duration, posicion func(time.Duration) (int, float64)) (*banco, error) {
	b := &banco{nucleo: core.New(1), diario: flows.NewJournal(flows.Cursor{Epoch: 1}), lector: flows.NewConsumer(flows.Cursor{Epoch: 1}),
		control: filepath.Join(dir, "cursor"), dura: dura, posicion: posicion, sinFuente: true}
	b.nucleo.Events = b.diario
	var err error
	if b.consumidor, err = engineer.Resume(b.control); err != nil {
		return nil, err
	}
	b.consumidor.Unsaved = func(err error) { b.fallo = errors.Join(b.fallo, err) }
	if b.radio, err = engineer.NewRadio(engineer.LocaleEs, ""); err != nil {
		return nil, err
	}
	ajustes := engineer.DefaultSettings()
	ajustes.Enabled, ajustes.Volume, ajustes.RadioNoise = true, 100, radioRuido
	if _, err := b.radio.Configure(ajustes); err != nil {
		return nil, err
	}
	b.radio.Simulate(&vozSimulada{dura: dura}, b.anotar)
	return b, nil
}

func (b *banco) cerrar() { b.nucleo.Close() }

func (b *banco) lugar() (int, float64) {
	v, p := b.posicion(b.ahora)
	return v, math.Round(p*1000) / 1000
}

func (b *banco) anotar(t engineer.Trace) {
	ahora, pedido := b.ahora.Milliseconds(), (t.Created - radioBase).Milliseconds()
	vuelta, punto := b.lugar()
	switch t.Kind {
	case engineer.TraceStarted:
		b.dichos = append(b.dichos, radioDicho{Aviso: t.Intent.Key(), Texto: t.Intent.Text(engineer.LocaleEs), Prioridad: t.Intent.Priority(),
			Clip: radioClips[t.Intent], Vuelta: vuelta, Punto: punto, Pedido: pedido, Empezo: ahora, intent: t.Intent})
	case engineer.TraceEnded, engineer.TraceCut:
		for i := len(b.dichos) - 1; i >= 0; i-- {
			if d := &b.dichos[i]; d.intent == t.Intent && d.Pedido == pedido {
				d.Acabo, d.Motivo = ahora, string(t.Reason)
				d.Cortado = t.Kind == engineer.TraceCut
				if t.Kind == engineer.TraceEnded && b.dura(t.Intent) > t.Intent.TTL() {
					d.Cortado, d.Motivo = true, "caducó sonando"
				}
				return
			}
		}
	case engineer.TraceDropped:
		b.descartados = append(b.descartados, radioTirado{Aviso: t.Intent.Key(), Texto: t.Intent.Text(engineer.LocaleEs),
			Vuelta: vuelta, Punto: punto, Pedido: pedido, En: ahora, Motivo: string(t.Reason), intent: t.Intent})
	}
}

// entregar lleva al Ingeniero lo que el núcleo acaba de publicar, hecho a hecho.
func (b *banco) entregar() error {
	b.nucleo.Latest(&b.foto)
	revision := [2]uint64{b.foto.Epoch, b.foto.Sequence}
	if b.foto.Sequence == 0 || revision == b.revision {
		return nil
	}
	b.revision, b.ultimaFoto, b.sinFuente = revision, b.ahora, false
	for {
		entrega, err := b.lector.Poll(b.diario)
		if err != nil {
			return err
		}
		frame := flows.Frame{Snapshot: &b.foto.Snapshot, Tail: b.diario.Tail(), Delivery: entrega}
		aplicado, err := b.consumidor.Apply(&frame, b.control)
		if err != nil {
			return err
		}
		if err := b.radio.Ingest(frame.Snapshot, &aplicado, radioBase+b.ahora, io.Discard); err != nil {
			return err
		}
		if entrega.Tag == flows.DeliveryNone {
			return nil
		}
		b.lector.Ack()
	}
}

// leer hace un paso del núcleo con el adaptador, si lo hay, y lo entrega.
func (b *banco) leer(fuente domain.Adapter) error {
	if fuente != nil {
		if err := b.nucleo.Step(fuente, radioBase+b.ahora); err != nil {
			return err
		}
	}
	return b.entregar()
}

// latir es el resto del bucle de vantare-engineer: silencio de la fuente y voz.
func (b *banco) latir() error {
	b.nucleo.Tick(radioBase + b.ahora)
	if err := b.entregar(); err != nil {
		return err
	}
	if !b.sinFuente && b.ahora-b.ultimaFoto >= 500*time.Millisecond {
		if err := b.radio.Clear(); err != nil {
			return err
		}
		b.sinFuente = true
	}
	return errors.Join(b.fallo, b.radio.Tick(radioBase+b.ahora, io.Discard))
}

// radioCorrer pasa un guion entero y devuelve lo dicho y lo descartado.
func radioCorrer(g *guion, semilla uint64, dura func(engineer.Intent) time.Duration) (*banco, error) {
	dir, err := os.MkdirTemp("", "radio-simulada-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	b, err := nuevoBanco(dir, dura, g.piloto.lugar)
	if err != nil {
		return nil, err
	}
	defer b.cerrar()
	return b, g.correr(b, semilla)
}
