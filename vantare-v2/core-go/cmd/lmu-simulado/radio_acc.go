package main

// El guion al estilo ACC se escribe como una captura sintética del formato de
// vantare-grabar-acc y entra por acc.OpenReplay: memoria compartida y UDP, con
// los datos que ACC no da (daños) y sus banderas.

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"time"
	"unicode/utf16"

	"vantare/core/internal/acc"
	"vantare/core/internal/engineer"
)

type escenaACC struct {
	amarilla, azul, sector []intervalo
	enBoxes, limitador     []intervalo
	// Cada rival espera 6 m por detrás, a 2,5 m de lado; desde «de» avanza hasta
	// ponerse en paralelo en accManiobra y desde «a» vuelve igual, sin tirones:
	// el traductor descarta la velocidad de un coche que acelera de golpe.
	rivales []rival
	// udpCada son los pasos entre actualizaciones de los coches por UDP; la
	// memoria compartida llega en todos. 0 = en todos.
	udpCada int
	// Depósito en litros; 0 = sin dato, como hasta que llega la página.
	deposito, carga, gasto float64
	// repostado entra a mitad del primer intervalo de enBoxes.
	repostado float64
	// carrera es su duración en segundos; 0 = una hora.
	carrera float64
	// Para las banderas: sectores sueltos (con la amarilla general, como el
	// juego), roja, negra y coches averiados. Con averiados la pista da la
	// vuelta, para que todos tengan su sitio en ella.
	amarillas   []amarillaEn
	roja, negra []intervalo
	averias     []averia
	// Para probar lo que falla en la red: dónde está cada coche (metros por
	// delante y a la izquierda del jugador), sin datagramas suyos, y cuánto
	// tardan en llegar con la posición ya vieja.
	lugar func(i int, t float64) (delante, lado float64, hay bool)
	mudo  func(i int, t float64) bool
	tarde time.Duration
}

// nivel es lo que queda en el depósito en el segundo t, con el coche en s.
func (e *escenaACC) nivel(t, s, salida float64) float64 {
	litros := e.carga - e.gasto*(s-salida)/radioVueltaM
	if len(e.enBoxes) > 0 && t >= (e.enBoxes[0].de+e.enBoxes[0].a)/2 {
		litros += e.repostado
	}
	return max(0, litros)
}

func guionACC() *guion {
	g := &guion{nombre: "acc", titulo: "Assetto Corsa Competizione", dura: 250,
		piloto: pilotoGuion{salida: 2500, tramos: []tramo{{0, 50}, {126, 16}, {147, 50}}},
		hueco:  []intervalo{{170, 180}},
	}
	e := escenaACC{
		// El paralelo (a menos de 4,5 m) llega a un tercio de la maniobra, 0,65 s.
		rivales: []rival{{de: 19.35, a: 24, lado: 2.5}, {de: 29.35, a: 34, lado: -2.5}, {de: 39.35, a: 46, lado: 2.5},
			{de: 41.35, a: 46, lado: -2.5}, {de: 219.85, a: 224, lado: 2.5}},
		amarilla:  []intervalo{{50, 56}, {169.5, 185}, {195, 200}, {220, 224}},
		azul:      []intervalo{{60, 66}, {195, 200}},
		sector:    []intervalo{{90, 96}},
		enBoxes:   []intervalo{{125, 145}},
		limitador: []intervalo{{127, 147}},
	}
	spotter := func(en float64, aviso engineer.Intent, que string) esperado {
		// ACC no da la velocidad: se deduce de posiciones, con 150 ms de más.
		return esperado{en: en, aviso: aviso, margen: 150 * time.Millisecond, que: que}
	}
	g.esperado = []esperado{
		spotter(20, engineer.CarLeft, "coche a la izquierda"),
		spotter(30, engineer.CarRight, "coche a la derecha"),
		{en: 40, aviso: engineer.CarLeft, margen: 150 * time.Millisecond, puedeCortarse: true, que: "coche a la izquierda"},
		spotter(42, engineer.ThreeWide, "llega otro por la derecha"),
		{en: 50, aviso: engineer.Yellow, que: "amarilla general"},
		{en: 60, aviso: engineer.Blue, que: "bandera azul"},
		{en: 125, aviso: engineer.EngageLimiter, puedeCortarse: true, que: "entra en boxes sin limitador"},
		{en: 125, aviso: engineer.PitEntry, puedeCortarse: true, tras: []engineer.Intent{engineer.EngageLimiter}, que: "entra en boxes"},
		{en: 145, aviso: engineer.DisengageLimiter, puedeCortarse: true, que: "sale de boxes con el limitador 20 s después de entrar"},
		{en: 145, aviso: engineer.PitExit, tras: []engineer.Intent{engineer.DisengageLimiter}, que: "sale de boxes"},
		{en: 169.5, aviso: engineer.Yellow, cortado: true, que: "amarilla cortada por la pérdida de datos", motivo: engineer.TraceReset},
		{en: 180, aviso: engineer.Yellow, que: "vuelven los datos y la amarilla sigue"},
		{en: 195, aviso: engineer.Yellow, que: "amarilla y azul a la vez"},
		{en: 195, aviso: engineer.Blue, tras: []engineer.Intent{engineer.Yellow}, que: "la azul espera a la amarilla"},
		{en: 220, aviso: engineer.Yellow, cortado: true, que: "amarilla que el spotter va a pisar", motivo: engineer.TracePreempted},
		spotter(220.5, engineer.CarLeft, "coche al lado mientras suena la amarilla"),
	}
	g.tirado(224, engineer.Yellow, engineer.TraceOutdated) // como en LMU
	// «Sigue ahí» a los 4 s del aviso, con el coche empezando a irse, y «libre»
	// cuando lleva medio segundo fuera.
	for _, en := range []float64{24, 34, 46, 224.5} {
		e := spotter(en, engineer.StillThere, "sigue ahí")
		e.cortado = en == 224.5 // se va a media frase: deja de ser verdad
		g.esperado = append(g.esperado, e)
	}
	for _, l := range []struct {
		en    float64
		aviso engineer.Intent
	}{{26.45, engineer.ClearLeft}, {48.45, engineer.ClearAll}, {226.45, engineer.ClearLeft}} {
		g.esperado = append(g.esperado, spotter(l.en, l.aviso, "se ha ido"))
	}
	g.esperado = append(g.esperado, esperado{en: 93, aviso: engineer.YellowSector2, que: "amarilla de sector en tu sector, a los 3 s"})
	for _, fin := range []float64{56, 96, 185, 200} {
		g.esperado = append(g.esperado, esperado{en: fin + 2.95, aviso: engineer.Green, que: "se acaba la amarilla"})
	}
	g.correr = func(b *banco, semilla uint64) error { return correrACC(g, &e, b, semilla) }
	return g
}

type captura struct{ shm, udp bytes.Buffer }

func (c *captura) pagina(tipo byte, at time.Duration, b []byte) {
	var h [13]byte
	h[0] = tipo
	if tipo != 2 {
		copy(h[1:5], b[:4])
	}
	binary.LittleEndian.PutUint64(h[5:], uint64(at))
	c.shm.Write(h[:])
	c.shm.Write(b)
}

func (c *captura) datagrama(at time.Duration, m accMensaje) {
	var h [12]byte
	binary.LittleEndian.PutUint32(h[:4], uint32(len(m)))
	binary.LittleEndian.PutUint64(h[4:], uint64(at))
	c.udp.Write(h[:])
	c.udp.Write(m)
}

func (c *captura) guardar(archivo string) error {
	suma := func(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
	manifiesto, err := json.Marshal(map[string]any{"schema": "vantare.acc-temporal-v1", "smVersion": "1.9",
		"sha256": map[string]string{"shm.bin": suma(c.shm.Bytes()), "udp.bin": suma(c.udp.Bytes())}})
	if err != nil {
		return err
	}
	f, err := os.Create(archivo)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, _ := gzip.NewWriterLevel(f, gzip.BestSpeed)
	t := tar.NewWriter(gz)
	for _, m := range []struct {
		nombre string
		datos  []byte
	}{{"shm.bin", c.shm.Bytes()}, {"udp.bin", c.udp.Bytes()}, {"manifest.json", manifiesto}} {
		if err := t.WriteHeader(&tar.Header{Name: m.nombre, Mode: 0o600, Size: int64(len(m.datos)), Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		if _, err := t.Write(m.datos); err != nil {
			return err
		}
	}
	if err := t.Close(); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	return f.Close()
}

type accMensaje []byte

func (m *accMensaje) u8(v int)      { *m = append(*m, byte(v)) }
func (m *accMensaje) u16(v int)     { *m = binary.LittleEndian.AppendUint16(*m, uint16(v)) }
func (m *accMensaje) i32(v int32)   { *m = binary.LittleEndian.AppendUint32(*m, uint32(v)) }
func (m *accMensaje) f32(v float64) { m.i32(int32(math.Float32bits(float32(v)))) }
func (m *accMensaje) text(s string) { m.u16(len(s)); *m = append(*m, s...) }
func (m *accMensaje) lap(ms int32)  { m.i32(ms); m.i32(0); m.u8(0); m.i32(0) }

func ancho(b []byte, at int, s string) {
	for i, u := range utf16.Encode([]rune(s)) {
		binary.LittleEndian.PutUint16(b[at+2*i:], u)
	}
}

func escribirF32(b []byte, at int, v float64) {
	binary.LittleEndian.PutUint32(b[at:], math.Float32bits(float32(v)))
}

const (
	accCoches   = 4 // el jugador es el 0
	accManiobra = 2.0
)

func escribirACC(g *guion, e *escenaACC, semilla uint64) *captura {
	c := &captura{}
	estatica := make([]byte, 820)
	ancho(estatica, 0, "1.9")
	ancho(estatica, 30, "1.10")
	ancho(estatica, 134, "Vantare Simulado")
	ancho(estatica, 200, "Piloto")
	ancho(estatica, 266, "Simulado")
	escribirF32(estatica, 416, e.deposito)
	registro := accMensaje{1}
	registro.i32(1)
	registro.u8(1)
	registro.u8(0)
	registro.text("")
	lista := accMensaje{4}
	lista.i32(1)
	lista.u16(accCoches)
	for i := range accCoches {
		lista.u16(i)
	}
	pista := accMensaje{5}
	pista.i32(1)
	pista.text("Vantare Simulado")
	pista.i32(1)
	pista.i32(int32(radioVueltaM))
	pista.u8(0) // cámaras
	pista.u8(0) // páginas de HUD
	paquete := int32(semilla)
	arranque := true
	inicioVuelta, ultimaVuelta := -(g.piloto.salida / 50), -1
	for k := range int(seg(g.dura) / radioPaso) {
		at := radioBase + time.Duration(k)*radioPaso
		t := (time.Duration(k) * radioPaso).Seconds()
		s, v := g.piloto.estado(t)
		vueltas := int(s / radioVueltaM)
		if vueltas != ultimaVuelta {
			if ultimaVuelta >= 0 {
				inicioVuelta = g.piloto.llega(float64(vueltas) * radioVueltaM)
			}
			ultimaVuelta = vueltas
		}
		if dentro(t, g.hueco) {
			continue
		}
		paquete++
		reloj := int32((t - inicioVuelta) * 1000)
		spline := math.Mod(s, radioVueltaM) / radioVueltaM
		sector := int32(min(2, int(spline*3)))
		if arranque {
			c.pagina(2, at, estatica)
		}
		fisica := make([]byte, 800)
		escribirI32(fisica, 0, paquete)
		escribirF32(fisica, 4, 0.9)
		escribirI32(fisica, 16, 4)
		escribirI32(fisica, 20, 6500)
		escribirF32(fisica, 28, v*3.6)
		escribirF32(fisica, 208, -math.Pi/2) // rumbo hacia +x
		if dentro(t, e.limitador) {
			escribirI32(fisica, 248, 1)
		}
		escribirF32(fisica, 288, 22)
		escribirF32(fisica, 292, 30)
		if e.deposito > 0 {
			escribirF32(fisica, 12, e.nivel(t, s, g.piloto.salida))
		}
		c.pagina(0, at, fisica)
		graficos := make([]byte, 1588)
		escribirI32(graficos, 0, paquete)
		escribirI32(graficos, 4, 2) // en directo
		escribirI32(graficos, 8, 2) // carrera
		escribirI32(graficos, 132, int32(vueltas))
		escribirI32(graficos, 136, 5)
		escribirI32(graficos, 140, reloj)
		escribirI32(graficos, 144, 60_000)
		escribirI32(graficos, 148, 60_000)
		if e.carrera > 0 { // manda sobre el reloj del UDP
			escribirF32(graficos, 152, max(0, e.carrera-t)*1000)
		}
		if dentro(t, e.enBoxes) {
			escribirI32(graficos, 1236, 1)
		}
		escribirI32(graficos, 164, sector)
		escribirF32(graficos, 248, spline)
		for slot := range 60 {
			escribirI32(graficos, 976+4*slot, -1)
		}
		escribirI32(graficos, 976, 0)
		if len(e.averias) > 0 {
			escribirF32(graficos, 256, math.Mod(s, radioVueltaM))
		} else {
			escribirF32(graficos, 256, s)
		}
		escribirI32(graficos, 1216, 0)
		if dentro(t, e.azul) {
			escribirI32(graficos, 1224, 1)
		}
		escribirF32(graficos, 1284, 3.1)                    // litros por vuelta
		escribirF32(graficos, 1412, max(0.5, 3-t/g.dura*3)) // se queda sin gasolina y nadie lo dice
		if e.deposito > 0 {
			escribirF32(graficos, 1284, e.gasto)
			escribirF32(graficos, 1412, e.nivel(t, s, g.piloto.salida)/e.gasto)
		}
		if dentro(t, e.amarilla) {
			escribirI32(graficos, 1500, 1)
		}
		if dentro(t, e.sector) {
			escribirI32(graficos, 1504+4*int(sector), 1)
		}
		for _, a := range e.amarillas {
			if t >= a.de && t < a.a {
				escribirI32(graficos, 1500, 1)
				escribirI32(graficos, 1504+4*a.sector, 1)
			}
		}
		if dentro(t, e.roja) {
			escribirI32(graficos, 1528, 1)
		}
		if dentro(t, e.negra) {
			escribirI32(graficos, 1224, 3)
		}
		c.pagina(1, at, graficos)
		if arranque {
			for _, m := range []accMensaje{registro, lista, pista} {
				c.datagrama(at, m)
			}
			for i := range accCoches {
				inscrito := accMensaje{6}
				inscrito.u16(i)
				inscrito.u8(1)
				inscrito.text("Equipo")
				inscrito.i32(int32(10 + i))
				inscrito.u8(0) // categoría
				inscrito.u8(0) // piloto actual
				inscrito.u16(0)
				inscrito.u8(1)
				inscrito.text("Piloto")
				inscrito.text(string(rune('A' + i)))
				inscrito.text("SIM")
				inscrito.u8(0)
				inscrito.u16(0)
				c.datagrama(at, inscrito)
			}
			arranque = false
		}
		sesion := accMensaje{2}
		sesion.u16(1)
		sesion.u16(0)
		sesion.u8(10) // carrera
		sesion.u8(5)  // en marcha
		sesion.f32(t * 1000)
		sesion.f32(max(0, cmp.Or(e.carrera, 3600)-t) * 1000)
		sesion.i32(0)
		for range 3 {
			sesion.text("x")
		}
		sesion.u8(0)
		sesion.i32(0)
		sesion.u8(22)
		sesion.u8(30)
		sesion.u8(0)
		sesion.u8(0)
		sesion.u8(0)
		sesion.lap(60_000)
		c.datagrama(at, sesion)
		for i := range accCoches {
			if k%max(1, e.udpCada) != 0 {
				break
			}
			x, y := s, 0.0
			if i > 0 {
				x, y = s+400*float64(i), 0
				// El coche i del guion, el que toque en cada momento.
				for n, o := range e.rivales {
					if n%(accCoches-1)+1 != i || t < o.de-5 || t >= o.a+accManiobra {
						continue
					}
					avance := func(desde float64) float64 { // de 0 a 1
						return (1 - math.Cos(math.Pi*max(0, min(1, (t-desde)/accManiobra)))) / 2
					}
					x, y = s-6+(6-o.detras)*(avance(o.de)-avance(o.a)), o.lado
				}
			}
			if e.lugar != nil && i > 0 {
				if dx, dy, hay := e.lugar(i, t); hay {
					x, y = s+dx, dy
				}
			}
			suSpline := spline
			if len(e.averias) > 0 {
				for k, a := range e.averias {
					if i == accCoches-1-k && t >= a.de && t < a.a {
						x = a.en + a.v*(t-a.de)
					}
				}
				x = math.Mod(x, radioVueltaM)
				suSpline = x / radioVueltaM
			}
			coche := accMensaje{3}
			coche.u16(i)
			coche.u16(0)
			coche.u8(1)
			coche.u8(5)
			coche.f32(x)
			coche.f32(y)
			coche.f32(-math.Pi / 2)
			lugar := 1
			if i == 0 && dentro(t, e.enBoxes) {
				lugar = 2
			}
			coche.u8(lugar)
			coche.u16(int(v * 3.6))
			puesto := 5 + i
			if e.carrera > 0 { // hace falta un líder: el coche 1, con el piloto último
				puesto = 1 + (i+accCoches-1)%accCoches
			}
			coche.u16(puesto)
			coche.u16(puesto)
			coche.u16(0)
			coche.f32(suSpline)
			coche.u16(vueltas)
			coche.i32(0)
			coche.lap(60_000)
			coche.lap(60_000)
			coche.lap(reloj)
			if e.mudo == nil || !e.mudo(i, t) {
				c.datagrama(at+e.tarde, coche)
			}
		}
	}
	return c
}

func correrACC(g *guion, e *escenaACC, b *banco, semilla uint64) error {
	archivo := filepath.Join(filepath.Dir(b.control), "acc.tar.gz")
	if err := escribirACC(g, e, semilla).guardar(archivo); err != nil {
		return err
	}
	fuente, err := acc.OpenReplay(archivo)
	if err != nil {
		return err
	}
	defer fuente.Close()
	for k := range int(seg(g.dura) / radioPaso) {
		b.ahora = time.Duration(k) * radioPaso
		// Memoria y UDP del mismo instante entran uno a uno, pero el Ingeniero
		// solo recibe la foto completa, como con la tubería real; las de en medio,
		// solo si traen un hecho.
		for at, hay := fuente.NextRecordedAt(); hay && at <= radioBase+b.ahora; at, hay = fuente.NextRecordedAt() {
			if err := b.nucleo.Step(fuente, radioBase+b.ahora); err != nil {
				return err
			}
			// La primera foto es la base: sin ella no se aceptan hechos.
			if b.revision == ([2]uint64{}) || b.diario.Tail() != b.lector.Cursor() {
				if err := b.entregar(); err != nil {
					return err
				}
			}
		}
		if err := b.entregar(); err != nil {
			return err
		}
		if err := b.latir(); err != nil {
			return err
		}
	}
	return nil
}
