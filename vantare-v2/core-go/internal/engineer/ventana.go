package engineer

import "time"

const (
	firstWindowClip = 3
	lastWindowClip  = 60
	windowClipCount = lastWindowClip - firstWindowClip + 1
)

type windowNumber struct {
	lap      uint32
	repeated bool
}

func (n windowNumber) due(lap uint32) bool {
	return n.lap == 0 || !n.repeated && max(n.lap, lap)-min(n.lap, lap) >= 2
}

func (n *windowNumber) started(lap uint32) {
	n.lap, n.repeated = lap, n.lap != 0
}

type pitWindow struct {
	first, last uint32
	since       time.Duration
	opens, ends windowNumber
	five, three bool
	openHeard   bool
}

func (w *pitWindow) see(first, last uint32, now time.Duration) {
	if w.first != first || w.last != last {
		w.first, w.last, w.since = first, last, now
	}
}

func windowIntent(base Intent, lap uint32) Intent {
	if lap < firstWindowClip || lap > lastWindowClip {
		return IntentNone
	}
	return base + Intent(lap-firstWindowClip)
}

func (w *stopWatch) windowDue(now time.Duration) Intent {
	p := &w.window
	if p.last == 0 || now-p.since < stopConfirm {
		return IntentNone
	}
	switch left := p.last - w.lap; {
	case left == 5 && !p.five:
		return PitInFive
	case left == 3 && !p.three:
		return PitInThree
	case left <= 5:
		return IntentNone
	}
	if p.first > w.lap {
		if p.opens.due(p.first) {
			return windowIntent(WindowOpens, p.first)
		}
		if !p.openHeard {
			return IntentNone
		}
	}
	if p.ends.due(p.last) {
		return windowIntent(WindowLast, p.last)
	}
	return IntentNone
}

// Si un aviso urgente pisa una frase de ventana o cuenta, pierde su turno.
func (w *pitWindow) started(intent Intent) {
	switch {
	case intent == PitInFive:
		w.five = true
	case intent == PitInThree:
		w.three = true
	case intent >= WindowOpens && intent < WindowLast:
		w.opens.started(uint32(intent-WindowOpens) + firstWindowClip)
		w.openHeard = false
	case intent >= WindowLast && intent < WindowLast+windowClipCount:
		w.ends.started(uint32(intent-WindowLast) + firstWindowClip)
	}
}
