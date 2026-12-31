package engineer

import "vantare/core/internal/domain"

// chatterLow es «Poco»; "normal", "high" y vacío dejan pasar lo mismo.
const chatterLow = "low"

const (
	closeFightS = 1.0
	fightS      = 2.0
	lastSeconds = 120
)

// levelFloor es la clase mínima que deja pasar el ajuste. Con los doce avisos de
// hoy, Mucho no tiene nada que añadir a Normal.
func levelFloor(chatter string) uint8 {
	if chatter == chatterLow {
		return classImportant
	}
	return classCompany
}

// finalClock recuerda que el reloj entró en los últimos segundos: con él a 0 la
// carrera por tiempo sigue en su última vuelta, pero un 0 que nunca bajó es un
// dato que la fuente no tiene (ACC lo da así).
type finalClock struct {
	session sessionKey
	closing bool
}

func (c *finalClock) see(snapshot *domain.Snapshot) bool {
	if key := (sessionKey{snapshot.Epoch, snapshot.State.Session.ID}); key != c.session {
		c.session, c.closing = key, false
	}
	if left, ok := snapshot.State.Session.RemainingS.Current(); ok && left > 0 {
		c.closing = left <= lastSeconds
	}
	return c.closing
}

// momentFloor es la clase mínima que pide lo que está pasando en pista, y si es
// por una pelea. Lo que no se sabe no cuenta. closing dice que el reloj de esta
// sesión ya estuvo en sus últimos segundos.
func momentFloor(snapshot *domain.Snapshot, flying, closing bool) (uint8, bool) {
	session := &snapshot.State.Session
	car := snapshot.State.PlayerCar()
	kind, ok := session.Kind.Current()
	if !ok || car == nil {
		return classCompany, false
	}
	switch kind.Tag {
	case domain.SessionKindQualifying:
		invalid, known := snapshot.State.Player.LapInvalid.Current()
		if flying && !(known && invalid) {
			return classMedium, false
		}
	case domain.SessionKindRace:
		nearest, ok := nearestGap(snapshot, car)
		switch {
		case ok && nearest < closeFightS:
			return classImportant, true
		case ok && nearest < fightS:
			return classMedium, true
		}
		if laps, ok := car.Laps.Current(); ok && laps == 0 {
			return classMedium, false
		}
		if left, ok := session.LapsRemaining.Current(); ok && left <= 2 {
			return classMedium, false
		}
		if left, ok := session.RemainingS.Current(); ok && (left > 0 && left <= lastSeconds || left == 0 && closing) {
			return classMedium, false
		}
	}
	return classCompany, false
}

// nearestGap son los segundos al coche de delante o de detrás en la
// clasificación, en la propia clase si se conoce. El líder no tiene a nadie
// delante y una diferencia en vueltas no es una pelea.
func nearestGap(snapshot *domain.Snapshot, car *domain.Car) (float64, bool) {
	position, byClass := car.ClassPosition.Current()
	byClass = byClass && car.Class != nil
	if !byClass {
		var ok bool
		if position, ok = car.Position.Current(); !ok {
			return 0, false
		}
	}
	var nearest float64
	found := false
	add := func(q domain.Quality[domain.Gap]) {
		gap, ok := q.Current()
		if ok && gap.Kind == domain.GapKindTime && finite(gap.Seconds) && gap.Seconds >= 0 && (!found || gap.Seconds < nearest) {
			nearest, found = gap.Seconds, true
		}
	}
	var ahead, behind *domain.Car
	for i := range snapshot.State.Cars {
		rival := &snapshot.State.Cars[i]
		place, ok := rival.Position.Current()
		if byClass {
			place, ok = rival.ClassPosition.Current()
			ok = ok && rival.Class != nil && *rival.Class == *car.Class
		}
		switch {
		case !ok || rival.ID == car.ID:
		case place+1 == position:
			ahead = rival
		case place == position+1:
			behind = rival
		}
	}
	// La diferencia con el de delante es del jugador; la de detrás, del rival.
	mine, theirs := car.GapAhead, domain.Quality[domain.Gap]{}
	if behind != nil {
		theirs = behind.GapAhead
	}
	if byClass {
		mine = car.GapClassAhead
		if behind != nil {
			theirs = behind.GapClassAhead
		}
	}
	if position > 1 && (ahead == nil || ahead.InPits != domain.Reliable(true)) {
		add(mine)
	}
	if behind != nil && behind.InPits != domain.Reliable(true) {
		add(theirs)
	}
	return nearest, found
}
