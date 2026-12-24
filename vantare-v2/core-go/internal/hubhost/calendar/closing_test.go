package calendar

import (
	"testing"
	"time"

	"vantare/core/internal/ipc"
)

// Con un cierre pedido no se empieza nada: ni armar, ni lanzar, ni sondear, ni
// avisar (launch_driver.rs, dispatch.rs y tick.rs).
func TestClosingHubStartsNothing(t *testing.T) {
	noon := monday + 12*3600_000

	m, h, _ := world(t)
	h.now = time.UnixMilli(noon - leadMs - 60_000)
	h.closing = true
	if _, err := armOnce(m, h, noon); kind(err) != "denied" || m.launch.active() {
		t.Error("armó con el cierre pedido", err)
	}
	if _, err := m.Request(h, 2, "calendar.noticeTest", []byte(`{"method":"calendar.noticeTest"}`)); kind(err) != "denied" {
		t.Error("aceptó el aviso de prueba", err)
	}
	if err := m.Tick(h); err != nil || len(h.background) != 0 || len(h.events) != 1 || h.events[0] != "calendarLaunch" {
		t.Error("sondeó o avisó", err, len(h.background), h.events)
	}

	m, h, f := world(t)
	h.now = time.UnixMilli(noon - leadMs - 1000)
	h.now = h.now.Add(-time.Minute)
	if _, err := armOnce(m, h, noon); err != nil {
		t.Fatal(err)
	}
	h.closing = true
	h.now = time.UnixMilli(noon - leadMs)
	m.launch.seen = nil
	if err := m.Tick(h); err != nil || len(f.sent) != 0 || m.launch.armed == nil || m.launch.change != nil {
		t.Error("con el cierre pedido ni se lanza ni se desarma", err, f.sent, m.launch.change)
	}
	// El cierre se cancela: lo armado sigue y sale a su hora.
	h.closing = false
	m.launch.residentAt = time.Time{}
	if err := m.Tick(h); err != nil || len(f.sent) != 1 {
		t.Error("tras cancelar el cierre no lanzó", err, f.sent, m.launch.change)
	}
}

// Una respuesta que llega con el cierre pedido no anuncia la semana nueva.
func TestClosingHubQueuesNoWeekNotice(t *testing.T) {
	for _, closing := range []bool{false, true} {
		m, h, _ := world(t)
		m.load()
		m.notices.refreshInitialized = true
		h.closing = closing
		h.now = time.UnixMilli(monday + 7*day + 3600_000)
		next := week("2026-10-15T00:00:00Z", "2026-10-22T00:00:00Z")
		if _, err := m.completeRefresh(h, ipc.ServicesReply{Result: ipc.ServicesReplyCalendar, Schedule: &next}, nil); err != nil {
			t.Fatal(err)
		}
		if (m.notices.pendingWeek == nil) != closing {
			t.Error(closing, m.notices.pendingWeek)
		}
	}
}

// Sin el saludo de la interfaz no se sondea ni se avisa (tick.rs).
func TestNothingIsPolledBeforeHello(t *testing.T) {
	m, h, _ := world(t)
	h.unhandshaken = true
	if err := m.Tick(h); err != nil || len(h.background) != 0 {
		t.Fatal("sondeó antes del saludo", err)
	}
	h.unhandshaken = false
	h.now = h.now.Add(time.Second)
	if err := m.Tick(h); err != nil || len(h.background) != 1 {
		t.Fatal("no sondeó tras el saludo", err)
	}
}
