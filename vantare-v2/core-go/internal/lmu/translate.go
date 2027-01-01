package lmu

import (
	"log"
	"math"
	"time"

	"vantare/core/internal/domain"
)

const (
	identityBudget = 512
	// maxEndDelayS es lo que puede tardar en verse un final sin que su instante
	// deje de ser exacto; LMU refresca la clasificación cinco veces por segundo.
	maxEndDelayS = 1.0
)

type signature struct {
	track  string
	kind   kind
	number int32
}

type slot struct {
	car           domain.CarID
	driver, class string
	seen          uint64
}

// ending es el final de la sesión en curso: el instante, en su reloj, de la
// primera imagen que la da por acabada.
type ending struct {
	running optional[float64] // última imagen vista sin acabar
	at      optional[float64]
	late    bool // no se veía LMU en ese momento: at es posterior al final
}

type translator struct {
	unknownYellow                       string // el último texto sin conocer ya anotado
	kind                                domain.SourceKind
	frame                               frame
	gate, telemetryGate                 gate
	lastInput                           inputs
	hadInput, inputStale, stale, paused bool
	rest                                cache
	session                             domain.SessionID
	signature                           signature
	lastClock                           optional[time.Duration]
	floor                               time.Duration
	ending                              ending
	frames                              uint64
	slots                               map[int32]slot
	drivers                             map[string]domain.DriverID
	classes                             map[string]*domain.Class
	nextCar, nextDriver, nextClass      uint32
	// En vivo (reuse) las listas de coches y sectores se reutilizan: valen
	// hasta la siguiente observación, y el núcleo las copia al fundirlas.
	reuse   bool
	cars    []domain.Car
	sectors []domain.Quality[float64]
	// El coche del jugador y desde cuándo es ese: una respuesta de daños pedida
	// antes es de otro. damageShown, si la última observación usó una.
	playerCar   playerCar
	carFloor    time.Duration
	damageShown bool
	// Último aviso de filas descartadas.
	loggedRows int
	loggedAt   time.Duration
}

type playerCar struct {
	slot       int32
	name, file string
}

// lists da las listas de la observación: n coches y sitio para sus sectores.
func (t *translator) lists(n int) ([]domain.Car, []domain.Quality[float64]) {
	cars, sectors := t.cars, t.sectors
	if cars == nil || cap(cars) < n {
		cars = make([]domain.Car, n)
	}
	if cap(sectors) < n*8 {
		sectors = make([]domain.Quality[float64], 0, n*8)
	}
	if t.reuse {
		t.cars, t.sectors = cars, sectors
	}
	if n == 0 {
		return cars[:0], nil
	}
	return cars[:n], sectors[:0]
}

func (t *translator) needsRefresh(now time.Duration) bool {
	return t.damageShown && !current(t.rest.damageAt, now) || t.gate.staleAt(now) != t.stale || t.paused && t.rest.sessionAlive(now, t.floor) == nil ||
		t.hadInput && t.telemetryGate.staleAt(now) != t.inputStale
}

func (t *translator) observe(buffer []byte, build string, now time.Duration) (domain.Observation, error) {
	f := &t.frame
	if err := f.admit(buffer); err != nil {
		return domain.Observation{}, err
	}
	if t.paused && f.clock.ok && f.clock != t.lastClock {
		t.gate = gate{}
		if f.player >= 0 && (!f.inputs.clock.ok || !t.hadInput || f.inputs.clock != t.lastInput.clock) {
			t.telemetryGate = gate{}
		}
	}
	t.stale = t.gate.observe(now, f.clock)
	t.trackSession(now)
	t.trackInputs(now)
	t.trackPlayerCar(now)
	alive := t.rest.sessionAlive(now, t.floor)
	t.paused = t.kind == domain.SourceKindLive && f.count > 0 && f.clock.ok && t.gate.stalled(now) && t.sessionMatches() &&
		alive != nil && alive.kind == f.kind && (!alive.track.ok || alive.track.value == f.track)
	stale, inputStale := t.stale && !t.paused, t.inputStale && !t.paused
	if err := t.prepareIdentities(); err != nil {
		return domain.Observation{}, err
	}
	t.frames++
	t.damageShown = false
	restSession, restFresh := t.rest.sessionFor(now, t.floor)
	if restSession != nil && restSession.unknownYellow != t.unknownYellow {
		if t.unknownYellow = restSession.unknownYellow; t.unknownYellow != "" {
			log.Printf("LMU: yellowFlagState %.32q desconocido: no se da amarilla general por él", t.unknownYellow)
		}
	}
	cars, sectors := t.lists(f.count)
	state := domain.State{Session: t.observedSession(restSession, restFresh, stale), Cars: cars}
	state.Session.MissingPosition = f.missing
	t.reportDiscarded(now)
	switch {
	case f.count == 0:
		state.SourceState = domain.SourceStateWaiting
	case t.paused:
		state.SourceState = domain.SourceStatePaused
	case stale:
		state.SourceState = domain.SourceStateStale
	default:
		state.SourceState = domain.SourceStateLive
	}
	if f.count > 0 && !stale {
		state.Session.GamePhase = buffer[gamePhaseOffset]
	}
	isRace := has(state.Session.Kind) && state.Session.Kind.Value.Tag == domain.SessionKindRace
	for i := range state.Cars {
		v := &f.vehicles[i]
		details, restFresh := t.carDetails(v, now)
		state.Cars[i] = t.observedCar(v, details, restFresh, stale, isRace, &sectors)
		state.Cars[i].LapElapsedS = lapElapsed(f.clock, v.lapStart, stale)
		if f.missing != 0 && v.position == f.missing+1 {
			// Su intervalo es con el coche descartado, no con el que se ve delante.
			state.Cars[i].GapAhead = domain.Quality[domain.Gap]{}
		}
	}
	var playerFlag optional[domain.FlagKindTag]
	var playerFresh bool
	if f.player >= 0 {
		v := &f.vehicles[f.player]
		details, fresh := t.carDetails(v, now)
		state.Player = observedPlayer(v, &f.inputs, state.Cars[f.player].ID, stale, inputStale)
		state.Player.Damage.VehicleFile = domain.FromSource(f.vehicleFile, f.vehicleFile != "", stale)
		state.Player.Model = f.model
		t.applyDamage(&state.Player.Damage, now, inputStale)
		if domain.VirtualEnergy(v.class) == domain.EnergyUsed {
			state.Player.Fuel.Energy = quality(details.energy, stale || !fresh)
		}
		playerFlag, playerFresh = details.flag, fresh
		if !stale && v.garage.ok {
			state.DrivingSituation = domain.DrivingSituationOnTrack
			if v.garage.value {
				state.DrivingSituation = domain.DrivingSituationGarage
			}
		}
	}
	state.Flags = observedFlags(restSession, restFresh, state.Player, playerFlag, playerFresh, stale)
	state.Capabilities = capabilities(&state, stale, inputStale)
	return domain.Observation{Origin: domain.Origin{
		Source: domain.Source{Simulator: "lmu", Kind: t.kind}, SourceTime: f.clock.value, HasSourceTime: f.clock.ok, ReceivedAt: now,
	}, State: state}, nil
}

func (t *translator) trackInputs(now time.Duration) {
	if t.frame.player < 0 {
		t.lastInput, t.telemetryGate, t.hadInput, t.inputStale = inputs{}, gate{}, false, false
		return
	}
	in := t.frame.inputs
	if in.clock.ok {
		t.inputStale = t.telemetryGate.observe(now, in.clock)
	} else {
		t.inputStale = t.telemetryGate.observeChange(now, !t.hadInput || t.lastInput != in)
	}
	t.lastInput, t.hadInput = in, true
}

func (t *translator) trackPlayerCar(now time.Duration) {
	f := &t.frame
	var car playerCar
	if f.player >= 0 {
		v := &f.vehicles[f.player]
		car = playerCar{v.slot, v.name, f.vehicleFile}
	}
	if car != t.playerCar {
		t.playerCar, t.carFloor = car, now
	}
}

// applyDamage pone lo del servicio local si la consulta es reciente y de
// esta sesión y este coche.
func (t *translator) applyDamage(d *domain.Damage, now time.Duration, stale bool) {
	at, r := t.rest.damageAt, t.rest.damage
	if !r.ok() || at < t.floor || at < t.carFloor || !current(at, now) {
		return
	}
	t.damageShown = true
	d.Aero = quality(r.aero, stale)
	d.RepairS = quality(r.repairS, stale)
	d.SuspensionWheels = quality(r.suspension, stale)
	d.Suspension = domain.FromSource(min(r.suspension.value[0], r.suspension.value[1], r.suspension.value[2], r.suspension.value[3]), r.suspension.ok, stale)
}

func (t *translator) sessionMatches() bool {
	s, f := t.signature, &t.frame
	return s.kind == unknown || (f.track == "" || f.track == s.track) &&
		(f.kind == unknown || f.kind == s.kind && f.number == s.number)
}

func (t *translator) trackSession(now time.Duration) {
	f := &t.frame
	// Un reloj que retrocede es otra sesión. La excepción es el paso de las 24 h
	// en plena carrera, y solo si alguien conserva vueltas.
	reset := t.lastClock.ok && f.clock.ok && f.clock.value < t.lastClock.value &&
		!(t.lastClock.value >= 24*time.Hour && f.clock.value < time.Minute && f.lapped())
	if f.clock.ok {
		t.lastClock = f.clock
	}
	changed := false
	if !t.stale && f.kind != unknown && f.track != "" {
		changed = !t.sessionMatches()
		t.signature = signature{f.track, f.kind, f.number}
	}
	if t.session == 0 || reset || changed {
		if t.session > 0 {
			t.floor = now
		}
		t.session++
		t.ending = ending{}
		t.frames = 0
		clear(t.slots)
		clear(t.drivers)
		clear(t.classes)
		t.nextDriver, t.nextClass = 0, 0
	}
	t.trackEnd()
}

// trackEnd apunta el final una sola vez. De una sesión que ya estaba acabada al
// conectarse no se sabe cuándo terminó: hueco.
func (t *translator) trackEnd() {
	f, e := &t.frame, &t.ending
	if e.at.ok || f.count == 0 || !f.clock.ok {
		return
	}
	now := f.clock.value.Seconds()
	if !f.ended() {
		e.running = when(now, true)
	} else if e.running.ok {
		e.at, e.late = when(now, true), now-e.running.value > maxEndDelayS
	}
}

func (t *translator) prepareIdentities() error {
	count := t.frame.count
	remaining := math.MaxUint32 - uint32(count)
	if t.nextCar > remaining || t.nextDriver > remaining || t.nextClass > remaining {
		return errGrid
	}
	if t.slots == nil {
		t.slots = make(map[int32]slot)
		t.drivers = make(map[string]domain.DriverID)
		t.classes = make(map[string]*domain.Class)
	}
	incoming := t.frame.vehicles[:count]
	prune(t.slots, incoming, func(v vehicle) int32 { return v.slot })
	prune(t.drivers, incoming, func(v vehicle) string { return v.driver })
	prune(t.classes, incoming, func(v vehicle) string { return v.class })
	return nil
}

func prune[K comparable, V any](ids map[K]V, incoming []vehicle, key func(vehicle) K) {
	if len(ids)+len(incoming) <= identityBudget {
		return
	}
	for id := range ids {
		keep := false
		for _, v := range incoming {
			if key(v) == id {
				keep = true
				break
			}
		}
		if !keep {
			delete(ids, id)
		}
	}
}

func (t *translator) carID(v *vehicle) domain.CarID {
	s, ok := t.slots[v.slot]
	gap := t.frames - s.seen
	if !ok || gap > 1 && !(gap <= 31 && s.driver == v.driver && s.class == v.class) {
		t.nextCar++
		s.car = domain.CarID(t.nextCar)
	}
	t.slots[v.slot] = slot{s.car, v.driver, v.class, t.frames}
	return s.car
}

func (t *translator) carDetails(v *vehicle, now time.Duration) (carNumber, bool) {
	if t.rest.standingsAt < t.floor {
		return carNumber{}, false
	}
	details := t.rest.standings[v.slot]
	if details.vehicle == "" || details.vehicle != v.name {
		return carNumber{}, false
	}
	return details, current(t.rest.standingsAt, now)
}

func (t *translator) observedCar(v *vehicle, details carNumber, fresh, stale, isRace bool, sectors *[]domain.Quality[float64]) domain.Car {
	driver, ok := t.drivers[v.driver]
	if !ok {
		driver = domain.DriverID(t.nextDriver)
		t.drivers[v.driver] = driver
		t.nextDriver++
	}
	class := t.classes[v.class]
	if class == nil && v.class != "" {
		class = &domain.Class{ID: domain.ClassID(t.nextClass), Name: v.class}
		t.classes[v.class] = class
		t.nextClass++
	}
	number := ""
	if fresh {
		number = details.number
	}
	last := appendSectors(sectors, v.lastSectors[:], stale)
	current := v.currentSectors[:0]
	for _, sector := range v.currentSectors {
		if sector.ok {
			current = v.currentSectors[:len(current)+1]
		}
	}
	best := v.bestSectors[:0]
	for _, sector := range v.bestSectors {
		if sector.ok {
			best = v.bestSectors[:]
			break
		}
	}
	return domain.Car{
		ID: t.carID(v), Number: number, Vehicle: v.name, Driver: domain.Driver{ID: driver, Name: v.driver}, Class: class,
		Position: domain.FromSource(v.position, true, stale), Laps: domain.FromSource(v.laps, true, stale),
		LastLapS: quality(v.last, stale), BestLapS: quality(v.best, stale),
		LastSectorsS: last, BestSectorsS: appendSectors(sectors, best, stale), CurrentSectorsS: appendSectors(sectors, current, stale),
		EstimatedLapS: domain.FromEstimate(v.estimate.value, v.estimate.ok, stale),
		LapDistanceM:  quality(v.distance, stale), TrackTimeS: quality(v.progress, stale), CurrentSector: domain.FromSource(v.sector, true, stale),
		GapLeader: gap(v.timeLeader, v.lapsLeader, isRace, v.position == 1, stale), GapAhead: gap(v.timeNext, v.lapsNext, isRace, v.position == 1, stale),
		InPits: domain.FromSource(v.inPit, true, stale), Pose: quality(v.pose, stale), VelocityMps: quality(v.velocity, stale),
		PendingPenalties: domain.FromSource(v.penalties, true, stale), PitStops: quality(details.pitStops, stale || !fresh),
		// La clasificación, no el sitio en la parrilla: una sanción los separa.
		GridPosition: domain.FromEstimate(v.grid.value, v.grid.ok && isRace && t.frame.grids, stale),
		TyreCompound: quality(v.compound, stale), Done: v.done(),
	}
}

// discardedLogEvery evita que una fila que va y viene llene el registro.
const discardedLogEvery = 10 * time.Second

// reportDiscarded dice que hay filas que no se publican.
func (t *translator) reportDiscarded(now time.Duration) {
	n := t.frame.discarded
	if n == 0 || t.loggedRows != 0 && now-t.loggedAt < discardedLogEvery {
		return
	}
	t.loggedRows, t.loggedAt = n, now
	log.Printf("LMU: %d fila(s) imposible(s) de rivales descartada(s); se publican %d coches", n, t.frame.count)
}

// lapElapsed es el cronómetro de la vuelta en curso. Sin inicio de vuelta
// (LMU deja 0) o con un inicio posterior al reloj, hueco.
func lapElapsed(clock optional[time.Duration], start optional[float64], stale bool) domain.Quality[float64] {
	elapsed := clock.value.Seconds() - start.value
	return domain.FromSource(elapsed, clock.ok && start.ok && elapsed >= 0, stale)
}

func appendSectors(all *[]domain.Quality[float64], values []optional[float64], stale bool) []domain.Quality[float64] {
	start := len(*all)
	for _, value := range values {
		*all = append(*all, quality(value, stale))
	}
	return (*all)[start:len(*all):len(*all)]
}

// Un 0 en un coche que no es el primero no es una diferencia: LMU aún no la tiene.
func gap(seconds optional[float64], laps uint32, race, first, stale bool) domain.Quality[domain.Gap] {
	if laps > 0 {
		return domain.FromSource(domain.GapLaps(laps), race, stale)
	}
	return domain.FromSource(domain.GapTime(seconds.value), race && seconds.ok && (seconds.value > 0 || first), stale)
}

func (t *translator) observedSession(rest *sessionInfo, fresh, stale bool) domain.Session {
	f := &t.frame
	k, kindStale := f.kind, stale
	track, trackStale := f.track, stale
	if !fresh {
		rest = nil
	}
	if rest != nil {
		if k == unknown {
			k, kindStale = rest.kind, false
		}
		if track == "" {
			track, trackStale = rest.track.value, false
		}
	}
	var sessionKind domain.SessionKind
	switch k {
	case practice:
		sessionKind.Tag = domain.SessionKindPractice
	case qualifying:
		sessionKind.Tag = domain.SessionKindQualifying
	case race:
		sessionKind.Tag = domain.SessionKindRace
	case warmup:
		sessionKind = domain.SessionKind{Tag: domain.SessionKindOther, Other: "warmup"}
	}
	elapsed := f.clock.value.Seconds()
	remaining := max(f.end.value-elapsed, 0) // agotado es 0, no un hueco
	finished := quality(t.ending.at, stale)
	if t.ending.late {
		finished = domain.FromEstimate(t.ending.at.value, true, stale)
	}
	var state domain.Quality[domain.SessionState]
	// Solo se publica cuando la fase nativa acredita que se rueda.
	if f.phase == domain.PhaseGreen || f.phase == domain.PhaseFullCourseYellow {
		state = domain.FromSource(domain.SessionStateRunning, true, stale)
	}
	return domain.Session{
		State: state, ID: t.session, Kind: domain.FromSource(sessionKind, k != unknown, kindStale), TrackName: domain.FromSource(track, track != "", trackStale),
		ElapsedS: domain.FromSource(elapsed, f.clock.ok, stale), RemainingS: domain.FromSource(remaining, f.clock.ok && f.end.ok, stale),
		LapsTotal: quality(f.maxLaps, stale), TrackLengthM: quality(f.length, stale),
		Timing: domain.SessionTiming{
			FinishedAtS:          finished,
			StartPhase:           quality(f.startPhase(), stale),
			ScheduledEndS:        domain.FromSource(f.end.value, f.end.ok && f.end.value > 0, stale),
			DistanceToStartLineM: domain.FromEstimate(f.toStart.value, f.toStart.ok, stale),
		}, Weather: observedWeather(f, rest, stale),
	}
}

func observedPlayer(v *vehicle, in *inputs, id domain.CarID, stale, inputStale bool) *domain.Player {
	p := &domain.Player{
		Car: id, Telemetry: domain.Telemetry{
			Throttle: quality(in.throttle, inputStale), Brake: quality(in.brake, inputStale), Clutch: quality(in.clutch, inputStale),
			Steering: quality(in.steering, inputStale), Gear: quality(in.gear, inputStale), SpeedMps: quality(in.speed, inputStale),
			EngineSpeedRadS: domain.FromSource(in.rpm.value*(2*math.Pi)/60, in.rpm.ok, inputStale),
		},
		Fuel:             domain.Fuel{LevelL: quality(in.fuel, inputStale), CapacityL: quality(in.capacity, inputStale)},
		PitLimiterActive: quality(in.limiter, inputStale), PitStopStopped: quality(v.pitStopped, stale),
		DeltaBestS: domain.FromSource(in.delta.value, in.delta.ok && (in.delta.value != 0 || v.best.ok), inputStale),
		LapInvalid: domain.FromSource(!v.lapCounts.value, v.lapCounts.ok, inputStale),
	}
	p.Damage.Body = domain.FromEstimate(in.body.value, in.body.ok, inputStale)
	p.Damage.Zones = quality(in.zones, inputStale)
	p.Damage.PartDetached = quality(in.detached, inputStale)
	p.Damage.WheelsDetached = quality(in.wheelsDetached, inputStale)
	for i, tyre := range in.tyres {
		p.Damage.TyreWear[i] = quality(tyre, inputStale)
	}
	return p
}

func observedWeather(f *frame, rest *sessionInfo, stale bool) domain.Weather {
	w := f.weather
	if rest != nil && f.count > 0 && rest.kind != unknown && rest.kind == f.kind && rest.track == when(f.track, true) {
		if !has(w.WindSpeedMps) && rest.calmWind {
			w.WindSpeedMps = domain.Reliable(0.0)
		}
		if !has(w.TrackWetness) && rest.dryTrack {
			w.TrackWetness = domain.Reliable(0.0)
		}
	}
	w.AirTemperatureK = w.AirTemperatureK.StaleIf(stale)
	w.TrackTemperatureK = w.TrackTemperatureK.StaleIf(stale)
	w.WindSpeedMps = w.WindSpeedMps.StaleIf(stale)
	w.Rain = w.Rain.StaleIf(stale)
	w.TrackWetness = w.TrackWetness.StaleIf(stale)
	return w
}

// observedFlags junta las banderas de sesión y la del coche del jugador, que
// llegan por documentos distintos y caducan cada una por su lado. La lista tiene
// una sola calidad: si una parte está al día, la vieja se omite en vez de
// arrastrarla; si las dos están viejas, se entregan como obsoletas.
func observedFlags(rest *sessionInfo, fresh bool, player *domain.Player, flag optional[domain.FlagKindTag], playerFresh, stale bool) domain.Quality[[]domain.Flag] {
	var flags []domain.Flag
	if rest != nil {
		if rest.globalYellow {
			flags = append(flags, domain.Flag{Kind: domain.FlagKind{Tag: domain.FlagKindYellow}})
		}
		flags = append(flags, rest.flags...)
	}
	sessionFresh := fresh && len(flags) > 0
	carFresh := flag.ok && playerFresh
	if carFresh && !sessionFresh {
		flags = flags[:0]
	}
	if flag.ok && (carFresh || !sessionFresh) {
		flags = append(flags, domain.Flag{Kind: domain.FlagKind{Tag: flag.value}, Scope: domain.FlagScope{Tag: domain.FlagScopeCar, Car: player.Car}})
	}
	return domain.FromSource(flags, len(flags) > 0, stale || !sessionFresh && !carFresh)
}

func capabilities(s *domain.State, stale, inputStale bool) domain.Capabilities {
	var gaps, spatial, sectors, progress bool
	for _, c := range s.Cars {
		gaps = gaps || has(c.GapLeader) || has(c.GapAhead)
		spatial = spatial || has(c.Pose)
		sectors = sectors || has(c.CurrentSector)
		progress = progress || has(c.LapDistanceM) || has(c.LapElapsedS)
	}
	cars := capability(len(s.Cars) > 0, stale)
	w := s.Session.Weather
	c := domain.Capabilities{
		SessionClock: capability(has(s.Session.ElapsedS), stale), Positions: cars, LapTimes: cars, PitStatus: cars,
		Gaps: capability(gaps, stale), Spatial: capability(spatial, stale), Sectors: capability(sectors, stale), LapProgress: capability(progress, stale),
		Flags:        capability(has(s.Flags), s.Flags.Level == domain.QualityStale),
		Weather:      capability(has(w.AirTemperatureK) || has(w.TrackTemperatureK) || has(w.WindSpeedMps) || has(w.Rain) || has(w.TrackWetness), stale),
		DriverInputs: domain.CapabilitySupported, Powertrain: domain.CapabilitySupported, Fuel: domain.CapabilitySupported,
		Delta: domain.CapabilitySupported, Damage: domain.CapabilitySupported,
	}
	if p := s.Player; p != nil {
		t := p.Telemetry
		c.DriverInputs = capability(has(t.Throttle) || has(t.Brake) || has(t.Clutch) || has(t.Steering), inputStale)
		c.Powertrain = capability(has(t.Gear) || has(t.SpeedMps) || has(t.EngineSpeedRadS), inputStale)
		c.Fuel = capability(has(p.Fuel.LevelL) || has(p.Fuel.CapacityL), inputStale)
		c.Delta = capability(has(p.DeltaBestS), inputStale)
		damage := false
		for _, tyre := range p.Damage.TyreWear {
			damage = damage || has(tyre)
		}
		c.Damage = capability(damage, inputStale)
	}
	return c
}

func has[T any](q domain.Quality[T]) bool { return q.Level != domain.QualityUnavailable }

func capability(data, stale bool) domain.Capability {
	if !data {
		return domain.CapabilitySupported
	}
	if stale {
		return domain.CapabilityWithData
	}
	return domain.CapabilityFresh
}

func freshnessDetail(s *domain.Snapshot) string {
	if s.State.Session.MissingPosition != 0 {
		return "LMU: fila imposible de un rival descartada"
	}
	switch s.State.SourceState {
	case domain.SourceStatePaused:
		return "LMU: SHM mCurrentET sin avance; proceso vivo y REST de sesión vigente"
	case domain.SourceStateStale:
		return "LMU: frescura por bloque SHM y confirmación REST"
	case domain.SourceStateLive:
		if domain.PlayerClockFrozen(s) {
			return "LMU: reloj del jugador o contenido del bloque sin avance"
		}
	}
	return ""
}
