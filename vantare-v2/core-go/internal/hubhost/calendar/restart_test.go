package calendar

import (
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
)

// El supervisor relanza el núcleo: lo armado aguanta mientras no se sabe quién
// es, vale con la generación nueva de la misma persona y se cae con otra.
func TestACoreRestartKeepsWhatIsArmed(t *testing.T) {
	noon := monday + 12*3600_000
	next := strings.Repeat("e", 64)
	for name, c := range map[string]struct {
		person string
		change func(*host)
		fires  bool
		reason string
	}{
		"misma persona": {"ana", nil, true, ""},
		"otra persona":  {"eva", nil, false, "accountChanged"},
		"sin huella":    {"", nil, false, "accountChanged"},
		"ya en pista":   {"ana", func(h *host) { h.status.Live = true }, false, "live"},
		"sin derecho":   {"ana", func(h *host) { h.status.Access.Blocked = true }, false, "rightsLost"},
	} {
		m, h, f := world(t)
		h.status.Person = "ana"
		h.now = time.UnixMilli(noon - leadMs - 60_000)
		if _, err := armOnce(m, h, noon); err != nil {
			t.Fatal(name, err)
		}
		before := h.status
		tick := func(after time.Duration) {
			h.now = h.now.Add(after)
			m.launch.residentAt = time.Time{}
			if err := m.Tick(h); err != nil {
				t.Fatal(name, err)
			}
		}
		tick(time.Second)
		// El núcleo no está.
		h.status = module.CoreStatus{Rights: module.Unavailable, Services: module.Unavailable}
		tick(time.Second)
		// Vuelve, y la cuenta llega un instante después que los derechos.
		h.status = before
		h.status.AccountGeneration, h.status.Person = nil, ""
		tick(time.Second)
		if !m.launch.active() || len(f.sent) != 0 {
			t.Fatal(name, "desarmó sin saber quién es", m.launch.change)
		}
		h.status = before
		h.status.AccountGeneration, h.status.Person = &next, c.person
		h.account = next
		if c.change != nil {
			c.change(h)
		}
		tick(time.Second)
		tick(time.UnixMilli(noon - leadMs).Sub(h.now))
		if c.fires != (len(f.sent) == 1) {
			t.Error(name, "lanzados", f.sent, m.launch.change)
		}
		if c.reason != "" && (m.launch.change == nil || m.launch.change.Reason != c.reason) {
			t.Error(name, m.launch.change)
		}
		if c.fires && f.generations[0] != next {
			t.Error(name, "lanza con la generación vieja", f.sent)
		}
	}
}

// Si la cuenta no vuelve, la espera se acaba: no queda armado sin dueño.
func TestAnAccountThatNeverReturnsDisarms(t *testing.T) {
	noon := monday + 12*3600_000
	m, h, _ := world(t)
	h.status.Person = "ana"
	h.now = time.UnixMilli(noon - leadMs - 120_000)
	if _, err := armOnce(m, h, noon); err != nil {
		t.Fatal(err)
	}
	status := h.status
	h.status = module.CoreStatus{Rights: module.Unavailable}
	_ = m.Tick(h)
	h.status = status
	h.status.AccountGeneration, h.status.Person = nil, ""
	h.now = h.now.Add(time.Second)
	_ = m.Tick(h)
	h.now = h.now.Add(accountWait)
	m.launch.residentAt = time.Time{}
	if err := m.Tick(h); err != nil || m.launch.active() || m.launch.change.Reason != "accountChanged" {
		t.Fatal(err, m.launch.change)
	}
}
