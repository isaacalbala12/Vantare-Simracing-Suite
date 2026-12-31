package lmu

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"vantare/core/internal/crt"
	"vantare/core/internal/domain"
)

const (
	maxVehicles     = 104
	scoringBase     = 2192
	scoringStride   = 584
	telemetryBase   = 128468
	telemetryStride = 1888
	// mGamePhase de la clasificación.
	gamePhaseOffset = 1740
	phaseOver       = 8
	// mFrontTireCompoundName y, detrás, el principio de mRearTireCompoundName:
	// basta para saber si es otro, y así se copia menos.
	// mVehFilename en la fila de clasificación.
	vehicleFileOffset = 544
	vehicleFileSize   = 32
	// mVehicleModel en telemetría: tras mVirtualEnergy y cuatro diferencias.
	modelOffset = 796
	modelSize   = 30
	// mDentSeverity, mDetached de la carrocería y el de cada rueda, en telemetría.
	dentsOffset         = 544
	detachedOffset      = 542
	wheelDetachedOffset = 848 + 178
	rearZone            = 4
	compoundOffset      = 620
	compoundName        = 16
	rearOffset          = compoundOffset + 18
	rearName            = 2
	// mCompoundType de cada rueda (TelemWheelV01, cuatro seguidas).
	wheelCompoundOffset = 848 + 241
	wheelStride         = 260
	maxOvertimeS        = 30 * 60
)

type kind uint8

const (
	unknown kind = iota
	practice
	qualifying
	race
	warmup
)

var (
	errShortFrame   = errors.New("buffer LMU más corto que el layout")
	errVehicleCount = errors.New("número de coches fuera de rango")
	errTrack        = errors.New("nombre de circuito inválido")
	errGrid         = errors.New("parrilla inconsistente")
)

type frame struct {
	track                string
	kind                 kind
	number               int32
	clock                optional[time.Duration]
	end, length, toStart optional[float64]
	maxLaps              optional[uint32]
	weather              domain.Weather
	vehicles             [maxVehicles]vehicle
	count, player        int
	// vehicleFile es el .veh del jugador sin extensión; "" si no vale.
	vehicleFile string
	model       string // mVehicleModel del jugador; "" si no vale
	// discarded son las filas imposibles de rivales que no se publican;
	// missing, la primera posición que queda libre por ellas.
	discarded int
	missing   uint32
	inputs    inputs
	phase     byte
	// grids: cada coche trae su propia posición de salida.
	grids bool
}

type vehicle struct {
	slot                                                           int32
	driver, name, class                                            string
	position, laps, lapsNext, lapsLeader, penalties                uint32
	inPit                                                          bool
	distance, progress, best, last, estimate, timeNext, timeLeader optional[float64]
	// progress es mTimeIntoLap (posición); lapStart, mLapStartET (reloj).
	lapStart                      optional[float64]
	sector                        uint8
	lastSectors, bestSectors      [3]optional[float64]
	currentSectors                [2]optional[float64]
	lapCounts, pitStopped, garage optional[bool]
	pose                          optional[domain.Pose]
	velocity                      optional[[2]float64]
	checkered                     bool             // mFinishStatus: ya vio la bandera a cuadros
	retired                       bool             // o abandonó o lo descalificaron
	grid                          optional[uint32] // mQualification
	compound                      optional[domain.TyreCompound]
}

type inputs struct {
	clock                                                                optional[time.Duration]
	tyres                                                                [4]optional[float64]
	gear                                                                 optional[int8]
	rpm, speed, throttle, brake, clutch, steering, fuel, capacity, delta optional[float64]
	limiter                                                              optional[bool]
	body                                                                 optional[float64]
	zones                                                                optional[[8]uint8]
	detached                                                             optional[bool]
	wheelsDetached                                                       optional[[4]bool]
}

// admit lee una imagen de cualquier versión de LMU: el número no dice si la
// memoria ha cambiado de forma. Lo dice el contenido: si no cuadran los coches,
// los puestos o los identificadores de las dos tablas, se rechaza entera.
func (f *frame) admit(b []byte) error {
	if len(b) < objectOutSize {
		return errShortFrame
	}
	count := int(i32(b, 1736))
	if count < 0 || count > maxVehicles {
		return errVehicleCount
	}
	track, ok := readText(b[1632:1696], f.track, false)
	if !ok {
		return errTrack
	}
	f.count, f.player, f.track, f.inputs = count, -1, track, inputs{}
	previousFile, previousModel := f.vehicleFile, f.model
	f.vehicleFile, f.model = "", ""
	f.discarded, f.missing = 0, 0
	f.phase, f.grids = b[gamePhaseOffset], true
	f.number, f.kind = i32(b, 1696), unknown
	switch n := f.number; {
	case n >= 1 && n <= 4:
		f.kind = practice
	case n >= 5 && n <= 8:
		f.kind = qualifying
	case n == 9:
		f.kind = warmup
	case n >= 10 && n <= 13:
		f.kind = race
	}
	source, end, length := f64(b, 1700), f64(b, 1708), f64(b, 1720)
	laps := i32(b, 1716)
	f.clock = duration(source)
	// Pasado el final queda la vuelta en curso: el dato sigue valiendo un rato.
	// Mucho más allá, ese final no es el de esta sesión.
	f.end = when(end, finite(end) && (!finite(source) || end >= source || end > 0 && source-end <= maxOvertimeS))
	f.length = positive(length)
	f.maxLaps = when(uint32(laps), laps > 0 && laps <= 10000)
	f.toStart, f.weather = optional[float64]{}, domain.Weather{}
	if count == 0 {
		return nil
	}
	f.weather = readWeather(b)

	// Las entradas de telemetría sin hueco válido o repetidas no casan con nadie.
	var slots [maxVehicles]int32
	var repeated [maxVehicles]bool
	for i := range slots[:count] {
		id := i32(b, telemetryBase+i*telemetryStride)
		if j := slotIndex(slots[:i], id); id < 0 || j >= 0 {
			if j >= 0 {
				repeated[j] = true
			}
			id = -1
		}
		slots[i] = id
	}
	// El jugador se lee primero: si su fila choca con la de un rival, sobra la
	// del rival. Si la suya es imposible, no hay imagen.
	var positions, grids [maxVehicles + 1]bool
	var used [maxVehicles]bool
	player := -1
	for i := range count {
		if b[scoringBase+i*scoringStride+196] == 1 {
			if player >= 0 {
				return errGrid
			}
			player = i
		}
	}
	playerTelemetry := -1
	if player >= 0 {
		row := b[scoringBase+player*scoringStride:]
		playerTelemetry = slotIndex(slots[:count], i32(row, 0))
		if playerTelemetry < 0 || repeated[playerTelemetry] || !possibleRow(row) {
			return errGrid
		}
		used[playerTelemetry], positions[row[199]] = true, true
	}
	var lag float64
	allZero, differingDistances := count > 1, false
	var firstDistance optional[float64]
	n := 0
	for i := range count {
		row := b[scoringBase+i*scoringStride:]
		v := &f.vehicles[n]
		ti := playerTelemetry
		if i == player {
			f.player = n
			if !v.read(row) {
				return errGrid
			}
			f.vehicleFile = readVehicleFile(row[vehicleFileOffset:][:vehicleFileSize], previousFile)
		} else {
			ti = slotIndex(slots[:count], i32(row, 0))
			if ti < 0 || used[ti] || !possibleRow(row) || positions[row[199]] || !v.read(row) {
				f.discarded++
				continue
			}
			used[ti], positions[row[199]] = true, true
		}
		n++
		v.compound = readCompound(b[telemetryBase+ti*telemetryStride:][:telemetryStride])
		if v.grid.ok {
			f.grids = f.grids && !grids[v.grid.value]
			grids[v.grid.value] = true
		}
		// Algo negativa junto a meta vale (el núcleo la coloca); más, es boxes.
		v.distance = when(v.distance.value, v.distance.value >= 0 || f.length.ok && v.distance.value >= -0.01*f.length.value)
		if i == player {
			tele := b[telemetryBase+playerTelemetry*telemetryStride:]
			f.inputs = readInputs(tele)
			if model, ok := readText(tele[modelOffset:][:modelSize], previousModel, false); ok {
				f.model = model
			}
			p := readPose(tele, 160, 232)
			if p.ok {
				velocity := worldVelocity(tele, 184, 232)
				if v.pose.ok && velocity.ok {
					x, y := velocity.value[0], velocity.value[1]
					squared := x*x + y*y
					if squared >= 1 {
						candidate := ((p.value.XM-v.pose.value.XM)*x + (p.value.YM-v.pose.value.YM)*y) / squared
						if math.Abs(candidate) <= stallLimit.Seconds() {
							lag = candidate
						}
					}
				}
				v.pose = p
			}
			if f.inputs.clock.ok {
				v.lapCounts = when(row[506] == 2, row[506] <= 2)
				v.pitStopped = when(row[457] == 3, row[457] <= 4)
				v.garage = when(row[507] == 1, row[507] <= 1)
			}
			distance := f64(row, 104)
			if f.length.ok && math.Abs(distance) <= length && !v.inPit {
				toStart := -distance
				if distance > 0 {
					toStart = length - distance
				}
				f.toStart = when(toStart, true)
			}
		}
		allZero = allZero && v.progress == when(0.0, true)
		if v.distance.ok {
			differingDistances = differingDistances || (firstDistance.ok && firstDistance != v.distance)
			firstDistance = v.distance
		}
	}
	if n == 0 {
		return errGrid
	}
	f.count = n
	if f.discarded > 0 {
		for p := 1; p <= count && f.missing == 0; p++ {
			if !positions[p] {
				f.missing = uint32(p)
			}
		}
	}
	for i := range f.vehicles[:n] {
		v := &f.vehicles[i]
		if allZero && differingDistances {
			v.progress = optional[float64]{}
		}
		if lag != 0 && i != f.player && v.pose.ok && v.velocity.ok {
			v.pose.value.XM += v.velocity.value[0] * lag
			v.pose.value.YM += v.velocity.value[1] * lag
		}
	}
	return nil
}

func slotIndex(slots []int32, id int32) int {
	for i, slot := range slots {
		if slot == id {
			return i
		}
	}
	return -1
}

// possibleRow descarta los valores que LMU no puede tener.
func possibleRow(row []byte) bool {
	return row[199] != 0 && row[199] <= maxVehicles && row[196] <= 1 && row[198] <= 1 && row[102] <= 2
}

// ended dice si la sesión ha acabado: en carrera, para el líder; en las demás, para
// el piloto, que con el tiempo a cero aún tiene la vuelta que empezó.
func (f *frame) ended() bool {
	if !f.over() {
		return false
	}
	if f.kind == race || f.player < 0 {
		return true
	}
	v := &f.vehicles[f.player]
	return v.done() || v.inPit
}

func (v *vehicle) done() bool { return v.checkered || v.retired }

// over dice si LMU ha sacado la bandera a cuadros: su fase final o, si tarda en
// ponerla, un coche que ya la vio y el tiempo o las vueltas agotados.
func (f *frame) over() bool {
	if f.phase == phaseOver {
		return true
	}
	timeUp := f.clock.ok && f.end.ok && f.end.value > 0 && f.clock.value.Seconds() >= f.end.value
	for i := range f.vehicles[:f.count] {
		if v := &f.vehicles[i]; v.checkered && (timeUp || f.maxLaps.ok && v.laps >= f.maxLaps.value) {
			return true
		}
	}
	return false
}

// startPhase es la fase de la salida, que solo tienen las carreras. Con vueltas
// dadas, una fase anterior al verde es la vuelta tras una bandera roja.
func (f *frame) startPhase() optional[domain.StartPhase] {
	switch {
	case f.kind != race:
	case f.phase == domain.PhaseGreen || f.phase == domain.PhaseFullCourseYellow:
		return when(domain.StartPhaseRacing, true)
	case f.lapped():
	case f.phase == 1 || f.phase == 2:
		return when(domain.StartPhaseGrid, true)
	case f.phase == 3:
		return when(domain.StartPhaseFormation, true)
	case f.phase == 4:
		return when(domain.StartPhaseCountdown, true)
	}
	return optional[domain.StartPhase]{}
}

// lapped dice si algún coche tiene vueltas cerradas.
func (f *frame) lapped() bool {
	for i := range f.vehicles[:f.count] {
		if f.vehicles[i].laps > 0 {
			return true
		}
	}
	return false
}

func (v *vehicle) read(b []byte) bool {
	driver, driverOK := readText(b[4:36], v.driver, true)
	name, nameOK := readText(b[36:100], v.name, false)
	class, classOK := readText(b[200:232], v.class, false)
	laps, stops, penalties := i16(b, 100), i16(b, 192), i16(b, 194)
	next, leader := i32(b, 240), i32(b, 252)
	distance, timeNext, timeLeader, best, last, estimate := f64(b, 104), f64(b, 232), f64(b, 244), f64(b, 144), f64(b, 168), f64(b, 472)
	if !driverOK || !nameOK || !classOK || laps < 0 || stops < 0 || penalties < 0 || next < 0 || leader < 0 ||
		!finite(distance) || !finite(timeNext) || !finite(timeLeader) || !finite(best) || !finite(last) || !finite(estimate) {
		return false
	}
	progress := f64(b, 464)
	*v = vehicle{
		slot: i32(b, 0), driver: driver, name: name, class: class,
		position: uint32(b[199]), laps: uint32(laps), penalties: uint32(penalties),
		lapsNext: uint32(next), lapsLeader: uint32(leader), inPit: b[198] == 1,
		distance: when(distance, true), progress: when(progress, finite(progress)), sector: (b[102] + 2) % 3,
		best: positive(best), last: positive(last), estimate: positive(estimate), lapStart: positive(f64(b, 256)),
		timeNext: when(timeNext, timeNext >= 0), timeLeader: when(timeLeader, timeLeader >= 0),
		pose: readPose(b, 264, 336), velocity: worldVelocity(b, 288, 336),
		pitStopped: when(b[457] == 3, b[457] >= 1 && b[457] <= 4),
		garage:     when(true, b[507] == 1),
		checkered:  b[103] == 1, retired: b[103] == 2 || b[103] == 3,
	}
	if grid := i32(b, 460); grid >= 1 && grid <= maxVehicles {
		v.grid = when(uint32(grid), true)
	}
	s1, s12 := f64(b, 152), f64(b, 160)
	if finite(s1) && finite(s12) && s1 > 0 && s12 > s1 && last > s12 {
		v.lastSectors = [3]optional[float64]{when(s1, true), when(s12-s1, true), when(last-s12, true)}
	}
	s1 = f64(b, 128)
	bestLapS12 := float64(math.Float32frombits(binary.LittleEndian.Uint32(b[532:])))
	// El mejor S2 de la fuente es acumulado (S1+S2) y de otra vuelta que el
	// mejor S1: la resta no la ha hecho nadie. El de su mejor vuelta, sí.
	bestLapS1 := float64(math.Float32frombits(binary.LittleEndian.Uint32(b[528:])))
	v.bestSectors = [3]optional[float64]{positive(s1), when(bestLapS12-bestLapS1, positive(bestLapS1).ok && finite(bestLapS12) && bestLapS12 > bestLapS1), when(best-bestLapS12, positive(bestLapS12).ok && best > bestLapS12)}
	s1, s12 = f64(b, 176), f64(b, 184)
	v.currentSectors = [2]optional[float64]{positive(s1), when(s12-s1, positive(s1).ok && finite(s12) && s12 > s1)}
	return true
}

func readInputs(b []byte) inputs {
	clock := duration(f64(b, 12))
	clock.ok = clock.ok && clock.value != 0
	gear, rpm := i32(b, 352), f64(b, 356)
	level, capacity, delta := f64(b, 524), f64(b, 608), f64(b, 696)
	fuelOK := finite(level) && finite(capacity) && capacity > 0 && level >= 0 && level <= capacity
	velocity := readVector(b, 184)
	x, y, z := velocity.value[0], velocity.value[1], velocity.value[2]
	speed := math.Sqrt(x*x + y*y + z*z)
	steering := f64(b, 404)
	in := inputs{
		clock: clock, gear: when(int8(gear), gear >= -1 && gear <= 15), rpm: when(rpm, finite(rpm) && rpm >= 0),
		speed: when(speed, velocity.ok && finite(speed)), throttle: ratio(f64(b, 420)), brake: ratio(f64(b, 428)),
		clutch: ratio(f64(b, 444)), steering: when(steering, steering >= -1 && steering <= 1),
		fuel: when(level, fuelOK), capacity: when(capacity, fuelOK), delta: when(delta, math.Abs(delta) < 10000),
		limiter: when(b[604] == 1, clock.ok && b[656] == 1 && b[604] <= 1),
	}
	in.zones, in.detached = readZones(b, clock.ok)
	in.body = bodyIntegrity(in.zones)
	var wheels [4]bool
	wheelsOK := clock.ok
	for i := range wheels {
		flag := b[wheelDetachedOffset+i*wheelStride]
		wheels[i], wheelsOK = flag == 1, wheelsOK && flag <= 1
	}
	in.wheelsDetached = when(wheels, wheelsOK)
	for i := range in.tyres {
		value := ratio(f64(b, 1000+i*260))
		in.tyres[i] = when(value.value, value.ok && (value.value > 0 || clock.ok))
	}
	return in
}

// readZones lee los golpes de las ocho zonas, de 0 (intacta) a 2 (la peor), y si
// se ha soltado una pieza. En LMU solo se suelta el alerón trasero: entonces la
// zona de detrás cuenta como lo peor.
func readZones(b []byte, live bool) (optional[[8]uint8], optional[bool]) {
	zones := [8]uint8(b[dentsOffset : dentsOffset+8])
	detached := b[detachedOffset]
	for _, severity := range zones {
		if severity > 2 {
			return optional[[8]uint8]{}, when(detached == 1, live && detached <= 1)
		}
	}
	if detached > 1 {
		return optional[[8]uint8]{}, optional[bool]{}
	}
	if detached == 1 {
		zones[rearZone] = 2
	}
	return when(zones, live), when(detached == 1, live)
}

// bodyIntegrity resume las zonas en una integridad 0-1. No es un porcentaje de
// LMU: es la parte de los golpes posibles que no se ha llevado, o sea la media de
// lo que se dibuja.
func bodyIntegrity(zones optional[[8]uint8]) optional[float64] {
	dents := 0
	for _, severity := range zones.value {
		dents += int(severity)
	}
	return when(1-float64(dents)/16, zones.ok)
}

// readVehicleFile es mVehFilename sin «.veh», solo si el nombre es sencillo:
// luego se usa para buscar un fichero. Cortado, con rutas o con otros
// caracteres, hueco.
func readVehicleFile(raw []byte, previous string) string {
	end := bytes.IndexByte(raw, 0)
	if end < 5 || !bytes.EqualFold(raw[end-4:end], []byte(".veh")) {
		return ""
	}
	name := raw[:end-4]
	if name[0] == ' ' || name[len(name)-1] == ' ' {
		return ""
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == ' ') {
			return ""
		}
	}
	if string(name) == previous {
		return previous
	}
	return string(name)
}

// readCompound lee el compuesto delantero. LMU deja montar uno en cada esquina: si
// el trasero o alguna rueda es otro, o el nombre no se conoce, hueco.
func readCompound(tele []byte) optional[domain.TyreCompound] {
	raw := tele[compoundOffset:][:compoundName]
	if raw[0] == 0 || !bytes.HasPrefix(raw, tele[rearOffset:][:rearName]) {
		return optional[domain.TyreCompound]{}
	}
	for wheel := 1; wheel < 4; wheel++ {
		if tele[wheelCompoundOffset+wheel*wheelStride] != tele[wheelCompoundOffset] {
			return optional[domain.TyreCompound]{}
		}
	}
	var name [compoundName]byte
	n := copy(name[:], raw)
	if end := bytes.IndexByte(raw, 0); end >= 0 {
		n = end
	}
	for i, c := range name[:n] {
		if c >= 'A' && c <= 'Z' {
			name[i] = c + 'a' - 'A'
		}
	}
	for _, known := range [...]struct {
		word     string
		compound domain.TyreCompound
	}{{"soft", domain.TyreCompoundSoft}, {"medium", domain.TyreCompoundMedium}, {"hard", domain.TyreCompoundHard}, {"wet", domain.TyreCompoundWet}, {"rain", domain.TyreCompoundWet}} {
		if bytes.Contains(name[:n], []byte(known.word)) {
			return when(known.compound, true)
		}
	}
	return optional[domain.TyreCompound]{}
}

func readWeather(b []byte) domain.Weather {
	air, track := f64(b, 1860), f64(b, 1868)
	airOK, trackOK := air >= -30 && air <= 60, track >= -20 && track <= 80
	present := airOK && air != 0 || trackOK && track != 0
	wind := readVector(b, 1876)
	x, y, z := wind.value[0], wind.value[1], wind.value[2]
	speed := crt.Hypot(crt.Hypot(x, y), z)
	wet := ratio(f64(b, 1964))
	return domain.Weather{
		AirTemperatureK:   domain.FromSource(air+273.15, present && airOK, false),
		TrackTemperatureK: domain.FromSource(track+273.15, present && trackOK, false),
		WindSpeedMps:      domain.FromSource(speed, wind.ok && finite(speed) && speed > 0, false),
		Rain:              quality(ratio(f64(b, 1852)), false),
		TrackWetness:      domain.FromSource(wet.value, wet.ok && wet.value > 0, false),
	}
}

func readVector(b []byte, at int) optional[[3]float64] {
	x, y, z := f64(b, at), f64(b, at+8), f64(b, at+16)
	return when([3]float64{x, y, z}, finite(x) && finite(y) && finite(z))
}

func dot(a, b [3]float64) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }

func orientation(b []byte, at int) optional[[3][3]float64] {
	const tolerance = 1e-3
	var rows [3][3]float64
	for i := range rows {
		row := readVector(b, at+i*24)
		if !row.ok || !(math.Abs(dot(row.value, row.value)-1) <= tolerance) {
			return optional[[3][3]float64]{}
		}
		for _, other := range rows[:i] {
			if !(math.Abs(dot(other, row.value)) <= tolerance) {
				return optional[[3][3]float64]{}
			}
		}
		rows[i] = row.value
	}
	a, c, d := rows[0], rows[1], rows[2]
	det := a[0]*(c[1]*d[2]-c[2]*d[1]) - a[1]*(c[0]*d[2]-c[2]*d[0]) + a[2]*(c[0]*d[1]-c[1]*d[0])
	return when(rows, math.Abs(det-1) <= tolerance)
}

func readPose(b []byte, at, orient int) optional[domain.Pose] {
	v, o := readVector(b, at), orientation(b, orient)
	return when(domain.Pose{XM: v.value[0], YM: v.value[2], YawRad: crt.Atan2(-o.value[2][2], -o.value[0][2])}, v.ok && o.ok)
}

func worldVelocity(b []byte, at, orient int) optional[[2]float64] {
	v, o := readVector(b, at), orientation(b, orient)
	return when([2]float64{dot(o.value[0], v.value), dot(o.value[2], v.value)}, v.ok && o.ok)
}

func readText(raw []byte, previous string, lossy bool) (string, bool) {
	end := bytes.IndexByte(raw, 0)
	if end < 0 {
		return "", false
	}
	raw = raw[:end]
	if string(raw) == previous {
		return previous, true
	}
	if !lossy && !utf8.Valid(raw) {
		return "", false
	}
	var cleaned strings.Builder
	for len(raw) > 0 {
		r, n := utf8.DecodeRune(raw)
		if !lossy && r < 32 {
			return "", false
		}
		// Rust groups an invalid sequence's valid prefix into one replacement.
		if r == utf8.RuneError && n == 1 && raw[0] >= 0xc2 && raw[0] <= 0xf4 {
			width := 2
			if raw[0] >= 0xf0 {
				width = 4
			} else if raw[0] >= 0xe0 {
				width = 3
			}
			for n < min(width, len(raw)) && raw[n] >= 0x80 && raw[n] <= 0xbf {
				if n == 1 && (raw[0] == 0xe0 && raw[n] < 0xa0 || raw[0] == 0xed && raw[n] >= 0xa0 || raw[0] == 0xf0 && raw[n] < 0x90 || raw[0] == 0xf4 && raw[n] >= 0x90) {
					break
				}
				n++
			}
		}
		raw = raw[n:]
		switch {
		case r < 32 || r >= 0x7f && r <= 0x9f || r == 0x2028 || r == 0x2029:
			cleaned.WriteByte(' ')
		case domain.IsInvisible(r):
		default:
			cleaned.WriteRune(r)
		}
	}
	return strings.TrimSpace(cleaned.String()), true
}

func duration(seconds float64) optional[time.Duration] {
	integral, fraction := math.Modf(seconds)
	ns := integral*1e9 + math.RoundToEven(fraction*1e9)
	return when(time.Duration(ns), seconds >= 0 && ns < 1<<63)
}

func finite(v float64) bool                { return !math.IsNaN(v) && !math.IsInf(v, 0) }
func positive(v float64) optional[float64] { return when(v, finite(v) && v > 0) }
func ratio(v float64) optional[float64]    { return when(v, v >= 0 && v <= 1) }
func i16(b []byte, at int) int16           { return int16(binary.LittleEndian.Uint16(b[at:])) }
func i32(b []byte, at int) int32           { return int32(binary.LittleEndian.Uint32(b[at:])) }
func f64(b []byte, at int) float64         { return math.Float64frombits(binary.LittleEndian.Uint64(b[at:])) }
func quality[T comparable](v optional[T], stale bool) domain.Quality[T] {
	return domain.FromSource(v.value, v.ok, stale)
}
