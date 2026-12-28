// Package acc es el adaptador de Assetto Corsa Competizione: memoria compartida
// del jugador y broadcasting UDP v4 de la parrilla. Port de
// native/runtime/src/adapter/acc (REVIEW.md explica cada señal).
package acc

import (
	"encoding/binary"
	"math"
	"slices"
	"strings"
	"unicode/utf16"

	"vantare/core/internal/domain"
)

// Layout de ksBroadcastingNetwork/BroadcastingNetworkProtocol.cs, v4.
const maxCars = 104

// invalid es un dato ajeno que no se admite.
type invalid string

func (e invalid) Error() string { return string(e) }

func i32(b []byte, at int) int32 { return int32(binary.LittleEndian.Uint32(b[at:])) }

func f32(b []byte, at int) float64 {
	return float64(math.Float32frombits(binary.LittleEndian.Uint32(b[at:])))
}

// wide lee un texto UTF-16 terminado en cero y lo sanea: los nombres los elige
// otro usuario.
func wide(b []byte, at, size int) string {
	var units []uint16
	for i := at; i+1 < at+size; i += 2 {
		u := binary.LittleEndian.Uint16(b[i:])
		if u == 0 {
			break
		}
		units = append(units, u)
	}
	return domain.SanitizeDisplay(string(utf16.Decode(units)))
}

// reader es un cursor acotado: la primera lectura que no cabe deja err puesto y
// las siguientes dan cero.
type reader struct {
	b   []byte
	err error
}

var zeros [8]byte

func (r *reader) take(n int) []byte {
	if r.err != nil || n > len(r.b) {
		if r.err == nil {
			r.err = invalid("datagrama truncado")
		}
		r.b = nil
		return zeros[:min(n, len(zeros))]
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

func (r *reader) u8() uint8    { return r.take(1)[0] }
func (r *reader) u16() uint16  { return binary.LittleEndian.Uint16(r.take(2)) }
func (r *reader) i32() int32   { return i32(r.take(4), 0) }
func (r *reader) f32() float64 { return f32(r.take(4), 0) }

func (r *reader) text() string {
	n := int(r.u16())
	if n > len(r.b) {
		r.take(n) // marca el error
		return ""
	}
	return domain.SanitizeDisplay(strings.ToValidUTF8(string(r.take(n)), "\uFFFD"))
}

type optional struct {
	v  float64
	ok bool
}

func some(v float64, ok bool) optional {
	if !ok {
		return optional{}
	}
	return optional{v, true}
}

type lap struct {
	time   optional
	splits [3]optional
}

type carUpdate struct {
	index, driver            uint16
	driverCount              uint8
	x, y, yaw                float64
	location                 uint8
	position, cupPosition    uint16
	spline                   float64
	laps                     uint16
	best, last, currentTimes lap
}

type entry struct {
	index   uint16
	model   uint8
	number  int32
	cup     uint8
	drivers []string
}

func (e entry) equal(o entry) bool {
	return e.index == o.index && e.model == o.model && e.number == o.number && e.cup == o.cup && slices.Equal(e.drivers, o.drivers)
}

type sessionUpdate struct {
	event, index       uint16
	kind, phase        uint8
	elapsed, end       float64
	airK, trackK       float64
	rain, trackWetness float64
}

type registration struct {
	id      int32
	success bool
}

type entryList struct {
	connection int32
	indices    []uint16
}

type trackData struct {
	connection, id, meters int32
	name                   string
}

type raceEvent struct{}

// lapTime: ACC usa 0, negativos y MaxInt32 como marcadores.
func lapTime(ms int32) optional {
	return some(float64(ms)/1000, ms > 0 && ms != math.MaxInt32)
}

func (r *reader) lap(current bool) (out lap) {
	ms := r.i32()
	out.time = lapTime(ms)
	if current && ms == 0 {
		out.time = optional{0, true}
	}
	r.take(4) // carIndex, driverIndex
	count := int(r.u8())
	if count > 3 {
		if r.err == nil {
			r.err = invalid("más de tres sectores en el protocolo ACC v4")
		}
		return out
	}
	for i := range count {
		out.splits[i] = lapTime(r.i32())
	}
	r.take(4) // invalid, validForBest, outlap, inlap
	return out
}

// parse devuelve el mensaje del datagrama: registration, sessionUpdate,
// carUpdate, entryList, entry, trackData o raceEvent.
func parse(b []byte) (any, error) {
	r := &reader{b: b}
	var message any
	switch r.u8() {
	case 1:
		m := registration{id: r.i32(), success: r.u8() > 0}
		r.u8()   // read-only
		r.text() // no imprimir: puede contener credenciales
		message = m
	case 2:
		message = r.session()
	case 3:
		message = r.car()
	case 4:
		m := entryList{connection: r.i32()}
		count := int(r.u16())
		if count > maxCars {
			return nil, invalid("parrilla ACC supera 104 coches")
		}
		for range count {
			index := r.u16()
			if r.err != nil {
				break
			}
			if slices.Contains(m.indices, index) {
				return nil, invalid("carIndex duplicado")
			}
			m.indices = append(m.indices, index)
		}
		message = m
	case 5:
		m := trackData{connection: r.i32(), name: r.text()}
		m.id, m.meters = r.i32(), r.i32()
		sets := int(r.u8())
		for i := 0; i < sets && r.err == nil; i++ {
			r.text()
			cameras := int(r.u8())
			for j := 0; j < cameras && r.err == nil; j++ {
				r.text()
			}
		}
		pages := int(r.u8())
		for i := 0; i < pages && r.err == nil; i++ {
			r.text()
		}
		message = m
	case 6:
		m := entry{index: r.u16()}
		m.model = r.u8()
		r.text() // equipo
		m.number, m.cup = r.i32(), r.u8()
		r.u8()  // piloto actual: las actualizaciones traen el vigente
		r.u16() // nacionalidad
		count := int(r.u8())
		for i := 0; i < count && r.err == nil; i++ {
			first, last := r.text(), r.text()
			r.text()  // nombre corto
			r.take(3) // categoría, nacionalidad
			m.drivers = append(m.drivers, strings.TrimSpace(first+" "+last))
		}
		message = m
	case 7:
		r.u8()
		r.text()
		r.take(8)
		// Un suceso puntual no es una bandera persistente.
		message = raceEvent{}
	default:
		if r.err == nil {
			return nil, invalid("tipo UDP ACC desconocido")
		}
	}
	if r.err != nil {
		return nil, r.err
	}
	if len(r.b) != 0 {
		return nil, invalid("bytes sobrantes en datagrama ACC v4")
	}
	return message, nil
}

func (r *reader) session() sessionUpdate {
	m := sessionUpdate{event: r.u16(), index: r.u16(), kind: r.u8(), phase: r.u8()}
	m.elapsed, m.end = r.f32()/1000, r.f32()/1000
	r.i32() // coche enfocado
	for range 3 {
		r.text()
	}
	if r.u8() > 0 {
		r.take(8) // relojes de repetición
	}
	r.take(4) // hora del día
	m.airK = float64(r.u8()) + 273.15
	m.trackK = float64(r.u8()) + 273.15
	r.u8() // nubes
	// SDK v4: lluvia y humedad = byte / 10, fracciones.
	m.rain = float64(r.u8()) / 10
	m.trackWetness = float64(r.u8()) / 10
	r.lap(false)
	return m
}

func (r *reader) car() carUpdate {
	m := carUpdate{index: r.u16(), driver: r.u16(), driverCount: r.u8()}
	r.u8() // marcha UDP: el jugador sale siempre de physics
	m.x, m.y, m.yaw = r.f32(), r.f32(), r.f32()
	m.location = r.u8()
	r.u16() // km/h
	m.position, m.cupPosition = r.u16(), r.u16()
	r.u16() // trackPosition no es fiable
	m.spline, m.laps = r.f32(), r.u16()
	r.i32() // delta contra la mejor de la sesión, no la propia
	m.best = r.lap(false)
	m.last = r.lap(false)
	m.currentTimes = r.lap(true)
	return m
}
