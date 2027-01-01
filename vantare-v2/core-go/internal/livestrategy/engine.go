package livestrategy

import (
	"math"
	"time"

	"vantare/core/internal/domain"
)

const Version = "vantare.live-strategy.v1"

type Action string

const (
	Waiting Action = "espera"
	Finish  Action = "llegas"
	Stop    Action = "no llegas"
)

type Confidence string

const (
	Indicative Confidence = "Orientativo"
	Probable   Confidence = "Probable"
	Sure       Confidence = "Seguro"
)

// Reserve admite litros o fracción de energía, más vueltas al ritmo medido.
type Reserve struct{ Amount, Laps float64 }

type Config struct{ Fuel, Energy Reserve }

type Resource struct {
	LapsLeft   float64 `json:"laps_left"`
	PerLap     float64 `json:"per_lap"`
	Dispersion float64 `json:"dispersion"`
	Add        float64 `json:"add"` // vale igual en toda la ventana
}

type Alert string

const (
	AlertFinish Alert = "ya llegas sin parar"
	AlertShort  Alert = "vas corto"
	AlertSoon   Alert = "boxes en dos vueltas"
	AlertNow    Alert = "para esta vuelta"
)

type Advice struct {
	Version    string        `json:"version"`
	Action     Action        `json:"action"`
	Reason     string        `json:"reason"` // qué limita o, en espera, por qué se espera
	Confidence Confidence    `json:"confidence"`
	ValidUntil time.Duration `json:"valid_until_ns"`
	// En espera, Held es el último consejo afirmado y Age, hace cuánto lo fue.
	// Los números siguen el nivel y las vueltas reales con el consumo de antes;
	// si dicen lo contrario que Held, margen, parada y carga son los suyos.
	Held       Action        `json:"held,omitempty"`
	Age        time.Duration `json:"age_ns,omitempty"`
	RaceLaps   int           `json:"race_laps"`
	MarginLaps float64       `json:"margin_laps"`
	Fuel       Resource      `json:"fuel"`
	Energy     Resource      `json:"energy"`
	HasEnergy  bool          `json:"has_energy"`
	ReserveCut bool          `json:"reserve_cut,omitempty"` // pedía más de medio depósito
	// Parar antes de FirstStopLap obliga a una parada más. Puede haber
	// pasado: la ventana no se corre por estar ya dentro.
	FirstStopLap uint64  `json:"first_stop_lap,omitempty"`
	LastStopLap  uint64  `json:"last_stop_lap,omitempty"`
	MinimumStops int     `json:"minimum_stops"`
	SavingPerLap float64 `json:"saving_per_lap"` // fracción para quitar una parada; 0, no es creíble
	Alert        Alert   `json:"alert,omitempty"`
}

// Current dice si el consejo se puede enseñar como vigente.
func (a Advice) Current(now time.Duration) bool {
	return a.Action != Waiting && now < a.ValidUntil
}

// Shown es lo que lee el piloto: el consejo vigente o el que está en espera.
func (a Advice) Shown() Action {
	if a.Action == Waiting {
		return a.Held
	}
	return a.Action
}

const (
	minSamples = 3
	// Vueltas que «llegas» se sostiene antes de corregir un «no llegas».
	confirmLaps   = 3
	confirmMargin = 0.3 // y con cuántas de sobra
	always        = math.MaxUint32
	// holdLimit es lo que un consejo sobrevive sin datos nuevos.
	holdLimit = 15 * time.Second
	// Suelo de consumo y techo de tiempo por vuelta tras el coche de seguridad.
	neutralFuel, neutralPace = 0.3, 2.2
	// Ídem al cambiar la lluvia.
	weatherFuel, weatherPace = 0.75, 1.25
)

type Engine struct {
	config       Config
	stored       Stored
	fromStored   bool // el último cálculo salió de lo guardado
	spent        [2]spent
	rained       bool // ya hubo agua: lo guardado, de seco, no vuelve
	epoch        uint64
	session      domain.SessionID
	me           lapTrack
	end          raceEnd
	fuel, energy lapMeter
	window       window
	last         Advice
	lastAt       time.Duration // última vez afirmado
	liveAt       time.Duration // última vez calculado
	finish       steady        // 1, «no llegas»; 0, «llegas»
	wet, weather bool
	wetLap       uint32
	waitWet      bool
	fuelShort    bool // sin saber la energía, la gasolina sola ya no alcanza
}

// Motivos que el piloto lee con su propia frase (Published); el resto es interno.
const (
	reasonFuel       = "limita el combustible"
	reasonEnergy     = "limita la energía virtual"
	reasonNoWindow   = "sin ventana de parada alcanzable con el consumo previsto"
	reasonNoEnergy   = "falta nivel de energía virtual"
	reasonNoUse      = "falta consumo de energía virtual"
	reasonClass      = "no se sabe si este coche usa energía virtual"
	reasonNeutral    = "coche de seguridad o amarilla general: ritmo en espera"
	reasonRain       = "cambio de lluvia: ritmo en espera"
	reasonFewLaps    = "faltan vueltas limpias de consumo"
	reasonFewFinish  = "faltan vueltas limpias para confirmar que llegas"
	reasonConfirming = "confirmando margen para llegar"
	reasonLeader     = "reloj a cero: falta que cruce el líder"
	reasonPits       = "parada en curso: esperando la salida de boxes"
)

func New(config Config) *Engine { return &Engine{config: config} }

// SetConfig cambia la reserva sin olvidar lo medido.
func (e *Engine) SetConfig(config Config) { e.config = config }

// SetStored da el consumo guardado del coche y circuito de la foto que sigue.
func (e *Engine) SetStored(stored Stored) { e.stored = stored }

func waiting(reason string) Advice {
	return Advice{Version: Version, Action: Waiting, Confidence: Indicative, Reason: reason}
}

// drop olvida el consejo dado.
func (e *Engine) drop(reason string) Advice {
	e.last, e.window, e.finish = Advice{}, window{}, steady{}
	return waiting(reason)
}

// forget deja también la vuelta en curso: el coche no está corriendo.
func (e *Engine) forget(reason string) Advice {
	e.spent[0].on, e.spent[1].on = false, false
	e.fuel.interrupt()
	e.energy.interrupt()
	e.fuelShort = false
	return e.drop(reason)
}

// hold conserva el último consejo mientras falta un dato de paso.
func (e *Engine) hold(reason string, now time.Duration) Advice {
	if e.last.Action == "" || now < e.liveAt || now-e.liveAt > holdLimit {
		return e.drop(reason)
	}
	return e.held(e.last, reason, now)
}

func (e *Engine) held(a Advice, reason string, now time.Duration) Advice {
	a.Held, a.Age = e.last.Action, now-e.lastAt
	a.Action, a.Reason, a.ValidUntil = Waiting, reason, 0
	return a
}

// Update usa el mismo reloj monotónico que ReceivedAt, incluso en reproducción.
func (e *Engine) Update(photo *domain.Snapshot, now time.Duration) Advice {
	s := &photo.State
	car := s.PlayerCar()
	if car != nil && (photo.Epoch != e.epoch || s.Session.ID != e.session || car.ID != e.me.car) {
		*e = Engine{config: e.config, stored: e.stored, epoch: photo.Epoch, session: s.Session.ID, me: lapTrack{car: car.ID}}
	}
	if s.DrivingSituation.OffTrack() {
		return e.forget("piloto fuera de pista")
	}
	if age := now - photo.Origin.ReceivedAt; age < 0 || age >= domain.StallLimit || s.SourceState != domain.SourceStateLive {
		return e.hold("sin datos recientes", now)
	}
	if kind, ok := s.Session.Kind.Current(); !ok || kind.Tag != domain.SessionKindRace {
		return e.forget("falta una sesión de carrera")
	}
	neutral := neutralized(s)
	if !neutral && !green(&s.Session) {
		return e.forget("carrera fuera de fase verde")
	}
	if car == nil {
		return e.hold("falta el coche del piloto", now)
	}
	at, situated := e.me.observe(car, s.Session.TrackLengthM, now)
	pits, ok := car.InPits.Current()
	if !ok {
		return e.hold("falta saber si está en boxes", now)
	}
	if pits {
		return e.forget(reasonPits)
	}
	if !situated {
		e.fuel.interrupt()
		e.energy.interrupt()
		return e.hold("situando la vuelta", now)
	}
	e.observeWeather(&s.Session.Weather, at.laps)

	use := domain.EnergyUnknown
	if car.Class != nil {
		use = domain.VirtualEnergy(car.Class.Name)
	}
	if photo.Origin.Source.Simulator == "acc" { // su clase es la copa, y no hay energía virtual
		use = domain.EnergyUnused
	}
	hasEnergy := use == domain.EnergyUsed
	f := &s.Player.Fuel
	level, capacity, fuelOK := levels(f.LevelL, f.CapacityL)
	energy, _, energyOK := levels(f.Energy, domain.Reliable(1.0))
	// Un cero de golpe es una lectura mala, salvo que dure.
	if now-e.liveAt <= holdLimit && (fuelOK && e.fuel.plunges(level, e.last.Fuel.PerLap) || hasEnergy && energyOK && e.energy.plunges(energy, e.last.Energy.PerLap)) {
		return e.hold("comprobando un nivel a cero", now)
	}
	if neutral {
		e.fuel.interrupt()
		e.energy.interrupt()
	} else {
		e.fuel.observe(at, level, fuelOK, pits, 0.05)
		e.energy.observe(at, energy, energyOK, pits, 0.005)
	}
	// Lo guardado de cada recurso entra solo cuando se ha medido su gasto y sin
	// pasar de él: pudo medirse con el consumo multiplicado. Y es de seco.
	if neutral {
		e.spent[0].on, e.spent[1].on = false, false
	}
	stored, perLap, game := e.stored, f.PerLapL, false
	// El consumo que da ACC (fuelXLap) no es una vuelta propia: sin guardado,
	// ocupa su sitio y se le trata igual.
	if photo.Origin.Source.Simulator == "acc" && perLap.Level == domain.QualityReliable {
		if game = stored.Fuel == 0; game {
			stored.Fuel, stored.FuelTypical = perLap.Value, perLap.Value
		}
		perLap = domain.Quality[float64]{}
	}
	spentFuel := e.spent[0].measure(at, level, fuelOK && !neutral, 0.05)
	if game { // si se queda corto, la carga no: manda lo que ya se gasta
		stored.Fuel = max(stored.Fuel, spentFuel)
	}
	limit(&stored.Fuel, &stored.FuelTypical, spentFuel)
	limit(&stored.Energy, &stored.EnergyTypical, e.spent[1].measure(at, energy, energyOK && !neutral, 0.005))
	if e.rained = e.rained || e.wet || damp(&s.Session.Weather); e.rained {
		stored = Stored{}
	}
	if !fuelOK {
		return e.hold("falta nivel o capacidad de combustible", now)
	}
	missing := ""
	switch {
	case use == domain.EnergyUnknown:
		missing = reasonClass
	case hasEnergy && !energyOK:
		missing = reasonNoEnergy
	}
	after, afterVE := e.fuel.samples(e.wetLap+1, always), e.energy.samples(e.wetLap+1, always)
	if e.waitWet && after.count >= minSamples && (!hasEnergy || afterVE.count >= minSamples) {
		// Ya hay bastante medido con la pista de ahora: lo de antes no vale.
		e.waitWet = false
		e.fuel.keep(e.wetLap + 1)
		e.energy.keep(e.wetLap + 1)
	}
	fuelSamples, energySamples := e.fuel.samples(0, always), e.energy.samples(0, always)
	if fuelSamples.count < minSamples { // el núcleo pudo empezar antes a medir
		var history samples
		for _, v := range f.History {
			if v.Ok {
				history.add(v.Liters)
			}
		}
		if history.count > fuelSamples.count {
			fuelSamples = history
		}
	}
	tanks := func(stored Stored) (fuel, ve tank) {
		fuel = makeTank(level, capacity, e.fuel.used(), at, fuelSamples, perLap, stored.Fuel, stored.FuelTypical, e.config.Fuel)
		if hasEnergy {
			ve = makeTank(energy, 1, e.energy.used(), at, energySamples, f.EnergyPerLap, stored.Energy, stored.EnergyTypical, e.config.Energy)
		}
		if e.waitWet { // hasta entonces, el peor consumo de los dos
			fuel.atLeast(e.fuel.samples(0, e.wetLap))
			fuel.atLeast(after)
			if hasEnergy {
				ve.atLeast(e.energy.samples(0, e.wetLap))
				ve.atLeast(afterVE)
			}
		}
		return fuel, ve
	}
	fuel, ve := tanks(stored)
	if fuel.rate == 0 && !e.fromStored {
		return e.hold(reasonFewLaps, now)
	}
	if hasEnergy && ve.rate == 0 && missing == "" {
		missing = reasonNoUse
	}
	if missing != "" {
		ve = tank{}
	}
	if !fuel.valid() || (ve.rate > 0 && !ve.valid()) {
		return e.hold("consumo o reserva fuera de capacidad", now)
	}
	race, reason := e.end.laps(s, now, &e.me, at)
	if reason != "" {
		return e.hold(reason, now)
	}
	// Lo guardado solo sirve para avisar de que no se llega, y solo si tampoco
	// se llega con su consumo típico. Si no, se hace lo mismo que sin él.
	if (fuel.stored || ve.stored) && !(e.fromStored && e.last.Action == Stop) && !e.fuelShort && !fuel.short(race) && !ve.short(race) {
		fuel, ve = tanks(Stored{})
		if missing != "" {
			ve = tank{}
		}
	}
	// Al dejar de usar lo guardado (ya hay vuelta propia, o no se sostiene) se
	// olvida también lo que se dijo con ello: desde aquí es como si no existiera.
	if e.fromStored && !fuel.stored && !ve.stored {
		e.last, e.window, e.finish, e.fuelShort = Advice{}, window{}, steady{}, false
	}
	e.fromStored = fuel.stored || ve.stored
	if fuel.rate == 0 {
		return e.hold(reasonFewLaps, now)
	}
	if hasEnergy && ve.rate == 0 && missing == "" {
		missing = reasonNoUse
	}
	if missing != "" {
		return e.fuelAlone(photo, missing, race, fuel, neutral, now)
	}
	e.fuelShort = false
	a := plan(race, at.laps, fuel, ve, &e.window)
	e.anchor(&a)
	if fuel.stored || ve.stored { // con un consumo tan alto se abriría en falso
		a.FirstStopLap = 0
	}
	if fuel.stored != ve.stored {
		measured := fuel
		if fuel.stored {
			measured = ve
		}
		keepAlert(&a, race, at.laps, measured, e.window)
	}
	a.ReserveCut = fuel.cut || ve.cut
	a.Version, a.ValidUntil = Version, photo.Origin.ReceivedAt+domain.StallLimit
	few := fuelSamples.count < minSamples || (ve.rate > 0 && energySamples.count < minSamples)
	switch {
	case few:
		a.Confidence = Indicative
	case e.end.timed || fuelSamples.count < 5 || f.LevelL.Level != domain.QualityReliable ||
		(ve.rate > 0 && (energySamples.count < 5 || f.Energy.Level != domain.QualityReliable)):
		a.Confidence = Probable
	default:
		a.Confidence = Sure
	}

	e.liveAt = now
	if neutral || e.waitWet {
		reason, use, pace := reasonNeutral, neutralFuel, neutralPace
		if !neutral {
			reason, use, pace = reasonRain, weatherFuel, weatherPace
		}
		if least := e.end.least(s, race, &e.me, pace); a.Action == Stop &&
			(fuel.surelyShort(least, use) || (ve.rate > 0 && ve.surelyShort(least, use))) {
			return e.affirm(a, at.laps, now)
		}
		return e.wait(a, at.laps, reason, now)
	}
	if a.Action == Finish {
		if e.end.extra > 0 && a.MarginLaps < e.end.extra {
			return e.drop(reasonLeader)
		}
		// Con dos vueltas la duda ya es grande; se pide además una de sobra.
		if few && (fuel.count < 2 || (ve.rate > 0 && ve.count < 2) || a.MarginLaps < 1) {
			return e.wait(a, at.laps, reasonFewFinish, now)
		}
		margin := confirmMargin
		if e.end.timed && !e.end.over { // el final aún puede moverse una vuelta
			margin++
		}
		if e.finish.value == 1 && a.MarginLaps < margin {
			e.finish.wait = false
			return e.wait(a, at.laps, reasonConfirming, now)
		}
		if e.finish.set(0, at.laps, confirmLaps, higher) != 0 {
			return e.wait(a, at.laps, reasonConfirming, now)
		}
	}
	return e.affirm(a, at.laps, now)
}

// keepAlert no deja que un recurso guardado rebaje el aviso del medido: con él
// puede no haber ventana, y «vas corto» taparía su «para esta vuelta».
func keepAlert(a *Advice, race int, completed uint32, measured tank, w window) {
	if measured.rate == 0 {
		return
	}
	if alone := plan(race, completed, measured, tank{}, &w).Alert; alone == AlertNow || alone == AlertSoon && a.Alert != AlertNow {
		a.Alert = alone
	}
}

// fuelAlone es lo que se puede decir sin saber la energía: que ni la gasolina
// alcanza. Nunca que llegas, ni cuándo parar: la energía puede acabarse antes.
func (e *Engine) fuelAlone(photo *domain.Snapshot, missing string, race int, fuel tank, neutral bool, now time.Duration) Advice {
	a := plan(race, 0, fuel, tank{}, &window{})
	switch {
	case neutral || e.waitWet:
		use, pace := neutralFuel, neutralPace
		if !neutral {
			use, pace = weatherFuel, weatherPace
		}
		e.fuelShort = e.fuelShort || fuel.surelyShort(e.end.least(&photo.State, race, &e.me, pace), use)
	default: // una vez dicho, no parpadea por unas décimas
		e.fuelShort = a.Action == Stop || e.fuelShort && a.MarginLaps < confirmMargin
	}
	if held := e.hold(missing, now); held.Held == Stop || !e.fuelShort {
		return held
	}
	return Advice{Version: Version, Action: Stop, Reason: missing, Confidence: Indicative, ValidUntil: photo.Origin.ReceivedAt + domain.StallLimit,
		RaceLaps: race, MarginLaps: min(a.MarginLaps, 0), Fuel: Resource{LapsLeft: a.Fuel.LapsLeft, PerLap: a.Fuel.PerLap, Dispersion: a.Fuel.Dispersion},
		MinimumStops: -1, Alert: a.Alert}
}

// anchor deja quieta la primera vuelta de la ventana mientras apenas cambie: a
// diferencia de la última, no deja tirado a nadie, y su error crece con las
// paradas que quedan.
func (e *Engine) anchor(a *Advice) {
	if old := &e.last; a.LastStopLap > 0 && old.FirstStopLap > 0 && old.MinimumStops == a.MinimumStops &&
		max(a.FirstStopLap, old.FirstStopLap)-min(a.FirstStopLap, old.FirstStopLap) <= 2+uint64(a.MinimumStops) {
		a.FirstStopLap = min(old.FirstStopLap, a.LastStopLap)
	}
}

func (e *Engine) affirm(a Advice, lap uint32, now time.Duration) Advice {
	if a.Action == Stop {
		e.finish.set(1, lap, confirmLaps, higher)
	}
	e.last, e.lastAt = a, now
	return a
}

// wait enseña los números de ahora con el consejo de antes.
func (e *Engine) wait(a Advice, lap uint32, reason string, now time.Duration) Advice {
	if a.Action == Stop { // hacia «no llegas» no se espera
		if e.last.Action != Stop {
			e.lastAt = now
			e.finish.set(1, lap, confirmLaps, higher)
		}
		e.last = a
	}
	if e.last.Action == "" {
		return waiting(reason)
	}
	if old := &e.last; a.Action != old.Action {
		a.Alert, a.FirstStopLap, a.LastStopLap, a.MinimumStops = old.Alert, old.FirstStopLap, old.LastStopLap, old.MinimumStops
		a.MarginLaps, a.SavingPerLap, a.Fuel.Add, a.Energy.Add = old.MarginLaps, old.SavingPerLap, old.Fuel.Add, old.Energy.Add
	}
	return e.held(a, reason, now)
}

func (e *Engine) observeWeather(w *domain.Weather, lap uint32) {
	wetness, hasWetness := w.TrackWetness.Current()
	rain, hasRain := w.Rain.Current()
	if !hasWetness && !hasRain {
		return
	}
	level, limit := max(wetness, rain), 0.1
	if e.wet { // entre los dos umbrales no cambia
		limit = 0.05
	}
	wet := level >= limit
	if e.weather && wet != e.wet {
		e.waitWet, e.wetLap = true, lap
	}
	e.weather, e.wet = true, wet
}

// green mira la fase del juego si la fuente no da el estado de la sesión.
func green(s *domain.Session) bool {
	if state, ok := s.State.Current(); ok {
		return state == domain.SessionStateRunning
	}
	return s.GamePhase == domain.PhaseGreen
}

func neutralized(s *domain.State) bool {
	if s.Session.GamePhase == domain.PhaseFullCourseYellow {
		return true
	}
	flags, _ := s.Flags.Current()
	for _, f := range flags {
		if f.Scope.Tag == domain.FlagScopeSession && f.Kind.Tag == domain.FlagKindYellow {
			return true
		}
	}
	return false
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func levels(levelQ, capQ domain.Quality[float64]) (float64, float64, bool) {
	level, l := levelQ.Current()
	capacity, c := capQ.Current()
	return level, capacity, l && c && finite(level) && finite(capacity) && level >= 0 && level <= capacity && capacity > 0
}
