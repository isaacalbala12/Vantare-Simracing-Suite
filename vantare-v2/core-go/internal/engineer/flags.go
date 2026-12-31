package engineer

import (
	"time"

	"vantare/core/internal/domain"
)

const (
	// Una amarilla de sector se dice si dura sectorHold. La verde, la roja, la
	// negra y la cuenta de azules necesitan flagGone sin verse para darse por
	// quitadas: un parpadeo no las repite.
	sectorHold = 3 * time.Second
	flagGone   = 3 * time.Second
	blueEvery  = 20 * time.Second
	blueMost   = 3 // repeticiones por cada azul
)

const generalSaid = 1 << 3 // los tres primeros bits son los sectores

// yellows son las amarillas de la foto: la general (de sesión o del propio
// coche), la del propio coche y las de sector, un bit cada una.
func yellows(snapshot *domain.Snapshot) (general, mine bool, sectors uint8, ok bool) {
	flags, ok := reliable(snapshot.State.Flags)
	if !ok {
		return
	}
	for _, flag := range flags {
		if flag.Kind.Tag != domain.FlagKindYellow {
			continue
		}
		switch flag.Scope.Tag {
		case domain.FlagScopeSession:
			general = true
		case domain.FlagScopeCar:
			if snapshot.State.Player != nil && flag.Scope.Car == snapshot.State.Player.Car {
				general, mine = true, true
			}
		case domain.FlagScopeSector:
			if flag.Scope.Sector < 3 {
				sectors |= 1 << flag.Scope.Sector
			}
		}
	}
	return
}

// yellowTarget es la amarilla que toca decir ahora: la de tu sector o la del
// siguiente; la de siempre si no hay sector que valga o es de toda la pista; o
// ninguna. Nunca las dos. ok es false si las banderas no se saben.
func yellowTarget(snapshot *domain.Snapshot, can func(Intent) bool) (Intent, bool) {
	general, mine, sectors, ok := yellows(snapshot)
	if !ok {
		return IntentNone, false
	}
	usual := IntentNone
	if general {
		usual = Yellow
	}
	car := snapshot.State.PlayerCar()
	if sectors == 0 || car == nil || general && snapshot.State.Session.GamePhase == domain.PhaseFullCourseYellow {
		return usual, true
	}
	sector, known := reliable(car.CurrentSector)
	if !known || sector > 2 {
		return usual, true
	}
	for _, n := range [2]uint8{sector, (sector + 1) % 3} {
		if sectors&(1<<n) == 0 {
			continue
		}
		if intent := YellowSector1 + Intent(n); can == nil || can(intent) {
			return intent, true
		}
		return usual, true // sin voz para la del sector
	}
	// Ya pasada: solo si el juego se la enseña a tu coche.
	if mine {
		return Yellow, true
	}
	return IntentNone, true
}

// hasFlag mira una bandera que sea del piloto: la negra, solo la de su coche.
func hasFlag(snapshot *domain.Snapshot, kind domain.FlagKindTag) bool {
	flags, ok := reliable(snapshot.State.Flags)
	if !ok {
		return false
	}
	for _, flag := range flags {
		if flag.Kind.Tag != kind {
			continue
		}
		mine := flag.Scope.Tag == domain.FlagScopeCar && snapshot.State.Player != nil && flag.Scope.Car == snapshot.State.Player.Car
		if mine || kind != domain.FlagKindBlack && flag.Scope.Tag != domain.FlagScopeCar {
			return true
		}
	}
	return false
}

// latch es una bandera que se dice una vez hasta que pasa flagGone sin verse.
type latch struct {
	said bool
	seen time.Duration
}

func (l *latch) see(on bool, now time.Duration) bool {
	if on {
		l.seen = now
		return !l.said
	}
	if now-l.seen >= flagGone {
		l.said = false
	}
	return false
}

// flagWatch es la memoria de las banderas.
type flagWatch struct {
	// Amarillas dichas y puestas, cuándo afectó la última y la oída entera:
	// solo tras ella puede haber verde.
	said       uint8
	yellowSeen time.Duration
	told       Intent
	// bySector: la fuente dice cómo está cada sector aunque no haya amarilla
	// (LMU). Si deja de decirlo, no se sabe que haya verde.
	bySector   bool
	since      [3]time.Duration // desde cuándo hay amarilla en cada sector
	sectorSeen [3]time.Duration
	up         [3]bool

	blue, red, black latch
	blueHeard        bool
	repeats          int
	repeatAt         time.Duration
	counted          time.Duration // el repetido ya contado
}

func (w *flagWatch) evaluate(snapshot *domain.Snapshot, now time.Duration, can func(Intent) bool, found []Intent) []Intent {
	general, _, sectors, known := yellows(snapshot)
	for n := range w.up {
		switch {
		case sectors&(1<<n) != 0:
			if !w.up[n] {
				w.up[n], w.since[n] = true, now
			}
			w.sectorSeen[n] = now
		case now-w.sectorSeen[n] >= spotterClear:
			w.up[n] = false
		}
	}
	// Como siempre, la general que se quita queda por decir otra vez. La de
	// sector, cuando tampoco queda la general: es la misma.
	if known && !general {
		w.said &^= generalSaid
		for n := range w.up {
			if !w.up[n] {
				w.said &^= 1 << n
			}
		}
	}
	target, _ := yellowTarget(snapshot, can)
	heavier, told := false, false
	if flags, ok := reliable(snapshot.State.Flags); ok {
		for _, flag := range flags {
			if flag.Scope.Tag == domain.FlagScopeSector {
				told = true
				w.bySector = w.bySector || flag.Kind.Tag != domain.FlagKindYellow
			}
			heavier = heavier || flag.Kind.Tag == domain.FlagKindRed || flag.Kind.Tag == domain.FlagKindCheckered
		}
	}
	switch {
	case !known || heavier:
		// Sin saber las banderas, o con una de más peso, no hay verde que valga.
		w.told = IntentNone
	case target == IntentNone:
		// La que se oyó sigue puesta y ya quedó atrás: no se dirá que se acabó.
		if w.told == Yellow && (general || sectors != 0) ||
			w.told >= YellowSector1 && w.told <= YellowSector3 && sectors&(1<<(w.told-YellowSector1)) != 0 {
			w.told = IntentNone
		}
		if gone := now - w.yellowSeen; gone >= flagGone {
			switch {
			case w.told == IntentNone:
			case w.bySector && !told || snapshot.State.Session.GamePhase == domain.PhaseFullCourseYellow:
			case gone >= flagGone+intents[Green].ttl || can != nil && !can(Green):
				w.told = IntentNone
			default:
				found = append(found, Green)
			}
		}
	case target == Yellow:
		w.yellowSeen = now
		full := snapshot.State.Session.GamePhase == domain.PhaseFullCourseYellow
		if w.said == 0 || full && w.said&generalSaid == 0 {
			found = append(found, Yellow)
		}
	default:
		w.yellowSeen = now
		n := target - YellowSector1
		if w.said&(generalSaid|1<<n) == 0 && now-w.since[n] >= sectorHold {
			found = append(found, target)
		}
	}
	blue := hasFlag(snapshot, domain.FlagKindBlue)
	if w.blue.see(blue, now) {
		found = append(found, Blue)
	}
	if !blue && !w.blue.said {
		w.blueHeard, w.repeats = false, 0
	}
	if blue && w.blueHeard && w.repeats < blueMost && now >= w.repeatAt && (can == nil || can(BlueRepeat)) {
		found = append(found, BlueRepeat)
	}
	if w.red.see(hasFlag(snapshot, domain.FlagKindRed), now) && (can == nil || can(Red)) {
		found = append(found, Red)
	}
	if w.black.see(hasFlag(snapshot, domain.FlagKindBlack), now) && (can == nil || can(Black)) {
		found = append(found, Black)
	}
	return found
}

// started apunta lo que ya ha salido, se oiga entero o no.
func (w *flagWatch) started(m *Message) {
	switch m.Intent {
	case Yellow:
		w.said |= generalSaid
	case YellowSector1, YellowSector2, YellowSector3:
		w.said |= 1 << (m.Intent - YellowSector1)
	case Green:
		w.told = IntentNone
	case Blue:
		w.blue.said, w.repeatAt = true, m.CreatedAt+blueEvery
	case BlueRepeat:
		if w.counted != m.CreatedAt {
			w.counted, w.repeats, w.repeatAt = m.CreatedAt, w.repeats+1, m.CreatedAt+blueEvery
		}
	case Red:
		w.red.said = true
	case Black:
		w.black.said = true
	}
}

// heard apunta lo oído entero.
func (w *flagWatch) heard(intent Intent) {
	switch intent {
	case Yellow, YellowSector1, YellowSector2, YellowSector3:
		w.told = intent
	case Blue:
		w.blueHeard = true
	}
}
