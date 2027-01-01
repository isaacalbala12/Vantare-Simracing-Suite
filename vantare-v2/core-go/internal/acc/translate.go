package acc

// Fusión por señal. Los relojes de physics, graphics y cada coche UDP son
// independientes: un datagrama nunca refresca una página vieja.

import (
	"bytes"
	"cmp"
	"math"
	"slices"
	"strconv"
	"time"

	"vantare/core/internal/domain"
)

const (
	pagePhysics = iota
	pageGraphics
	pageStatic
)

var pageSizes = [3]int{800, 1588, 820}

const (
	shmTTL = domain.StallLimit
	udpTTL = time.Second
	// identityBudget: una carrera no pasa de 104 coches; los nombres vienen de
	// fuera y sin tope el mapa crecería toda la vida del proceso.
	identityBudget = 512
)

type page struct {
	bytes []byte
	at    time.Duration
	ok    bool
}

type rival struct {
	update   carUpdate
	at       time.Duration
	velocity velocity
	// No aceptar vueltas ni tiempos entre el 93 % y el 7 % (CrewChief).
	stable    stableLaps
	hasStable bool
}

type stableLaps struct {
	laps       uint16
	best, last lap
}

type playerLaps struct {
	laps       uint32
	best, last optional
}

type track struct {
	id     int32
	name   string
	meters float64
}

type shmSignature struct {
	track, car  string
	index, kind int32
}

type udpSignature struct {
	event, index uint16
	kind         uint8
}

type rank struct {
	id            domain.CarID
	class         domain.ClassID
	hasClass      bool
	position      uint32
	classPosition uint32
	hasClassRank  bool
}

type translator struct {
	kind           domain.SourceKind
	pages          [3]page
	physicsZero    bool
	player         *playerLaps
	playerVelocity velocity
	cars           map[uint16]*rival
	entries        map[uint16]entry
	list           []uint16
	hasList        bool
	drivers        map[string]domain.DriverID
	session        *sessionUpdate
	sessionAt      time.Duration
	track          *track
	shmSeen        *shmSignature
	udpSeen        *udpSignature
	epoch          domain.SessionID
	floor          time.Duration
	connection     *int32
	// Las respuestas tardías de conexiones ya admitidas siguen valiendo.
	registered     []int32
	positions      []rank
	positionsAt    time.Duration
	requestEntries bool
	requestTrack   bool
}

func newTranslator(kind domain.SourceKind) *translator {
	return &translator{kind: kind, epoch: 1, cars: map[uint16]*rival{}, entries: map[uint16]entry{},
		drivers: map[string]domain.DriverID{}}
}

func (t *translator) resetSession(at time.Duration) {
	t.epoch++
	t.floor = at
	clear(t.cars)
	t.positions = t.positions[:0]
	clear(t.entries)
	t.list, t.hasList = nil, false
	t.player, t.playerVelocity = nil, velocity{}
	t.session, t.track, t.shmSeen, t.udpSeen = nil, nil, nil, nil
	t.requestEntries, t.requestTrack = true, true
	clear(t.drivers)
}

// shm admite una página y la copia. false = nada nuevo.
func (t *translator) shm(kind int, b []byte, at time.Duration) (bool, error) {
	if kind < 0 || kind >= len(pageSizes) || len(b) != pageSizes[kind] {
		return false, invalid("página ACC de tipo o tamaño desconocido")
	}
	old := &t.pages[kind]
	if kind == pageStatic {
		if wide(b, 0, 30) != "1.9" || wide(b, 30, 30) == "" {
			return false, invalid("layout ACC sin smVersion 1.9 inicializada")
		}
		if old.ok && bytes.Equal(old.bytes, b) {
			return false, nil
		}
	} else if old.ok && bytes.Equal(old.bytes[:4], b[:4]) {
		return false, nil // un packetId repetido no rejuvenece la fuente
	}
	if kind == pagePhysics {
		t.physicsZero = !slices.ContainsFunc(b[4:], func(c byte) bool { return c != 0 })
		if t.physicsZero {
			t.clearVelocities()
			return true, nil // pausa: conservar el último valor, obsoleto
		}
	}
	old.bytes, old.at, old.ok = append(old.bytes[:0], b...), at, true
	if g, s := &t.pages[pageGraphics], &t.pages[pageStatic]; g.ok && s.ok {
		signature := shmSignature{wide(s.bytes, 134, 66), wide(s.bytes, 68, 66), i32(g.bytes, 1320), i32(g.bytes, 8)}
		if t.shmSeen != nil && *t.shmSeen != signature {
			t.resetSession(at)
		}
		t.shmSeen = &signature
	}
	if kind == pageGraphics {
		g := old.bytes
		if t.player == nil || outsideLapLine(f32(g, 248)) {
			t.player = nil
			if laps := i32(g, 132); laps >= 0 {
				t.player = &playerLaps{uint32(laps), lapTime(i32(g, 148)), lapTime(i32(g, 144))}
			}
		}
		t.updatePlayerVelocity(at)
	}
	return true, nil
}

func (t *translator) clearVelocities() {
	t.playerVelocity = velocity{}
	for _, car := range t.cars {
		car.velocity = velocity{}
	}
}

func (t *translator) updatePlayerVelocity(at time.Duration) {
	g := t.pages[pageGraphics]
	if !g.ok {
		return
	}
	b := g.bytes
	if status := i32(b, 4); status != 1 && status != 2 || t.physicsZero {
		t.clearVelocities()
		return
	}
	var s *sample
	pit, ok1 := boolean(i32(b, 160))
	lane, ok2 := boolean(i32(b, 1236))
	id, current, clock := i32(b, 1216), i32(b, 132), i32(b, 140)
	if ok1 && ok2 && !pit && !lane && id >= 0 && current >= 0 && clock != math.MaxInt32 {
		if position, ok := graphicsPosition(b, domain.CarID(id)); ok {
			s = &sample{position: position, clock: float64(clock) / 1000,
				identity: [2]uint32{uint32(current), uint32(id)}, at: at}
		}
	}
	t.playerVelocity.update(s)
}

// udp admite un datagrama. false = nada nuevo.
func (t *translator) udp(b []byte, at time.Duration) (bool, error) {
	message, err := parse(b)
	if err != nil {
		return false, err
	}
	switch m := message.(type) {
	case registration:
		return false, t.register(m.id, m.success)
	case sessionUpdate:
		signature := udpSignature{m.event, m.index, m.kind}
		rewind := t.session != nil && isFinite(m.elapsed) && m.elapsed < t.session.elapsed
		if rewind || t.udpSeen != nil && *t.udpSeen != signature {
			t.resetSession(at)
		}
		t.udpSeen, t.session, t.sessionAt = &signature, &m, at
	case carUpdate:
		e, ok := t.entries[m.index]
		if !ok || len(e.drivers) != int(m.driverCount) || int(m.driver) >= len(e.drivers) {
			t.requestEntries = true
		}
		old := t.cars[m.index]
		if old == nil && len(t.cars) >= maxCars {
			return false, invalid("demasiados carIndex ACC")
		}
		if t.hasList && !slices.Contains(t.list, m.index) {
			return false, nil
		}
		next := &rival{update: m, at: at, velocity: t.rivalVelocity(&m, at)}
		if outsideLapLine(m.spline) || old == nil {
			next.stable, next.hasStable = stableLaps{m.laps, m.best, m.last}, true
		} else {
			next.stable, next.hasStable = old.stable, old.hasStable
		}
		t.cars[m.index] = next
	case entryList:
		if !slices.Contains(t.registered, m.connection) {
			return false, invalid("lista de otra conexión")
		}
		for index := range t.cars {
			if !slices.Contains(m.indices, index) {
				delete(t.cars, index)
			}
		}
		for index := range t.entries {
			if !slices.Contains(m.indices, index) {
				delete(t.entries, index)
			}
		}
		t.list, t.hasList = m.indices, true
	case entry:
		if !t.hasList || !slices.Contains(t.list, m.index) {
			t.requestEntries = true
			return false, nil
		}
		t.updateEntry(m)
	case trackData:
		if !slices.Contains(t.registered, m.connection) {
			return false, invalid("pista de otra conexión")
		}
		if t.track != nil && t.track.id != m.id {
			t.resetSession(at)
		}
		t.track = &track{m.id, m.name, float64(m.meters)}
		t.requestTrack = false
	case raceEvent:
		return false, nil
	}
	return true, nil
}

func (t *translator) updateEntry(m entry) {
	if old, ok := t.entries[m.index]; ok && !old.equal(m) {
		if car := t.cars[m.index]; car != nil {
			car.velocity = velocity{}
		}
		if g := t.pages[pageGraphics]; g.ok && i32(g.bytes, 1216) == int32(m.index) {
			t.playerVelocity = velocity{}
		}
	}
	t.entries[m.index] = m
}

func (t *translator) rivalVelocity(m *carUpdate, at time.Duration) velocity {
	var v velocity
	if old := t.cars[m.index]; old != nil && old.update.driverCount == m.driverCount {
		v = old.velocity
	}
	g := t.pages[pageGraphics]
	paused := t.physicsZero || g.ok && i32(g.bytes, 4) != 1 && i32(g.bytes, 4) != 2
	var s *sample
	if clock := m.currentTimes.time; !paused && m.location == 1 && clock.ok {
		s = &sample{position: [2]float64{m.x, m.y}, clock: clock.v,
			identity: [2]uint32{uint32(m.laps), uint32(m.driver)}, at: at}
	}
	v.update(s)
	return v
}

func (t *translator) register(id int32, success bool) error {
	if t.connection == nil || *t.connection != id || !success {
		t.clearVelocities()
	}
	t.connection = nil
	if success {
		t.connection = &id
		if !slices.Contains(t.registered, id) {
			if len(t.registered) == 8 {
				t.registered = slices.Delete(t.registered, 0, 1)
			}
			t.registered = append(t.registered, id)
		}
	}
	t.requestEntries, t.requestTrack = success, success
	if !success {
		return invalid("registro UDP ACC rechazado")
	}
	return nil
}

// page devuelve la página, o nil, y si está caducada.
func (t *translator) page(index int, now time.Duration) ([]byte, bool) {
	p := &t.pages[index]
	if !p.ok {
		return nil, true
	}
	return p.bytes, p.at < t.floor || max(now-p.at, 0) >= shmTTL
}

// needsRefresh: sin dato nuevo, solo cruzar una caducidad puede cambiar la foto.
func (t *translator) needsRefresh(previous, now time.Duration) bool {
	if now < previous {
		return true
	}
	expired := func(at, ttl time.Duration) bool {
		return (max(now-at, 0) >= ttl) != (max(previous-at, 0) >= ttl)
	}
	for _, p := range t.pages[:pageStatic] {
		if p.ok && p.at >= t.floor && expired(p.at, shmTTL) {
			return true
		}
	}
	if t.session != nil && expired(t.sessionAt, udpTTL) ||
		t.playerVelocity.quality(previous).Level != t.playerVelocity.quality(now).Level {
		return true
	}
	for _, car := range t.cars {
		if expired(car.at, udpTTL) || car.velocity.quality(previous).Level != car.velocity.quality(now).Level {
			return true
		}
	}
	return false
}

// observe monta la foto; false sin página static.
func (t *translator) observe(now time.Duration) (domain.Observation, bool) {
	static := t.pages[pageStatic]
	if !static.ok {
		return domain.Observation{}, false
	}
	s := static.bytes
	g, gs := t.page(pageGraphics, now)
	active := g != nil && i32(g, 4) >= 1 && i32(g, 4) <= 3
	paused := g != nil && i32(g, 4) == 3
	var playerID domain.CarID
	hasPlayer := active && i32(g, 1216) >= 0
	var player *domain.Player
	if hasPlayer {
		playerID = domain.CarID(i32(g, 1216))
		player = t.observedPlayer(playerID, g, gs || paused, now)
	}
	state := domain.State{Session: t.observedSession(s, g, gs, now), Player: player, Cars: []domain.Car{}}
	if active {
		state.Flags = flags(g, playerID, hasPlayer, gs || paused)
	}
	if active || g == nil && t.session != nil {
		state.Cars = t.observedCars(now)
	}
	if hasPlayer {
		isPlayer := func(c domain.Car) bool { return c.ID == playerID }
		if !slices.ContainsFunc(state.Cars, isPlayer) {
			name := domain.SanitizeDisplay(wide(s, 200, 66) + " " + wide(s, 266, 66))
			state.Cars = append(state.Cars, domain.Car{ID: playerID, Driver: t.driver(name)})
		}
		car := &state.Cars[slices.IndexFunc(state.Cars, isPlayer)]
		physics, ps := t.page(pagePhysics, now)
		if playerCar(car, g, gs || paused, physics, ps || t.physicsZero, t.track) {
			// La velocidad debe ser la de la pose elegida.
			car.VelocityMps = t.playerVelocity.quality(now)
		} else if car.Pose.Level != domain.QualityReliable || paused {
			car.VelocityMps = domain.Quality[[2]float64]{}
		}
		if l := t.player; l != nil {
			car.Laps = prefer(domain.FromSource(l.laps, true, gs || paused), car.Laps)
			car.BestLapS = prefer(fromSource(l.best, gs || paused), car.BestLapS)
			car.LastLapS = prefer(fromSource(l.last, gs || paused), car.LastLapS)
		}
	}
	t.coherentPositions(state.Cars, now)
	if !gs && i32(g, 4) == 1 {
		state.DrivingSituation = domain.DrivingSituationReplay
	}
	state.SourceState = t.sourceState(g, gs, now)
	state.Capabilities = capabilities(&state)
	return domain.Observation{
		Origin: domain.Origin{Source: domain.Source{Simulator: "acc", Kind: t.kind}, ReceivedAt: now},
		State:  state,
	}, true
}

func (t *translator) sourceState(g []byte, stale bool, now time.Duration) domain.SourceState {
	var status int32
	if g != nil {
		status = i32(g, 4)
	}
	running := g != nil && status >= 1 && status <= 3
	switch {
	case !running && (g != nil || t.session == nil):
		return domain.SourceStateWaiting
	case !stale && g != nil && status == 3:
		return domain.SourceStatePaused
	}
	if !stale || t.session != nil && max(now-t.sessionAt, 0) < udpTTL {
		return domain.SourceStateLive
	}
	for _, car := range t.cars {
		if max(now-car.at, 0) < udpTTL {
			return domain.SourceStateLive
		}
	}
	return domain.SourceStateStale
}

func (t *translator) observedCars(now time.Duration) []domain.Car {
	indices := make([]uint16, 0, len(t.cars))
	for index := range t.cars {
		indices = append(indices, index)
	}
	slices.Sort(indices)
	cars := make([]domain.Car, len(indices), len(indices)+1)
	for i, index := range indices {
		cars[i] = t.observedCar(index, now)
	}
	return cars
}

// driver asigna el id por nombre: estable en relevos y sin colisiones.
func (t *translator) driver(name string) domain.Driver {
	if len(t.drivers) >= identityBudget {
		clear(t.drivers)
	}
	id, ok := t.drivers[name]
	if !ok {
		id = domain.DriverID(len(t.drivers) + 1)
		t.drivers[name] = id
	}
	return domain.Driver{ID: id, Name: name}
}

// coherentPositions: los datagramas por coche y graphics no forman una tabla
// atómica. A medio adelantamiento se conserva el último orden completo, y solo el
// puesto contradictorio se marca estimado.
func (t *translator) coherentPositions(cars []domain.Car, now time.Duration) {
	ordered := make([]*domain.Car, len(cars))
	for i := range cars {
		ordered[i] = &cars[i]
	}
	// Sin posición va primero.
	slices.SortStableFunc(ordered, func(a, b *domain.Car) int {
		x, ok1 := a.Position.Current()
		y, ok2 := b.Position.Current()
		if ok1 && ok2 {
			return cmp.Compare(x, y)
		}
		return cmp.Compare(btoi(ok1), btoi(ok2))
	})
	positions := map[uint32]bool{}
	classes := map[domain.ClassID]uint32{}
	coherent, complete := true, true
	for _, car := range ordered {
		position, ok := car.Position.Current()
		if !ok {
			complete = false
			continue
		}
		if positions[position] {
			coherent = false
			break
		}
		positions[position] = true
		if r, ok := car.ClassPosition.Current(); ok && car.Class != nil {
			previous, seen := classes[car.Class.ID]
			classes[car.Class.ID] = r
			if seen && previous >= r {
				coherent = false
				break
			}
		}
	}
	if coherent {
		if !complete {
			return
		}
		t.positions = t.positions[:0]
		for i := range cars {
			car := &cars[i]
			r := rank{id: car.ID, position: car.Position.Value}
			if car.Class != nil {
				r.class, r.hasClass = car.Class.ID, true
			}
			r.classPosition, r.hasClassRank = car.ClassPosition.Current()
			t.positions = append(t.positions, r)
		}
		// Observar otra señal no rejuvenece los puestos UDP recordados.
		t.positionsAt = now
		first := true
		for _, car := range t.cars {
			if first || car.at < t.positionsAt {
				t.positionsAt, first = car.at, false
			}
		}
		return
	}
	// No heredar de otra parrilla, sesión o fuente caducada.
	previousOf := func(id domain.CarID) *rank {
		if i := slices.IndexFunc(t.positions, func(r rank) bool { return r.id == id }); i >= 0 {
			return &t.positions[i]
		}
		return nil
	}
	sameGrid := len(t.positions) == len(cars) && max(now-t.positionsAt, 0) < udpTTL
	for i := 0; sameGrid && i < len(cars); i++ {
		r := previousOf(cars[i].ID)
		sameGrid = r != nil && r.hasClass == (cars[i].Class != nil) && (!r.hasClass || r.class == cars[i].Class.ID)
	}
	for i := range cars {
		car := &cars[i]
		var previous *rank
		if sameGrid {
			previous = previousOf(car.ID)
		}
		if position, ok := car.Position.Current(); ok && (previous == nil || previous.position != position) {
			car.Position = domain.Quality[uint32]{}
			if previous != nil {
				car.Position = domain.Estimated(previous.position)
			}
		}
		if r, ok := car.ClassPosition.Current(); ok && (previous == nil || !previous.hasClassRank || previous.classPosition != r) {
			car.ClassPosition = domain.Quality[uint32]{}
			if previous != nil && previous.hasClassRank {
				car.ClassPosition = domain.Estimated(previous.classPosition)
			}
		}
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (t *translator) observedCar(index uint16, now time.Duration) domain.Car {
	rival := t.cars[index]
	update := &rival.update
	e, known := t.entries[index]
	stale := max(now-rival.at, 0) >= udpTTL
	car := domain.Car{ID: domain.CarID(index)}
	name := ""
	if known {
		if int(update.driver) < len(e.drivers) {
			name = e.drivers[update.driver]
		}
		if e.number >= 0 {
			car.Number = strconv.Itoa(int(e.number))
		}
		car.Class = &domain.Class{ID: domain.ClassID(e.cup), Name: cupName(e.cup)}
		car.Vehicle = carModels[e.model]
	}
	car.Position = domain.FromSource(uint32(update.position), update.position > 0, stale)
	car.ClassPosition = domain.FromSource(uint32(update.cupPosition), update.cupPosition > 0, stale)
	if rival.hasStable {
		car.Laps = domain.FromSource(uint32(rival.stable.laps), true, stale)
		car.BestLapS = fromSource(rival.stable.best.time, stale)
		car.LastLapS = fromSource(rival.stable.last.time, stale)
		car.LastSectorsS = make([]domain.Quality[float64], len(rival.stable.last.splits))
		for i, split := range rival.stable.last.splits {
			car.LastSectorsS[i] = fromSource(split, stale)
		}
	}
	for i, split := range update.currentTimes.splits {
		if !split.ok {
			car.CurrentSector = domain.FromEstimate(uint8(i), true, stale)
			break
		}
	}
	car.InPits = domain.FromSource(update.location >= 2, update.location >= 1 && update.location <= 4, stale)
	p, ok := pose(update.x, update.y, update.yaw)
	// Los datagramas llegan más despacio que la pose del jugador, que sale de
	// graphics: el rival se lleva a ese instante.
	if g := t.pages[pageGraphics]; g.ok {
		p = rival.velocity.advance(p, rival.at, g.at)
	}
	car.Pose = domain.FromSource(p, ok, stale)
	car.VelocityMps = rival.velocity.quality(now)
	if t.track != nil {
		d, ok := distance(update.spline, t.track.meters)
		car.LapDistanceM = domain.FromEstimate(d, ok, stale)
	}
	car.LapElapsedS = fromSource(update.currentTimes.time, stale)
	car.Driver = t.driver(name)
	return car
}

func (t *translator) observedPlayer(id domain.CarID, g []byte, gs bool, now time.Duration) *domain.Player {
	// tyreWear y suspensionDamage no se usan en ACC, y carDamage no tiene escala:
	// neumáticos y daños quedan sin dato.
	player := &domain.Player{Car: id}
	if p, stale := t.page(pagePhysics, now); p != nil {
		stale = stale || gs || t.physicsZero
		limiter, ok := boolean(i32(p, 248))
		player.PitLimiterActive = domain.FromSource(limiter, ok, stale)
		value := func(v float64, ok bool) domain.Quality[float64] { return domain.FromSource(v, ok, stale) }
		gear := int64(i32(p, 16)) - 1
		player.Telemetry = domain.Telemetry{
			Throttle: value(fraction(f32(p, 4))),
			Brake:    value(fraction(f32(p, 8))),
			Clutch:   value(fraction(f32(p, 364))),
			// steerAngle va de -1 a 1, no en radianes.
			Steering:        value(steering(f32(p, 24))),
			Gear:            domain.FromSource(int8(gear), gear >= -1 && gear <= 8, stale),
			SpeedMps:        value(nonNegative(f32(p, 28) / 3.6)),
			EngineSpeedRadS: value(nonNegative(float64(i32(p, 20)) * (2 * math.Pi) / 60)),
		}
		// Litros. El manual de Kunos dice kg en physics.fuel y litros en fuelXLap,
		// pero ACC da fuelEstimatedLaps = fuel / fuelXLap: es la misma unidad, y
		// maxFuel = 120 en el BMW M4 GT3 es su depósito en litros. Un cero puede
		// ser falta de dato: no se publica como depósito vacío.
		player.Fuel.LevelL = value(positive(f32(p, 12)))
		player.Fuel.CapacityL = value(positive(f32(t.pages[pageStatic].bytes, 416)))
	}
	perLap, ok1 := positive(f32(g, 1284))
	left, ok2 := positive(f32(g, 1412))
	player.Fuel.PerLapL = domain.FromSource(perLap, ok1, gs)
	player.Fuel.LapsLeft = domain.FromEstimate(left, ok2, gs)
	delta := i32(g, 1360)
	sign := -1.0
	if i32(g, 1400) == 1 {
		sign = 1
	}
	signed := float64(delta) / 1000 * sign
	player.DeltaBestS = domain.FromSource(signed, delta != math.MaxInt32 && math.Abs(signed) < 10_000, gs)
	return player
}

func (t *translator) observedSession(s, g []byte, gs bool, now time.Duration) domain.Session {
	name := wide(s, 134, 66)
	if g != nil && i32(g, 4) == 0 {
		return domain.Session{ID: t.epoch, TrackName: domain.Reliable(name)}
	}
	udp := t.session
	us := udp == nil || max(now-t.sessionAt, 0) >= udpTTL
	session := domain.Session{ID: t.epoch}
	if g != nil {
		session.Kind = domain.FromSource(shmKind(i32(g, 8)), true, gs)
	}
	if _, ok := session.Kind.Current(); !ok && udp != nil {
		session.Kind = domain.FromSource(udpKind(udp.kind), true, us)
	}
	if udp != nil {
		state, ok := phase(udp.phase)
		session.State = domain.FromSource(state, ok, us)
		elapsed, ok := nonNegative(udp.elapsed)
		session.ElapsedS = domain.FromSource(elapsed, ok, us)
		// El SDK llama SessionEndTime al tiempo restante.
		end, ok := nonNegative(udp.end)
		session.RemainingS = domain.FromSource(end, ok, us)
	}
	if g != nil {
		status := i32(g, 4)
		var inferred domain.SessionState
		known := true
		switch {
		case i32(g, 1528) == 1 || status == 3:
			inferred = domain.SessionStateInterrupted
		case i32(g, 1524) == 1:
			inferred = domain.SessionStateFinished
		case status == 1 || status == 2:
			inferred = domain.SessionStateRunning
		default:
			known = false
		}
		if _, current := session.State.Current(); known && inferred == domain.SessionStateInterrupted && !gs || !current {
			session.State = domain.FromEstimate(inferred, known, gs)
		}
		if !gs {
			left, ok := nonNegative(f32(g, 152) / 1000)
			session.RemainingS = domain.FromSource(left, ok, false)
		}
	}
	if name == "" && t.track != nil {
		session.TrackName = domain.Reliable(t.track.name)
	} else if name != "" {
		session.TrackName = domain.Reliable(name)
	}
	if t.track != nil && t.track.meters > 0 {
		session.TrackLengthM = domain.Reliable(t.track.meters)
	}
	session.Weather = t.weather(g, gs, now)
	// numberOfLaps es ambiguo en ACC: no se declara duración por vueltas.
	return session
}

func (t *translator) weather(g []byte, gs bool, now time.Duration) (w domain.Weather) {
	paused := g != nil && i32(g, 4) == 3
	if p, stale := t.page(pagePhysics, now); p != nil {
		stale = stale || paused || t.physicsZero
		air, ok := nonNegative(f32(p, 288) + 273.15)
		w.AirTemperatureK = domain.FromSource(air, ok, stale)
		road, ok := nonNegative(f32(p, 292) + 273.15)
		w.TrackTemperatureK = domain.FromSource(road, ok, stale)
	}
	if g != nil {
		wind, ok := nonNegative(f32(g, 1248))
		w.WindSpeedMps = domain.FromSource(wind, ok, gs || paused)
		// rainIntensity es ordinal 0..5: solo «sin lluvia» tiene equivalencia.
		if i32(g, 1560) == 0 {
			w.Rain = domain.FromSource(0.0, true, gs || paused)
		}
	}
	if u := t.session; u != nil {
		stale := max(now-t.sessionAt, 0) >= udpTTL || paused
		// Physics es más precisa; un UDP actual gana a physics obsoleta.
		w.AirTemperatureK = prefer(w.AirTemperatureK, domain.FromSource(u.airK, true, stale))
		w.TrackTemperatureK = prefer(w.TrackTemperatureK, domain.FromSource(u.trackK, true, stale))
		rain, ok := fraction(u.rain)
		if q := domain.FromSource(rain, ok, stale); current(q) || !current(w.Rain) {
			w.Rain = q
		}
		wet, ok := fraction(u.trackWetness)
		w.TrackWetness = domain.FromSource(wet, ok, stale)
	}
	// windDirection no fija norte ni sentido y trackGripStatus mezcla goma y
	// humedad: no se publican.
	return w
}

// playerCar pone en car lo de graphics y dice si la pose es la de graphics.
func playerCar(car *domain.Car, g []byte, stale bool, physics []byte, physicsStale bool, tr *track) bool {
	// penalty es un enum, no un contador; penaltyTime es espera, no cantidad.
	var penalty domain.Quality[uint32]
	switch code := i32(g, 1228); {
	case code == 0 && f32(g, 1220) == 0:
		penalty = domain.Reliable(uint32(0))
	case code >= 1 && code <= 4, code >= 7 && code <= 10, code == 19:
		penalty = domain.Estimated(uint32(1))
	}
	if stale && penalty.Level != domain.QualityUnavailable {
		penalty.Level = domain.QualityStale
	}
	car.PendingPenalties = penalty
	position := i32(g, 136)
	car.Position = prefer(domain.FromSource(uint32(position), position > 0, stale), car.Position)
	car.InPits = prefer(domain.FromSource(i32(g, 160) == 1 || i32(g, 1236) == 1, true, stale), car.InPits)
	laps := i32(g, 132)
	car.Laps = prefer(domain.FromSource(uint32(laps), laps >= 0, stale), car.Laps)
	car.LastLapS = prefer(fromSource(lapTime(i32(g, 144)), stale), car.LastLapS)
	car.BestLapS = prefer(fromSource(lapTime(i32(g, 148)), stale), car.BestLapS)
	clock := i32(g, 140)
	car.LapElapsedS = prefer(domain.FromSource(float64(clock)/1000, clock >= 0 && clock != math.MaxInt32, stale), car.LapElapsedS)
	estimate := lapTime(i32(g, 1396))
	car.EstimatedLapS = domain.FromEstimate(estimate.v, estimate.ok, stale)
	sector := i32(g, 164)
	car.CurrentSector = prefer(domain.FromSource(uint8(sector), sector >= 0 && sector < 3, stale), car.CurrentSector)
	gap := i32(g, 1580)
	inPits, known := car.InPits.Current()
	ahead := gap >= 0 && gap != math.MaxInt32 && position > 1 && known && !inPits
	var time domain.Gap
	if ahead {
		time = domain.GapTime(float64(gap) / 1000)
	}
	car.GapAhead = prefer(domain.FromSource(time, ahead, stale), car.GapAhead)
	if tr != nil {
		d, ok := distance(f32(g, 248), tr.meters)
		car.LapDistanceM = prefer(domain.FromEstimate(d, ok, stale), car.LapDistanceM)
	}
	// playerCarID es un id, no un hueco del vector (sobre todo en línea).
	at, ok := graphicsPosition(g, car.ID)
	if !ok || physics == nil {
		return false
	}
	p, valid := pose(at[0], at[1], f32(physics, 208))
	q := domain.FromSource(p, valid, stale || physicsStale)
	car.Pose = prefer(q, car.Pose)
	return current(q)
}

func graphicsPosition(g []byte, id domain.CarID) ([2]float64, bool) {
	for slot := range 60 {
		if v := i32(g, 976+slot*4); v < 0 || domain.CarID(v) != id {
			continue
		}
		p := [2]float64{f32(g, 256+slot*12), f32(g, 264+slot*12)}
		return p, isFinite(p[0]) && isFinite(p[1])
	}
	return [2]float64{}, false
}

func flags(g []byte, player domain.CarID, hasPlayer, stale bool) domain.Quality[[]domain.Flag] {
	list := []domain.Flag{}
	session := domain.FlagScope{Tag: domain.FlagScopeSession}
	for _, f := range [...]struct {
		at   int
		kind domain.FlagKindTag
	}{{1528, domain.FlagKindRed}, {1500, domain.FlagKindYellow}, {1524, domain.FlagKindCheckered},
		{1516, domain.FlagKindWhite}, {1520, domain.FlagKindGreen}} {
		if i32(g, f.at) == 1 {
			list = append(list, domain.Flag{Kind: domain.FlagKind{Tag: f.kind}, Scope: session})
		}
	}
	for sector := range 3 {
		if i32(g, 1504+sector*4) == 1 {
			list = append(list, domain.Flag{Kind: domain.FlagKind{Tag: domain.FlagKindYellow},
				Scope: domain.FlagScope{Tag: domain.FlagScopeSector, Sector: uint8(sector)}})
		}
	}
	if code := i32(g, 1224); code != 0 && hasPlayer {
		other := func(name string) domain.FlagKind { return domain.FlagKind{Tag: domain.FlagKindOther, Other: name} }
		var kind domain.FlagKind
		switch code {
		case 1:
			kind.Tag = domain.FlagKindBlue
		case 2:
			kind.Tag = domain.FlagKindYellow
		case 3:
			kind.Tag = domain.FlagKindBlack
		case 4:
			kind.Tag = domain.FlagKindWhite
		case 5:
			kind.Tag = domain.FlagKindCheckered
		case 6:
			kind = other("penalty")
		case 7:
			kind.Tag = domain.FlagKindGreen
		case 8:
			kind = other("orange")
		default:
			kind = other("flag:" + strconv.Itoa(int(code)))
		}
		list = append(list, domain.Flag{Kind: kind, Scope: domain.FlagScope{Tag: domain.FlagScopeCar, Car: player}})
	}
	return domain.FromSource(list, true, stale)
}

func level[T any](q domain.Quality[T]) domain.Capability {
	switch q.Level {
	case domain.QualityReliable, domain.QualityEstimated:
		return domain.CapabilityFresh
	case domain.QualityStale:
		return domain.CapabilityWithData
	}
	return domain.CapabilitySupported
}

func capability[T any](values ...domain.Quality[T]) domain.Capability {
	best := domain.CapabilitySupported
	for _, v := range values {
		best = max(best, level(v))
	}
	return best
}

func capabilities(s *domain.State) domain.Capabilities {
	var p domain.Player
	if s.Player != nil {
		p = *s.Player
	}
	w := s.Session.Weather
	c := domain.Capabilities{
		SessionClock: capability(s.Session.ElapsedS, s.Session.RemainingS),
		Positions:    domain.CapabilitySupported, LapTimes: domain.CapabilitySupported,
		Gaps: domain.CapabilitySupported, PitStatus: domain.CapabilitySupported,
		Spatial: domain.CapabilitySupported, Sectors: domain.CapabilitySupported,
		LapProgress:  domain.CapabilitySupported,
		Flags:        capability(s.Flags),
		DriverInputs: capability(p.Telemetry.Throttle, p.Telemetry.Brake, p.Telemetry.Clutch, p.Telemetry.Steering),
		Powertrain:   capability(p.Telemetry.SpeedMps, p.Telemetry.EngineSpeedRadS),
		Fuel:         capability(p.Fuel.LevelL, p.Fuel.CapacityL, p.Fuel.PerLapL, p.Fuel.LapsLeft),
		Delta:        capability(p.DeltaBestS),
		Weather:      capability(w.AirTemperatureK, w.TrackTemperatureK, w.WindSpeedMps, w.Rain, w.TrackWetness),
		// Ningún daño de ACC se convierte con fiabilidad a integridad.
		Damage: domain.CapabilityUnsupported,
	}
	for _, car := range s.Cars {
		c.Positions = max(c.Positions, level(car.Position))
		c.LapTimes = max(c.LapTimes, level(car.BestLapS), level(car.LastLapS))
		c.Gaps = max(c.Gaps, level(car.GapAhead))
		c.PitStatus = max(c.PitStatus, level(car.InPits))
		c.Spatial = max(c.Spatial, level(car.Pose))
		c.Sectors = max(c.Sectors, level(car.CurrentSector))
		c.LapProgress = max(c.LapProgress, level(car.LapDistanceM), level(car.LapElapsedS))
	}
	return c
}

// prefer, señal a señal: SHM actual, UDP actual, SHM obsoleta, UDP obsoleta.
func prefer[T any](shm, udp domain.Quality[T]) domain.Quality[T] {
	if current(shm) || !current(udp) && shm.Level != domain.QualityUnavailable {
		return shm
	}
	return udp
}

func current[T any](q domain.Quality[T]) bool {
	_, ok := q.Current()
	return ok
}

func fromSource(v optional, stale bool) domain.Quality[float64] {
	return domain.FromSource(v.v, v.ok, stale)
}

func boolean(v int32) (bool, bool)          { return v == 1, v == 0 || v == 1 }
func isFinite(v float64) bool               { return !math.IsNaN(v) && !math.IsInf(v, 0) }
func nonNegative(v float64) (float64, bool) { return v, isFinite(v) && v >= 0 }
func positive(v float64) (float64, bool)    { return v, isFinite(v) && v > 0 }
func fraction(v float64) (float64, bool)    { return v, v >= 0 && v <= 1 }
func steering(v float64) (float64, bool)    { return v, v >= -1 && v <= 1 }
func outsideLapLine(spline float64) bool    { return spline >= 0.07 && spline <= 0.93 }

func distance(spline, meters float64) (float64, bool) {
	ok := spline >= 0 && spline <= 1 && isFinite(meters) && meters > 0
	return spline * meters, ok
}

func pose(x, y, yaw float64) (domain.Pose, bool) {
	ok := isFinite(x) && isFinite(y) && isFinite(yaw)
	return domain.Pose{XM: x, YM: y, YawRad: math.Pi/2 + yaw}, ok
}

func cupName(cup uint8) string {
	switch cup {
	case 0:
		return "Pro"
	case 1:
		return "ProAm"
	case 2:
		return "Am"
	case 3:
		return "Silver"
	case 4:
		return "National"
	}
	return "cupCategory:" + strconv.Itoa(int(cup))
}

func otherKind(name string) domain.SessionKind {
	return domain.SessionKind{Tag: domain.SessionKindOther, Other: name}
}

func shmKind(kind int32) domain.SessionKind {
	switch kind {
	case 0:
		return domain.SessionKind{Tag: domain.SessionKindPractice}
	case 1, 8:
		return domain.SessionKind{Tag: domain.SessionKindQualifying}
	case 2:
		return domain.SessionKind{Tag: domain.SessionKindRace}
	}
	return otherKind("session:" + strconv.Itoa(int(kind)))
}

func udpKind(kind uint8) domain.SessionKind {
	switch kind {
	case 0:
		return domain.SessionKind{Tag: domain.SessionKindPractice}
	case 4, 9:
		return domain.SessionKind{Tag: domain.SessionKindQualifying}
	case 10:
		return domain.SessionKind{Tag: domain.SessionKindRace}
	}
	return otherKind("sessionType:" + strconv.Itoa(int(kind)))
}

func phase(v uint8) (domain.SessionState, bool) {
	switch {
	case v >= 1 && v <= 4:
		return domain.SessionStatePreparing, true
	case v == 5:
		return domain.SessionStateRunning, true
	case v >= 6 && v <= 8:
		return domain.SessionStateFinished, true
	}
	return 0, false
}

// freshnessDetail es un diagnóstico; no cambia la frescura.
func freshnessDetail(s *domain.Snapshot) string {
	switch s.State.SourceState {
	case domain.SourceStatePaused:
		return "ACC: graphics.status=PAUSE vigente"
	case domain.SourceStateStale:
		return "ACC: frescura de las páginas SHM y UDP"
	case domain.SourceStateLive:
		if domain.PlayerClockFrozen(s) {
			return "ACC: reloj del jugador o contenido del bloque sin avance"
		}
	}
	return ""
}
