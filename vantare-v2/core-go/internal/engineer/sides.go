package engineer

import (
	"math"
	"slices"
	"time"

	"vantare/core/internal/crt"
	"vantare/core/internal/domain"
)

// «Sigue ahí»: stillFirst después del último aviso de lado y luego cada
// stillAgain.
const (
	stillFirst = 4 * time.Second
	stillAgain = 6 * time.Second
)

// Para decir «libre» se exige más que para dejar de decir «al lado»: nadie a
// menos de clearAheadM por delante o por detrás (al lado se deja de estar a
// 5 m), aunque vaya casi en línea y aunque su velocidad no se sepa; ni nadie
// que vaya a llegar ahí en comingS. Quien se acerca a más de fastClosing no se
// anuncia (como «coche al lado»), así que se le mira comingFastS antes para que
// «libre» no sea lo último oído.
//
// «Libre» solo se dice sin nadie al lado (con un coche al otro se dice ese), y
// pasados clearNews de quedar vacío ya no es noticia. De quien estaba y se ha
// perdido de vista no se sabe nada: silencio hasta volver a verlo, o lostFor.
const (
	clearNews   = 2 * time.Second
	lostFor     = 30 * time.Second
	clearAheadM = 6
	// accLateS es lo que en ACC puede llegar de vieja la posición de un rival y
	// el lector no puede saber: a 280 km/h, 4,7 m más de margen.
	accLateS    = 0.06
	comingS     = 2.0
	comingFastS = 4.0
	fastClosing = 12.0 // m/s
	inLineM     = 1    // menos de esto a un costado no es de un lado
	overlapM    = 4.5  // y así de cerca y en línea, ocupa los dos
)

// sighting es un coche que estaba en un lado y cuándo se le vio por última vez.
type sighting struct {
	id domain.CarID
	at time.Duration
}

// alongside lleva de qué lados puede decirse «libre». El índice 0 es la
// izquierda y el 1 la derecha.
type alongside struct {
	open   [2]bool // se oyó un coche ahí y aún no se ha dicho libre
	was    [2]bool // se ha visto a alguien ahí desde el último olvido
	busy   [2]bool // lo que dice la última foto
	coming [2]bool // alguien va a llegar
	lost   [2]bool // falta alguno de los que estaban
	busyAt [2]time.Duration
	// who son los que han estado y no se han vuelto a ver fuera. No lo borra un
	// olvido: en ACC cada paso por meta deja un instante sin velocidad.
	who     [2][]sighting
	session sessionKey
}

func (a *alongside) forget() { *a = alongside{who: a.who, session: a.session} }

// seen dice si de ese coche se sabe ahora dónde está y a qué va.
func seen(c *domain.Car) bool {
	_, placed := c.Pose.Current()
	_, moving := c.VelocityMps.Current()
	return placed && moving
}

// see mira una foto. Sin datos para mirar (boxes, despacio, sin señal) se olvida
// todo: silencio, nunca «libre».
func (a *alongside) see(snapshot *domain.Snapshot, watching bool, now time.Duration) {
	// De quién estaba al lado solo se deja de saber al cambiar de sesión, o por
	// lostFor.
	if session := (sessionKey{snapshot.Epoch, snapshot.State.Session.ID}); session != a.session {
		a.session, a.who = session, [2][]sighting{a.who[0][:0], a.who[1][:0]}
	}
	car := snapshot.State.PlayerCar()
	if !watching || car == nil {
		a.forget()
		return
	}
	pose, ok := car.Pose.Current()
	mine, moving := car.VelocityMps.Current()
	if !ok || !moving {
		a.forget()
		return
	}
	sin, cos := crt.Sin(pose.YawRad), crt.Cos(pose.YawRad)
	reach := float64(clearAheadM)
	if snapshot.Origin.Source.Simulator == "acc" {
		reach += float64(crt.Hypot(mine[0], mine[1]) * accLateS)
	}
	var in [2][8]domain.CarID
	var n [2]int
	a.busy, a.coming = [2]bool{}, [2]bool{}
	for i := range snapshot.State.Cars {
		rival := &snapshot.State.Cars[i]
		if rival.ID == car.ID {
			continue
		}
		// La última posición conocida también ocupa.
		at, ok := rival.Pose.LastKnown()
		if !ok {
			continue
		}
		dx, dy := at.XM-pose.XM, at.YM-pose.YM
		ahead := float64(dx*cos) + float64(dy*sin)
		across := float64(dx*sin) - float64(dy*cos)
		if !finite(ahead, across) || math.Abs(across) > 20 {
			continue
		}
		side := [2]bool{across < -inLineM, across > inLineM}
		if math.Abs(across) <= inLineM {
			side = [2]bool{true, true}
		}
		if math.Abs(ahead) >= reach {
			velocity, known := rival.VelocityMps.Current()
			if !known {
				continue
			}
			closing := float64((velocity[0]-mine[0])*cos) + float64((velocity[1]-mine[1])*sin)
			if ahead > 0 {
				closing = -closing
			}
			horizon := comingS
			if closing > fastClosing {
				horizon = comingFastS
			}
			if closing > 0 && math.Abs(ahead)-reach < closing*horizon {
				a.coming[0] = a.coming[0] || side[0]
				a.coming[1] = a.coming[1] || side[1]
			}
			continue
		}
		// En línea y más allá de overlapM no está al lado de nadie.
		if math.Abs(across) <= inLineM && math.Abs(ahead) >= overlapM {
			continue
		}
		for s := range side {
			if side[s] {
				a.busy[s] = true
				if n[s] < len(in[s]) {
					in[s][n[s]] = rival.ID
					n[s]++
				}
			}
		}
	}
	for side := range a.busy {
		if a.busy[side] {
			a.busyAt[side], a.was[side] = now, true
		} else if now-a.busyAt[side] >= clearNews {
			a.open[side] = false
		}
		a.track(snapshot, side, in[side][:n[side]], now)
	}
}

// track lleva quién ha estado en un lado: sale al verlo fuera, y mientras no se
// le vea, el lado cuenta como perdido.
func (a *alongside) track(snapshot *domain.Snapshot, side int, in []domain.CarID, now time.Duration) {
	a.lost[side] = false
	kept := a.who[side][:0]
	for _, w := range a.who[side] {
		at := slices.IndexFunc(snapshot.State.Cars, func(c domain.Car) bool { return c.ID == w.id })
		switch {
		case at >= 0 && seen(&snapshot.State.Cars[at]):
			if !slices.Contains(in, w.id) {
				continue
			}
			w.at = now
		case now-w.at >= lostFor:
			continue
		default:
			a.lost[side] = true
		}
		kept = append(kept, w)
	}
	a.who[side] = kept
	for _, id := range in {
		if !slices.ContainsFunc(kept, func(w sighting) bool { return w.id == id }) {
			a.who[side] = append(a.who[side], sighting{id, now})
		}
	}
}

// told apunta un coche al lado oído entero; closed, un «libre» oído entero.
// Quien oye «coche a la derecha» ya sabe que solo hay ese: del otro lado no
// quedará un «libre» pendiente.
func (a *alongside) told(intent Intent) {
	for side, named := range sides(intent) {
		// Sin haberlo visto desde el último olvido no se sabe quién era.
		a.open[side] = named && (a.open[side] || a.was[side])
	}
}

func (a *alongside) closed(intent Intent) {
	for side, named := range sides(intent) {
		a.open[side] = a.open[side] && !named
	}
}

// clear es el «libre» que toca: de lo que se oyó ocupado y lleva spotterClear
// seguido sin nadie.
func (a *alongside) clear(now time.Duration) Intent {
	// Perdido de vista alguien que estaba: se calla.
	if a.lost[0] || a.lost[1] {
		return IntentNone
	}
	var free [2]bool
	for side := range free {
		age := now - a.busyAt[side]
		if !a.open[side] || age >= clearNews {
			continue
		}
		// Uno de los dos aún sin confirmar, o alguien llegando: todavía no.
		if a.busy[side] || a.coming[side] || age < spotterClear {
			return IntentNone
		}
		free[side] = true
	}
	switch {
	case free[0] && free[1]:
		return ClearAll
	case free[0]:
		return ClearLeft
	case free[1]:
		return ClearRight
	}
	return IntentNone
}
