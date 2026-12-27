package livestrategy

// Change es lo que el piloto percibe como un consejo distinto. Los números que
// se ajustan cada vuelta (margen, carga, ahorro) no lo son.
type Change uint8

const (
	ChangeVisible Change = 1 << iota // aparece o desaparece
	ChangeAction                     // llegas ↔ no llegas
	ChangeNow                        // parar, o ya no, esta vuelta
	ChangeWindow                     // la ventana se mueve más de una vuelta
	ChangeAlert                      // otro aviso
)

// Watcher compara cada consejo con lo último que el piloto dio por sabido.
type Watcher struct {
	action      Action
	alert       Alert
	first, last uint64
}

func (w *Watcher) See(a Advice) (c Change) {
	action := a.Shown()
	if action != w.action {
		c = ChangeAction
		if action == "" || w.action == "" {
			c = ChangeVisible
		}
		*w = Watcher{action, a.Alert, a.FirstStopLap, a.LastStopLap}
		return c
	}
	if a.Alert != w.alert {
		c = ChangeAlert
		if a.Alert == AlertNow || w.alert == AlertNow {
			c = ChangeNow
		}
		w.alert = a.Alert
	}
	if apart(a.FirstStopLap, w.first) || apart(a.LastStopLap, w.last) {
		c |= ChangeWindow
		w.first, w.last = a.FirstStopLap, a.LastStopLap
	}
	return c
}

func apart(a, b uint64) bool { return max(a, b)-min(a, b) > 1 }
