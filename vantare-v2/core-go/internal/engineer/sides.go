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
// 5 m), aunque vaya casi en línea, aunque llegue mucho más deprisa y aunque su
// velocidad no se sepa.
//
// «Libre» solo se dice sin nadie al lado (con un coche al otro se dice ese), y
// pasados clearNews de quedar vacío ya no es noticia.
const clearNews = 2 * time.Second

const (
	clearAheadM = 6
	inLineM     = 1   // menos de esto a un costado no es de un lado
	overlapM    = 4.5 // y así de cerca y en línea, ocupa los dos
)

// alongside lleva de qué lados puede decirse «libre». El índice 0 es la
// izquierda y el 1 la derecha.
type alongside struct {
	open   [2]bool // se oyó un coche ahí y aún no se ha dicho libre
	busy   [2]bool // lo que dice la última foto
	lost   [2]bool // se perdió de vista a quien estaba: nunca «libre»
	busyAt [2]time.Duration
	// who son los que estaban la última vez que el lado estuvo ocupado.
	who [2][]domain.CarID
}

func (a *alongside) forget() { *a = alongside{who: [2][]domain.CarID{a.who[0][:0], a.who[1][:0]}} }

// see mira una foto. Sin datos para mirar (boxes, despacio, sin señal) se olvida
// todo: silencio, nunca «libre».
func (a *alongside) see(snapshot *domain.Snapshot, watching bool, now time.Duration) {
	car := snapshot.State.PlayerCar()
	if !watching || car == nil {
		a.forget()
		return
	}
	pose, ok := car.Pose.Current()
	if !ok {
		a.forget()
		return
	}
	sin, cos := crt.Sin(pose.YawRad), crt.Cos(pose.YawRad)
	var found [2][8]domain.CarID
	var n [2]int
	a.busy = [2]bool{}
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
		if !finite(ahead, across) || math.Abs(ahead) >= clearAheadM || math.Abs(across) > 20 {
			continue
		}
		in := [2]bool{across < -inLineM, across > inLineM}
		if math.Abs(across) <= inLineM && math.Abs(ahead) < overlapM {
			in = [2]bool{true, true}
		}
		for side := range in {
			if in[side] {
				a.busy[side] = true
				if n[side] < len(found[side]) {
					found[side][n[side]] = rival.ID
					n[side]++
				}
			}
		}
	}
	for side := range a.busy {
		if !a.busy[side] && now-a.busyAt[side] >= clearNews {
			a.open[side] = false
		}
		if a.busy[side] {
			a.busyAt[side], a.lost[side] = now, false
			a.who[side] = append(a.who[side][:0], found[side][:n[side]]...)
			continue
		}
		for _, id := range a.who[side] {
			if !slices.ContainsFunc(snapshot.State.Cars, func(c domain.Car) bool {
				_, seen := c.Pose.Current()
				return c.ID == id && seen
			}) {
				a.lost[side] = true
			}
		}
	}
}

// told apunta un coche al lado oído entero; closed, un «libre» oído entero.
// Quien oye «coche a la derecha» ya sabe que solo hay ese: del otro lado no
// quedará un «libre» pendiente.
func (a *alongside) told(intent Intent) {
	for side, named := range sides(intent) {
		// Sin haberlo visto desde el último olvido no se sabe quién era.
		a.open[side] = named && (a.open[side] || len(a.who[side]) > 0)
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
	var free [2]bool
	for side := range free {
		age := now - a.busyAt[side]
		if age >= clearNews {
			continue
		}
		// Perdido de vista quien estaba, o uno de los dos aún sin confirmar: se
		// calla.
		if a.lost[side] || a.open[side] && (a.busy[side] || age < spotterClear) {
			return IntentNone
		}
		free[side] = a.open[side]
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
